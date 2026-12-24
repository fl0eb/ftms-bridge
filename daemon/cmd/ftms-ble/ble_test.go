package main

import (
	"bytes"
	"encoding/binary"
	"os"
	"sync"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"ftms-bridge/internal/config"
	"ftms-bridge/internal/dircon"
	"ftms-bridge/internal/mcu"
)

// fake is a controller: it answers commands and records sent ACL data.
type fake struct {
	ev, aclIn, out chan []byte
	mu             sync.Mutex
	patched        bool
	ops            []uint16
	frags          int
	resets         int
	rsp            []byte // last scan response data
	refuseAdv      bool
	// faults
	mute         bool // no command is answered
	noCredits    bool // sent data is never reported as completed
	linkGone     bool // Read RSSI says the connection does not exist
	unplugged    bool
	addr, params []byte
}

func newFake() *fake {
	return &fake{ev: make(chan []byte, 512), aclIn: make(chan []byte, 64), out: make(chan []byte, 256)}
}

func (f *fake) Command(p []byte) error {
	op := binary.LittleEndian.Uint16(p)
	f.mu.Lock()
	f.ops = append(f.ops, op)
	if f.mute {
		f.mu.Unlock()
		return nil
	}
	ret := []byte{0}
	switch op {
	case 0x1405:
		if f.linkGone {
			ret = []byte{0x02}
		}
	case 0x200A:
		if f.refuseAdv {
			ret = []byte{0x0C}
		}
	case 0x2005:
		f.addr = append([]byte{}, p[3:]...)
	case 0x2006:
		f.params = append([]byte{}, p[3:]...)
	case 0x2009:
		f.rsp = append([]byte{}, p[3:]...)
	case 0x1001:
		sub := []byte{0x61, 0x87}
		if f.patched {
			sub = []byte{0x22, 0xd9}
		}
		ret = append([]byte{0, 10, 0x0b, 0, 10, 0x5d, 0}, sub...)
	case 0xFC6D:
		ret = []byte{0, 1}
	case 0xFC20:
		f.frags++
		f.patched = p[3]&0x80 != 0
	case 0x2002:
		ret = []byte{0, 251, 0, 8}
	case 0x1009:
		ret = []byte{0, 1, 2, 3, 4, 5, 6}
	}
	f.mu.Unlock()
	f.ev <- append([]byte{0x0E, byte(3 + len(ret)), 1, p[0], p[1]}, ret...)
	return nil
}

func (f *fake) read(c chan []byte) ([]byte, error) {
	select {
	case b := <-c:
		return b, nil
	case <-time.After(20 * time.Millisecond):
		return nil, nil
	}
}
func (f *fake) ReadEvent() ([]byte, error) {
	f.mu.Lock()
	gone := f.unplugged
	f.mu.Unlock()
	if gone {
		return nil, syscall.ENODEV
	}
	return f.read(f.ev)
}
func (f *fake) ReadACL() ([]byte, error) { return f.read(f.aclIn) }
func (f *fake) WriteACL(b []byte) error {
	f.out <- append([]byte{}, b...)
	f.mu.Lock()
	silent := f.noCredits
	f.mu.Unlock()
	if !silent {
		f.ev <- []byte{0x13, 5, 1, 0x40, 0, 1, 0} // completed
	}
	return nil
}
func (f *fake) Reset() error { f.resets++; return nil }
func (f *fake) Close()       {}

func (f *fake) send(att ...byte) {
	p := []byte{0x40, 0x20, 0, 0, 0, 0, 4, 0}
	binary.LittleEndian.PutUint16(p[2:], uint16(4+len(att)))
	binary.LittleEndian.PutUint16(p[4:], uint16(len(att)))
	f.aclIn <- append(p, att...)
}

// next returns the next ATT PDU, skipping the opcodes in skip.
func (f *fake) next(t *testing.T, skip ...byte) []byte {
	t.Helper()
	for {
		select {
		case b := <-f.out:
			if a := b[8:]; !bytes.Contains(skip, a[:1]) {
				return a
			}
		case <-time.After(3 * time.Second):
			t.Fatal("no ATT packet")
		}
	}
}

func (f *fake) connect() {
	f.ev <- []byte{0x3E, 18, 0x01, 0, 0x40, 0, 1, 0, 1, 2, 3, 4, 5, 6, 24, 0, 0, 0, 0x2a, 0}
	time.Sleep(200 * time.Millisecond)
}

func TestPeripheral(t *testing.T) {
	cfg := config.NewStore("")
	cfg.Update(map[string]any{"wahoo": true})
	m := mcu.NewClient("", true)
	m.Start()
	time.Sleep(50 * time.Millisecond)
	if err := dircon.NewServer(26896, cfg, m).Start(); err != nil {
		t.Fatal(err)
	}

	f := newFake()
	stop := make(chan os.Signal, 1)
	done := make(chan error)
	set := readSettings("")
	set.Wahoo = true
	go func() { done <- run(f, "127.0.0.1:26896", stop, set, func() settings { return set }) }()
	time.Sleep(500 * time.Millisecond)
	f.mu.Lock()
	frags, patched := f.frags, f.patched
	f.mu.Unlock()
	if frags == 0 || !patched {
		t.Fatalf("firmware not loaded: %d fragments", frags)
	}
	f.connect()

	f.send(0x02, 247, 0)
	if r := f.next(t); r[0] != 0x03 {
		t.Fatalf("mtu %x", r)
	}

	// discover all primary services, as a central does
	var services, start = 0, uint16(1)
	for {
		f.send(0x10, byte(start), byte(start>>8), 0xFF, 0xFF, 0x00, 0x28)
		r := f.next(t, 0x1B)
		if r[0] == 0x01 {
			break
		}
		size := int(r[1])
		for off := 2; off+size <= len(r); off += size {
			services++
			start = binary.LittleEndian.Uint16(r[off+2:]) + 1
		}
	}
	if services != 7 {
		t.Fatalf("services=%d", services)
	}

	tbl := newTable(true)
	handle := func(u [16]byte) (uint16, uint16) {
		for i, a := range tbl.attrs {
			if a.isVal && a.full == u {
				return uint16(i + 1), uint16(i + 2)
			}
		}
		t.Fatalf("no characteristic %x", u)
		return 0, 0
	}
	// every characteristic served by the daemon must be readable if declared so
	for i, a := range tbl.attrs {
		if a.isVal && a.prop&propRead != 0 {
			f.send(0x0A, byte(i+1), 0)
			if r := f.next(t, 0x1B); r[0] != 0x0B {
				t.Errorf("read %x: %x", a.full, r)
			}
		}
	}

	_, cccd := handle(wahoo(0xE03E))
	f.send(0x12, byte(cccd), 0, 2, 0)
	if r := f.next(t); r[0] != 0x13 {
		t.Fatalf("cccd %x", r)
	}
	h, _ := handle(wahoo(0xE03E))
	f.send(0x12, byte(h), 0, 0x11, 0x58, 0x02) // 6 %
	if r := f.next(t); r[0] != 0x13 {
		t.Fatalf("wahoo write %x", r)
	}
	time.Sleep(100 * time.Millisecond) // the daemon acks before it applies
	if got := m.State().Incline; got != 6 {
		t.Fatalf("incline=%d want 6", got)
	}

	// FTMS control point: write response first, then the indication
	cp, cpCCCD := handle(full16(0x2AD9))
	f.send(0x12, byte(cpCCCD), 0, 2, 0)
	f.next(t)
	f.send(0x12, byte(cp), 0, 0x00)
	if r := f.next(t); r[0] != 0x13 {
		t.Fatalf("want write response, got %x", r)
	}
	if r := f.next(t); r[0] != 0x1D || !bytes.Equal(r[3:], []byte{0x80, 0, 1}) {
		t.Fatalf("indication %x", r)
	}
	f.send(0x1E)

	// treadmill data notifications arrive once subscribed
	_, td := handle(full16(0x2ACD))
	f.send(0x12, byte(td), 0, 1, 0)
	f.next(t)
	if r := f.next(t); r[0] != 0x1B {
		t.Fatalf("notification %x", r)
	}

	// disconnect: advertising again, and a new central starts clean
	f.ev <- []byte{0x05, 4, 0, 0x40, 0, 0x13}
	time.Sleep(200 * time.Millisecond)
	f.connect()
	f.send(0x0A, byte(cpCCCD), 0)
	if r := f.next(t); !bytes.Equal(r, []byte{0x0B, 0, 0}) {
		t.Fatalf("cccd after reconnect %x", r)
	}

	stop <- syscall.SIGTERM
	if err := <-done; err != errStop {
		t.Fatal(err)
	}
}

func TestSecondControllerIsIgnored(t *testing.T) {
	cfg := config.NewStore("")
	cfg.Update(map[string]any{"wahoo": true})
	m := mcu.NewClient("", true)
	m.Start()
	time.Sleep(50 * time.Millisecond)
	if err := dircon.NewServer(36896, cfg, m).Start(); err != nil {
		t.Fatal(err)
	}
	a, _ := dialDircon("127.0.0.1:36896", func([16]byte, []byte) {})
	b, _ := dialDircon("127.0.0.1:36896", func([16]byte, []byte) {})
	set := func(d *daemonConn, pct int, want int) {
		t.Helper()
		if err := d.Write(wahoo(0xE03E), []byte{0x11, byte(pct * 100), byte(pct * 100 >> 8)}); err != nil {
			t.Fatal(err)
		}
		time.Sleep(50 * time.Millisecond)
		if got := m.State().Incline; got != want {
			t.Fatalf("incline=%d want %d", got, want)
		}
	}
	set(a, 4, 4)
	set(b, 9, 4)
	a.Close()
	time.Sleep(50 * time.Millisecond)
	set(b, 9, 9)
}

func TestNoWahooAttributesWhenOff(t *testing.T) {
	w := wahoo(0xEE0E)
	for _, a := range newTable(false).attrs {
		if bytes.Equal(a.value, reverse(w)) || (a.isVal && a.full[0] == 0xA0 && a.full[1] == 0x26) {
			t.Fatal("Wahoo attribute in table")
		}
	}
}

func TestLongNameStillAdvertises(t *testing.T) {
	old := localName
	defer func() { localName = old }()
	localName = config.Config{Name: "abcdefghijklmnopqrstuvwxyzABC", Wahoo: true}.AdvertisedName()
	f := newFake()
	h := NewHCI(f)
	defer h.Close()
	if err := h.Advertise(); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	// data length, then one "complete local name" element within 31 bytes
	if len(f.rsp) != 32 || f.rsp[0] > 31 || string(f.rsp[3:1+f.rsp[0]]) != localName {
		t.Fatalf("scan response % x", f.rsp)
	}
}

func TestAddressFollowsName(t *testing.T) {
	a, b := nameAddress("KICKR RUN x"), nameAddress("x")
	if a == b || a != nameAddress("KICKR RUN x") || a[5]&0xC0 != 0xC0 {
		t.Fatal(a, b)
	}
	f := newFake()
	h := NewHCI(f)
	defer h.Close()
	if err := h.Advertise(); err != nil {
		t.Fatal(err)
	}
	want := nameAddress(localName)
	f.mu.Lock()
	defer f.mu.Unlock()
	if !bytes.Equal(f.addr, want[:]) || f.params[5] != 1 {
		t.Fatalf("addr % x params % x", f.addr, f.params)
	}
}

func TestAlreadyAdvertisingIsNotAFailure(t *testing.T) {
	f := newFake()
	f.refuseAdv = true
	h := NewHCI(f)
	defer h.Close()
	if err := h.EnableAdvertising(true); err != nil {
		t.Fatal(err)
	}
}

func TestReadErrorsAreBounded(t *testing.T) {
	var r readErrors
	for i := 0; i < maxReadErrors; i++ {
		if !r.tolerate(1) {
			t.Fatal("gave up early")
		}
	}
	if r.tolerate(1) {
		t.Fatal("never gives up")
	}
	r.ok(1)
	if !r.tolerate(1) {
		t.Fatal("count not reset")
	}
}

func TestPacketsFromTransfers(t *testing.T) {
	p := eventPackets()
	ev := append([]byte{0x0E, 30}, bytes.Repeat([]byte{7}, 30)...) // two full transfers
	if got := p.add(ev[:16]); got != nil {
		t.Fatal("early", got)
	}
	if got := p.add(ev[16:]); len(got) != 1 || !bytes.Equal(got[0], ev) {
		t.Fatalf("event % x", got)
	}
	if got := p.add([]byte{0x0E, 1, 9}); len(got) != 1 {
		t.Fatal("short event")
	}
	p.add([]byte{0x0E, 9, 1}) // cut off: dropped, not glued to the next one
	if got := p.add([]byte{0x0E, 1, 9}); len(got) != 1 || len(got[0]) != 3 {
		t.Fatalf("after garbage % x", got)
	}
	a := aclPackets()
	acl := append([]byte{0x40, 0x20, 100, 0}, bytes.Repeat([]byte{5}, 100)...)
	a.add(acl[:64])
	if got := a.add(acl[64:]); len(got) != 1 || !bytes.Equal(got[0], acl) {
		t.Fatalf("acl % x", got)
	}
}

func TestURBLayout(t *testing.T) {
	want := uintptr(44)
	if unsafe.Sizeof(uintptr(0)) == 8 {
		want = 56
	}
	if got := unsafe.Sizeof(urb{}); got != want {
		t.Fatalf("urb is %d bytes, the kernel's is %d", got, want)
	}
}
