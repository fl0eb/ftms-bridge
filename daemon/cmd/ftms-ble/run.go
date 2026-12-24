package main

import (
	"encoding/binary"
	"errors"
	"fmt"
	"log"
	"os"
	"time"
)

// Recovery, from light to heavy: repeat a command, redo the advertising or
// drop the one connection, and only then reset the stick, with growing pauses.
// Nothing here ever sends a speed or incline; only a central's writes do.

var (
	healthEvery    = 10 * time.Second
	confirmTimeout = 10 * time.Second // an indication's confirmation got lost
	strayAfter     = 2 * time.Second  // data for a connection we don't know
	deafAfter      = 5 * time.Second  // a connection this long must have sent something
)

const healthTries = 3

// backoff spaces out restarts, so a broken stick is not reset in a loop.
type backoff struct{ d time.Duration }

func (b *backoff) after(err error, ran time.Duration) time.Duration {
	const short, long = 3 * time.Second, time.Minute
	switch {
	case err == nil || errors.Is(err, errNoStick) || errors.Is(err, errChanged) || ran > long:
		b.d = 0
		return short
	case b.d == 0:
		b.d = short
	default:
		b.d = min(b.d*2, long)
	}
	return b.d
}

// lossy is a transport that can tell when incoming data may have been lost.
type lossy interface{ Lost() <-chan struct{} }

// link is the one connected central.
type central struct {
	s     *session
	d     *daemonConn
	since time.Time
	heard bool // any data received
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

	var lost <-chan struct{}
	if l, ok := t.(lossy); ok {
		lost = l.Lost()
	}
	tbl := newTable(set.Wahoo)
	var c *central
	var gone <-chan struct{} // the daemon closed c's connection
	var stray time.Time      // first data for an unknown connection
	deaf := 0                // connections in a row that never sent anything

	drop := func() {
		if c != nil {
			c.d.Close()
		}
		c, gone = nil, nil
	}
	defer drop()
	advertise := func() {
		if err := h.EnableAdvertising(true); err != nil {
			log.Printf("[ble] advertising: %v", err) // the health check tries again
		}
	}
	// ended forgets the central and makes us visible again.
	ended := func() error {
		if c != nil && !c.heard && time.Since(c.since) > deafAfter {
			if deaf++; deaf >= 2 {
				return errors.New("connections arrive but no data does")
			}
		}
		drop()
		h.resetCredits(h.total)
		advertise()
		return nil
	}
	disconnect := func(conn uint16) {
		if _, err := h.Disconnect(conn); err != nil {
			log.Printf("[ble] disconnect: %v", err) // a dead stick fails the health check
		}
	}
	health := func() error {
		var err error
		for i := 0; i < healthTries; i++ {
			if _, err = h.Command(0x1009, nil); err == nil {
				break
			}
			log.Printf("[ble] health check: %v", err)
		}
		if err != nil {
			return fmt.Errorf("health check: %w", err)
		}
		if c == nil {
			advertise() // in case an event got lost
			return nil
		}
		// Read RSSI answers "unknown connection" (2) if the link is gone.
		r, err := h.Command(0x1405, []byte{byte(c.s.conn), byte(c.s.conn >> 8)})
		if err != nil && len(r) > 0 && r[0] == 0x02 {
			log.Printf("[ble] the central is gone without notice, advertising again")
			return ended()
		}
		c.s.expireConfirm(confirmTimeout)
		return nil
	}

	watch := time.NewTicker(2 * time.Second)
	defer watch.Stop()
	tick := time.NewTicker(healthEvery)
	defer tick.Stop()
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
		case <-tick.C:
			if err := health(); err != nil {
				return err
			}
		case <-lost:
			// A lost request would leave the app waiting 30 s; reconnecting is quicker.
			if c != nil {
				log.Printf("[ble] data from the central may be lost, reconnecting")
				disconnect(c.s.conn)
			}
		case <-gone:
			log.Printf("[ble] daemon connection lost, disconnecting central")
			gone = nil
			disconnect(c.s.conn)
		case e := <-h.Events:
			switch {
			case e[0] == 0x3E && len(e) >= 7 && e[2] == 0x01 && e[3] == 0: // LE connected
				conn := uint16(e[4]) | uint16(e[5])<<8
				drop()
				stray = time.Time{}
				var cur *session
				ready := make(chan struct{})
				client, err := dialDircon(daemon, func(u [16]byte, v []byte) { <-ready; cur.Notify(u, v) })
				if err != nil {
					log.Printf("[ble] daemon unreachable: %v", err)
					disconnect(conn)
					continue
				}
				cur = newSession(tbl, h, conn, client)
				c, gone = &central{s: cur, d: client, since: time.Now()}, client.closed
				close(ready)
				log.Printf("[ble] central connected")
			case e[0] == 0x05 && len(e) >= 6: // disconnected
				if c != nil && binary.LittleEndian.Uint16(e[3:])&0x0FFF != c.s.conn {
					continue // about an older connection
				}
				log.Printf("[ble] central disconnected (reason 0x%02x), advertising again", e[5])
				if err := ended(); err != nil {
					return err
				}
			}
		case pkt := <-h.ACL:
			if len(pkt) < 2 {
				continue
			}
			conn := binary.LittleEndian.Uint16(pkt) & 0x0FFF
			switch {
			case c != nil && conn == c.s.conn:
				c.heard, deaf = true, 0
				c.s.Feed(pkt)
			case stray.IsZero():
				stray = time.Now() // its connect event may still be on the way
			case time.Since(stray) > strayAfter:
				log.Printf("[ble] data from a connection we missed, disconnecting it")
				stray = time.Time{}
				disconnect(conn)
			}
		}
	}
}
