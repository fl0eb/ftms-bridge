package dircon

import (
	"encoding/binary"
	"io"
	"net"
	"testing"
	"time"

	"ftms-bridge/internal/config"
	"ftms-bridge/internal/ftms"
	"ftms-bridge/internal/mcu"
)

func sendReq(t *testing.T, c net.Conn, id, seq byte, payload []byte) (byte, byte, []byte) {
	t.Helper()
	pkt := make([]byte, 6+len(payload))
	pkt[0] = Version
	pkt[1] = id
	pkt[2] = seq
	pkt[3] = RespRequest
	binary.BigEndian.PutUint16(pkt[4:6], uint16(len(payload)))
	copy(pkt[6:], payload)
	if _, err := c.Write(pkt); err != nil {
		t.Fatalf("write failed: %v", err)
	}
	hdr := make([]byte, 6)
	if _, err := io.ReadFull(c, hdr); err != nil {
		t.Fatalf("read hdr failed: %v", err)
	}
	plen := int(binary.BigEndian.Uint16(hdr[4:6]))
	out := make([]byte, plen)
	if plen > 0 {
		if _, err := io.ReadFull(c, out); err != nil {
			t.Fatalf("read payload failed: %v", err)
		}
	}
	return hdr[1], hdr[3], out
}

func TestDirConFlowAndIncline(t *testing.T) {
	cfg := config.NewStore("")
	cfg.Update(map[string]any{"wahoo": false, "speed_control": true})
	m := mcu.NewClient("", true)
	m.Start()
	time.Sleep(50 * time.Millisecond)

	srv := NewServer(36899, cfg, m)
	if err := srv.Start(); err != nil {
		t.Fatalf("start: %v", err)
	}

	c, err := net.DialTimeout("tcp", "127.0.0.1:36899", 2*time.Second)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer c.Close()

	// 1. Discover services (DIS + FTMS + RSC + HRS)
	_, resp, body := sendReq(t, c, MsgDiscoverServices, 1, nil)
	if resp != RespSuccess || len(body) != 64 {
		t.Fatalf("discover services: resp=%d len=%d", resp, len(body))
	}

	// 1b. Verify FTMS characteristics include 0x2AD9 with PropWrite|PropNotify (0x06) and no bike-only 0x2AD6
	ftmsUUID := FullUUID16(ftms.UUIDServiceFTMS)
	_, resp, body = sendReq(t, c, MsgDiscoverCharacteristics, 10, ftmsUUID[:])
	if resp != RespSuccess {
		t.Fatalf("discover FTMS chars resp=%d", resp)
	}
	foundCP := false
	for off := 16; off+17 <= len(body); off += 17 {
		u16, _ := ParseUUID16(body[off : off+16])
		prop := body[off+16]
		if u16 == ftms.UUIDCharResRange {
			t.Fatalf("bike-only 0x2AD6 should not be exposed on treadmill FTMS service")
		}
		if u16 == ftms.UUIDCharControlPoint {
			foundCP = true
			if prop != (PropWrite | PropNotify) {
				t.Fatalf("0x2AD9 prop=0x%02x, want 0x%02x (PropWrite|PropNotify)", prop, PropWrite|PropNotify)
			}
		}
	}
	if !foundCP {
		t.Fatalf("0x2AD9 control point not found in FTMS characteristics")
	}

	// 2. Write Control Point 0x03 Set Target Inclination = 7.5% (75 -> rounds to 8%)
	cp := FullUUID16(ftms.UUIDCharControlPoint)
	val := []byte{0x03, 75, 0}
	req := append(cp[:], val...)
	_, resp, _ = sendReq(t, c, MsgWriteCharacteristic, 2, req)
	if resp != RespSuccess {
		t.Fatalf("write control point resp=%d", resp)
	}
	time.Sleep(100 * time.Millisecond) // the daemon acks before it applies
	if got := m.State().Incline; got != 8 {
		t.Fatalf("expected mock incline=8, got %d", got)
	}

	// 3. Verify Speed command 0x02 updates mock speed (10.50 km/h = 1050 = 0x041A -> 105 tenths)
	valSpd := []byte{0x02, 0x1A, 0x04}
	reqSpd := append(cp[:], valSpd...)
	_, resp, _ = sendReq(t, c, MsgWriteCharacteristic, 3, reqSpd)
	if resp != RespSuccess {
		t.Fatalf("write speed resp=%d", resp)
	}
	time.Sleep(100 * time.Millisecond) // the daemon acks before it applies
	if got := m.State().Speed; got != 105 {
		t.Fatalf("expected mock speed=105, got %d", got)
	}
}
