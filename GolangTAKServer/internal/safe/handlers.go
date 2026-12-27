package safe

import (
	"log/slog"
	"net"
	"sync"
)

// Handlers serves the connections of a listener and ends all of them when it stops, also those that arrive at that moment.
type Handlers struct {
	mu        sync.Mutex
	open      map[net.Conn]struct{}
	isStopped bool
	running   sync.WaitGroup
}

// Go serves a connection in the background and closes it afterwards, or closes it at once after a stop.
func (h *Handlers) Go(log *slog.Logger, what string, c net.Conn, serve func()) {
	if !h.add(c) {
		c.Close()
		return
	}
	go func() {
		defer h.remove(c)
		defer c.Close()
		defer Recover(log, what, c)
		serve()
	}()
}

// Count is how many connections are being served.
func (h *Handlers) Count() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.open)
}

// Stop closes every connection and waits until nothing serves them anymore.
func (h *Handlers) Stop() {
	h.mu.Lock()
	h.isStopped = true
	for c := range h.open {
		// Closing can wait for a client that takes nothing more, so each one is closed on its own.
		go c.Close()
	}
	h.mu.Unlock()
	h.running.Wait()
}

func (h *Handlers) add(c net.Conn) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.isStopped {
		return false
	}
	if h.open == nil {
		h.open = map[net.Conn]struct{}{}
	}
	h.open[c] = struct{}{}
	h.running.Add(1)
	return true
}

func (h *Handlers) remove(c net.Conn) {
	h.mu.Lock()
	delete(h.open, c)
	h.mu.Unlock()
	h.running.Done()
}
