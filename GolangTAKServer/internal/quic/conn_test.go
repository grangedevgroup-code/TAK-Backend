package quic

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/memory"
)

const testWait = 10 * time.Second

// pair connects a client to a listener and returns both ends of its stream.
func pair(t *testing.T, wrap func(net.PacketConn) net.PacketConn) (client, server *Stream) {
	t.Helper()
	srvCert, cliCert, pool := testPKI(t)
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	l := Listen(wrap(pc), &tls.Config{Certificates: []tls.Certificate{srvCert}, ClientCAs: pool, ClientAuth: tls.RequireAndVerifyClientCert}, testWait)
	t.Cleanup(func() { l.Close() })
	ctx, cancel := context.WithTimeout(t.Context(), testWait)
	defer cancel()
	client, err = Dial(ctx, l.Addr().String(), &tls.Config{RootCAs: pool, Certificates: []tls.Certificate{cliCert}, ServerName: "localhost"}, testWait)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { client.c.Close() })
	send(t, client, "hello")
	server, err = l.Accept()
	if err != nil {
		t.Fatal(err)
	}
	receive(t, server, "hello")
	return client, server
}

func direct(pc net.PacketConn) net.PacketConn { return pc }

func send(t *testing.T, st *Stream, text string) {
	t.Helper()
	if _, err := st.Write([]byte(text)); err != nil {
		t.Fatalf("sending %q: %v", text, err)
	}
}

func receive(t *testing.T, st *Stream, want string) {
	t.Helper()
	st.SetReadDeadline(time.Now().Add(testWait))
	got := make([]byte, len(want))
	if _, err := io.ReadFull(st, got); err != nil || string(got) != want {
		t.Fatalf("received %q, %v, want %q", got, err, want)
	}
}

func TestNewKeysAreFollowed(t *testing.T) {
	client, server := pair(t, direct)
	for range 3 {
		client.c.mu.Lock()
		client.c.rotateKeys()
		phase := client.c.keyPhase
		client.c.mu.Unlock()
		send(t, client, "with new keys")
		receive(t, server, "with new keys")
		send(t, server, "answer")
		receive(t, client, "answer")
		server.c.mu.Lock()
		if server.c.keyPhase != phase {
			t.Error("the server kept its old keys")
		}
		server.c.mu.Unlock()
	}
}

// forge sends the server one packet with this content, sealed with the client's keys or the ones after them.
func forge(t *testing.T, client *Stream, payload []byte, nextKeys bool) {
	t.Helper()
	c := client.c
	c.mu.Lock()
	defer c.mu.Unlock()
	s := c.spaces[spApp]
	k := s.tx
	if nextKeys {
		next, err := k.next()
		if err != nil {
			t.Fatal(err)
		}
		k = next
	}
	pn := s.nextPN
	s.nextPN++
	if _, err := c.pc.WriteTo(seal(k, shortHeader(c.peerCID, pn, c.keyPhase), pn, payload, true), c.addr); err != nil {
		t.Fatal(err)
	}
}

func TestAPacketInTheWrongKeyPhaseIsIgnored(t *testing.T) {
	client, server := pair(t, direct)
	forge(t, client, appendStream(nil, 0, 5, []byte("forged"), false), true)
	send(t, client, "real")
	receive(t, server, "real")
}

func TestABrokenPacketEndsTheConnection(t *testing.T) {
	for name, payload := range map[string][]byte{
		"an unknown frame": {0x3f, 0, 0, 0, 0},
		"a second stream":  appendStream(nil, 4, 0, []byte("more"), false),
	} {
		client, server := pair(t, direct)
		forge(t, client, payload, false)
		server.SetReadDeadline(time.Now().Add(testWait))
		if n, err := server.Read(make([]byte, 1)); !errors.Is(err, io.EOF) {
			t.Errorf("after %s the server read %d bytes, %v", name, n, err)
		}
		if err := server.Conn().Err(); err == nil || errors.Is(err, ErrClosed) {
			t.Errorf("after %s the reason is %v", name, err)
		}
	}
}

func TestDeadlinesEndWaitingReadsAndWrites(t *testing.T) {
	client, server := pair(t, direct)
	if client.Conn() != client.c || client.LocalAddr().(*net.UDPAddr).Port != server.RemoteAddr().(*net.UDPAddr).Port {
		t.Errorf("%v is connected to %v", client.LocalAddr(), server.RemoteAddr())
	}
	for _, d := range []time.Duration{-time.Second, 50 * time.Millisecond} {
		if err := client.SetDeadline(time.Now().Add(d)); err != nil {
			t.Fatal(err)
		}
		if _, err := client.Read(make([]byte, 1)); !errors.Is(err, os.ErrDeadlineExceeded) {
			t.Errorf("read: %v", err)
		}
		const moreThanFits = recvWindowBytes + maxSendBufferBytes + 1
		if n, err := client.Write(make([]byte, moreThanFits)); !errors.Is(err, os.ErrDeadlineExceeded) || n >= moreThanFits {
			t.Errorf("wrote %d bytes, %v", n, err)
		}
	}
}

func TestAClosedStreamTakesNoMoreData(t *testing.T) {
	client, server := pair(t, direct)
	go io.Copy(io.Discard, client)
	if err := server.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := server.Write([]byte("late")); err == nil {
		t.Error("a closed stream took data")
	}
	<-client.c.done
	if _, err := client.Write([]byte("late")); !errors.Is(err, ErrClosed) {
		t.Errorf("after the other end closed, writing gave %v", err)
	}
	if err := client.Conn().Err(); !errors.Is(err, ErrClosed) {
		t.Errorf("the reason is %v", err)
	}
}

// dropFirst loses the first datagrams a listener sends.
type dropFirst struct {
	net.PacketConn
	left atomic.Int64
}

func (d *dropFirst) WriteTo(b []byte, addr net.Addr) (int, error) {
	if d.left.Add(-1) >= 0 {
		return len(b), nil
	}
	return d.PacketConn.WriteTo(b, addr)
}

func TestALostHandshakeIsSentAgain(t *testing.T) {
	client, server := pair(t, func(pc net.PacketConn) net.PacketConn {
		d := &dropFirst{PacketConn: pc}
		d.left.Store(3)
		return d
	})
	send(t, server, "through")
	receive(t, client, "through")
}

func TestLongTransfersKeepOpeningTheWindow(t *testing.T) {
	client, server := pair(t, direct)
	const size = connRecvWindowBytes + connRecvWindowBytes/4
	go func() {
		client.Write(make([]byte, size))
	}()
	server.SetReadDeadline(time.Now().Add(3 * testWait))
	if n, err := io.CopyN(io.Discard, server, size); err != nil {
		t.Errorf("%d of %d bytes arrived, %v", n, size, err)
	}
}

func openStream(t *testing.T) (*Conn, *Stream) {
	t.Helper()
	c := newConn(false, nil, nil, 0)
	c.params = c.ourTransportParams()
	c.handshakeDone = true
	if err := c.handleFrame(spApp, frame{typ: frStream}); err != nil {
		t.Fatal(err)
	}
	return c, c.stream
}

func TestFramesChangeTheStreamTheyName(t *testing.T) {
	c, st := openStream(t)
	for _, f := range []frame{
		{typ: frMaxStreamData, maxValue: 70},
		{typ: frMaxStreamData, streamID: 4, maxValue: 90},
		{typ: frMaxData, maxValue: 80},
		{typ: frMaxData, maxValue: 10},
		{typ: frResetStream, streamID: 4},
		{typ: frStopSending, streamID: 4},
		{typ: frHandshakeDone},
		{typ: frPing},
	} {
		if err := c.handleFrame(spApp, f); err != nil {
			t.Errorf("frame %#x: %v", f.typ, err)
		}
	}
	if st.peerMax != 70 || c.txMaxData != 80 || st.resetErr != nil || st.writeErr != nil {
		t.Errorf("limits %d and %d, errors %v and %v", st.peerMax, c.txMaxData, st.resetErr, st.writeErr)
	}
	c.handleFrame(spApp, frame{typ: frResetStream})
	c.handleFrame(spApp, frame{typ: frStopSending})
	if _, err := st.Read(make([]byte, 1)); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Errorf("reading a stream the peer gave up: %v", err)
	}
	if _, err := st.Write([]byte("x")); !errors.Is(err, io.ErrClosedPipe) {
		t.Errorf("writing to a peer that stopped listening: %v", err)
	}
}

func TestFramesThatBreakTheRulesAreRefused(t *testing.T) {
	c, st := openStream(t)
	for why, f := range map[string]frame{
		"a second stream":        {typ: frStream, streamID: 4},
		"data past the window":   {typ: frStream, offset: recvWindowBytes, data: []byte("x")},
		"crypto far ahead":       {typ: frCrypto, offset: 2 << 20, data: []byte("x")},
		"a stream the server is": {typ: frStream, streamID: 1},
	} {
		if err := c.handleFrame(spApp, f); err == nil {
			t.Errorf("%s was accepted", why)
		}
	}
	if err := c.handleFrame(spHandshake, frame{typ: frStream}); err == nil {
		t.Error("stream data was accepted before the handshake")
	}
	c.rxMaxData = 0
	if err := st.receive(0, []byte("x"), false); !errors.Is(err, errFlowControl) {
		t.Errorf("data past the connection's window: %v", err)
	}
	c.spaces[spApp].crypto.inNext = 10
	if err := c.handleFrame(spApp, frame{typ: frCrypto, data: []byte("old")}); err != nil {
		t.Errorf("repeated crypto data: %v", err)
	}
	if err := newConn(true, nil, nil, 0).handleFrame(spApp, frame{typ: frStream, streamID: 3}); err != nil {
		t.Errorf("a client heard of an unknown stream: %v", err)
	}
	if levelSpace(tls.QUICEncryptionLevelEarly) != -1 {
		t.Error("early data has a place")
	}
}

func TestAFloodOfPathChallengesFitsThePackets(t *testing.T) {
	c, _ := openStream(t)
	for i := range 10 * maxPathResponses {
		c.handleFrame(spApp, frame{typ: frPathChallenge, pathData: [8]byte{byte(i)}})
	}
	const room = 1000
	answers := 0
	for {
		payload, p := c.buildPayload(spApp, room)
		if len(payload) == 0 {
			break
		}
		if len(payload) > room || !p.ackEliciting {
			t.Fatalf("a payload of %d bytes does not fit in %d", len(payload), room)
		}
		answers += bytes.Count(payload, []byte{frPathResponse})
	}
	if answers < maxPathResponses || answers > maxPathResponses+1 {
		t.Errorf("%d challenges were answered", answers)
	}
}

func TestEverythingInALostPacketIsSentAgain(t *testing.T) {
	c, st := openStream(t)
	st.finSent = true
	s := c.spaces[spApp]
	s.lastAckElic = time.Now().Add(-testWait)
	s.sent[7] = &sentPacket{ackEliciting: true, crypto: []ackRange{{0, 5}, {5, 5}}, stream: []ackRange{{0, 3}, {3, 3}}, fin: true, hsDone: true, maxData: true, maxStream: true}
	c.onTimer()
	if len(s.sent) != 0 || c.ptoCount != 1 || !c.hsDonePending || !c.maxDataUpdate || !st.maxUpdate || st.finSent || len(st.lost) != 1 || len(s.crypto.lost) != 1 {
		t.Errorf("after the loss the stream is %+v", st)
	}
	s.crypto.out, s.crypto.sent = []byte("hello"), 5
	st.sbuf, st.snext, st.closed, st.peerMax, c.txMaxData = []byte("abc"), 3, true, 100, 100
	payload, p := c.buildPayload(spApp, 1000)
	frames, err := parseFrames(payload)
	if err != nil {
		t.Fatal(err)
	}
	var kinds []uint64
	for _, f := range frames {
		kinds = append(kinds, f.typ)
	}
	if len(frames) != 6 || !p.hsDone || !p.maxData || !p.maxStream || !p.fin || string(frames[0].data) != "hello" {
		t.Errorf("sent the frames %x with %+v", kinds, p)
	}
}

func TestLostCryptoDataIsSplitToFit(t *testing.T) {
	c, _ := openStream(t)
	cs := &c.spaces[spApp].crypto
	cs.out = bytes.Repeat([]byte("x"), 100)
	cs.sent, cs.lost = 100, []ackRange{{0, 100}}
	sent := 0
	for len(cs.lost) > 0 {
		payload, p := c.buildPayload(spApp, 60)
		if len(payload) > 60 || len(p.crypto) == 0 {
			t.Fatalf("a payload of %d bytes with %v", len(payload), p.crypto)
		}
		for _, r := range p.crypto {
			sent += int(r.hi - r.lo)
		}
	}
	if sent != 100 {
		t.Errorf("%d of 100 bytes were sent again", sent)
	}
}

func TestAHandshakeThatNeverEndsIsGivenUp(t *testing.T) {
	c := newConn(false, nil, nil, 0)
	c.created = time.Now().Add(-handshakeTimeout)
	if got := c.probeSpace(); got != spInitial {
		t.Errorf("probing starts in space %d", got)
	}
	c.onTimer()
	if err := c.Err(); !errors.Is(err, errHandshake) {
		t.Errorf("the reason is %v", err)
	}
	done := make(chan struct{})
	c.closing = true
	go c.run(func() { close(done) })
	<-done
	if err := newConn(false, nil, nil, 0).Close(); err != nil {
		t.Error(err)
	}
}

func TestWaitingDataIsCountedAsMemory(t *testing.T) {
	const gapBytes, waitingBytes = 10, 100000
	_, server := pair(t, direct)
	c, before := server.c, memory.Reading.Used()
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := server.receive(server.rnext+gapBytes, make([]byte, waitingBytes), false); err != nil {
		t.Fatal(err)
	}
	if !c.hasRoomFor(0) || memory.Reading.Used()-before < waitingBytes {
		t.Errorf("%d bytes are counted for %d that wait for a gap", memory.Reading.Used()-before, waitingBytes)
	}
	server.rparts = map[uint64][]byte{}
	if !c.hasRoomFor(0) || memory.Reading.Used() != before {
		t.Errorf("%d bytes are still counted when nothing waits", memory.Reading.Used()-before)
	}
}

func TestALargeMessageArrivesAlthoughMemoryIsShort(t *testing.T) {
	const (
		serverBytes  = 2 << 20
		messageBytes = 1 << 20
		readPause    = 200 * time.Millisecond
	)
	client, server := pair(t, direct)
	total := memory.Total()
	memory.Divide(serverBytes)
	defer memory.Divide(total)
	message := make([]byte, messageBytes)
	for i := range message {
		message[i] = byte(i >> 8)
	}
	sent := make(chan error, 1)
	go func() {
		_, err := client.Write(message)
		sent <- err
	}()
	time.Sleep(readPause)
	if waiting := server.waiting(); waiting >= messageBytes/2 {
		t.Errorf("%d bytes wait although memory is short", waiting)
	}
	server.SetReadDeadline(time.Now().Add(testWait))
	got := make([]byte, messageBytes)
	if n, err := io.ReadFull(server, got); err != nil || !bytes.Equal(got, message) {
		t.Fatalf("%d of %d bytes arrived: %v", n, messageBytes, err)
	}
	if err := <-sent; err != nil {
		t.Error(err)
	}
}

func TestAMissingPartIsTakenWhenWaitingDataFillsTheMemory(t *testing.T) {
	const (
		serverBytes  = 1 << 20
		waitingBytes = 1 << 18
		missing      = "0123456789"
	)
	client, server := pair(t, direct)
	total := memory.Total()
	memory.Divide(serverBytes)
	defer memory.Divide(total)
	server.c.mu.Lock()
	err := server.receive(server.rnext+uint64(len(missing)), make([]byte, waitingBytes), false)
	hasRoom := server.c.hasRoomFor(1)
	server.c.mu.Unlock()
	if err != nil || hasRoom {
		t.Fatalf("the memory is not full: %v", err)
	}
	send(t, client, missing)
	receive(t, server, missing+string(make([]byte, waitingBytes)))
}

func TestDatagramsLargerThanAnnouncedAreIgnored(t *testing.T) {
	const wait = 100 * time.Millisecond
	client, server := pair(t, direct)
	received := func() int {
		server.c.mu.Lock()
		defer server.c.mu.Unlock()
		return server.c.rxBytes
	}
	large := append([]byte{0x40}, server.c.ourCID...)
	large = append(large, make([]byte, maxReceivedDatagram)...)
	before := received()
	if _, err := client.c.pc.WriteTo(large, client.c.addr); err != nil {
		t.Fatal(err)
	}
	time.Sleep(wait)
	if after := received(); after-before >= len(large) {
		t.Errorf("a datagram of %d bytes was handled", len(large))
	}
}
