package api

import (
	"encoding/json"
	"log"
	"net/http"
	"os"
	"time"

	"ftms-bridge/internal/config"
	"ftms-bridge/internal/dircon"
	"ftms-bridge/internal/mcu"
	"ftms-bridge/internal/mdns"
)

type Server struct {
	addr string
	cfg  *config.Store
	mcu  *mcu.Client
	dc   *dircon.Server
	adv  *mdns.Advertiser
}

func NewServer(addr string, cfg *config.Store, m *mcu.Client, dc *dircon.Server, adv *mdns.Advertiser) *Server {
	return &Server{addr: addr, cfg: cfg, mcu: m, dc: dc, adv: adv}
}

func (s *Server) Start() {
	mux := http.NewServeMux()
	mux.HandleFunc("/status", s.handleStatus)
	mux.HandleFunc("/config", s.handleConfig)
	mux.HandleFunc("/restart", s.handleRestart)
	go func() {
		log.Printf("[api] listening on http://%s", s.addr)
		if err := http.ListenAndServe(s.addr, mux); err != nil {
			log.Printf("[api] server error: %v", err)
		}
	}()
}

func (s *Server) handleStatus(w http.ResponseWriter, r *http.Request) {
	c := s.cfg.Get()
	st := s.mcu.State()
	wifi, bluetooth := s.dc.Clients()
	resp := map[string]any{
		"daemon_running":  true,
		"wifi":            c.WiFi,
		"bluetooth":       c.Bluetooth,
		"ftms_control":    c.FTMSControl,
		"wahoo":           c.Wahoo,
		"speed_control":   c.SpeedControl,
		"broadcast_hr":    c.BroadcastHR,
		"name":            c.Name,
		"advertised_name": c.AdvertisedName(),
		"wifi_clients":    wifi,
		"bt_clients":      bluetooth,
		"mcu_connected":   st.Connected,
		"running":         st.Running,
		"speed_kmh":       float64(st.Speed) / 10.0,
		"incline":         st.Incline,
		"pulse":           st.Pulse,
		"steps":           st.Steps,
		"cadence":         st.Cadence,
		"manual_cooldown": s.mcu.InManualCooldown(),
		"ip":              s.adv.CurrentIP(),
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(resp)
}

func (s *Server) handleConfig(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST required", http.StatusMethodNotAllowed)
		return
	}
	var patch map[string]any
	if err := json.NewDecoder(r.Body).Decode(&patch); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	before := s.cfg.Get()
	updated, err := s.cfg.Update(patch)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if updated != before {
		s.dc.DropClients()
	}
	s.adv.TriggerAnnounce()
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(updated)
}

func (s *Server) handleRestart(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(`{"ok":true,"restarting":true}`))
	go func() {
		time.Sleep(200 * time.Millisecond)
		log.Printf("[api] restart requested, exiting for watchdog")
		os.Exit(0)
	}()
}
