package ftms

import (
	"encoding/binary"
	"testing"
)

func TestFeatureBytes(t *testing.T) {
	b := FeatureBytes(true, true)
	if len(b) != 8 {
		t.Fatalf("expected 8 bytes, got %d", len(b))
	}
	fm := binary.LittleEndian.Uint32(b[0:4])
	ts := binary.LittleEndian.Uint32(b[4:8])
	if fm&(1<<3) == 0 || fm&(1<<10) == 0 {
		t.Fatalf("missing inclination/HR feature bits: 0x%x", fm)
	}
	if ts != 0x00000003 {
		t.Fatalf("expected speed+inclination target bits (0x03), got 0x%x", ts)
	}
}

func TestTreadmillDataBytes(t *testing.T) {
	b := TreadmillDataBytes(95, 4, 142, true) // 9.5 km/h, 4%, 142 BPM
	if len(b) != 9 {
		t.Fatalf("expected 9 bytes with HR, got %d", len(b))
	}
	flags := binary.LittleEndian.Uint16(b[0:2])
	if flags != ((1 << 3) | (1 << 8)) {
		t.Fatalf("unexpected flags: 0x%x", flags)
	}
	spd := binary.LittleEndian.Uint16(b[2:4])
	if spd != 950 {
		t.Fatalf("expected 950 (9.50 km/h), got %d", spd)
	}
	incl := int16(binary.LittleEndian.Uint16(b[4:6]))
	if incl != 40 {
		t.Fatalf("expected 40 (4.0%%), got %d", incl)
	}
	if b[8] != 142 {
		t.Fatalf("expected HR 142, got %d", b[8])
	}
}

func TestParseTargetInclination(t *testing.T) {
	cases := []struct {
		raw  int16
		want int
	}{
		{-50, 0},
		{0, 0},
		{34, 3},
		{35, 4},
		{150, 15},
		{200, 15},
	}
	for _, tc := range cases {
		p := make([]byte, 3)
		p[0] = 0x03
		binary.LittleEndian.PutUint16(p[1:3], uint16(tc.raw))
		got, ok := ParseTargetInclination(p)
		if !ok || got != tc.want {
			t.Fatalf("raw=%d: got (%d,%v), want (%d,true)", tc.raw, got, ok, tc.want)
		}
	}
}
