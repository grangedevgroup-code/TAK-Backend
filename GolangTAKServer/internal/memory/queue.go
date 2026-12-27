package memory

import (
	"sync"
	"sync/atomic"
	"time"
)

const (
	// shareOfFree lets every receiver fill half of what is still free, so a few that stopped reading leave room for the others.
	shareOfFree = 2
	// shareForLarge gives large items less, so that small ones still fit behind them.
	shareForLarge = 3
	largeBytes    = 64 << 10
	// alwaysBytes is how much a receiver may always have waiting in small items, so one that keeps up gets them even when memory is short.
	alwaysBytes = 64 << 10
	// recheckEvery is how often a waiting sender looks whether other receivers have made room.
	recheckEvery = 200 * time.Millisecond
)

// Pool is memory that several receivers share.
type Pool struct {
	most atomic.Int64
	used atomic.Int64
}

// Used is how many bytes wait for all receivers now.
func (p *Pool) Used() int64 { return p.used.Load() }

// Take uses this many bytes more for somebody who has this many already, or returns false when that leaves too little for others.
func (p *Pool) Take(own, more int64) bool {
	if own+more > (p.most.Load()-p.used.Load())/shareOfFree {
		return false
	}
	p.used.Add(more)
	return true
}

// Give gives bytes back that Take allowed.
func (p *Pool) Give(bytes int64) { p.used.Add(-bytes) }

// Size is about how much memory an item takes, which counts once however many receivers it waits for.
type Size struct {
	Bytes     int64
	receivers atomic.Int32
}

func (s *Size) ifSmall() int64 {
	if s.Bytes > largeBytes {
		return 0
	}
	return s.Bytes
}

// Item is something that can wait for several receivers at once.
type Item interface {
	comparable
	MemorySize() *Size
}

// Queue is what waits for one receiver, limited so that receivers who do not read cannot use up the memory.
type Queue[T Item] struct {
	pool     *Pool
	most     int
	ready    chan struct{}
	mu       sync.Mutex
	items    []T
	own      int64
	ownSmall int64
	taken    T
	isClosed bool
}

// NewQueue makes a queue for at most this many items.
func NewQueue[T Item](pool *Pool, most int) *Queue[T] {
	return &Queue[T]{pool: pool, most: most, ready: make(chan struct{}, 1)}
}

// Ready receives a value whenever Next has something to do.
func (q *Queue[T]) Ready() <-chan struct{} { return q.ready }

// Offer adds an item, or returns false when too much is waiting already.
func (q *Queue[T]) Offer(item T) bool {
	size := item.MemorySize()
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.isClosed || len(q.items) >= q.most || !q.hasRoom(size) {
		return false
	}
	q.own += size.Bytes
	q.ownSmall += size.ifSmall()
	if size.receivers.Add(1) == 1 {
		q.pool.used.Add(size.Bytes)
	}
	q.items = append(q.items, item)
	q.wake()
	return true
}

// OfferWithin adds an item as soon as there is room, or returns false when that takes too long.
func (q *Queue[T]) OfferWithin(item T, limit time.Duration) bool {
	if q.Offer(item) {
		return true
	}
	timeout := time.NewTimer(limit)
	defer timeout.Stop()
	recheck := time.NewTicker(recheckEvery)
	defer recheck.Stop()
	for !q.closed() {
		select {
		case <-timeout.C:
			return false
		case <-recheck.C:
			if q.Offer(item) {
				return true
			}
		}
	}
	return false
}

func (q *Queue[T]) closed() bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.isClosed
}

func (q *Queue[T]) wake() {
	select {
	case q.ready <- struct{}{}:
	default:
	}
}

// hasRoom measures small items only against other small ones, and lets a receiver with nothing waiting have an item that is larger than its share.
func (q *Queue[T]) hasRoom(size *Size) bool {
	free := q.pool.most.Load() - q.pool.used.Load()
	if size.Bytes <= largeBytes {
		return q.ownSmall+size.Bytes <= max(alwaysBytes, free/shareOfFree)
	}
	isOnlyOne := q.own == 0 && (size.receivers.Load() > 0 || size.Bytes <= free)
	return isOnlyOne || q.own+size.Bytes <= free/shareForLarge
}

// Next takes the next item, or reports that none is waiting, and lets go of the one before it, which has been written by now.
func (q *Queue[T]) Next() (T, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	var none T
	q.release(q.taken)
	q.taken = none
	if len(q.items) == 0 {
		q.items = nil
		return none, false
	}
	item := q.items[0]
	q.items[0] = none
	q.items = q.items[1:]
	q.taken = item
	q.wake()
	return item, true
}

// Len is how many items wait.
func (q *Queue[T]) Len() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return len(q.items)
}

// Close lets go of everything that waits and takes nothing more.
func (q *Queue[T]) Close() {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.isClosed {
		return
	}
	q.isClosed = true
	var none T
	q.release(q.taken)
	q.taken = none
	for _, item := range q.items {
		q.release(item)
	}
	q.items = nil
}

func (q *Queue[T]) release(item T) {
	var none T
	if item == none {
		return
	}
	size := item.MemorySize()
	q.own -= size.Bytes
	q.ownSmall -= size.ifSmall()
	if size.receivers.Add(-1) == 0 {
		q.pool.used.Add(-size.Bytes)
	}
}

// Packet is bytes on their way to one or several receivers.
type Packet struct {
	Data []byte
	size Size
}

// NewPacket wraps bytes that are ready to be sent.
func NewPacket(data []byte) *Packet {
	return &Packet{Data: data, size: Size{Bytes: int64(len(data))}}
}

// MemorySize is the length of the data.
func (p *Packet) MemorySize() *Size { return &p.size }
