package mcu

import (
	"bufio"
	"encoding/json"
	"fmt"
	"log"
	"net"
	"sync"
	"time"
)

type State struct {
	Connected bool      `json:"connected"`
	Running   bool      `json:"running"`
	Speed     int       `json:"speed"`   // 0.1 km/h units (e.g. 85 = 8.5 km/h)
	Incline   int       `json:"incline"` // 0..15 percent
	Pulse     int       `json:"pulse"`   // BPM
	Steps     int       `json:"steps"`
	Cadence   int       `json:"cadence"` // Steps per minute (rolling 5s avg)
	UpdatedAt time.Time `json:"updated_at"`
}

type stepSample struct {
	at    time.Time
	steps int
}

type Client struct {
	addr string

	mu                sync.RWMutex
	state             State
	conn              net.Conn
	mock              bool
	lastManualAt      time.Time
	lastSentIncl      int
	hasSentIncl       bool
	lastManualSpeedAt time.Time
	lastSentSpeed     int
	hasSentSpeed      bool
	manualPause       time.Duration
	stepHist          []stepSample
}

func NewClient(addr string, mock bool) *Client {
	return &Client{
		addr:        addr,
		mock:        mock,
		manualPause: 15 * time.Second,
	}
}

func (c *Client) Start() {
	if c.mock {
		go c.runMock()
		return
	}
	go c.runLoop()
}

func (c *Client) State() State {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.state
}

func (c *Client) InManualCooldown() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return !c.lastManualAt.IsZero() && time.Since(c.lastManualAt) < c.manualPause
}

func (c *Client) SetIncline(target int) error {
	if target < 0 {
		target = 0
	}
	if target > 15 {
		target = 15
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.state.Running {
		return fmt.Errorf("treadmill not running")
	}
	if !c.lastManualAt.IsZero() && time.Since(c.lastManualAt) < c.manualPause {
		return nil
	}
	c.lastSentIncl = target
	c.hasSentIncl = true
	if c.mock {
		c.state.Incline = target
		log.Printf("[mock-mcu] set_incline -> %d%%", target)
		return nil
	}
	if c.conn == nil {
		return fmt.Errorf("mcu bridge disconnected")
	}
	msg := fmt.Sprintf("{\"set_incline\":%d}\n", target)
	_ = c.conn.SetWriteDeadline(time.Now().Add(2 * time.Second))
	_, err := c.conn.Write([]byte(msg))
	return err
}

func (c *Client) SetSpeed(tenthsKmh int) error {
	if tenthsKmh < 8 {
		tenthsKmh = 8
	}
	if tenthsKmh > 180 {
		tenthsKmh = 180
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.state.Running {
		return fmt.Errorf("treadmill not running")
	}
	if !c.lastManualSpeedAt.IsZero() && time.Since(c.lastManualSpeedAt) < c.manualPause {
		return nil
	}
	c.lastSentSpeed = tenthsKmh
	c.hasSentSpeed = true
	if c.mock {
		c.state.Speed = tenthsKmh
		log.Printf("[mock-mcu] set_speed -> %.1f km/h", float64(tenthsKmh)/10.0)
		return nil
	}
	if c.conn == nil {
		return fmt.Errorf("mcu bridge disconnected")
	}
	msg := fmt.Sprintf("{\"set_speed\":%d}\n", tenthsKmh)
	_ = c.conn.SetWriteDeadline(time.Now().Add(2 * time.Second))
	_, err := c.conn.Write([]byte(msg))
	return err
}

func (c *Client) runMock() {
	c.mu.Lock()
	c.state = State{
		Connected: true,
		Running:   true,
		Speed:     90, // 9.0 km/h
		Incline:   1,
		Pulse:     138,
		Steps:     1000,
		Cadence:   168,
		UpdatedAt: time.Now(),
	}
	c.mu.Unlock()
	t := time.NewTicker(1 * time.Second)
	defer t.Stop()
	for range t.C {
		c.mu.Lock()
		c.state.Steps += 3
		c.state.UpdatedAt = time.Now()
		c.mu.Unlock()
	}
}

// computeCadenceLocked computes steps/min over a rolling ~5-second window from monotonic step counts.
func (c *Client) computeCadenceLocked(running bool, steps int, now time.Time) int {
	if !running || steps <= 0 {
		c.stepHist = nil
		return 0
	}
	if len(c.stepHist) > 0 && steps < c.stepHist[len(c.stepHist)-1].steps {
		// Step counter reset (new workout)
		c.stepHist = nil
	}
	c.stepHist = append(c.stepHist, stepSample{at: now, steps: steps})
	cutoff := now.Add(-6 * time.Second)
	for len(c.stepHist) > 2 && c.stepHist[0].at.Before(cutoff) {
		c.stepHist = c.stepHist[1:]
	}
	if len(c.stepHist) < 2 {
		return 0
	}
	first := c.stepHist[0]
	last := c.stepHist[len(c.stepHist)-1]
	dt := last.at.Sub(first.at).Seconds()
	if dt < 1.0 {
		return 0
	}
	spm := int(float64(last.steps-first.steps) * 60.0 / dt)
	if spm < 0 {
		spm = 0
	}
	if spm > 240 {
		spm = 240
	}
	return spm
}

func (c *Client) runLoop() {
	for {
		conn, err := net.DialTimeout("tcp", c.addr, 3*time.Second)
		if err != nil {
			c.mu.Lock()
			c.state.Connected = false
			c.conn = nil
			c.mu.Unlock()
			time.Sleep(2 * time.Second)
			continue
		}
		log.Printf("[mcu] connected to ControlerService bridge at %s", c.addr)
		c.mu.Lock()
		c.conn = conn
		c.state.Connected = true
		c.mu.Unlock()

		scanner := bufio.NewScanner(conn)
		for scanner.Scan() {
			var pkt struct {
				Running bool `json:"running"`
				Speed   int  `json:"speed"`
				Incline int  `json:"incline"`
				Pulse   int  `json:"pulse"`
				Steps   int  `json:"steps"`
			}
			if err := json.Unmarshal(scanner.Bytes(), &pkt); err != nil {
				continue
			}
			c.mu.Lock()
			// Detect manual incline or speed button press if values changed unexpectedly while running
			if c.state.Running && pkt.Running {
				if pkt.Incline != c.state.Incline && (!c.hasSentIncl || pkt.Incline != c.lastSentIncl) {
					c.lastManualAt = time.Now()
				}
				if pkt.Speed != c.state.Speed && (!c.hasSentSpeed || pkt.Speed != c.lastSentSpeed) {
					c.lastManualSpeedAt = time.Now()
				}
			}
			c.state.Running = pkt.Running
			c.state.Speed = pkt.Speed
			c.state.Incline = pkt.Incline
			c.state.Pulse = pkt.Pulse
			c.state.Steps = pkt.Steps
			c.state.UpdatedAt = time.Now()
			c.state.Cadence = c.computeCadenceLocked(pkt.Running, pkt.Steps, c.state.UpdatedAt)
			c.mu.Unlock()
		}

		_ = conn.Close()
		c.mu.Lock()
		c.state.Connected = false
		c.conn = nil
		c.mu.Unlock()
		log.Printf("[mcu] disconnected from %s, retrying...", c.addr)
		time.Sleep(2 * time.Second)
	}
}
