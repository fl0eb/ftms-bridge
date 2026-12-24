package main

// The stick is read the way Linux's own Bluetooth driver does it: one request
// per endpoint stays queued until data arrives. Reading with a timeout instead
// cancels the request every second, which may add to the data toggle errors on
// the treadmill's USB controller. The cause of those is not known.

import (
	"encoding/binary"
	"errors"
	"syscall"
	"time"
	"unsafe"
)

// urb is struct usbdevfs_urb.
type urb struct {
	Type, Endpoint uint8
	Status         int32
	Flags          uint32
	Buffer         unsafe.Pointer
	BufferLength   int32
	ActualLength   int32
	StartFrame     int32
	Packets        int32
	ErrorCount     int32
	Signal         uint32
	UserContext    uintptr
}

const (
	urbInterrupt, urbBulk = 1, 3
	maxPacketEvent        = 16
	maxPacketACL          = 64
)

var (
	usbSubmit  = ioc(2, 10, unsafe.Sizeof(urb{}))
	usbDiscard = ioc(0, 11, 0)
	usbReap    = ioc(1, 13, unsafe.Sizeof(uintptr(0))) // without blocking
)

// packets puts HCI packets back together from USB transfers.
type packets struct {
	header int
	length func(h []byte) int // payload length from a complete header
	max    int                // the endpoint's packet size
	buf    []byte
}

func eventPackets() packets {
	return packets{header: 2, length: func(h []byte) int { return int(h[1]) }, max: maxPacketEvent}
}

func aclPackets() packets {
	return packets{header: 4, length: func(h []byte) int { return int(binary.LittleEndian.Uint16(h[2:])) }, max: maxPacketACL}
}

func (p *packets) add(chunk []byte) (out [][]byte) {
	p.buf = append(p.buf, chunk...)
	for len(p.buf) >= p.header {
		n := p.header + p.length(p.buf)
		if len(p.buf) < n {
			break
		}
		out = append(out, append([]byte{}, p.buf[:n]...))
		p.buf = p.buf[n:]
	}
	if len(chunk) < p.max { // a short transfer ends a packet: a rest is garbage
		p.buf = nil
	}
	return out
}

type result struct {
	data []byte
	err  error
}

// pipe is one IN endpoint with its queued request.
type pipe struct {
	req     *urb
	buf     []byte
	join    packets
	out     chan result
	pending bool
}

func newPipe(kind, ep uint8, join packets) *pipe {
	p := &pipe{buf: make([]byte, join.max), join: join, out: make(chan result, 64)}
	p.req = &urb{Type: kind, Endpoint: ep, Buffer: unsafe.Pointer(&p.buf[0]), BufferLength: int32(len(p.buf))}
	return p
}

func (u *usb) submit(p *pipe) error {
	_, err := u.ioctl(usbSubmit, unsafe.Pointer(p.req))
	p.pending = err == nil
	return err
}

// reap returns the pipe of one finished request, or nil if none is ready.
func (u *usb) reap() (*pipe, error) {
	done := new(uintptr)
	if _, err := u.ioctl(usbReap, unsafe.Pointer(done)); err != nil {
		if errors.Is(err, syscall.EAGAIN) {
			return nil, nil
		}
		return nil, err
	}
	for _, p := range u.pipes {
		if *done == uintptr(unsafe.Pointer(p.req)) {
			p.pending = false
			return p, nil
		}
	}
	return nil, nil
}

// wait blocks until a request has finished, at most ms milliseconds. It does
// not touch the queued requests.
func (u *usb) wait(ms int) {
	fds := struct {
		fd              int32
		events, revents int16
	}{fd: int32(u.fd), events: 0x4 /* POLLOUT */}
	syscall.Syscall(syscall.SYS_POLL, uintptr(unsafe.Pointer(&fds)), 1, uintptr(ms))
	if fds.revents&0x18 != 0 { // POLLERR, POLLHUP: don't spin
		time.Sleep(10 * time.Millisecond)
	}
}

func (u *usb) send(p *pipe, r result) {
	select {
	case p.out <- r:
	case <-u.stop:
	}
}

func (u *usb) readLoop() {
	defer u.wg.Done()
	for {
		select {
		case <-u.stop:
			return
		default:
		}
		u.wait(200)
		for {
			p, err := u.reap()
			if err != nil { // the stick is gone
				for _, p := range u.pipes {
					u.send(p, result{err: err})
				}
				return
			}
			if p == nil {
				break
			}
			u.finished(p)
		}
	}
}

func (u *usb) finished(p *pipe) {
	ep := uint32(p.req.Endpoint)
	var data [][]byte
	if p.req.Status != 0 {
		if err := u.recover(ep, syscall.Errno(-p.req.Status)); err != nil {
			u.send(p, result{err: err})
			return
		}
		p.join.buf = nil
	} else {
		u.errs.ok(ep)
		data = p.join.add(p.buf[:p.req.ActualLength])
	}
	// queue the next request before handing the data on
	err := u.submit(p)
	for _, d := range data {
		u.send(p, result{data: d})
	}
	if err != nil {
		u.send(p, result{err: err})
	}
}

// startReading queues both requests.
func (u *usb) startReading() error {
	u.stop = make(chan struct{})
	u.pipes = []*pipe{
		newPipe(urbInterrupt, epEvent, eventPackets()),
		newPipe(urbBulk, epACLIn, aclPackets()),
	}
	for _, p := range u.pipes {
		if err := u.submit(p); err != nil {
			return err
		}
	}
	u.wg.Add(1)
	go u.readLoop()
	return nil
}

// stopReading is the one place where queued requests are cancelled.
func (u *usb) stopReading() {
	u.stopOnce.Do(func() {
		close(u.stop)
		u.wg.Wait()
		for _, p := range u.pipes {
			if p.pending {
				u.ioctl(usbDiscard, unsafe.Pointer(p.req))
			}
		}
		for end := time.Now().Add(500 * time.Millisecond); time.Now().Before(end); {
			if !u.pipes[0].pending && !u.pipes[1].pending {
				return
			}
			if p, err := u.reap(); err != nil {
				return
			} else if p == nil {
				u.wait(50)
			}
		}
	})
}

// read hands out the next packet; nothing for a second returns no data, so the
// caller can look whether it should stop.
func (u *usb) read(p *pipe) ([]byte, error) {
	select {
	case r := <-p.out:
		return r.data, r.err
	case <-time.After(time.Second):
		return nil, nil
	}
}
