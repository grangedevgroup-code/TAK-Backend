package server

import (
	"container/list"
	"slices"
	"time"
)

// shareFreed is the part of a full store that is freed at once, so that not every new event has to look for room.
const shareFreed = 10

// newestEvents holds the newest message of every uid, where whoever uses the most room loses the oldest ones when it runs short.
// Groups that share nothing have a message of their own for the same uid.
type newestEvents struct {
	mostEvents int
	mostBytes  func() int64
	// changed starts with the message that changed longest ago.
	changed *list.List
	byUID   map[string][]*list.Element
	bytes   int64
}

func newNewestEvents(mostEvents int, mostBytes func() int64) *newestEvents {
	return &newestEvents{mostEvents: mostEvents, mostBytes: mostBytes, changed: list.New(), byUID: map[string][]*list.Element{}}
}

// newest returns the last message of a uid that matches, or nil.
func (n *newestEvents) newest(uid string, matches func(*Message) bool) *Message {
	for _, e := range slices.Backward(n.byUID[uid]) {
		if m := e.Value.(*Message); matches(m) {
			return m
		}
	}
	return nil
}

// remove takes out the messages of a uid that match and returns them.
func (n *newestEvents) remove(uid string, matches func(*Message) bool) []*Message {
	var removed []*Message
	left := slices.DeleteFunc(n.byUID[uid], func(e *list.Element) bool {
		m := e.Value.(*Message)
		if !matches(m) {
			return false
		}
		n.changed.Remove(e)
		n.bytes -= m.MemorySize().Bytes
		removed = append(removed, m)
		return true
	})
	if len(left) == 0 {
		delete(n.byUID, uid)
	} else {
		n.byUID[uid] = left
	}
	return removed
}

func (n *newestEvents) removeOne(m *Message) {
	n.remove(m.Event.UID, func(kept *Message) bool { return kept == m })
}

func (n *newestEvents) len() int { return n.changed.Len() }

// all returns every message, the one that changed longest ago first.
func (n *newestEvents) all() []*Message {
	out := make([]*Message, 0, n.len())
	for e := n.changed.Front(); e != nil; e = e.Next() {
		out = append(out, e.Value.(*Message))
	}
	return out
}

// put keeps a message in place of those it replaces, and returns the others that had to go for it.
func (n *newestEvents) put(m *Message) []*Message {
	uid := m.Event.UID
	n.remove(uid, m.replaces)
	n.byUID[uid] = append(n.byUID[uid], n.changed.PushBack(m))
	n.bytes += m.MemorySize().Bytes
	dropped := n.makeRoom(func(*Message) int64 { return 1 }, int64(n.len()), int64(n.mostEvents))
	return append(dropped, n.makeRoom(func(m *Message) int64 { return m.MemorySize().Bytes }, n.bytes, n.mostBytes())...)
}

// makeRoom drops the oldest messages of the greatest senders when all together weigh more than allowed.
func (n *newestEvents) makeRoom(weight func(*Message) int64, sum, most int64) []*Message {
	if sum <= most {
		return nil
	}
	var dropped []*Message
	bySender := map[*Client]int64{}
	for _, m := range n.all() {
		bySender[m.Source] += weight(m)
	}
	for wanted := most - most/shareFreed; sum > wanted; {
		var greatest *Client
		for sender, weighs := range bySender {
			if weighs > bySender[greatest] {
				greatest = sender
			}
		}
		// The greatest one loses half at a time, so that several great ones share the loss.
		before := bySender[greatest]
		rest := max(before/2, before-(sum-wanted))
		for _, m := range n.all() {
			if bySender[greatest] <= rest {
				break
			}
			if m.Source == greatest {
				n.removeOne(m)
				dropped = append(dropped, m)
				bySender[greatest] -= weight(m)
			}
		}
		sum -= before - bySender[greatest]
	}
	return dropped
}

// removeStale drops the messages whose time is over.
func (n *newestEvents) removeStale(now time.Time) {
	for _, m := range n.all() {
		if m.Event.IsStale(now) {
			n.removeOne(m)
		}
	}
}

// isFull reports whether another message may push out others.
func (n *newestEvents) isFull() bool { return n.len() >= n.mostEvents || n.bytes >= n.mostBytes() }
