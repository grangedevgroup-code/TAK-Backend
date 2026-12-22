package geomag

import (
	"bufio"
	"math"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
)

// declinationToleranceDegrees is how close each result must be to NOAA's published test value, which has two decimals.
const declinationToleranceDegrees = 0.01

func TestDeclinationMatchesNoaaTestValues(t *testing.T) {
	f, err := os.Open("testdata/declination.txt")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	checked := 0
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		values := make([]float64, len(fields))
		for i, s := range fields {
			values[i], _ = strconv.ParseFloat(s, 64)
		}
		year, heightKm, lat, lon, want := values[0], values[1], values[2], values[3], values[4]
		north, east, _ := wmm.field(lat, lon, heightKm, year)
		got := math.Atan2(east, north) * 180 / math.Pi
		if math.Abs(got-want) > declinationToleranceDegrees {
			t.Errorf("%v at %v km, %v %v: declination %.3f, NOAA says %.2f", year, heightKm, lat, lon, got, want)
		}
		checked++
	}
	if checked < 10 {
		t.Fatalf("only %d test values were read", checked)
	}
}

func TestMagneticBearingMatchesAtak(t *testing.T) {
	// ATAK showed 127°M for a range and bearing line it stored as 115.9° true in Washington, DC.
	when := time.Date(2026, time.November, 28, 6, 42, 0, 0, time.UTC)
	got := MagneticBearing(115.914, 38.8890549, -77.0368314, 0, when)
	if math.Round(got) != 127 {
		t.Fatalf("magnetic bearing %.2f, ATAK showed 127", got)
	}
}
