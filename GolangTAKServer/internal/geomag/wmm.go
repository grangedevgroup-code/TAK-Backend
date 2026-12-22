// Package geomag computes magnetic declination from the World Magnetic Model.
package geomag

import (
	_ "embed"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
)

//go:embed wmm2025.cof
var coefficientFile string

const (
	maxDegree            = 12
	referenceRadiusKm    = 6371.2
	wgs84SemiMajorKm     = 6378.137
	wgs84Flattening      = 1 / 298.257223563
	metersPerKilometer   = 1000
	maxPlausibleHeightKm = 1000
	minSinColatitude     = 1e-12
)

// model holds the Gauss coefficients in nanotesla and their yearly change, indexed by degree and order.
type model struct {
	epoch                  float64
	g, h, gChange, hChange [maxDegree + 1][maxDegree + 1]float64
}

var wmm = mustParse(coefficientFile)

func mustParse(text string) model {
	m, err := parse(text)
	if err != nil {
		panic("geomag: " + err.Error())
	}
	return m
}

func parse(text string) (model, error) {
	var m model
	lines := strings.Split(strings.TrimSpace(text), "\n")
	header := strings.Fields(lines[0])
	if len(header) == 0 {
		return m, fmt.Errorf("the coefficient file has no epoch")
	}
	epoch, err := strconv.ParseFloat(header[0], 64)
	if err != nil {
		return m, fmt.Errorf("the coefficient file epoch %q is not a number", header[0])
	}
	m.epoch = epoch
	for _, line := range lines[1:] {
		f := strings.Fields(line)
		if len(f) != 6 {
			continue
		}
		var values [6]float64
		for i, s := range f {
			if values[i], err = strconv.ParseFloat(s, 64); err != nil {
				return m, fmt.Errorf("coefficient line %q has a bad number", line)
			}
		}
		n, order := int(values[0]), int(values[1])
		if n < 1 || n > maxDegree || order < 0 || order > n {
			return m, fmt.Errorf("coefficient line %q has degree or order out of range", line)
		}
		m.g[n][order], m.h[n][order], m.gChange[n][order], m.hChange[n][order] = values[2], values[3], values[4], values[5]
	}
	return m, nil
}

// Declination returns the angle in degrees from true north to magnetic north, positive to the east.
func Declination(latDegrees, lonDegrees, heightMeters float64, when time.Time) float64 {
	heightKm := heightMeters / metersPerKilometer
	if math.IsNaN(heightKm) || math.Abs(heightKm) > maxPlausibleHeightKm {
		heightKm = 0
	}
	north, east, _ := wmm.field(latDegrees, lonDegrees, heightKm, decimalYear(when))
	return math.Atan2(east, north) * 180 / math.Pi
}

// MagneticBearing turns a true bearing into the magnetic bearing at a place and time.
func MagneticBearing(trueBearing, latDegrees, lonDegrees, heightMeters float64, when time.Time) float64 {
	b := math.Mod(trueBearing-Declination(latDegrees, lonDegrees, heightMeters, when), 360)
	if b < 0 {
		b += 360
	}
	return b
}

func decimalYear(t time.Time) float64 {
	start := time.Date(t.Year(), time.January, 1, 0, 0, 0, 0, time.UTC)
	end := start.AddDate(1, 0, 0)
	return float64(t.Year()) + float64(t.UTC().Sub(start))/float64(end.Sub(start))
}

// field returns the north, east and down field components in nanotesla in the geodetic frame.
func (m *model) field(latDegrees, lonDegrees, heightKm, year float64) (north, east, down float64) {
	lat := latDegrees * math.Pi / 180
	lon := lonDegrees * math.Pi / 180
	radiusKm, geocentricLat := geocentric(lat, heightKm)
	colatitude := math.Pi/2 - geocentricLat
	s, ds := schmidtFunctions(colatitude)
	dt := year - m.epoch

	var radial, polar, azimuthal float64
	ratio := referenceRadiusKm / radiusKm
	scale := ratio * ratio
	for n := 1; n <= maxDegree; n++ {
		scale *= ratio
		for order := 0; order <= n; order++ {
			g := m.g[n][order] + dt*m.gChange[n][order]
			h := m.h[n][order] + dt*m.hChange[n][order]
			cosTerm, sinTerm := math.Cos(float64(order)*lon), math.Sin(float64(order)*lon)
			radial += float64(n+1) * scale * (g*cosTerm + h*sinTerm) * s[n][order]
			polar -= scale * (g*cosTerm + h*sinTerm) * ds[n][order]
			azimuthal += scale * float64(order) * (g*sinTerm - h*cosTerm) * s[n][order]
		}
	}
	azimuthal /= math.Max(math.Sin(colatitude), minSinColatitude)

	geocentricNorth, geocentricDown := -polar, -radial
	tilt := geocentricLat - lat
	north = geocentricNorth*math.Cos(tilt) - geocentricDown*math.Sin(tilt)
	down = geocentricNorth*math.Sin(tilt) + geocentricDown*math.Cos(tilt)
	return north, azimuthal, down
}

// geocentric turns a geodetic latitude and height above the WGS 84 ellipsoid into a geocentric radius and latitude.
func geocentric(lat, heightKm float64) (radiusKm, geocentricLat float64) {
	eccentricitySquared := wgs84Flattening * (2 - wgs84Flattening)
	sinLat, cosLat := math.Sin(lat), math.Cos(lat)
	primeVertical := wgs84SemiMajorKm / math.Sqrt(1-eccentricitySquared*sinLat*sinLat)
	horizontal := (primeVertical + heightKm) * cosLat
	vertical := (primeVertical*(1-eccentricitySquared) + heightKm) * sinLat
	return math.Hypot(horizontal, vertical), math.Atan2(vertical, horizontal)
}

// schmidtFunctions returns the Schmidt semi-normalized Legendre functions and their colatitude derivatives.
func schmidtFunctions(colatitude float64) (s, ds [maxDegree + 1][maxDegree + 1]float64) {
	cosT, sinT := math.Cos(colatitude), math.Sin(colatitude)
	s[0][0] = 1
	s[1][1], ds[1][1] = sinT, cosT
	for n := 2; n <= maxDegree; n++ {
		k := math.Sqrt(1 - 1/(2*float64(n)))
		s[n][n] = k * sinT * s[n-1][n-1]
		ds[n][n] = k * (cosT*s[n-1][n-1] + sinT*ds[n-1][n-1])
	}
	for order := 0; order < maxDegree; order++ {
		for n := order + 1; n <= maxDegree; n++ {
			previous := math.Sqrt(float64((n-1)*(n-1) - order*order))
			current := math.Sqrt(float64(n*n - order*order))
			twoBack, twoBackSlope := legendreAt(s, n-2, order), legendreAt(ds, n-2, order)
			s[n][order] = (float64(2*n-1)*cosT*s[n-1][order] - previous*twoBack) / current
			ds[n][order] = (float64(2*n-1)*(cosT*ds[n-1][order]-sinT*s[n-1][order]) - previous*twoBackSlope) / current
		}
	}
	return s, ds
}

// legendreAt reads one Legendre value, which is zero where the order is above the degree.
func legendreAt(table [maxDegree + 1][maxDegree + 1]float64, n, order int) float64 {
	if n < 0 || order > n {
		return 0
	}
	return table[n][order]
}
