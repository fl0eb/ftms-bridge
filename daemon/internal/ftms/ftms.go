package ftms

import (
	"encoding/binary"
	"math"
)

const (
	// Service UUIDs (16-bit)
	UUIDServiceDIS  uint16 = 0x180A
	UUIDServiceFTMS uint16 = 0x1826
	UUIDServiceHRS  uint16 = 0x180D
	UUIDServiceRSC  uint16 = 0x1814

	// Device Information Service characteristics
	UUIDCharModelNumber  uint16 = 0x2A24
	UUIDCharSerialNumber uint16 = 0x2A25
	UUIDCharFirmwareRev  uint16 = 0x2A26
	UUIDCharManufacturer uint16 = 0x2A29

	// FTMS characteristics
	UUIDCharFTMSFeature  uint16 = 0x2ACC
	UUIDCharTreadmill    uint16 = 0x2ACD
	UUIDCharTrainStatus  uint16 = 0x2AD3
	UUIDCharSpeedRange   uint16 = 0x2AD4
	UUIDCharInclRange    uint16 = 0x2AD5
	UUIDCharResRange     uint16 = 0x2AD6
	UUIDCharControlPoint uint16 = 0x2AD9
	UUIDCharStatus       uint16 = 0x2ADA

	// Heart Rate Service characteristic
	UUIDCharHRMeasurement uint16 = 0x2A37

	// Running Speed and Cadence (RSC) characteristics
	UUIDCharRSCMeasurement uint16 = 0x2A53
	UUIDCharRSCFeature     uint16 = 0x2A54
)

// FeatureBytes returns the 8-byte FTMS Feature characteristic (0x2ACC):
// - Fitness Machine Features: Avg Speed(0), Cadence(1), Distance(2), Inclination(3), Elev(4), Pace(5), HR(10), Time(12)
// - Target Setting Features: speed (bit 0) and inclination (bit 1), only those switched on.
func FeatureBytes(speedTarget, inclineTarget bool) []byte {
	b := make([]byte, 8)
	binary.LittleEndian.PutUint32(b[0:4], 0x0000143F)
	var target uint32
	if speedTarget {
		target |= 1 << 0
	}
	if inclineTarget {
		target |= 1 << 1
	}
	binary.LittleEndian.PutUint32(b[4:8], target)
	return b
}

// SupportedSpeedRangeBytes returns 0.8 km/h to 20.0 km/h in 0.1 km/h steps (0.01 km/h units).
func SupportedSpeedRangeBytes() []byte {
	b := make([]byte, 6)
	binary.LittleEndian.PutUint16(b[0:2], 80)   // min 0.80 km/h
	binary.LittleEndian.PutUint16(b[2:4], 2000) // max 20.00 km/h
	binary.LittleEndian.PutUint16(b[4:6], 10)   // step 0.10 km/h
	return b
}

// SupportedInclinationRangeBytes returns 0.0% to 15.0% in 1.0% steps (0.1% units).
func SupportedInclinationRangeBytes() []byte {
	b := make([]byte, 6)
	binary.LittleEndian.PutUint16(b[0:2], 0)   // min 0.0%
	binary.LittleEndian.PutUint16(b[2:4], 150) // max 15.0%
	binary.LittleEndian.PutUint16(b[4:6], 10)  // step 1.0%
	return b
}

// TreadmillDataBytes encodes FTMS 0x2ACD Treadmill Data.
// speedTenthsKmh is in 0.1 km/h units; inclinePct is 0..15; pulseBpm is 0 if unavailable.
func TreadmillDataBytes(speedTenthsKmh int, inclinePct int, pulseBpm int, includeHR bool) []byte {
	if speedTenthsKmh < 0 {
		speedTenthsKmh = 0
	}
	var flags uint16 = 1 << 3 // bit 0 = 0 (Instantaneous Speed present), bit 3 = Inclination & Ramp Angle present
	hasHR := includeHR && pulseBpm > 0 && pulseBpm <= 255
	if hasHR {
		flags |= 1 << 8 // Heart Rate present
	}

	out := make([]byte, 0, 10)
	var tmp [2]byte
	binary.LittleEndian.PutUint16(tmp[:], flags)
	out = append(out, tmp[:]...)

	// Instantaneous Speed: uint16 in 0.01 km/h
	binary.LittleEndian.PutUint16(tmp[:], uint16(speedTenthsKmh*10))
	out = append(out, tmp[:]...)

	// Inclination: sint16 in 0.1%
	binary.LittleEndian.PutUint16(tmp[:], uint16(int16(inclinePct*10)))
	out = append(out, tmp[:]...)

	// Ramp Angle Setting: sint16 in 0.1 deg
	rampDeg := math.Atan(float64(inclinePct)/100.0) * (180.0 / math.Pi)
	binary.LittleEndian.PutUint16(tmp[:], uint16(int16(math.Round(rampDeg*10.0))))
	out = append(out, tmp[:]...)

	if hasHR {
		out = append(out, byte(pulseBpm))
	}
	return out
}

// HeartRateMeasurementBytes encodes HRS 0x2A37 (8-bit BPM).
func HeartRateMeasurementBytes(pulseBpm int) []byte {
	if pulseBpm < 0 {
		pulseBpm = 0
	}
	if pulseBpm > 255 {
		pulseBpm = 255
	}
	return []byte{0x00, byte(pulseBpm)}
}

// RSCMeasurementBytes encodes BLE RSC 0x2A53:
// flags (bit 2 = running if speed >= 7.0 km/h), speed in 1/256 m/s (uint16 LE), cadence in SPM (uint8).
func RSCMeasurementBytes(speedTenthsKmh int, cadenceSPM int) []byte {
	if speedTenthsKmh < 0 {
		speedTenthsKmh = 0
	}
	if cadenceSPM < 0 {
		cadenceSPM = 0
	}
	if cadenceSPM > 255 {
		cadenceSPM = 255
	}
	var flags byte = 0x00
	if speedTenthsKmh >= 70 {
		flags |= 0x04 // Running status
	}
	// speed (m/s) = (speedTenthsKmh / 10) / 3.6 = speedTenthsKmh / 36.0
	rawSpeed := uint16(math.Round((float64(speedTenthsKmh) / 36.0) * 256.0))
	b := make([]byte, 4)
	b[0] = flags
	binary.LittleEndian.PutUint16(b[1:3], rawSpeed)
	b[3] = byte(cadenceSPM)
	return b
}

// RSCFeatureBytes encodes BLE RSC Feature 0x2A54 (Walking/Running status supported).
func RSCFeatureBytes() []byte {
	return []byte{0x04, 0x00}
}

// ControlPointResponse encodes FTMS 0x2AD9 response: [0x80, reqOpCode, resultCode].
func ControlPointResponse(opCode byte, result byte) []byte {
	return []byte{0x80, opCode, result}
}

// StatusTargetInclineBytes encodes FTMS 0x2ADA Target Incline Changed (0x06 + sint16 in 0.1%).
func StatusTargetInclineBytes(inclinePct int) []byte {
	b := make([]byte, 3)
	b[0] = 0x06
	binary.LittleEndian.PutUint16(b[1:3], uint16(int16(inclinePct*10)))
	return b
}

// StatusTargetSpeedBytes encodes FTMS 0x2ADA Target Speed Changed (0x05 + uint16 in 0.01 km/h).
func StatusTargetSpeedBytes(speedTenthsKmh int) []byte {
	b := make([]byte, 3)
	b[0] = 0x05
	binary.LittleEndian.PutUint16(b[1:3], uint16(speedTenthsKmh*10))
	return b
}

// ParseTargetSpeed parses FTMS Control Point 0x02 payload (uint16 in 0.01 km/h units)
// and returns speed in 0.1 km/h units clamped to safe range [8, 180] (0.8 - 18.0 km/h).
func ParseTargetSpeed(payload []byte) (int, bool) {
	if len(payload) < 3 {
		return 0, false
	}
	raw := binary.LittleEndian.Uint16(payload[1:3])
	tenths := int(math.Round(float64(raw) / 10.0))
	if tenths < 8 {
		tenths = 8
	}
	if tenths > 180 {
		tenths = 180
	}
	return tenths, true
}

// ParseSimulationGrade parses FTMS Control Point 0x11 payload (grade int16 at bytes 3..4 in 0.01% units)
// and returns the rounded integer incline clamped to [0, 15].
func ParseSimulationGrade(payload []byte) (int, bool) {
	if len(payload) < 5 {
		return 0, false
	}
	raw := int16(binary.LittleEndian.Uint16(payload[3:5]))
	pct := int(math.Round(float64(raw) / 100.0))
	if pct < 0 {
		pct = 0
	}
	if pct > 15 {
		pct = 15
	}
	return pct, true
}

// ParseTargetInclination parses FTMS Control Point 0x03 payload (sint16 in 0.1% units)
// and returns the rounded integer incline clamped to [0, 15].
func ParseTargetInclination(payload []byte) (int, bool) {
	if len(payload) < 3 {
		return 0, false
	}
	raw := int16(binary.LittleEndian.Uint16(payload[1:3]))
	pct := int(math.Round(float64(raw) / 10.0))
	if pct < 0 {
		pct = 0
	}
	if pct > 15 {
		pct = 15
	}
	return pct, true
}
