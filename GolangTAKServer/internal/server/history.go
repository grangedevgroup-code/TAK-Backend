package server

import (
	"bufio"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/cot"
	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/memory"
)

const (
	historyQueue   = 8192
	maxTrackedUIDs = 20000
	// maxAudiences is how many different sets of groups the track of one object is kept for.
	maxAudiences = 16
)

type TrackPoint struct {
	Time   time.Time `json:"t"`
	Lat    float64   `json:"lat"`
	Lon    float64   `json:"lon"`
	Hae    float64   `json:"hae"`
	Speed  float64   `json:"speed,omitempty"`
	Course float64   `json:"course,omitempty"`
}

type track struct {
	callsign string
	typ      string
	groups   []string
	all      bool
	points   []TrackPoint
	heard    time.Time
}

type historyLine struct {
	T string   `json:"t"`
	U string   `json:"u"`
	Y string   `json:"y"`
	G []string `json:"g,omitempty"`
	A bool     `json:"a,omitempty"`
	D bool     `json:"d,omitempty"`
	R []string `json:"r,omitempty"`
	X string   `json:"x"`
}

// historyAudience is who a stored event was sent to.
type historyAudience struct {
	groups   []string
	everyone bool
	direct   bool
	readers  []string
}

type historyFilter func(historyAudience) bool

func (s *Server) historyFilter(id *Identity) historyFilter {
	if id != nil && id.Admin {
		return nil
	}
	return func(a historyAudience) bool {
		if a.direct {
			return mayReadDirect(id, a.readers)
		}
		return a.everyone || s.visibleTo(id, s.dir.Mask(a.groups))
	}
}

type History struct {
	dir     string
	ch      *memory.Queue[*Message]
	mu      sync.Mutex
	day     string
	f       *os.File
	w       *bufio.Writer
	failing bool
	tmu     sync.RWMutex
	// tracks has one track of a uid for each audience it was sent to, so nobody sees where it was among other people.
	tracks  map[string][]*track
	Dropped atomic.Uint64
	Written atomic.Uint64
	done    chan struct{}
	names   func(GroupMask) []string
	log     *slog.Logger
}

const trackLimit = 720

func OpenHistory(dir string) (*History, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	return &History{
		dir:    dir,
		ch:     memory.NewQueue[*Message](memory.Waiting, historyQueue),
		tracks: map[string][]*track{},
		done:   make(chan struct{}),
		log:    slog.Default(),
	}, nil
}

func (h *History) Record(m *Message) {
	e := m.Event
	if e.IsControl() && !e.IsDelete() {
		return
	}
	if !h.ch.Offer(m) {
		h.Dropped.Add(1)
	}
}

func (h *History) Run(stop <-chan struct{}) {
	defer close(h.done)
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case <-stop:
			for m, ok := h.ch.Next(); ok; m, ok = h.ch.Next() {
				h.write(m)
			}
			h.flush()
			h.closeFile()
			return
		case <-h.ch.Ready():
			if m, ok := h.ch.Next(); ok {
				h.write(m)
			}
		case <-tick.C:
			h.flush()
		}
	}
}

func (h *History) Wait() { <-h.done }

func (h *History) write(m *Message) {
	e := m.Event
	var groups []string
	if h.names != nil && !m.Everyone {
		groups = h.names(m.Groups)
	}
	if e.Point.Lat != 0 || e.Point.Lon != 0 {
		if strings.HasPrefix(e.Type, "a-") && !m.direct {
			h.addPoint(e, groups, m.Everyone)
		}
	}
	day := m.Received.UTC().Format("2006-01-02")
	h.mu.Lock()
	defer h.mu.Unlock()
	if day != h.day || h.f == nil {
		h.closeLocked()
		if err := h.openDay(day); err != nil {
			h.writeFailed(err)
			return
		}
	}
	line, err := json.Marshal(
		historyLine{T: cot.FormatTime(m.Received), U: e.UID, Y: e.Type, G: groups, A: m.Everyone, D: m.direct, R: m.readers, X: string(m.XML())},
	)
	if err != nil {
		return
	}
	if _, err := h.w.Write(append(line, '\n')); err != nil {
		h.writeFailed(err)
		return
	}
	h.Written.Add(1)
}

// openDay opens the file of a day and ends a line that an earlier failure cut off.
func (h *History) openDay(day string) error {
	f, err := os.OpenFile(filepath.Join(h.dir, day+".jsonl"), os.O_CREATE|os.O_RDWR|os.O_APPEND, 0o640)
	if err != nil {
		return err
	}
	h.f, h.w, h.day = f, bufio.NewWriterSize(f, 128<<10), day
	size, err := f.Seek(0, io.SeekEnd)
	if err != nil || size == 0 {
		return err
	}
	var last [1]byte
	if _, err := f.ReadAt(last[:], size-1); err != nil {
		return err
	}
	if last[0] != '\n' {
		return h.w.WriteByte('\n')
	}
	return nil
}

// writeFailed closes the file after an error, so the next event opens it again.
func (h *History) writeFailed(err error) {
	h.Dropped.Add(1)
	if !h.failing {
		h.log.Error("history could not be saved, free some disk space or check the data folder", "err", err)
	}
	h.failing = true
	if h.f != nil {
		h.f.Close()
	}
	h.f, h.w, h.day = nil, nil, ""
}

func (h *History) addPoint(e *cot.Event, groups []string, all bool) {
	var sp, co float64
	if tr := e.D("track"); tr != nil {
		sp = cot.Finite(parseF(tr.Attr("speed")), 0)
		co = cot.Finite(parseF(tr.Attr("course")), 0)
	}
	p := TrackPoint{Time: e.Time, Lat: e.Point.Lat, Lon: e.Point.Lon, Hae: e.Point.Hae, Speed: sp, Course: co}
	h.tmu.Lock()
	defer h.tmu.Unlock()
	t := h.trackFor(e.UID, groups, all)
	if t == nil {
		return
	}
	if cs := e.Callsign(); cs != "" {
		t.callsign = cs
	}
	t.typ = e.Type
	t.heard = time.Now()
	if n := len(t.points); n > 0 {
		last := t.points[n-1]
		if last.Lat == p.Lat && last.Lon == p.Lon && p.Time.Sub(last.Time) < time.Minute {
			return
		}
	}
	t.points = append(t.points, p)
	if len(t.points) > trackLimit {
		t.points = append(t.points[:0:0], t.points[len(t.points)-trackLimit:]...)
	}
}

// trackFor finds or starts the track of a uid for an audience, or returns nil when there are too many objects. The lock is held.
func (h *History) trackFor(uid string, groups []string, all bool) *track {
	tracks := h.tracks[uid]
	for _, t := range tracks {
		if t.all == all && slices.Equal(t.groups, groups) {
			return t
		}
	}
	if len(tracks) == 0 && len(h.tracks) > maxTrackedUIDs {
		return nil
	}
	if len(tracks) == maxAudiences {
		oldest := slices.MinFunc(tracks, func(a, b *track) int { return a.heard.Compare(b.heard) })
		tracks = slices.DeleteFunc(tracks, func(t *track) bool { return t == oldest })
	}
	t := &track{groups: groups, all: all}
	h.tracks[uid] = append(tracks, t)
	return t
}

func (h *History) Track(uid string, since time.Time, can historyFilter) (string, []TrackPoint) {
	h.tmu.RLock()
	defer h.tmu.RUnlock()
	var callsign string
	var heard time.Time
	var out []TrackPoint
	for _, t := range h.tracks[uid] {
		if can != nil && !can(historyAudience{groups: t.groups, everyone: t.all}) {
			continue
		}
		if !t.heard.Before(heard) {
			callsign, heard = t.callsign, t.heard
		}
		for _, p := range t.points {
			if p.Time.After(since) {
				out = append(out, p)
			}
		}
	}
	slices.SortStableFunc(out, func(a, b TrackPoint) int { return a.Time.Compare(b.Time) })
	return callsign, out
}

func (h *History) flush() {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.w == nil {
		return
	}
	if err := h.w.Flush(); err != nil {
		h.writeFailed(err)
		return
	}
	if h.failing {
		h.log.Info("history is being saved again")
	}
	h.failing = false
}

func (h *History) closeLocked() {
	if h.f != nil {
		if err := errors.Join(h.w.Flush(), h.f.Sync(), h.f.Close()); err != nil {
			h.log.Error("the last events of a history file could not be saved", "file", h.day, "err", err)
		}
	}
	h.f, h.w, h.day = nil, nil, ""
}

func (h *History) closeFile() {
	h.mu.Lock()
	h.closeLocked()
	h.mu.Unlock()
}

func (h *History) days(start, end time.Time) []string {
	entries, err := os.ReadDir(h.dir)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		name := e.Name()
		if !strings.HasSuffix(name, ".jsonl") {
			continue
		}
		day := strings.TrimSuffix(name, ".jsonl")
		d, err := time.Parse("2006-01-02", day)
		if err != nil {
			continue
		}
		if !start.IsZero() && d.Add(24*time.Hour).Before(start) {
			continue
		}
		if !end.IsZero() && d.After(end) {
			continue
		}
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

func mustJSON(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

// isOlderDay reports whether every event in the file of a day arrived more than the given number of days ago.
func isOlderDay(name string, days int) bool {
	day, err := time.Parse(time.DateOnly, strings.TrimSuffix(name, ".jsonl"))
	return err == nil && day.AddDate(0, 0, days+1).Before(time.Now())
}

func (h *History) Cleanup(days int) int {
	if days <= 0 {
		return 0
	}
	n := 0
	for _, name := range h.days(time.Time{}, time.Time{}) {
		if !isOlderDay(name, days) {
			continue
		}
		if err := os.Remove(filepath.Join(h.dir, name)); err != nil {
			h.log.Warn("an old history file could not be deleted", "file", name, "err", err)
			continue
		}
		n++
	}
	return n
}

// trackMemory is how long the track of a silent object is kept in memory.
const trackMemory = 7 * 24 * time.Hour

func (h *History) forgetOldTracks() {
	h.tmu.Lock()
	defer h.tmu.Unlock()
	for uid, tracks := range h.tracks {
		h.tracks[uid] = slices.DeleteFunc(tracks, func(t *track) bool { return time.Since(t.heard) > trackMemory })
	}
	maps.DeleteFunc(h.tracks, func(_ string, tracks []*track) bool { return len(tracks) == 0 })
}

func (h *History) Usage() (int64, int) {
	entries, err := os.ReadDir(h.dir)
	if err != nil {
		return 0, 0
	}
	var total int64
	for _, e := range entries {
		if info, err := e.Info(); err == nil {
			total += info.Size()
		}
	}
	return total, len(entries)
}

func kmlEscape(s string) string { return xmlEscapeASCII(s) }

// writeTracksKML writes the paths of objects as one map file.
func (s *Server) writeTracksKML(w http.ResponseWriter, r *http.Request, uids []string, start, end time.Time) {
	can := s.historyFilter(identityOf(r))
	b := bufio.NewWriter(w)
	defer b.Flush()
	b.WriteString(
		`<?xml version="1.0" encoding="UTF-8"?><kml xmlns="http://www.opengis.net/kml/2.2" xmlns:gx="http://www.google.com/kml/ext/2.2"><Document><name>`,
	)
	b.WriteString(kmlEscape(s.Config().Name + " tracks"))
	b.WriteString(`</name>`)
	for _, uid := range uids {
		callsign, points := s.trackBetween(r, uid, start, end, can)
		if len(points) == 0 {
			continue
		}
		b.WriteString(`<Placemark><name>` + kmlEscape(callsign) + `</name><gx:Track>`)
		for _, p := range points {
			b.WriteString(`<when>` + cot.FormatTime(p.Time) + `</when>`)
		}
		for _, p := range points {
			hae := p.Hae
			if hae >= cot.Unknown {
				hae = 0
			}
			b.WriteString(`<gx:coord>` + cot.FormatFloat(p.Lon) + ` ` + cot.FormatFloat(p.Lat) + ` ` + cot.FormatFloat(hae) + `</gx:coord>`)
		}
		b.WriteString(`</gx:Track></Placemark>`)
	}
	b.WriteString(`</Document></kml>`)
}

// maxTrackPoints is how many positions of one object a map file has at most.
const maxTrackPoints = 100000

// trackBetween returns the name and path of an object, from history when a time is given and else from memory.
func (s *Server) trackBetween(r *http.Request, uid string, start, end time.Time, can historyFilter) (string, []TrackPoint) {
	callsign := uid
	if start.IsZero() && end.IsZero() {
		known, points := s.history.Track(uid, time.Time{}, can)
		return firstNonEmpty(known, callsign), points
	}
	var points []TrackPoint
	s.history.Each(historyQuery{UID: uid, Start: start, End: end, Can: can, Memory: requestMemoryOf(r.Context())}, func(e *cot.Event) {
		callsign = firstNonEmpty(e.Callsign(), callsign)
		if len(points) == maxTrackPoints {
			points = slices.Delete(points, 0, maxTrackPoints/2)
		}
		points = append(points, TrackPoint{Time: e.Time, Lat: e.Point.Lat, Lon: e.Point.Lon, Hae: e.Point.Hae})
	})
	return callsign, points
}
