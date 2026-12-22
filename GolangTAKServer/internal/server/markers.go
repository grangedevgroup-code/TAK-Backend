package server

import (
	"errors"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/cot"
)

// markerRequest is a point placed on the web map, with the extras ATAK's vehicle models and reference points carry.
type markerRequest struct {
	UID     string       `json:"uid"`
	Name    string       `json:"name"`
	Type    string       `json:"type"`
	Lat     float64      `json:"lat"`
	Lon     float64      `json:"lon"`
	Hae     *float64     `json:"hae"`
	Remarks string       `json:"remarks"`
	Minutes int          `json:"minutes"`
	Color   string       `json:"color"`
	Icon    string       `json:"icon"`
	Course  *float64     `json:"course"`
	Model   *markerModel `json:"model"`
	Box     *markerBox   `json:"box"`
}

// markerModel picks one of ATAK's vehicle models, with its height in meters.
type markerModel struct {
	Name     string  `json:"name"`
	Category string  `json:"category"`
	Outline  bool    `json:"outline"`
	Height   float64 `json:"height"`
}

// markerBox holds a reference point's background and text colors as ARGB numbers.
type markerBox struct {
	Background int32 `json:"background"`
	Text       int32 `json:"text"`
}

// Limits and defaults for placed points, with ATAK's model line weight.
const (
	maxModelHeightMeters = 1000
	modelStrokeWeight    = 4
	opaqueWhiteARGB      = "-1"
	vehicleModelType     = "u-d-v-m"
	rgbMask              = 0x00FFFFFF
)

func (s *Server) apiMarker(w http.ResponseWriter, r *http.Request) {
	id := identityOf(r)
	var req markerRequest
	if err := decodeBody(r, &req); err != nil {
		apiError(w, http.StatusBadRequest, err)
		return
	}
	e, err := buildMarker(req, s.UID())
	if err != nil {
		apiError(w, http.StatusBadRequest, err)
		return
	}
	m := NewMessage(e, nil, id.In)
	m.Everyone = id.Admin
	s.hub.Publish(m)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "uid": e.UID})
}

// checkMarker rejects points ATAK could not show, saying what to send instead.
func checkMarker(req markerRequest) error {
	if err := checkIconPath(req.Icon); err != nil {
		return err
	}
	if _, err := strconv.ParseInt(firstNonEmpty(req.Color, "0"), 10, 32); err != nil {
		return errors.New("color must be an ARGB value as a signed 32-bit number, for example -65536 for red")
	}
	if !onGlobe(req.Lat, req.Lon) {
		return errors.New("latitude or longitude out of range")
	}
	if len(req.Name) > maxDrawingTextLength || len(req.UID) > maxDrawingTextLength {
		return fmt.Errorf("uid and name must be at most %d characters", maxDrawingTextLength)
	}
	if c := req.Course; c != nil && (math.IsNaN(*c) || *c < 0 || *c > fullTurnDegrees) {
		return errors.New("course must be a compass bearing from 0 to 360 degrees")
	}
	if m := req.Model; m != nil {
		if strings.TrimSpace(m.Name) == "" || len(m.Name) > maxDrawingTextLength || len(m.Category) > maxDrawingTextLength {
			return fmt.Errorf("model needs a name, and its name and category must be at most %d characters", maxDrawingTextLength)
		}
		if math.IsNaN(m.Height) || m.Height < 0 || m.Height > maxModelHeightMeters {
			return fmt.Errorf("model height must be from 0 to %d meters", maxModelHeightMeters)
		}
	}
	return nil
}

// modelFill returns a model's fill color, made fully clear for an outline-only model as ATAK does so it skips the model.
func modelFill(color string, outline bool) string {
	if !outline {
		return color
	}
	argb, _ := strconv.ParseInt(color, 10, 32)
	return strconv.FormatInt(argb&rgbMask, 10)
}

// altitudeOr returns the given height above the ellipsoid, or the fallback when none was given.
func altitudeOr(hae *float64, fallback float64) float64 {
	if hae == nil {
		return fallback
	}
	return *hae
}

// buildMarker turns a placed point into the CoT event ATAK sends for the same point.
func buildMarker(req markerRequest, serverUID string) (*cot.Event, error) {
	if err := checkMarker(req); err != nil {
		return nil, err
	}
	minutes := req.Minutes
	if minutes <= 0 {
		minutes = 24 * 60
	}
	typ, how := firstNonEmpty(req.Type, "a-u-G"), "h-g-i-g-o"
	if req.Model != nil {
		typ, how = vehicleModelType, "h-e"
	}
	e := cot.New(firstNonEmpty(req.UID, cot.NewUID()), typ, how, time.Duration(minutes)*time.Minute)
	e.Point = cot.Point{Lat: req.Lat, Lon: req.Lon, Hae: altitudeOr(req.Hae, cot.Unknown), Ce: cot.Unknown, Le: cot.Unknown}
	d := e.Detail
	d.AddNew("contact", "callsign", firstNonEmpty(req.Name, "Marker"))
	if m := req.Model; m != nil {
		d.AddNew("model", "outline", strconv.FormatBool(m.Outline), "name", m.Name, "type", "vehicle", "category", m.Category)
	}
	if req.Course != nil {
		d.AddNew("track", "course", formatFloat(*req.Course))
	}
	if m := req.Model; m != nil {
		color := firstNonEmpty(req.Color, opaqueWhiteARGB)
		d.AddNew("strokeColor", "value", color)
		d.AddNew("strokeWeight", "value", formatFloat(modelStrokeWeight))
		d.AddNew("strokeStyle", "value", "solid")
		d.AddNew("fillColor", "value", modelFill(color, m.Outline))
		d.AddNew("labels_on", "value", "true")
		d.AddNew("height", "value", formatFloat(m.Height))
	}
	if b := req.Box; b != nil {
		d.AddNew("__refpoint", "bgColor", strconv.Itoa(int(b.Background)), "fontColor", strconv.Itoa(int(b.Text)))
		d.AddNew("hideLabel")
	}
	if req.Icon != "" {
		d.AddNew("usericon", "iconsetpath", req.Icon)
	}
	if req.Remarks != "" {
		d.AddNew("remarks").Text = req.Remarks
	}
	if req.Color != "" && req.Model == nil {
		d.AddNew("color", "argb", req.Color)
	}
	d.AddNew("link", "uid", serverUID, "relation", "p-p", "type", "a-f-G-U-C")
	d.AddNew("archive")
	return e, nil
}
