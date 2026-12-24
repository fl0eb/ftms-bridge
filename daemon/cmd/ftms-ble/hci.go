// ftms-ble: Bluetooth LE peripheral for the treadmill. It drives an ASUS
// USB-BT500 (RTL8761B) over usbfs and relays GATT to the ftms-bridge daemon,
// so all incline/speed rules stay in one place.
package main

import (
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"log"
	"sync"
	"time"
)

// Transport moves raw HCI traffic. Read methods return (nil, nil) on timeout.
type Transport interface {
	Command(packet []byte) error
	ReadEvent() ([]byte, error)
	ReadACL() ([]byte, error)
	WriteACL(packet []byte) error
	Reset() error
	Close()
}

var (
	commandTimeout = 5 * time.Second
	creditTimeout  = 2 * time.Second
)

type HCI struct {
	t      Transport
	cmdMu  sync.Mutex // one command at a time
	sendMu sync.Mutex // keeps the fragments of a frame together
	done   chan []byte
	want   chan uint16
	Events chan []byte // everything but command completion and flow control
	ACL    chan []byte
	Err    chan error
	quit   chan struct{}
	once   sync.Once
	wg     sync.WaitGroup

	credits chan struct{}
	mtu     int // controller ACL payload size
	total   int // controller ACL buffer count
	stalls  int // send buffer timeouts in a row, under sendMu
}

func NewHCI(t Transport) *HCI {
	h := &HCI{
		t: t, done: make(chan []byte, 1), want: make(chan uint16, 1),
		Events: make(chan []byte, 64), ACL: make(chan []byte, 64),
		Err: make(chan error, 1), quit: make(chan struct{}),
		credits: make(chan struct{}, 64), mtu: 27,
	}
	h.wg.Add(2)
	go h.eventLoop()
	go h.aclLoop()
	return h
}

func (h *HCI) fail(err error) {
	select {
	case h.Err <- err:
	default:
	}
}

func (h *HCI) Close() {
	h.once.Do(func() {
		close(h.quit)
		h.wg.Wait()
		h.t.Close()
	})
}

func (h *HCI) eventLoop() {
	defer h.wg.Done()
	var pending []byte
	var opcode uint16
	for {
		select {
		case <-h.quit:
			return
		default:
		}
		b, err := h.t.ReadEvent()
		if err != nil {
			h.fail(fmt.Errorf("read event: %w", err))
			return
		}
		pending = append(pending, b...)
		for len(pending) >= 2 && len(pending) >= 2+int(pending[1]) {
			e := append([]byte{}, pending[:2+int(pending[1])]...)
			pending = pending[len(e):]
			select {
			case opcode = <-h.want:
			default:
			}
			switch {
			case e[0] == 0x0E && len(e) >= 6: // Command Complete
				if binary.LittleEndian.Uint16(e[3:5]) == opcode {
					select {
					case h.done <- e[5:]:
					default:
					}
				}
			case e[0] == 0x0F && len(e) >= 6: // Command Status
			case e[0] == 0x13 && len(e) >= 3: // Number Of Completed Packets
				for i := 0; i < int(e[2]) && 7+4*i <= len(e); i++ {
					for n := binary.LittleEndian.Uint16(e[5+4*i:]); n > 0; n-- {
						h.giveCredit()
					}
				}
			default:
				select {
				case h.Events <- e:
				default:
					h.fail(errors.New("event queue full"))
				}
			}
		}
	}
}

func (h *HCI) aclLoop() {
	defer h.wg.Done()
	for {
		select {
		case <-h.quit:
			return
		default:
		}
		b, err := h.t.ReadACL()
		if err != nil {
			h.fail(fmt.Errorf("read acl: %w", err))
			return
		}
		if len(b) > 0 {
			select {
			case h.ACL <- b:
			case <-h.quit:
				return
			}
		}
	}
}

func (h *HCI) giveCredit() {
	select {
	case h.credits <- struct{}{}:
	default:
	}
}

func (h *HCI) resetCredits(n int) {
	for len(h.credits) > 0 {
		<-h.credits
	}
	for i := 0; i < n; i++ {
		h.giveCredit()
	}
}

// Command sends an HCI command and returns its return parameters (status first).
func (h *HCI) Command(op uint16, p []byte) ([]byte, error) {
	h.cmdMu.Lock()
	defer h.cmdMu.Unlock()
	for len(h.done) > 0 {
		<-h.done
	}
	for len(h.want) > 0 {
		<-h.want
	}
	h.want <- op
	if err := h.t.Command(append([]byte{byte(op), byte(op >> 8), byte(len(p))}, p...)); err != nil {
		return nil, fmt.Errorf("command %04x: %w", op, err)
	}
	select {
	case r := <-h.done:
		if len(r) == 0 || r[0] != 0 {
			return r, fmt.Errorf("command %04x status %x", op, r)
		}
		return r, nil
	case <-time.After(commandTimeout):
		return nil, fmt.Errorf("command %04x: no answer", op)
	}
}

// Send transmits one L2CAP frame on a connection, fragmented to the
// controller's buffer size.
func (h *HCI) Send(conn, cid uint16, payload []byte) error {
	h.sendMu.Lock()
	defer h.sendMu.Unlock()
	frame := make([]byte, 4, 4+len(payload))
	binary.LittleEndian.PutUint16(frame, uint16(len(payload)))
	binary.LittleEndian.PutUint16(frame[2:], cid)
	frame = append(frame, payload...)
	flags := uint16(0) // first, non-flushable
	for len(frame) > 0 {
		n := min(len(frame), h.mtu)
		select {
		case <-h.credits:
			h.stalls = 0
		case <-time.After(creditTimeout):
			// Most likely the "packets completed" event got lost.
			if h.stalls++; h.stalls > 2 {
				err := errors.New("controller stopped taking data")
				h.fail(err)
				return err
			}
			log.Printf("[ble] no send buffer freed, assuming the notice was lost")
			h.resetCredits(h.total)
			<-h.credits
		case <-h.quit:
			return errors.New("closed")
		}
		pkt := make([]byte, 4, 4+n)
		binary.LittleEndian.PutUint16(pkt, conn|flags<<12)
		binary.LittleEndian.PutUint16(pkt[2:], uint16(n))
		if err := h.t.WriteACL(append(pkt, frame[:n]...)); err != nil {
			h.fail(err)
			return err
		}
		frame = frame[n:]
		flags = 1 // continuation
	}
	return nil
}

// Disconnect ends a connection (answered by a Command Status event).
func (h *HCI) Disconnect(conn uint16) (int, error) {
	h.cmdMu.Lock()
	defer h.cmdMu.Unlock()
	return 0, h.t.Command([]byte{0x06, 0x04, 3, byte(conn), byte(conn >> 8), 0x13})
}

// Init loads the firmware if the chip is still on its ROM and configures LE.
func (h *HCI) Init(fw, cfg []byte) error {
	// the first answer can get lost, so ask again before giving up on the stick
	_, err := h.Command(0x0C03, nil)
	for i := 0; err != nil && i < 2; i++ {
		_, err = h.Command(0x0C03, nil)
	}
	if err != nil {
		return err
	}
	r, err := h.Command(0x1001, nil)
	if err != nil || len(r) < 9 {
		return fmt.Errorf("read version: %v", err)
	}
	if sub := binary.LittleEndian.Uint16(r[7:9]); sub == 0x8761 {
		rom, err := h.Command(0xFC6D, nil)
		if err != nil || len(rom) < 2 {
			return fmt.Errorf("read ROM version: %v", err)
		}
		img, err := patchImage(fw, cfg, rom[1])
		if err != nil {
			return err
		}
		log.Printf("[ble] loading firmware (ROM %d, %d bytes)", rom[1], len(img))
		if err := download(h, img); err != nil {
			return err
		}
		if _, err := h.Command(0x0C03, nil); err != nil {
			return err
		}
	}
	// default events plus LE Meta
	if _, err := h.Command(0x0C01, []byte{0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xBF, 0x3D}); err != nil {
		return err
	}
	// connection complete, update, features, long term key: no parameter requests
	if _, err := h.Command(0x2001, []byte{0x1F, 0, 0, 0, 0, 0, 0, 0}); err != nil {
		return err
	}
	b, err := h.Command(0x2002, nil) // LE Read Buffer Size
	if err != nil || len(b) < 4 {
		return fmt.Errorf("read buffer size: %v", err)
	}
	size, count := int(binary.LittleEndian.Uint16(b[1:3])), int(b[3])
	if size == 0 || count == 0 { // shared with BR/EDR
		b, err = h.Command(0x1005, nil)
		if err != nil || len(b) < 8 {
			return fmt.Errorf("read buffer size: %v", err)
		}
		size, count = int(binary.LittleEndian.Uint16(b[1:3])), int(binary.LittleEndian.Uint16(b[4:6]))
	}
	h.mtu = max(size, 27)
	h.total = min(max(count, 1), 64)
	h.resetCredits(h.total)
	return nil
}

// localName is what centrals see; main takes it from the bridge's config.
var localName = "FTMS Bridge"

// nameAddress is the static random address used with a name, little endian.
// Apple devices remember names by address, so a new name needs a new one.
func nameAddress(name string) (a [6]byte) {
	sum := sha256.Sum256([]byte(name))
	copy(a[:], sum[:])
	a[5] |= 0xC0 // marks a static random address
	return a
}

// Advertise sets the advertising data and starts connectable advertising.
func (h *HCI) Advertise() error {
	addr := nameAddress(localName)
	if _, err := h.Command(0x2005, addr[:]); err != nil {
		return err
	}
	params := []byte{0xA0, 0, 0xA0, 0, 0, 1 /* own address: random */, 0, 0, 0, 0, 0, 0, 0, 7, 0}
	if _, err := h.Command(0x2006, params); err != nil {
		return err
	}
	adv := []byte{2, 0x01, 0x06, 7, 0x03, 0x26, 0x18, 0x14, 0x18, 0x0D, 0x18}
	rsp := append([]byte{byte(len(localName) + 1), 0x09}, localName...)
	for op, d := range map[uint16][]byte{0x2008: adv, 0x2009: rsp} {
		data := make([]byte, 32)
		data[0] = byte(len(d))
		copy(data[1:], d)
		if _, err := h.Command(op, data); err != nil {
			return err
		}
	}
	return h.EnableAdvertising(true)
}

func (h *HCI) EnableAdvertising(on bool) error {
	v := byte(0)
	if on {
		v = 1
	}
	r, err := h.Command(0x200A, []byte{v})
	// 0x0C (command disallowed): it is in that state already
	if err != nil && len(r) > 0 && r[0] == 0x0C {
		return nil
	}
	return err
}
