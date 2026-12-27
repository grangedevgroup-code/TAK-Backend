package server

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/cot"
)

const (
	historyQueue   = 8192
	maxTrackedUIDs = 20000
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
	ch      chan *Message
	mu      sync.Mutex
	day     string
	f       *os.File
	w       *bufio.Writer
	failing bool
	tmu     sync.RWMutex
	tracks  map[string]*track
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
		ch:     make(chan *Message, historyQueue),
		tracks: map[string]*track{},
		done:   make(chan struct{}),
		log:    slog.Default(),
	}, nil
}

func (h *History) Record(m *Message) {
	e := m.Event
	if e.IsControl() && !e.IsDelete() {
		return
	}
	select {
	case h.ch <- m:
	default:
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
			for {
				select {
				case m := <-h.ch:
					h.write(m)
				default:
					h.flush()
					h.closeFile()
					return
				}
			}
		case m := <-h.ch:
			h.write(m)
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
	t := h.tracks[e.UID]
	if t == nil {
		if len(h.tracks) > maxTrackedUIDs {
			h.tmu.Unlock()
			return
		}
		t = &track{}
		h.tracks[e.UID] = t
	}
	if cs := e.Callsign(); cs != "" {
		t.callsign = cs
	}
	t.typ = e.Type
	t.groups, t.all, t.heard = groups, all, time.Now()
	if n := len(t.points); n > 0 {
		last := t.points[n-1]
		if last.Lat == p.Lat && last.Lon == p.Lon && p.Time.Sub(last.Time) < time.Minute {
			h.tmu.Unlock()
			return
		}
	}
	t.points = append(t.points, p)
	if len(t.points) > trackLimit {
		t.points = append(t.points[:0:0], t.points[len(t.points)-trackLimit:]...)
	}
	h.tmu.Unlock()
}

func (h *History) Track(uid string, since time.Time, can historyFilter) (string, []TrackPoint) {
	h.tmu.RLock()
	defer h.tmu.RUnlock()
	t := h.tracks[uid]
	if t == nil || (can != nil && !can(historyAudience{groups: t.groups, everyone: t.all})) {
		return "", nil
	}
	var out []TrackPoint
	for _, p := range t.points {
		if p.Time.After(since) {
			out = append(out, p)
		}
	}
	return t.callsign, out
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

type historyQuery struct {
	UID    string
	UIDs   []string
	Type   string
	Start  time.Time
	End    time.Time
	Limit  int
	Latest bool
	Can    historyFilter
	Want   func(*cot.Event) bool
}

// Query returns stored events in the order they arrived, or the newest event of each object, up to the limit.
func (h *History) Query(q historyQuery) []*cot.Event {
	h.flush()
	files := h.days(q.Start, q.End)
	if q.Latest {
		return h.newestOfEach(files, q)
	}
	var out []*cot.Event
	for _, name := range files {
		h.readDay(name, q, func(e *cot.Event) {
			out = append(out, e)
			if q.Limit > 0 && len(out) >= 2*q.Limit {
				out = lastEvents(out, q.Limit)
			}
		})
	}
	return lastEvents(out, q.Limit)
}

func (h *History) newestOfEach(files []string, q historyQuery) []*cot.Event {
	found := map[string]*cot.Event{}
	for _, name := range slices.Backward(files) {
		day := map[string]*cot.Event{}
		h.readDay(name, q, func(e *cot.Event) { day[e.UID] = e })
		for uid, e := range day {
			if found[uid] == nil {
				found[uid] = e
			}
		}
		if wanted := len(q.wanted()); wanted > 0 && len(found) == wanted {
			break
		}
	}
	out := slices.SortedFunc(maps.Values(found), func(a, b *cot.Event) int { return a.Time.Compare(b.Time) })
	return lastEvents(out, q.Limit)
}

// lastEvents returns the end of a list, or all of it when the limit is 0.
func lastEvents(events []*cot.Event, limit int) []*cot.Event {
	if limit <= 0 || len(events) <= limit {
		return events
	}
	return slices.Delete(events, 0, len(events)-limit)
}

// readDay passes on the events of one history file that answer the query.
func (h *History) readDay(name string, q historyQuery, visit func(*cot.Event)) {
	f, err := os.Open(filepath.Join(h.dir, name))
	if err != nil {
		return
	}
	defer f.Close()
	wanted := q.wanted()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64<<10), 16<<20)
	for sc.Scan() {
		if len(wanted) > 0 && !wanted[storedUID(sc.Bytes())] {
			continue
		}
		if e := q.match(sc.Bytes()); e != nil {
			visit(e)
		}
	}
	if err := sc.Err(); err != nil {
		h.log.Warn("a history file could not be read to the end, so results from that day may be missing", "file", name, "err", err)
	}
}

// wanted returns the uids a query asks for as they are written in history files, or nothing when it asks for all.
func (q historyQuery) wanted() map[string]bool {
	out := make(map[string]bool, len(q.UIDs)+1)
	for _, uid := range q.UIDs {
		out[mustJSON(uid)] = true
	}
	if q.UID != "" {
		out[mustJSON(q.UID)] = true
	}
	return out
}

// storedUID cuts the uid out of a stored line, which is much faster than decoding the whole line.
func storedUID(line []byte) string {
	_, rest, _ := bytes.Cut(line, []byte(`,"u":`))
	uid, _, _ := bytes.Cut(rest, []byte(`,"y":`))
	return string(uid)
}

// match returns the event of a stored line, or nil when the line does not answer the query.
func (q historyQuery) match(line []byte) *cot.Event {
	var hl historyLine
	if json.Unmarshal(line, &hl) != nil || !strings.HasPrefix(hl.Y, q.Type) {
		return nil
	}
	t, _ := cot.ParseTime(hl.T)
	if (!q.Start.IsZero() && t.Before(q.Start)) || (!q.End.IsZero() && t.After(q.End)) {
		return nil
	}
	e, err := cot.Parse([]byte(hl.X))
	if err != nil {
		return nil
	}
	direct := hl.D || slices.ContainsFunc(e.Dests(), toPerson)
	if q.Can != nil && !q.Can(historyAudience{groups: hl.G, everyone: hl.A, direct: direct, readers: hl.R}) {
		return nil
	}
	if q.Want != nil && !q.Want(e) {
		return nil
	}
	return e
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
	maps.DeleteFunc(h.tracks, func(_ string, t *track) bool { return time.Since(t.heard) > trackMemory })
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

func (s *Server) tracksKML(uids []string, start, end time.Time, can historyFilter) string {
	var b strings.Builder
	b.WriteString(
		`<?xml version="1.0" encoding="UTF-8"?><kml xmlns="http://www.opengis.net/kml/2.2" xmlns:gx="http://www.google.com/kml/ext/2.2"><Document><name>`,
	)
	b.WriteString(kmlEscape(s.Config().Name + " tracks"))
	b.WriteString(`</name>`)
	for _, uid := range uids {
		var pts []TrackPoint
		callsign := uid
		if !start.IsZero() || !end.IsZero() {
			for _, e := range s.history.Query(historyQuery{UID: uid, Start: start, End: end, Limit: 100000, Can: can}) {
				if e.Callsign() != "" {
					callsign = e.Callsign()
				}
				pts = append(pts, TrackPoint{Time: e.Time, Lat: e.Point.Lat, Lon: e.Point.Lon, Hae: e.Point.Hae})
			}
		} else {
			cs, p := s.history.Track(uid, time.Time{}, can)
			pts = p
			if cs != "" {
				callsign = cs
			}
		}
		if len(pts) == 0 {
			continue
		}
		b.WriteString(`<Placemark><name>` + kmlEscape(callsign) + `</name><gx:Track>`)
		for _, p := range pts {
			b.WriteString(`<when>` + cot.FormatTime(p.Time) + `</when>`)
		}
		for _, p := range pts {
			hae := p.Hae
			if hae >= cot.Unknown {
				hae = 0
			}
			b.WriteString(
				`<gx:coord>` + cot.FormatFloat(
					p.Lon,
				) + ` ` + cot.FormatFloat(
					p.Lat,
				) + ` ` + cot.FormatFloat(
					hae,
				) + `</gx:coord>`,
			)
		}
		b.WriteString(`</gx:Track></Placemark>`)
	}
	b.WriteString(`</Document></kml>`)
	return b.String()
}
