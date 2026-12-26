package server

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

const testShip = 367000001

type shipMessage struct {
	kind    uint64
	bits    int
	numbers map[aisField]uint64
	texts   map[aisField]string
}

// payload packs the message into the letters an AIS receiver sends.
func (m shipMessage) payload(mmsi uint64) (string, int) {
	bits := make([]byte, m.bits)
	put := func(start, size int, v uint64) {
		for i := range size {
			bits[start+i] = byte(v >> (size - 1 - i) & 1)
		}
	}
	put(aisMessageType.start, aisMessageType.bits, m.kind)
	put(aisMMSI.start, aisMMSI.bits, mmsi)
	for f, v := range m.numbers {
		put(f.start, f.bits, v)
	}
	for f, text := range m.texts {
		for i := range len(text) {
			put(f.start+i*6, 6, uint64(text[i])&0x3f)
		}
	}
	fill := (6 - len(bits)%6) % 6
	bits = append(bits, make([]byte, fill)...)
	var out strings.Builder
	for i := 0; i < len(bits); i += 6 {
		var c byte
		for _, b := range bits[i : i+6] {
			c = c<<1 | b
		}
		if c += '0'; c > 'W' {
			c += 8
		}
		out.WriteByte(c)
	}
	return out.String(), fill
}

func nmeaLine(body string) string {
	var sum byte
	for i := range len(body) {
		sum ^= body[i]
	}
	return fmt.Sprintf("!%s*%02X", body, sum)
}

func (m shipMessage) line(mmsi uint64) string {
	payload, fill := m.payload(mmsi)
	return nmeaLine(fmt.Sprintf("AIVDM,1,1,,A,%s,%d", payload, fill))
}

// at is a position report in the given layout, 12.5 knots on a course of 90 degrees.
func at(kind uint64, l aisPositionLayout, bits int, lat, lon float64) shipMessage {
	const heading = 88
	units := func(degrees float64, size int) uint64 {
		return uint64(int64(degrees*aisUnitsPerDegree)) & (1<<size - 1)
	}
	return shipMessage{kind: kind, bits: bits, numbers: map[aisField]uint64{
		l.latitude: units(lat, l.latitude.bits), l.longitude: units(lon, l.longitude.bits),
		l.speed: 125, l.course: 900, l.heading: heading,
	}, texts: map[aisField]string{}}
}

func TestSmallShipsAreShownWithTheirDetails(t *testing.T) {
	d := newAISDecoder()
	want := func(name string, got map[string]any, values map[string]any) {
		t.Helper()
		if got == nil {
			t.Fatalf("%s was not decoded", name)
		}
		for k, v := range values {
			if fmt.Sprint(got[k]) != fmt.Sprint(v) {
				t.Errorf("%s: %s is %v, want %v", name, k, got[k], v)
			}
		}
	}
	small := at(aisClassBPositionReport, aisClassBPosition, 168, 47.5, -122.25)
	want("a class B report", d.Line(small.line(testShip)), map[string]any{"LATITUDE": 47.5, "LONGITUDE": -122.25, "SOG": 12.5, "COG": 90, "HEADING": 88})

	name := shipMessage{kind: aisStaticDataReport, bits: 168, texts: map[aisField]string{aisStaticName: "SEA OTTER"}}
	details := shipMessage{kind: aisStaticDataReport, bits: 168, numbers: map[aisField]uint64{aisStaticPart: aisStaticPartB, aisStaticShipType: 37},
		texts: map[aisField]string{aisStaticCallsign: "WDX123"}}
	for _, m := range []shipMessage{name, details} {
		if got := d.Line(m.line(testShip)); got != nil {
			t.Errorf("a message without a position gave %v", got)
		}
	}
	unknown := at(aisClassBPositionReport, aisClassBPosition, 168, 47.5, -122.25)
	unknown.numbers[aisClassBPosition.speed] = aisSpeedUnavailable
	unknown.numbers[aisClassBPosition.course] = aisCourseUnavailable
	unknown.numbers[aisClassBPosition.heading] = 511
	want("a report without speed", d.Line(unknown.line(testShip)), map[string]any{
		"NAME": "SEA OTTER", "CALLSIGN": "WDX123", "TYPE": 37, "SOG": nil, "COG": nil, "HEADING": nil})

	extended := at(aisClassBExtendedReport, aisClassBPosition, 312, -33.5, 151.25)
	extended.numbers[aisClassBExtendedShipType] = 36
	extended.texts[aisClassBExtendedName] = "WIND DANCER"
	want("an extended report", d.Line(extended.line(testShip+1)), map[string]any{"NAME": "WIND DANCER", "TYPE": 36, "LATITUDE": -33.5})
}

func TestShipMessagesThatCannotBeUsedAreSkipped(t *testing.T) {
	d := newAISDecoder()
	short := func(kind uint64, bits int) string { return shipMessage{kind: kind, bits: bits}.line(testShip) }
	for name, line := range map[string]string{
		"a checksum that is no number": "!AIVDM,1,1,,A,15RTgt0PAso;90TKcjM8h6g208CQ,0*ZZ",
		"no checksum":                  "!AIVDM,1,1,,A,15RTgt0PAso;90TKcjM8h6g208CQ,0",
		"another sentence":             nmeaLine("GPGGA,1,1,,A,15RTgt0PAso;90TKcjM8h6g208CQ,0"),
		"missing parts":                nmeaLine("AIVDM,1,1,,A"),
		"part 3 of 2":                  nmeaLine("AIVDM,2,3,1,A,15RTgt0PAso;90TKcjM8h6g208CQ,0"),
		"a second part alone":          nmeaLine("AIVDM,2,2,9,A,15RTgt0PAso;90TKcjM8h6g208CQ,0"),
		"letters outside the alphabet": nmeaLine("AIVDM,1,1,,A,15RTgt0PAso~~~TKcjM8h6g208CQ,0"),
		"a short message":              nmeaLine("AIVDM,1,1,,A,15,0"),
		"no ship number":               at(aisPositionScheduled, aisClassAPosition, 168, 1, 1).line(0),
		"a cut off class A report":     short(aisPositionScheduled, 100),
		"a cut off extended report":    short(aisClassBExtendedReport, 168),
		"cut off voyage details":       short(aisStaticAndVoyage, 168),
		"a position off the globe":     at(aisPositionScheduled, aisClassAPosition, 168, 91, 181).line(testShip),
		"a kind nobody needs":          short(4, 168),
	} {
		if got := d.Line(line); got != nil {
			t.Errorf("%s gave %v", name, got)
		}
	}
	part := shipMessage{kind: aisStaticDataReport, bits: 90, numbers: map[aisField]uint64{aisStaticPart: aisStaticPartB}}
	if got := d.Line(part.line(testShip)); got != nil || d.vessels[testShip]["TYPE"] != nil {
		t.Errorf("cut off details gave %v and %v", got, d.vessels[testShip])
	}
}

func TestShipsAndPartsAreForgotten(t *testing.T) {
	d := newAISDecoder()
	name := shipMessage{kind: aisStaticDataReport, bits: 168, texts: map[aisField]string{aisStaticName: "GONE"}}
	d.Line(name.line(testShip))
	d.Line(nmeaLine("AIVDM,2,1,7,A,55?MbV02,0"))
	if len(d.vessels) != 1 || len(d.pending) != 1 {
		t.Fatalf("%d ships and %d unfinished messages are known", len(d.vessels), len(d.pending))
	}
	d.seen[testShip] = time.Now().Add(-2 * aisVesselMemory)
	d.pending["7/A"].at = time.Now().Add(-2 * nmeaFragmentTimeout)
	d.cleaned = time.Now().Add(-2 * aisCleanInterval)
	d.Line(name.line(testShip + 1))
	if d.vessels[testShip] != nil || d.vessels[testShip+1] == nil || len(d.seen) != 1 || len(d.pending) != 0 {
		t.Errorf("the ships %v and %d unfinished messages are still known", d.vessels, len(d.pending))
	}
	for i := range nmeaMaxUnfinished * 2 {
		d.Line(nmeaLine(fmt.Sprintf("AIVDM,2,1,x%d,A,55?MbV02,0", i)))
	}
	if len(d.pending) > nmeaMaxUnfinished {
		t.Errorf("%d unfinished messages are kept", len(d.pending))
	}
	for i := range uint64(aisMaxVessels + 10) {
		d.Line(name.line(testShip + i))
	}
	last := int64(testShip + aisMaxVessels + 9)
	if len(d.vessels) > aisMaxVessels || len(d.vessels) != len(d.seen) || d.vessels[last] == nil {
		t.Errorf("%d ships are known, %d with a time, the newest is %v", len(d.vessels), len(d.seen), d.vessels[last])
	}
}
