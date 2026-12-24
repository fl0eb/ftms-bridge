package mdns

import (
	"encoding/binary"
	"fmt"
	"log"
	"net"
	"strings"
	"sync"
	"time"

	"ftms-bridge/internal/config"
)

const (
	mdnsAddr    = "224.0.0.251:5353"
	serviceType = "_wahoo-fitness-tnp._tcp.local."
	hostName    = "ftms-bridge.local."
)

type Advertiser struct {
	port     int
	cfg      *config.Store
	mu       sync.Mutex
	lastIP   string
	lastSent time.Time
	poke     chan struct{}
}

func NewAdvertiser(port int, cfg *config.Store) *Advertiser {
	return &Advertiser{
		port: port,
		cfg:  cfg,
		poke: make(chan struct{}, 1),
	}
}

func (a *Advertiser) TriggerAnnounce() {
	select {
	case a.poke <- struct{}{}:
	default:
	}
}

func (a *Advertiser) CurrentIP() string {
	ip, _ := activeIPv4AndMAC()
	if ip == nil {
		return ""
	}
	return ip.String()
}

func (a *Advertiser) Start() {
	go a.run()
}

func (a *Advertiser) run() {
	gaddr, err := net.ResolveUDPAddr("udp4", mdnsAddr)
	if err != nil {
		log.Printf("[mdns] resolve error: %v", err)
		return
	}

	// Listen for mDNS queries on multicast 224.0.0.251:5353
	go func() {
		for {
			conn, err := net.ListenMulticastUDP("udp4", nil, gaddr)
			if err != nil {
				log.Printf("[mdns] multicast listen retry: %v", err)
				time.Sleep(5 * time.Second)
				continue
			}
			buf := make([]byte, 2048)
			for {
				n, _, err := conn.ReadFromUDP(buf)
				if err != nil {
					break
				}
				if n < 12 || !a.cfg.Get().WiFi {
					continue
				}
				// Query packet (QR bit == 0)
				if (buf[2] & 0x80) == 0 {
					if packetMentions(buf[:n], "_wahoo-fitness-tnp") || packetMentions(buf[:n], "ftms-bridge") || packetMentions(buf[:n], "kickr-run") || packetMentions(buf[:n], "_services") {
						a.sendAnnouncementRateLimited(gaddr, 1*time.Second)
					}
				}
			}
			_ = conn.Close()
			time.Sleep(2 * time.Second)
		}
	}()

	// Periodic announcement + IP change detection
	ticker := time.NewTicker(25 * time.Second)
	defer ticker.Stop()
	a.sendAnnouncement(gaddr)
	for {
		select {
		case <-ticker.C:
			if a.cfg.Get().WiFi {
				a.sendAnnouncement(gaddr)
			}
		case <-a.poke:
			if a.cfg.Get().WiFi {
				a.sendAnnouncement(gaddr)
			}
		}
	}
}

func (a *Advertiser) sendAnnouncementRateLimited(gaddr *net.UDPAddr, minGap time.Duration) {
	a.mu.Lock()
	if !a.lastSent.IsZero() && time.Since(a.lastSent) < minGap {
		a.mu.Unlock()
		return
	}
	a.lastSent = time.Now()
	a.mu.Unlock()
	a.sendAnnouncement(gaddr)
}

func (a *Advertiser) sendAnnouncement(gaddr *net.UDPAddr) {
	ip, mac := activeIPv4AndMAC()
	if ip == nil {
		return
	}
	c := a.cfg.Get()
	instance, targetHost, advMac, serial := identityFor(c, mac)
	sig := fmt.Sprintf("%s|%s|%s|%s|%s", ip.String(), instance, targetHost, advMac, serial)
	a.mu.Lock()
	a.lastSent = time.Now()
	if a.lastIP != sig {
		log.Printf("[mdns] announcing %q on %s:%d (host=%s mac=%s serial=%s)", strings.ReplaceAll(instance, dotInLabel, "."), ip.String(), a.port, targetHost, advMac, serial)
		a.lastIP = sig
	}
	a.mu.Unlock()

	pkt := buildAnnouncementPacket(c, ip, instance, targetHost, advMac, serial, a.port)
	conn, err := net.DialUDP("udp4", nil, gaddr)
	if err != nil {
		return
	}
	_, _ = conn.Write(pkt)
	_ = conn.Close()
}

// dotInLabel stands for a literal dot inside one DNS label ("RunMaxx 7.4").
const dotInLabel = "\x00"

func instanceName(name string) string {
	return strings.ReplaceAll(name, ".", dotInLabel)
}

func identityFor(c config.Config, mac string) (instance, targetHost, advMac, serial string) {
	if c.Wahoo {
		return wahooIdentity(c, mac)
	}
	return instanceName(c.AdvertisedName()), hostName, mac, "FTMS-0001"
}

func buildAnnouncementPacket(c config.Config, ip net.IP, instance, targetHost, mac, serial string, port int) []byte {
	fullInstance := instance + "." + serviceType

	uuids := "1826,1814,180A"
	if c.BroadcastHR {
		uuids = "1826,1814,180A,180D"
	}
	if c.Wahoo {
		uuids += "," + wahooServiceUUID
	}
	txtRecords := []string{
		"ble-service-uuids=" + uuids,
		"mac-address=" + mac,
		"serial-number=" + serial,
	}

	var pkt []byte
	// DNS Header: ID=0, Flags=0x8400 (Response + Authoritative), QD=0, AN=4, NS=0, AR=0
	hdr := make([]byte, 12)
	binary.BigEndian.PutUint16(hdr[2:4], 0x8400)
	binary.BigEndian.PutUint16(hdr[6:8], 4)
	pkt = append(pkt, hdr...)

	// 1. PTR: _wahoo-fitness-tnp._tcp.local. -> <instance>._wahoo-fitness-tnp._tcp.local.
	pkt = appendRR(pkt, serviceType, 12, 0x0001, 120, encodeName(fullInstance))
	// 2. SRV: <instance> -> priority=0, weight=0, port, target=targetHost
	srv := make([]byte, 6)
	binary.BigEndian.PutUint16(srv[4:6], uint16(port))
	srv = append(srv, encodeName(targetHost)...)
	pkt = appendRR(pkt, fullInstance, 33, 0x8001, 120, srv)
	// 3. TXT: <instance> -> key=val entries
	var txt []byte
	for _, s := range txtRecords {
		txt = append(txt, byte(len(s)))
		txt = append(txt, []byte(s)...)
	}
	pkt = appendRR(pkt, fullInstance, 16, 0x8001, 120, txt)
	// 4. A: targetHost -> IPv4
	pkt = appendRR(pkt, targetHost, 1, 0x8001, 120, ip.To4())
	return pkt
}

func appendRR(dst []byte, name string, rtype, rclass uint16, ttl uint32, rdata []byte) []byte {
	dst = append(dst, encodeName(name)...)
	var meta [10]byte
	binary.BigEndian.PutUint16(meta[0:2], rtype)
	binary.BigEndian.PutUint16(meta[2:4], rclass)
	binary.BigEndian.PutUint32(meta[4:8], ttl)
	binary.BigEndian.PutUint16(meta[8:10], uint16(len(rdata)))
	dst = append(dst, meta[:]...)
	dst = append(dst, rdata...)
	return dst
}

func encodeName(name string) []byte {
	name = strings.TrimSuffix(name, ".")
	var out []byte
	for _, label := range strings.Split(name, ".") {
		out = append(out, byte(len(label)))
		out = append(out, strings.ReplaceAll(label, dotInLabel, ".")...)
	}
	out = append(out, 0)
	return out
}

func packetMentions(pkt []byte, needle string) bool {
	return strings.Contains(strings.ToLower(string(pkt)), strings.ToLower(needle))
}

func activeIPv4AndMAC() (net.IP, string) {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil, "02:00:00:00:00:01"
	}
	var fallbackIP net.IP
	fallbackMAC := "02:00:00:00:00:01"
	for _, ifc := range ifaces {
		if (ifc.Flags&net.FlagUp) == 0 || (ifc.Flags&net.FlagLoopback) != 0 {
			continue
		}
		addrs, err := ifc.Addrs()
		if err != nil {
			continue
		}
		for _, addr := range addrs {
			ipNet, ok := addr.(*net.IPNet)
			if !ok {
				continue
			}
			v4 := ipNet.IP.To4()
			if v4 == nil || v4.IsLoopback() {
				continue
			}
			mac := strings.ToUpper(ifc.HardwareAddr.String())
			if mac == "" {
				mac = "02:00:00:00:00:01"
			}
			if strings.HasPrefix(ifc.Name, "wlan") {
				return v4, mac
			}
			if fallbackIP == nil {
				fallbackIP = v4
				fallbackMAC = mac
			}
		}
	}
	if fallbackIP != nil {
		return fallbackIP, fallbackMAC
	}
	return nil, "02:00:00:00:00:01"
}
