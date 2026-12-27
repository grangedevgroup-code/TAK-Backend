package media

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/memory"
)

func nal(kind byte, size int) []byte {
	return append([]byte{kind | 0x60}, bytes.Repeat([]byte{0x55}, size)...)
}

func TestTransportStreamRoundTrip(t *testing.T) {
	m := NewTSMuxer()
	frame, note := nal(nalIDR, 3000), []byte("metadata")
	stream := append([]byte{1, 2, 3}, m.Tables()...)
	stream = append(stream, m.Video(1<<32+90000, [][]byte{testSPS, testPPS, frame})...)
	stream = append(stream, m.KLV(5, note)...)
	stream = append(stream, m.Video(93000, [][]byte{nal(1, 10)})...)
	type unit struct {
		pts  int64
		data []byte
	}
	var video, klv []unit
	d := NewTSDemuxer()
	d.OnVideo = func(pts int64, b []byte) { video = append(video, unit{pts, bytes.Clone(b)}) }
	d.OnKLV = func(pts int64, b []byte) { klv = append(klv, unit{pts, bytes.Clone(b)}) }
	const pieceBytes = 101
	for len(stream) > 0 {
		n := min(len(stream), pieceBytes)
		d.Write(stream[:n])
		stream = stream[n:]
	}
	d.Flush()
	if len(video) != 2 || video[0].pts != 1<<32+90000 || video[1].pts != 93000 {
		t.Fatalf("got %d video units", len(video))
	}
	if parts := SplitAnnexB(video[0].data); len(parts) != 4 || !bytes.Equal(parts[3], frame) {
		t.Errorf("the frame came back in %d parts", len(parts))
	}
	if len(klv) != 1 || klv[0].pts != 5 || !bytes.Equal(klv[0].data, note) {
		t.Errorf("metadata came back as %+v", klv)
	}
}

func TestBrokenTransportStreamsAreIgnored(t *testing.T) {
	d := NewTSDemuxer()
	d.OnVideo = func(int64, []byte) { t.Error("broken data became video") }
	packet := func(pid int, start bool, control byte, payload ...byte) []byte {
		p := bytes.Repeat([]byte{0xff}, tsPacketSize)
		p[0], p[1], p[2], p[3] = tsSyncByte, byte(pid>>8), byte(pid), control
		if start {
			p[1] |= 0x40
		}
		copy(p[4:], payload)
		return p
	}
	d.Write(bytes.Repeat([]byte{0}, 2*tsPacketSize))
	for _, p := range [][]byte{
		packet(0, true, 0x20), packet(0, true, 0x30, 200), packet(0, false, 0x10), packet(0, true, 0x10, 250),
		packet(0, true, 0x10, 181, 0, 0, 0), packet(0, true, 0x10, 0, 0, 0xb0, 3), packet(0, true, 0x10, 0, 7, 0xb0, 13),
		packet(0, true, 0x10, 0, 0, 0xb0, 13, 0, 1, 0xc1, 0, 0, 0, 0, 0, 0), packet(9, true, 0x10),
	} {
		d.Write(p)
	}
	d.pmtPID = tsPMTPID
	d.Write(packet(tsPMTPID, true, 0x10, 0, 9, 0xb0, 13))
	d.Write(packet(tsPMTPID, true, 0x10, 0, pmtTableID, 0xb0, 26, 0, 1, 0xc1, 0, 0, 0, 0, 0, 0, tsStreamPrivPS, 0, 9, 0, 3, 5, 9, 0, tsStreamPrivPS, 0, 8, 0, 0))
	if len(d.kinds) != 0 || d.pmtPID != tsPMTPID {
		t.Errorf("broken tables were used: %v", d.kinds)
	}
	d.kinds[tsVideoPID] = tsStreamH264
	for _, pes := range [][]byte{{1, 2, 3}, {0, 0, 1, 0xe0, 0, 3, 0x80, 0, 200}} {
		d.Write(packet(tsVideoPID, true, 0x10, pes...))
		d.Flush()
	}
	plain := NewTSDemuxer()
	plain.kinds[1] = tsStreamKLV
	var got []byte
	plain.OnKLV = func(pts int64, b []byte) { got = bytes.Clone(b) }
	plain.Write(packet(1, true, 0x10, 0, 0, 1, 0xbf, 0, 3, 'k', 'l', 'v'))
	if string(got) != "klv" {
		t.Errorf("a stream without timestamps gave %q", got)
	}
}

func TestVideoFromUDP(t *testing.T) {
	port := freeUDPPair(t)
	reg := NewRegistry()
	metadata := make(chan string, 100)
	reg.OnMetadata = func(st *Stream, b []byte) {
		if len(metadata) < cap(metadata) {
			metadata <- st.Name + ":" + string(b[:min(4, len(b))])
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	address := fmt.Sprintf("udp://127.0.0.1:%d", port)
	ended := make(chan error, 1)
	go func() { ended <- PullTS(ctx, address, reg, "uas/one", "pilot") }()
	out, err := net.Dial("udp", strings.TrimPrefix(address, "udp://"))
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()
	m := NewTSMuxer()
	var seq uint16
	send := func(data []byte) {
		for len(data) > 0 {
			n := min(len(data), 7*tsPacketSize)
			pkt := data[:n]
			if seq%2 == 0 {
				pkt = MarshalRTP(RTPHeader{PayloadType: staticMP2T, Seq: seq}, pkt)
			}
			seq++
			out.Write(pkt)
			data = data[n:]
		}
	}
	long := bytes.Repeat([]byte("long"), 600)
	deadline := time.Now().Add(10 * time.Second)
	var st *Stream
	pts := int64(0)
	feed := func() {
		pts += 3000
		send(m.Tables())
		send(m.KLV(pts, []byte("early")))
		send(m.Video(pts, [][]byte{testSPS, testPPS, nal(nalIDR, 2000)}))
		send(m.Video(pts+1500, [][]byte{nal(nalIDR, 20)}))
		send(m.KLV(pts, long))
		time.Sleep(10 * time.Millisecond)
	}
	for st == nil {
		if time.Now().After(deadline) {
			t.Fatal("the stream never started")
		}
		feed()
		st, _ = reg.Get("uas/one")
	}
	sub, err := st.Subscribe(1000)
	if err != nil {
		t.Fatal(err)
	}
	feed()
	feed()
	tracks := map[int]int{}
	for p, ok := sub.Next(); ok; p, ok = sub.Next() {
		tracks[p.Track]++
	}
	if tracks[0] == 0 || tracks[1] == 0 {
		t.Errorf("packets per track: %v", tracks)
	}
	seen := map[string]bool{}
	for len(metadata) > 0 {
		seen[<-metadata] = true
	}
	if !seen["uas/one:earl"] || !seen["uas/one:long"] {
		t.Errorf("metadata: %v", seen)
	}
	cancel()
	if err := <-ended; err != nil {
		t.Errorf("stopping: %v", err)
	}
	if _, live := reg.Get("uas/one"); live {
		t.Error("the stream is still listed after its source stopped")
	}
	taken, _ := ParseSDP(testSDP())
	if _, err := reg.Publish("uas/one", taken, "other", "test"); err != nil {
		t.Fatal(err)
	}
	go func() { ended <- PullTS(context.Background(), address, reg, "uas/one", "pilot") }()
	for pulling := true; pulling; {
		feed()
		select {
		case err := <-ended:
			pulling = false
			if !errors.Is(err, ErrPathInUse) {
				t.Errorf("a path in use: %v", err)
			}
		default:
			if time.Now().After(deadline) {
				t.Fatal("a second source for the same path kept running")
			}
		}
	}
}

func TestUDPAddresses(t *testing.T) {
	if !IsTSURL("udp://0.0.0.0:5600") || !IsTSURL("RTP://239.1.1.1:5600") || IsTSURL("rtsp://host/a") || IsTSURL("://") {
		t.Error("transport stream addresses are not recognized")
	}
	for _, bad := range []string{"://", "udp://127.0.0.1", "udp://127.0.0.1:notaport", "udp://239.1.1.1:5600?iface=no-such-card"} {
		if err := PullTS(context.Background(), bad, NewRegistry(), "a", "b"); err == nil {
			t.Errorf("%s was accepted", bad)
		}
	}
	conn, err := listenTS(fmt.Sprintf("udp://239.255.77.77:%d", freeUDPPair(t)))
	if err != nil {
		t.Skip("this machine has no multicast route:", err)
	}
	conn.Close()
}

// rtspTalk writes raw requests and returns the status line of each answer.
type rtspTalk struct {
	t    *testing.T
	conn net.Conn
	br   *bufio.Reader
}

func talkRTSP(t *testing.T, addr string) *rtspTalk {
	t.Helper()
	conn, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	conn.SetDeadline(time.Now().Add(10 * time.Second))
	return &rtspTalk{t, conn, bufio.NewReaderSize(conn, 64<<10)}
}

func (c *rtspTalk) ask(line string, headers ...string) *Response {
	c.t.Helper()
	fmt.Fprintf(c.conn, "%s RTSP/1.0\r\nCSeq: 1\r\n%s\r\n\r\n", line, strings.Join(headers, "\r\n"))
	for {
		b, err := c.br.Peek(1)
		if err != nil {
			c.t.Fatalf("%s: %v", line, err)
		}
		if b[0] != '$' {
			break
		}
		hdr := make([]byte, 4)
		io.ReadFull(c.br, hdr)
		c.br.Discard(int(binary.BigEndian.Uint16(hdr[2:])))
	}
	resp, err := ReadResponse(c.br)
	if err != nil {
		c.t.Fatalf("%s: %v", line, err)
	}
	return resp
}

func (c *rtspTalk) expect(status int, line string, headers ...string) *Response {
	c.t.Helper()
	resp := c.ask(line, headers...)
	if resp.Status != status {
		c.t.Errorf("%s %v answered %d, want %d", line, headers, resp.Status, status)
	}
	return resp
}

func (c *rtspTalk) closed() bool {
	_, err := io.Copy(io.Discard, c.br)
	var timeout net.Error
	return !errors.As(err, &timeout) || !timeout.Timeout()
}

func TestRTSPRequestsOutOfOrder(t *testing.T) {
	_, reg, addr := startServer(t, nil, 0)
	desc, _ := ParseSDP(testSDP())
	st, err := reg.Publish("cam", desc, "pilot", "test")
	if err != nil {
		t.Fatal(err)
	}
	url := "rtsp://" + addr + "/cam"
	tcp := "Transport: RTP/AVP/TCP;unicast;interleaved=0-1"
	c := talkRTSP(t, addr)
	c.expect(405, "FLY "+url)
	c.expect(200, "OPTIONS "+url)
	c.expect(200, "GET_PARAMETER "+url)
	c.expect(400, "DESCRIBE rtsp://%zz")
	c.expect(404, "DESCRIBE rtsp://"+addr+"/nothing")
	c.expect(400, "ANNOUNCE rtsp://%zz")
	c.expect(400, "ANNOUNCE rtsp://"+addr+"/../x")
	c.expect(400, "ANNOUNCE rtsp://"+addr+"/new")
	c.expect(400, "SETUP rtsp://%zz", tcp)
	c.expect(461, "SETUP "+url, "Transport: RAW/RAW")
	c.expect(461, "SETUP "+url, "Transport: RTP/AVP;multicast")
	c.expect(461, "SETUP "+url, "Transport: RTP/AVP;client_port=5000-5001")
	c.expect(454, "SETUP "+url, tcp, "Session: unknown")
	c.expect(404, "SETUP rtsp://"+addr+"/nothing", tcp)
	for _, method := range []string{"PLAY", "RECORD", "PAUSE"} {
		c.expect(454, method+" "+url)
	}
	got := c.expect(200, "SETUP "+url, "Transport: RTP/AVP/TCP;unicast;interleaved=x")
	if !strings.Contains(got.Get("transport"), "interleaved=0-1") {
		t.Errorf("channels were not chosen: %s", got.Get("transport"))
	}
	id, _, _ := strings.Cut(got.Get("session"), ";")
	session := "Session: " + id
	c.expect(404, "SETUP "+url+"/trackID=9", tcp, session)
	c.expect(200, "PLAY "+url, session)
	c.expect(200, "PLAY "+url, session)
	c.expect(455, "SETUP "+url+"/trackID=0", tcp, session)
	if st.Readers() != 1 {
		t.Errorf("%d readers while playing", st.Readers())
	}
	if n := reg.List(); len(n) != 1 || n[0] != st {
		t.Errorf("listed streams: %v", n)
	}
	st.Write(Packet{Track: 0, RTCP: true, Data: []byte("report")})
	st.Write(Packet{Track: 5, Data: []byte("other track")})
	c.expect(200, "GET_PARAMETER "+url, session)
	c.expect(200, "PAUSE "+url, session)
	if st.Readers() != 0 {
		t.Errorf("%d readers while paused", st.Readers())
	}
	c.expect(200, "TEARDOWN "+url, session)
	empty := talkRTSP(t, addr)
	reg.CloseAll()
	empty.expect(404, "DESCRIBE "+url)
	full := talkRTSP(t, addr)
	if _, err := reg.Publish("cam", desc, "pilot", "test"); err != nil {
		t.Fatal(err)
	}
	for range maxSessionsPerConn {
		full.expect(200, "SETUP "+url, tcp)
	}
	full.expect(453, "SETUP "+url, tcp)
}

func TestRTSPBrokenConnectionsAreClosed(t *testing.T) {
	_, _, addr := startServer(t, nil, 0)
	long := strings.Repeat("x", maxRTSPHeaderBytes+10)
	for name, raw := range map[string]string{
		"an endless line":     "OPTIONS " + long,
		"endless headers":     "OPTIONS * RTSP/1.0\r\n" + strings.Repeat("A: "+strings.Repeat("b", 1000)+"\r\n", 70),
		"another protocol":    "GET / HTTP/1.1\r\n\r\n",
		"a bad body length":   "ANNOUNCE rtsp://h/a RTSP/1.0\r\nContent-Length: -5\r\n\r\n",
		"a huge body":         "ANNOUNCE rtsp://h/a RTSP/1.0\r\nContent-Length: 99999999\r\n\r\n",
		"a cut packet header": "$\x00",
		"a cut packet":        "$\x00\x00\x09abc",
	} {
		c := talkRTSP(t, addr)
		io.WriteString(c.conn, raw)
		if strings.HasPrefix(raw, "$") {
			c.conn.(*net.TCPConn).CloseWrite()
		}
		if !c.closed() {
			t.Errorf("%s did not close the connection", name)
		}
	}
}

func TestRTSPPublishOverUDP(t *testing.T) {
	port := freeUDPPair(t)
	srv, reg, addr := startServer(t, nil, port)
	c := talkRTSP(t, addr)
	url := "rtsp://" + addr + "/drone"
	body := string(testSDP())
	fmt.Fprintf(c.conn, "ANNOUNCE %s RTSP/1.0\r\nCSeq: 1\r\nContent-Length: %d\r\n\r\n%s", url, len(body), body)
	if resp, err := ReadResponse(c.br); err != nil || resp.Status != 200 {
		t.Fatalf("announce: %v %v", resp, err)
	}
	mine := freeUDPPair(t)
	rtp, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: mine})
	if err != nil {
		t.Fatal(err)
	}
	defer rtp.Close()
	c.expect(461, "SETUP "+url+"/streamid=0", "Transport: RTP/AVP;unicast;client_port=0-1")
	probe := c.expect(200, "SETUP "+url+"/streamid=0", fmt.Sprintf("Transport: RTP/AVP;unicast;client_port=%d;mode=record", mine))
	id, _, _ := strings.Cut(probe.Get("session"), ";")
	c.expect(200, "RECORD "+url, "Session: "+id)
	st := waitStream(t, reg, "drone")
	sub, _ := st.Subscribe(10)
	stranger, _ := net.Dial("udp", fmt.Sprintf("127.0.0.1:%d", port))
	defer stranger.Close()
	stranger.Write([]byte("not from the publisher"))
	rtp.WriteToUDP([]byte("frame"), &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: port})
	select {
	case <-sub.Ready():
		p, _ := sub.Next()
		if string(p.Data) != "frame" || p.RTCP {
			t.Errorf("received %+v", p)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the frame never arrived")
	}
	c.expect(455, "SETUP "+url+"/streamid=0", "Transport: RTP/AVP/TCP;interleaved=0-1", "Session: "+id)
	c.expect(200, "TEARDOWN "+url, "Session: "+id)
	srv.mu.Lock()
	left := len(srv.udpPubs)
	srv.mu.Unlock()
	if left != 0 {
		t.Errorf("%d addresses may still publish", left)
	}
	for _, bad := range []int{port + 1, port} {
		if err := NewServer(reg, nil).ListenUDP("127.0.0.1", bad); err == nil {
			t.Errorf("port %d was accepted", bad)
		}
	}
	if err := NewServer(reg, nil).ListenUDP("127.0.0.1", 0); err != nil {
		t.Errorf("UDP turned off: %v", err)
	}
}

func TestRTSPServerRefusals(t *testing.T) {
	srv, reg, addr := startServer(t, func(user, pass string, publish bool, path, remote string) (Access, error) {
		return Access{}, ErrForbidden
	}, 0)
	desc, _ := ParseSDP(testSDP())
	if _, err := reg.Publish("cam", desc, "pilot", "test"); err != nil {
		t.Fatal(err)
	}
	c := talkRTSP(t, addr)
	c.expect(403, "DESCRIBE rtsp://"+addr+"/cam", "Authorization: Basic !!!")
	c.expect(403, "SETUP rtsp://"+addr+"/cam", "Transport: RTP/AVP/TCP;interleaved=0-1")
	srv.Close()
	limited := NewServer(reg, nil)
	limited.MaxConns = 1
	busy, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go limited.Serve(busy)
	defer limited.Close()
	talkRTSP(t, busy.Addr().String()).expect(200, "OPTIONS *")
	if extra := talkRTSP(t, busy.Addr().String()); !extra.closed() {
		t.Error("a connection over the limit was kept")
	}
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	if err := srv.Serve(ln); !errors.Is(err, net.ErrClosed) {
		t.Errorf("a closed server accepts again: %v", err)
	}
}

func TestRTSPDescribeAndRecordNeedTheRightState(t *testing.T) {
	_, reg, addr := startServer(t, nil, 0)
	first, second := talkRTSP(t, addr), talkRTSP(t, addr)
	url, body := "rtsp://"+addr+"/twin", string(testSDP())
	var ids []string
	for _, c := range []*rtspTalk{first, second} {
		fmt.Fprintf(c.conn, "ANNOUNCE %s RTSP/1.0\r\nCSeq: 1\r\nContent-Length: %d\r\n\r\n%s", url, len(body), body)
		if resp, err := ReadResponse(c.br); err != nil || resp.Status != 200 {
			t.Fatalf("announce: %v %v", resp, err)
		}
		setup := c.expect(200, "SETUP "+url+"/streamid=0", "Transport: RTP/AVP/TCP;interleaved=0-1")
		id, _, _ := strings.Cut(setup.Get("session"), ";")
		ids = append(ids, id)
	}
	early := talkRTSP(t, addr)
	early.expect(454, "RECORD "+url)
	first.expect(454, "PLAY "+url, "Session: "+ids[0])
	first.expect(200, "RECORD "+url, "Session: "+ids[0])
	second.expect(453, "RECORD "+url, "Session: "+ids[1])
	third := talkRTSP(t, addr)
	fmt.Fprintf(third.conn, "ANNOUNCE %s RTSP/1.0\r\nCSeq: 1\r\nContent-Length: %d\r\n\r\n%s", url, len(body), body)
	if resp, err := ReadResponse(third.br); err != nil || resp.Status != 453 {
		t.Errorf("announcing a path in use: %v %v", resp, err)
	}
	if _, live := reg.Get("twin"); !live {
		t.Error("the first publisher lost its stream")
	}
}

// scriptedRTSP answers each request on one connection with the next reply.
func scriptedRTSP(t *testing.T, replies ...string) (string, func() []string) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	var mu sync.Mutex
	var asked []string
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		br := bufio.NewReader(conn)
		for _, reply := range replies {
			req, err := ReadRequest(br, nil)
			if err != nil {
				return
			}
			mu.Lock()
			asked = append(asked, req.Method+" "+req.URL+" "+req.Get("authorization"))
			mu.Unlock()
			io.WriteString(conn, reply)
		}
		io.Copy(io.Discard, br)
	}()
	return ln.Addr().String(), func() []string {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(asked)
	}
}

func TestRTSPClientAgainstOtherServers(t *testing.T) {
	const ok = "RTSP/1.0 200 OK\r\nCSeq: 1\r\n\r\n"
	dial := func(replies ...string) (*Client, func() []string) {
		addr, asked := scriptedRTSP(t, replies...)
		c, err := Dial(context.Background(), "rtsp://pilot:secret@"+addr+"/cam", nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.Close() })
		return c, asked
	}
	sdp := func(control string) string {
		return "v=0\r\nm=video 0 RTP/AVP 96\r\na=rtpmap:96 H264/90000\r\na=control:" + control + "\r\n"
	}
	describe := func(body string) string {
		return fmt.Sprintf("$\x00\x00\x03abcRTSP/1.0 200 OK\r\nContent-Length: %d\r\n\r\n%s", len(body), body)
	}
	challenge := "RTSP/1.0 401 No\r\nWWW-Authenticate: Digest realm=\"r\", nonce=\"n\", opaque=\"o\", qop=\"auth,auth-int\"\r\nWWW-Authenticate: Basic realm=\"r\"\r\nno colon here\r\n\r\n"
	c, asked := dial(challenge, ok, describe(sdp("rtsp://media.example/one")), ok, ok, ok)
	desc, err := c.Describe()
	if err != nil {
		t.Fatal(err)
	}
	if err := c.SetupPlay(desc); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	go func() { time.Sleep(50 * time.Millisecond); cancel() }()
	c.KeepAlive(ctx, 10*time.Millisecond)
	c.Close()
	c.KeepAlive(context.Background(), time.Millisecond)
	if got := strings.Join(asked(), "\n"); !strings.Contains(got, "qop=auth, nc=00000002") || !strings.Contains(got, `opaque="o"`) || !strings.Contains(got, "SETUP rtsp://media.example/one") {
		t.Errorf("requests:\n%s", got)
	}
	c, _ = dial(ok, describe(sdp("*")))
	if desc, err := c.Describe(); err != nil || c.trackURL(desc.Tracks[0]) != c.base {
		t.Errorf("a track without its own address: %v", err)
	}
	for name, replies := range map[string][]string{
		"no answer":           {},
		"refused twice":       {challenge, challenge, challenge},
		"unknown sign-in":     {"RTSP/1.0 401 No\r\nWWW-Authenticate: Other x\r\n\r\n", "RTSP/1.0 401 No\r\nWWW-Authenticate: Other x\r\n\r\n"},
		"not found":           {ok, "RTSP/1.0 404 Not Found\r\n\r\n"},
		"no media":            {ok, "RTSP/1.0 200 OK\r\nContent-Length: 5\r\n\r\nv=0\r\n"},
		"not RTSP":            {ok, "HTTP/1.1 200 OK\r\n\r\n"},
		"a bad status":        {ok, "RTSP/1.0 abc\r\n\r\n"},
		"a cut packet header": {ok, "$\x00"},
	} {
		c, _ := dial(replies...)
		if name == "no answer" || strings.HasPrefix(name, "a cut") {
			go func() { time.Sleep(200 * time.Millisecond); c.nc.(*net.TCPConn).CloseRead() }()
		}
		if _, err := c.Describe(); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	c, _ = dial(ok, "RTSP/1.0 461 No\r\n\r\n")
	if err := c.Announce(desc); err == nil {
		t.Error("a refused track was accepted")
	}
	c, _ = dial(ok + "$\x00\x00\x02hi" + ok + "$\x01\x00\x02yo" + "HTTP\r\n\r\n")
	if _, err := c.Do("OPTIONS", c.cleanURL(), nil, nil); err != nil {
		t.Fatal(err)
	}
	var packets []string
	if err := c.ReadPackets(5*time.Second, func(p Packet) { packets = append(packets, fmt.Sprint(string(p.Data), p.RTCP)) }); err == nil {
		t.Error("a broken answer between packets was accepted")
	}
	if strings.Join(packets, " ") != "hifalse yotrue" {
		t.Errorf("packets: %v", packets)
	}
	c, _ = dial("RTSP/1.0 461 No\r\n\r\n")
	if err := c.SetupPlay(desc); err == nil {
		t.Error("a refused track was played")
	}
}

func TestPullingAStream(t *testing.T) {
	_, reg, addr := startServer(t, nil, 0)
	pub := publish(t, "rtsp://"+addr+"/source", 0, 5*time.Millisecond)
	waitStream(t, reg, "source")
	if err := pub.WritePacket(Packet{RTCP: true, Data: []byte("report")}); err != nil {
		t.Error(err)
	}
	local := NewRegistry()
	started, stopped := make(chan string, 1), make(chan string, 1)
	local.OnPublish = func(s *Stream) { started <- s.Name }
	local.OnUnpublish = func(s *Stream) { stopped <- s.Name }
	ended := make(chan error, 1)
	go func() { ended <- Pull(context.Background(), "rtsp://"+addr+"/source", nil, local, "copy", "server") }()
	if name := <-started; name != "copy" {
		t.Errorf("started %s", name)
	}
	st, _ := local.Get("copy")
	for end := time.Now().Add(5 * time.Second); st.LastPacket().IsZero(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("nothing was copied")
		}
	}
	if err := Pull(context.Background(), "rtsp://"+addr+"/source", nil, local, "copy", "server"); !errors.Is(err, ErrPathInUse) {
		t.Errorf("a path in use: %v", err)
	}
	pub.Close()
	if err := <-ended; err == nil {
		t.Error("the end of the source was not reported")
	}
	if name := <-stopped; name != "copy" {
		t.Errorf("stopped %s", name)
	}
	for _, bad := range []string{"://", "http://" + addr + "/a", "rtsp://127.0.0.1:1/a", "rtsp://" + addr + "/missing"} {
		if err := Pull(context.Background(), bad, nil, local, "x", "server"); err == nil {
			t.Errorf("%s was accepted", bad)
		}
	}
	done, cancel := context.WithCancel(context.Background())
	cancel()
	for _, noPort := range []string{"rtsp://127.0.0.1/a", "rtsps://127.0.0.1/a"} {
		if _, err := Dial(done, noPort, nil); err == nil {
			t.Errorf("%s connected after it was canceled", noPort)
		}
	}
}

func TestRTSPOverTLS(t *testing.T) {
	web := httptest.NewUnstartedServer(nil)
	web.StartTLS()
	defer web.Close()
	addr := web.Listener.Addr().String()
	if _, err := Dial(context.Background(), "rtsps://"+addr+"/cam", nil); err == nil {
		t.Error("an unknown certificate was trusted")
	}
	c, err := Dial(context.Background(), "rtsps://"+addr+"/cam", tlsTrust(web))
	if err != nil {
		t.Fatal(err)
	}
	c.Close()
}

func TestStreamsAndTheirReaders(t *testing.T) {
	reg := NewRegistry()
	reg.MaxStreams = 1
	desc, _ := ParseSDP(testSDP())
	for _, bad := range []string{"", "a//b", "a b", strings.Repeat("x", maxPathChars+1)} {
		if _, err := reg.Publish(bad, desc, "", ""); err == nil {
			t.Errorf("path %q was accepted", bad)
		}
		if _, ok := reg.Get(bad); ok {
			t.Errorf("path %q was found", bad)
		}
	}
	st, err := reg.Publish("one", desc, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := reg.Publish("two", desc, "", ""); !errors.Is(err, ErrTooMany) {
		t.Errorf("over the limit: %v", err)
	}
	if !st.LastPacket().IsZero() {
		t.Error("a new stream already has a packet")
	}
	st.SetMeta("k", 1)
	if v, ok := st.Meta("k"); !ok || v != 1 {
		t.Error("stream details are lost")
	}
	slow, _ := st.Subscribe(1)
	st.Write(Packet{})
	st.Write(Packet{})
	if slow.Dropped.Load() != 1 || st.LastPacket().IsZero() {
		t.Error("a slow reader is not dropped from")
	}
	reg.Unpublish(st)
	reg.Unpublish(st)
	if _, err := st.Subscribe(1); !errors.Is(err, ErrNoStream) {
		t.Errorf("an ended stream accepts readers: %v", err)
	}
	if _, err := LiveFor(st); err == nil {
		t.Error("an ended stream can be watched")
	}
}

func TestSDPVariants(t *testing.T) {
	desc, err := ParseSDP([]byte("v=0\ns=A\nm=audio 0 RTP/AVP 0\nc=IN IP4 1.2.3.4\nb=AS:1\nm=audio 0 RTP/AVP 8\nm=audio 0 RTP/AVP 14\nm=video 0 RTP/AVP 26\nm=video 0 RTP/AVP 32\nm=video 0 RTP/AVP 33\nm=video 0 RTP/AVP 99\na=range:npt=0-\nm=audio 0 RTP/AVP 9\na=fmtp:9 sprop-parameter-sets=!!!\n"))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, track := range desc.Tracks {
		got = append(got, fmt.Sprintf("%s/%d", track.Codec, track.ClockRate))
	}
	if s := strings.Join(got, " "); s != "PCMU/8000 PCMA/8000 MPA/90000 JPEG/90000 MPV/90000 MP2T/90000 /90000 /8000" {
		t.Errorf("codecs: %s", s)
	}
	if sps, pps := desc.Tracks[7].H264Params(); sps != nil || pps != nil {
		t.Error("broken parameter sets were used")
	}
	text := string(desc.Marshal("two\r\nlines"))
	if !strings.Contains(text, "s=two  lines\r\n") || strings.Contains(text, "a=range") {
		t.Errorf("written as %s", text)
	}
	if h264Track(desc) != -1 {
		t.Error("found H.264 where there is none")
	}
	if _, err := LiveFor(&Stream{Desc: desc}); !errors.Is(err, ErrNoVideo) {
		t.Errorf("watching a stream without H.264: %v", err)
	}
	for _, bad := range []string{"m=video 0", "m=video 0 RTP/AVP x", "m=video 0 RTP/AVP 200", "v=0"} {
		if _, err := ParseSDP([]byte(bad)); err == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
	for in, want := range map[string][2]int{"5-9": {5, 9}, "5": {5, 6}, "5-x": {5, 6}, "x": {-1, -1}} {
		if a, b := parseRange(in); a != want[0] || b != want[1] {
			t.Errorf("range %s is %d-%d", in, a, b)
		}
	}
	if p, _ := urlPath("cam:one"); p != "one" {
		t.Errorf("a short address gave %q", p)
	}
	if hostOnly(&net.UnixAddr{Name: "sock"}) != "sock" {
		t.Error("an address without a port is lost")
	}
}

func TestRTPPackets(t *testing.T) {
	base := MarshalRTP(RTPHeader{PayloadType: 96}, []byte("data"))
	extended := append(append(bytes.Clone(base[:12]), 0, 0, 0, 1, 9, 9, 9, 9), "data"...)
	extended[0] |= 0x10
	padded := append(bytes.Clone(base), 0, 0, 3)
	padded[0] |= 0x20
	for _, pkt := range [][]byte{base, extended, padded} {
		if _, data, err := ParseRTP(pkt); err != nil || string(data) != "data" {
			t.Errorf("%x gave %q %v", pkt, data, err)
		}
	}
	sources := bytes.Clone(base[:12])
	sources[0] |= 3
	noPadding := bytes.Clone(base)
	noPadding[0] |= 0x20
	noPadding[len(noPadding)-1] = 0
	for _, pkt := range [][]byte{nil, {0x80}, sources, extended[:14], extended[:18], noPadding} {
		if _, _, err := ParseRTP(pkt); err == nil {
			t.Errorf("%x was accepted", pkt)
		}
	}
	k := &klvTrack{emit: func(_ *Stream, b []byte) {
		if string(b) != "onetwo" {
			t.Errorf("metadata joined as %q", b)
		}
	}}
	k.push(nil, []byte("short"))
	k.push(nil, MarshalRTP(RTPHeader{}, []byte("one")))
	k.push(nil, MarshalRTP(RTPHeader{Marker: true}, []byte("two")))
}

func TestLostAndPackedVideoPackets(t *testing.T) {
	var got []AccessUnit
	d := &H264Depacketizer{OnAU: func(au AccessUnit) { got = append(got, au) }}
	push := func(seq uint16, ts uint32, marker bool, payload ...byte) {
		d.Push(RTPHeader{Seq: seq, Timestamp: ts, Marker: marker}, payload)
	}
	push(1, 1, false)
	push(2, 1, true, nalSTAP, 0, 2, nalSPS, 1, 0, 2, nalIDR, 7, 0, 9, 1)
	push(3, 2, false, nalFUA)
	push(4, 2, false, nalFUA, 0x81, 1)
	push(6, 2, true, nalFUA, 0x41, 2)
	push(7, 3, false, 1, 5)
	push(8, 4, true, nalAUD, 0)
	push(9, 5, true, nalSTAP, 0, 0)
	if len(got) != 2 || !got[0].Key || len(got[0].NALUs) != 2 || got[1].Timestamp != 3 {
		t.Errorf("rebuilt %+v", got)
	}
	d.fu, d.fuOK = make([]byte, maxAUBytes), true
	push(10, 6, false, nalFUA, 0x01, 1)
	if d.fuOK {
		t.Error("an endless unit is still collected")
	}
}

type bitWriter struct{ bits []byte }

func (w *bitWriter) bit(values ...byte) *bitWriter { w.bits = append(w.bits, values...); return w }

func (w *bitWriter) ue(values ...uint) *bitWriter {
	for _, v := range values {
		text := fmt.Sprintf("%b", v+1)
		for range len(text) - 1 {
			w.bit(0)
		}
		for _, c := range text {
			w.bit(byte(c - '0'))
		}
	}
	return w
}

func (w *bitWriter) bytes() []byte {
	out := make([]byte, (len(w.bits)+7)/8)
	for i, b := range w.bits {
		out[i/8] |= b << (7 - i%8)
	}
	return out
}

func TestPictureSizes(t *testing.T) {
	size := func(w *bitWriter) *bitWriter { return w.ue(1).bit(0).ue(39, 29).bit(1).bit(0) }
	high := func(chroma uint) *bitWriter {
		w := new(bitWriter).ue(0, chroma)
		if chroma == 3 {
			w.bit(0)
		}
		return w.ue(0, 0).bit(0)
	}
	cases := map[string]struct {
		profile byte
		bits    *bitWriter
		w, h    int
	}{
		"baseline":      {66, size(new(bitWriter).ue(0, 0, 0, 0)).bit(0), 640, 480},
		"poc type 1":    {66, size(new(bitWriter).ue(0, 0, 1).bit(0).ue(1, 2, 1, 3)).bit(0), 640, 480},
		"interlaced":    {66, new(bitWriter).ue(0, 0, 2, 1).bit(0).ue(39, 14).bit(0, 0, 0).bit(0), 640, 480},
		"4:2:0 cropped": {100, size(high(1).bit(0).ue(0, 2)).bit(1).ue(1, 1, 1, 1), 636, 476},
		"gray cropped":  {100, size(high(0).bit(0).ue(0, 2)).bit(1).ue(1, 1, 1, 1), 638, 478},
		"4:2:2 cropped": {100, size(high(2).bit(0).ue(0, 2)).bit(1).ue(1, 1, 1, 1), 636, 478},
		"4:4:4 cropped": {100, size(high(3).bit(1).bit(1).ue(0, 0, 0, 16).bit(0, 0, 0, 0, 0, 1).ue(16).bit(0, 0, 0, 0, 0).ue(0, 2)).bit(1).ue(1, 1, 1, 1), 638, 476},
	}
	for name, c := range cases {
		sps := append([]byte{nalSPS, c.profile, 0, 30}, append(c.bits.bytes(), 0x80)...)
		info, err := ParseSPS(sps)
		if err != nil || info.Width != c.w || info.Height != c.h {
			t.Errorf("%s: %dx%d %v, want %dx%d", name, info.Width, info.Height, err, c.w, c.h)
		}
		for cut := range len(sps) - 3 {
			if _, err := ParseSPS(sps[:cut]); err == nil {
				t.Errorf("%s cut after %d bytes was accepted", name, cut)
			}
		}
	}
	for name, bits := range map[string]*bitWriter{
		"a huge number":     new(bitWriter).bit(make([]byte, 40)...),
		"too many frames":   new(bitWriter).ue(0, 0, 1).bit(0).ue(0, 0, 300),
		"cropped away":      size(new(bitWriter).ue(0, 0, 2)).bit(1).ue(500, 0, 0, 0),
		"too large a frame": new(bitWriter).ue(0, 0, 2, 1).bit(0).ue(5000, 1).bit(1, 0, 0),
	} {
		if _, err := ParseSPS(append([]byte{nalSPS, 66, 0, 30}, append(bits.bytes(), 0, 0, 0)...)); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	if got := unescapeRBSP([]byte{0, 0, 3, 1}); !bytes.Equal(got, []byte{0, 0, 1}) {
		t.Errorf("unescaped to %v", got)
	}
}

func TestWatchingALiveStream(t *testing.T) {
	desc, _ := ParseSDP([]byte("m=video 0 RTP/AVP 96\r\na=rtpmap:96 H264/90000\r\n"))
	reg := NewRegistry()
	st, err := reg.Publish("live", desc, "", "")
	if err != nil {
		t.Fatal(err)
	}
	l, err := LiveFor(st)
	if err != nil {
		t.Fatal(err)
	}
	if again, err := LiveFor(st); err != nil || again != l {
		t.Error("a second viewer started another copy")
	}
	if err := l.Wait(time.Millisecond); err == nil {
		t.Error("video was ready before any arrived")
	}
	if _, _, _, ok := l.Params(); ok {
		t.Error("the picture size is known before any video")
	}
	if _, ok := l.Segment(0); ok {
		t.Error("a segment exists before any video")
	}
	l.onAU(AccessUnit{NALUs: [][]byte{nal(1, 1)}})
	l.dep.SPS, l.dep.PPS = []byte{nalSPS}, testPPS
	l.onAU(AccessUnit{Key: true, NALUs: [][]byte{nal(nalIDR, 1)}})
	l.dep.SPS = testSPS
	early := l.Watch()
	const frame = 3000
	ts := uint32(0)
	add := func(key bool, step uint32) {
		kind := byte(1)
		if key {
			kind = nalIDR
		}
		ts += step
		l.onAU(AccessUnit{Timestamp: ts, Key: key, NALUs: [][]byte{nal(kind, 1)}})
	}
	add(true, 0)
	add(false, frame)
	add(false, 0)
	late := l.Watch()
	if early.Len() == 0 || late.Len() == 0 {
		t.Errorf("viewers have %d and %d parts", early.Len(), late.Len())
	}
	for range hlsKeep + 3 {
		add(true, 4*liveTimescale)
		add(false, frame)
	}
	if len(l.segs) != hlsKeep {
		t.Errorf("%d segments kept", len(l.segs))
	}
	l.mu.Lock()
	l.viewers[&LiveViewer{Queue: memory.NewQueue[*memory.Packet](memory.Waiting, 0), Done: make(chan struct{})}] = struct{}{}
	before := len(l.viewers)
	l.mu.Unlock()
	add(false, frame)
	if len(l.viewers) != before-1 {
		t.Error("a viewer that stopped reading is still served")
	}
	st.Write(Packet{RTCP: true})
	st.Write(Packet{Data: []byte("short")})
	reg.Unpublish(st)
	select {
	case <-early.Done:
	case <-time.After(5 * time.Second):
		t.Fatal("viewers were not told that the stream ended")
	}
	select {
	case <-l.Watch().Done:
	default:
		t.Error("an ended stream accepts viewers")
	}
	unseen, _ := reg.Publish("unseen", desc, "", "")
	w, err := LiveFor(unseen)
	if err != nil {
		t.Fatal(err)
	}
	go reg.Unpublish(unseen)
	if err := w.Wait(5 * time.Second); err == nil || !strings.Contains(err.Error(), "ended") {
		t.Errorf("waiting for a stream that ended: %v", err)
	}
}

func TestRecordingProblems(t *testing.T) {
	dir := t.TempDir()
	info, _ := ParseSPS(testSPS)
	path := filepath.Join(dir, "a", "clip.mp4")
	open := func() *MP4Writer {
		t.Helper()
		w, err := NewMP4Writer(path, testSPS, testPPS, info)
		if err != nil {
			t.Fatal(err)
		}
		return w
	}
	good := Fragment(1, 0, []Sample{{Data: []byte("frame"), Duration: liveTimescale, Key: true}})
	if err := open().Close(); err == nil {
		t.Error("an empty recording was saved")
	}
	w := open()
	for name, bad := range map[string][]byte{
		"a short large box":  {0, 0, 0, 1, 'm', 'o', 'o', 'f'},
		"a box past the end": {0, 0, 0, 99, 'm', 'o', 'o', 'f'},
		"data without sizes": append(append([]byte{0, 0, 0, 12}, "mdat"...), 1, 2, 3, 4),
		"a broken inner box": append(append([]byte{0, 0, 0, 16}, "moof"...), 0, 0, 0, 99, 't', 'r', 'a', 'f'),
	} {
		if err := w.WriteFragment(bad); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	large := append([]byte{0, 0, 0, 1}, "free\x00\x00\x00\x00\x00\x00\x00\x10"...)
	if err := w.WriteFragment(append(large, good...)); err != nil || w.Duration() != 1 {
		t.Errorf("a fragment after a large box: %v, %f seconds", err, w.Duration())
	}
	if err := w.Close(); err != nil {
		t.Error(err)
	}
	for cut := trunHeaderBytes; cut < trunHeaderBytes+6*trunFieldBytes; cut += trunFieldBytes {
		run := make([]byte, cut)
		run[2], run[3], run[7] = 0x0f, 0x05, 1
		if _, err := parseTrun(run); err == nil {
			t.Errorf("a run cut after %d bytes was accepted", cut)
		}
	}
	if samples, err := parseTrun([]byte{1}); samples != nil || err != nil {
		t.Error("an empty run was used")
	}
	w = open()
	w.data.Close()
	if err := w.WriteFragment(good); err == nil {
		t.Error("a failed write was not reported")
	}
	w = open()
	if err := w.WriteFragment(good); err != nil {
		t.Fatal(err)
	}
	w.data.Close()
	if err := w.Close(); err == nil {
		t.Error("a lost recording was reported as saved")
	}
	w = open()
	w.WriteFragment(good)
	w.data.WriteString("half a frame")
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if saved, err := os.ReadFile(path); err != nil || !bytes.HasSuffix(saved, []byte("frame")) || bytes.Contains(saved, []byte("half")) {
		t.Errorf("the file ends with %q, %v", saved[len(saved)-min(len(saved), 20):], err)
	}
	const day = 24 * 60 * 60 * liveTimescale
	w = open()
	w.total = day
	if long := append([]byte("\x01\x00\x00\x00"), cat(u64(0), u64(0), u32(liveTimescale), u64(day))...); !bytes.Contains(w.moov(0), long) {
		t.Error("a recording of a day does not carry its length")
	}
	w.Close()
	w = open()
	w.WriteFragment(good)
	w.path = filepath.Join(dir, "gone", "clip.mp4")
	if err := w.Close(); err == nil {
		t.Error("a missing folder was not reported")
	}
	blocked := filepath.Join(dir, "file")
	os.WriteFile(blocked, nil, 0o600)
	if _, err := NewMP4Writer(filepath.Join(blocked, "clip.mp4"), testSPS, testPPS, info); err == nil {
		t.Error("a recording was started inside a file")
	}
}

func tlsTrust(web *httptest.Server) *tls.Config {
	pool := x509.NewCertPool()
	pool.AddCert(web.Certificate())
	return &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}
}
