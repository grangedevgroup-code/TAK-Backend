package mqtt

import (
	"bufio"
	"errors"
	"io"
	"log/slog"
	"maps"
	"net"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/guard"
	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/memory"
	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/safe"
	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/slowlink"
)

const (
	acceptRetryPause = 50 * time.Millisecond
	writeTimeout     = 20 * time.Second
	// answerTimeout is how long a client may take to read the answers that wait for it.
	answerTimeout    = 5 * time.Second
	connectTimeout   = 20 * time.Second
	sessionQueue     = 512
	maxSubscriptions = 256
)

type Message struct {
	Topic   string
	Payload []byte
	Client  string
}

type Broker struct {
	// Auth reports whether a client may connect, with a check whether its sign-in still counts later or nil when it always does.
	Auth      func(clientID, username, password string, remote net.Addr) (holds func() bool, ok bool)
	OnPublish func(m Message)
	Log       *slog.Logger
	MaxPacket int

	mu       sync.RWMutex
	sessions map[*session]struct{}
	closed   atomic.Bool
	wg       sync.WaitGroup
}

type session struct {
	b    *Broker
	conn net.Conn
	id   string
	user string
	// holds reports whether the sign-in still counts, or is nil when it always does.
	holds func() bool
	mu    sync.Mutex
	subs  []string
	out   *memory.Queue[*memory.Packet]
	done  chan struct{}
	once  sync.Once
}

func (b *Broker) logger() *slog.Logger {
	if b.Log != nil {
		return b.Log
	}
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func (b *Broker) Serve(ln net.Listener) error {
	b.mu.Lock()
	if b.sessions == nil {
		b.sessions = map[*session]struct{}{}
	}
	b.mu.Unlock()
	for {
		c, err := ln.Accept()
		if err != nil {
			if b.closed.Load() || errors.Is(err, net.ErrClosed) {
				return nil
			}
			b.logger().Warn("an MQTT connection could not be accepted", "err", err)
			time.Sleep(acceptRetryPause)
			continue
		}
		b.wg.Add(1)
		go func() {
			defer b.wg.Done()
			defer safe.Recover(b.Log, "MQTT connection", c)
			b.handle(c)
		}()
	}
}

func (b *Broker) Close() {
	b.closed.Store(true)
	b.mu.RLock()
	for s := range b.sessions {
		s.close()
	}
	b.mu.RUnlock()
	b.wg.Wait()
}

func (s *session) ended() bool { return s.holds != nil && !s.holds() }

// EndRefused closes the connections of everybody whose sign-in no longer counts.
func (b *Broker) EndRefused() {
	b.mu.RLock()
	open := slices.Collect(maps.Keys(b.sessions))
	b.mu.RUnlock()
	for _, s := range open {
		if s.ended() {
			s.close()
		}
	}
}

func (b *Broker) Clients() int {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return len(b.sessions)
}

func (b *Broker) Publish(topic string, payload []byte) {
	b.deliver(Message{Topic: topic, Payload: payload}, nil)
}

func (b *Broker) deliver(m Message, from *session) {
	pkt := memory.NewPacket(publishPacket(m.Topic, m.Payload, 0, 0, false))
	b.mu.RLock()
	defer b.mu.RUnlock()
	for s := range b.sessions {
		if s == from {
			continue
		}
		if !s.subscribed(m.Topic) {
			continue
		}
		s.out.Offer(pkt)
	}
}

func (s *session) subscribed(topic string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, f := range s.subs {
		if Match(f, topic) {
			return true
		}
	}
	return false
}

// subscribe adds a topic filter and returns the code that answers the request.
func (s *session) subscribe(filter string) byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	if slices.Contains(s.subs, filter) {
		return 0
	}
	if !validFilter(filter) || len(s.subs) >= maxSubscriptions {
		return subscriptionRefused
	}
	s.subs = append(s.subs, filter)
	return 0
}

func (s *session) close() {
	s.once.Do(func() {
		close(s.done)
		s.out.Close()
		s.conn.Close()
	})
}

func (s *session) writer() {
	for {
		select {
		case <-s.done:
			return
		case <-s.out.Ready():
			p, ok := s.out.Next()
			if !ok {
				continue
			}
			if _, err := (slowlink.Writer{Conn: s.conn, Silence: writeTimeout}).Write(p.Data); err != nil {
				s.close()
				return
			}
		}
	}
}

func (s *session) send(p []byte) {
	if !s.out.OfferWithin(memory.NewPacket(p), answerTimeout) {
		s.close()
	}
}

func (b *Broker) handle(c net.Conn) {
	limit := b.MaxPacket
	if limit <= 0 {
		limit = 1 << 20
	}
	r := bufio.NewReader(c)
	held := memory.Reading.Hold(true, func() { c.Close() })
	defer held.Close()
	c.SetReadDeadline(time.Now().Add(connectTimeout))
	p, err := readPacket(r, limit, held)
	if err != nil || p.kind != typeConnect {
		c.Close()
		return
	}
	payload := &reader{b: p.body}
	proto := payload.string()
	level := payload.byte()
	flags := payload.byte()
	keepAlive := payload.uint16()
	clientID := payload.string()
	if flags&0x04 != 0 {
		payload.string()
		payload.bytes()
	}
	var user, pass string
	if flags&0x80 != 0 {
		user = payload.string()
	}
	if flags&0x40 != 0 {
		pass = string(payload.bytes())
	}
	if payload.err != nil || (proto != "MQTT" && proto != "MQIsdp") {
		c.Close()
		return
	}
	if level != 3 && level != 4 {
		c.Write(encode(typeConnack, 0, []byte{0, 1}))
		c.Close()
		return
	}
	var holds func() bool
	ok := true
	if b.Auth != nil {
		holds, ok = b.Auth(clientID, user, pass, c.RemoteAddr())
	}
	if !ok {
		c.Write(encode(typeConnack, 0, []byte{0, 5}))
		b.logger().Warn("mqtt client refused", "client", clientID, "user", user, "remote", c.RemoteAddr())
		c.Close()
		return
	}
	held.SignedIn()
	guard.SignedIn(c)
	s := &session{
		b:     b,
		conn:  c,
		id:    clientID,
		user:  user,
		holds: holds,
		out:   memory.NewQueue[*memory.Packet](memory.Waiting, sessionQueue),
		done:  make(chan struct{}),
	}
	b.mu.Lock()
	if b.sessions == nil {
		b.sessions = map[*session]struct{}{}
	}
	b.sessions[s] = struct{}{}
	b.mu.Unlock()
	defer func() {
		b.mu.Lock()
		delete(b.sessions, s)
		b.mu.Unlock()
		s.close()
	}()
	// The account may have changed after the sign-in and before this session was listed.
	if s.ended() {
		return
	}
	go s.writer()
	s.send(encode(typeConnack, 0, []byte{0, 0}))
	b.logger().Info("mqtt client connected", "client", clientID, "user", user, "remote", c.RemoteAddr())
	idle := time.Duration(keepAlive) * time.Second * 3 / 2
	if keepAlive == 0 {
		idle = 30 * time.Minute
	}
	for {
		c.SetReadDeadline(time.Now().Add(idle))
		p, err := readPacket(r, limit, held)
		if err != nil {
			if !errors.Is(err, io.EOF) && !errors.Is(err, net.ErrClosed) {
				b.logger().Debug("mqtt client dropped", "client", clientID, "err", err)
			}
			return
		}
		switch p.kind {
		case typePublish:
			qos := (p.flags >> 1) & 3
			rd := &reader{b: p.body}
			topic := rd.string()
			var id uint16
			if qos > 0 {
				id = rd.uint16()
			}
			if rd.err != nil || qos > 2 || !validTopic(topic) {
				return
			}
			payload := append([]byte(nil), rd.b...)
			if qos == 1 {
				s.send(encode(typePuback, 0, u16(id)))
			} else if qos == 2 {
				s.send(encode(typePubrec, 0, u16(id)))
			}
			m := Message{Topic: topic, Payload: payload, Client: clientID}
			b.deliver(m, s)
			if b.OnPublish != nil {
				b.OnPublish(m)
			}
		case typePubrel:
			rd := &reader{b: p.body}
			id := rd.uint16()
			s.send(encode(typePubcomp, 0, u16(id)))
		case typeSubscribe:
			rd := &reader{b: p.body}
			id := rd.uint16()
			var codes []byte
			var added []string
			for len(rd.b) > 0 && rd.err == nil {
				f := rd.string()
				rd.byte()
				if rd.err != nil {
					break
				}
				code := s.subscribe(f)
				if code != subscriptionRefused {
					added = append(added, f)
				}
				codes = append(codes, code)
			}
			if rd.err != nil || len(codes) == 0 {
				return
			}
			s.send(encode(typeSuback, 0, u16(id), codes))
			if len(added) > 0 {
				b.logger().Debug("mqtt subscribe", "client", clientID, "topics", strings.Join(added, " "))
			}
		case typeUnsubscribe:
			rd := &reader{b: p.body}
			id := rd.uint16()
			var gone []string
			for len(rd.b) > 0 && rd.err == nil {
				gone = append(gone, rd.string())
			}
			s.mu.Lock()
			keep := s.subs[:0]
			for _, x := range s.subs {
				drop := false
				for _, g := range gone {
					if g == x {
						drop = true
					}
				}
				if !drop {
					keep = append(keep, x)
				}
			}
			s.subs = keep
			s.mu.Unlock()
			s.send(encode(typeUnsuback, 0, u16(id)))
		case typePingreq:
			s.send(encode(typePingresp, 0))
		case typeDisconnect:
			return
		case typePuback, typePubrec, typePubcomp:
		default:
			return
		}
	}
}
