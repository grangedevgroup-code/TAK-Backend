package media

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"log/slog"
	"net"
	"reflect"
	"strings"
	"testing"
	"time"
)

// rtmpPublisher is the sending side of an RTMP connection, as a camera or encoder speaks it.
type rtmpPublisher struct {
	t    *testing.T
	conn net.Conn
	in   *rtmpConn
}

func startRTMP(t *testing.T, change func(s *RTMPServer)) (*RTMPServer, *Registry, string) {
	t.Helper()
	reg := NewRegistry()
	srv := NewRTMPServer(reg)
	srv.Log = slog.New(slog.DiscardHandler)
	if change != nil {
		change(srv)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go srv.Serve(ln)
	t.Cleanup(srv.Close)
	return srv, reg, ln.Addr().String()
}

func dialRTMP(t *testing.T, addr string) *rtmpPublisher {
	t.Helper()
	conn, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	conn.SetDeadline(time.Now().Add(20 * time.Second))
	hello := append([]byte{rtmpVersion}, make([]byte, rtmpHandshakeBytes)...)
	if _, err := conn.Write(hello); err != nil {
		t.Fatal(err)
	}
	br := bufio.NewReader(conn)
	if _, err := io.ReadFull(br, make([]byte, 1+2*rtmpHandshakeBytes)); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Write(make([]byte, rtmpHandshakeBytes)); err != nil {
		t.Fatal(err)
	}
	in := &rtmpConn{nc: conn, br: br, inChunk: 128, chunks: map[uint32]*rtmpChunkState{}, path: "client"}
	return &rtmpPublisher{t: t, conn: conn, in: in}
}

func (p *rtmpPublisher) write(b ...byte) {
	p.t.Helper()
	if _, err := p.conn.Write(b); err != nil {
		p.t.Fatal(err)
	}
}

// send writes one message in 128-byte chunks, the size every connection starts with.
func (p *rtmpPublisher) send(typ byte, ts uint32, payload []byte) {
	p.t.Helper()
	const startChunkBytes = 128
	out := []byte{4, byte(ts >> 16), byte(ts >> 8), byte(ts), byte(len(payload) >> 16), byte(len(payload) >> 8), byte(len(payload)), typ, 1, 0, 0, 0}
	for {
		n := min(len(payload), startChunkBytes)
		out = append(out, payload[:n]...)
		if payload = payload[n:]; len(payload) == 0 {
			break
		}
		out = append(out, 0xc4)
	}
	p.write(out...)
}

func (p *rtmpPublisher) command(values ...any) {
	p.t.Helper()
	p.send(rtmpCommandAMF0, 0, amfEncode(values...))
}

// answer reads until a command arrives and returns its name with the status code it carries.
func (p *rtmpPublisher) answer() (string, string) {
	p.t.Helper()
	for {
		typ, _, _, msg, err := p.in.readMessage()
		if err != nil {
			return "", err.Error()
		}
		switch typ {
		case rtmpSetChunkSize:
			p.in.inChunk = binary.BigEndian.Uint32(msg)
		case rtmpCommandAMF0:
			values, err := amfDecode(msg)
			if err != nil {
				p.t.Fatal(err)
			}
			info, _ := values[len(values)-1].(amfObject)
			code, _ := info["code"].(string)
			return amfStr(values, 0), code
		}
	}
}

func (p *rtmpPublisher) ended() bool {
	p.conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	for {
		if _, _, _, _, err := p.in.readMessage(); err != nil {
			var timeout net.Error
			return !errors.As(err, &timeout) || !timeout.Timeout()
		}
	}
}

func (p *rtmpPublisher) publish(app, key string) string {
	p.t.Helper()
	p.command("connect", 1, amfObject{"app": app, "tcUrl": "rtmp://host/" + app})
	if name, code := p.answer(); name != "_result" || code != "NetConnection.Connect.Success" {
		p.t.Fatalf("connect answered %s %s", name, code)
	}
	p.command("releaseStream", 2, nil, key)
	p.answer()
	p.command("createStream", 3, nil)
	if name, _ := p.answer(); name != "_result" {
		p.t.Fatalf("createStream answered %s", name)
	}
	p.command("publish", 4, nil, key, "live")
	_, code := p.answer()
	return code
}

func avcSetup() []byte {
	b := []byte{0x17, 0, 0, 0, 0, 1, testSPS[1], testSPS[2], testSPS[3], 0xff, 0xe1}
	b = append(binary.BigEndian.AppendUint16(b, uint16(len(testSPS))), testSPS...)
	return append(binary.BigEndian.AppendUint16(append(b, 1), uint16(len(testPPS))), testPPS...)
}

func avcFrame(nalu []byte, key bool) []byte {
	kind := byte(0x27)
	if key {
		kind = 0x17
	}
	b := binary.BigEndian.AppendUint32([]byte{kind, 1, 0, 0, 0}, uint32(len(nalu)))
	return append(b, nalu...)
}

func aacFrame(data []byte) []byte { return append([]byte{0xaf, 1}, data...) }

func TestRTMPPublishReachesViewers(t *testing.T) {
	_, reg, addr := startRTMP(t, func(s *RTMPServer) {
		s.Auth = func(user, pass string, publish bool, path, remote string) (Access, error) {
			if user != "pilot" || pass != "secret" || !publish {
				return Access{}, ErrForbidden
			}
			return Access{User: user}, nil
		}
	})
	p := dialRTMP(t, addr)
	p.command(1, 1)
	p.send(rtmpAcknowledgement, 0, nil)
	p.send(9, 0, []byte("a frame before publishing is ignored"))
	if code := p.publish("live", "drone?user=pilot&pass=secret"); code != "NetStream.Publish.Start" {
		t.Fatalf("publish answered %s", code)
	}
	slice := append([]byte{nalIDR | 0x60}, bytes.Repeat([]byte{7}, 4000)...)
	p.send(rtmpAudio, 0, []byte{0xaf, 0, 0x11, 0x90})
	p.send(rtmpVideo, 0, avcSetup())
	p.send(rtmpVideo, 40, avcFrame(slice, true))
	st := waitStream(t, reg, "live/drone")
	if st.Publisher != "pilot" || len(st.Desc.Tracks) != 2 {
		t.Fatalf("published by %q with %d tracks", st.Publisher, len(st.Desc.Tracks))
	}
	got := make(chan Packet, 100)
	reader, err := st.Subscribe(100)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Unsubscribe(reader)
	go func() {
		for {
			select {
			case <-reader.Done:
				return
			case <-reader.Ready():
				if pkt, ok := reader.Next(); ok {
					got <- pkt.Packet
				}
			}
		}
	}()
	var units []AccessUnit
	video := &H264Depacketizer{OnAU: func(au AccessUnit) { units = append(units, au) }}
	audio := false
	deadline := time.After(10 * time.Second)
	for ts := uint32(80); len(units) < 2 || !audio; ts += 40 {
		p.send(rtmpVideo, ts, avcSetup())
		p.send(rtmpVideo, ts, avcFrame(slice, true))
		p.send(rtmpAudio, ts, aacFrame([]byte("sound")))
		p.send(rtmpAudio, ts, aacFrame(make([]byte, maxAACFrameBytes+1)))
		for more := true; more; {
			select {
			case pkt := <-got:
				h, payload, err := ParseRTP(pkt.Data)
				if err != nil {
					t.Fatal(err)
				}
				if pkt.Track == 0 {
					video.Push(h, payload)
				} else if string(payload[4:]) == "sound" {
					audio = true
				} else {
					t.Errorf("audio arrived as %q", payload)
				}
			case <-deadline:
				t.Fatal("the frames never arrived")
			case <-time.After(20 * time.Millisecond):
				more = false
			}
		}
	}
	if n := units[1].NALUs; len(n) != 3 || !bytes.Equal(n[0], testSPS) || !bytes.Equal(n[2], slice) {
		t.Errorf("the key frame has %d units", len(units[1].NALUs))
	}
	second := dialRTMP(t, addr)
	if code := second.publish("live", "drone?user=pilot&password=secret"); code != "NetStream.Publish.BadName" {
		t.Errorf("a second publisher got %s", code)
	}
	p.command("FCUnpublish", 5, nil, "drone")
	if !p.ended() {
		t.Error("the connection stayed open after the stream ended")
	}
	for end := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if _, live := reg.Get("live/drone"); !live {
			break
		}
		if time.Now().After(end) {
			t.Fatal("the stream is still listed after it ended")
		}
	}
}

func TestRTMPRefusals(t *testing.T) {
	_, _, addr := startRTMP(t, func(s *RTMPServer) {
		s.Auth = func(user, pass string, publish bool, path, remote string) (Access, error) {
			return Access{}, ErrUnauthorized
		}
	})
	for key, want := range map[string]string{"cam": "NetStream.Publish.Unauthorized", "../../etc": "NetStream.Publish.BadName"} {
		p := dialRTMP(t, addr)
		if code := p.publish("live?user=x", key); code != want {
			t.Errorf("publishing %s answered %s", key, code)
		}
		if !p.ended() {
			t.Errorf("the connection stayed open after refusing %s", key)
		}
	}
	p := dialRTMP(t, addr)
	p.send(rtmpCommandAMF3, 0, append([]byte{0}, amfEncode("play", 1, nil, "cam")...))
	if _, code := p.answer(); code != "NetStream.Play.Failed" {
		t.Errorf("playing answered %s", code)
	}
	for name, bytes := range map[string][]byte{
		"no first header":        {0xc4},
		"a zero chunk size":      {2, 0, 0, 0, 0, 0, 4, rtmpSetChunkSize, 0, 0, 0, 0, 0, 0, 0, 0},
		"a huge sign-in":         {3, 0, 0, 0, 0xff, 0xff, 0xff, rtmpCommandAMF0, 0, 0, 0, 0},
		"a broken command":       {3, 0, 0, 0, 0, 0, 1, rtmpCommandAMF0, 0, 0, 0, 0, 0x7f},
		"a long chunk stream id": {0x40, 1},
	} {
		p := dialRTMP(t, addr)
		p.write(bytes...)
		if !p.ended() {
			t.Errorf("%s was accepted", name)
		}
	}
	many := dialRTMP(t, addr)
	for id := byte(3); id < rtmpFirstLongCSID; id++ {
		many.write(id, 0, 0, 0, 0, 0, 0, rtmpAcknowledgement, 0, 0, 0, 0)
	}
	for id := byte(0); id < 8; id++ {
		if _, err := many.conn.Write([]byte{0, id, 0, 0, 0, 0, 0, 0, rtmpAcknowledgement, 0, 0, 0, 0}); err != nil {
			break
		}
	}
	if !many.ended() {
		t.Error("any number of chunk streams was accepted")
	}
	old, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer old.Close()
	old.Write(append([]byte{6}, make([]byte, rtmpHandshakeBytes)...))
	old.SetReadDeadline(time.Now().Add(5 * time.Second))
	if n, err := old.Read(make([]byte, 1)); n != 0 || err == nil || strings.Contains(err.Error(), "timeout") {
		t.Errorf("an unknown RTMP version was answered: %d %v", n, err)
	}
}

func TestRTMPMediaProblemsEndTheConnection(t *testing.T) {
	_, reg, addr := startRTMP(t, nil)
	for name, send := range map[string]func(p *rtmpPublisher){
		"another codec":  func(p *rtmpPublisher) { p.send(rtmpVideo, 0, []byte{0x12, 0, 0, 0, 0}) },
		"a broken setup": func(p *rtmpPublisher) { p.send(rtmpVideo, 0, []byte{0x17, 0, 0, 0, 0, 9}) },
		"an unsupported rate": func(p *rtmpPublisher) {
			p.send(rtmpAudio, 0, []byte{0xaf, 0, 0x17, 0x80})
			p.send(rtmpVideo, 0, []byte{0x12})
		},
		"no setup": func(p *rtmpPublisher) {
			for i := range uint32(rtmpMaxPending + 1) {
				p.send(rtmpAudio, i, aacFrame([]byte("early")))
			}
		},
	} {
		p := dialRTMP(t, addr)
		if code := p.publish("live", "cam"); code != "NetStream.Publish.Start" {
			t.Fatalf("%s: publish answered %s", name, code)
		}
		send(p)
		if !p.ended() {
			t.Errorf("%s did not end the connection", name)
		}
	}
	first, second := dialRTMP(t, addr), dialRTMP(t, addr)
	first.publish("live", "shared")
	second.publish("live", "shared")
	start := func(p *rtmpPublisher) {
		p.send(rtmpAudio, 0, []byte{0xaf, 0, 0x11, 0x90})
		p.send(rtmpVideo, 0, avcSetup())
		p.send(rtmpVideo, 1, avcFrame([]byte{nalIDR, 1}, true))
	}
	start(first)
	waitStream(t, reg, "live/shared")
	start(second)
	if !second.ended() {
		t.Error("two connections publish the same path")
	}
	frame := rtmpMedia{typ: rtmpVideo, data: make([]byte, rtmpMaxPendingBytes)}
	c := &rtmpConn{}
	if err := c.hold(frame); err != nil {
		t.Error(err)
	}
	if err := c.hold(rtmpMedia{data: []byte{1}}); err == nil {
		t.Error("frames without a setup pile up")
	}
}

func TestRTMPChunkHeaders(t *testing.T) {
	near, far := net.Pipe()
	defer near.Close()
	defer far.Close()
	go io.Copy(io.Discard, far)
	read := func(raw ...byte) (*rtmpConn, func() (uint32, string, error)) {
		c := &rtmpConn{nc: near, br: bufio.NewReader(bytes.NewReader(raw)), inChunk: 4, chunks: map[uint32]*rtmpChunkState{}}
		return c, func() (uint32, string, error) {
			_, ts, _, msg, err := c.readMessage()
			return ts, string(msg), err
		}
	}
	_, next := read(
		1, 0, 1, 0, 0, 10, 0, 0, 2, 8, 0, 0, 0, 0, 'a', 'b',
		0x41, 0, 1, 0, 0, 5, 0, 0, 1, 8, 'c',
		0x81, 0, 1, 0, 0, 7, 'd',
		0xc1, 0, 1, 'e',
		0x81, 0, 1, 0xff, 0xff, 0xff, 1, 0, 0, 0, 'f',
	)
	want := []struct {
		ts   uint32
		text string
	}{{10, "ab"}, {15, "c"}, {22, "d"}, {29, "e"}, {29 + 1<<24, "f"}}
	for _, w := range want {
		if ts, text, err := next(); err != nil || ts != w.ts || text != w.text {
			t.Errorf("got %d %q %v, want %d %q", ts, text, err, w.ts, w.text)
		}
	}
	whole := []byte{1, 0, 1, 0xff, 0xff, 0xff, 0, 0, 6, 8, 0, 0, 0, 0, 0, 0, 0, 9, 'a', 'b', 'c', 'd', 0xc1, 0, 1, 0, 0, 0, 9, 'e', 'f'}
	if _, next := read(whole...); true {
		if ts, text, err := next(); ts != 9 || text != "abcdef" || err != nil {
			t.Errorf("a split message with a long timestamp: %d %q %v", ts, text, err)
		}
	}
	for cut := range whole {
		if _, next := read(whole[:cut]...); true {
			if _, _, err := next(); err == nil {
				t.Errorf("a message cut after %d bytes was accepted", cut)
			}
		}
	}
	for _, start := range []byte{0x41, 0x81} {
		_, next := read(1, 0, 1, 0, 0, 1, 0, 0, 0, 8, 0, 0, 0, 0, start, 0, 1, 0)
		if _, _, err := next(); err != nil {
			t.Error(err)
		}
		if _, _, err := next(); err == nil {
			t.Errorf("a cut header %#x was accepted", start)
		}
	}
	for _, short := range [][]byte{{0}, {0, 1, 0, 0, 0, 0, 0, 0, 8, 0, 0, 0, 0, 0x40}} {
		_, next := read(short...)
		if _, _, err := next(); len(short) == 1 && err == nil {
			t.Error("half a chunk id was accepted")
		}
		if _, _, err := next(); err == nil {
			t.Error("a cut header was accepted")
		}
	}
	var sent bytes.Buffer
	writer, reader := net.Pipe()
	done := make(chan struct{})
	go func() { io.Copy(&sent, reader); close(done) }()
	long := bytes.Repeat([]byte("x"), rtmpChunkOutBytes+1)
	if err := (&rtmpConn{nc: writer}).send(rtmpCommandStream, rtmpCommandAMF0, 0, 0, long); err != nil {
		t.Error(err)
	}
	writer.Close()
	<-done
	back := &rtmpConn{br: bufio.NewReader(&sent), inChunk: rtmpChunkOutBytes, chunks: map[uint32]*rtmpChunkState{}}
	if _, _, _, msg, err := back.readMessage(); err != nil || !bytes.Equal(msg, long) {
		t.Errorf("a long message came back with %d bytes: %v", len(msg), err)
	}
	c, next := read(3, 0, 0, 0, 0, 0, 1, 8, 0, 0, 0, 0, 'x')
	c.received = rtmpWindowBytes
	if _, _, err := next(); err != nil || c.acked == 0 {
		t.Errorf("received data is not acknowledged: %d %v", c.acked, err)
	}
}

func TestRTMPServerLimitsAndCloses(t *testing.T) {
	srv, _, addr := startRTMP(t, func(s *RTMPServer) { s.MaxConns = 1 })
	first := dialRTMP(t, addr)
	extra, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer extra.Close()
	extra.SetReadDeadline(time.Now().Add(5 * time.Second))
	if _, err := extra.Read(make([]byte, 1)); err == nil || strings.Contains(err.Error(), "timeout") {
		t.Errorf("a connection over the limit was kept: %v", err)
	}
	srv.Close()
	if !first.ended() {
		t.Error("closing the server left a connection open")
	}
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	if err := srv.Serve(ln); !errors.Is(err, net.ErrClosed) {
		t.Errorf("a closed server accepts again: %v", err)
	}
}

func TestAMFValues(t *testing.T) {
	object := amfObject{"b": true, "a": "text", "n": 2.5, "none": nil, "sub": amfObject{"off": false}}
	got, err := amfDecode(amfEncode("name", 3, object, amfUndefined{}, struct{}{}))
	if err != nil || !reflect.DeepEqual(got, []any{"name", 3.0, object, amfUndefined{}, nil}) {
		t.Fatalf("round trip gave %#v %v", got, err)
	}
	list := append([]byte{10, 0, 0, 0, 2}, amfEncode("x", 1)...)
	date := append([]byte{amfDate}, append(amfEncode(5.0)[1:], 0, 0)...)
	typed := append([]byte{8, 0, 0, 0, 1}, amfEncode(amfObject{"k": "v"})[1:]...)
	long := []byte{amfLongString, 0, 0, 0, 2, 'h', 'i'}
	for _, c := range []struct {
		raw  []byte
		want any
	}{{list, []any{"x", 1.0}}, {date, 5.0}, {typed, amfObject{"k": "v"}}, {long, "hi"}} {
		if got, err := amfDecode(c.raw); err != nil || !reflect.DeepEqual(got, []any{c.want}) {
			t.Errorf("%v decoded to %#v %v", c.raw, got, err)
		}
		for cut := 1; cut < len(c.raw); cut++ {
			if _, err := amfDecode(c.raw[:cut]); err == nil {
				t.Errorf("%v cut after %d bytes was accepted", c.raw, cut)
			}
		}
	}
	deep := bytes.Repeat([]byte{10, 0, 0, 0, 1}, 40)
	for _, raw := range [][]byte{{0}, {1}, {2}, {2, 0, 9, 'x'}, {3, 0, 1, 'k'}, {0x7f}, deep, {amfLongString, 0xff, 0xff, 0xff, 0xff}} {
		if _, err := amfDecode(raw); err == nil {
			t.Errorf("%v was accepted", raw)
		}
	}
}

func TestCodecSetupParsing(t *testing.T) {
	setup := avcSetup()[5:]
	if v, err := parseAVCConfig(setup); err != nil || !bytes.Equal(v.sps, testSPS) || !bytes.Equal(v.pps, testPPS) {
		t.Fatalf("setup parsed to %+v %v", v, err)
	}
	for cut := range setup {
		if _, err := parseAVCConfig(setup[:cut]); err == nil {
			t.Errorf("a setup cut after %d bytes was accepted", cut)
		}
	}
	if _, err := parseAVCConfig([]byte{1, 0, 0, 0, 0xff, 0xe0, 0, 0}); err == nil {
		t.Error("a setup without parameter sets was accepted")
	}
	if a, err := parseAACConfig([]byte{0x11, 0x80}); err != nil || a.rate != 48000 || a.channels != 2 {
		t.Errorf("AAC setup parsed to %+v %v", a, err)
	}
	if _, err := parseAACConfig([]byte{1}); err == nil {
		t.Error("a short AAC setup was accepted")
	}
}
