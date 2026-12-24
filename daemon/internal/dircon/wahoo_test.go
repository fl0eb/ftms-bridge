package dircon

import (
	"bytes"
	"net"
	"testing"
	"time"

	"ftms-bridge/internal/config"
	"ftms-bridge/internal/mcu"
)

func TestWahooGrade(t *testing.T) {
	for _, c := range []struct {
		in   []byte
		want int
		ok   bool
	}{
		{[]byte{0x11, 0x64, 0x00}, 1, true},
		{[]byte{0x11, 0x2C, 0x01}, 3, true},
		{[]byte{0x11, 0x00, 0xFF}, 0, true},
		{[]byte{0x11, 0xFF, 0x7F}, 15, true},
		{[]byte{0x11, 0x64}, 0, false},
		{[]byte{0x12, 0x64, 0x00}, 0, false},
	} {
		got, ok := parseWahooGrade(c.in)
		if got != c.want || ok != c.ok {
			t.Errorf("%x: got %d,%v want %d,%v", c.in, got, ok, c.want, c.ok)
		}
	}
}

func TestWahooService(t *testing.T) {
	cfg := config.NewStore("")
	cfg.Update(map[string]any{"wahoo": true})
	m := mcu.NewClient("", true)
	m.Start()
	time.Sleep(50 * time.Millisecond)
	srv := NewServer(36898, cfg, m)
	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	c, err := net.DialTimeout("tcp", "127.0.0.1:36898", 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()

	_, resp, body := sendReq(t, c, MsgDiscoverServices, 1, nil)
	if resp != RespSuccess || len(body) != 80 || !bytes.Equal(body[64:], wahooService[:]) {
		t.Fatalf("services: resp=%d %x", resp, body)
	}
	_, resp, body = sendReq(t, c, MsgDiscoverCharacteristics, 2, wahooService[:])
	if resp != RespSuccess || len(body) != 16+2*17 {
		t.Fatalf("chars: resp=%d len=%d", resp, len(body))
	}
	_, resp, _ = sendReq(t, c, MsgEnableNotifications, 3, append(append([]byte{}, wahooControl[:]...), 1))
	if resp != RespSuccess {
		t.Fatalf("notify resp=%d", resp)
	}
	_, resp, _ = sendReq(t, c, MsgWriteCharacteristic, 4, append(append([]byte{}, wahooControl[:]...), 0x11, 0x58, 0x02))
	if resp != RespSuccess {
		t.Fatalf("write resp=%d", resp)
	}
	sendReq(t, c, MsgDiscoverServices, 5, nil) // wait until the write was handled
	if got := m.State().Incline; got != 6 {
		t.Fatalf("incline=%d want 6", got)
	}
}
