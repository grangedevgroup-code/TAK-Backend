package server

import (
	"errors"
	"fmt"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/cot"
	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/geomag"
)

// labelBox holds the colors of the name box ATAK draws for a reference point.
type labelBox struct {
	Background string `json:"background,omitempty"`
	Text       string `json:"text,omitempty"`
}

// sensorView is the field of view ATAK draws for a sensor point.
type sensorView struct {
	Azimuth float64 `json:"azimuth"`
	FOV     float64 `json:"fov"`
	Range   float64 `json:"range"`
	Stroke  string  `json:"stroke,omitempty"`
	Fill    string  `json:"fill,omitempty"`
	Hidden  bool    `json:"hidden,omitempty"`
}

const maxSensorRangeMeters = 1e6

// vehicleModel is one of ATAK's vehicle models placed on the map, drawn from above at its real size.
type vehicleModel struct {
	Name     string  `json:"name"`
	Category string  `json:"category,omitempty"`
	Outline  bool    `json:"outline,omitempty"`
	Stroke   string  `json:"stroke,omitempty"`
	Fill     string  `json:"fill,omitempty"`
	Weight   float64 `json:"weight,omitempty"`
}

// modelOf reads the vehicle model ATAK sends with a u-d-v-m point.
func modelOf(e *cot.Event) *vehicleModel {
	n := e.D("model")
	if n == nil || strings.TrimSpace(n.Attr("name")) == "" {
		return nil
	}
	model := &vehicleModel{
		Name:     strings.TrimSpace(n.Attr("name")),
		Category: n.Attr("category"),
		Outline:  n.Attr("outline") == "true",
	}
	if c := e.D("strokeColor"); c != nil {
		model.Stroke = argbColor(c.Attr("value"))
	}
	if c := e.D("fillColor"); c != nil {
		model.Fill = argbColor(c.Attr("value"))
	}
	if w, ok := numAttr(e, "strokeWeight", "value"); ok {
		model.Weight = w
	}
	return model
}

// markerColor returns the color ATAK gives a point, which it writes as either argb or value.
func markerColor(e *cot.Event) string {
	n := e.D("color")
	if n == nil {
		return ""
	}
	if v := n.Attr("argb"); v != "" {
		return argbColor(v)
	}
	return argbColor(n.Attr("value"))
}

// maxIconPathLength bounds an icon path such as an icon set uid, group and file name.
const maxIconPathLength = 512

// checkIconPath accepts an ATAK icon path, an icon set's uid, group and file, or a COT_MAPPING path.
func checkIconPath(path string) error {
	if path == "" {
		return nil
	}
	parts := strings.Split(path, "/")
	bad := len(path) > maxIconPathLength || len(parts) != 3 || strings.Contains(path, "..")
	if !bad {
		bad = strings.IndexFunc(path, unicode.IsControl) >= 0 || slices.Contains(parts, "")
	}
	if bad {
		return errors.New("icon must be an icon set path such as <iconset uid>/<group>/<file>.png " +
			"or COT_MAPPING_SPOTMAP/b-m-p-s-m/<argb>")
	}
	return nil
}

func userIconPath(e *cot.Event) string {
	if n := e.D("usericon"); n != nil {
		return strings.TrimSpace(n.Attr("iconsetpath"))
	}
	return ""
}

func labelBoxOf(e *cot.Event) *labelBox {
	n := e.D("__refpoint")
	if n == nil {
		return nil
	}
	box := &labelBox{Background: argbColor(n.Attr("bgColor")), Text: argbColor(n.Attr("fontColor"))}
	if box.Background == "" && box.Text == "" {
		return nil
	}
	return box
}

func sensorOf(e *cot.Event) *sensorView {
	n := e.D("sensor")
	if n == nil {
		return nil
	}
	number := func(name string) (float64, bool) {
		v, err := strconv.ParseFloat(strings.TrimSpace(n.Attr(name)), 64)
		return v, err == nil && !math.IsNaN(v) && !math.IsInf(v, 0)
	}
	azimuth, ok1 := number("azimuth")
	fov, ok2 := number("fov")
	rng, ok3 := number("range")
	if !ok1 || !ok2 || !ok3 || fov <= 0 || fov > fullTurnDegrees || rng <= 0 || rng > maxSensorRangeMeters {
		return nil
	}
	view := &sensorView{
		Azimuth: math.Mod(math.Mod(azimuth, fullTurnDegrees)+fullTurnDegrees, fullTurnDegrees),
		FOV:     fov,
		Range:   rng,
		Stroke:  argbColor(n.Attr("strokeColor")),
		Hidden:  n.Attr("hideFov") == "true",
	}
	if fill, ok := fractionColor(number, "fovRed", "fovGreen", "fovBlue", "fovAlpha"); ok {
		view.Fill = fill
	}
	return view
}

// fractionColor builds a CSS color from four attributes that each hold a channel from 0 to 1.
func fractionColor(number func(string) (float64, bool), names ...string) (string, bool) {
	channels := make([]float64, len(names))
	for i, name := range names {
		v, ok := number(name)
		if !ok || v < 0 || v > 1 {
			return "", false
		}
		channels[i] = v
	}
	red, green, blue := channels[0]*maxChannel, channels[1]*maxChannel, channels[2]*maxChannel
	return fmt.Sprintf("rgba(%.0f,%.0f,%.0f,%.2f)", red, green, blue, channels[3]), true
}

// apiDeclination returns the magnetic declination at a point now, so the map can show bearings the way ATAK does.
func (s *Server) apiDeclination(w http.ResponseWriter, r *http.Request) {
	lat, err1 := strconv.ParseFloat(r.URL.Query().Get("lat"), 64)
	lon, err2 := strconv.ParseFloat(r.URL.Query().Get("lon"), 64)
	if err1 != nil || err2 != nil || !onGlobe(lat, lon) {
		apiError(w, http.StatusBadRequest, errors.New("give lat and lon in decimal degrees, for example ?lat=38.9&lon=-77.04"))
		return
	}
	now := time.Now().UTC()
	writeJSON(w, http.StatusOK, map[string]float64{
		"declination": geomag.Declination(lat, lon, 0, now),
		"convergence": gridConvergence(lat, lon),
	})
}
