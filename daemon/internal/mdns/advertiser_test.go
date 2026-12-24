package mdns

import (
	"bytes"
	"net"
	"testing"

	"ftms-bridge/internal/config"
)

func TestDotStaysInOneLabel(t *testing.T) {
	name, _, _, _ := identityFor(config.Config{Wahoo: true, Name: "MAXXUS RunMaxx 7.4"}, "02:00:00:00:00:01")
	got := encodeName(name + "._x.local.")
	want := "\x1cKICKR RUN MAXXUS RunMaxx 7.4\x02_x\x05local\x00"
	if string(got) != want {
		t.Fatalf("%q", got)
	}
}

func TestNoWahooIdentityWhenOff(t *testing.T) {
	c := config.Default()
	instance, host, mac, serial := identityFor(c, "02:00:00:00:00:01")
	pkt := bytes.ToLower(buildAnnouncementPacket(c, net.IPv4(1, 2, 3, 4), instance, host, mac, serial, 36866))
	for _, s := range []string{"kickr", "a026ee0e", "wkr-"} {
		if bytes.Contains(pkt, []byte(s)) {
			t.Errorf("announcement contains %q", s)
		}
	}
}
