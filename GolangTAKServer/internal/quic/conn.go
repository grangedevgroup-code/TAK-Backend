package quic

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"os"
	"slices"
	"sort"
	"sync"
	"time"

	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/memory"
)

var (
	ErrClosed      = errors.New("quic: connection closed")
	errStreamLimit = errors.New("quic: stream limit exceeded")
	errFlowControl = errors.New("quic: flow control violated")
	errIdle        = errors.New("quic: idle timeout")
	errHandshake   = errors.New("quic: handshake timeout")
)

const (
	spInitial = iota
	spHandshake
	spApp
)

const (
	recvWindowBytes     = 4 << 20
	connRecvWindowBytes = 16 << 20
	maxSendBufferBytes  = 8 << 20
	initialCwnd         = 10 * maxDatagram
	minCwnd             = 2 * maxDatagram
	handshakeTimeout    = 10 * time.Second
	maxStreamGaps       = 1024
	maxCryptoGaps       = 64
	maxPathResponses    = 256

	// Round trip estimates used before the first sample, and the peer's assumed ack delay.
	initialRTT     = 333 * time.Millisecond
	initialRTTVar  = initialRTT / 2
	maxAckDelay    = 25 * time.Millisecond
	minFrameRoom   = 48
	inboxDatagrams = 256
	// What the peer is told that it may send in one datagram, so larger ones are ignored.
	maxReceivedDatagram = 1452
	// copiesKept is how much more memory than its size waiting data takes at most, while its buffer grows.
	copiesKept = 2
)

type rangeSet []ackRange

func (rs *rangeSet) add(lo, hi uint64) {
	s := *rs
	i := sort.Search(len(s), func(i int) bool { return s[i].hi+1 >= lo })
	j := i
	for j < len(s) && s[j].lo <= hi+1 {
		lo = min(lo, s[j].lo)
		hi = max(hi, s[j].hi)
		j++
	}
	*rs = append(s[:i], append([]ackRange{{lo, hi}}, s[j:]...)...)
}

func (rs rangeSet) contains(v uint64) bool {
	i := sort.Search(len(rs), func(i int) bool { return rs[i].hi >= v })
	return i < len(rs) && rs[i].lo <= v
}

func (rs rangeSet) descending(limit int) []ackRange {
	var out []ackRange
	for i := len(rs) - 1; i >= 0 && len(out) < limit; i-- {
		out = append(out, rs[i])
	}
	return out
}

type cryptoStream struct {
	out     []byte
	sent    uint64
	lost    []ackRange
	inNext  uint64
	inParts map[uint64][]byte
}

func bytesOf(parts map[uint64][]byte) int {
	bytes := 0
	for _, part := range parts {
		bytes += len(part)
	}
	return bytes
}

type sentPacket struct {
	pn           uint64
	time         time.Time
	size         int
	ackEliciting bool
	crypto       []ackRange
	stream       []ackRange
	fin          bool
	hsDone       bool
	maxData      bool
	maxStream    bool
}

type space struct {
	rx, tx       *keys
	nextPN       uint64
	largestRecv  int64
	recvd        rangeSet
	ackNeeded    bool
	sent         map[uint64]*sentPacket
	largestAcked int64
	crypto       cryptoStream
	discarded    bool
	lastAckElic  time.Time
}

func newSpace() *space {
	return &space{
		largestRecv:  -1,
		largestAcked: -1,
		sent:         map[uint64]*sentPacket{},
		crypto:       cryptoStream{inParts: map[uint64][]byte{}},
	}
}

type datagram struct {
	data []byte
	addr net.Addr
}

type Conn struct {
	mu        sync.Mutex
	client    bool
	pc        net.PacketConn
	addr      net.Addr
	tls       *tls.QUICConn
	state     tls.ConnectionState
	spaces    [3]*space
	ourCID    []byte
	peerCID   []byte
	origDCID  []byte
	firstPeer bool
	params    transportParams
	peer      transportParams
	in        chan datagram
	wake      chan struct{}
	done      chan struct{}
	closeOnce sync.Once
	closeErr  error
	closing   bool
	sentClose bool
	idle      time.Duration
	created   time.Time
	lastRecv  time.Time
	lastSend  time.Time
	validated bool
	rxBytes   int
	txBytes   int

	handshakeDone bool
	hsDonePending bool
	pingPending   bool
	established   chan struct{}
	estOnce       sync.Once

	keyPhase bool
	nextRx   *keys

	srtt, rttvar, latestRTT time.Duration
	hasRTT                  bool
	ptoCount                int
	cwnd, inFlight          int
	ssthresh                int
	recoveryStart           time.Time

	rxMaxData     uint64
	rxConsumed    uint64
	rxReceived    uint64
	txMaxData     uint64
	txSentData    uint64
	maxDataUpdate bool
	pathResponse  [][8]byte

	stream   *Stream
	onStream func(*Stream)
	// held is the memory for what a client sent and nobody has read yet.
	held *memory.Holding
}

func randomCID() []byte {
	b := make([]byte, cidLen)
	rand.Read(b)
	return b
}

func newConn(client bool, pc net.PacketConn, addr net.Addr, idle time.Duration) *Conn {
	now := time.Now()
	c := &Conn{
		client:      client,
		pc:          pc,
		addr:        addr,
		in:          make(chan datagram, inboxDatagrams),
		wake:        make(chan struct{}, 1),
		done:        make(chan struct{}),
		idle:        idle,
		established: make(chan struct{}),
		cwnd:        initialCwnd,
		ssthresh:    1 << 30,
		rxMaxData:   connRecvWindowBytes,
		created:     now,
		lastRecv:    now,
	}
	for i := range c.spaces {
		c.spaces[i] = newSpace()
	}
	return c
}

func levelSpace(l tls.QUICEncryptionLevel) int {
	switch l {
	case tls.QUICEncryptionLevelInitial:
		return spInitial
	case tls.QUICEncryptionLevelHandshake:
		return spHandshake
	case tls.QUICEncryptionLevelApplication:
		return spApp
	}
	return -1
}

func spaceLevel(sp int) tls.QUICEncryptionLevel {
	switch sp {
	case spInitial:
		return tls.QUICEncryptionLevelInitial
	case spHandshake:
		return tls.QUICEncryptionLevelHandshake
	}
	return tls.QUICEncryptionLevelApplication
}

func (c *Conn) ourTransportParams() transportParams {
	p := transportParams{
		maxIdleTimeoutMs: uint64(c.idle / time.Millisecond),
		initialMaxData:   connRecvWindowBytes,
		maxStreamDataBL:  recvWindowBytes,
		maxStreamDataBR:  recvWindowBytes,
		maxStreamsBidi:   1,
		activeCIDLimit:   2,
		disableMigration: true,
		maxUDPPayload:    maxReceivedDatagram,
		initialSCID:      c.ourCID,
	}
	if !c.client {
		p.origDCID = c.origDCID
	}
	return p
}

func (c *Conn) startTLS(cfg *tls.Config) error {
	qc := &tls.QUICConfig{TLSConfig: cfg}
	if c.client {
		c.tls = tls.QUICClient(qc)
	} else {
		c.tls = tls.QUICServer(qc)
	}
	c.params = c.ourTransportParams()
	c.tls.SetTransportParameters(c.params.encode())
	if err := c.tls.Start(context.Background()); err != nil {
		return err
	}
	return c.handleTLSEvents()
}

func (c *Conn) handleTLSEvents() error {
	for {
		e := c.tls.NextEvent()
		switch e.Kind {
		case tls.QUICNoEvent:
			return nil
		case tls.QUICSetReadSecret, tls.QUICSetWriteSecret:
			sp := levelSpace(e.Level)
			if sp < 0 {
				continue
			}
			k, err := newKeys(e.Suite, append([]byte(nil), e.Data...))
			if err != nil {
				return err
			}
			if e.Kind == tls.QUICSetReadSecret {
				c.spaces[sp].rx = k
				if sp == spApp {
					c.nextRx, _ = k.next()
				}
			} else {
				c.spaces[sp].tx = k
			}
		case tls.QUICWriteData:
			if sp := levelSpace(e.Level); sp >= 0 {
				c.spaces[sp].crypto.out = append(c.spaces[sp].crypto.out, e.Data...)
			}
		case tls.QUICTransportParameters:
			p, err := decodeTransportParams(e.Data)
			if err != nil {
				return err
			}
			c.peer = p
			c.txMaxData = max(c.txMaxData, p.initialMaxData)
			if p.maxIdleTimeoutMs > 0 && (c.idle == 0 || time.Duration(p.maxIdleTimeoutMs)*time.Millisecond < c.idle) {
				c.idle = time.Duration(p.maxIdleTimeoutMs) * time.Millisecond
			}
		case tls.QUICHandshakeDone:
			c.handshakeDone = true
			c.state = c.tls.ConnectionState()
			if !c.client {
				c.hsDonePending = true
				c.dropSpace(spInitial)
				c.dropSpace(spHandshake)
			}
			c.estOnce.Do(func() { close(c.established) })
		}
	}
}

func (c *Conn) dropSpace(sp int) {
	s := c.spaces[sp]
	if s.discarded {
		return
	}
	for _, p := range s.sent {
		if p.ackEliciting {
			c.inFlight -= p.size
		}
	}
	s.sent = map[uint64]*sentPacket{}
	s.discarded = true
	s.ackNeeded = false
}

// hasRoomFor holds memory for everything that waits and for this much more, or returns false when there is none left.
func (c *Conn) hasRoomFor(more int) bool {
	if c.held == nil {
		return true
	}
	kept := more
	for _, s := range c.spaces {
		kept += bytesOf(s.crypto.inParts)
		if !c.handshakeDone {
			kept += int(s.crypto.inNext)
		}
	}
	if c.stream != nil {
		kept += c.stream.waiting()
	}
	return c.held.TryHold(int64(kept * copiesKept))
}

// isWaitedFor reports whether the reader has nothing to read until this frame arrives, so that it frees memory in the end.
func (c *Conn) isWaitedFor(f frame) bool {
	if f.typ != frStream || c.stream == nil || c.stream.id != f.streamID {
		return false
	}
	st := c.stream
	st.mu.Lock()
	defer st.mu.Unlock()
	return len(st.rbuf) == 0 && f.offset <= st.rnext && st.rnext < f.offset+uint64(len(f.data))
}

func (c *Conn) handleDatagram(dg datagram) {
	d := dg.data
	c.rxBytes += len(d)
	for len(d) > 0 {
		h, err := parseHeader(d, cidLen)
		if err != nil {
			return
		}
		pkt := d[:h.end]
		d = d[h.end:]
		if h.typ != ptShort && h.version != version1 {
			continue
		}
		sp := spApp
		switch h.typ {
		case ptInitial:
			sp = spInitial
		case ptHandshake:
			sp = spHandshake
		case ptZeroRTT, ptRetry:
			continue
		}
		s := c.spaces[sp]
		if s.rx == nil || s.discarded {
			continue
		}
		pn, payload, keyPhase, err := unprotectTry(s.rx, pkt, h, s.largestRecv)
		if err == nil && sp == spApp && keyPhase != c.keyPhase {
			err = errFrame
		}
		if err != nil && sp == spApp && c.nextRx != nil {
			var p2 []byte
			var pn2 uint64
			pn2, p2, keyPhase, err = unprotectTry(c.nextRx, pkt, h, s.largestRecv)
			if err == nil && keyPhase != c.keyPhase {
				c.rotateKeys()
				pn, payload = pn2, p2
			} else if err == nil {
				err = errFrame
			}
		}
		if err != nil || s.recvd.contains(pn) {
			continue
		}
		if c.client && !c.firstPeer && h.typ != ptShort {
			c.peerCID = append([]byte(nil), h.scid...)
			c.firstPeer = true
		}
		if sp == spHandshake && !c.client {
			c.validated = true
			c.dropSpace(spInitial)
		}
		frames, err := parseFrames(payload)
		if err != nil {
			c.fail(err)
			return
		}
		if !c.hasRoomFor(len(payload)) && !slices.ContainsFunc(frames, c.isWaitedFor) {
			// A packet that is not confirmed counts as lost, so the client sends it again.
			return
		}
		if int64(pn) > s.largestRecv {
			s.largestRecv = int64(pn)
			if sp == spApp && dg.addr != nil && dg.addr.String() != c.addr.String() {
				c.addr = dg.addr
			}
		}
		s.recvd.add(pn, pn)
		if len(s.recvd) > 64 {
			s.recvd = s.recvd[len(s.recvd)-64:]
		}
		if ackEliciting(frames) {
			s.ackNeeded = true
		}
		c.lastRecv = time.Now()
		for _, f := range frames {
			if err := c.handleFrame(sp, f); err != nil {
				c.fail(err)
				return
			}
		}
	}
}

func (c *Conn) rotateKeys() {
	s := c.spaces[spApp]
	s.rx = c.nextRx
	c.nextRx, _ = s.rx.next()
	if nt, err := s.tx.next(); err == nil {
		s.tx = nt
	}
	c.keyPhase = !c.keyPhase
}

func (c *Conn) handleFrame(sp int, f frame) error {
	s := c.spaces[sp]
	switch f.typ {
	case frAck, frAckECN:
		c.onAck(sp, f.ackRanges)
	case frCrypto:
		cs := &s.crypto
		end := f.offset + uint64(len(f.data))
		if end <= cs.inNext {
			return nil
		}
		if end-cs.inNext > 1<<20 {
			return errFlowControl
		}
		if _, dup := cs.inParts[f.offset]; !dup && f.offset > cs.inNext && len(cs.inParts) >= maxCryptoGaps {
			return errFlowControl
		}
		cs.inParts[f.offset] = append([]byte(nil), f.data...)
		for progressed := true; progressed; {
			progressed = false
			for off, data := range cs.inParts {
				e := off + uint64(len(data))
				if e <= cs.inNext {
					delete(cs.inParts, off)
					continue
				}
				if off <= cs.inNext {
					chunk := data[cs.inNext-off:]
					delete(cs.inParts, off)
					cs.inNext = e
					if err := c.tls.HandleData(spaceLevel(sp), chunk); err != nil {
						return err
					}
					progressed = true
				}
			}
		}
		return c.handleTLSEvents()
	case frStream:
		if sp != spApp {
			return errFrame
		}
		st, err := c.streamFor(f.streamID)
		if err != nil || st == nil {
			return err
		}
		return st.receive(f.offset, f.data, f.fin)
	case frMaxData:
		c.txMaxData = max(c.txMaxData, f.maxValue)
	case frMaxStreamData:
		if st := c.stream; st != nil && st.id == f.streamID {
			st.mu.Lock()
			st.peerMax = max(st.peerMax, f.maxValue)
			st.mu.Unlock()
		}
	case frResetStream:
		if st := c.stream; st != nil && st.id == f.streamID {
			st.mu.Lock()
			st.resetErr = io.ErrUnexpectedEOF
			st.mu.Unlock()
			st.signal()
		}
	case frStopSending:
		if st := c.stream; st != nil && st.id == f.streamID {
			st.mu.Lock()
			st.writeErr = io.ErrClosedPipe
			st.mu.Unlock()
			st.signal()
		}
	case frPathChallenge:
		if len(c.pathResponse) < maxPathResponses {
			c.pathResponse = append(c.pathResponse, f.pathData)
		}
	case frConnClose, frConnCloseApp:
		c.sentClose = true
		c.closing = true
		c.terminate(ErrClosed)
	case frHandshakeDone:
		if c.client {
			c.dropSpace(spInitial)
			c.dropSpace(spHandshake)
		}
	}
	return nil
}

func (c *Conn) streamFor(id uint64) (*Stream, error) {
	if c.stream != nil && c.stream.id == id {
		return c.stream, nil
	}
	if c.client {
		return nil, nil
	}
	if id%4 != 0 || c.stream != nil || id/4 >= c.params.maxStreamsBidi {
		return nil, errStreamLimit
	}
	c.stream = newStream(c, id)
	c.stream.peerMax = c.peer.maxStreamDataBL
	if c.onStream != nil {
		c.onStream(c.stream)
	}
	return c.stream, nil
}

func (c *Conn) onAck(sp int, ranges []ackRange) {
	s := c.spaces[sp]
	now := time.Now()
	var acked []*sentPacket
	largest := int64(-1)
	for _, r := range ranges {
		largest = max(largest, int64(r.hi))
		for pn, p := range s.sent {
			if pn >= r.lo && pn <= r.hi {
				acked = append(acked, p)
				delete(s.sent, pn)
			}
		}
	}
	if len(acked) == 0 {
		return
	}
	s.largestAcked = max(s.largestAcked, largest)
	for _, p := range acked {
		if int64(p.pn) == largest && p.ackEliciting {
			c.updateRTT(now.Sub(p.time))
		}
		if p.ackEliciting {
			c.inFlight -= p.size
			if c.cwnd < c.ssthresh {
				c.cwnd += p.size
			} else {
				c.cwnd += maxDatagram * p.size / c.cwnd
			}
		}
		if st := c.stream; sp == spApp && st != nil {
			for _, r := range p.stream {
				st.acked(r)
			}
			if p.fin {
				st.mu.Lock()
				st.finAcked = true
				st.mu.Unlock()
				st.signal()
			}
		}
	}
	c.ptoCount = 0
	c.detectLoss(sp, now)
}

func (c *Conn) updateRTT(sample time.Duration) {
	c.latestRTT = sample
	if !c.hasRTT {
		c.srtt, c.rttvar, c.hasRTT = sample, sample/2, true
		return
	}
	d := c.srtt - sample
	if d < 0 {
		d = -d
	}
	c.rttvar = (3*c.rttvar + d) / 4
	c.srtt = (7*c.srtt + sample) / 8
}

func (c *Conn) lossDelay() time.Duration {
	r := max(c.srtt, c.latestRTT)
	if !c.hasRTT {
		r = 333 * time.Millisecond
	}
	return max(r*9/8, time.Millisecond)
}

func (c *Conn) detectLoss(sp int, now time.Time) {
	s := c.spaces[sp]
	if s.largestAcked < 0 {
		return
	}
	lost := false
	for pn, p := range s.sent {
		if int64(pn) > s.largestAcked {
			continue
		}
		if s.largestAcked-int64(pn) >= 3 || now.Sub(p.time) > c.lossDelay() {
			c.requeue(sp, p)
			delete(s.sent, pn)
			if p.ackEliciting {
				c.inFlight -= p.size
				lost = true
			}
		}
	}
	if lost && now.Sub(c.recoveryStart) > c.srtt {
		c.recoveryStart = now
		c.ssthresh = max(c.cwnd/2, minCwnd)
		c.cwnd = c.ssthresh
	}
}

func (c *Conn) requeue(sp int, p *sentPacket) {
	s := c.spaces[sp]
	for _, r := range p.crypto {
		if r.hi > r.lo {
			s.crypto.lost = append(s.crypto.lost, r)
		}
	}
	if sp != spApp {
		return
	}
	if st := c.stream; st != nil {
		st.mu.Lock()
		for _, r := range p.stream {
			if r.hi > r.lo {
				st.lost = append(st.lost, r)
			}
		}
		if p.fin && !st.finAcked {
			st.finSent = false
		}
		if p.maxStream {
			st.maxUpdate = true
		}
		st.mu.Unlock()
	}
	if p.hsDone {
		c.hsDonePending = true
	}
	if p.maxData {
		c.maxDataUpdate = true
	}
}

func (c *Conn) pto() time.Duration {
	srtt, rttvar := c.srtt, c.rttvar
	if !c.hasRTT {
		srtt, rttvar = initialRTT, initialRTTVar
	}
	d := srtt + max(4*rttvar, time.Millisecond) + maxAckDelay
	return d << min(c.ptoCount, 6)
}

func (c *Conn) nextTimer() time.Time {
	var t time.Time
	set := func(x time.Time) {
		if t.IsZero() || x.Before(t) {
			t = x
		}
	}
	for _, s := range c.spaces {
		if len(s.sent) > 0 && !s.lastAckElic.IsZero() {
			set(s.lastAckElic.Add(c.pto()))
		}
	}
	if !c.handshakeDone {
		set(c.created.Add(handshakeTimeout))
	}
	if c.idle > 0 {
		set(c.lastRecv.Add(c.idle))
		if c.handshakeDone {
			set(c.lastSend.Add(c.idle / 3))
		}
	}
	return t
}

func (c *Conn) onTimer() {
	now := time.Now()
	if c.idle > 0 && now.Sub(c.lastRecv) >= c.idle {
		c.sentClose = true
		c.terminate(errIdle)
		return
	}
	if !c.handshakeDone && now.Sub(c.created) >= handshakeTimeout {
		c.sentClose = true
		c.terminate(errHandshake)
		return
	}
	fired := false
	for sp, s := range c.spaces {
		if len(s.sent) == 0 || s.lastAckElic.IsZero() || now.Before(s.lastAckElic.Add(c.pto())) {
			continue
		}
		for pn, p := range s.sent {
			if p.ackEliciting {
				c.requeue(sp, p)
				c.inFlight -= p.size
				delete(s.sent, pn)
				fired = true
			}
		}
	}
	if fired {
		c.ptoCount++
	}
	if c.handshakeDone && c.idle > 0 && now.Sub(c.lastSend) >= c.idle/3 {
		c.pingPending = true
	}
}

func (c *Conn) overhead(sp int) int {
	if sp == spApp {
		return 1 + len(c.peerCID) + 4 + 16
	}
	o := 1 + 4 + 1 + len(c.peerCID) + 1 + len(c.ourCID) + 2 + 4 + 16
	if sp == spInitial {
		o++
	}
	return o
}

func (c *Conn) flush() {
	type part struct {
		sp      int
		payload []byte
		p       *sentPacket
	}
	for i := 0; i < 64; i++ {
		if !c.client && !c.validated && 3*c.rxBytes-c.txBytes < maxDatagram {
			return
		}
		var parts []part
		size := 0
		pad := false
		for sp := spInitial; sp <= spApp; sp++ {
			s := c.spaces[sp]
			if s.tx == nil || s.discarded {
				continue
			}
			room := maxDatagram - size - c.overhead(sp)
			if room < minFrameRoom {
				break
			}
			payload, p := c.buildPayload(sp, room)
			if len(payload) == 0 {
				continue
			}
			if sp == spInitial && (c.client || p.ackEliciting) {
				pad = true
			}
			parts = append(parts, part{sp, payload, p})
			size += len(payload) + c.overhead(sp)
		}
		if len(parts) == 0 {
			return
		}
		if pad && size < minInitial {
			last := &parts[len(parts)-1]
			last.payload = append(last.payload, make([]byte, minInitial-size)...)
		}
		var dg []byte
		now := time.Now()
		for _, pt := range parts {
			s := c.spaces[pt.sp]
			pn := s.nextPN
			s.nextPN++
			var pkt []byte
			switch pt.sp {
			case spApp:
				pkt = seal(s.tx, shortHeader(c.peerCID, pn, c.keyPhase), pn, pt.payload, true)
			case spHandshake:
				pkt = seal(
					s.tx,
					longHeader(ptHandshake, c.peerCID, c.ourCID, nil, pn, len(pt.payload)),
					pn,
					pt.payload,
					false,
				)
			default:
				pkt = seal(
					s.tx,
					longHeader(ptInitial, c.peerCID, c.ourCID, nil, pn, len(pt.payload)),
					pn,
					pt.payload,
					false,
				)
			}
			pt.p.pn, pt.p.time, pt.p.size = pn, now, len(pkt)
			if pt.p.ackEliciting {
				s.sent[pn] = pt.p
				s.lastAckElic = now
				c.inFlight += len(pkt)
			}
			dg = append(dg, pkt...)
		}
		c.txBytes += len(dg)
		c.lastSend = now
		c.pc.WriteTo(dg, c.addr)
	}
}

func (c *Conn) buildPayload(sp int, room int) ([]byte, *sentPacket) {
	s := c.spaces[sp]
	p := &sentPacket{}
	var b []byte
	if s.ackNeeded && len(s.recvd) > 0 {
		b = appendAck(b, s.recvd.descending(32))
		s.ackNeeded = false
	}
	if c.closing {
		if !c.sentClose && (sp == spApp || !c.handshakeDone) {
			b = appendConnClose(b, 0, "")
			if sp == spApp || c.spaces[spApp].tx == nil || !c.handshakeDone {
				c.sentClose = true
			}
		}
		return b, p
	}
	elicit := func() { p.ackEliciting = true }
	cs := &s.crypto
	for len(cs.lost) > 0 && room-len(b) > 32 {
		r := cs.lost[0]
		n := min(int(r.hi-r.lo), room-len(b)-16)
		b = appendCrypto(b, r.lo, cs.out[r.lo:r.lo+uint64(n)])
		p.crypto = append(p.crypto, ackRange{r.lo, r.lo + uint64(n)})
		if uint64(n) < r.hi-r.lo {
			cs.lost[0].lo += uint64(n)
		} else {
			cs.lost = cs.lost[1:]
		}
		elicit()
	}
	for cs.sent < uint64(len(cs.out)) && room-len(b) > 32 {
		n := min(len(cs.out)-int(cs.sent), room-len(b)-16)
		b = appendCrypto(b, cs.sent, cs.out[cs.sent:cs.sent+uint64(n)])
		p.crypto = append(p.crypto, ackRange{cs.sent, cs.sent + uint64(n)})
		cs.sent += uint64(n)
		elicit()
	}
	if sp == spApp && c.handshakeDone {
		if c.hsDonePending {
			b = appendVarint(b, frHandshakeDone)
			c.hsDonePending = false
			p.hsDone = true
			elicit()
		}
		for len(c.pathResponse) > 0 && room-len(b) > minFrameRoom {
			b = appendVarint(b, frPathResponse)
			b = append(b, c.pathResponse[0][:]...)
			c.pathResponse = c.pathResponse[1:]
			elicit()
		}
		if c.maxDataUpdate {
			c.rxMaxData = c.rxConsumed + connRecvWindowBytes
			b = appendVarint(b, frMaxData)
			b = appendVarint(b, c.rxMaxData)
			c.maxDataUpdate = false
			p.maxData = true
			elicit()
		}
		if st := c.stream; st != nil && c.buildStream(st, &b, room, p) {
			elicit()
		}
		if c.pingPending && !p.ackEliciting {
			b = appendVarint(b, frPing)
			elicit()
		}
		c.pingPending = false
	}
	if c.ptoCount > 0 && !p.ackEliciting && len(s.sent) == 0 && sp == c.probeSpace() {
		b = appendVarint(b, frPing)
		elicit()
	}
	return b, p
}

func (c *Conn) buildStream(st *Stream, bp *[]byte, room int, p *sentPacket) bool {
	st.mu.Lock()
	defer st.mu.Unlock()
	b := *bp
	defer func() { *bp = b }()
	wrote := false
	if st.maxUpdate {
		st.rxMax = st.consumed + recvWindowBytes
		b = appendVarint(b, frMaxStreamData)
		b = appendVarint(b, st.id)
		b = appendVarint(b, st.rxMax)
		st.maxUpdate = false
		p.maxStream = true
		wrote = true
	}
	for len(st.lost) > 0 && room-len(b) > 32 {
		r := st.lost[0]
		if r.hi <= st.sbase {
			st.lost = st.lost[1:]
			continue
		}
		lo := max(r.lo, st.sbase)
		n := min(int(r.hi-lo), room-len(b)-streamFrameOverhead(st.id, lo, maxDatagram))
		if n <= 0 {
			break
		}
		b = appendStream(b, st.id, lo, st.sbuf[lo-st.sbase:lo-st.sbase+uint64(n)], false)
		p.stream = append(p.stream, ackRange{lo, lo + uint64(n)})
		if lo+uint64(n) < r.hi {
			st.lost[0].lo = lo + uint64(n)
		} else {
			st.lost = st.lost[1:]
		}
		wrote = true
	}
	if c.inFlight >= c.cwnd && c.ptoCount == 0 {
		return wrote
	}
	for room-len(b) > 32 {
		unsent := st.sbase + uint64(len(st.sbuf)) - st.snext
		limit := min(st.peerMax-min(st.peerMax, st.snext), c.txMaxData-min(c.txMaxData, c.txSentData))
		n := min(int(min(unsent, limit)), room-len(b)-streamFrameOverhead(st.id, st.snext, maxDatagram))
		if n < 0 {
			break
		}
		fin := st.closed && !st.finSent && uint64(n) == unsent
		if n == 0 && !fin {
			break
		}
		b = appendStream(b, st.id, st.snext, st.sbuf[st.snext-st.sbase:st.snext-st.sbase+uint64(n)], fin)
		p.stream = append(p.stream, ackRange{st.snext, st.snext + uint64(n)})
		st.snext += uint64(n)
		c.txSentData += uint64(n)
		if fin {
			st.finSent, p.fin = true, true
		}
		wrote = true
		if n == 0 {
			break
		}
	}
	return wrote
}

func (c *Conn) probeSpace() int {
	for sp := spApp; sp >= spInitial; sp-- {
		if c.spaces[sp].tx != nil && !c.spaces[sp].discarded {
			return sp
		}
	}
	return spInitial
}

func (c *Conn) fail(err error) {
	c.closing = true
	if c.closeErr == nil {
		c.closeErr = err
	}
}

func (c *Conn) terminate(err error) {
	c.closeOnce.Do(func() {
		if c.closeErr == nil {
			c.closeErr = err
		}
		close(c.done)
		if c.stream != nil {
			c.stream.signal()
		}
		if c.tls != nil {
			c.tls.Close()
		}
	})
}

func (c *Conn) run(onExit func()) {
	defer onExit()
	defer c.held.Close()
	timer := time.NewTimer(time.Hour)
	defer timer.Stop()
	for {
		c.mu.Lock()
		if c.closing && c.sentClose {
			c.terminate(ErrClosed)
			c.mu.Unlock()
			return
		}
		if t := c.nextTimer(); !t.IsZero() {
			timer.Reset(max(time.Until(t), time.Millisecond))
		} else {
			timer.Reset(time.Hour)
		}
		c.mu.Unlock()
		select {
		case <-c.done:
			return
		case d := <-c.in:
			c.mu.Lock()
			c.handleDatagram(d)
			for more := true; more; {
				select {
				case d := <-c.in:
					c.handleDatagram(d)
				default:
					more = false
				}
			}
			c.flush()
			c.mu.Unlock()
		case <-c.wake:
			c.mu.Lock()
			c.flush()
			c.mu.Unlock()
		case <-timer.C:
			c.mu.Lock()
			c.onTimer()
			c.flush()
			c.mu.Unlock()
		}
	}
}

func (c *Conn) poke() {
	select {
	case c.wake <- struct{}{}:
	default:
	}
}

func (c *Conn) Close() error {
	c.mu.Lock()
	c.closing = true
	c.mu.Unlock()
	c.poke()
	select {
	case <-c.done:
	case <-time.After(time.Second):
		c.mu.Lock()
		c.terminate(ErrClosed)
		c.mu.Unlock()
	}
	return nil
}

func (c *Conn) Err() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.closeErr
}

func (c *Conn) ConnectionState() tls.ConnectionState {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.state
}

type Stream struct {
	c        *Conn
	id       uint64
	mu       sync.Mutex
	rbuf     []byte
	rnext    uint64
	rhigh    uint64
	rparts   map[uint64][]byte
	rfin     bool
	rfinAt   uint64
	consumed uint64
	rxMax    uint64
	resetErr error
	sbuf     []byte
	sbase    uint64
	snext    uint64
	sacked   rangeSet
	lost     []ackRange
	closed   bool
	finSent  bool
	finAcked bool
	writeErr error
	peerMax  uint64
	rnotify  chan struct{}
	wnotify  chan struct{}
	rdl, wdl time.Time

	maxUpdate bool
}

func newStream(c *Conn, id uint64) *Stream {
	return &Stream{
		c:       c,
		id:      id,
		rparts:  map[uint64][]byte{},
		rxMax:   recvWindowBytes,
		rnotify: make(chan struct{}, 1),
		wnotify: make(chan struct{}, 1),
	}
}

func notify(ch chan struct{}) {
	select {
	case ch <- struct{}{}:
	default:
	}
}

func (st *Stream) signal() {
	notify(st.rnotify)
	notify(st.wnotify)
}

// waiting is how many bytes nobody has read yet.
func (st *Stream) waiting() int {
	st.mu.Lock()
	defer st.mu.Unlock()
	return len(st.rbuf) + bytesOf(st.rparts)
}

// SignedIn lets the client use all of the memory from now on.
func (st *Stream) SignedIn() { st.c.held.SignedIn() }

func (st *Stream) receive(off uint64, data []byte, fin bool) error {
	st.mu.Lock()
	defer st.mu.Unlock()
	end := off + uint64(len(data))
	if end > st.rxMax {
		return errFlowControl
	}
	if end > st.rhigh {
		st.c.rxReceived += end - st.rhigh
		st.rhigh = end
		if st.c.rxReceived > st.c.rxMaxData {
			return errFlowControl
		}
	}
	if fin {
		st.rfin, st.rfinAt = true, end
	}
	if end > st.rnext && len(data) > 0 {
		if _, dup := st.rparts[off]; !dup && off > st.rnext && len(st.rparts) >= maxStreamGaps {
			return errFlowControl
		}
		st.rparts[off] = append([]byte(nil), data...)
	}
	for progressed := true; progressed; {
		progressed = false
		for o, d := range st.rparts {
			e := o + uint64(len(d))
			if e <= st.rnext {
				delete(st.rparts, o)
				continue
			}
			if o <= st.rnext {
				st.rbuf = append(st.rbuf, d[st.rnext-o:]...)
				st.rnext = e
				delete(st.rparts, o)
				progressed = true
			}
		}
	}
	notify(st.rnotify)
	return nil
}

func (st *Stream) acked(r ackRange) {
	if r.hi <= r.lo {
		return
	}
	st.mu.Lock()
	st.sacked.add(r.lo, r.hi-1)
	for len(st.sacked) > 0 && st.sacked[0].lo <= st.sbase {
		if st.sacked[0].hi+1 > st.sbase {
			n := min(st.sacked[0].hi+1-st.sbase, uint64(len(st.sbuf)))
			st.sbuf = st.sbuf[n:]
			st.sbase += n
		}
		if st.sacked[0].hi+1 > st.sbase {
			break
		}
		st.sacked = st.sacked[1:]
	}
	if len(st.sbuf) == 0 {
		st.sbuf = nil
	}
	st.mu.Unlock()
	notify(st.wnotify)
}

func wait(ch, done <-chan struct{}, dl time.Time) error {
	if dl.IsZero() {
		select {
		case <-ch:
		case <-done:
		}
		return nil
	}
	d := time.Until(dl)
	if d <= 0 {
		return os.ErrDeadlineExceeded
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ch:
	case <-done:
	case <-t.C:
		return os.ErrDeadlineExceeded
	}
	return nil
}

func (st *Stream) Read(p []byte) (int, error) {
	for {
		st.mu.Lock()
		if len(st.rbuf) > 0 {
			n := copy(p, st.rbuf)
			st.rbuf = st.rbuf[n:]
			st.consumed += uint64(n)
			update := st.rxMax-st.consumed < recvWindowBytes/2
			if update {
				st.maxUpdate = true
			}
			st.mu.Unlock()
			st.c.mu.Lock()
			st.c.rxConsumed += uint64(n)
			if st.c.rxMaxData-st.c.rxConsumed < connRecvWindowBytes/2 {
				st.c.maxDataUpdate, update = true, true
			}
			st.c.hasRoomFor(0)
			st.c.mu.Unlock()
			if update {
				st.c.poke()
			}
			return n, nil
		}
		if st.rfin && st.rnext >= st.rfinAt {
			st.mu.Unlock()
			return 0, io.EOF
		}
		if st.resetErr != nil {
			err := st.resetErr
			st.mu.Unlock()
			return 0, err
		}
		dl := st.rdl
		st.mu.Unlock()
		select {
		case <-st.c.done:
			return 0, io.EOF
		default:
		}
		if err := wait(st.rnotify, st.c.done, dl); err != nil {
			return 0, err
		}
	}
}

func (st *Stream) Write(p []byte) (int, error) {
	total := 0
	for len(p) > 0 {
		select {
		case <-st.c.done:
			return total, ErrClosed
		default:
		}
		st.mu.Lock()
		if st.writeErr != nil || st.closed {
			err := st.writeErr
			st.mu.Unlock()
			if err == nil {
				err = io.ErrClosedPipe
			}
			return total, err
		}
		if room := maxSendBufferBytes - len(st.sbuf); room > 0 {
			n := min(room, len(p))
			st.sbuf = append(st.sbuf, p[:n]...)
			p = p[n:]
			total += n
			st.mu.Unlock()
			st.c.poke()
			continue
		}
		dl := st.wdl
		st.mu.Unlock()
		if err := wait(st.wnotify, st.c.done, dl); err != nil {
			return total, err
		}
	}
	return total, nil
}

func (st *Stream) Close() error {
	st.mu.Lock()
	st.closed = true
	st.mu.Unlock()
	st.c.poke()
	deadline := time.Now().Add(2 * time.Second)
	for {
		st.mu.Lock()
		done := st.finAcked
		st.mu.Unlock()
		if done || wait(st.wnotify, st.c.done, deadline) != nil {
			break
		}
		select {
		case <-st.c.done:
			return nil
		default:
		}
	}
	return st.c.Close()
}

func (st *Stream) Conn() *Conn         { return st.c }
func (st *Stream) LocalAddr() net.Addr { return st.c.pc.LocalAddr() }

func (st *Stream) RemoteAddr() net.Addr {
	st.c.mu.Lock()
	defer st.c.mu.Unlock()
	return st.c.addr
}

func (st *Stream) SetDeadline(t time.Time) error {
	st.SetReadDeadline(t)
	return st.SetWriteDeadline(t)
}

func (st *Stream) SetReadDeadline(t time.Time) error {
	st.mu.Lock()
	st.rdl = t
	st.mu.Unlock()
	notify(st.rnotify)
	return nil
}

func (st *Stream) SetWriteDeadline(t time.Time) error {
	st.mu.Lock()
	st.wdl = t
	st.mu.Unlock()
	notify(st.wnotify)
	return nil
}

func (st *Stream) ConnectionState() tls.ConnectionState { return st.c.ConnectionState() }
