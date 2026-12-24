package main

import (
	"bytes"
	"encoding/binary"
	"log"
	"sync"
	"time"
)

const (
	propRead     = 0x02
	propWriteNR  = 0x04
	propWrite    = 0x08
	propNotify   = 0x10
	propIndicate = 0x20

	maxMTU = 247
)

// ATT error codes
const (
	errInvalidHandle = 0x01
	errReadDenied    = 0x02
	errWriteDenied   = 0x03
	errInvalidPDU    = 0x04
	errNotSupported  = 0x06
	errInvalidOffset = 0x07
	errNotFound      = 0x0A
	errUnlikely      = 0x0E
	errGroupType     = 0x10
)

type attr struct {
	typ   []byte // attribute type, little endian
	value []byte // fixed value
	full  [16]byte
	prop  byte // for characteristic values
	isVal bool
	cccd  uint16 // value handle this CCCD belongs to
	end   uint16 // group end for services
}

func le16(u uint16) []byte { return []byte{byte(u), byte(u >> 8)} }

// full16 is the DirCon form (big endian 128 bit) of a SIG UUID.
func full16(u uint16) [16]byte {
	return [16]byte{0, 0, byte(u >> 8), byte(u), 0, 0, 0x10, 0, 0x80, 0, 0, 0x80, 0x5F, 0x9B, 0x34, 0xFB}
}

func reverse(u [16]byte) []byte {
	out := make([]byte, 16)
	for i, b := range u {
		out[15-i] = b
	}
	return out
}

type table struct{ attrs []attr } // handle n is attrs[n-1]

func (t *table) add(a attr) uint16 { t.attrs = append(t.attrs, a); return uint16(len(t.attrs)) }

type chr struct {
	uuid  uint16
	prop  byte
	wahoo bool
	value []byte // served locally when set
}

func (t *table) service(uuid []byte, chars ...chr) {
	s := t.add(attr{typ: le16(0x2800), value: uuid})
	for _, c := range chars {
		full, short := full16(c.uuid), le16(c.uuid)
		if c.wahoo {
			full = wahoo(c.uuid)
			short = reverse(full)
		}
		valueHandle := uint16(len(t.attrs) + 2)
		decl := append(append([]byte{c.prop}, le16(valueHandle)...), short...)
		t.add(attr{typ: le16(0x2803), value: decl})
		t.add(attr{typ: short, full: full, prop: c.prop, isVal: true, value: c.value})
		if c.prop&(propNotify|propIndicate) != 0 {
			t.add(attr{typ: le16(0x2902), cccd: valueHandle})
		}
	}
	t.attrs[s-1].end = uint16(len(t.attrs))
}

func newTable(wahooService bool) *table {
	t := &table{}
	t.service(le16(0x1800),
		chr{uuid: 0x2A00, prop: propRead, value: []byte(localName)},
		chr{uuid: 0x2A01, prop: propRead, value: le16(0x0440)}) // running/walking sensor
	t.service(le16(0x1801))
	info := []chr{{uuid: 0x2A29, prop: propRead}, {uuid: 0x2A24, prop: propRead},
		{uuid: 0x2A25, prop: propRead}, {uuid: 0x2A26, prop: propRead}}
	if wahooService {
		info = append(info, chr{uuid: 0x2A27, prop: propRead})
	}
	t.service(le16(0x180A), info...)
	t.service(le16(0x1826),
		chr{uuid: 0x2ACC, prop: propRead}, chr{uuid: 0x2ACD, prop: propNotify},
		chr{uuid: 0x2AD3, prop: propRead | propNotify}, chr{uuid: 0x2AD4, prop: propRead},
		chr{uuid: 0x2AD5, prop: propRead}, chr{uuid: 0x2AD9, prop: propWrite | propIndicate},
		chr{uuid: 0x2ADA, prop: propNotify})
	t.service(le16(0x1814), chr{uuid: 0x2A53, prop: propNotify}, chr{uuid: 0x2A54, prop: propRead})
	t.service(le16(0x180D), chr{uuid: 0x2A37, prop: propNotify})
	if wahooService {
		t.addWahoo()
	}
	return t
}

// Backend is the daemon.
type Backend interface {
	Read([16]byte) ([]byte, error)
	Write([16]byte, []byte) error
	Subscribe([16]byte, bool) error
}

type link interface {
	Send(conn, cid uint16, payload []byte) error
}

// session is the GATT state of one connected central.
type session struct {
	t    *table
	conn uint16
	l    link
	be   Backend

	mu         sync.Mutex
	mtu        int
	cccd       map[uint16]uint16 // value handle -> CCCD value
	confirming bool              // an indication is unacknowledged
	since      time.Time         // when it was sent
	queue      [][]byte          // indications waiting

	partial []byte
}

func newSession(t *table, l link, conn uint16, be Backend) *session {
	return &session{t: t, l: l, conn: conn, be: be, mtu: 23, cccd: map[uint16]uint16{}}
}

// Feed takes one ACL packet and handles completed L2CAP frames.
func (s *session) Feed(pkt []byte) {
	if len(pkt) < 4 {
		return
	}
	head := binary.LittleEndian.Uint16(pkt)
	if head&0x0FFF != s.conn {
		return
	}
	data := pkt[4:]
	if (head>>12)&3 != 1 {
		s.partial = append([]byte{}, data...)
	} else if s.partial != nil {
		s.partial = append(s.partial, data...)
	}
	if len(s.partial) < 4 || len(s.partial) < 4+int(binary.LittleEndian.Uint16(s.partial)) {
		if len(s.partial) > 4096 {
			s.partial = nil
		}
		return
	}
	cid := binary.LittleEndian.Uint16(s.partial[2:])
	body := s.partial[4 : 4+int(binary.LittleEndian.Uint16(s.partial))]
	s.partial = nil
	switch cid {
	case 4:
		s.att(body)
	case 6: // Security Manager: pairing is not supported
		if len(body) > 0 && body[0] == 0x01 {
			s.l.Send(s.conn, 6, []byte{0x05, 0x05})
		}
	}
}

func (s *session) reply(b []byte) { s.l.Send(s.conn, 4, b) }

func (s *session) error(op byte, handle uint16, code byte) {
	s.reply([]byte{0x01, op, byte(handle), byte(handle >> 8), code})
}

func (s *session) read(h uint16) ([]byte, byte) {
	if h == 0 || int(h) > len(s.t.attrs) {
		return nil, errInvalidHandle
	}
	a := s.t.attrs[h-1]
	switch {
	case a.cccd != 0:
		s.mu.Lock()
		defer s.mu.Unlock()
		return le16(s.cccd[a.cccd]), 0
	case !a.isVal:
		return a.value, 0
	case a.prop&propRead == 0:
		return nil, errReadDenied
	case a.value != nil:
		return a.value, 0
	}
	v, err := s.be.Read(a.full)
	if err != nil {
		log.Printf("[ble] read handle %d: %v", h, err)
		return nil, errUnlikely
	}
	return v, 0
}

func (s *session) write(h uint16, v []byte, withoutResponse bool) byte {
	if h == 0 || int(h) > len(s.t.attrs) {
		return errInvalidHandle
	}
	a := s.t.attrs[h-1]
	if a.cccd != 0 {
		if len(v) < 2 {
			return errInvalidPDU
		}
		target := s.t.attrs[a.cccd-1]
		val := binary.LittleEndian.Uint16(v)
		s.mu.Lock()
		s.cccd[a.cccd] = val
		s.mu.Unlock()
		if target.value == nil {
			if err := s.be.Subscribe(target.full, val != 0); err != nil {
				log.Printf("[ble] subscribe handle %d: %v", a.cccd, err)
				return errUnlikely
			}
		}
		return 0
	}
	need := byte(propWrite)
	if withoutResponse {
		need = propWriteNR
	}
	if !a.isVal || a.prop&need == 0 {
		return errWriteDenied
	}
	if err := s.be.Write(a.full, v); err != nil {
		log.Printf("[ble] write handle %d: %v", h, err)
		return errUnlikely
	}
	return 0
}

// Notify forwards a daemon notification to the central if it subscribed.
func (s *session) Notify(u [16]byte, v []byte) {
	for i, a := range s.t.attrs {
		if !a.isVal || a.full != u {
			continue
		}
		h := uint16(i + 1)
		s.mu.Lock()
		on, mtu := s.cccd[h], s.mtu
		v = v[:min(len(v), mtu-3)]
		pdu := append(append([]byte{0x1B}, le16(h)...), v...)
		switch {
		case on&2 != 0 && a.prop&propIndicate != 0:
			pdu[0] = 0x1D
			if s.confirming {
				if len(s.queue) < 16 {
					s.queue = append(s.queue, pdu)
				}
				s.mu.Unlock()
				return
			}
			s.confirming, s.since = true, time.Now()
		case on&1 != 0 && a.prop&propNotify != 0:
		default:
			s.mu.Unlock()
			return
		}
		s.mu.Unlock()
		s.reply(pdu)
		return
	}
}

// expireConfirm gives up on a confirmation that never came, so the indications
// behind it are not held back for good.
func (s *session) expireConfirm(after time.Duration) {
	s.mu.Lock()
	old := s.confirming && time.Since(s.since) > after
	s.mu.Unlock()
	if old {
		s.att([]byte{0x1E})
	}
}

func (s *session) att(p []byte) {
	if len(p) == 0 {
		return
	}
	op := p[0]
	u16 := func(i int) uint16 { return binary.LittleEndian.Uint16(p[i:]) }
	s.mu.Lock()
	mtu := s.mtu
	s.mu.Unlock()

	switch op {
	case 0x02: // Exchange MTU
		if len(p) < 3 {
			break
		}
		s.mu.Lock()
		s.mtu = max(23, min(int(u16(1)), maxMTU))
		s.mu.Unlock()
		s.reply(append([]byte{0x03}, le16(maxMTU)...))
		return
	case 0x1E: // Handle Value Confirmation
		s.mu.Lock()
		var next []byte
		if len(s.queue) > 0 {
			next, s.queue = s.queue[0], s.queue[1:]
			s.since = time.Now()
		} else {
			s.confirming = false
		}
		s.mu.Unlock()
		if next != nil {
			s.reply(next)
		}
		return
	case 0x04, 0x06, 0x08, 0x10: // range requests
		if len(p) < 5 {
			break
		}
		start, end := u16(1), u16(3)
		if start == 0 || start > end {
			s.error(op, start, errInvalidHandle)
			return
		}
		s.rangeRequest(op, start, end, p, mtu)
		return
	case 0x0A, 0x0C: // Read, Read Blob
		if len(p) < 3 || (op == 0x0C && len(p) < 5) {
			break
		}
		h := u16(1)
		v, code := s.read(h)
		if code != 0 {
			s.error(op, h, code)
			return
		}
		if op == 0x0C {
			if int(u16(3)) > len(v) {
				s.error(op, h, errInvalidOffset)
				return
			}
			v = v[u16(3):]
		}
		s.reply(append([]byte{op + 1}, v[:min(len(v), mtu-1)]...))
		return
	case 0x12: // Write Request
		if len(p) < 3 {
			break
		}
		h := u16(1)
		// respond before the control point indication the write causes
		s.mu.Lock()
		held := s.confirming
		s.confirming, s.since = true, time.Now()
		s.mu.Unlock()
		code := s.write(h, p[3:], false)
		if code != 0 {
			s.error(op, h, code)
		} else {
			s.reply([]byte{0x13})
		}
		if !held {
			s.att([]byte{0x1E}) // release queued indications
		}
		return
	case 0x52: // Write Command
		if len(p) >= 3 {
			s.write(u16(1), p[3:], true)
		}
		return
	default:
		if op&0x40 == 0 {
			s.error(op, 0, errNotSupported)
		}
		return
	}
	s.error(op, 0, errInvalidPDU)
}

func (s *session) rangeRequest(op byte, start, end uint16, p []byte, mtu int) {
	var out []byte
	size := 0
	last := min(int(end), len(s.t.attrs))
	for h := int(start); h <= last; h++ {
		a := s.t.attrs[h-1]
		var entry []byte
		switch op {
		case 0x04: // Find Information
			entry = append(le16(uint16(h)), a.typ...)
		case 0x06: // Find By Type Value
			if len(p) < 7 || !bytes.Equal(a.typ, p[5:7]) || !bytes.Equal(a.value, p[7:]) {
				continue
			}
			groupEnd := a.end
			if groupEnd == 0 {
				groupEnd = uint16(h)
			}
			entry = append(le16(uint16(h)), le16(groupEnd)...)
		case 0x08, 0x10: // Read By Type, Read By Group Type
			if !bytes.Equal(a.typ, p[5:]) {
				continue
			}
			if op == 0x10 && a.end == 0 {
				continue
			}
			v, code := s.read(uint16(h))
			if code != 0 {
				if len(out) == 0 {
					s.error(op, uint16(h), code)
					return
				}
				h = last
				continue
			}
			entry = le16(uint16(h))
			limit := mtu - 4
			if op == 0x10 {
				entry = append(entry, le16(a.end)...)
				limit = mtu - 6
			}
			entry = append(entry, v[:min(len(v), limit)]...)
		}
		if entry == nil {
			continue
		}
		overhead := 2
		if op == 0x06 {
			overhead = 1
		}
		if size == 0 {
			size = len(entry)
		}
		if len(entry) != size || overhead+len(out)+len(entry) > mtu {
			break
		}
		out = append(out, entry...)
	}
	if op == 0x10 && !bytes.Equal(p[5:], le16(0x2800)) && !bytes.Equal(p[5:], le16(0x2801)) {
		s.error(op, start, errGroupType)
		return
	}
	if len(out) == 0 {
		s.error(op, start, errNotFound)
		return
	}
	switch op {
	case 0x04:
		format := byte(1)
		if size == 18 {
			format = 2
		}
		s.reply(append([]byte{0x05, format}, out...))
	case 0x06:
		s.reply(append([]byte{0x07}, out...))
	default:
		s.reply(append([]byte{op + 1, byte(size)}, out...))
	}
}
