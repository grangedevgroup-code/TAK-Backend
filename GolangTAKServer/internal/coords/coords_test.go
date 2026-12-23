package coords

import (
	"math"
	"testing"
)

// metersApart returns the rough ground distance between two positions, good to a few centimeters at these spans.
func metersApart(lat1, lon1, lat2, lon2 float64) float64 {
	const metersPerDegree = 111320
	dLat := (lat2 - lat1) * metersPerDegree
	dLon := (lon2 - lon1) * metersPerDegree * math.Cos(lat1*math.Pi/180)
	return math.Hypot(dLat, dLon)
}

// UTM values from PROJ's cs2cs and the MGRS letters they give under the standard lettering.
var references = []struct {
	lat, lon       float64
	zone           int
	easting, north float64
	mgrs           string
}{
	{38.8895, -77.0353, 18, 323478.063, 4306483.242, "18S UJ 23478 06483"},
	{51.5007, -0.1246, 30, 699567.540, 5709427.563, "30U XC 99567 09427"},
	{-33.8568, 151.2153, 56, 334900.570, 6252288.753, "56H LH 34900 52288"},
	{60, 5, 32, 276979.926, 6658157.202, "32V KM 76979 58157"},
	{78, 15, 33, 500000, 8658369.586, "33X WG 00000 58369"},
	{0.5, 0.5, 31, 221734.222, 55318.040, "31N BA 21734 55318"},
}

func TestUTMMatchesProj(t *testing.T) {
	for _, r := range references {
		if zone := Zone(r.lat, r.lon); zone != r.zone {
			t.Errorf("%v,%v: zone %d, want %d", r.lat, r.lon, zone, r.zone)
		}
		easting, northing := ToUTM(r.lat, r.lon, r.zone)
		if r.lat < 0 {
			northing += utmFalseNorthingSouth
		}
		if math.Abs(easting-r.easting) > 0.01 || math.Abs(northing-r.north) > 0.01 {
			t.Errorf("%v,%v: UTM %.3f %.3f, PROJ says %.3f %.3f", r.lat, r.lon, easting, northing, r.easting, r.north)
		}
		lat, lon := FromUTM(r.zone, r.lat < 0, r.easting, r.north)
		if d := metersApart(lat, lon, r.lat, r.lon); d > 0.01 {
			t.Errorf("%v,%v: back from UTM lands %.3f m away at %v,%v", r.lat, r.lon, d, lat, lon)
		}
	}
}

func TestZonesAroundNorwayAndSvalbard(t *testing.T) {
	cases := []struct {
		name     string
		lat, lon float64
		zone     int
	}{
		{"south of the widened Norway zone", 55.9, 4, 31},
		{"south edge of the widened Norway zone", 56, 3, 32},
		{"west of the widened Norway zone", 60, 2.9, 31},
		{"north of the widened Norway zone", 64, 4, 31},
		{"south of Svalbard", 71.9, 10, 32},
		{"west of Svalbard", 75, -0.1, 30},
		{"first Svalbard zone", 72, 0, 31},
		{"second Svalbard zone", 75, 9, 33},
		{"third Svalbard zone", 75, 21, 35},
		{"last Svalbard zone", 75, 33, 37},
		{"east of Svalbard", 75, 42, 38},
		{"the pole", 90, 10, 33},
	}
	for _, c := range cases {
		if zone := Zone(c.lat, c.lon); zone != c.zone {
			t.Errorf("%s: zone %d, want %d", c.name, zone, c.zone)
		}
	}
}

func TestMGRSRoundTrips(t *testing.T) {
	for _, r := range references {
		if got := MGRS(r.lat, r.lon); got != r.mgrs {
			t.Errorf("%v,%v: MGRS %q, want %q", r.lat, r.lon, got, r.mgrs)
		}
		lat, lon, err := Parse(r.mgrs)
		if err != nil {
			t.Fatalf("%s: %v", r.mgrs, err)
		}
		if again := MGRS(lat, lon); again != r.mgrs {
			t.Errorf("%s read back and written again is %s", r.mgrs, again)
		}
		if d := metersApart(lat, lon, r.lat, r.lon); d > 1.5 {
			t.Errorf("%s reads back %.2f m away at %v,%v", r.mgrs, d, lat, lon)
		}
	}
}

func TestShortMGRSGivesTheSquareMiddle(t *testing.T) {
	coarse, coarseLon, err := Parse("18suj2306")
	if err != nil {
		t.Fatal(err)
	}
	middle, middleLon := FromUTM(18, false, 323500, 4306500)
	if metersApart(coarse, coarseLon, middle, middleLon) > 0.01 {
		t.Fatalf("1 km reference %v,%v is not the middle of its square %v,%v", coarse, coarseLon, middle, middleLon)
	}
}

func TestDegreesInEveryCommonForm(t *testing.T) {
	cases := map[string][2]float64{
		"38.8895, -77.0353":           {38.8895, -77.0353},
		"38.8895 -77.0353":            {38.8895, -77.0353},
		"38.8895N 77.0353W":           {38.8895, -77.0353},
		"N38.8895 W77.0353":           {38.8895, -77.0353},
		"77.0353W, 38.8895N":          {38.8895, -77.0353},
		`38°53'22.2"N 77°2'7.08"W`:    {38.8895, -77.0353},
		"38 53.37 N 077 02.118 W":     {38.8895, -77.0353},
		"38 53 22.2, -77 2 7.08":      {38.8895, -77.0353},
		"-33.8568, 151.2153":          {-33.8568, 151.2153},
		"33°51'24.48\"S 151°12'55\"E": {-33.8568, 151.21528},
	}
	for text, want := range cases {
		lat, lon, err := Parse(text)
		if err != nil {
			t.Errorf("%q: %v", text, err)
			continue
		}
		if metersApart(lat, lon, want[0], want[1]) > 1 {
			t.Errorf("%q: read %v,%v, want %v", text, lat, lon, want)
		}
	}
}

func TestUnreadablePositionsSayWhatToType(t *testing.T) {
	for _, text := range []string{"", "hello", "95, 10", "38 61 N 77 W", "18S UJ 2347 064", "38.1 N 77.2 W 5"} {
		if _, _, err := Parse(text); err == nil {
			t.Errorf("%q was accepted", text)
		}
	}
}
