package quic

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/binary"
	"errors"
	"net"
	"testing"
	"time"
)

func TestNumbersOfEveryLengthAreReadBack(t *testing.T) {
	for v, length := range map[uint64]int{0: 1, 63: 1, 64: 2, 16383: 2, 16384: 4, 1<<30 - 1: 4, 1 << 30: 8, 1<<62 - 1: 8} {
		b := appendVarint(nil, v)
		if got, n := readVarint(b); got != v || n != length || varintLen(v) != length {
			t.Errorf("%d was read as %d from %d bytes", v, got, n)
		}
		if _, n := readVarint(b[:length-1]); n != 0 {
			t.Errorf("%d was read from a cut number", v)
		}
	}
}

// everyFrame holds one frame of each type as it is sent.
func everyFrame() [][]byte {
	number := func(b []byte, values ...uint64) []byte {
		for _, v := range values {
			b = appendVarint(b, v)
		}
		return b
	}
	id := append(number(nil, frNewConnectionID, 1, 0), 4, 1, 2, 3, 4)
	return [][]byte{
		{frPing},
		number(nil, frAck, 30, 0, 1, 2, 3, 4),
		number(nil, frAckECN, 9, 0, 0, 9, 1, 2, 3),
		number(nil, frResetStream, 0, 7, 100),
		number(nil, frStopSending, 0, 7),
		appendCrypto(nil, 3, []byte("crypto")),
		append(number(nil, frNewToken, 5), "token"...),
		appendStream(nil, 0, 0, []byte("start"), false),
		appendStream(nil, 0, 5, []byte("end"), true),
		number(nil, frMaxData, 70000),
		number(nil, frMaxStreamData, 0, 70000),
		number(nil, frMaxStreamsBidi, 2),
		number(nil, frMaxStreamsUni, 2),
		number(nil, frDataBlocked, 2),
		number(nil, frStreamBlocked, 0, 2),
		number(nil, frStreamsBlockedB, 2),
		number(nil, frStreamsBlockedU, 2),
		append(id, make([]byte, 16)...),
		number(nil, frRetireConnID, 1),
		append([]byte{frPathChallenge}, "12345678"...),
		append([]byte{frPathResponse}, "12345678"...),
		appendConnClose(nil, 0, "bye"),
		append(number(nil, frConnClose, 1, 2, 3), "bye"...),
		{frHandshakeDone},
	}
}

func TestEveryFrameIsReadAndCutOnesAreRefused(t *testing.T) {
	all := everyFrame()
	frames, err := parseFrames(bytes.Join(append([][]byte{{0, 0, 0}}, all...), []byte{0}))
	if err != nil || len(frames) != len(all) {
		t.Fatalf("%d of %d frames were read, %v", len(frames), len(all), err)
	}
	for _, b := range all {
		for cut := 1; cut < len(b); cut++ {
			if frames, err := parseFrames(b[:cut]); err == nil {
				t.Errorf("%x cut to %d bytes was read as %+v", b, cut, frames)
			}
		}
	}
	rest, err := parseFrames([]byte{frStream, 0, 'a', 'b'})
	if err != nil || string(rest[0].data) != "ab" {
		t.Errorf("a stream frame without a length: %+v, %v", rest, err)
	}
}

func TestImpossibleAckRangesAreRefused(t *testing.T) {
	for _, b := range [][]byte{{frAck, 1, 0, 0, 2}, {frAck, 5, 0, 1, 0, 4, 0}, {frAck, 5, 0, 1, 0, 0, 9}, {0x40, 0x64}} {
		if frames, err := parseFrames(b); err == nil {
			t.Errorf("%x was read as %+v", b, frames)
		}
	}
}

func TestCutPacketHeadersAreRefused(t *testing.T) {
	dcid, scid := randomCID(), randomCID()
	hdr := longHeader(ptInitial, dcid, scid, []byte("token"), 1, 100)
	whole := append(bytes.Clone(hdr), make([]byte, 116)...)
	h, err := parseHeader(whole, cidLen)
	if err != nil || string(h.token) != "token" || !bytes.Equal(h.scid, scid) || h.end != len(whole) {
		t.Fatalf("read %+v, %v", h, err)
	}
	for cut := range len(whole) {
		if h, err := parseHeader(whole[:cut], cidLen); err == nil {
			t.Fatalf("a header cut to %d bytes was read as %+v", cut, h)
		}
	}
	if _, err := parseHeader([]byte{0x40, 1}, cidLen); err == nil {
		t.Error("a cut short header was read")
	}
	const huge = 1<<62 - 1
	for _, value := range []uint64{1 << 31, 1<<32 - 1, 3 << 30, huge} {
		start := append([]byte{0xc0, 0, 0, 0, 1, 0, 0}, appendVarint(nil, value)...)
		noToken := append([]byte{0xe0, 0, 0, 0, 1, 0, 0}, appendVarint(nil, value)...)
		for _, b := range [][]byte{start, noToken} {
			if h, err := parseHeader(append(b, make([]byte, 50)...), cidLen); err == nil {
				t.Errorf("a length of %d was accepted as %+v", value, h)
			}
		}
	}
	for _, first := range []byte{0xf0, 0x80} {
		version := byte(1)
		if first == 0x80 {
			version = 0
		}
		if h, err := parseHeader([]byte{first, 0, 0, 0, version, 0, 0, 9}, cidLen); err != nil || h.end != 8 {
			t.Errorf("a packet without a length gave %+v, %v", h, err)
		}
	}
	if _, _, _, err := unprotect(nil, make([]byte, 5), header{pnOffset: 1, end: 5}, 0); err == nil {
		t.Error("a packet too short to be sealed was opened")
	}
}

func TestPacketNumbersNearAWindowEdge(t *testing.T) {
	for _, c := range []struct {
		largest   int64
		truncated uint64
		want      uint64
	}{{0xff, 0x01, 0x101}, {0x100, 0xff, 0xff}, {-1, 0, 0}} {
		if got := decodePN(c.largest, c.truncated, 1); got != c.want {
			t.Errorf("after %#x the number %#x is %#x, want %#x", c.largest, c.truncated, got, c.want)
		}
	}
}

func TestAnUnknownVersionIsToldTheRightOne(t *testing.T) {
	srvCert, _, _ := testPKI(t)
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	l := Listen(pc, &tls.Config{Certificates: []tls.Certificate{srvCert}}, testWait)
	defer l.Close()
	c, err := net.Dial("udp", l.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	hello := func(version uint32, size int) []byte {
		b := binary.BigEndian.AppendUint32([]byte{0xc0}, version)
		b = append(b, 8)
		b = append(b, "serverid"...)
		b = append(b, 3)
		b = append(b, "cli"...)
		return append(b, make([]byte, size-len(b))...)
	}
	for _, unanswered := range [][]byte{hello(0, minInitial), hello(77, minInitial-1), hello(77, minInitial)} {
		if _, err := c.Write(unanswered); err != nil {
			t.Fatal(err)
		}
	}
	c.SetReadDeadline(time.Now().Add(testWait))
	answer := make([]byte, 100)
	n, err := c.Read(answer)
	if err != nil {
		t.Fatal(err)
	}
	want := append([]byte{0, 0, 0, 0, 3}, "cli\x08serverid\x00\x00\x00\x01"...)
	if answer[0]&0x80 == 0 || !bytes.Equal(answer[1:n], want) {
		t.Errorf("answered %x, want %x", answer[1:n], want)
	}
	c.SetReadDeadline(time.Now().Add(100 * time.Millisecond))
	if n, err := c.Read(answer); err == nil {
		t.Errorf("a packet that needs no answer got %d bytes", n)
	}
	if l.Conns() != 0 {
		t.Errorf("%d connections were opened", l.Conns())
	}
}

func TestTheConfigurationIsChosenForEachClient(t *testing.T) {
	srvCert, _, pool := testPKI(t)
	refused := errors.New("not today")
	chosen := &tls.Config{Certificates: []tls.Certificate{srvCert}}
	for name, c := range map[string]struct {
		config *tls.Config
		err    error
		fails  bool
	}{"another one": {chosen, nil, false}, "the usual one": {nil, nil, false}, "none": {nil, refused, true}} {
		pc, err := net.ListenPacket("udp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		l := Listen(pc, &tls.Config{Certificates: []tls.Certificate{srvCert}, GetConfigForClient: func(*tls.ClientHelloInfo) (*tls.Config, error) { return c.config, c.err }}, testWait)
		ctx, cancel := context.WithTimeout(t.Context(), testWait)
		st, err := Dial(ctx, l.Addr().String(), &tls.Config{RootCAs: pool, ServerName: "localhost"}, testWait)
		if (err != nil) != c.fails {
			t.Errorf("with %s: %v", name, err)
		}
		if st != nil {
			st.Conn().Close()
		}
		cancel()
		l.Close()
		if _, err := l.Accept(); !errors.Is(err, net.ErrClosed) {
			t.Errorf("a closed listener gave %v", err)
		}
	}
}

func TestDialingFailsWithAReason(t *testing.T) {
	srvCert, _, _ := testPKI(t)
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	silent, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer silent.Close()
	l := Listen(pc, &tls.Config{Certificates: []tls.Certificate{srvCert}}, testWait)
	defer l.Close()
	stranger := &tls.Config{RootCAs: x509.NewCertPool(), ServerName: "localhost"}
	ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer cancel()
	if _, err := Dial(t.Context(), "no port", stranger, 0); err == nil {
		t.Error("an address without a port was dialed")
	}
	var unknown *tls.CertificateVerificationError
	if _, err := Dial(t.Context(), l.Addr().String(), stranger, testWait); !errors.As(err, &unknown) {
		t.Errorf("a server with an unknown certificate gave %v", err)
	}
	if _, err := Dial(ctx, silent.LocalAddr().String(), stranger, testWait); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("a server that does not answer gave %v", err)
	}
}

func TestAClientMayChangeItsAddress(t *testing.T) {
	client, server := pair(t, direct)
	moved, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer moved.Close()
	c := client.c
	// The client sends nothing from its old address while it is locked.
	c.mu.Lock()
	defer c.mu.Unlock()
	s := c.spaces[spApp]
	pn := s.nextPN + 1
	packet := seal(s.tx, shortHeader(c.peerCID, pn, c.keyPhase), pn, appendStream(nil, 0, 5, []byte("moved"), false), true)
	if _, err := moved.WriteTo(packet, c.addr); err != nil {
		t.Fatal(err)
	}
	receive(t, server, "moved")
	if server.RemoteAddr().String() != moved.LocalAddr().String() {
		t.Errorf("the server still answers %v", server.RemoteAddr())
	}
}
