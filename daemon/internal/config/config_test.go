package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDefaultsAreSafe(t *testing.T) {
	c := NewStore(filepath.Join(t.TempDir(), "none.json")).Get()
	if c.SpeedControl || c.Wahoo {
		t.Fatalf("%+v", c)
	}
	// the files earlier builds wrote do not switch either on
	c, err := Parse([]byte(`{"enabled":true,"auto_speed":true,"profile":"kickr_run","name":"MAXXUS RunMaxx 7.4"}`))
	if err != nil || c.Wahoo || c.SpeedControl || !c.WiFi || !c.Bluetooth || c.Name != "MAXXUS RunMaxx 7.4" {
		t.Fatalf("%+v %v", c, err)
	}
}

func TestSettingsPersist(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	for _, on := range []bool{true, false} {
		patch := map[string]any{"name": "My treadmill"}
		for _, k := range []string{"wifi", "bluetooth", "ftms_control", "wahoo", "speed_control", "broadcast_hr"} {
			patch[k] = on
		}
		want, err := NewStore(path).Update(patch)
		if err != nil {
			t.Fatal(err)
		}
		// a new store is a restarted service
		if got := NewStore(path).Get(); got != want {
			t.Fatalf("after restart %+v, want %+v", got, want)
		}
	}
}

func TestDamagedFileIsKept(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	os.WriteFile(path, []byte("{broken"), 0o644)
	if c := NewStore(path).Get(); c != Default() {
		t.Fatalf("%+v", c)
	}
	if b, _ := os.ReadFile(path + ".bad"); string(b) != "{broken" {
		t.Fatal("damaged file not kept")
	}
}

func TestAdvertisedName(t *testing.T) {
	for _, c := range []struct {
		name  string
		wahoo bool
		want  string
	}{
		{"MAXXUS RunMaxx 7.4", false, "MAXXUS RunMaxx 7.4"},
		{"MAXXUS RunMaxx 7.4", true, "KICKR RUN MAXXUS RunMaxx 7.4"},
		{"kickr run BT01", true, "kickr run BT01"},
		{"abcdefghijklmnopqrstuvwxyzABC", true, "KICKR RUN abcdefghijklmnopqrs"},
		{"abcdefghijklmnopqr \u00e4\u00f6", true, "KICKR RUN abcdefghijklmnopqr"},
	} {
		if got := (Config{Name: c.name, Wahoo: c.wahoo}).AdvertisedName(); got != c.want || len(got) > maxName {
			t.Errorf("%q wahoo=%v: %q want %q", c.name, c.wahoo, got, c.want)
		}
	}
}
