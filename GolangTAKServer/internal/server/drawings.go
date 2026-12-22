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

	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/coords"
	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/cot"
	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/xmltree"
)

// Limits a drawing request is checked against.
const (
	maxDrawingPoints       = 5000
	maxDrawingTextLength   = 200
	maxDrawingRemarks      = 4000
	maxDrawingRadiusMeters = 2e7
	minStrokeWeight        = 1
	maxStrokeWeight        = 10
	defaultStrokeWeight    = 3
	defaultDrawingMinutes  = 24 * 60
	maxDrawingMinutes      = 365 * 24 * 60
	atakRed                = -65536
	// ATAK draws a BP/HA as a purple square 2 km across, its edges along the UTM grid, with a light purple fill.
	battlePositionHalfMeters = 1000
	battlePositionStroke     = -8454017
	battlePositionFill       = 645857407
)

// drawingTypes maps each drawing kind to the CoT type ATAK gives it.
var drawingTypes = map[string]string{
	shapeRectangle:      "u-d-r",
	shapePolygon:        "u-d-f",
	shapeLine:           "u-d-f",
	shapeFreehand:       "u-d-f-m",
	shapeCircle:         "u-d-c-c",
	shapeEllipse:        "u-d-c-e",
	shapeRangeRing:      "u-r-b-c-c",
	shapeRangeBearing:   "u-rb-a",
	shapeRoute:          "b-m-r",
	shapeBattlePosition: "u-d-r",
}

// strokeStyles lists the line styles ATAK draws.
var strokeStyles = []string{"solid", "dashed", "dotted"}

// routeMethods lists the ways of travel an ATAK route can be planned for.
var routeMethods = []string{"Driving", "Walking", "Flying", "Swimming", "Watercraft"}

// drawingRequest is a drawing made on the web map, with Radius and Minor as semi-axes in meters like shapeView.
type drawingRequest struct {
	UID      string         `json:"uid"`
	Kind     string         `json:"kind"`
	Name     string         `json:"name"`
	Points   [][2]float64   `json:"points"`
	Lines    [][][2]float64 `json:"lines"`
	Names    []string       `json:"names"`
	Radius   float64        `json:"radius"`
	Minor    float64        `json:"minor"`
	Angle    float64        `json:"angle"`
	Stroke   *int32         `json:"stroke"`
	Fill     *int32         `json:"fill"`
	Weight   float64        `json:"weight"`
	Style    string         `json:"style"`
	Labels   bool           `json:"labels"`
	NorthRef int            `json:"northRef"`
	Units    int            `json:"units"`
	Method   string         `json:"method"`
	Remarks  string         `json:"remarks"`
	Minutes  int            `json:"minutes"`
}

// drawingCreator names who made a drawing, as ATAK's creator element does.
type drawingCreator struct {
	UID      string
	Callsign string
}

func (s *Server) apiDrawing(w http.ResponseWriter, r *http.Request) {
	id := identityOf(r)
	var req drawingRequest
	if err := decodeBody(r, &req); err != nil {
		apiError(w, http.StatusBadRequest, err)
		return
	}
	e, err := buildDrawing(req, drawingCreator{UID: s.UID(), Callsign: firstNonEmpty(id.Name, "Web")}, time.Now())
	if err != nil {
		apiError(w, http.StatusBadRequest, err)
		return
	}
	m := NewMessage(e, nil, id.In)
	m.Everyone = id.Admin
	s.hub.Publish(m)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "uid": e.UID})
}

// buildDrawing turns a drawing request into the CoT event ATAK sends for the same drawing.
func buildDrawing(req drawingRequest, creator drawingCreator, now time.Time) (*cot.Event, error) {
	typ, ok := drawingTypes[req.Kind]
	if !ok {
		return nil, fmt.Errorf("unknown drawing kind %q: use one of rectangle, polygon, line, freehand, circle, "+
			"ellipse, range-ring, range-bearing, route or bpha", req.Kind)
	}
	if err := checkDrawing(req); err != nil {
		return nil, err
	}
	minutes := req.Minutes
	if minutes <= 0 {
		minutes = defaultDrawingMinutes
	}
	e := newDrawingEvent(firstNonEmpty(req.UID, cot.NewUID()), typ, now, time.Duration(minutes)*time.Minute)
	switch req.Kind {
	case shapeRoute:
		addRoute(e, req, creator, now)
	case shapeRangeBearing:
		addRangeBearing(e, req, creator, now)
	case shapeFreehand:
		addFreehand(e, req, creator, now)
	case shapeCircle, shapeEllipse, shapeRangeRing:
		addEllipse(e, req, creator, now)
	case shapeBattlePosition:
		addBattlePosition(e, req, creator, now)
	default:
		addOutline(e, req, creator, now)
	}
	return e, nil
}

func newDrawingEvent(uid, typ string, now time.Time, keep time.Duration) *cot.Event {
	e := cot.New(uid, typ, "h-e", keep)
	e.Time, e.Start, e.Stale = now.UTC(), now.UTC(), now.UTC().Add(keep)
	e.Access = "Undefined"
	return e
}

// checkDrawing rejects requests ATAK could not draw, saying what to send instead.
func checkDrawing(req drawingRequest) error {
	if len(req.UID) > maxDrawingTextLength || len(req.Name) > maxDrawingTextLength {
		return fmt.Errorf("uid and name must be at most %d characters", maxDrawingTextLength)
	}
	if len(req.Remarks) > maxDrawingRemarks {
		return fmt.Errorf("remarks must be at most %d characters", maxDrawingRemarks)
	}
	if strings.IndexFunc(req.UID, unicode.IsSpace) >= 0 {
		return errors.New("uid must not contain spaces")
	}
	if req.Style != "" && !slices.Contains(strokeStyles, req.Style) {
		return errors.New("style must be solid, dashed or dotted")
	}
	if req.Weight != 0 && (req.Weight < minStrokeWeight || req.Weight > maxStrokeWeight) {
		return fmt.Errorf("weight must be between %d and %d", minStrokeWeight, maxStrokeWeight)
	}
	if req.NorthRef < 0 || req.NorthRef > 2 || req.Units < 0 || req.Units > 2 {
		return errors.New("northRef and units must be 0, 1 or 2")
	}
	if req.Minutes > maxDrawingMinutes {
		return fmt.Errorf("minutes must be at most %d", maxDrawingMinutes)
	}
	if req.Method != "" && !slices.Contains(routeMethods, req.Method) {
		return errors.New("method must be Driving, Walking, Flying, Swimming or Watercraft")
	}
	if err := checkDrawingPoints(req); err != nil {
		return err
	}
	return checkDrawingSize(req)
}

// minimumPoints says how many points each drawing kind needs, and whether it needs exactly that many.
var minimumPoints = map[string]struct {
	count int
	exact bool
}{
	shapeRectangle:      {4, true},
	shapePolygon:        {3, false},
	shapeLine:           {2, false},
	shapeRoute:          {2, false},
	shapeCircle:         {1, true},
	shapeEllipse:        {1, true},
	shapeRangeRing:      {1, true},
	shapeRangeBearing:   {2, true},
	shapeBattlePosition: {1, false},
}

func checkDrawingPoints(req drawingRequest) error {
	all := slices.Clone(req.Points)
	if req.Kind == shapeFreehand {
		if len(req.Lines) == 0 {
			return errors.New("a freehand drawing needs lines, each a list of [lat, lon] points")
		}
		all = nil
		for _, line := range req.Lines {
			if len(line) < 2 {
				return errors.New("each freehand line needs at least 2 points")
			}
			all = append(all, line...)
		}
	} else {
		need := minimumPoints[req.Kind]
		if len(req.Points) < need.count || (need.exact && len(req.Points) != need.count) {
			qualifier := "at least"
			if need.exact {
				qualifier = "exactly"
			}
			noun := "points"
			if need.count == 1 {
				noun = "point"
			}
			return fmt.Errorf("a %s needs %s %d %s as [lat, lon]", req.Kind, qualifier, need.count, noun)
		}
	}
	if req.Kind == shapeBattlePosition && len(req.Points) != 1 && len(req.Points) != 4 {
		return errors.New("a bpha needs its center as one [lat, lon] point, or its four corners")
	}
	if len(all) > maxDrawingPoints {
		return fmt.Errorf("a drawing can have at most %d points", maxDrawingPoints)
	}
	for _, p := range all {
		if !onGlobe(p[0], p[1]) {
			return errors.New("every point needs a latitude from -90 to 90 and a longitude from -180 to 180")
		}
	}
	if len(req.Names) > len(req.Points) {
		return errors.New("names can have at most one entry per point")
	}
	for _, name := range req.Names {
		if len(name) > maxDrawingTextLength {
			return fmt.Errorf("each point name must be at most %d characters", maxDrawingTextLength)
		}
	}
	return nil
}

func checkDrawingSize(req drawingRequest) error {
	switch req.Kind {
	case shapeCircle, shapeRangeRing:
		if !inRadiusRange(req.Radius) {
			return fmt.Errorf("radius must be more than 0 and at most %g meters", maxDrawingRadiusMeters)
		}
	case shapeEllipse:
		if !inRadiusRange(req.Radius) || !inRadiusRange(req.Minor) {
			return fmt.Errorf("radius and minor must be more than 0 and at most %g meters", maxDrawingRadiusMeters)
		}
		if math.IsNaN(req.Angle) || math.IsInf(req.Angle, 0) {
			return errors.New("angle must be a compass bearing in degrees")
		}
	case shapeRangeBearing:
		if distanceMeters(req.Points[0][0], req.Points[0][1], req.Points[1][0], req.Points[1][1]) <= 0 {
			return errors.New("a range and bearing line needs two different points")
		}
	}
	return nil
}

func inRadiusRange(meters float64) bool {
	return meters > 0 && meters <= maxDrawingRadiusMeters
}

// addOutline fills in a rectangle, polygon or line, which ATAK sends as corner links around a center point.
func addOutline(e *cot.Event, req drawingRequest, creator drawingCreator, now time.Time) {
	points := req.Points
	if req.Kind == shapePolygon && points[0] != points[len(points)-1] {
		points = append(slices.Clone(points), points[0])
	}
	e.Point.Lat, e.Point.Lon = boxCenter(points)
	d := e.Detail
	d.AddNew("contact", "callsign", firstNonEmpty(req.Name, defaultDrawingName(req.Kind)))
	for _, p := range points {
		d.AddNew("link", "point", formatPoint(p))
	}
	d.AddNew("__shapeExtras", "cpvis", "true", "editable", "true")
	addCreator(d, creator, now)
	d.AddNew("archive")
	d.AddNew("labels_on", "value", strconv.FormatBool(req.Labels))
	if req.Kind != shapeRectangle {
		d.AddNew("color", "value", argbText(strokeOf(req)))
	}
	addStrokeAndFill(d, req, req.Kind != shapeLine)
	addRemarks(d, req)
}

// addBattlePosition fills in a BP/HA, a rectangle ATAK tags as a battle position, squared on the UTM grid around a center.
func addBattlePosition(e *cot.Event, req drawingRequest, creator drawingCreator, now time.Time) {
	square := req
	if len(req.Points) == 1 {
		square.Points = gridSquare(req.Points[0][0], req.Points[0][1], battlePositionHalfMeters)
	}
	square.Kind = shapeRectangle
	square.Name = firstNonEmpty(req.Name, defaultDrawingName(shapeBattlePosition))
	if square.Stroke == nil {
		stroke := int32(battlePositionStroke)
		square.Stroke = &stroke
	}
	if square.Fill == nil {
		fill := int32(battlePositionFill)
		square.Fill = &fill
	}
	addOutline(e, square, creator, now)
	e.Detail.AddNew("BPHA", "value", "BPHA")
}

// gridSquare returns the corners of a square on the UTM grid around a point, from the northwest corner clockwise.
func gridSquare(lat, lon, halfMeters float64) [][2]float64 {
	zone := coords.Zone(lat, lon)
	east, north := coords.ToUTM(lat, lon, zone)
	offsets := [][2]float64{{-1, 1}, {1, 1}, {1, -1}, {-1, -1}}
	corners := make([][2]float64, len(offsets))
	for i, o := range offsets {
		cornerLat, cornerLon := coords.FromUTM(zone, false, east+o[0]*halfMeters, north+o[1]*halfMeters)
		corners[i] = [2]float64{cornerLat, cornerLon}
	}
	return corners
}

// addEllipse fills in a circle, ellipse or range ring, which ATAK sends as an ellipse with a KML style.
func addEllipse(e *cot.Event, req drawingRequest, creator drawingCreator, now time.Time) {
	e.Point.Lat, e.Point.Lon = req.Points[0][0], req.Points[0][1]
	major, minor, angle := req.Radius, req.Radius, 360.0
	if req.Kind == shapeEllipse {
		major, minor, angle = req.Radius*2, req.Minor*2, normalizeDegrees(req.Angle)
	}
	d := e.Detail
	d.AddNew("contact", "callsign", firstNonEmpty(req.Name, defaultDrawingName(req.Kind)))
	shape := d.AddNew("shape")
	shape.AddNew("ellipse", "major", formatFloat(major), "minor", formatFloat(minor), "angle", formatFloat(angle))
	style := shape.AddNew("link", "uid", e.UID+".Style", "type", "b-x-KmlStyle", "relation", "p-c").AddNew("Style")
	line := style.AddNew("LineStyle")
	line.AddNew("color").Text = fmt.Sprintf("%08x", uint32(strokeOf(req)))
	line.AddNew("width").Text = formatFloat(weightOf(req))
	style.AddNew("PolyStyle").AddNew("color").Text = fmt.Sprintf("%08x", uint32(fillOf(req)))
	d.AddNew("__shapeExtras", "cpvis", "true", "editable", "true")
	addCreator(d, creator, now)
	d.AddNew("archive")
	d.AddNew("labels_on", "value", strconv.FormatBool(req.Labels))
	addStrokeAndFill(d, req, true)
	addRemarks(d, req)
	if req.Kind == shapeRangeRing {
		d.AddNew("color", "argb", argbText(strokeOf(req)))
	}
}

// addFreehand fills in a freehand drawing, which ATAK sends as one whole line event per stroke inside a link.
func addFreehand(e *cot.Event, req drawingRequest, creator drawingCreator, now time.Time) {
	name := firstNonEmpty(req.Name, defaultDrawingName(req.Kind))
	d := e.Detail
	d.AddNew("contact", "callsign", name)
	for _, line := range req.Lines {
		stroke := newDrawingEvent(cot.NewUID(), "u-d-f", now, e.Stale.Sub(e.Time))
		stroke.Point.Lat, stroke.Point.Lon = boxCenter(line)
		for _, p := range line {
			stroke.Detail.AddNew("link", "point", formatPoint(p))
		}
		stroke.Detail.AddNew("__shapeExtras", "cpvis", "true", "editable", "true")
		stroke.Detail.AddNew("archive")
		stroke.Detail.AddNew("labels_on", "value", "false")
		stroke.Detail.AddNew("contact", "callsign", name)
		addStrokeAndFill(stroke.Detail, req, false)
		d.AddNew("link", "line", string(stroke.XML()))
	}
	addCreator(d, creator, now)
	d.AddNew("archive")
	d.AddNew("labels_on", "value", "false")
	d.AddNew("color", "value", argbText(strokeOf(req)))
	addStrokeAndFill(d, req, false)
	addRemarks(d, req)
}

// addRangeBearing fills in a range and bearing line, which ATAK sends as its start with a true bearing and range.
func addRangeBearing(e *cot.Event, req drawingRequest, creator drawingCreator, now time.Time) {
	from, to := req.Points[0], req.Points[1]
	e.Point.Lat, e.Point.Lon = from[0], from[1]
	d := e.Detail
	d.AddNew("contact", "callsign", firstNonEmpty(req.Name, defaultDrawingName(req.Kind)))
	d.AddNew("range", "value", formatFloat(distanceMeters(from[0], from[1], to[0], to[1])))
	d.AddNew("bearing", "value", formatFloat(initialBearing(from[0], from[1], to[0], to[1])))
	d.AddNew("inclination", "value", "0")
	d.AddNew("rangeUnits", "value", strconv.Itoa(req.Units))
	d.AddNew("bearingUnits", "value", "0")
	d.AddNew("northRef", "value", strconv.Itoa(req.NorthRef))
	addCreator(d, creator, now)
	d.AddNew("archive")
	d.AddNew("labels_on", "value", strconv.FormatBool(req.Labels))
	d.AddNew("color", "value", argbText(strokeOf(req)))
	addStrokeAndFill(d, req, false)
	addRemarks(d, req)
	d.AddNew("link", "uid", creator.UID, "production_time", cot.FormatTime(now), "type", "a-f-G-U-C",
		"parent_callsign", creator.Callsign, "relation", "p-p")
}

// addRoute fills in a route, which ATAK sends as one waypoint link per point with no position of its own.
func addRoute(e *cot.Event, req drawingRequest, creator drawingCreator, now time.Time) {
	name := firstNonEmpty(req.Name, defaultDrawingName(req.Kind))
	stroke := argbText(strokeOf(req))
	d := e.Detail
	for i, p := range req.Points {
		d.AddNew("link", "uid", cot.NewUID(), "callsign", routePointName(req, name, i), "type", "b-m-p-w",
			"point", formatPoint(p), "remarks", "", "relation", "c")
	}
	d.AddNew("link_attr", "planningmethod", "Infil", "color", stroke, "method", firstNonEmpty(req.Method, "Driving"),
		"prefix", "CP", "style", "0", "type", "Vehicle", "stroke", strconv.Itoa(int(weightOf(req))),
		"direction", "Infil", "routetype", "Primary", "order", "Ascending Check Points")
	addStrokeAndFill(d, req, false)
	addRemarks(d, req)
	d.AddNew("__routeinfo").AddNew("__navcues")
	d.AddNew("color", "value", stroke)
	d.AddNew("archive")
	addCreator(d, creator, now)
	d.AddNew("contact", "callsign", name)
	d.AddNew("labels_on", "value", "false")
}

// routePointName names a route point as ATAK does, start point first and checkpoints after, unless one was given.
func routePointName(req drawingRequest, routeName string, i int) string {
	if i < len(req.Names) && strings.TrimSpace(req.Names[i]) != "" {
		return req.Names[i]
	}
	if i == 0 {
		return routeName + " SP"
	}
	return "CP" + strconv.Itoa(i)
}

func addCreator(d *xmltree.Node, creator drawingCreator, now time.Time) {
	d.AddNew("creator", "uid", creator.UID, "callsign", creator.Callsign, "time", cot.FormatTime(now), "type", "a-f-G-U-C")
}

// addStrokeAndFill adds the stroke, its weight and style, and the fill when the drawing has one.
func addStrokeAndFill(d *xmltree.Node, req drawingRequest, filled bool) {
	d.AddNew("strokeColor", "value", argbText(strokeOf(req)))
	d.AddNew("strokeWeight", "value", formatFloat(weightOf(req)))
	d.AddNew("strokeStyle", "value", firstNonEmpty(req.Style, "solid"))
	if filled {
		d.AddNew("fillColor", "value", argbText(fillOf(req)))
	}
}

func addRemarks(d *xmltree.Node, req drawingRequest) {
	d.AddNew("remarks").Text = req.Remarks
}

func defaultDrawingName(kind string) string {
	switch kind {
	case shapeRoute:
		return "Route"
	case shapeRangeBearing:
		return "R&B"
	case shapeRangeRing:
		return "R&B Circle"
	case shapeFreehand:
		return "Freehand"
	case shapeCircle:
		return "Drawing Circle"
	case shapeEllipse:
		return "Ellipse"
	case shapeRectangle:
		return "Rectangle"
	case shapeBattlePosition:
		return "BP HA"
	}
	return "Shape"
}

func strokeOf(req drawingRequest) int32 {
	if req.Stroke == nil {
		return atakRed
	}
	return *req.Stroke
}

// fillOf returns the fill color, which is see-through when none was given, as ATAK leaves it for range rings.
func fillOf(req drawingRequest) int32 {
	if req.Fill == nil {
		return strokeOf(req) & 0x00ffffff
	}
	return *req.Fill
}

func weightOf(req drawingRequest) float64 {
	if req.Weight == 0 {
		return defaultStrokeWeight
	}
	return req.Weight
}

func argbText(argb int32) string {
	return strconv.FormatInt(int64(argb), 10)
}

func formatFloat(v float64) string {
	return strconv.FormatFloat(v, 'f', -1, 64)
}

func formatPoint(p [2]float64) string {
	return formatFloat(p[0]) + "," + formatFloat(p[1])
}

// boxCenter returns the middle of the box around some points, which ATAK uses as a drawing's position.
func boxCenter(points [][2]float64) (float64, float64) {
	minLat, maxLat, minLon, maxLon := points[0][0], points[0][0], points[0][1], points[0][1]
	for _, p := range points[1:] {
		minLat, maxLat = math.Min(minLat, p[0]), math.Max(maxLat, p[0])
		minLon, maxLon = math.Min(minLon, p[1]), math.Max(maxLon, p[1])
	}
	return (minLat + maxLat) / 2, (minLon + maxLon) / 2
}

// initialBearing returns the true bearing in degrees from one point toward another on the sphere destination uses.
func initialBearing(lat1, lon1, lat2, lon2 float64) float64 {
	p1, p2 := lat1*math.Pi/180, lat2*math.Pi/180
	dl := (lon2 - lon1) * math.Pi / 180
	y := math.Sin(dl) * math.Cos(p2)
	x := math.Cos(p1)*math.Sin(p2) - math.Sin(p1)*math.Cos(p2)*math.Cos(dl)
	return normalizeDegrees(math.Atan2(y, x) * 180 / math.Pi)
}
