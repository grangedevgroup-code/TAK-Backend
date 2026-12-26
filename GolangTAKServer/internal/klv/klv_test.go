package klv

import (
	"encoding/binary"
	"math"
	"testing"
	"time"
)

func near(a, b, tol float64) bool { return math.Abs(a-b) <= tol }

func Sample(lat, lon float64) []byte {
	ts := make([]byte, 8)
	binary.BigEndian.PutUint64(ts, uint64(time.Date(2026, 10, 8, 12, 0, 0, 0, time.UTC).UnixMicro()))
	return Encode([]Item{
		{2, ts},
		{3, []byte("MISSION 7")},
		{5, EncodeU(90, 0, 360, 2)},
		{6, EncodeS(-5, 40, 2)},
		{10, []byte("RAVEN 1")},
		{11, []byte("EO")},
		{13, EncodeS(lat, 180, 4)},
		{14, EncodeS(lon, 360, 4)},
		{15, EncodeU(350, -900, 19000, 2)},
		{16, EncodeU(30, 0, 180, 2)},
		{17, EncodeU(20, 0, 180, 2)},
		{18, EncodeU(45, 0, 360, 4)},
		{19, EncodeS(-30, 360, 4)},
		{21, EncodeU(800, 0, 5000000, 4)},
		{23, EncodeS(lat+0.005, 180, 4)},
		{24, EncodeS(lon+0.005, 360, 4)},
		{25, EncodeU(10, -900, 19000, 2)},
		{26, EncodeS(0.001, 0.15, 2)}, {27, EncodeS(-0.001, 0.15, 2)},
		{28, EncodeS(0.001, 0.15, 2)}, {29, EncodeS(0.001, 0.15, 2)},
		{30, EncodeS(-0.001, 0.15, 2)}, {31, EncodeS(0.001, 0.15, 2)},
		{32, EncodeS(-0.001, 0.15, 2)}, {33, EncodeS(-0.001, 0.15, 2)},
		{56, []byte{25}},
	})
}

func TestParseUAS(t *testing.T) {
	pkt := Sample(38.8895, -77.0353)
	u, err := Parse(pkt)
	if err != nil {
		t.Fatal(err)
	}
	if !u.HasSensor || !near(u.SensorLat, 38.8895, 1e-6) || !near(u.SensorLon, -77.0353, 1e-6) {
		t.Fatalf("sensor %v %v %v", u.HasSensor, u.SensorLat, u.SensorLon)
	}
	if !near(u.Heading, 90, 0.01) || !near(u.Pitch, -5, 0.01) || !near(u.SensorAlt, 350, 0.5) ||
		!near(u.HFOV, 30, 0.01) ||
		!near(u.VFOV, 20, 0.01) {
		t.Fatalf("attitude %+v", u)
	}
	if !near(u.SensorAzimuth(), 135, 0.01) || !near(u.SensorRelElev, -30, 0.01) || !near(u.SlantRange, 800, 1) {
		t.Fatalf("sensor pointing %v %v %v", u.SensorAzimuth(), u.SensorRelElev, u.SlantRange)
	}
	if !u.HasFrame || !near(u.FrameLat, 38.8945, 1e-6) || len(u.Corners) != 4 ||
		!near(u.Corners[0].Lat, 38.8955, 1e-5) {
		t.Fatalf("frame %v %v %v", u.HasFrame, u.FrameLat, u.Corners)
	}
	if u.Name() != "RAVEN 1" || u.SensorName != "EO" || u.GroundSpeed != 25 || u.Time.Year() != 2026 {
		t.Fatalf("names %q %q %v %v", u.Name(), u.SensorName, u.GroundSpeed, u.Time)
	}
}

func TestChecksumAndSearch(t *testing.T) {
	pkt := Sample(10, 20)
	bad := append([]byte(nil), pkt...)
	bad[30] ^= 0xff
	if _, err := Parse(bad); err != ErrChecksum {
		t.Fatalf("corrupted packet: %v", err)
	}
	stream := append(append(append([]byte{0, 1, 2, 3, 4}, pkt...), 9, 9), Sample(11, 21)...)
	found := FindAll(stream)
	if len(found) != 2 {
		t.Fatalf("found %d packets", len(found))
	}
	u, err := Parse(found[1])
	if err != nil || !near(u.SensorLat, 11, 1e-6) {
		t.Fatalf("second packet: %v %v", u, err)
	}
	if _, err := Parse(pkt[:20]); err == nil {
		t.Fatal("truncated packet accepted")
	}
}

func TestAPositionNeedsBothHalves(t *testing.T) {
	lat, lon := EncodeS(40, 180, 4), EncodeS(-75, 360, 4)
	none := []byte{0x80, 0, 0, 0}
	for name, c := range map[string]struct {
		items         []Item
		sensor, frame bool
	}{
		"both":               {[]Item{{13, lat}, {14, lon}, {23, lat}, {24, lon}}, true, true},
		"reversed":           {[]Item{{24, lon}, {23, lat}, {14, lon}, {13, lat}}, true, true},
		"only latitudes":     {[]Item{{13, lat}, {23, lat}}, false, false},
		"only longitudes":    {[]Item{{14, lon}, {24, lon}}, false, false},
		"unknown longitudes": {[]Item{{13, lat}, {14, none}, {23, lat}, {24, none}}, false, false},
		"empty values":       {[]Item{{13, nil}, {14, nil}}, false, false},
	} {
		u, err := Parse(Encode(c.items))
		if err != nil || u.HasSensor != c.sensor || u.HasFrame != c.frame {
			t.Errorf("%s: sensor %v, frame %v, %v", name, u.HasSensor, u.HasFrame, err)
		}
	}
}

func TestEveryUASValueIsRead(t *testing.T) {
	items := []Item{{4, []byte("N123")}, {7, EncodeS(12, 100, 2)}, {20, EncodeU(200, 0, 360, 4)}, {75, EncodeU(420, -900, 19000, 2)}}
	for i := range 8 {
		span := 180.0
		if i%2 == 1 {
			span = 360
		}
		items = append(items, Item{82 + i, EncodeS(float64(i+1), span, 4)})
	}
	u, err := Parse(Encode(items))
	if err != nil {
		t.Fatal(err)
	}
	if u.Name() != "N123" || !near(u.Roll, 12, 0.01) || !near(u.SensorRelRoll, 200, 0.01) || !u.HasHAE || !near(u.SensorHAE, 420, 0.5) {
		t.Errorf("the values are %+v", u)
	}
	if len(u.Corners) != 4 || !near(u.Corners[0].Lat, 1, 1e-6) || !near(u.Corners[3].Lon, 8, 1e-6) {
		t.Errorf("the corners are %v", u.Corners)
	}
	if (&UAS{Mission: " "}).Name() != "" {
		t.Error("a drone without a name has one")
	}
}

func TestDamagedPacketsAreRefused(t *testing.T) {
	body := func(b ...byte) []byte { return append(append(append([]byte(nil), UASKey...), byte(len(b))), b...) }
	for name, pkt := range map[string][]byte{
		"empty":               nil,
		"other key":           make([]byte, 40),
		"no length":           UASKey,
		"bad length":          append(append([]byte(nil), UASKey...), 0x80, 1),
		"huge length":         append(append([]byte(nil), UASKey...), 0x84, 0xff, 0xff, 0xff, 0xff, 1, 2),
		"largest 32-bit":      append(append([]byte(nil), UASKey...), 0x84, 0x7f, 0xff, 0xff, 0xff, 1, 2),
		"long tag":            body(0xff, 0xff, 0xff, 0xff, 0xff),
		"tag without length":  body(13),
		"value past the end":  body(13, 4, 1),
		"huge value":          body(13, 0x84, 0xff, 0xff, 0xff, 0xff, 1),
		"largest 32-bit item": body(13, 0x84, 0x7f, 0xff, 0xff, 0xff, 1),
	} {
		if u, err := Parse(pkt); err == nil {
			t.Errorf("%s was read as %+v", name, u)
		}
		if found := FindAll(pkt); name != "value past the end" && len(found) > 1 {
			t.Errorf("%s holds %d packets", name, len(found))
		}
	}
}
