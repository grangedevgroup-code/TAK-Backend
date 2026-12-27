package server

import (
	"context"
	"fmt"
	"math"
	"net"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/cot"
	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/memory"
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

// searchArea reads the area of a search form and returns a check for points inside it.
func searchArea(form url.Values) (func(p cot.Point) bool, error) {
	var bad error
	number := func(name string) float64 {
		v, err := strconv.ParseFloat(strings.TrimSpace(form.Get(name)), 64)
		if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
			bad = fmt.Errorf("%s must be a number", name)
		}
		return v
	}
	switch strings.ToLower(form.Get("searchArea")) {
	case "rectangle":
		top, bottom := number("rectangleTop"), number("rectangleBottom")
		left, right := number("rectangleLeft"), number("rectangleRight")
		return func(p cot.Point) bool {
			inside := p.Lon >= left && p.Lon <= right
			if left > right {
				inside = p.Lon >= left || p.Lon <= right
			}
			return inside && p.Lat <= top && p.Lat >= bottom
		}, bad
	case "circle":
		lat, lon, radius := number("centerLatitude"), number("centerLongitude"), number("radius")
		return func(p cot.Point) bool { return distanceMeters(p.Lat, p.Lon, lat, lon) <= radius }, bad
	}
	return func(cot.Point) bool { return true }, nil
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
	inArea, err := searchArea(form)
	if err != nil {
		writeText(w, http.StatusBadRequest, err.Error())
		return
	}
	types := splitList(form.Get("cotType"))
	// The events are held until all of them have been sent, which goes on after this request.
	ctx, cancel := context.WithTimeout(s.ctx, time.Hour)
	used := &requestMemory{held: memory.Reading.Hold(false, cancel)}
	release := func() {
		cancel()
		used.held.Close()
	}
	keep, err := s.history.Query(historyQuery{
		UID:    form.Get("uid"),
		Start:  start,
		End:    end,
		Limit:  limit,
		Latest: form.Get("latestByUid") == "true",
		Can:    s.historyFilter(identityOf(r)),
		Want: func(e *cot.Event) bool {
			return (len(types) == 0 || typeMatchesPrefix(e.Type, types)) && inArea(e.Point)
		},
		Memory: used,
	})
	if err != nil {
		release()
		apiError(w, http.StatusServiceUnavailable, err)
		return
	}
	slices.SortStableFunc(keep.hits, func(a, b historyHit) int { return a.time.Compare(b.time) })
	search := &cotSearch{
		ID:        cot.NewUID(),
		Status:    "SUBMITTED",
		Timestamp: time.Now().UTC(),
		Active:    true,
		Target:    proto + "://" + net.JoinHostPort(host, strconv.Itoa(port)),
		Count:     int64(keep.Len()),
	}
	s.cotSearch.put(search)
	replay := form.Get("replayMode") == "true"
	speed, _ := strconv.ParseFloat(form.Get("replaySpeed"), 64)
	if speed <= 0 {
		speed = 1
	}
	go func() {
		defer release()
		s.deliverCotSearch(ctx, search.ID, proto, net.JoinHostPort(host, strconv.Itoa(port)), keep, replay, speed)
	}()
	s.log.Info(
		"CoT query started",
		"id",
		search.ID,
		"results",
		keep.Len(),
		"target",
		search.Target,
		"by",
		identityOf(r).Name,
	)
	writeText(w, http.StatusOK, search.ID)
}

func (s *Server) deliverCotSearch(ctx context.Context, id, proto, addr string, events historyHits, replay bool, speed float64) {
	network := "tcp"
	if proto == "udp" {
		network = "udp"
	}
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
	for e := range events.All() {
		if replay && !prev.IsZero() {
			gap := time.Duration(float64(e.Time.Sub(prev)) / speed)
			if gap > 0 {
				select {
				case <-ctx.Done():
					s.cotSearch.update(id, func(c *cotSearch) { c.Status, c.Message, c.Active = "ERROR", "stopped before the end", false })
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
	if events.memory.wasShort() {
		s.cotSearch.update(id, func(c *cotSearch) {
			c.Status, c.Message, c.Active = "ERROR", "stopped early because the server is short of memory; try again later", false
		})
		return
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
