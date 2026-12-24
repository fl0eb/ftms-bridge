package main

import (
	"encoding/binary"
	"errors"
	"io"
	"net"
	"sync"
	"time"
)

// daemonConn is a minimal client of the local ftms-bridge daemon.
type daemonConn struct {
	conn   net.Conn
	mu     sync.Mutex // one request at a time
	seq    byte
	resp   chan []byte
	notify func(uuid [16]byte, value []byte)
	closed chan struct{}
}

func dialDircon(addr string, notify func([16]byte, []byte)) (*daemonConn, error) {
	c, err := net.DialTimeout("tcp", addr, 2*time.Second)
	if err != nil {
		return nil, err
	}
	d := &daemonConn{conn: c, resp: make(chan []byte, 1), notify: notify, closed: make(chan struct{})}
	go d.readLoop()
	return d, nil
}

func (d *daemonConn) Close() { d.conn.Close() }

func (d *daemonConn) readLoop() {
	defer close(d.closed)
	defer d.conn.Close()
	hdr := make([]byte, 6)
	for {
		if _, err := io.ReadFull(d.conn, hdr); err != nil {
			return
		}
		body := make([]byte, binary.BigEndian.Uint16(hdr[4:6]))
		if _, err := io.ReadFull(d.conn, body); err != nil {
			return
		}
		if hdr[1] == 0x06 { // unsolicited notification
			if len(body) >= 16 {
				d.notify([16]byte(body[:16]), body[16:])
			}
			continue
		}
		select {
		case d.resp <- append([]byte{hdr[2], hdr[3]}, body...):
		default:
		}
	}
}

// request returns the value following the echoed UUID.
func (d *daemonConn) request(id byte, uuid [16]byte, extra []byte) ([]byte, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.seq++
	pkt := []byte{0x01, id, d.seq, 0xFF, 0, 0}
	binary.BigEndian.PutUint16(pkt[4:6], uint16(16+len(extra)))
	pkt = append(append(pkt, uuid[:]...), extra...)
	d.conn.SetWriteDeadline(time.Now().Add(2 * time.Second))
	if _, err := d.conn.Write(pkt); err != nil {
		return nil, err
	}
	timeout := time.After(3 * time.Second)
	for {
		select {
		case r := <-d.resp:
			if r[0] != d.seq {
				continue
			}
			if r[1] != 0 {
				return nil, errors.New("daemon refused")
			}
			if len(r) < 18 {
				return nil, nil
			}
			return r[18:], nil
		case <-timeout:
			return nil, errors.New("daemon did not answer")
		case <-d.closed:
			return nil, errors.New("daemon connection closed")
		}
	}
}

func (d *daemonConn) Read(u [16]byte) ([]byte, error) { return d.request(0x03, u, nil) }
func (d *daemonConn) Write(u [16]byte, v []byte) error {
	_, err := d.request(0x04, u, v)
	return err
}
func (d *daemonConn) Subscribe(u [16]byte, on bool) error {
	b := byte(0)
	if on {
		b = 1
	}
	_, err := d.request(0x05, u, []byte{b})
	return err
}
