package server

import (
	_ "embed"
	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/textcut"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/cot"
)

const maxMarkerNameChars = 80

type LocateConfig struct {
	Enabled bool   `json:"enabled"`
	Public  bool   `json:"public"`
	CotType string `json:"cotType"`
	Group   string `json:"group"`
	Mission string `json:"mission"`
}

var locateLimiter = newLimiter(60, 10*time.Minute)

var locateUnsafe = regexp.MustCompile(`[^A-Za-z0-9_-]+`)

func (s *Server) locatePost(w http.ResponseWriter, r *http.Request) {
	locate := s.Config().Locate
	if !locate.Enabled {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "locate is turned off on this server"})
		return
	}
	id := identityOf(r)
	if !locate.Public && (id == nil || id.Anon) {
		w.Header().Set("WWW-Authenticate", `Basic realm="GolangTAKServer"`)
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "sign in to report a location"})
		return
	}
	if locateLimiter.blocked(requestIP(r)) {
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "too many reports, try again shortly"})
		return
	}
	locateLimiter.fail(requestIP(r))
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	r.ParseForm()
	lat, err1 := strconv.ParseFloat(r.Form.Get("latitude"), 64)
	lon, err2 := strconv.ParseFloat(r.Form.Get("longitude"), 64)
	name := strings.TrimSpace(r.Form.Get("name"))
	if err1 != nil || err2 != nil || !onGlobe(lat, lon) || name == "" || len(name) > maxMarkerNameChars {
		writeJSON(
			w,
			http.StatusBadRequest,
			map[string]string{"error": "latitude, longitude and a name up to 80 characters are required"},
		)
		return
	}
	remarks := textcut.Bytes(r.Form.Get("remarks"), maxChatChars)
	// A signed-in reporter gets a marker of their own, so nobody else can move it.
	reporter := ""
	if id != nil && !id.Anon {
		reporter = "@" + id.Name
	}
	e := cot.New(
		"locate-"+strings.ToLower(locateUnsafe.ReplaceAllString(name, "-")+reporter),
		firstNonEmpty(locate.CotType, "a-f-G"),
		"h-e",
		24*time.Hour,
	)
	e.Point = cot.Point{Lat: lat, Lon: lon, Hae: cot.Unknown, Ce: cot.Unknown, Le: cot.Unknown}
	if acc, err := strconv.ParseFloat(r.Form.Get("accuracy"), 64); err == nil && acc > 0 {
		e.Point.Ce = acc
	}
	e.Detail.AddNew("contact", "callsign", name)
	if remarks != "" {
		e.Detail.AddNew("remarks").Text = remarks
	}
	e.Detail.AddNew("archive")
	m := NewMessage(e, nil, nil)
	if locate.Group == "" {
		m.Everyone = true
	} else {
		if _, err := s.dir.EnsureGroup(locate.Group, "Locate reports", false); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		m.Groups = s.dir.Mask([]string{locate.Group})
	}
	if locate.Mission != "" {
		e.SetDests([]cot.Dest{{Mission: locate.Mission}})
		s.ensureSystemMission(locate.Mission, "Locate reports", nil)
	}
	s.hub.Publish(m)
	if locate.Mission != "" {
		e2 := e.Clone()
		e2.SetDests(nil)
		m2 := NewMessage(e2, nil, m.Groups)
		m2.Everyone = m.Everyone
		s.hub.Publish(m2)
	}
	s.log.Info("location reported", "name", name, "remote", requestIP(r))
	writeJSON(w, http.StatusOK, map[string]string{"uid": e.UID})
}

func (s *Server) locatePage(w http.ResponseWriter, r *http.Request) {
	if !s.Config().Locate.Enabled {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().
		Set("Content-Security-Policy", "default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; connect-src 'self'; frame-ancestors 'none'")
	w.Write([]byte(locateHTML))
}

// locateHTML is the public page where a person shares their location with the team.
//
//go:embed locate.html
var locateHTML string
