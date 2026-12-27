package server

import (
	"math"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/cot"
)

var testCreator = drawingCreator{UID: "GolangTAKServer-test", Callsign: "web"}

// roundTrip builds a drawing, writes it as XML and reads it back the way the web map reads ATAK's drawings.
func roundTrip(t *testing.T, req drawingRequest) (*cot.Event, *shapeView) {
	t.Helper()
	built, err := buildDrawing(req, testCreator, time.Now())
	if err != nil {
		t.Fatalf("build %s: %v", req.Kind, err)
	}
	e, err := cot.Parse(built.XML())
	if err != nil {
		t.Fatalf("parse %s: %v", req.Kind, err)
	}
	sv := shapeOf(e)
	if sv == nil {
		t.Fatalf("%s did not read back as a shape: %s", req.Kind, built.XML())
	}
	return e, sv
}

// detailNames lists the element names directly under an event's detail, in order.
func detailNames(e *cot.Event) []string {
	var names []string
	for _, c := range e.Detail.Children {
		if len(names) == 0 || names[len(names)-1] != c.Name {
			names = append(names, c.Name)
		}
	}
	return names
}

func int32Ptr(v int32) *int32 { return &v }

func TestDrawingsKeepAtakLayout(t *testing.T) {
	square := [][2]float64{{38.89, -77.05}, {38.89, -77.04}, {38.88, -77.04}, {38.88, -77.05}}
	cases := []struct {
		req  drawingRequest
		typ  string
		want []string
	}{
		{
			drawingRequest{Kind: shapeRectangle, Name: "Rectangle 1", Points: square},
			"u-d-r",
			[]string{"contact", "link", "__shapeExtras", "creator", "archive", "labels_on", "strokeColor",
				"strokeWeight", "strokeStyle", "fillColor", "remarks"},
		},
		{
			drawingRequest{Kind: shapePolygon, Name: "Shape 1", Points: square[:3]},
			"u-d-f",
			[]string{"contact", "link", "__shapeExtras", "creator", "archive", "labels_on", "color", "strokeColor",
				"strokeWeight", "strokeStyle", "fillColor", "remarks"},
		},
		{
			drawingRequest{Kind: shapeLine, Name: "Shape 2", Points: square[:2]},
			"u-d-f",
			[]string{"contact", "link", "__shapeExtras", "creator", "archive", "labels_on", "color", "strokeColor",
				"strokeWeight", "strokeStyle", "remarks"},
		},
		{
			drawingRequest{Kind: shapeCircle, Name: "Drawing Circle 1", Points: square[:1], Radius: 492.95},
			"u-d-c-c",
			[]string{"contact", "shape", "__shapeExtras", "creator", "archive", "labels_on", "strokeColor",
				"strokeWeight", "strokeStyle", "fillColor", "remarks"},
		},
		{
			drawingRequest{Kind: shapeRangeRing, Name: "R&B Circle 1", Points: square[:1], Radius: 37.08},
			"u-r-b-c-c",
			[]string{"contact", "shape", "__shapeExtras", "creator", "archive", "labels_on", "strokeColor",
				"strokeWeight", "strokeStyle", "fillColor", "remarks", "color"},
		},
		{
			drawingRequest{Kind: shapeRangeBearing, Name: "R&B 1", Points: square[:2], NorthRef: 1, Units: 1},
			"u-rb-a",
			[]string{"contact", "range", "bearing", "inclination", "rangeUnits", "bearingUnits", "northRef", "creator",
				"archive", "labels_on", "color", "strokeColor", "strokeWeight", "strokeStyle", "remarks", "link"},
		},
		{
			drawingRequest{Kind: shapeFreehand, Name: "Freehand 1", Lines: [][][2]float64{square[:2]}},
			"u-d-f-m",
			[]string{"contact", "link", "creator", "archive", "labels_on", "color", "strokeColor", "strokeWeight",
				"strokeStyle", "remarks"},
		},
		{
			drawingRequest{Kind: shapeRoute, Name: "Route 1", Points: square},
			"b-m-r",
			[]string{"link", "link_attr", "strokeColor", "strokeWeight", "strokeStyle", "remarks", "__routeinfo",
				"color", "archive", "creator", "contact", "labels_on"},
		},
	}
	for _, c := range cases {
		e, _ := roundTrip(t, c.req)
		if e.Type != c.typ || e.How != "h-e" {
			t.Errorf("%s: type %s how %s, want %s h-e", c.req.Kind, e.Type, e.How, c.typ)
		}
		if got := detailNames(e); !slices.Equal(got, c.want) {
			t.Errorf("%s detail:\n got %v\nwant %v", c.req.Kind, got, c.want)
		}
	}
}

func TestDrawingsReadBackAsTheyWereDrawn(t *testing.T) {
	square := [][2]float64{{38.89, -77.05}, {38.89, -77.04}, {38.88, -77.04}, {38.88, -77.05}}
	_, poly := roundTrip(t, drawingRequest{Kind: shapePolygon, Points: square[:3], Stroke: int32Ptr(-16776961),
		Fill: int32Ptr(-1778384641), Weight: 4, Style: "dashed", Labels: true})
	if poly.Kind != shapePolygon || !poly.Closed || len(poly.Points) != 4 || poly.Points[3] != square[0] {
		t.Fatalf("polygon should close on its first point: %+v", poly)
	}
	if poly.Stroke != "rgba(0,0,255,1.00)" || poly.Fill != "rgba(0,0,255,0.59)" || poly.Width != 4 ||
		poly.Dash != "dashed" || !poly.Labels {
		t.Fatalf("polygon style: %+v", poly)
	}
	_, ellipse := roundTrip(t, drawingRequest{Kind: shapeEllipse, Points: square[:1], Radius: 75.684, Minor: 40.2285,
		Angle: -90.294})
	if ellipse.Kind != shapeEllipse || ellipse.Radius != 75.684 || ellipse.Minor != 40.2285 ||
		math.Abs(ellipse.Angle-269.706) > 1e-9 {
		t.Fatalf("ellipse: %+v", ellipse)
	}
	_, route := roundTrip(t, drawingRequest{Kind: shapeRoute, Name: "Route 1", Points: square[:3],
		Names: []string{"", "", "VDO"}})
	if !route.Route || !slices.Equal(route.Names, []string{"Route 1 SP", "CP1", "VDO"}) {
		t.Fatalf("route names: %+v", route)
	}
	_, freehand := roundTrip(t, drawingRequest{Kind: shapeFreehand, Lines: [][][2]float64{square[:2], square[2:]},
		Stroke: int32Ptr(-16711936)})
	if freehand.Kind != shapeFreehand || len(freehand.Lines) != 2 || freehand.Stroke != "rgba(0,255,0,1.00)" {
		t.Fatalf("freehand: %+v", freehand)
	}
}

func TestRangeAndBearingLineEndsWhereItWasDrawn(t *testing.T) {
	from, to := [2]float64{38.8890549, -77.0368314}, [2]float64{38.8885549, -77.0354314}
	e, sv := roundTrip(t, drawingRequest{Kind: shapeRangeBearing, Points: [][2]float64{from, to}, NorthRef: 1,
		Units: 1})
	if sv.Kind != shapeRangeBearing || sv.NorthRef != "magnetic" || sv.Units != "metric" {
		t.Fatalf("range and bearing: %+v", sv)
	}
	end := sv.Points[1]
	if math.Abs(end[0]-to[0]) > 1e-9 || math.Abs(end[1]-to[1]) > 1e-9 {
		t.Fatalf("line ends at %v, drawn to %v", end, to)
	}
	if e.Point.Lat != from[0] || e.Point.Lon != from[1] {
		t.Fatalf("line starts at %v,%v", e.Point.Lat, e.Point.Lon)
	}
}

func TestBadDrawingsSayWhatToSend(t *testing.T) {
	point := [][2]float64{{38.89, -77.05}}
	cases := map[string]drawingRequest{
		"unknown drawing kind":    {Kind: "triangle", Points: point},
		"exactly 4 points":        {Kind: shapeRectangle, Points: point},
		"radius must be":          {Kind: shapeCircle, Points: point},
		"style must be":           {Kind: shapeCircle, Points: point, Radius: 10, Style: "wavy"},
		"latitude from -90 to 90": {Kind: shapeCircle, Points: [][2]float64{{91, 0}}, Radius: 10},
		"two different points":    {Kind: shapeRangeBearing, Points: [][2]float64{point[0], point[0]}},
		"freehand line needs":     {Kind: shapeFreehand, Lines: [][][2]float64{point}},
		"uid must not contain":    {Kind: shapeCircle, Points: point, Radius: 10, UID: "a b"},
	}
	for want, req := range cases {
		_, err := buildDrawing(req, testCreator, time.Now())
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%+v: got %v, want an error with %q", req, err, want)
		}
	}
}

func TestKmlStyleColorsAreReadInAtakOrder(t *testing.T) {
	if got := kmlColor("96ff0000"); got != "rgba(255,0,0,0.59)" {
		t.Fatalf("ATAK writes red as 96ff0000, read %s", got)
	}
}

func TestDrawingEndpointPublishesTheDrawing(t *testing.T) {
	s := newTestServer(t, nil)
	body := map[string]any{"kind": "circle", "name": "Drawing Circle 1", "points": [][2]float64{{38.88, -77.0}},
		"radius": 250}
	status, out := postJSON(t, http.DefaultClient, plainURL(s, "/api/drawings"), body, adminToken(t, s))
	if status != http.StatusOK || out["uid"] == nil {
		t.Fatalf("post drawing: %d %v", status, out)
	}
	m := s.hub.CachedEvent(out["uid"].(string), anyMessage)
	if m == nil || m.Event.Type != "u-d-c-c" {
		t.Fatalf("the circle was not published: %+v", m)
	}
	status, out = postJSON(t, http.DefaultClient, plainURL(s, "/api/drawings"), map[string]any{"kind": "circle"},
		adminToken(t, s))
	if status != http.StatusBadRequest || !strings.Contains(out["error"].(string), "exactly 1 point ") {
		t.Fatalf("bad drawing: %d %v", status, out)
	}
}

func TestMarkerKeepsItsIconPath(t *testing.T) {
	s := newTestServer(t, nil)
	body := map[string]any{"name": "R 1", "type": "b-m-p-s-m", "lat": 38.88, "lon": -77.05, "color": "-65536",
		"icon": "COT_MAPPING_SPOTMAP/b-m-p-s-m/-65536"}
	status, out := postJSON(t, http.DefaultClient, plainURL(s, "/api/markers"), body, adminToken(t, s))
	if status != http.StatusOK {
		t.Fatalf("post marker: %d %v", status, out)
	}
	m := s.hub.CachedEvent(out["uid"].(string), anyMessage)
	if m == nil || userIconPath(m.Event) != "COT_MAPPING_SPOTMAP/b-m-p-s-m/-65536" || markerColor(m.Event) == "" {
		t.Fatalf("the spot marker lost its icon or color: %+v", m)
	}
	for _, icon := range []string{"../etc/passwd", "one/two", "a/b/c/d", "a//c"} {
		body["icon"] = icon
		status, _ = postJSON(t, http.DefaultClient, plainURL(s, "/api/markers"), body, adminToken(t, s))
		if status != http.StatusBadRequest {
			t.Errorf("icon %q: status %d, want 400", icon, status)
		}
	}
}

func TestGoToReadsTypedPositions(t *testing.T) {
	s := newTestServer(t, nil)
	headers := adminToken(t, s)
	status, body := doReq(t, http.DefaultClient, "GET", plainURL(s, "/api/goto?q=18S+UJ+23478+06483"), nil, headers)
	if status != http.StatusOK || !strings.Contains(string(body), `"mgrs":"18S UJ 23478 06483"`) {
		t.Fatalf("go to MGRS: %d %s", status, body)
	}
	status, body = doReq(t, http.DefaultClient, "GET", plainURL(s, "/api/goto?q=somewhere"), nil, headers)
	if status != http.StatusBadRequest || !strings.Contains(string(body), "enter MGRS") {
		t.Fatalf("go to nonsense: %d %s", status, body)
	}
}
