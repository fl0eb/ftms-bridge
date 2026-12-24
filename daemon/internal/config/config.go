package config

import (
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"unicode/utf8"
)

type Config struct {
	WiFi         bool `json:"wifi"`          // DirCon over the network
	Bluetooth    bool `json:"bluetooth"`     // BLE through the USB stick
	FTMSControl  bool `json:"ftms_control"`  // incline through the standard FTMS control point
	Wahoo        bool `json:"wahoo"`         // Wahoo KICKR RUN emulation
	SpeedControl bool `json:"speed_control"` // remote apps may set the belt speed
	BroadcastHR  bool `json:"broadcast_hr"`
	// Name is announced to apps; Manufacturer and Model are reported when
	// Wahoo emulation is off.
	Name         string `json:"name"`
	Manufacturer string `json:"manufacturer"`
	Model        string `json:"model"`
}

func Default() Config {
	return Config{
		WiFi:         true,
		Bluetooth:    true,
		FTMSControl:  true,
		Wahoo:        false,
		SpeedControl: false,
		BroadcastHR:  true,
		Name:         "FTMS Bridge",
		Manufacturer: "FTMS Bridge",
		Model:        "Treadmill",
	}
}

// maxName keeps the name inside a Bluetooth scan response.
const maxName = 29

// wahooPrefix starts the announced name while Wahoo emulation is on; Zwift
// only offered incline to names beginning with it.
const wahooPrefix = "KICKR RUN"

// AdvertisedName is the name apps see. The stored name stays as entered.
func (c Config) AdvertisedName() string {
	if !c.Wahoo || strings.HasPrefix(strings.ToUpper(c.Name), wahooPrefix) {
		return c.Name
	}
	return clean(wahooPrefix+" "+c.Name, wahooPrefix)
}

func clean(s, fallback string) string {
	s = strings.TrimSpace(s)
	for len(s) > maxName || !utf8.ValidString(s) {
		s = s[:len(s)-1]
	}
	s = strings.TrimSpace(s)
	if s == "" {
		return fallback
	}
	return s
}

// Parse reads a config file. Missing keys take the defaults, so speed control
// and Wahoo emulation stay off until switched on; the older "enabled" key is
// still honoured.
func Parse(b []byte) (Config, error) {
	c := Default()
	if err := json.Unmarshal(b, &c); err != nil {
		return Default(), err
	}
	var old struct {
		WiFi    *bool `json:"wifi"`
		Enabled *bool `json:"enabled"`
	}
	_ = json.Unmarshal(b, &old)
	if old.WiFi == nil && old.Enabled != nil {
		c.WiFi, c.Bluetooth = *old.Enabled, *old.Enabled
	}
	d := Default()
	c.Name = clean(c.Name, d.Name)
	c.Manufacturer = clean(c.Manufacturer, d.Manufacturer)
	c.Model = clean(c.Model, d.Model)
	return c, nil
}

type Store struct {
	mu   sync.RWMutex
	path string
	cfg  Config
}

func NewStore(path string) *Store {
	s := &Store{
		path: path,
		cfg:  Default(),
	}
	s.load()
	return s
}

func (s *Store) load() {
	b, err := os.ReadFile(s.path)
	if err != nil {
		return
	}
	c, err := Parse(b)
	if err != nil {
		// keep the damaged file for inspection instead of overwriting it
		log.Printf("[config] %s unreadable (%v), using defaults", s.path, err)
		_ = os.WriteFile(s.path+".bad", b, 0o644)
		return
	}
	s.cfg = c
}

func (s *Store) Get() Config {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.cfg
}

func (s *Store) Update(patch map[string]any) (Config, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for key, dst := range map[string]*bool{
		"wifi": &s.cfg.WiFi, "bluetooth": &s.cfg.Bluetooth, "ftms_control": &s.cfg.FTMSControl,
		"wahoo": &s.cfg.Wahoo, "speed_control": &s.cfg.SpeedControl, "broadcast_hr": &s.cfg.BroadcastHR,
	} {
		if v, ok := patch[key].(bool); ok {
			*dst = v
		}
	}
	d := Default()
	for key, f := range map[string]struct {
		dst      *string
		fallback string
	}{
		"name": {&s.cfg.Name, d.Name}, "manufacturer": {&s.cfg.Manufacturer, d.Manufacturer}, "model": {&s.cfg.Model, d.Model},
	} {
		if v, ok := patch[key].(string); ok {
			*f.dst = clean(v, f.fallback)
		}
	}
	if s.path != "" {
		_ = os.MkdirAll(filepath.Dir(s.path), 0o755)
		b, err := json.MarshalIndent(s.cfg, "", "  ")
		if err != nil {
			return s.cfg, err
		}
		tmp := s.path + ".tmp"
		if err := writeSynced(tmp, b); err != nil {
			return s.cfg, err
		}
		if err := os.Rename(tmp, s.path); err != nil {
			return s.cfg, err
		}
	}
	return s.cfg, nil
}

// writeSynced makes sure the data is on flash before it replaces the old file,
// so a power cut cannot leave an empty config behind.
func writeSynced(path string, b []byte) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}
