package server

import (
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

type aisBits []byte

// Where one field sits in an AIS message, counted in bits.
type aisField struct{ start, bits int }

// Where the position fields sit in one kind of position report.
type aisPositionLayout struct {
	minBits   int
	speed     aisField
	longitude aisField
	latitude  aisField
	course    aisField
	heading   aisField
}

// AIS message types this decoder reads.
const (
	aisPositionScheduled    = 1
	aisPositionAssigned     = 2
	aisPositionInterrogated = 3
	aisStaticAndVoyage      = 5
	aisClassBPositionReport = 18
	aisClassBExtendedReport = 19
	aisStaticDataReport     = 24
)

const (
	// Payload characters carry six bits each, offset from ASCII with a gap between the two ranges.
	aisArmorOffset  = 48
	aisArmorGapFrom = 40
	aisArmorGapSize = 8
	aisMaxSixBit    = 63

	// Six-bit text values below this map to the letters that start at ASCII 64.
	aisTextLetterLimit = 32
	aisTextLetterShift = 64

	// Positions are in 1/10000 of a minute.
	aisUnitsPerDegree = 600000

	// Values that mean the field is not available.
	aisSpeedUnavailable  = 1023
	aisCourseUnavailable = 3600

	aisMinMessageBits      = 38
	aisClassBExtendedBits  = 271
	aisStaticAndVoyageBits = 420
	aisStaticPartBBits     = 132
	aisStaticPartA         = 0
	aisStaticPartB         = 1

	nmeaMinSentenceChars = 10
	nmeaMaxFragments     = 9
	nmeaFragmentTimeout  = 10 * time.Second
	nmeaMaxUnfinished    = 1000
	aisMaxVessels        = 20000
	aisVesselMemory      = time.Hour
	aisCleanInterval     = time.Minute
)

var (
	aisMessageType = aisField{start: 0, bits: 6}
	aisMMSI        = aisField{start: 8, bits: 30}

	aisClassAPosition = aisPositionLayout{
		minBits:   137,
		speed:     aisField{start: 50, bits: 10},
		longitude: aisField{start: 61, bits: 28},
		latitude:  aisField{start: 89, bits: 27},
		course:    aisField{start: 116, bits: 12},
		heading:   aisField{start: 128, bits: 9},
	}
	aisClassBPosition = aisPositionLayout{
		minBits:   133,
		speed:     aisField{start: 46, bits: 10},
		longitude: aisField{start: 57, bits: 28},
		latitude:  aisField{start: 85, bits: 27},
		course:    aisField{start: 112, bits: 12},
		heading:   aisField{start: 124, bits: 9},
	}

	aisClassBExtendedName     = aisField{start: 143, bits: 120}
	aisClassBExtendedShipType = aisField{start: 263, bits: 8}

	aisVoyageIMO         = aisField{start: 40, bits: 30}
	aisVoyageCallsign    = aisField{start: 70, bits: 42}
	aisVoyageName        = aisField{start: 112, bits: 120}
	aisVoyageShipType    = aisField{start: 232, bits: 8}
	aisVoyageDestination = aisField{start: 302, bits: 120}

	aisStaticPart     = aisField{start: 38, bits: 2}
	aisStaticName     = aisField{start: 40, bits: 120}
	aisStaticShipType = aisField{start: 40, bits: 8}
	aisStaticCallsign = aisField{start: 90, bits: 42}
)

func aisArmor(payload string, fill int) aisBits {
	bits := make(aisBits, 0, len(payload)*6)
	for i := 0; i < len(payload); i++ {
		c := int(payload[i]) - aisArmorOffset
		if c > aisArmorGapFrom {
			c -= aisArmorGapSize
		}
		if c < 0 || c > aisMaxSixBit {
			return nil
		}
		for b := 5; b >= 0; b-- {
			bits = append(bits, byte(c>>b&1))
		}
	}
	if fill > 0 && fill <= len(bits) {
		bits = bits[:len(bits)-fill]
	}
	return bits
}

func (b aisBits) uint(start, n int) uint64 {
	if start+n > len(b) {
		return 0
	}
	var v uint64
	for i := start; i < start+n; i++ {
		v = v<<1 | uint64(b[i])
	}
	return v
}

func (b aisBits) int(start, n int) int64 {
	v := b.uint(start, n)
	if n > 0 && v&(1<<(n-1)) != 0 {
		return int64(v) - int64(1)<<n
	}
	return int64(v)
}

func (b aisBits) field(f aisField) uint64 { return b.uint(f.start, f.bits) }

func (b aisBits) signed(f aisField) int64 { return b.int(f.start, f.bits) }

func (b aisBits) textField(f aisField) string { return b.text(f.start, f.bits) }

func (b aisBits) text(start, n int) string {
	if start >= len(b) {
		return ""
	}
	if start+n > len(b) {
		n = (len(b) - start) / 6 * 6
	}
	var sb strings.Builder
	for i := start; i+6 <= start+n; i += 6 {
		c := byte(b.uint(i, 6))
		if c < aisTextLetterLimit {
			c += aisTextLetterShift
		}
		sb.WriteByte(c)
	}
	return strings.TrimSpace(strings.TrimRight(sb.String(), "@ "))
}

func nmeaChecksumOK(line string) bool {
	star := strings.LastIndexByte(line, '*')
	if star < 1 || len(line) < star+3 {
		return false
	}
	want, err := strconv.ParseUint(line[star+1:star+3], 16, 8)
	if err != nil {
		return false
	}
	var sum byte
	for i := 1; i < star; i++ {
		sum ^= line[i]
	}
	return sum == byte(want)
}

type aisPart struct {
	parts []string
	at    time.Time
}

type aisDecoder struct {
	mu      sync.Mutex
	pending map[string]*aisPart
	vessels map[int64]map[string]any
	seen    map[int64]time.Time
	cleaned time.Time
}

func newAISDecoder() *aisDecoder {
	return &aisDecoder{
		pending: map[string]*aisPart{},
		vessels: map[int64]map[string]any{},
		seen:    map[int64]time.Time{},
	}
}

func (d *aisDecoder) Line(line string) map[string]any {
	line = strings.TrimSpace(line)
	if i := strings.LastIndexByte(line, '\\'); i >= 0 {
		line = line[i+1:]
	}
	if len(line) < nmeaMinSentenceChars || line[0] != '!' || !nmeaChecksumOK(line) {
		return nil
	}
	head := line[3:6]
	if head != "VDM" && head != "VDO" {
		return nil
	}
	f := strings.Split(line[:strings.LastIndexByte(line, '*')], ",")
	if len(f) < 7 {
		return nil
	}
	total, _ := strconv.Atoi(f[1])
	num, _ := strconv.Atoi(f[2])
	fill, _ := strconv.Atoi(f[6])
	if total < 1 || num < 1 || num > total || total > nmeaMaxFragments {
		return nil
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if time.Since(d.cleaned) > aisCleanInterval {
		d.forgetOld(aisVesselMemory)
	}
	payload := f[5]
	if total > 1 {
		key := f[3] + "/" + f[4]
		p := d.pending[key]
		if num == 1 || p == nil || len(p.parts) != num-1 || time.Since(p.at) > nmeaFragmentTimeout {
			if num != 1 {
				delete(d.pending, key)
				return nil
			}
			if len(d.pending) >= nmeaMaxUnfinished {
				clear(d.pending)
			}
			p = &aisPart{at: time.Now()}
			d.pending[key] = p
		}
		p.parts = append(p.parts, payload)
		if num < total {
			return nil
		}
		delete(d.pending, key)
		payload = strings.Join(p.parts, "")
	}
	bits := aisArmor(payload, fill)
	if len(bits) < aisMinMessageBits {
		return nil
	}
	return d.decode(bits)
}

// vessel returns what is known about a ship and notes that it was heard.
func (d *aisDecoder) vessel(mmsi int64) map[string]any {
	v := d.vessels[mmsi]
	if v == nil {
		if len(d.vessels) >= aisMaxVessels {
			d.forgetOld(d.medianAge())
		}
		v = map[string]any{"MMSI": float64(mmsi)}
		d.vessels[mmsi] = v
	}
	d.seen[mmsi] = time.Now()
	return v
}

// medianAge is how long ago the middle ship was heard, with as many ships heard before it as after it.
func (d *aisDecoder) medianAge() time.Duration {
	heard := slices.SortedFunc(maps.Values(d.seen), time.Time.Compare)
	return time.Since(heard[len(heard)/2])
}

// forgetOld drops ships not heard for longer than the age and messages whose other parts never came.
func (d *aisDecoder) forgetOld(age time.Duration) {
	now := time.Now()
	d.cleaned = now
	maps.DeleteFunc(d.seen, func(mmsi int64, heard time.Time) bool {
		old := now.Sub(heard) >= age
		if old {
			delete(d.vessels, mmsi)
		}
		return old
	})
	maps.DeleteFunc(d.pending, func(_ string, p *aisPart) bool { return now.Sub(p.at) > nmeaFragmentTimeout })
}

func (d *aisDecoder) position(v map[string]any, lon, lat int64, sog, cog, hdg uint64) map[string]any {
	la, lo := float64(lat)/aisUnitsPerDegree, float64(lon)/aisUnitsPerDegree
	if !onGlobe(la, lo) {
		return nil
	}
	v["LATITUDE"], v["LONGITUDE"] = la, lo
	if sog < aisSpeedUnavailable {
		v["SOG"] = float64(sog) / 10
	} else {
		delete(v, "SOG")
	}
	if cog < aisCourseUnavailable {
		v["COG"] = float64(cog) / 10
	} else {
		delete(v, "COG")
	}
	if hdg < 360 {
		v["HEADING"] = float64(hdg)
	} else {
		delete(v, "HEADING")
	}
	return maps.Clone(v)
}

func (d *aisDecoder) decode(b aisBits) map[string]any {
	typ := b.field(aisMessageType)
	mmsi := int64(b.field(aisMMSI))
	if mmsi <= 0 {
		return nil
	}
	switch typ {
	case aisPositionScheduled, aisPositionAssigned, aisPositionInterrogated:
		return d.positionReport(b, d.vessel(mmsi), aisClassAPosition)
	case aisClassBPositionReport:
		return d.positionReport(b, d.vessel(mmsi), aisClassBPosition)
	case aisClassBExtendedReport:
		if len(b) < aisClassBExtendedBits {
			return nil
		}
		v := d.vessel(mmsi)
		if n := b.textField(aisClassBExtendedName); n != "" {
			v["NAME"] = n
		}
		v["TYPE"] = float64(b.field(aisClassBExtendedShipType))
		return d.positionReport(b, v, aisClassBPosition)
	case aisStaticAndVoyage:
		if len(b) < aisStaticAndVoyageBits {
			return nil
		}
		v := d.vessel(mmsi)
		if imo := b.field(aisVoyageIMO); imo > 0 {
			v["IMO"] = float64(imo)
		}
		if c := b.textField(aisVoyageCallsign); c != "" {
			v["CALLSIGN"] = c
		}
		if n := b.textField(aisVoyageName); n != "" {
			v["NAME"] = n
		}
		v["TYPE"] = float64(b.field(aisVoyageShipType))
		if dst := b.textField(aisVoyageDestination); dst != "" {
			v["DEST"] = dst
		}
	case aisStaticDataReport:
		v := d.vessel(mmsi)
		switch b.field(aisStaticPart) {
		case aisStaticPartA:
			if n := b.textField(aisStaticName); n != "" {
				v["NAME"] = n
			}
		case aisStaticPartB:
			if len(b) < aisStaticPartBBits {
				return nil
			}
			v["TYPE"] = float64(b.field(aisStaticShipType))
			if c := b.textField(aisStaticCallsign); c != "" {
				v["CALLSIGN"] = c
			}
		}
	}
	return nil
}

func (d *aisDecoder) positionReport(b aisBits, v map[string]any, l aisPositionLayout) map[string]any {
	if len(b) < l.minBits {
		return nil
	}
	return d.position(
		v,
		b.signed(l.longitude),
		b.signed(l.latitude),
		b.field(l.speed),
		b.field(l.course),
		b.field(l.heading),
	)
}
