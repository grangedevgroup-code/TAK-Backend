package server

import (
	"math"
	"slices"
	"testing"
)

// The details below are trimmed from what ATAK CIV 5.6 sent for each item.

func TestAtakEllipseUsesFullAxesAlongTheAngle(t *testing.T) {
	e := parseEvent(t, shapeXML("e1", "u-d-c-e", "38.88", `<contact callsign="Ellipse 1"/>`+
		`<shape><ellipse major="151.368" minor="80.457" swapAxis="true" angle="269.706"/></shape>`+
		`<strokeColor value="-65536"/><fillColor value="-1761673216"/><labels_on value="false"/>`))
	sv := shapeOf(e)
	if sv == nil || sv.Kind != shapeEllipse {
		t.Fatalf("ellipse: %+v", sv)
	}
	if math.Abs(sv.Radius-75.684) > 0.001 || math.Abs(sv.Minor-40.2285) > 0.001 || sv.Angle != 269.706 {
		t.Fatalf("ellipse axes: radius %v minor %v angle %v", sv.Radius, sv.Minor, sv.Angle)
	}
	if sv.Fill != "rgba(255,0,0,0.59)" || sv.Labels {
		t.Fatalf("ellipse style: %+v", sv)
	}
}

func TestAtakCirclesUseTheirRadius(t *testing.T) {
	circle := shapeOf(parseEvent(t, shapeXML("c1", "u-d-c-c", "38.88",
		`<shape><ellipse major="492.95" minor="492.95" angle="360"/></shape><labels_on value="true"/>`)))
	if circle == nil || circle.Kind != shapeCircle || circle.Radius != 492.95 || !circle.Labels {
		t.Fatalf("circle: %+v", circle)
	}
	ring := shapeOf(parseEvent(t, shapeXML("rb", "u-r-b-c-c", "38.88",
		`<shape><ellipse major="37.08" minor="37.08" angle="360"/></shape><strokeColor value="-65536"/>`)))
	if ring == nil || ring.Kind != shapeRangeRing || ring.Radius != 37.08 || ring.Stroke != "rgba(255,0,0,1.00)" {
		t.Fatalf("range ring: %+v", ring)
	}
}

func TestAtakFreehandTakesItsStrokesFromNestedEvents(t *testing.T) {
	stroke := `&lt;?xml version='1.0' encoding='UTF-8' standalone='yes'?&gt;&lt;event version='2.0' uid='s1' ` +
		`type='u-d-f' time='2026-11-28T06:42:25.494Z' start='2026-11-28T06:42:25.494Z' ` +
		`stale='2026-11-29T06:42:25.494Z' how='h-e'&gt;&lt;point lat='38.8837337' lon='-77.0487248' hae='0' ` +
		`ce='9999999.0' le='9999999.0' /&gt;&lt;detail&gt;&lt;link point='38.8839368,-77.0495059'/&gt;` +
		`&lt;link point='38.8835307,-77.0479437'/&gt;&lt;strokeColor value='-65536'/&gt;` +
		`&lt;strokeWeight value='3.0'/&gt;&lt;/detail&gt;&lt;/event&gt;`
	e := parseEvent(t, shapeXML("f1", "u-d-f-m", "0", `<contact callsign="Freehand 1"/><link line="`+stroke+`"/>`+
		`<strokeColor value="-1"/><strokeWeight value="3.0"/>`))
	sv := shapeOf(e)
	if sv == nil || sv.Kind != shapeFreehand || len(sv.Lines) != 1 || len(sv.Lines[0]) != 2 {
		t.Fatalf("freehand: %+v", sv)
	}
	if sv.Stroke != "rgba(255,0,0,1.00)" || sv.Lines[0][0] != [2]float64{38.8839368, -77.0495059} {
		t.Fatalf("freehand stroke: %+v", sv)
	}
}

func TestAtakRangeAndBearingKeepsItsReadout(t *testing.T) {
	e := parseEvent(t, shapeXML("rb1", "u-rb-a", "38.8890549", `<range value="126.569"/>`+
		`<bearing value="115.914"/><northRef value="1"/><rangeUnits value="1"/><strokeColor value="-65536"/>`))
	sv := shapeOf(e)
	if sv == nil || sv.Kind != shapeRangeBearing || sv.Range != 126.569 || sv.Bearing != 115.914 {
		t.Fatalf("range and bearing: %+v", sv)
	}
	if sv.NorthRef != "magnetic" || sv.Units != "metric" || len(sv.Points) != 2 || sv.Shown == nil || math.Round(*sv.Shown) != 127 {
		t.Fatalf("range and bearing readout, ATAK showed 127°M: %+v", sv)
	}
	grid := shapeOf(parseEvent(t, shapeXML("rb2", "u-rb-a", "38.8890549", `<range value="100"/>`+
		`<bearing value="90"/><northRef value="2"/>`)))
	if grid == nil || grid.Shown == nil || math.Abs(*grid.Shown-90) > 2 || *grid.Shown == 90 {
		t.Fatalf("grid bearing near a zone's central meridian should differ from true a little: %+v", grid)
	}
}

func TestAtakRouteKeepsWaypointNamesAndLinesKeepTheirDashes(t *testing.T) {
	route := shapeOf(parseEvent(t, shapeXML("r1", "b-m-r", "0",
		`<link uid="w1" callsign="Route 1 SP" type="b-m-p-w" point="38.892,-77.053" relation="c"/>`+
			`<link uid="w2" callsign="CP1" type="b-m-p-c" point="38.900,-77.035" relation="c"/>`+
			`<link uid="w3" type="b-m-p-c" point="38.89,-77.02" relation="c"/><contact callsign="Route 1"/>`)))
	if route == nil || route.Kind != shapeRoute || !slices.Equal(route.Names, []string{"Route 1 SP", "CP1", ""}) {
		t.Fatalf("route: %+v", route)
	}
	line := shapeOf(parseEvent(t, shapeXML("l1", "u-d-f", "38.9",
		`<link point="38.9,-77.0"/><link point="38.95,-77.0"/><strokeStyle value="dashed"/>`)))
	if line == nil || line.Kind != shapeLine || line.Dash != "dashed" {
		t.Fatalf("dashed line: %+v", line)
	}
	box := shapeOf(parseEvent(t, shapeXML("b1", "u-d-r", "38.9",
		`<link point="38.9,-77.0"/><link point="38.95,-77.0"/><link point="38.95,-77.05"/><link point="38.9,-77.05"/>`)))
	if box == nil || box.Kind != shapeRectangle || !box.Closed {
		t.Fatalf("rectangle: %+v", box)
	}
}

func TestAtakPointStyle(t *testing.T) {
	spot := viewOf(&Message{Event: parseEvent(t, shapeXML("s1", "b-m-p-s-m", "38.88", `<contact callsign="R 1"/>`+
		`<usericon iconsetpath="COT_MAPPING_SPOTMAP/b-m-p-s-m/-65536"/><color argb="-65536"/>`))}, false)
	if spot.Color != "rgba(255,0,0,1.00)" || spot.Icon != "COT_MAPPING_SPOTMAP/b-m-p-s-m/-65536" {
		t.Fatalf("spot: color %q icon %q", spot.Color, spot.Icon)
	}

	ref := viewOf(&Message{Event: parseEvent(t, shapeXML("r1", "b-m-p-s-m", "38.88", `<contact callsign="A 1"/>`+
		`<__refpoint bgColor="-16776961" fontColor="-1"/><hideLabel/><color argb="-16776961"/>`))}, false)
	if ref.Box == nil || ref.Box.Background != "rgba(0,0,255,1.00)" || ref.Box.Text != "rgba(255,255,255,1.00)" {
		t.Fatalf("reference point box: %+v", ref.Box)
	}
	if !ref.HideLabel {
		t.Fatal("reference point should hide its label")
	}

	contact := viewOf(&Message{Event: parseEvent(t, shapeXML("c1", "a-f-G-U-C", "38.88", `<contact callsign="BADER"/>`+
		`<__group name="Cyan" role="Team Member"/><track speed="0.0" course="61.76"/>`))}, false)
	if contact.Team != "Cyan" || contact.Role != "Team Member" || contact.How != "h-e" {
		t.Fatalf("contact: team %q role %q how %q", contact.Team, contact.Role, contact.How)
	}

	sensor := viewOf(&Message{Event: parseEvent(t, shapeXML("p1", "b-m-p-s-p-loc", "38.89", `<color argb="-1"/>`+
		`<sensor elevation="0" vfov="45" fovBlue="1.0" fovRed="1.0" fovGreen="1.0" fovAlpha="0.3" range="100" `+
		`azimuth="270" fov="45" hideFov="true" strokeColor="-3355444"/>`))}, false)
	want := sensorView{Azimuth: 270, FOV: 45, Range: 100, Stroke: "rgba(204,204,204,1.00)",
		Fill: "rgba(255,255,255,0.30)", Hidden: true}
	if sensor.Sensor == nil || *sensor.Sensor != want {
		t.Fatalf("sensor: %+v", sensor.Sensor)
	}
}

func TestBadSensorValuesAreIgnored(t *testing.T) {
	for _, detail := range []string{
		`<sensor azimuth="NaN" fov="45" range="100"/>`,
		`<sensor azimuth="10" fov="0" range="100"/>`,
		`<sensor azimuth="10" fov="45" range="-5"/>`,
		`<sensor azimuth="10" fov="400" range="100"/>`,
	} {
		v := viewOf(&Message{Event: parseEvent(t, shapeXML("p1", "b-m-p-s-p-loc", "38.89", detail))}, false)
		if v.Sensor != nil {
			t.Fatalf("%s gave %+v", detail, v.Sensor)
		}
	}
}
