package main

import (
	_ "embed"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	"ftms-bridge/internal/config"
)

//go:embed firmware/rtl8761bu_fw.bin
var firmware []byte

//go:embed firmware/rtl8761bu_config.bin
var fwConfig []byte

var (
	errStop    = errors.New("stopped")
	errChanged = errors.New("settings changed")
)

// settings are the config values that change what a central sees.
type settings struct {
	Bluetooth, FTMSControl, Wahoo, SpeedControl, BroadcastHR bool
	Name, Manufacturer, Model                                string
}

func readSettings(path string) settings {
	c := config.NewStore(path).Get()
	return settings{c.Bluetooth, c.FTMSControl, c.Wahoo, c.SpeedControl, c.BroadcastHR, c.Name, c.Manufacturer, c.Model}
}

// run serves until the stick fails or a signal arrives.
func run(t Transport, daemon string, stop <-chan os.Signal, set settings, current func() settings) (err error) {
	h := NewHCI(t)
	defer func() {
		if err != nil && err != errStop && err != errChanged {
			if rerr := t.Reset(); rerr != nil {
				log.Printf("[ble] usb reset: %v", rerr)
			}
		}
		h.Close()
	}()
	if err := h.Init(firmware, fwConfig); err != nil {
		return err
	}
	if err := h.Advertise(); err != nil {
		return err
	}
	log.Printf("[ble] advertising as %s", localName)

	tbl := newTable(set.Wahoo)
	var s *session
	var d *daemonConn
	var daemonGone <-chan struct{}
	drop := func() {
		if d != nil {
			d.Close()
		}
		s, d, daemonGone = nil, nil, nil
	}
	defer drop()

	watch := time.NewTicker(2 * time.Second)
	defer watch.Stop()
	health := time.NewTicker(10 * time.Second)
	defer health.Stop()
	for {
		select {
		case <-stop:
			h.EnableAdvertising(false)
			h.Command(0x0C03, nil) // drops the connection
			return errStop
		case <-watch.C:
			if current() != set {
				h.EnableAdvertising(false)
				h.Command(0x0C03, nil)
				return errChanged
			}
		case err := <-h.Err:
			return err
		case <-health.C:
			if _, err := h.Command(0x1009, nil); err != nil {
				return fmt.Errorf("health check: %w", err)
			}
		case <-daemonGone:
			log.Printf("[ble] daemon connection lost, disconnecting central")
			if _, err := h.Disconnect(s.conn); err != nil {
				return err
			}
			drop()
			daemonGone = nil
		case e := <-h.Events:
			switch {
			case e[0] == 0x3E && len(e) >= 7 && e[2] == 0x01 && e[3] == 0: // LE connected
				conn := uint16(e[4]) | uint16(e[5])<<8
				drop()
				var cur *session
				ready := make(chan struct{})
				client, err := dialDircon(daemon, func(u [16]byte, v []byte) { <-ready; cur.Notify(u, v) })
				if err != nil {
					log.Printf("[ble] daemon unreachable: %v", err)
					if _, err := h.Disconnect(conn); err != nil {
						return err
					}
					continue
				}
				d, daemonGone = client, client.closed
				cur = newSession(tbl, h, conn, d)
				s = cur
				close(ready)
				log.Printf("[ble] central connected")
			case e[0] == 0x05 && len(e) >= 6: // disconnected
				log.Printf("[ble] central disconnected (reason 0x%02x), advertising again", e[5])
				drop()
				h.resetCredits(h.total)
				if err := h.EnableAdvertising(true); err != nil {
					return err
				}
			}
		case pkt := <-h.ACL:
			if s != nil {
				s.Feed(pkt)
			}
		}
	}
}

func main() {
	daemon := flag.String("dircon", "127.0.0.1:36866", "ftms-bridge address")
	cfg := flag.String("config", "/data/local/ftms-bridge/config.json", "bridge config")
	flag.Parse()
	log.SetFlags(log.LstdFlags | log.Lmicroseconds)
	log.SetOutput(os.Stdout)
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)
	current := func() settings { return readSettings(*cfg) }

	last := ""
	for {
		set := current()
		var err error
		if set.Bluetooth {
			var u *usb
			if u, err = openUSB(); err == nil {
				localName = config.Config{Name: set.Name, Wahoo: set.Wahoo}.AdvertisedName()
				err = run(u, *daemon, stop, set, current)
			}
		}
		if err == errStop {
			return
		}
		if err == errChanged {
			last = "" // report a failure of the next start again
		}
		// only a missing stick repeats silently
		if err != nil && err != errChanged && (err.Error() != last || !errors.Is(err, errNoStick)) { // don't fill the log while unplugged
			log.Printf("[ble] %v; retrying", err)
			last = err.Error()
		}
		select {
		case <-stop:
			return
		case <-time.After(3 * time.Second):
		}
	}
}
