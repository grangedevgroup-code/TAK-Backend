package memory

import (
	"container/list"
	"errors"
	"io"
	"sync"
	"sync/atomic"
	"time"
)

const (
	// SmallBytes is what every message may use without asking.
	SmallBytes    = 16 << 10
	heldStepBytes = 32 << 10
	// copiesOfOne is how often a message is in memory while it is handled, as read, as parsed and as written for others.
	copiesOfOne = 5
	// alwaysAllowed is how long nobody is cut off for a message that is slow to arrive.
	alwaysAllowed = 30 * time.Second
	longestWait   = 10 * time.Second
)

var (
	// ErrShort means that there was no memory for a message or request in time.
	ErrShort  = errors.New("the server has no memory left for this; try again later or give the server more memory")
	errClosed = errors.New("the connection has ended")
)

// Budget is memory that all connections share, where whoever holds a part for too long is cut off when others wait.
type Budget struct {
	mu            sync.Mutex
	most          int64
	used          int64
	alwaysAllowed time.Duration
	longestWait   time.Duration
	// usedByStrangers is held by clients without a sign-in, who together get at most half of the memory.
	usedByStrangers int64
	// holders starts with whoever has held memory the longest.
	holders *list.List
	// freed is closed and replaced whenever memory is given back.
	freed chan struct{}
}

func newBudget() *Budget {
	return &Budget{alwaysAllowed: alwaysAllowed, longestWait: longestWait, holders: list.New(), freed: make(chan struct{})}
}

func (b *Budget) setMost(bytes int64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.most = bytes
}

// Used is how many bytes all connections hold now.
func (b *Budget) Used() int64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.used
}

// Holding is what one connection or request holds, which has to be closed at its end.
type Holding struct {
	b          *Budget
	cutOff     func()
	bytes      atomic.Int64
	since      time.Time
	place      *list.Element
	isClosed   bool
	isStranger bool
}

// Hold starts a holding for a connection or request, where cutOff ends it when it takes too long while others wait.
func (b *Budget) Hold(isStranger bool, cutOff func()) *Holding {
	return &Holding{b: b, isStranger: isStranger, cutOff: cutOff}
}

// SignedIn lets the client use all of the memory from now on.
func (h *Holding) SignedIn() {
	if h == nil {
		return
	}
	h.b.mu.Lock()
	defer h.b.mu.Unlock()
	if h.isStranger {
		h.b.usedByStrangers -= h.bytes.Load()
		h.isStranger = false
		h.b.announce()
	}
}

// Resize holds this many bytes from now on, or fails when others do not free enough in time.
func (h *Holding) Resize(bytes int64) error {
	if h == nil || bytes == h.bytes.Load() {
		return nil
	}
	h.b.mu.Lock()
	defer h.b.mu.Unlock()
	if !h.isClosed && !h.fits(bytes) && !h.waitForRoom(bytes) {
		return ErrShort
	}
	if h.isClosed {
		return errClosed
	}
	h.change(bytes)
	return nil
}

// TryHold holds memory for what is kept now, of which a small amount needs none, or returns false at once when there is no room for it.
func (h *Holding) TryHold(kept int64) bool {
	if kept <= SmallBytes {
		h.Empty()
		return true
	}
	bytes := wholeSteps(kept)
	if h == nil || bytes == h.bytes.Load() {
		return true
	}
	h.b.mu.Lock()
	defer h.b.mu.Unlock()
	if h.isClosed {
		return false
	}
	if !h.fits(bytes) {
		h.b.cutOffSlowest(h)
		return false
	}
	h.change(bytes)
	return true
}

// waitForRoom gives up the lock of the budget until enough is free, and reports whether that took too long.
func (h *Holding) waitForRoom(bytes int64) bool {
	b := h.b
	if bytes > b.most {
		return false
	}
	timeout := time.NewTimer(b.longestWait)
	defer timeout.Stop()
	for isLate := false; !h.isClosed && !h.fits(bytes); {
		if isLate {
			return false
		}
		b.cutOffSlowest(h)
		freed := b.freed
		b.mu.Unlock()
		select {
		case <-freed:
		case <-timeout.C:
			isLate = true
		}
		b.mu.Lock()
	}
	return true
}

// HoldOne holds memory for one message of this size after another, of which small ones need none.
func (h *Holding) HoldOne(size int64) error { return h.HoldParts(size, 0) }

// HoldDocument holds memory for a document and for its parts, which take this much more once it is parsed.
func (h *Holding) HoldDocument(document []byte, partBytes int64) error {
	size := int64(len(document))
	if size+partBytes <= SmallBytes {
		return nil
	}
	return h.Resize(max(h.held(), wholeSteps(size*copiesOfOne+partBytes)))
}

// HoldParts holds memory for a message of this size and for this much else.
func (h *Holding) HoldParts(size, rest int64) error {
	if size+rest <= SmallBytes {
		return h.Resize(0)
	}
	return h.Resize(wholeSteps(size*copiesOfOne + rest))
}

func (h *Holding) held() int64 {
	if h == nil {
		return 0
	}
	return h.bytes.Load()
}

// wholeSteps rounds up, so that something that arrives in many small parts does not ask for each of them.
func wholeSteps(bytes int64) int64 {
	return (bytes + heldStepBytes - 1) / heldStepBytes * heldStepBytes
}

// Read reads this many bytes and holds memory for as much of them as has arrived, together with what is kept of the same message already.
func (h *Holding) Read(r io.Reader, size, kept int) ([]byte, error) {
	data := make([]byte, min(size, SmallBytes))
	if err := h.HoldOne(int64(kept + len(data))); err != nil {
		return nil, err
	}
	for read := 0; ; {
		n, err := io.ReadFull(r, data[read:])
		read += n
		if err == io.EOF && read > 0 {
			err = io.ErrUnexpectedEOF
		}
		if err != nil || read == size {
			return data[:read], err
		}
		next := min(size, 2*read)
		if err := h.HoldOne(int64(kept + next)); err != nil {
			return nil, err
		}
		larger := make([]byte, next)
		copy(larger, data)
		data = larger
	}
}

// Empty gives everything back and lets the client go on.
func (h *Holding) Empty() {
	if h.held() == 0 {
		return
	}
	h.b.mu.Lock()
	defer h.b.mu.Unlock()
	h.change(0)
}

// Close gives everything back.
func (h *Holding) Close() {
	if h == nil {
		return
	}
	h.b.mu.Lock()
	defer h.b.mu.Unlock()
	h.change(0)
	h.isClosed = true
}

// fits reports whether there is room to hold this many bytes, where a single stranger may use more than half when no other one holds anything.
func (h *Holding) fits(bytes int64) bool {
	b := h.b
	held := h.bytes.Load()
	more := bytes - held
	if more <= 0 {
		return true
	}
	isShareFree := !h.isStranger || b.usedByStrangers == held || b.usedByStrangers+more <= b.most/2
	return isShareFree && b.used+more <= b.most
}

func (h *Holding) change(bytes int64) {
	b := h.b
	before := h.bytes.Swap(bytes)
	switch {
	case before == 0 && bytes > 0:
		h.since = time.Now()
		h.place = b.holders.PushBack(h)
	case bytes == 0 && h.place != nil:
		b.holders.Remove(h.place)
		h.place = nil
	}
	more := bytes - before
	b.used += more
	if h.isStranger {
		b.usedByStrangers += more
	}
	if more < 0 {
		b.announce()
	}
}

func (b *Budget) announce() {
	close(b.freed)
	b.freed = make(chan struct{})
}

// cutOffSlowest ends whoever has held memory for too long, first among the strangers.
func (b *Budget) cutOffSlowest(waiting *Holding) {
	slowest := b.slowest(waiting, true)
	if slowest == nil && !waiting.isStranger {
		slowest = b.slowest(waiting, false)
	}
	if slowest == nil {
		return
	}
	b.holders.Remove(slowest.place)
	slowest.place = nil
	if slowest.cutOff != nil {
		go slowest.cutOff()
	}
}

func (b *Budget) slowest(waiting *Holding, isStranger bool) *Holding {
	for e := b.holders.Front(); e != nil; e = e.Next() {
		h := e.Value.(*Holding)
		if h != waiting && h.isStranger == isStranger && time.Since(h.since) >= b.alwaysAllowed {
			return h
		}
	}
	return nil
}
