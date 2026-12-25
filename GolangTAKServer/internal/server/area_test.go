package server

import (
	"strings"
	"testing"
	"time"

	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/cot"
	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/xmltree"
)

func areaFilter(t *testing.T, attributes string) (*geoFilter, error) {
	t.Helper()
	n, err := xmltree.Parse([]byte(`<geospatialFilter><boundingBox ` + attributes + `/></geospatialFilter>`))
	if err != nil {
		t.Fatal(err)
	}
	return readGeoFilter(n)
}

func TestAnAreaFilterNeedsFourNumbers(t *testing.T) {
	g, err := areaFilter(t, `minLatitude=" 1 " minLongitude="-2" maxLatitude="3.5" maxLongitude="4"`)
	if err != nil || len(g.boxes) != 1 || g.boxes[0] != (bbox{minLat: 1, minLon: -2, maxLat: 3.5, maxLon: 4}) {
		t.Fatalf("a good filter gave %+v %v", g, err)
	}
	for attributes, side := range map[string]string{
		`minLatitude="1" minLongitude="2" maxLatitude="3"`:                      "maxLongitude",
		`minLatitude="one" minLongitude="2" maxLatitude="3" maxLongitude="4"`:   "minLatitude",
		`minLatitude="1" minLongitude="NaN" maxLatitude="3" maxLongitude="4"`:   "minLongitude",
		`minLatitude="1" minLongitude="2" maxLatitude="1e999" maxLongitude="4"`: "maxLatitude",
	} {
		if g, err := areaFilter(t, attributes); err == nil || !strings.Contains(err.Error(), side) {
			t.Errorf("%s gave %+v %v", attributes, g, err)
		}
	}
	if g, err := readGeoFilter(nil); err != nil || len(g.boxes) != 0 {
		t.Errorf("no filter gave %+v %v", g, err)
	}
}

func TestAMistypedAreaFilterKeepsTheOldOne(t *testing.T) {
	s := newTestServer(t, nil)
	c := dialTCP(t, s)
	c.send(saXML("DEVICE", "DEVICE", 1, 1))
	limit := func(south string) {
		f := cot.New("DEVICE", "t-x-c-f", "h-g-i-g-o", time.Minute)
		f.Detail.AddNew("subscription").AddNew("geospatialFilter").
			AddNew("boundingBox", "minLatitude", south, "minLongitude", "10", "maxLatitude", "20", "maxLongitude", "20")
		c.send(f.String())
	}
	south := func() float64 {
		if d := clientFor(s, "DEVICE"); d != nil && d.geo.Load() != nil {
			return d.geo.Load().boxes[0].minLat
		}
		return 0
	}
	limit("10")
	waitFor(t, "the first area", linkWait, func() bool { return south() == 10 })
	limit("11 degrees")
	limit("12")
	waitFor(t, "the last area", linkWait, func() bool {
		if south() == 0 {
			t.Error("a mistyped area became an area that starts at zero")
		}
		return south() == 12
	})
}

func TestAFeedsAreaStartsAtItsFirstPosition(t *testing.T) {
	st := newDataFeeds().state("feed")
	for _, p := range []cot.Point{{}, {Lat: 47, Lon: -122}, {Lat: 48, Lon: -123}, {}} {
		e := cot.New("uid", "a-f-G", "m-g", time.Minute)
		e.Point = p
		st.record(&Message{Event: e}, false, time.Minute)
	}
	if got := (bbox{st.minLat, st.minLon, st.maxLat, st.maxLon}); got != (bbox{47, -123, 48, -122}) || st.count != 4 {
		t.Errorf("four events gave the area %+v and the count %d", got, st.count)
	}
}
