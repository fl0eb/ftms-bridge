package dircon

import (
	"bytes"
	"net"
	"testing"
	"time"

	"ftms-bridge/internal/config"
	"ftms-bridge/internal/ftms"
	"ftms-bridge/internal/mcu"
)

func TestSwitchesBlockControl(t *testing.T) {
	cfg := config.NewStore("")
	m := mcu.NewClient("", true)
	m.Start()
	time.Sleep(50 * time.Millisecond)
	if err := NewServer(36895, cfg, m).Start(); err != nil {
		t.Fatal(err)
	}
	c, err := net.Dial("tcp", "127.0.0.1:36895")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	cp := FullUUID16(ftms.UUIDCharControlPoint)
	write := func(v ...byte) {
		sendReq(t, c, MsgWriteCharacteristic, 1, append(cp[:], v...))
		time.Sleep(100 * time.Millisecond)
	}
	before := m.State()
	write(0x02, 0x1A, 0x04) // speed control is off by default
	cfg.Update(map[string]any{"ftms_control": false})
	write(0x03, 60, 0)
	if got := m.State(); got.Speed != before.Speed || got.Incline != before.Incline {
		t.Fatalf("switched-off control moved the treadmill: %+v", got)
	}
	cfg.Update(map[string]any{"ftms_control": true})
	write(0x03, 60, 0)
	if got := m.State().Incline; got != 6 {
		t.Fatalf("incline=%d want 6", got)
	}
}

func TestNoWahooWhenOff(t *testing.T) {
	cfg := config.NewStore("")
	m := mcu.NewClient("", true)
	m.Start()
	srv := NewServer(26894, cfg, m)
	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	c, err := net.Dial("tcp", "127.0.0.1:26894")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	_, _, body := sendReq(t, c, MsgDiscoverServices, 1, nil)
	if bytes.Contains(body, wahooService[:]) {
		t.Fatal("Wahoo service offered")
	}
	for _, u := range []uint16{ftms.UUIDCharManufacturer, ftms.UUIDCharModelNumber, ftms.UUIDCharSerialNumber} {
		full := FullUUID16(u)
		_, _, v := sendReq(t, c, MsgReadCharacteristic, 2, full[:])
		for _, s := range []string{"Wahoo", "KICKR", "WKR"} {
			if bytes.Contains(v, []byte(s)) {
				t.Errorf("0x%04X says %q", u, s)
			}
		}
	}
	_, resp, _ := sendReq(t, c, MsgDiscoverCharacteristics, 3, wahooService[:])
	if resp == RespSuccess {
		t.Fatal("Wahoo characteristics served")
	}
}
