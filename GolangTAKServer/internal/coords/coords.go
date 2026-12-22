// Package coords reads map positions typed as MGRS or as latitude and longitude, and writes MGRS.
package coords

import (
	"errors"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
)

// WGS84 ellipsoid and UTM grid values.
const (
	wgs84SemiMajorMeters   = 6378137
	wgs84InverseFlattening = 298257223563 / 1e9
	utmScale               = 0.9996
	utmFalseEasting        = 500000
	utmFalseNorthingSouth  = 10000000
	utmZoneWidthDegrees    = 6
	gridSquareMeters       = 100000
	northingCycleMeters    = 2000000
	mgrsSouthLimit         = -80
	mgrsNorthLimit         = 84
	bandHeightDegrees      = 8
	minutesPerDegree       = 60
	secondsPerDegree       = 3600
)

// MGRS letters: latitude bands from 80 S, the three column sets, and the row letters.
const (
	bandLetters = "CDEFGHJKLMNPQRSTUVWX"
	rowLetters  = "ABCDEFGHJKLMNPQRSTUV"
)

var columnSets = [3]string{"ABCDEFGH", "JKLMNPQR", "STUVWXYZ"}

// ErrUnreadable is returned when text is neither MGRS nor latitude and longitude.
var ErrUnreadable = errors.New("enter MGRS such as 18S UJ 23478 06483, or latitude and longitude " +
	"such as 38.8895, -77.0353 or 38°53'22\"N 77°2'7\"W")

var mgrsPattern = regexp.MustCompile(`^(\d{1,2})([C-HJ-NP-X])([A-HJ-NP-Z])([A-HJ-NP-V])(\d*)$`)

var numberPattern = regexp.MustCompile(`[-+]?\d+(?:\.\d+)?`)

func eccentricitySquared() float64 {
	f := 1 / wgs84InverseFlattening
	return f * (2 - f)
}

// Parse reads MGRS, decimal degrees, or degrees with minutes and seconds, and returns latitude and longitude.
func Parse(text string) (float64, float64, error) {
	cleaned := strings.ToUpper(strings.TrimSpace(text))
	if compact := strings.Join(strings.Fields(cleaned), ""); mgrsPattern.MatchString(compact) {
		return ParseMGRS(compact)
	}
	return parseDegrees(cleaned)
}

// ParseMGRS reads an MGRS grid reference to any precision from 100 km to 1 m and returns the middle of its square.
func ParseMGRS(text string) (float64, float64, error) {
	m := mgrsPattern.FindStringSubmatch(strings.Join(strings.Fields(strings.ToUpper(text)), ""))
	if m == nil {
		return 0, 0, ErrUnreadable
	}
	zone, _ := strconv.Atoi(m[1])
	digits := m[5]
	if zone < 1 || zone > 60 || len(digits)%2 != 0 || len(digits) > 10 {
		return 0, 0, errors.New("an MGRS reference has a zone from 1 to 60 and the same number of easting " +
			"and northing digits, up to 5 each")
	}
	column := strings.IndexByte(columnSets[(zone-1)%3], m[3][0])
	row := strings.IndexByte(rowLetters, m[4][0])
	if column < 0 {
		return 0, 0, fmt.Errorf("the column letter %s is not used in zone %d", m[3], zone)
	}
	half := len(digits) / 2
	scale := math.Pow(10, float64(5-half))
	east, _ := strconv.ParseFloat(firstNonEmpty(digits[:half], "0"), 64)
	north, _ := strconv.ParseFloat(firstNonEmpty(digits[half:], "0"), 64)
	easting := float64(column+1)*gridSquareMeters + east*scale + scale/2
	rowNorthing := float64((row-rowOffset(zone)+20)%20)*gridSquareMeters + north*scale + scale/2
	band := strings.IndexByte(bandLetters, m[2][0])
	southern := m[2][0] < 'N'
	northing := northingInBand(rowNorthing, zone, band, southern)
	lat, lon := FromUTM(zone, southern, easting, northing)
	return lat, lon, nil
}

// rowOffset is how many row letters even zones are shifted by in the standard lettering.
func rowOffset(zone int) int {
	if zone%2 == 0 {
		return 5
	}
	return 0
}

// northingInBand adds whole 2000 km cycles to a row's northing until it reaches the band's southern edge.
func northingInBand(rowNorthing float64, zone, band int, southern bool) float64 {
	bandSouth := float64(mgrsSouthLimit + band*bandHeightDegrees)
	centralMeridian := float64(zone*utmZoneWidthDegrees - 183)
	_, bandNorthing := ToUTM(bandSouth, centralMeridian, zone)
	if southern {
		bandNorthing += utmFalseNorthingSouth
	}
	northing := rowNorthing
	for northing+gridSquareMeters < bandNorthing {
		northing += northingCycleMeters
	}
	return northing
}

// MGRS writes a position as an MGRS reference to 1 m, or returns "" outside 80 S to 84 N.
func MGRS(lat, lon float64) string {
	if math.IsNaN(lat) || math.IsNaN(lon) || lat < mgrsSouthLimit || lat > mgrsNorthLimit {
		return ""
	}
	zone := Zone(lat, lon)
	easting, northing := ToUTM(lat, lon, zone)
	if lat < 0 {
		northing += utmFalseNorthingSouth
	}
	band := bandLetters[min(int((lat-mgrsSouthLimit)/bandHeightDegrees), len(bandLetters)-1)]
	column := columnSets[(zone-1)%3][int(easting/gridSquareMeters)-1]
	row := rowLetters[(int(northing/gridSquareMeters)+rowOffset(zone))%20]
	return fmt.Sprintf("%d%c %c%c %05d %05d", zone, band, column, row,
		int(math.Mod(easting, gridSquareMeters)), int(math.Mod(northing, gridSquareMeters)))
}

// Zone returns the UTM zone of a position, with the Norway and Svalbard exceptions.
func Zone(lat, lon float64) int {
	lon = math.Mod(math.Mod(lon+180, 360)+360, 360) - 180
	zone := min(int((lon+180)/utmZoneWidthDegrees)+1, 60)
	if lat >= 56 && lat < 64 && lon >= 3 && lon < 12 {
		return 32
	}
	if lat >= 72 {
		switch {
		case lon >= 0 && lon < 9:
			return 31
		case lon >= 9 && lon < 21:
			return 33
		case lon >= 21 && lon < 33:
			return 35
		case lon >= 33 && lon < 42:
			return 37
		}
	}
	return zone
}

// ToUTM returns the easting and northing of a position in a zone, with northing below the equator negative.
func ToUTM(lat, lon float64, zone int) (float64, float64) {
	e2 := eccentricitySquared()
	ep2 := e2 / (1 - e2)
	phi := lat * math.Pi / 180
	dl := (lon - float64(zone*utmZoneWidthDegrees-183)) * math.Pi / 180
	sinPhi, cosPhi := math.Sin(phi), math.Cos(phi)
	n := wgs84SemiMajorMeters / math.Sqrt(1-e2*sinPhi*sinPhi)
	t := math.Pow(math.Tan(phi), 2)
	c := ep2 * cosPhi * cosPhi
	a := cosPhi * dl
	east := a + (1-t+c)*math.Pow(a, 3)/6 + (5-18*t+t*t+72*c-58*ep2)*math.Pow(a, 5)/120
	north := a*a/2 + (5-t+9*c+4*c*c)*math.Pow(a, 4)/24 + (61-58*t+t*t+600*c-330*ep2)*math.Pow(a, 6)/720
	easting := utmScale*n*east + utmFalseEasting
	northing := utmScale * (meridianArc(phi, e2) + n*math.Tan(phi)*north)
	return easting, northing
}

// FromUTM returns the latitude and longitude of a UTM easting and northing.
func FromUTM(zone int, southern bool, easting, northing float64) (float64, float64) {
	e2 := eccentricitySquared()
	ep2 := e2 / (1 - e2)
	if southern {
		northing -= utmFalseNorthingSouth
	}
	phi1 := footpointLatitude(northing/utmScale, e2)
	sin1, cos1, tan1 := math.Sin(phi1), math.Cos(phi1), math.Tan(phi1)
	c1 := ep2 * cos1 * cos1
	t1 := tan1 * tan1
	n1 := wgs84SemiMajorMeters / math.Sqrt(1-e2*sin1*sin1)
	r1 := wgs84SemiMajorMeters * (1 - e2) / math.Pow(1-e2*sin1*sin1, 1.5)
	d := (easting - utmFalseEasting) / (n1 * utmScale)
	latSeries := d*d/2 - (5+3*t1+10*c1-4*c1*c1-9*ep2)*math.Pow(d, 4)/24 +
		(61+90*t1+298*c1+45*t1*t1-252*ep2-3*c1*c1)*math.Pow(d, 6)/720
	lonSeries := d - (1+2*t1+c1)*math.Pow(d, 3)/6 + (5-2*c1+28*t1-3*c1*c1+8*ep2+24*t1*t1)*math.Pow(d, 5)/120
	lat := (phi1 - n1*tan1/r1*latSeries) * 180 / math.Pi
	lon := float64(zone*utmZoneWidthDegrees-183) + lonSeries/cos1*180/math.Pi
	return lat, lon
}

// meridianArc returns the distance in meters along the meridian from the equator to latitude phi.
func meridianArc(phi, e2 float64) float64 {
	e4, e6 := e2*e2, e2*e2*e2
	c0 := 1 - e2/4 - 3*e4/64 - 5*e6/256
	c2 := 3*e2/8 + 3*e4/32 + 45*e6/1024
	c4 := 15*e4/256 + 45*e6/1024
	c6 := 35 * e6 / 3072
	return wgs84SemiMajorMeters * (c0*phi - c2*math.Sin(2*phi) + c4*math.Sin(4*phi) - c6*math.Sin(6*phi))
}

// footpointLatitude returns the latitude whose meridian arc is the given length, the first step back from UTM.
func footpointLatitude(arc, e2 float64) float64 {
	e4, e6 := e2*e2, e2*e2*e2
	mu := arc / (wgs84SemiMajorMeters * (1 - e2/4 - 3*e4/64 - 5*e6/256))
	e1 := (1 - math.Sqrt(1-e2)) / (1 + math.Sqrt(1-e2))
	return mu + (3*e1/2-27*math.Pow(e1, 3)/32)*math.Sin(2*mu) +
		(21*e1*e1/16-55*math.Pow(e1, 4)/32)*math.Sin(4*mu) +
		151*math.Pow(e1, 3)/96*math.Sin(6*mu) + 1097*math.Pow(e1, 4)/512*math.Sin(8*mu)
}

// parseDegrees reads latitude and longitude as decimal degrees, or degrees with minutes and seconds.
func parseDegrees(text string) (float64, float64, error) {
	text = strings.NewReplacer("°", " ", "'", " ", "\"", " ", "′", " ", "″", " ", "º", " ").Replace(text)
	parts, hemispheres, err := splitCoordinates(text)
	if err != nil {
		return 0, 0, err
	}
	values := [2]float64{}
	for i, part := range parts {
		v, err := degreesOf(part)
		if err != nil {
			return 0, 0, err
		}
		if hemispheres[i] == 'S' || hemispheres[i] == 'W' {
			v = -math.Abs(v)
		}
		values[i] = v
	}
	lat, lon := values[0], values[1]
	if hemispheres[0] == 'E' || hemispheres[0] == 'W' {
		lat, lon = lon, lat
	}
	if math.Abs(lat) > 90 || math.Abs(lon) > 180 {
		return 0, 0, errors.New("latitude must be from -90 to 90 and longitude from -180 to 180")
	}
	return lat, lon, nil
}

// splitCoordinates splits text into its latitude and longitude parts, with the hemisphere letter of each if given.
func splitCoordinates(text string) ([2]string, [2]byte, error) {
	letters := regexp.MustCompile(`[NSEW]`).FindAllStringIndex(text, -1)
	var parts [2]string
	var hemispheres [2]byte
	switch {
	case len(letters) == 2 && strings.TrimSpace(text[:letters[0][0]]) == "":
		parts = [2]string{text[letters[0][1]:letters[1][0]], text[letters[1][1]:]}
		hemispheres = [2]byte{text[letters[0][0]], text[letters[1][0]]}
	case len(letters) == 2:
		parts = [2]string{text[:letters[0][0]], text[letters[0][1]:letters[1][0]]}
		hemispheres = [2]byte{text[letters[0][0]], text[letters[1][0]]}
		if strings.Trim(text[letters[1][1]:], " ,") != "" {
			return parts, hemispheres, ErrUnreadable
		}
	case len(letters) == 0 && strings.Contains(text, ","):
		halves := strings.SplitN(text, ",", 2)
		parts = [2]string{halves[0], halves[1]}
	case len(letters) == 0:
		numbers := numberPattern.FindAllString(text, -1)
		if len(numbers) == 0 || len(numbers)%2 != 0 || len(numbers) > 6 {
			return parts, hemispheres, ErrUnreadable
		}
		half := len(numbers) / 2
		parts = [2]string{strings.Join(numbers[:half], " "), strings.Join(numbers[half:], " ")}
	default:
		return parts, hemispheres, ErrUnreadable
	}
	return parts, hemispheres, nil
}

// degreesOf reads one coordinate written as degrees, degrees and minutes, or degrees, minutes and seconds.
func degreesOf(part string) (float64, error) {
	cleaned := strings.Trim(part, " ,")
	numbers := numberPattern.FindAllString(cleaned, -1)
	if len(numbers) == 0 || len(numbers) > 3 || strings.Trim(numberPattern.ReplaceAllString(cleaned, ""), " ,") != "" {
		return 0, ErrUnreadable
	}
	degrees, _ := strconv.ParseFloat(numbers[0], 64)
	total := math.Abs(degrees)
	for i, divisor := range []float64{minutesPerDegree, secondsPerDegree} {
		if len(numbers) <= i+1 {
			break
		}
		v, _ := strconv.ParseFloat(numbers[i+1], 64)
		if v < 0 || v >= minutesPerDegree {
			return 0, errors.New("minutes and seconds must be from 0 to less than 60")
		}
		total += v / divisor
	}
	if strings.HasPrefix(numbers[0], "-") {
		return -total, nil
	}
	return total, nil
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}
