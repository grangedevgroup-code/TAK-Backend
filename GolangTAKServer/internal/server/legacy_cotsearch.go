package server

import (
	"context"
	"math"
	"net"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/cot"
)

type cotSearch struct {
	ID        string    `json:"id"`
	Status    string    `json:"status"`
	Message   string    `json:"message,omitempty"`
	Count     int64     `json:"count"`
	BytesSent int64     `json:"bytesSent"`
	Timestamp time.Time `json:"timestamp"`
	Active    bool      `json:"active"`
	Target    string    `json:"target"`
}

type cotSearches struct {
	mu   sync.Mutex
	list map[string]*cotSearch
}

func (cs *cotSearches) put(c *cotSearch) {
	cs.mu.Lock()
	defer cs.mu.Unlock()
	if cs.list == nil {
		cs.list = map[string]*cotSearch{}
	}
	cs.list[c.ID] = c
	if len(cs.list) > maxCotSearches {
		var oldest *cotSearch
		for _, x := range cs.list {
			if !x.Active && (oldest == nil || x.Timestamp.Before(oldest.Timestamp)) {
				oldest = x
			}
		}
		if oldest != nil {
			delete(cs.list, oldest.ID)
		}
	}
}

func (cs *cotSearches) update(id string, fn func(c *cotSearch)) {
	cs.mu.Lock()
	defer cs.mu.Unlock()
	if c := cs.list[id]; c != nil {
		fn(c)
	}
}

func (cs *cotSearches) snapshot() []cotSearch {
	cs.mu.Lock()
	defer cs.mu.Unlock()
	out := make([]cotSearch, 0, len(cs.list))
	for _, c := range cs.list {
		out = append(out, *c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Timestamp.After(out[j].Timestamp) })
	return out
}

func haversineM(lat1, lon1, lat2, lon2 float64) float64 {
	const r = 6371000
	p1, p2 := lat1*math.Pi/180, lat2*math.Pi/180
	dp, dl := (lat2-lat1)*math.Pi/180, (lon2-lon1)*math.Pi/180
	a := math.Sin(dp/2)*math.Sin(dp/2) + math.Cos(p1)*math.Cos(p2)*math.Sin(dl/2)*math.Sin(dl/2)
	return 2 * r * math.Atan2(math.Sqrt(a), math.Sqrt(1-a))
}

func (s *Server) cotQueryServlet(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	r.ParseForm()
	form := r.Form
	host, proto := form.Get("hostName"), strings.ToLower(firstNonEmpty(form.Get("protocol"), "tcp"))
	port, err := strconv.Atoi(form.Get("port"))
	if host == "" || err != nil || port <= 0 || port > maxPort {
		writeText(w, http.StatusBadRequest, "Invalid port number")
		return
	}
	parse := func(k string) (time.Time, bool) {
		v := form.Get(k)
		if v == "" {
			return time.Time{}, true
		}
		t, err := cot.ParseTime(v)
		return t, err == nil
	}
	start, ok1 := parse("minimumStartTime")
	end, ok2 := parse("maximumStartTime")
	if !ok1 || !ok2 {
		writeText(
			w,
			http.StatusBadRequest,
			"Invalid date format. An example of the  correct date format is: 2001-03-29T16:41:03.5Z",
		)
		return
	}
	limit, _ := strconv.Atoi(form.Get("maximumResults"))
	if limit <= 0 || limit > maxHistoryRows {
		limit = 10000
	}
	hq := historyQuery{
		UID:    form.Get("uid"),
		Start:  start,
		End:    end,
		Limit:  limit,
		Latest: form.Get("latestByUid") == "true",
		Can:    s.historyFilter(identityOf(r)),
	}
	events := s.history.Query(hq)
	area := strings.ToLower(form.Get("searchArea"))
	f := func(k string) float64 { v, _ := strconv.ParseFloat(form.Get(k), 64); return v }
	typ := form.Get("cotType")
	var keep []*cot.Event
	for _, e := range events {
		if typ != "" && !typeMatchesPrefix(e.Type, splitList(typ)) {
			continue
		}
		p := e.Point
		switch area {
		case "rectangle":
			if p.Lat > f("rectangleTop") || p.Lat < f("rectangleBottom") || p.Lon < f("rectangleLeft") ||
				p.Lon > f("rectangleRight") {
				continue
			}
		case "circle":
			if haversineM(p.Lat, p.Lon, f("centerLatitude"), f("centerLongitude")) > f("radius") {
				continue
			}
		}
		keep = append(keep, e)
	}
	sort.SliceStable(keep, func(i, j int) bool { return keep[i].Time.Before(keep[j].Time) })
	search := &cotSearch{
		ID:        cot.NewUID(),
		Status:    "SUBMITTED",
		Timestamp: time.Now().UTC(),
		Active:    true,
		Target:    proto + "://" + net.JoinHostPort(host, strconv.Itoa(port)),
		Count:     int64(len(keep)),
	}
	s.cotSearch.put(search)
	replay := form.Get("replayMode") == "true"
	speed, _ := strconv.ParseFloat(form.Get("replaySpeed"), 64)
	if speed <= 0 {
		speed = 1
	}
	go s.deliverCotSearch(search.ID, proto, net.JoinHostPort(host, strconv.Itoa(port)), keep, replay, speed)
	s.log.Info(
		"CoT query started",
		"id",
		search.ID,
		"results",
		len(keep),
		"target",
		search.Target,
		"by",
		identityOf(r).Name,
	)
	writeText(w, http.StatusOK, search.ID)
}

func (s *Server) deliverCotSearch(id, proto, addr string, events []*cot.Event, replay bool, speed float64) {
	network := "tcp"
	if proto == "udp" {
		network = "udp"
	}
	ctx, cancel := context.WithTimeout(s.ctx, time.Hour)
	defer cancel()
	d := net.Dialer{Timeout: 10 * time.Second}
	conn, err := d.DialContext(ctx, network, addr)
	if err != nil {
		s.cotSearch.update(id, func(c *cotSearch) { c.Status, c.Message, c.Active = "ERROR", err.Error(), false })
		return
	}
	defer conn.Close()
	status := "SENDING"
	if replay {
		status = "REPLAYING"
	}
	s.cotSearch.update(id, func(c *cotSearch) { c.Status = status })
	var prev time.Time
	for _, e := range events {
		if replay && !prev.IsZero() {
			gap := time.Duration(float64(e.Time.Sub(prev)) / speed)
			if gap > 0 {
				select {
				case <-ctx.Done():
					return
				case <-time.After(min(gap, 10*time.Minute)):
				}
			}
		}
		prev = e.Time
		b := e.XML()
		conn.SetWriteDeadline(time.Now().Add(legacyWriteTimeout))
		if _, err := conn.Write(b); err != nil {
			s.cotSearch.update(id, func(c *cotSearch) { c.Status, c.Message, c.Active = "ERROR", err.Error(), false })
			return
		}
		s.cotSearch.update(id, func(c *cotSearch) { c.BytesSent += int64(len(b)) })
	}
	s.cotSearch.update(id, func(c *cotSearch) { c.Status, c.Active = "DONE", false })
}

func (s *Server) cotSearchList(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.envelope("com.bbn.marti.cot.search.model.CotSearch", s.cotSearch.snapshot()))
}

func (s *Server) cotSearchGet(w http.ResponseWriter, r *http.Request) {
	for _, c := range s.cotSearch.snapshot() {
		if c.ID == r.PathValue("id") {
			writeJSON(w, http.StatusOK, s.envelope("com.bbn.marti.cot.search.model.CotSearch", c))
			return
		}
	}
	writeJSON(w, http.StatusNotFound, s.envelope("error", "no such search"))
}

func (s *Server) cotSearchDate(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.envelope("java.util.Date", isoTime(time.Now().UTC())))
}

const (
	maxCotSearches     = 200
	legacyWriteTimeout = 30 * time.Second
)
