// Package guard limits how many connections are open at once, so that nobody can fill the server with connections that do nothing.
package guard

import (
	"cmp"
	"errors"
	"log/slog"
	"net"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/memory"
)

const (
	// replacedAfter is how long a client without a sign-in may say nothing before it makes room for a new one when the server is full.
	replacedAfter = 5 * time.Second
	// strangersShare is the part of the places that clients without a sign-in may take, as a divisor.
	strangersShare = 2
	warningGap     = 10 * time.Second
	// Most file descriptors kept free for files and outgoing connections, and the part of a small limit, as a divisor.
	reservedDescriptors     = 1024
	reservedDescriptorShare = 4
)

// buffers is how much the system keeps for a client that sends faster than the server reads, and for one that reads slowly, where zero leaves it to the system.
type buffers struct{ unread, unsent int }

// Before the sign-in a connection gets little, because there can be many, and afterwards enough to use a fast network fully.
var (
	strangerStream = buffers{unread: 64 << 10, unsent: 64 << 10}
	signedInStream = buffers{unread: 256 << 10, unsent: 64 << 10}
	strangerWeb    = buffers{unsent: 64 << 10}
	signedInWeb    = buffers{unsent: 256 << 10}
)

// Connections counts the open connections of all listeners.
type Connections struct {
	log           *slog.Logger
	most          int
	replacedAfter time.Duration

	mu        sync.Mutex
	open      int
	strangers map[*conn]struct{}
	// silent holds strangers that said nothing for a while when they were last looked at, the most silent one first.
	silent []*conn
	// nextLook is before which no stranger can have been silent for long enough.
	nextLook    time.Time
	refused     int
	lastWarning time.Time
}

// New admits as many connections as the memory and the limit of open files allow.
func New(log *slog.Logger) *Connections { return newConnections(log, Most()) }

func newConnections(log *slog.Logger, most int) *Connections {
	return &Connections{log: log, most: most, replacedAfter: replacedAfter, strangers: map[*conn]struct{}{}}
}

// Most is how many connections may be open at once.
func Most() int { return mostFor(memory.MostConnections(), openFileLimit()) }

// mostFor is the smaller of what fits in memory and in the limit of open files, which is zero when there is none.
func mostFor(byMemory int, openFiles uint64) int {
	if openFiles == 0 || openFiles > uint64(byMemory)+reservedDescriptors {
		return max(1, byMemory)
	}
	files := int(openFiles)
	return max(1, min(byMemory, files-min(reservedDescriptors, files/reservedDescriptorShare)))
}

// Listener passes on the connections that there is room for and closes the others.
func (c *Connections) Listener(ln *net.TCPListener) net.Listener {
	return &listener{TCPListener: ln, all: c}
}

// StreamListener does the same for clients that send messages, which need no large buffers like file uploads do.
func (c *Connections) StreamListener(ln *net.TCPListener) net.Listener {
	return &listener{TCPListener: ln, all: c, isForStreams: true}
}

type listener struct {
	*net.TCPListener
	all          *Connections
	isForStreams bool
}

func (l *listener) Accept() (net.Conn, error) {
	for {
		accepted, err := l.AcceptTCP()
		if err != nil {
			return nil, err
		}
		one := &conn{TCPConn: accepted, all: l.all, isForStreams: l.isForStreams}
		one.arriving.held = memory.Reading.Hold(true, func() { accepted.Close() })
		if l.all.admit(one) {
			one.limit(strangerWeb, strangerStream)
			return one, nil
		}
		accepted.Close()
	}
}

// conn is a connection that is counted until it is closed.
type conn struct {
	*net.TCPConn
	all          *Connections
	isForStreams bool
	// heard is when the client said something last, in nanoseconds.
	heard    atomic.Int64
	arriving arriving
	isDone   bool
}

// limit sets the buffers for this kind of connection.
func (c *conn) limit(web, stream buffers) {
	to := web
	if c.isForStreams {
		to = stream
	}
	err := limitUnsent(c.TCPConn, to.unsent)
	if to.unread > 0 {
		err = errors.Join(err, c.SetReadBuffer(to.unread))
	}
	if err != nil {
		c.all.log.Debug("a connection keeps the buffer sizes it had", "remote", c.RemoteAddr().String(), "err", err)
	}
}

func (c *conn) Read(p []byte) (int, error) {
	n, err := c.TCPConn.Read(p)
	if n > 0 {
		c.heard.Store(time.Now().UnixNano())
		if err := c.arriving.add(n); err != nil {
			return 0, err
		}
	}
	return n, err
}

func (c *conn) Close() error {
	c.all.release(c)
	c.arriving.held.Close()
	return c.TCPConn.Close()
}

// SignedIn keeps a connection whose client has proven who it is, also when the server is full, or tells one that counts its own memory.
func SignedIn(of net.Conn) {
	if own, ok := of.(interface{ SignedIn() }); ok {
		own.SignedIn()
		return
	}
	c := find(of)
	if c == nil {
		return
	}
	c.all.mu.Lock()
	_, wasStranger := c.all.strangers[c]
	delete(c.all.strangers, c)
	c.all.mu.Unlock()
	if wasStranger {
		c.arriving.held.SignedIn()
		c.limit(signedInWeb, signedInStream)
	}
}

// find returns the counted connection inside another one, or nil when there is none.
func find(of net.Conn) *conn {
	for of != nil {
		if c, ok := of.(*conn); ok {
			return c
		}
		outer, ok := of.(interface{ NetConn() net.Conn })
		if !ok {
			return nil
		}
		of = outer.NetConn()
	}
	return nil
}

// admit counts a new connection, or returns false when there is no room for it.
func (c *Connections) admit(one *conn) bool {
	now := time.Now()
	one.heard.Store(now.UnixNano())
	c.mu.Lock()
	defer c.mu.Unlock()
	isFull := c.open >= c.most || len(c.strangers) >= max(1, c.most/strangersShare)
	if isFull && !c.replaceSilent(now) {
		c.refused++
		if now.Sub(c.lastWarning) >= warningGap {
			c.lastWarning = now
			c.log.Warn("a connection was refused because the server has as many as its memory and open file limit allow",
				"open", c.open, "without_sign_in", len(c.strangers), "most", c.most, "refused_so_far", c.refused)
		}
		return false
	}
	c.open++
	c.strangers[one] = struct{}{}
	return true
}

// replaceSilent closes the stranger that has been silent the longest, or returns false when all of them said something lately.
func (c *Connections) replaceSilent(now time.Time) bool {
	limit := now.Add(-c.replacedAfter).UnixNano()
	if len(c.silent) == 0 && !now.Before(c.nextLook) {
		c.lookForSilent(now, limit)
	}
	for len(c.silent) > 0 {
		one := c.silent[0]
		c.silent = c.silent[1:]
		if _, isStranger := c.strangers[one]; isStranger && one.heard.Load() <= limit {
			c.forget(one)
			// Closing can wait for the client, so it goes on without the others.
			go one.TCPConn.Close()
			return true
		}
	}
	return false
}

func (c *Connections) lookForSilent(now time.Time, limit int64) {
	oldest := now.UnixNano()
	for one := range c.strangers {
		heard := one.heard.Load()
		oldest = min(oldest, heard)
		if heard <= limit {
			c.silent = append(c.silent, one)
		}
	}
	slices.SortFunc(c.silent, func(a, b *conn) int { return cmp.Compare(a.heard.Load(), b.heard.Load()) })
	if len(c.silent) == 0 {
		c.nextLook = time.Unix(0, oldest).Add(c.replacedAfter)
	}
}

func (c *Connections) release(one *conn) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.forget(one)
}

func (c *Connections) forget(one *conn) {
	if !one.isDone {
		one.isDone = true
		c.open--
		delete(c.strangers, one)
	}
}
