package server

import (
	"math"
	"testing"

	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/coords"
	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/cot"
)

// markerRoundTrip builds a placed point, writes it as XML and reads it back the way the web map reads ATAK's points.
func markerRoundTrip(t *testing.T, req markerRequest) (*cot.Event, eventView) {
	t.Helper()
	built, err := buildMarker(req, "GolangTAKServer-test")
	if err != nil {
		t.Fatalf("build marker: %v", err)
	}
	e, err := cot.Parse(built.XML())
	if err != nil {
		t.Fatalf("parse marker: %v", err)
	}
	return e, viewOf(&Message{Event: e}, false)
}

func TestVehicleModelKeepsAtakLayout(t *testing.T) {
	course := 135.0
	req := markerRequest{Name: "HMMWV", Lat: 38.87, Lon: -77.03, Course: &course, Color: "-1"}
	req.Model = &markerModel{Name: "HMMWV", Category: "Automobiles", Height: 2.23}
	e, v := markerRoundTrip(t, req)
	if e.Type != vehicleModelType || e.How != "h-e" {
		t.Fatalf("vehicle type and how: %s %s", e.Type, e.How)
	}
	model := e.D("model")
	if model == nil || model.Attr("name") != "HMMWV" || model.Attr("category") != "Automobiles" || model.Attr("type") != "vehicle" {
		t.Fatalf("model detail: %s", e.XML())
	}
	for _, name := range []string{"strokeColor", "strokeWeight", "fillColor", "labels_on", "height", "track"} {
		if e.D(name) == nil {
			t.Errorf("missing %s: %s", name, e.XML())
		}
	}
	if v.Model == nil || v.Model.Name != "HMMWV" || v.Model.Outline || v.Model.Fill != "rgba(255,255,255,1.00)" {
		t.Fatalf("model view: %+v", v.Model)
	}
	if v.Course == nil || *v.Course != course {
		t.Fatalf("course: %v", v.Course)
	}
	// ATAK draws a model at its point's height, so a point placed without one must say its height is unknown.
	if e.Point.Hae != cot.Unknown {
		t.Fatalf("hae %v, want unknown so ATAK keeps the model on the ground", e.Point.Hae)
	}
}

func TestOutlineModelHasAClearFill(t *testing.T) {
	req := markerRequest{Name: "M-1A2", Lat: 38.87, Lon: -77.03, Color: "-65536"}
	req.Model = &markerModel{Name: "M-1A2", Category: "Automobiles", Outline: true, Height: 2.4}
	e, _ := markerRoundTrip(t, req)
	// ATAK sent fillColor 16777215 for a white outline-only model, the white with no alpha.
	if got := e.D("fillColor").Attr("value"); got != "16711680" {
		t.Fatalf("outline fill %s, want the red with no alpha", got)
	}
	if got := e.D("strokeColor").Attr("value"); got != "-65536" {
		t.Fatalf("outline stroke %s, want the chosen red", got)
	}
}

func TestReferencePointKeepsItsBoxColors(t *testing.T) {
	req := markerRequest{Name: "A 1", Type: "b-m-p-s-m", Lat: 38.87, Lon: -77.03, Color: "-16776961"}
	req.Box = &markerBox{Background: -16776961, Text: -1}
	_, v := markerRoundTrip(t, req)
	if v.Box == nil || v.Box.Background != "rgba(0,0,255,1.00)" || v.Box.Text != "rgba(255,255,255,1.00)" || !v.HideLabel {
		t.Fatalf("reference point: %+v", v)
	}
}

func TestBadMarkersSayWhatToSend(t *testing.T) {
	tooFar := 361.0
	cases := map[string]markerRequest{
		"course": {Lat: 1, Lon: 1, Course: &tooFar},
		"place":  {Lat: 91, Lon: 1},
		"color":  {Lat: 1, Lon: 1, Color: "red"},
	}
	for name, req := range cases {
		if _, err := buildMarker(req, "test"); err == nil {
			t.Errorf("%s: want an error", name)
		}
	}
}

func TestBattlePositionIsAGridSquare(t *testing.T) {
	center := [2]float64{38.8624137, -77.0469492}
	e, sv := roundTrip(t, drawingRequest{Kind: shapeBattlePosition, Points: [][2]float64{center}})
	if e.Type != "u-d-r" || e.D("BPHA") == nil || !sv.BPHA || len(sv.Points) != 4 {
		t.Fatalf("bpha: %s", e.XML())
	}
	if e.Callsign() != "BP HA" || sv.Stroke != "rgba(127,0,127,1.00)" {
		t.Fatalf("bpha name and color: %s %s", e.Callsign(), sv.Stroke)
	}
	zone := coords.Zone(center[0], center[1])
	const toleranceMeters = 0.01
	for i, corner := range sv.Points {
		east, north := coords.ToUTM(corner[0], corner[1], zone)
		next := sv.Points[(i+1)%len(sv.Points)]
		nextEast, nextNorth := coords.ToUTM(next[0], next[1], zone)
		side := math.Hypot(nextEast-east, nextNorth-north)
		if math.Abs(side-2*battlePositionHalfMeters) > toleranceMeters {
			t.Fatalf("side %d is %v m, want %v", i, side, 2*battlePositionHalfMeters)
		}
		if math.Abs(nextEast-east) > toleranceMeters && math.Abs(nextNorth-north) > toleranceMeters {
			t.Fatalf("side %d is not along the grid", i)
		}
	}
	// ATAK put this corner of a BP/HA placed at the same center at 38.87121949645365, -77.05873012192957.
	const atakToleranceDegrees = 1e-5
	if math.Abs(sv.Points[0][0]-38.87121949645365) > atakToleranceDegrees || math.Abs(sv.Points[0][1]+77.05873012192957) > atakToleranceDegrees {
		t.Fatalf("northwest corner %v is not where ATAK puts it", sv.Points[0])
	}
}
