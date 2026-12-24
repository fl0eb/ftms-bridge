package dircon

import (
	"encoding/binary"
	"io"
	"log"
	"net"
	"sync"
	"time"

	"ftms-bridge/internal/config"
	"ftms-bridge/internal/ftms"
	"ftms-bridge/internal/mcu"
)

const (
	Version = 0x01

	MsgDiscoverServices        = 0x01
	MsgDiscoverCharacteristics = 0x02
	MsgReadCharacteristic      = 0x03
	MsgWriteCharacteristic     = 0x04
	MsgEnableNotifications     = 0x05
	MsgUnsolicitedNotification = 0x06

	RespSuccess               = 0x00
	RespUnknownService        = 0x02
	RespUnknownCharacteristic = 0x03
	RespOpNotSupported        = 0x04
	RespUnexpectedError       = 0x05
	RespRequest               = 0xFF

	PropRead   = 0x01
	PropWrite  = 0x02
	PropNotify = 0x04 // also used for BLE Indicate: Zwift did not subscribe when 0x08 was set instead
)

// FullUUID16 encodes a 16-bit Bluetooth SIG UUID into the 16-byte Base UUID:
// 0000XXXX-0000-1000-8000-00805F9B34FB
func FullUUID16(u uint16) [16]byte {
	var out [16]byte
	out[2] = byte(u >> 8)
	out[3] = byte(u & 0xFF)
	copy(out[4:], []byte{0x00, 0x00, 0x10, 0x00, 0x80, 0x00, 0x00, 0x80, 0x5F, 0x9B, 0x34, 0xFB})
	return out
}

func ParseUUID16(b []byte) (uint16, bool) {
	if len(b) < 16 {
		return 0, false
	}
	return binary.BigEndian.Uint16(b[2:4]), true
}

type clientConn struct {
	conn   net.Conn
	wmu    sync.Mutex
	subMu  sync.RWMutex
	notify map[uint16]bool
}

func (cc *clientConn) writePacket(id, seq, resp byte, payload []byte) error {
	hdr := make([]byte, 6+len(payload))
	hdr[0] = Version
	hdr[1] = id
	hdr[2] = seq
	hdr[3] = resp
	binary.BigEndian.PutUint16(hdr[4:6], uint16(len(payload)))
	copy(hdr[6:], payload)

	cc.wmu.Lock()
	defer cc.wmu.Unlock()
	_ = cc.conn.SetWriteDeadline(time.Now().Add(15 * time.Second))
	_, err := cc.conn.Write(hdr)
	return err
}

func (cc *clientConn) sendNotify(charUUID uint16, value []byte) error {
	cc.subMu.RLock()
	ok := cc.notify[charUUID]
	cc.subMu.RUnlock()
	if !ok {
		return nil
	}
	u := FullUUID16(charUUID)
	payload := make([]byte, 16+len(value))
	copy(payload[:16], u[:])
	copy(payload[16:], value)
	return cc.writePacket(MsgUnsolicitedNotification, 0x00, RespSuccess, payload)
}

type Server struct {
	port  int
	cfg   *config.Store
	mcu   *mcu.Client
	ln    net.Listener
	mu    sync.RWMutex
	conns map[*clientConn]struct{}

	ownerMu sync.Mutex
	owner   *clientConn
	ownerAt time.Time
}

func NewServer(port int, cfg *config.Store, m *mcu.Client) *Server {
	return &Server{
		port:  port,
		cfg:   cfg,
		mcu:   m,
		conns: make(map[*clientConn]struct{}),
	}
}

// ownerHold is how long a silent controller keeps incline/speed control.
const ownerHold = 10 * time.Second

// claim makes cc the only client that may move the treadmill (Wi-Fi and
// Bluetooth can be connected at once).
func (s *Server) claim(cc *clientConn) bool {
	s.ownerMu.Lock()
	defer s.ownerMu.Unlock()
	if s.owner != nil && s.owner != cc && time.Since(s.ownerAt) < ownerHold {
		s.mu.RLock()
		_, alive := s.conns[s.owner]
		s.mu.RUnlock()
		if alive {
			return false
		}
	}
	if s.owner != cc {
		log.Printf("[ctl] %s now controls the treadmill", cc.conn.RemoteAddr())
	}
	s.owner, s.ownerAt = cc, time.Now()
	return true
}

// loopback clients are the Bluetooth process, all others come over Wi-Fi.
func loopback(c net.Conn) bool {
	a, ok := c.RemoteAddr().(*net.TCPAddr)
	return ok && a.IP.IsLoopback()
}

func allowed(c config.Config, conn net.Conn) bool {
	if loopback(conn) {
		return c.Bluetooth
	}
	return c.WiFi
}

// DropClients makes every client reconnect, so it sees changed settings.
func (s *Server) DropClients() {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for cc := range s.conns {
		_ = cc.conn.Close()
	}
}

// Clients returns how many apps are connected over Wi-Fi and Bluetooth.
func (s *Server) Clients() (wifi, bluetooth int) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for cc := range s.conns {
		if loopback(cc.conn) {
			bluetooth++
		} else {
			wifi++
		}
	}
	return wifi, bluetooth
}

func (s *Server) ClientCount() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.conns)
}

func (s *Server) Start() error {
	ln, err := net.Listen("tcp", ":"+itoa(s.port))
	if err != nil {
		return err
	}
	s.ln = ln
	log.Printf("[dircon] listening on TCP :%d", s.port)
	go s.acceptLoop()
	go s.notifyLoop()
	return nil
}

func (s *Server) acceptLoop() {
	for {
		c, err := s.ln.Accept()
		if err != nil {
			return
		}
		if !allowed(s.cfg.Get(), c) {
			_ = c.Close()
			continue
		}
		if tc, ok := c.(*net.TCPConn); ok {
			_ = tc.SetNoDelay(true)
			_ = tc.SetKeepAlive(true)
			_ = tc.SetKeepAlivePeriod(5 * time.Second)
		}
		cc := &clientConn{
			conn:   c,
			notify: make(map[uint16]bool),
		}
		s.mu.Lock()
		s.conns[cc] = struct{}{}
		s.mu.Unlock()
		log.Printf("[dircon] app connected from %s", c.RemoteAddr())
		go s.handleClient(cc)
	}
}

func (s *Server) handleClient(cc *clientConn) {
	var discErr error
	defer func() {
		_ = cc.conn.Close()
		s.mu.Lock()
		delete(s.conns, cc)
		s.mu.Unlock()
		log.Printf("[dircon] client disconnected: %s (reason=%v)", cc.conn.RemoteAddr(), discErr)
	}()

	hdr := make([]byte, 6)
	for {
		if _, err := io.ReadFull(cc.conn, hdr); err != nil {
			discErr = err
			return
		}
		if hdr[0] != Version {
			discErr = io.ErrUnexpectedEOF
			return
		}
		msgID := hdr[1]
		seq := hdr[2]
		plen := int(binary.BigEndian.Uint16(hdr[4:6]))
		if plen > 4096 {
			discErr = io.ErrShortBuffer
			return
		}
		payload := make([]byte, plen)
		if plen > 0 {
			if _, err := io.ReadFull(cc.conn, payload); err != nil {
				discErr = err
				return
			}
		}
		if !allowed(s.cfg.Get(), cc.conn) {
			return
		}
		s.dispatch(cc, msgID, seq, payload)
	}
}

func (s *Server) dispatch(cc *clientConn, msgID, seq byte, payload []byte) {
	c := s.cfg.Get()
	if isWahoo(payload) {
		s.dispatchWahoo(cc, msgID, seq, payload)
		return
	}
	switch msgID {
	case MsgDiscoverServices:
		svcs := []uint16{ftms.UUIDServiceDIS, ftms.UUIDServiceFTMS, ftms.UUIDServiceRSC}
		if c.BroadcastHR {
			svcs = append(svcs, ftms.UUIDServiceHRS)
		}
		log.Printf("[dircon] DISCOVER SERVICES count=%d wahoo=%v", len(svcs), c.Wahoo)
		out := make([]byte, 0, len(svcs)*16)
		for _, u16 := range svcs {
			u := FullUUID16(u16)
			out = append(out, u[:]...)
		}
		if c.Wahoo {
			out = append(out, wahooService[:]...)
		}
		_ = cc.writePacket(msgID, seq, RespSuccess, out)

	case MsgDiscoverCharacteristics:
		svc, ok := ParseUUID16(payload)
		if !ok {
			_ = cc.writePacket(msgID, seq, RespUnknownService, nil)
			return
		}
		type charDef struct {
			uuid uint16
			prop byte
		}
		var chars []charDef
		switch svc {
		case ftms.UUIDServiceDIS:
			chars = []charDef{
				{ftms.UUIDCharManufacturer, PropRead},
				{ftms.UUIDCharModelNumber, PropRead},
				{ftms.UUIDCharSerialNumber, PropRead},
				{ftms.UUIDCharFirmwareRev, PropRead},
			}
			if c.Wahoo {
				chars = append(chars, charDef{0x2A27, PropRead})
			}
		case ftms.UUIDServiceFTMS:
			chars = []charDef{
				{ftms.UUIDCharFTMSFeature, PropRead},
				{ftms.UUIDCharTreadmill, PropNotify},
				{ftms.UUIDCharTrainStatus, PropRead | PropNotify},
				{ftms.UUIDCharSpeedRange, PropRead},
				{ftms.UUIDCharInclRange, PropRead},
				{ftms.UUIDCharControlPoint, PropWrite | PropNotify},
				{ftms.UUIDCharStatus, PropNotify},
			}
		case ftms.UUIDServiceRSC:
			chars = []charDef{
				{ftms.UUIDCharRSCMeasurement, PropNotify},
				{ftms.UUIDCharRSCFeature, PropRead},
			}
		case ftms.UUIDServiceHRS:
			if c.BroadcastHR {
				chars = []charDef{
					{ftms.UUIDCharHRMeasurement, PropNotify},
				}
			}
		}
		log.Printf("[dircon] DISCOVER CHARS svc=0x%04X count=%d", svc, len(chars))
		if len(chars) == 0 {
			_ = cc.writePacket(msgID, seq, RespUnknownService, nil)
			return
		}
		out := make([]byte, 0, 16+len(chars)*17)
		su := FullUUID16(svc)
		out = append(out, su[:]...)
		for _, ch := range chars {
			cu := FullUUID16(ch.uuid)
			out = append(out, cu[:]...)
			out = append(out, ch.prop)
		}
		_ = cc.writePacket(msgID, seq, RespSuccess, out)

	case MsgReadCharacteristic:
		ch, ok := ParseUUID16(payload)
		if !ok {
			_ = cc.writePacket(msgID, seq, RespUnknownCharacteristic, nil)
			return
		}
		val, found := s.readChar(ch, c)
		log.Printf("[dircon] READ 0x%04X found=%v len=%d", ch, found, len(val))
		if !found {
			_ = cc.writePacket(msgID, seq, RespUnknownCharacteristic, nil)
			return
		}
		cu := FullUUID16(ch)
		out := make([]byte, 16+len(val))
		copy(out[:16], cu[:])
		copy(out[16:], val)
		_ = cc.writePacket(msgID, seq, RespSuccess, out)

	case MsgWriteCharacteristic:
		if len(payload) < 17 {
			_ = cc.writePacket(msgID, seq, RespUnexpectedError, nil)
			return
		}
		ch, _ := ParseUUID16(payload[:16])
		val := payload[16:]
		log.Printf("[dircon] WRITE 0x%04X val=%x", ch, val)
		if ch != ftms.UUIDCharControlPoint {
			_ = cc.writePacket(msgID, seq, RespOpNotSupported, nil)
			return
		}
		// Acknowledge write first, then send Control Point response notification
		_ = cc.writePacket(msgID, seq, RespSuccess, payload)
		s.handleControlPoint(cc, val, c)

	case MsgEnableNotifications:
		if len(payload) < 17 {
			_ = cc.writePacket(msgID, seq, RespUnexpectedError, nil)
			return
		}
		ch, _ := ParseUUID16(payload[:16])
		enable := payload[16] != 0
		log.Printf("[dircon] NOTIFY 0x%04X enable=%v", ch, enable)
		cc.subMu.Lock()
		cc.notify[ch] = enable
		cc.subMu.Unlock()
		_ = cc.writePacket(msgID, seq, RespSuccess, payload[:17])

	default:
		_ = cc.writePacket(msgID, seq, RespOpNotSupported, nil)
	}
}

func (s *Server) readChar(ch uint16, c config.Config) ([]byte, bool) {
	switch ch {
	case ftms.UUIDCharManufacturer:
		return identity(c).manufacturer, true
	case ftms.UUIDCharModelNumber:
		return identity(c).model, true
	case ftms.UUIDCharSerialNumber:
		return identity(c).serial, true
	case ftms.UUIDCharFirmwareRev:
		return identity(c).firmware, true
	case 0x2A27: // Hardware Revision, only part of the Wahoo identity
		return identity(c).hardware, c.Wahoo
	case ftms.UUIDCharFTMSFeature:
		return ftms.FeatureBytes(c.SpeedControl, c.FTMSControl), true
	case ftms.UUIDCharTrainStatus:
		if s.mcu.State().Running {
			return []byte{0x00, 0x0D}, true // Manual Mode
		}
		return []byte{0x00, 0x01}, true // Idle
	case ftms.UUIDCharSpeedRange:
		return ftms.SupportedSpeedRangeBytes(), true
	case ftms.UUIDCharInclRange:
		return ftms.SupportedInclinationRangeBytes(), true
	case ftms.UUIDCharResRange:
		return []byte{0x0A, 0x00, 0x96, 0x00, 0x0A, 0x00}, true
	case ftms.UUIDCharRSCFeature:
		return ftms.RSCFeatureBytes(), true
	default:
		return nil, false
	}
}

func (s *Server) handleControlPoint(cc *clientConn, val []byte, c config.Config) {
	if len(val) == 0 {
		return
	}
	op := val[0]
	off := (op == 0x02 && !c.SpeedControl) || ((op == 0x03 || op == 0x11) && !c.FTMSControl)
	if off {
		_ = cc.sendNotify(ftms.UUIDCharControlPoint, ftms.ControlPointResponse(op, 0x02))
		return
	}
	switch op {
	case 0x00, 0x01: // Request Control / Reset
		_ = cc.sendNotify(ftms.UUIDCharControlPoint, ftms.ControlPointResponse(op, 0x01))
	case 0x02: // Set Target Speed (uint16 in 0.01 km/h)
		tenths, ok := ftms.ParseTargetSpeed(val)
		if !ok {
			_ = cc.sendNotify(ftms.UUIDCharControlPoint, ftms.ControlPointResponse(op, 0x03))
			return
		}
		if s.claim(cc) {
			if err := s.mcu.SetSpeed(tenths); err != nil {
				log.Printf("[ftms] set_speed(%.1f km/h) skipped: %v", float64(tenths)/10.0, err)
			} else {
				log.Printf("[ftms] speed -> %.1f km/h", float64(tenths)/10.0)
				_ = cc.sendNotify(ftms.UUIDCharStatus, ftms.StatusTargetSpeedBytes(tenths))
			}
		}
		_ = cc.sendNotify(ftms.UUIDCharControlPoint, ftms.ControlPointResponse(op, 0x01))
	case 0x03: // Set Target Inclination
		target, ok := ftms.ParseTargetInclination(val)
		if !ok {
			_ = cc.sendNotify(ftms.UUIDCharControlPoint, ftms.ControlPointResponse(op, 0x03))
			return
		}
		if s.claim(cc) {
			if err := s.mcu.SetIncline(target); err != nil {
				log.Printf("[ftms] set_incline(%d%%) skipped: %v", target, err)
			} else {
				log.Printf("[ftms] incline -> %d%%", target)
				_ = cc.sendNotify(ftms.UUIDCharStatus, ftms.StatusTargetInclineBytes(target))
			}
		}
		_ = cc.sendNotify(ftms.UUIDCharControlPoint, ftms.ControlPointResponse(op, 0x01))
	case 0x11: // Set Indoor Bike Simulation Parameters (grade at bytes 3..4 in 0.01%)
		target, ok := ftms.ParseSimulationGrade(val)
		if ok && s.claim(cc) {
			if err := s.mcu.SetIncline(target); err != nil {
				log.Printf("[ftms] sim_grade(%d%%) skipped: %v", target, err)
			} else {
				log.Printf("[ftms] sim grade -> %d%%", target)
				_ = cc.sendNotify(ftms.UUIDCharStatus, ftms.StatusTargetInclineBytes(target))
			}
		}
		_ = cc.sendNotify(ftms.UUIDCharControlPoint, ftms.ControlPointResponse(op, 0x01))
	case 0x07: // Start or Resume — never physically start the belt, but ack if already running so FTMS handshakes succeed
		if s.mcu.State().Running {
			_ = cc.sendNotify(ftms.UUIDCharControlPoint, ftms.ControlPointResponse(op, 0x01))
		} else {
			_ = cc.sendNotify(ftms.UUIDCharControlPoint, ftms.ControlPointResponse(op, 0x04))
		}
	default:
		// Intentionally refuse Stop/Pause (0x08) and unsupported opcodes for physical safety
		_ = cc.sendNotify(ftms.UUIDCharControlPoint, ftms.ControlPointResponse(op, 0x02))
	}
}

func (s *Server) notifyLoop() {
	t := time.NewTicker(1 * time.Second)
	defer t.Stop()
	for range t.C {
		c := s.cfg.Get()
		st := s.mcu.State()
		speed := 0
		if st.Running {
			speed = st.Speed
		}
		td := ftms.TreadmillDataBytes(speed, st.Incline, st.Pulse, c.BroadcastHR)
		cadence := 0
		if st.Running {
			cadence = st.Cadence
		}
		rsc := ftms.RSCMeasurementBytes(speed, cadence)
		var hr []byte
		if c.BroadcastHR && st.Pulse > 0 {
			hr = ftms.HeartRateMeasurementBytes(st.Pulse)
		}

		s.mu.RLock()
		clients := make([]*clientConn, 0, len(s.conns))
		for cc := range s.conns {
			clients = append(clients, cc)
		}
		s.mu.RUnlock()

		for _, cc := range clients {
			if err := cc.sendNotify(ftms.UUIDCharTreadmill, td); err != nil {
				log.Printf("[dircon] notify 0x2ACD err (%s): %v", cc.conn.RemoteAddr(), err)
				continue
			}
			if err := cc.sendNotify(ftms.UUIDCharRSCMeasurement, rsc); err != nil {
				log.Printf("[dircon] notify 0x2A53 err (%s): %v", cc.conn.RemoteAddr(), err)
				continue
			}
			if hr != nil {
				if err := cc.sendNotify(ftms.UUIDCharHRMeasurement, hr); err != nil {
					log.Printf("[dircon] notify 0x2A37 err (%s): %v", cc.conn.RemoteAddr(), err)
				}
			}
		}
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [12]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}
