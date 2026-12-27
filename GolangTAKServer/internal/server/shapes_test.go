package server

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"maps"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/cot"
)

func parseEvent(t *testing.T, xml string) *cot.Event {
	t.Helper()
	e, err := cot.Parse([]byte(xml))
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func shapeXML(uid, typ, lat, detail string) string {
	return fmt.Sprintf(
		`<event version="2.0" uid="%s" type="%s" how="h-e" time="2026-10-08T00:00:00Z" start="2026-10-08T00:00:00Z" stale="2030-01-01T00:00:00Z"><point lat="%s" lon="-77" hae="0" ce="9999999" le="9999999"/><detail>%s</detail></event>`,
		uid,
		typ,
		lat,
		detail,
	)
}

func TestShapeParsing(t *testing.T) {
	route := parseEvent(
		t,
		shapeXML(
			"r1",
			"b-m-r",
			"38.9",
			`<link uid="w1" callsign="SP" type="b-m-p-w" point="38.9,-77.0,0" relation="c"/><link uid="w2" callsign="CP1" type="b-m-p-c" point="38.91,-77.01" relation="c"/><link uid="w3" type="b-m-p-w" point="38.92,-77.02" relation="c"/><link_attr color="-16776961" method="Driving" direction="Infil"/><contact callsign="Route 1"/>`,
		),
	)
	sv := shapeOf(route)
	if sv == nil || !sv.Route || len(sv.Points) != 3 || sv.Stroke != "rgba(0,0,255,1.00)" {
		t.Fatalf("route: %+v", sv)
	}

	poly := parseEvent(
		t,
		shapeXML(
			"p1",
			"u-d-f",
			"38.9",
			`<link point="38.9,-77.0"/><link point="38.95,-77.0"/><link point="38.95,-77.05"/><strokeColor value="-65536"/><fillColor value="1728053247"/><strokeWeight value="4.0"/>`,
		),
	)
	sv = shapeOf(poly)
	if sv == nil || !sv.Closed || len(sv.Points) != 3 || sv.Width != 4 || sv.Fill == "" {
		t.Fatalf("polygon: %+v", sv)
	}

	line := parseEvent(
		t,
		shapeXML(
			"l1",
			"u-d-f",
			"38.9",
			`<link point="38.9,-77.0"/><link point="38.95,-77.0"/><strokeColor value="-1"/>`,
		),
	)
	if sv = shapeOf(line); sv == nil || sv.Closed {
		t.Fatalf("open line: %+v", sv)
	}

	circle := parseEvent(
		t,
		shapeXML(
			"c1",
			"u-d-c-c",
			"38.9",
			`<shape><ellipse major="250" minor="250" angle="360"/></shape><strokeColor value="-1"/>`,
		),
	)
	if sv = shapeOf(circle); sv == nil || sv.Radius != 250 || !sv.Closed {
		t.Fatalf("circle: %+v", sv)
	}

	rb := parseEvent(t, shapeXML("rb1", "u-rb-a", "38.9", `<range value="1000"/><bearing value="90"/>`))
	if sv = shapeOf(rb); sv == nil || len(sv.Points) != 2 || sv.Points[1][1] <= -77 {
		t.Fatalf("range and bearing: %+v", sv)
	}

	if shapeOf(parseEvent(t, shapeXML("a1", "a-f-G", "38.9", `<contact callsign="x"/>`))) != nil {
		t.Fatal("a unit should not have a shape")
	}
	bad := parseEvent(t, shapeXML("b1", "u-d-f", "38.9", `<link point="999,-77"/><link point="nonsense"/>`))
	if shapeOf(bad) != nil {
		t.Fatal("invalid points produced a shape")
	}
}

func TestEventParent(t *testing.T) {
	alert := parseEvent(
		t,
		shapeXML(
			"ANDROID-abc-9-1-1",
			"b-a-o-tbl",
			"38.9",
			`<link uid="ANDROID-abc" type="a-f-G-U-C" relation="p-p"/><contact callsign="ALPHA-Alert"/><emergency type="911 Alert">ALPHA</emergency>`,
		),
	)
	if p := viewOf(&Message{Event: alert}, false).Parent; p != "ANDROID-abc" {
		t.Fatalf("alert parent = %q", p)
	}
	route := parseEvent(
		t,
		shapeXML(
			"r1",
			"b-m-r",
			"38.9",
			`<link uid="w1" type="b-m-p-w" point="38.9,-77.0" relation="c"/><link uid="w2" type="b-m-p-w" point="38.91,-77.0" relation="c"/>`,
		),
	)
	if p := viewOf(&Message{Event: route}, false).Parent; p != "" {
		t.Fatalf("route waypoints taken as parent: %q", p)
	}
	self := parseEvent(t, shapeXML("u1", "a-f-G", "38.9", `<link uid="u1" relation="p-p"/>`))
	if p := viewOf(&Message{Event: self}, false).Parent; p != "" {
		t.Fatalf("self link taken as parent: %q", p)
	}
}

func TestCasevacAndImage(t *testing.T) {
	s := newTestServer(t, nil)
	s.dir.AddUser("viewer", "viewer-password", true, nil)
	secret, _, err := s.dir.CreateToken("viewer", "api", "test", time.Hour, 0)
	if err != nil {
		t.Fatal(err)
	}
	auth := map[string]string{"Authorization": "Bearer " + secret}
	img := image.NewRGBA(image.Rect(0, 0, 4, 4))
	img.Set(1, 1, color.RGBA{255, 0, 0, 255})
	var buf bytes.Buffer
	png.Encode(&buf, img)
	b64 := base64.StdEncoding.EncodeToString(buf.Bytes())

	c := dialTCP(t, s)
	c.send(saXML("ANDROID-medic", "MEDIC", 38.9, -77))
	medevac := cot.New("casevac-1", "b-r-f-h-c", "h-g-i-g-o", 10*time.Minute)
	medevac.Point = cot.Point{Lat: 38.91, Lon: -77.01, Ce: 10, Le: 10}
	medevac.Detail.AddNew("contact", "callsign", "MEDEVAC-1")
	medevac.Detail.AddNew(
		"_medevac_",
		"title",
		"MEDEVAC-1",
		"freq",
		"38.90",
		"urgent",
		"2",
		"priority",
		"1",
		"security",
		"1",
		"hlz_marking",
		"2",
		"litter",
		"2",
		"casevac",
		"true",
	)
	medevac.Detail.AddNew("image", "mime", "image/png", "type", "EO").Text = b64
	c.send(medevac.String())
	waitFor(
		t,
		"the casevac report to be cached",
		5*time.Second,
		func() bool { return s.hub.CachedEvent("casevac-1", anyMessage) != nil },
	)

	st, body := doReq(t, http.DefaultClient, "GET", plainURL(s, "/api/cot/latest"), nil, auth)
	if st != 200 || !strings.Contains(string(body), `"medevac":{`) ||
		!strings.Contains(string(body), `"urgent":"2"`) ||
		!strings.Contains(string(body), `"image":true`) {
		t.Fatalf("latest: %d %s", st, body)
	}
	st, got := doReq(t, http.DefaultClient, "GET", plainURL(s, "/api/cot/casevac-1/image"), nil, auth)
	if st != 200 || !bytes.Equal(got, buf.Bytes()) {
		t.Fatalf("image: %d %d bytes", st, len(got))
	}
	st, _ = doReq(t, http.DefaultClient, "GET", plainURL(s, "/api/cot/ANDROID-medic/image"), nil, auth)
	if st != http.StatusNotFound {
		t.Fatalf("missing image returned %d", st)
	}
}

func TestDrawingsWithMissingOrTooManyPartsAreHandled(t *testing.T) {
	shape := func(typ, detail string) *shapeView { return shapeOf(parseEvent(t, shapeXML("s", typ, "38", detail))) }
	for name, view := range map[string]*shapeView{
		"a range line without a range":  shape("u-rb-a", `<bearing value="10"/>`),
		"a range line of length 0":      shape("u-rb-a", `<range value="0"/><bearing value="10"/>`),
		"a circle without a size":       shape("u-d-c-c", `<shape/>`),
		"a circle with a negative size": shape("u-d-c-c", `<shape><ellipse major="-5" minor="5"/></shape>`),
		"a line with one point":         shape("u-d-f", `<link point="1,2"/>`),
		"a line with unreadable points": shape("u-d-f", `<link point="1"/><link point="x,2"/><link point="95,2"/>`),
		"a freehand drawing of nothing": shape("u-d-f-m", `<link line="not xml"/><link line="&lt;event/&gt;"/>`),
		"a type the map does not draw":  shape("b-m-p-s-m", ""),
		"a drawing without any details": shapeOf(&cot.Event{Type: "u-d-f"}),
	} {
		if view != nil {
			t.Errorf("%s was drawn as %+v", name, view)
		}
	}
	var points strings.Builder
	for i := range maxShapePoints + 5 {
		fmt.Fprintf(&points, `<link type="b-m-p-w" callsign="P%d" point="1,%f"/>`, i, float64(i)/1000)
	}
	if route := shape("b-m-r", points.String()+`<link_attr color="-65536"/>`); len(route.Points) != maxShapePoints || len(route.Names) != maxShapePoints || route.Stroke != "rgba(255,0,0,1.00)" {
		t.Errorf("a long route has %d points, %d names and the color %s", len(route.Points), len(route.Names), route.Stroke)
	}
	const line = `<link point="1,2"/><link point="1,3"/>`
	if closed := shape("u-d-f", line+`<shape><polyline closed="true"/></shape>`); closed.Kind != shapePolygon || !closed.Closed {
		t.Errorf("a closed line became %+v", closed)
	}
	if odd := shape("u-d-f", line+`<strokeColor value="red"/><strokeStyle value="dotted"/>`); odd.Stroke != "" || odd.Dash != "dotted" || odd.Kind != shapeLine {
		t.Errorf("a line in an unknown color became %+v", odd)
	}
	for _, bad := range []string{"fff", "zzzzzzzz"} {
		if got := kmlColor(bad); got != "" {
			t.Errorf("the color %q became %s", bad, got)
		}
	}
	if got := kmlColor("80ff0000"); got != "rgba(255,0,0,0.50)" {
		t.Errorf("the color became %s", got)
	}
	if got := normalizeDegrees(-10); got != 350 {
		t.Errorf("-10 degrees became %v", got)
	}
}

func TestCasualtyDetailsAreRead(t *testing.T) {
	e := parseEvent(t, shapeXML("m", "b-r-f-h-c", "38", `<_medevac_ title="Medevac 1" urgent="2" empty=" "><zMistsMap>`+
		`<zMist title="Casualty" z="A1" m="" i="leg"/><zMist z="B2"/></zMistsMap></_medevac_>`))
	want := map[string]string{"title": "Medevac 1", "urgent": "2", "zmist1_title": "Casualty", "zmist1_z": "A1", "zmist1_i": "leg", "zmist2_z": "B2"}
	if got := medevacOf(e); !maps.Equal(got, want) {
		t.Errorf("the casualty report is %v, want %v", got, want)
	}
	if got := medevacOf(parseEvent(t, shapeXML("m", "a-f-G", "38", ""))); got != nil {
		t.Errorf("an event without a report gave %v", got)
	}
}
