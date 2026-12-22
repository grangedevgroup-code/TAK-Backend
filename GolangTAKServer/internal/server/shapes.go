package server

import (
	"encoding/base64"
	"fmt"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/cot"
	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/geomag"
)

// Shape kinds name the ATAK drawing types the web map draws differently.
const (
	shapeRoute        = "route"
	shapeRangeBearing = "range-bearing"
	shapeCircle       = "circle"
	shapeEllipse      = "ellipse"
	shapeRangeRing    = "range-ring"
	shapeRectangle    = "rectangle"
	shapePolygon      = "polygon"
	shapeLine         = "line"
	shapeFreehand     = "freehand"
	// shapeBattlePosition is ATAK's BP/HA mission point, a rectangle tagged as a battle position or holding area.
	shapeBattlePosition = "bpha"
)

// shapeView is a drawing with semi-axes in meters and Angle as the compass bearing of the Radius axis.
type shapeView struct {
	Kind     string         `json:"kind"`
	Points   [][2]float64   `json:"points,omitempty"`
	Lines    [][][2]float64 `json:"lines,omitempty"`
	Names    []string       `json:"names,omitempty"`
	Closed   bool           `json:"closed,omitempty"`
	Radius   float64        `json:"radius,omitempty"`
	Minor    float64        `json:"minor,omitempty"`
	Angle    float64        `json:"angle,omitempty"`
	Stroke   string         `json:"stroke,omitempty"`
	Fill     string         `json:"fill,omitempty"`
	Width    float64        `json:"width,omitempty"`
	Dash     string         `json:"dash,omitempty"`
	Labels   bool           `json:"labels,omitempty"`
	Range    float64        `json:"range,omitempty"`
	Bearing  float64        `json:"bearing,omitempty"`
	NorthRef string         `json:"northRef,omitempty"`
	Shown    *float64       `json:"shownBearing,omitempty"`
	Units    string         `json:"units,omitempty"`
	Route    bool           `json:"route,omitempty"`
	BPHA     bool           `json:"bpha,omitempty"`
}

// northRefNames maps ATAK's northRef values to the north a range and bearing readout uses.
var northRefNames = map[string]string{"0": "true", "1": "magnetic", "2": "grid"}

// rangeUnitNames maps ATAK's rangeUnits values to the units a range readout uses.
var rangeUnitNames = map[string]string{"0": "english", "1": "metric", "2": "nautical"}

// parseARGB reads a TAK color, an ARGB value written as a signed or unsigned 32-bit decimal number.
func parseARGB(v string) (uint32, bool) {
	v = strings.TrimSpace(v)
	if n, err := strconv.ParseInt(v, 10, 32); err == nil {
		return uint32(int32(n)), true
	}
	if n, err := strconv.ParseUint(v, 10, 32); err == nil {
		return uint32(n), true
	}
	return 0, false
}

// maxChannel is the largest value of one 8-bit color channel.
const maxChannel = 255

const maxShapePoints = 2000

func argbColor(v string) string {
	u, ok := parseARGB(v)
	if !ok {
		return ""
	}
	a := float64(u>>24) / maxChannel
	return fmt.Sprintf("rgba(%d,%d,%d,%.2f)", (u>>16)&0xff, (u>>8)&0xff, u&0xff, a)
}

func parsePoint(s string) ([2]float64, bool) {
	f := strings.Split(s, ",")
	if len(f) < 2 {
		return [2]float64{}, false
	}
	lat, err1 := strconv.ParseFloat(strings.TrimSpace(f[0]), 64)
	lon, err2 := strconv.ParseFloat(strings.TrimSpace(f[1]), 64)
	if err1 != nil || err2 != nil || !onGlobe(lat, lon) {
		return [2]float64{}, false
	}
	return [2]float64{lat, lon}, true
}

func numAttr(e *cot.Event, path, attr string) (float64, bool) {
	n := e.D(path)
	if n == nil {
		return 0, false
	}
	v, err := strconv.ParseFloat(strings.TrimSpace(n.Attr(attr)), 64)
	return v, err == nil && !math.IsNaN(v) && !math.IsInf(v, 0)
}

func shapeOf(e *cot.Event) *shapeView {
	if e.Detail == nil {
		return nil
	}
	t := e.Type
	view := shapeStyleOf(e)
	var names []string
	view.Points, names = linkPoints(e)
	switch {
	case strings.HasPrefix(t, "b-m-r"):
		view.Kind = shapeRoute
		view.Route = true
		if slices.ContainsFunc(names, func(n string) bool { return n != "" }) {
			view.Names = names
		}
		if n := e.D("link_attr"); n != nil && view.Stroke == "" {
			view.Stroke = argbColor(n.Attr("color"))
		}
	case strings.HasPrefix(t, "u-rb-a"):
		if !rangeBearingShape(e, view) {
			return nil
		}
	case strings.HasPrefix(t, "u-d-c") || strings.HasPrefix(t, "u-r-b-c"):
		if !ellipseShape(e, view) {
			return nil
		}
	case strings.HasPrefix(t, "u-d-r"):
		view.Kind = shapeRectangle
		view.Closed = true
		view.BPHA = e.D("BPHA") != nil
	case strings.HasPrefix(t, "u-d-f-m"):
		freehandShape(e, view)
	case strings.HasPrefix(t, "u-d-"):
		view.Kind = shapeLine
		if view.Fill != "" || (len(view.Points) > 2 && view.Points[0] == view.Points[len(view.Points)-1]) {
			view.Closed = true
		}
		if c := e.D("shape", "polyline"); c != nil && c.Attr("closed") == "true" {
			view.Closed = true
		}
		if view.Closed {
			view.Kind = shapePolygon
		}
	default:
		return nil
	}
	if view.Radius == 0 && len(view.Points) < 2 && len(view.Lines) == 0 {
		return nil
	}
	if len(view.Points) > maxShapePoints {
		view.Points = view.Points[:maxShapePoints]
		if view.Names != nil {
			view.Names = view.Names[:maxShapePoints]
		}
	}
	return view
}

// shapeStyleOf reads the stroke, fill and label settings every ATAK drawing carries.
func shapeStyleOf(e *cot.Event) *shapeView {
	view := &shapeView{}
	if n := e.D("strokeColor"); n != nil {
		view.Stroke = argbColor(n.Attr("value"))
	}
	if n := e.D("fillColor"); n != nil {
		view.Fill = argbColor(n.Attr("value"))
	}
	if w, ok := numAttr(e, "strokeWeight", "value"); ok {
		view.Width = w
	}
	if n := e.D("strokeStyle"); n != nil && (n.Attr("value") == "dashed" || n.Attr("value") == "dotted") {
		view.Dash = n.Attr("value")
	}
	if n := e.D("labels_on"); n != nil {
		view.Labels = n.Attr("value") == "true"
	}
	return view
}

// linkPoints returns the points of an event's links with the callsign each one carries.
func linkPoints(e *cot.Event) ([][2]float64, []string) {
	var points [][2]float64
	var names []string
	for _, l := range e.Detail.All("link") {
		if p, ok := parsePoint(l.Attr("point")); ok {
			points = append(points, p)
			names = append(names, l.Attr("callsign"))
		}
	}
	return points, names
}

// rangeBearingShape fills in a range and bearing line, which runs from the event's point.
func rangeBearingShape(e *cot.Event, view *shapeView) bool {
	rng, ok1 := numAttr(e, "range", "value")
	brg, ok2 := numAttr(e, "bearing", "value")
	if !ok1 || !ok2 || rng <= 0 {
		return false
	}
	view.Kind = shapeRangeBearing
	view.Range = rng
	view.Bearing = brg
	if n := e.D("northRef"); n != nil {
		view.NorthRef = northRefNames[n.Attr("value")]
	}
	if n := e.D("rangeUnits"); n != nil {
		view.Units = rangeUnitNames[n.Attr("value")]
	}
	shown := shownBearing(brg, view.NorthRef, e)
	view.Shown = &shown
	lat, lon := destination(e.Point.Lat, e.Point.Lon, rng, brg)
	view.Points = [][2]float64{{e.Point.Lat, e.Point.Lon}, {lat, lon}}
	return true
}

// shownBearing turns a true bearing into the north reference the sender picked, as ATAK shows it.
func shownBearing(trueBearing float64, northRef string, e *cot.Event) float64 {
	switch northRef {
	case "magnetic":
		return geomag.MagneticBearing(trueBearing, e.Point.Lat, e.Point.Lon, e.Point.Hae, e.Time)
	case "grid":
		return normalizeDegrees(trueBearing - gridConvergence(e.Point.Lat, e.Point.Lon))
	}
	return trueBearing
}

// utmZoneWidthDegrees is the width of one UTM zone.
const utmZoneWidthDegrees = 6

// gridConvergence returns the angle in degrees from true north to UTM grid north.
func gridConvergence(lat, lon float64) float64 {
	zone := math.Floor((lon + 180) / utmZoneWidthDegrees)
	centralMeridian := zone*utmZoneWidthDegrees - 180 + utmZoneWidthDegrees/2
	fromMeridian := (lon - centralMeridian) * math.Pi / 180
	return math.Atan(math.Tan(fromMeridian)*math.Sin(lat*math.Pi/180)) * 180 / math.Pi
}

func normalizeDegrees(d float64) float64 {
	d = math.Mod(d, fullTurnDegrees)
	if d < 0 {
		d += fullTurnDegrees
	}
	return d
}

// ellipseShape fills in a circle or ellipse, where ATAK writes a circle's radius but an ellipse's full axes.
func ellipseShape(e *cot.Event, view *shapeView) bool {
	el := e.D("shape", "ellipse")
	if el == nil {
		return false
	}
	major, err := strconv.ParseFloat(el.Attr("major"), 64)
	if err != nil || major <= 0 {
		return false
	}
	minor, _ := strconv.ParseFloat(el.Attr("minor"), 64)
	view.Points = nil
	view.Closed = true
	switch {
	case strings.HasPrefix(e.Type, "u-d-c-e"):
		view.Kind = shapeEllipse
		view.Radius = major / 2
		view.Minor = minor / 2
		view.Angle, _ = strconv.ParseFloat(el.Attr("angle"), 64)
	case strings.HasPrefix(e.Type, "u-r-b-c"):
		view.Kind = shapeRangeRing
		view.Radius = major
	default:
		view.Kind = shapeCircle
		view.Radius = major
	}
	if ls := e.D("shape", "link", "Style", "LineStyle", "color"); ls != nil && view.Stroke == "" {
		view.Stroke = kmlColor(ls.Text)
	}
	return true
}

// freehandShape reads the strokes of a freehand drawing, each one a whole CoT event kept in a link.
func freehandShape(e *cot.Event, view *shapeView) {
	view.Kind = shapeFreehand
	view.Points = nil
	total := 0
	for _, l := range e.Detail.All("link") {
		stroke, err := cot.Parse([]byte(l.Attr("line")))
		if err != nil || stroke.Detail == nil {
			continue
		}
		points, _ := linkPoints(stroke)
		if len(points) < 2 || total+len(points) > maxShapePoints {
			continue
		}
		total += len(points)
		view.Lines = append(view.Lines, points)
		if len(view.Lines) == 1 {
			if inner := shapeStyleOf(stroke); inner.Stroke != "" {
				view.Stroke = inner.Stroke
				view.Width = firstPositive(inner.Width, view.Width)
			}
		}
	}
}

func firstPositive(values ...float64) float64 {
	for _, v := range values {
		if v > 0 {
			return v
		}
	}
	return 0
}

// kmlColor reads the color of a shape's KML style, which ATAK writes as aarrggbb hex rather than KML's aabbggrr.
func kmlColor(v string) string {
	v = strings.TrimSpace(v)
	if len(v) != 8 {
		return ""
	}
	n, err := strconv.ParseUint(v, 16, 32)
	if err != nil {
		return ""
	}
	return fmt.Sprintf("rgba(%d,%d,%d,%.2f)", (n>>16)&0xff, (n>>8)&0xff, n&0xff, float64(n>>24)/maxChannel)
}

func medevacOf(e *cot.Event) map[string]string {
	n := e.D("_medevac_")
	if n == nil {
		return nil
	}
	out := map[string]string{}
	for _, a := range n.Attrs {
		if v := strings.TrimSpace(a.Value); v != "" && len(out) < 64 {
			out[a.Name] = v
		}
	}
	for _, c := range n.Children {
		if c.Name == "zMistsMap" {
			for i, z := range c.All("zMist") {
				for _, a := range z.Attrs {
					if v := strings.TrimSpace(a.Value); v != "" {
						out[fmt.Sprintf("zmist%d_%s", i+1, a.Name)] = v
					}
				}
			}
		}
	}
	return out
}

func imageOf(e *cot.Event) ([]byte, string) {
	n := e.D("image")
	if n == nil || strings.TrimSpace(n.Text) == "" {
		return nil, ""
	}
	data, err := base64.StdEncoding.DecodeString(strings.Join(strings.Fields(n.Text), ""))
	if err != nil || len(data) == 0 {
		return nil, ""
	}
	mime := http.DetectContentType(data)
	if !strings.HasPrefix(mime, "image/") {
		return nil, ""
	}
	return data, mime
}

func (s *Server) apiEventImage(w http.ResponseWriter, r *http.Request) {
	id := identityOf(r)
	m := s.hub.CachedEvent(r.PathValue("uid"))
	if m == nil || (!m.Everyone && !id.Admin && !s.visibleTo(id, m.Groups)) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "no image for that object"})
		return
	}
	data, mime := imageOf(m.Event)
	if data == nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "no image for that object"})
		return
	}
	w.Header().Set("Content-Type", mime)
	w.Header().Set("Content-Security-Policy", "sandbox")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "private, max-age=60")
	w.Write(data)
}
