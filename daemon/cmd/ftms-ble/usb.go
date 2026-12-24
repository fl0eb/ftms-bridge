package main

import (
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

const (
	vid, pid = "0b05", "190e"

	epEvent, epACLOut, epACLIn = 0x81, 0x02, 0x82
)

type ctrlTransfer struct {
	RequestType, Request uint8
	Value, Index, Length uint16
	Timeout              uint32
	Data                 unsafe.Pointer
}

type bulkTransfer struct {
	Ep, Len, Timeout uint32
	Data             unsafe.Pointer
}

func ioc(dir, nr, size uintptr) uintptr { return dir<<30 | size<<16 | 'U'<<8 | nr }

var (
	usbControl = ioc(3, 0, unsafe.Sizeof(ctrlTransfer{}))
	usbBulk    = ioc(3, 2, unsafe.Sizeof(bulkTransfer{}))
	usbClaim   = ioc(2, 15, 4)
	usbRelease = ioc(2, 16, 4)
	usbReset   = ioc(0, 20, 0)
	usbUnhalt  = ioc(2, 21, 4) // USBDEVFS_CLEAR_HALT
)

type usb struct {
	fd       int
	errs     readErrors
	pipes    []*pipe // events, ACL
	stop     chan struct{}
	stopOnce sync.Once
	wg       sync.WaitGroup
	lost     chan struct{}                                    // incoming data may be gone
	kernel   func(req uintptr, p unsafe.Pointer) (int, error) // nil: the real ioctl
}

func (u *usb) Lost() <-chan struct{} { return u.lost }

func (u *usb) ioctl(req uintptr, p unsafe.Pointer) (int, error) {
	if u.kernel != nil {
		return u.kernel(req, p)
	}
	n, _, e := syscall.Syscall(syscall.SYS_IOCTL, uintptr(u.fd), req, uintptr(p))
	if e != 0 {
		return 0, e
	}
	return int(n), nil
}

var errNoStick = errors.New("stick " + vid + ":" + pid + " not plugged in")

func openUSB() (*usb, error) {
	dirs, _ := filepath.Glob("/sys/bus/usb/devices/*")
	read := func(p string) string { b, _ := os.ReadFile(p); return strings.TrimSpace(string(b)) }
	for _, d := range dirs {
		if read(d+"/idVendor") != vid || read(d+"/idProduct") != pid {
			continue
		}
		bus, _ := strconv.Atoi(read(d + "/busnum"))
		dev, _ := strconv.Atoi(read(d + "/devnum"))
		fd, err := syscall.Open(fmt.Sprintf("/dev/bus/usb/%03d/%03d", bus, dev), syscall.O_RDWR|syscall.O_CLOEXEC, 0)
		if err != nil {
			return nil, err
		}
		u := &usb{fd: fd, lost: make(chan struct{}, 1)}
		iface := uint32(0)
		if _, err := u.ioctl(usbClaim, unsafe.Pointer(&iface)); err != nil {
			syscall.Close(fd)
			return nil, fmt.Errorf("claim interface: %w", err)
		}
		// After a cold boot the stick and the kernel can disagree about the
		// data toggle, and replies get lost. Clearing the endpoints resets both.
		for _, ep := range []uint32{epEvent, epACLIn, epACLOut} {
			if _, err := u.ioctl(usbUnhalt, unsafe.Pointer(&ep)); err != nil {
				log.Printf("[ble] clear endpoint 0x%02x: %v", ep, err)
			}
		}
		if err := u.startReading(); err != nil {
			u.Close()
			return nil, fmt.Errorf("start reading: %w", err)
		}
		return u, nil
	}
	return nil, errNoStick
}

func (u *usb) Command(b []byte) error {
	t := ctrlTransfer{RequestType: 0x20, Length: uint16(len(b)), Timeout: 3000, Data: unsafe.Pointer(&b[0])}
	_, err := u.ioctl(usbControl, unsafe.Pointer(&t))
	runtime.KeepAlive(b)
	return err
}

func (u *usb) bulk(ep uint32, b []byte, ms uint32) (int, error) {
	t := bulkTransfer{Ep: ep, Len: uint32(len(b)), Timeout: ms, Data: unsafe.Pointer(&b[0])}
	n, err := u.ioctl(usbBulk, unsafe.Pointer(&t))
	runtime.KeepAlive(b)
	return n, err
}

// recover keeps the link up over a single transfer error (the treadmill's USB
// controller reports a data toggle error now and then).
func (u *usb) recover(ep uint32, err error) error {
	if errors.Is(err, syscall.ENODEV) || !u.errs.tolerate(ep) {
		return err
	}
	log.Printf("[ble] usb read 0x%02x: %v; carrying on", ep, err)
	// Only a stalled endpoint is cleared. Like Linux's Bluetooth driver we just
	// ask again after other errors: clearing resets the stick's data toggle and
	// the treadmill's USB controller seems not to follow, so the errors repeat.
	if errors.Is(err, syscall.EPIPE) {
		e := ep
		u.ioctl(usbUnhalt, unsafe.Pointer(&e))
	}
	time.Sleep(20 * time.Millisecond)
	if ep == epACLIn {
		select {
		case u.lost <- struct{}{}:
		default:
		}
	}
	return nil
}

func (u *usb) ReadEvent() ([]byte, error) { return u.read(u.pipes[0]) }
func (u *usb) ReadACL() ([]byte, error)   { return u.read(u.pipes[1]) }

func (u *usb) WriteACL(b []byte) error {
	_, err := u.bulk(epACLOut, b, 3000)
	if err != nil && !errors.Is(err, syscall.ENODEV) {
		log.Printf("[ble] usb write: %v; trying once more", err)
		ep := uint32(epACLOut)
		u.ioctl(usbUnhalt, unsafe.Pointer(&ep))
		_, err = u.bulk(epACLOut, b, 3000)
	}
	return err
}

// Reset re-enumerates the stick's port after it stopped answering.
func (u *usb) Reset() error {
	u.stopReading()
	_, err := u.ioctl(usbReset, nil)
	return err
}

func (u *usb) Close() {
	u.stopReading()
	iface := uint32(0)
	u.ioctl(usbRelease, unsafe.Pointer(&iface))
	syscall.Close(u.fd)
}
