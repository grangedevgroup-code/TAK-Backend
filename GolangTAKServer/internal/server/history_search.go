package server

import (
	"bufio"
	"bytes"
	"container/list"
	"encoding/json"
	"errors"
	"io"
	"iter"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/cot"
	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/memory"
	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/xmltree"
)

const (
	// maxHistoryLineBytes is the longest line of a history file that is read.
	maxHistoryLineBytes = 32 << 20
	historyReadBytes    = 64 << 10
	// hitBytes is about what an event that was found takes beside its text.
	hitBytes = 256
	// lineCopies is how often the text of a stored event is in memory while it is read.
	lineCopies = 4
)

var errLineTooLong = errors.New("a line is too long")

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
	// Memory is what the events are held in, or nil for the server itself.
	Memory *requestMemory
}

// historyHits is what a search found, where every event is parsed whenever it is asked for because it takes several times more memory then.
type historyHits struct {
	hits   []historyHit
	bytes  int64
	memory *requestMemory
}

type historyHit struct {
	uid string
	xml string
	// time is when the event says that it happened.
	time time.Time
}

func (h historyHit) bytes() int64 { return hitBytes + int64(len(h.xml)) }

func (h historyHits) Len() int { return len(h.hits) }

// All goes through the events, oldest first, and ends early when there is no memory for one.
func (h historyHits) All() iter.Seq[*cot.Event] {
	return func(yield func(*cot.Event) bool) {
		for _, hit := range h.hits {
			if h.memory.find(h.bytes+documentCost(hit.xml)) != nil {
				return
			}
			if e, err := cot.Parse([]byte(hit.xml)); err == nil && !yield(e) {
				return
			}
		}
	}
}

// Last returns the newest event, or nil without one.
func (h historyHits) Last() *cot.Event {
	if len(h.hits) == 0 {
		return nil
	}
	for e := range (historyHits{hits: h.hits[len(h.hits)-1:], bytes: h.bytes, memory: h.memory}).All() {
		return e
	}
	return nil
}

// documentCost is about what a stored event takes while it is parsed and written again.
func documentCost(xml string) int64 {
	return int64(len(xml))*lineCopies + xmltree.ParsedBytes([]byte(xml))
}

// newestHits keeps the newest events of a search, whose oldest ones go when there are too many or they take too much memory.
type newestHits struct {
	// isLatest means that only the newest event of each object is wanted.
	isLatest  bool
	mostHits  int
	mostBytes int64
	// newer holds the events of newer days, and seen their objects.
	newer []historyHit
	seen  map[string]bool
	day   *list.List
	byUID map[string]*list.Element
	bytes int64
	isCut bool
}

func (n *newestHits) len() int { return len(n.newer) + n.day.Len() }

// isFull reports whether an older day cannot add anything.
func (n *newestHits) isFull() bool { return n.isCut || (n.mostHits > 0 && n.len() >= n.mostHits) }

// add keeps the next event of the day, or only the newest one of every object.
func (n *newestHits) add(hit historyHit) {
	if n.isLatest {
		if n.seen[hit.uid] {
			return
		}
		if earlier := n.byUID[hit.uid]; earlier != nil {
			n.drop(earlier)
		}
	}
	added := n.day.PushBack(hit)
	if n.isLatest {
		n.byUID[hit.uid] = added
	}
	n.bytes += hit.bytes()
	for (n.mostHits > 0 && n.len() > n.mostHits) || (n.bytes > n.mostBytes && n.len() > 1) {
		n.drop(n.day.Front())
		n.isCut = true
	}
}

func (n *newestHits) drop(e *list.Element) {
	hit := n.day.Remove(e).(historyHit)
	n.bytes -= hit.bytes()
	delete(n.byUID, hit.uid)
}

// endDay goes on with the day before.
func (n *newestHits) endDay() {
	hits := make([]historyHit, 0, n.len())
	for e := n.day.Front(); e != nil; e = e.Next() {
		hit := e.Value.(historyHit)
		hits = append(hits, hit)
		if n.isLatest {
			n.seen[hit.uid] = true
		}
	}
	n.newer = append(hits, n.newer...)
	n.day.Init()
	clear(n.byUID)
}

// Query returns stored events in the order they arrived, or the newest event of each object, up to the limit and to the memory for one search.
func (h *History) Query(q historyQuery) (historyHits, error) {
	h.flush()
	found := &newestHits{isLatest: q.Latest, mostHits: q.Limit, mostBytes: memory.SearchBytes(), seen: map[string]bool{}, day: list.New(), byUID: map[string]*list.Element{}}
	wanted := len(q.wanted())
	for _, name := range slices.Backward(h.days(q.Start, q.End)) {
		err := h.readDay(name, q, func() int64 { return found.bytes }, func(e *cot.Event, xml string) {
			found.add(historyHit{e.UID, xml, e.Time})
		})
		if err != nil {
			return historyHits{}, err
		}
		found.endDay()
		if found.isFull() || (q.Latest && wanted > 0 && len(found.newer) == wanted) {
			break
		}
	}
	if found.isCut && (q.Limit == 0 || found.len() < q.Limit) {
		h.log.Warn("a history search left out older events because all of them take too much memory; search a shorter time", "events", found.len())
	}
	if q.Latest {
		slices.SortStableFunc(found.newer, func(a, b historyHit) int { return a.time.Compare(b.time) })
	}
	return historyHits{hits: found.newer, bytes: found.bytes, memory: q.Memory}, nil
}

// Each passes on every stored event that answers the query, oldest first, without keeping any.
func (h *History) Each(q historyQuery, visit func(*cot.Event)) error {
	h.flush()
	for _, name := range h.days(q.Start, q.End) {
		err := h.readDay(name, q, func() int64 { return 0 }, func(e *cot.Event, _ string) { visit(e) })
		if err != nil {
			return err
		}
	}
	return nil
}

// readDay passes on the events of one history file that answer the query, beside what the search has kept so far.
func (h *History) readDay(name string, q historyQuery, kept func() int64, visit func(*cot.Event, string)) error {
	f, err := os.Open(filepath.Join(h.dir, name))
	if errors.Is(err, os.ErrNotExist) {
		// Old days are deleted while the server runs.
		return nil
	}
	if err != nil {
		h.log.Warn("a history file could not be opened, so results from that day are missing", "file", name, "err", err)
		return nil
	}
	defer f.Close()
	wanted := q.wanted()
	lines := &lineReader{r: bufio.NewReaderSize(f, historyReadBytes), hold: func(bytes int64) error { return q.Memory.find(kept() + bytes) }}
	for {
		line, err := lines.next()
		switch {
		case errors.Is(err, io.EOF):
			return nil
		case errors.Is(err, errLineTooLong):
			h.log.Warn("a stored event was left out because it is too large", "file", name)
			continue
		case errors.Is(err, memory.ErrShort):
			return err
		case err != nil:
			h.log.Warn("a history file could not be read to the end, so results from that day may be missing", "file", name, "err", err)
			return nil
		}
		if len(wanted) > 0 && !wanted[storedUID(line)] {
			continue
		}
		e, xml, err := q.match(line, lines.hold)
		if err != nil {
			return err
		}
		if e != nil {
			visit(e, xml)
		}
	}
}

// lineReader reads the lines of a file and holds memory for long ones.
type lineReader struct {
	r    *bufio.Reader
	hold func(int64) error
	long []byte
}

// next returns the next line, which stays valid until the call after it.
func (l *lineReader) next() ([]byte, error) {
	l.long = nil
	for {
		part, err := l.r.ReadSlice('\n')
		if err == nil && l.long == nil {
			return part, l.hold(0)
		}
		if len(l.long)+len(part) > maxHistoryLineBytes {
			return nil, l.skip(err)
		}
		if held := l.hold(int64(len(l.long)+len(part)) * lineCopies); held != nil {
			return nil, held
		}
		l.long = append(l.long, part...)
		switch {
		case errors.Is(err, bufio.ErrBufferFull):
			continue
		case errors.Is(err, io.EOF) && len(l.long) > 0:
			return l.long, nil
		}
		return l.long, err
	}
}

// skip goes on to the next line, where the last read ended with this error.
func (l *lineReader) skip(err error) error {
	l.long = nil
	for errors.Is(err, bufio.ErrBufferFull) {
		_, err = l.r.ReadSlice('\n')
	}
	return errLineTooLong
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

// match returns the event of a stored line and its text, or nothing when the line does not answer the query.
func (q historyQuery) match(line []byte, hold func(int64) error) (*cot.Event, string, error) {
	var hl historyLine
	if json.Unmarshal(line, &hl) != nil || !strings.HasPrefix(hl.Y, q.Type) {
		return nil, "", nil
	}
	t, _ := cot.ParseTime(hl.T)
	if (!q.Start.IsZero() && t.Before(q.Start)) || (!q.End.IsZero() && t.After(q.End)) {
		return nil, "", nil
	}
	if err := hold(int64(len(line))*lineCopies + documentCost(hl.X)); err != nil {
		return nil, "", err
	}
	e, err := cot.Parse([]byte(hl.X))
	if err != nil {
		return nil, "", nil
	}
	direct := hl.D || slices.ContainsFunc(e.Dests(), toPerson)
	if q.Can != nil && !q.Can(historyAudience{groups: hl.G, everyone: hl.A, direct: direct, readers: hl.R}) {
		return nil, "", nil
	}
	if q.Want != nil && !q.Want(e) {
		return nil, "", nil
	}
	return e, hl.X, nil
}
