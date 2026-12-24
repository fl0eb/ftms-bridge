package dircon

// Experimental Wahoo KICKR Run incline service, modelled on QZ
// (the open-source QZ app, virtualtreadmill.cpp). QZ does this over BLE only.

import (
	"bytes"
	"encoding/binary"
	"log"
	"math"

	"ftms-bridge/internal/config"
)

// wahooUUID returns A026xxxx-0A7D-4AB3-97FA-F1500F9FEB8B.
func wahooUUID(u uint16) [16]byte {
	return [16]byte{0xA0, 0x26, byte(u >> 8), byte(u), 0x0A, 0x7D, 0x4A, 0xB3, 0x97, 0xFA, 0xF1, 0x50, 0x0F, 0x9F, 0xEB, 0x8B}
}

var (
	wahooService = wahooUUID(0xEE0E)
	wahooNotify  = wahooUUID(0xE03D) // read, write, notify
	wahooControl = wahooUUID(0xE03E) // write, indicate
)

type deviceInfo struct{ manufacturer, model, serial, firmware, hardware []byte }

// identity is what the Device Information Service reports.
func identity(c config.Config) deviceInfo {
	if c.Wahoo {
		return deviceInfo{[]byte("Wahoo Fitness"), []byte("KICKR RUN"), []byte("WKR-0001"), []byte("1.0.11"), []byte("1")}
	}
	return deviceInfo{[]byte(c.Manufacturer), []byte(c.Model), []byte("FTMS-0001"), []byte("1.2.2"), nil}
}

func isWahoo(b []byte) bool {
	if len(b) < 16 {
		return false
	}
	for _, u := range [][16]byte{wahooService, wahooNotify, wahooControl} {
		if bytes.Equal(b[:16], u[:]) {
			return true
		}
	}
	return false
}

// parseWahooGrade decodes 0x11 + int16 LE in 0.01 % units.
func parseWahooGrade(val []byte) (int, bool) {
	if len(val) < 3 || val[0] != 0x11 {
		return 0, false
	}
	raw := int16(binary.LittleEndian.Uint16(val[1:3]))
	pct := int(math.Round(float64(raw) / 100.0))
	return min(max(pct, 0), 15), true
}

// dispatchWahoo handles requests addressed to the Wahoo UUIDs.
func (s *Server) dispatchWahoo(cc *clientConn, msgID, seq byte, payload []byte) {
	c := s.cfg.Get()
	var u [16]byte
	copy(u[:], payload[:16])
	if !c.Wahoo {
		_ = cc.writePacket(msgID, seq, RespUnknownService, nil)
		return
	}
	switch {
	case msgID == MsgDiscoverCharacteristics && u == wahooService:
		out := append([]byte{}, wahooService[:]...)
		out = append(append(out, wahooNotify[:]...), PropRead|PropWrite|PropNotify)
		out = append(append(out, wahooControl[:]...), PropWrite|PropNotify)
		log.Printf("[wahoo] DISCOVER CHARS")
		_ = cc.writePacket(msgID, seq, RespSuccess, out)
	case msgID == MsgReadCharacteristic && u == wahooNotify:
		log.Printf("[wahoo] READ E03D")
		_ = cc.writePacket(msgID, seq, RespSuccess, u[:])
	case msgID == MsgWriteCharacteristic && u != wahooService && len(payload) > 16:
		val := payload[16:]
		log.Printf("[wahoo] WRITE %04X val=%x", binary.BigEndian.Uint16(u[2:4]), val)
		_ = cc.writePacket(msgID, seq, RespSuccess, payload)
		if pct, ok := parseWahooGrade(val); ok && u == wahooControl && s.claim(cc) {
			if s.mcu.InManualCooldown() {
				log.Printf("[wahoo] incline %d%% ignored: manual override pause", pct)
			} else if err := s.mcu.SetIncline(pct); err != nil {
				log.Printf("[wahoo] incline %d%% skipped: %v", pct, err)
			} else {
				log.Printf("[wahoo] incline -> %d%%", pct)
			}
		}
	case msgID == MsgEnableNotifications && u != wahooService && len(payload) > 16:
		log.Printf("[wahoo] NOTIFY %04X enable=%v", binary.BigEndian.Uint16(u[2:4]), payload[16] != 0)
		_ = cc.writePacket(msgID, seq, RespSuccess, payload[:17])
	default:
		log.Printf("[wahoo] unsupported msg=%02x payload=%x", msgID, payload)
		_ = cc.writePacket(msgID, seq, RespOpNotSupported, nil)
	}
}
