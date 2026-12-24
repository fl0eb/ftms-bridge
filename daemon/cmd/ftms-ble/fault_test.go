package main

import (
	"errors"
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

var (
	faultOnce sync.Once
	faultMCU  *mcu.Client
)

// start runs the peripheral against a fake stick with short timeouts.
func start(t *testing.T) (*fake, chan error, chan os.Signal) {
	faultOnce.Do(func() {
		cfg := config.NewStore("")
		cfg.Update(map[string]any{"wahoo": true})
		faultMCU = mcu.NewClient("", true)
		faultMCU.Start()
		if err := dircon.NewServer(26897, cfg, faultMCU).Start(); err != nil {
			panic(err)
		}
	})
	healthEvery, commandTimeout, creditTimeout = 150*time.Millisecond, 100*time.Millisecond, 100*time.Millisecond
	strayAfter, deafAfter, confirmTimeout = 50*time.Millisecond, 100*time.Millisecond, 100*time.Millisecond
	f, stop, done := newFake(), make(chan os.Signal, 1), make(chan error, 1)
	set := readSettings("")
	finished := make(chan struct{})
	go func() {
		done <- run(f, "127.0.0.1:26897", stop, set, func() settings { return set })
		close(finished)
	}()
	t.Cleanup(func() {
		select {
		case stop <- os.Interrupt:
		default:
		}
		<-finished
	})
	time.Sleep(200 * time.Millisecond)
	return f, done, stop
}

func (f *fake) count(op uint16) (n int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, o := range f.ops {
		if o == op {
			n++
		}
	}
	return n
}

func (f *fake) set(fn func()) { f.mu.Lock(); fn(); f.mu.Unlock() }

func stillRunning(t *testing.T, done chan error) {
	t.Helper()
	select {
	case err := <-done:
		t.Fatalf("restarted the stick: %v", err)
	default:
	}
}

func ends(t *testing.T, done chan error) error {
	t.Helper()
	select {
	case err := <-done:
		return err
	case <-time.After(5 * time.Second):
		t.Fatal("did not notice")
		return nil
	}
}

func TestLostDisconnectEvent(t *testing.T) {
	f, done, _ := start(t)
	f.connect()
	f.send(0x02, 247, 0)
	before := f.count(0x200A)
	f.set(func() { f.linkGone = true }) // and no event says so
	time.Sleep(500 * time.Millisecond)
	if f.count(0x200A) <= before {
		t.Fatal("stayed invisible")
	}
	stillRunning(t, done)
}

func TestLostCompletedEvents(t *testing.T) {
	f, done, _ := start(t)
	f.connect()
	f.set(func() { f.noCredits = true })
	for i := 0; i < 10; i++ { // more than the 8 buffers
		f.send(0x0A, 3, 0)
		f.next(t)
	}
	f.set(func() { f.noCredits = false })
	stillRunning(t, done)
}

func TestMissedConnectEvent(t *testing.T) {
	f, done, _ := start(t)
	f.send(0x02, 247, 0) // data, but no connection known
	time.Sleep(100 * time.Millisecond)
	f.send(0x02, 247, 0)
	time.Sleep(200 * time.Millisecond)
	if f.count(0x0406) == 0 {
		t.Fatal("unknown link not dropped")
	}
	stillRunning(t, done)
}

func TestSilentStick(t *testing.T) {
	f, done, _ := start(t)
	f.set(func() { f.mute = true })
	if err := ends(t, done); err == nil || f.resets != 1 {
		t.Fatal(err, f.resets)
	}
}

func TestOneLostAnswerDoesNotReset(t *testing.T) {
	f, done, _ := start(t)
	f.set(func() { f.mute = true })
	time.Sleep(150 * time.Millisecond)
	f.set(func() { f.mute = false })
	time.Sleep(500 * time.Millisecond)
	stillRunning(t, done)
}

func TestDataNeverArrives(t *testing.T) {
	f, done, _ := start(t)
	for i := 0; i < 2; i++ {
		f.connect()
		f.ev <- []byte{0x05, 4, 0, 0x40, 0, 0x13}
		time.Sleep(50 * time.Millisecond)
	}
	if err := ends(t, done); err == nil {
		t.Fatal("no restart")
	}
}

func TestUnplug(t *testing.T) {
	f, done, _ := start(t)
	f.set(func() { f.unplugged = true })
	if err := ends(t, done); !errors.Is(err, syscall.ENODEV) {
		t.Fatal(err)
	}
}

func TestNothingMovesByItself(t *testing.T) {
	f, _, _ := start(t)
	before := faultMCU.State()
	f.connect()
	f.set(func() { f.linkGone = true })
	time.Sleep(400 * time.Millisecond)
	if after := faultMCU.State(); after.Speed != before.Speed || after.Incline != before.Incline {
		t.Fatalf("%+v -> %+v", before, after)
	}
}

func TestBackoff(t *testing.T) {
	var b backoff
	bad := errors.New("x")
	var got []time.Duration
	for i := 0; i < 7; i++ {
		got = append(got, b.after(bad, time.Second))
	}
	if got[0] != 3*time.Second || got[1] != 6*time.Second || got[6] != time.Minute {
		t.Fatal(got)
	}
	if d := b.after(bad, time.Hour); d != 3*time.Second {
		t.Fatal(d)
	}
}

// kernel stands in for usbfs: it holds queued requests until the test
// completes them.
type kernel struct {
	mu        sync.Mutex
	queued    map[uint8]*urb
	ready     []*urb
	discards  int
	unhalts   int
	unplugged bool
}

func (k *kernel) ioctl(req uintptr, p unsafe.Pointer) (int, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	switch req {
	case usbUnhalt:
		k.unhalts++
	case usbSubmit:
		r := (*urb)(p)
		if k.queued[r.Endpoint] != nil {
			return 0, syscall.EBUSY
		}
		k.queued[r.Endpoint] = r
	case usbDiscard:
		k.discards++
		r := (*urb)(p)
		delete(k.queued, r.Endpoint)
		r.Status = -int32(syscall.ENOENT)
		k.ready = append(k.ready, r)
	case usbReap:
		if len(k.ready) > 0 {
			*(*uintptr)(p) = uintptr(unsafe.Pointer(k.ready[0]))
			k.ready = k.ready[1:]
			return 0, nil
		}
		if k.unplugged {
			return 0, syscall.ENODEV
		}
		return 0, syscall.EAGAIN
	}
	return 0, nil
}

func (k *kernel) complete(ep uint8, status syscall.Errno, data []byte) {
	for i := 0; i < 200; i++ {
		k.mu.Lock()
		if r := k.queued[ep]; r != nil {
			delete(k.queued, ep)
			r.Status, r.ActualLength = -int32(status), int32(len(data))
			copy(unsafe.Slice((*byte)(r.Buffer), r.BufferLength), data)
			k.ready = append(k.ready, r)
			k.mu.Unlock()
			return
		}
		k.mu.Unlock()
		time.Sleep(5 * time.Millisecond)
	}
	panic("nothing queued")
}

func TestQueuedReads(t *testing.T) {
	k := &kernel{queued: map[uint8]*urb{}}
	u := &usb{fd: -1, lost: make(chan struct{}, 1), kernel: k.ioctl}
	if err := u.startReading(); err != nil {
		t.Fatal(err)
	}
	// idle: nothing is cancelled
	if b, err := u.ReadEvent(); b != nil || err != nil || k.discards != 0 {
		t.Fatal(b, err, k.discards)
	}
	ev := []byte{0x0E, 1, 7}
	k.complete(epEvent, 0, ev)
	if b, err := u.ReadEvent(); string(b) != string(ev) || err != nil {
		t.Fatal(b, err)
	}
	// a data toggle error: carry on, and say that data may be gone
	k.complete(epACLIn, syscall.EPROTO, nil)
	select {
	case <-u.Lost():
	case <-time.After(time.Second):
		t.Fatal("loss not reported")
	}
	k.complete(epACLIn, 0, []byte{0x40, 0x20, 1, 0, 9})
	if b, err := u.ReadACL(); len(b) != 5 || err != nil {
		t.Fatal(b, err)
	}
	k.mu.Lock()
	cleared := k.unhalts
	k.mu.Unlock()
	if cleared != 0 {
		t.Fatal("cleared the endpoint after a toggle error")
	}
	k.complete(epEvent, syscall.EPIPE, nil)
	k.complete(epEvent, 0, ev)
	if b, err := u.ReadEvent(); string(b) != string(ev) || err != nil {
		t.Fatal(b, err)
	}
	if k.unhalts != 1 {
		t.Fatal("stall not cleared", k.unhalts)
	}
	u.stopReading()
	if k.discards != 2 || len(k.ready) != 0 {
		t.Fatalf("discards=%d left=%d", k.discards, len(k.ready))
	}
	// unplugged
	k = &kernel{queued: map[uint8]*urb{}}
	u = &usb{fd: -1, lost: make(chan struct{}, 1), kernel: k.ioctl}
	if err := u.startReading(); err != nil {
		t.Fatal(err)
	}
	k.mu.Lock()
	k.unplugged = true
	k.mu.Unlock()
	if _, err := u.ReadEvent(); !errors.Is(err, syscall.ENODEV) {
		t.Fatal(err)
	}
	u.stopReading()
}
