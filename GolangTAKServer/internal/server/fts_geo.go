package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/cot"
)

func (s *Server) ftsKML(w http.ResponseWriter, r *http.Request) {
	b, err := readFTS(r)
	if err != nil {
		writeText(w, http.StatusBadRequest, err.Error())
		return
	}
	lat, ok1 := b.num("latitude")
	lon, ok2 := b.num("longitude")
	if !ok1 || !ok2 || !onGlobe(lat, lon) {
		writeText(w, http.StatusBadRequest, "latitude and longitude are required")
		return
	}
	name := firstNonEmpty(b.str("name"), "KML point")
	var rows []string
	switch body := b["body"].(type) {
	case map[string]any:
		keys := make([]string, 0, len(body))
		for k := range body {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		for _, k := range keys {
			rows = append(rows, k+": "+ftsBody(body).str(k))
		}
	case string:
		var m map[string]any
		if json.Unmarshal([]byte(body), &m) == nil {
			for k, v := range m {
				rows = append(rows, k+": "+ftsBody{"v": v}.str("v"))
			}
			slices.Sort(rows)
		} else if body != "" {
			rows = append(rows, body)
		}
	}
	uid := firstNonEmpty(b.str("uid"), cot.NewUID())
	e := cot.New(uid, "b-m-p-s-m", "h-g-i-g-o", s.ftsTimeout(b, 24*time.Hour))
	e.Point = cot.Point{Lat: lat, Lon: lon, Hae: cot.Unknown, Ce: cot.Unknown, Le: cot.Unknown}
	e.Detail.AddNew("contact", "callsign", name)
	if len(rows) > 0 {
		e.Detail.AddNew("remarks").Text = strings.Join(rows, "\n")
	}
	e.Detail.AddNew("archive")
	s.ftsPublish(r, e)
	writeText(w, http.StatusOK, uid)
}

func parseZone(q url.Values) (func(lat, lon float64) bool, error) {
	if z := q.Get("zone"); z != "" {
		poly := parseFilterPolygon(z)
		if poly == nil {
			return nil, errors.New("zone must be at least three \"longitude latitude\" points separated by commas")
		}
		return func(lat, lon float64) bool { return pointInPolygon(lat, lon, poly) }, nil
	}
	f := func(keys ...string) (float64, bool) {
		for _, k := range keys {
			if v, err := strconv.ParseFloat(q.Get(k), 64); err == nil {
				return v, true
			}
		}
		return 0, false
	}
	n, ok1 := f("north", "maxLatitude", "top")
	so, ok2 := f("south", "minLatitude", "bottom")
	e, ok3 := f("east", "maxLongitude", "right")
	wv, ok4 := f("west", "minLongitude", "left")
	if !ok1 || !ok2 || !ok3 || !ok4 {
		return nil, errors.New("give north, south, east and west, or a zone polygon")
	}
	if so > n {
		so, n = n, so
	}
	return func(lat, lon float64) bool {
		if lat < so || lat > n {
			return false
		}
		if wv <= e {
			return lon >= wv && lon <= e
		}
		return lon >= wv || lon <= e
	}, nil
}

func (s *Server) ftsGeoByZone(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	inside, err := parseZone(q)
	if err != nil {
		writeText(w, http.StatusBadRequest, err.Error())
		return
	}
	attitude := ftsAttitude[strings.ToLower(q.Get("attitude"))]
	id := identityOf(r)
	out := []map[string]any{}
	for _, m := range s.hub.Cached() {
		e := m.Event
		if !strings.HasPrefix(e.Type, "a-") || (!m.Everyone && !id.Admin && !s.visibleTo(id, m.Groups)) {
			continue
		}
		if attitude != "" && (len(e.Type) < 3 || e.Type[2:3] != attitude) {
			continue
		}
		if !inside(e.Point.Lat, e.Point.Lon) {
			continue
		}
		out = append(
			out,
			map[string]any{
				"uid":       e.UID,
				"type":      e.Type,
				"name":      e.Callsign(),
				"latitude":  e.Point.Lat,
				"longitude": e.Point.Lon,
				"how":       e.How,
				"time":      e.Time,
				"stale":     e.Stale,
			},
		)
	}
	writeJSON(w, http.StatusOK, out)
}
