package klv

import (
	"bytes"
	"encoding/binary"
	"errors"
	"math"
	"strings"
	"time"
)

// Tags of the MISB ST 0601 UAS Datalink Local Set that this decoder reads.
const (
	tagTimestamp             = 2
	tagMissionID             = 3
	tagTailNumber            = 4
	tagPlatformHeading       = 5
	tagPlatformPitch         = 6
	tagPlatformRoll          = 7
	tagPlatformDesignation   = 10
	tagSensorName            = 11
	tagSensorLatitude        = 13
	tagSensorLongitude       = 14
	tagSensorAltitude        = 15
	tagHorizontalFOV         = 16
	tagVerticalFOV           = 17
	tagSensorRelAzimuth      = 18
	tagSensorRelElevation    = 19
	tagSensorRelRoll         = 20
	tagSlantRange            = 21
	tagFrameCenterLatitude   = 23
	tagFrameCenterLongitude  = 24
	tagFrameCenterElevation  = 25
	tagGroundSpeed           = 56
	tagSensorEllipsoidHeight = 75
	tagFirstCornerOffset     = 26
	tagFirstCorner           = 82
	// Corners come as eight values, a latitude and a longitude for each of four corners.
	cornerValues = 8
)

// Value ranges the standard maps each integer field onto.
const (
	minAltitudeMeters       = -900
	maxAltitudeMeters       = 19000
	maxSlantRangeMeters     = 5000000
	pitchSpanDegrees        = 40
	rollSpanDegrees         = 100
	latitudeSpanDegrees     = 180.0
	longitudeSpanDegrees    = 360.0
	maxFOVDegrees           = 180
	fullTurnDegrees         = 360
	cornerOffsetSpanDegrees = 0.15
)

var UASKey = []byte{0x06, 0x0e, 0x2b, 0x34, 0x02, 0x0b, 0x01, 0x01, 0x0e, 0x01, 0x03, 0x01, 0x01, 0x00, 0x00, 0x00}

var ErrChecksum = errors.New("klv: checksum mismatch")

type Corner struct{ Lat, Lon float64 }

type UAS struct {
	Time              time.Time
	Mission           string
	TailNumber        string
	Designation       string
	SensorName        string
	Heading           float64
	Pitch             float64
	Roll              float64
	SensorLat         float64
	SensorLon         float64
	SensorAlt         float64
	SensorHAE         float64
	HFOV              float64
	VFOV              float64
	SensorRelAzimuth  float64
	SensorRelElev     float64
	SensorRelRoll     float64
	SlantRange        float64
	FrameLat          float64
	FrameLon          float64
	FrameElev         float64
	GroundSpeed       float64
	Corners           []Corner
	HasSensor         bool
	HasAlt            bool
	HasHAE            bool
	HasFrame          bool
	HasHeading        bool
	HasFOV            bool
	HasRelAz          bool
	HasRelElev        bool
	HasSlant          bool
	HasGroundSpeed    bool
	HasFrameElevation bool

	sensorParts, frameParts int
}

// The two halves of a position, which arrive as separate values.
const (
	latitudePart  = 1
	longitudePart = 2
	bothParts     = latitudePart | longitudePart
)

func (u *UAS) Name() string {
	for _, v := range []string{u.Designation, u.TailNumber, u.Mission} {
		if v = strings.TrimSpace(v); v != "" {
			return v
		}
	}
	return ""
}

func (u *UAS) SensorAzimuth() float64 {
	return math.Mod(u.Heading+u.SensorRelAzimuth+2*fullTurnDegrees, fullTurnDegrees)
}

func ber(b []byte) (int, int, error) {
	if len(b) == 0 {
		return 0, 0, errors.New("klv: short length")
	}
	if b[0] < 0x80 {
		return int(b[0]), 1, nil
	}
	n := int(b[0] & 0x7f)
	if n == 0 || n > 4 || 1+n > len(b) {
		return 0, 0, errors.New("klv: bad length")
	}
	v := 0
	for _, x := range b[1 : 1+n] {
		v = v<<8 | int(x)
	}
	if v < 0 || v > len(b) {
		return 0, 0, errors.New("klv: length past the end")
	}
	return v, 1 + n, nil
}

func berOID(b []byte) (int, int, error) {
	v := 0
	for i, x := range b {
		if i >= 4 {
			break
		}
		v = v<<7 | int(x&0x7f)
		if x&0x80 == 0 {
			return v, i + 1, nil
		}
	}
	return 0, 0, errors.New("klv: bad tag")
}

func FindAll(data []byte) [][]byte {
	var out [][]byte
	for {
		i := bytes.Index(data, UASKey)
		if i < 0 {
			return out
		}
		data = data[i:]
		n, l, err := ber(data[16:])
		if err != nil || 16+l+n > len(data) {
			return out
		}
		out = append(out, data[:16+l+n])
		data = data[16+l+n:]
	}
}

func checksum(b []byte) uint16 {
	var s uint16
	for i, x := range b {
		s += uint16(x) << (8 * uint((i+1)%2))
	}
	return s
}

func u16(v []byte) uint64 {
	var x uint64
	for _, b := range v {
		x = x<<8 | uint64(b)
	}
	return x
}

func s16(v []byte) int64 {
	if len(v) == 0 {
		return 0
	}
	x := int64(int8(v[0]))
	for _, b := range v[1:] {
		x = x<<8 | int64(b)
	}
	return x
}

func scaleU(v []byte, lo, hi float64) float64 {
	max := math.Pow(2, float64(8*len(v))) - 1
	return lo + float64(u16(v))*(hi-lo)/max
}

func scaleS(v []byte, span float64) (float64, bool) {
	if len(v) == 0 {
		return 0, false
	}
	bits := 8 * len(v)
	raw := s16(v)
	if raw == -(int64(1) << (bits - 1)) {
		return 0, false
	}
	max := math.Pow(2, float64(bits)) - 2
	return float64(raw) * span / max, true
}

func Parse(pkt []byte) (*UAS, error) {
	if len(pkt) <= len(UASKey) || !bytes.Equal(pkt[:len(UASKey)], UASKey) {
		return nil, errors.New("klv: not a UAS datalink local set")
	}
	n, l, err := ber(pkt[16:])
	if err != nil {
		return nil, err
	}
	body := pkt[16+l:]
	if n > len(body) {
		return nil, errors.New("klv: truncated packet")
	}
	body = body[:n]
	u := &UAS{}
	var corners [8]float64
	var cornerOffsets [8]float64
	haveCorner, haveOffset := 0, 0
	pos := 0
	for pos < len(body) {
		tag, tl, err := berOID(body[pos:])
		if err != nil {
			return nil, err
		}
		vl, ll, err := ber(body[pos+tl:])
		if err != nil {
			return nil, err
		}
		start := pos + tl + ll
		if start+vl > len(body) {
			return nil, errors.New("klv: value past end")
		}
		v := body[start : start+vl]
		if tag == 1 && vl == 2 {
			end := 16 + l + start
			if got, want := checksum(pkt[:end]), binary.BigEndian.Uint16(v); got != want {
				return nil, ErrChecksum
			}
		}
		u.set(tag, v, &corners, &cornerOffsets, &haveCorner, &haveOffset)
		pos = start + vl
	}
	u.HasSensor, u.HasFrame = u.sensorParts == bothParts, u.frameParts == bothParts
	if haveCorner == 0xff {
		for i := 0; i < 4; i++ {
			u.Corners = append(u.Corners, Corner{corners[2*i], corners[2*i+1]})
		}
	} else if haveOffset == 0xff && u.HasFrame {
		for i := 0; i < 4; i++ {
			u.Corners = append(u.Corners, Corner{u.FrameLat + cornerOffsets[2*i], u.FrameLon + cornerOffsets[2*i+1]})
		}
	}
	return u, nil
}

func (u *UAS) set(tag int, v []byte, corners, offsets *[8]float64, haveCorner, haveOffset *int) {
	if tag >= tagFirstCornerOffset && tag < tagFirstCornerOffset+cornerValues {
		if x, ok := scaleS(v, cornerOffsetSpanDegrees); ok && len(v) == 2 {
			offsets[tag-tagFirstCornerOffset] = x
			*haveOffset |= 1 << (tag - tagFirstCornerOffset)
		}
		return
	}
	if tag >= tagFirstCorner && tag < tagFirstCorner+cornerValues {
		i := tag - tagFirstCorner
		span := latitudeSpanDegrees
		if i%2 == 1 {
			span = longitudeSpanDegrees
		}
		if x, ok := scaleS(v, span); ok && len(v) == 4 {
			corners[i] = x
			*haveCorner |= 1 << i
		}
		return
	}
	switch tag {
	case tagTimestamp:
		if len(v) == 8 {
			us := binary.BigEndian.Uint64(v)
			u.Time = time.UnixMicro(int64(us)).UTC()
		}
	case tagMissionID:
		u.Mission = string(v)
	case tagTailNumber:
		u.TailNumber = string(v)
	case tagPlatformHeading:
		if len(v) == 2 {
			u.Heading, u.HasHeading = scaleU(v, 0, fullTurnDegrees), true
		}
	case tagPlatformPitch:
		u.Pitch, _ = scaleS(v, pitchSpanDegrees)
	case tagPlatformRoll:
		u.Roll, _ = scaleS(v, rollSpanDegrees)
	case tagPlatformDesignation:
		u.Designation = string(v)
	case tagSensorName:
		u.SensorName = string(v)
	case tagSensorLatitude:
		if x, ok := scaleS(v, latitudeSpanDegrees); ok && len(v) == 4 {
			u.SensorLat = x
			u.sensorParts |= latitudePart
		}
	case tagSensorLongitude:
		if x, ok := scaleS(v, longitudeSpanDegrees); ok && len(v) == 4 {
			u.SensorLon = x
			u.sensorParts |= longitudePart
		}
	case tagSensorAltitude:
		if len(v) == 2 {
			u.SensorAlt, u.HasAlt = scaleU(v, minAltitudeMeters, maxAltitudeMeters), true
		}
	case tagHorizontalFOV:
		if len(v) == 2 {
			u.HFOV, u.HasFOV = scaleU(v, 0, maxFOVDegrees), true
		}
	case tagVerticalFOV:
		if len(v) == 2 {
			u.VFOV = scaleU(v, 0, maxFOVDegrees)
		}
	case tagSensorRelAzimuth:
		if len(v) == 4 {
			u.SensorRelAzimuth, u.HasRelAz = scaleU(v, 0, fullTurnDegrees), true
		}
	case tagSensorRelElevation:
		if x, ok := scaleS(v, longitudeSpanDegrees); ok && len(v) == 4 {
			u.SensorRelElev, u.HasRelElev = x, true
		}
	case tagSensorRelRoll:
		if len(v) == 4 {
			u.SensorRelRoll = scaleU(v, 0, fullTurnDegrees)
		}
	case tagSlantRange:
		if len(v) == 4 {
			u.SlantRange, u.HasSlant = scaleU(v, 0, maxSlantRangeMeters), true
		}
	case tagFrameCenterLatitude:
		if x, ok := scaleS(v, latitudeSpanDegrees); ok && len(v) == 4 {
			u.FrameLat = x
			u.frameParts |= latitudePart
		}
	case tagFrameCenterLongitude:
		if x, ok := scaleS(v, longitudeSpanDegrees); ok && len(v) == 4 {
			u.FrameLon = x
			u.frameParts |= longitudePart
		}
	case tagFrameCenterElevation:
		if len(v) == 2 {
			u.FrameElev, u.HasFrameElevation = scaleU(v, minAltitudeMeters, maxAltitudeMeters), true
		}
	case tagGroundSpeed:
		if len(v) == 1 {
			u.GroundSpeed, u.HasGroundSpeed = float64(v[0]), true
		}
	case tagSensorEllipsoidHeight:
		if len(v) == 2 {
			u.SensorHAE, u.HasHAE = scaleU(v, minAltitudeMeters, maxAltitudeMeters), true
		}
	}
}

func appendBER(b []byte, n int) []byte {
	switch {
	case n < 0x80:
		return append(b, byte(n))
	case n < 0x100:
		return append(b, 0x81, byte(n))
	default:
		return append(b, 0x82, byte(n>>8), byte(n))
	}
}

type Item struct {
	Tag   int
	Value []byte
}

func Encode(items []Item) []byte {
	var body []byte
	for _, it := range items {
		body = append(body, byte(it.Tag))
		body = appendBER(body, len(it.Value))
		body = append(body, it.Value...)
	}
	total := len(body) + 4
	pkt := append([]byte(nil), UASKey...)
	pkt = appendBER(pkt, total)
	pkt = append(pkt, body...)
	pkt = append(pkt, 1, 2)
	cs := checksum(pkt)
	return append(pkt, byte(cs>>8), byte(cs))
}

func EncodeU(x, lo, hi float64, size int) []byte {
	max := math.Pow(2, float64(8*size)) - 1
	v := uint64(math.Round((x - lo) * max / (hi - lo)))
	out := make([]byte, size)
	for i := size - 1; i >= 0; i-- {
		out[i] = byte(v)
		v >>= 8
	}
	return out
}

func EncodeS(x, span float64, size int) []byte {
	max := math.Pow(2, float64(8*size)) - 2
	v := int64(math.Round(x * max / span))
	out := make([]byte, size)
	for i := size - 1; i >= 0; i-- {
		out[i] = byte(v)
		v >>= 8
	}
	return out
}
