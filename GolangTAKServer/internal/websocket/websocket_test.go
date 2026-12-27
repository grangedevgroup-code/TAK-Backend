package websocket

import (
	"bytes"
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

func echoServer(t *testing.T) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := Accept(w, r, []string{"cot"})
		if err != nil {
			return
		}
		c.MaxMessage = 1 << 20
		defer c.CloseNow()
		for {
			op, msg, err := c.ReadMessage()
			if err != nil {
				return
			}
			if string(msg) == "close-me" {
				c.Close(CloseGoingAway, "bye")
				return
			}
			c.WriteMessage(op, msg)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestEchoRoundTripWithCotSubprotocol(t *testing.T) {
	srv := echoServer(t)
	url := "ws" + strings.TrimPrefix(srv.URL, "http")
	c, _, err := Dial(context.Background(), url+"/path?x=1", &DialOptions{Subprotocols: []string{"other", "cot"}})
	if err != nil {
		t.Fatal(err)
	}
	defer c.CloseNow()
	if c.Subprotocol() != "cot" {
		t.Fatalf("subprotocol %q", c.Subprotocol())
	}
	for _, size := range []int{0, 1, 125, 126, 65535, 65536, 300000} {
		payload := bytes.Repeat([]byte{byte(size)}, size)
		if err := c.WriteBinary(payload); err != nil {
			t.Fatal(err)
		}
		c.SetReadDeadline(time.Now().Add(5 * time.Second))
		op, got, err := c.ReadMessage()
		if err != nil || op != OpBinary || !bytes.Equal(got, payload) {
			t.Fatalf("size %d: op=%d err=%v len=%d", size, op, err, len(got))
		}
	}
	if err := c.WriteText("<event uid=\"a\"/>"); err != nil {
		t.Fatal(err)
	}
	if op, got, _ := c.ReadMessage(); op != OpText || string(got) != "<event uid=\"a\"/>" {
		t.Fatal("text echo")
	}
	if err := c.Ping([]byte("p")); err != nil {
		t.Fatal(err)
	}
	c.WriteText("still alive")
	if _, got, _ := c.ReadMessage(); string(got) != "still alive" {
		t.Fatal("after ping")
	}
	c.writeFrameRaw(t, OpText, false, []byte("frag-"))
	c.writeFrameRaw(t, OpPing, true, []byte("mid"))
	c.writeFrameRaw(t, OpContinuation, true, []byte("ment"))
	if _, got, err := c.ReadMessage(); err != nil || string(got) != "frag-ment" {
		t.Fatalf("fragmented: %q %v", got, err)
	}
	c.WriteText("close-me")
	_, _, err = c.ReadMessage()
	var ce *CloseError
	if !errors.As(err, &ce) || ce.Code != CloseGoingAway || ce.Reason != "bye" {
		t.Fatalf("close: %v", err)
	}
}

func (c *Conn) writeFrameRaw(t *testing.T, op int, fin bool, payload []byte) {
	t.Helper()
	b0 := byte(op)
	if fin {
		b0 |= 0x80
	}
	key := []byte{1, 2, 3, 4}
	out := []byte{b0, 0x80 | byte(len(payload))}
	out = append(out, key...)
	for i, p := range payload {
		out = append(out, p^key[i&3])
	}
	if _, err := c.conn.Write(out); err != nil {
		t.Fatal(err)
	}
}

func TestLimitAndBadHandshake(t *testing.T) {
	srv := echoServer(t)
	url := "ws" + strings.TrimPrefix(srv.URL, "http")
	c, _, err := Dial(context.Background(), url, nil)
	if err != nil {
		t.Fatal(err)
	}
	c.WriteBinary(make([]byte, 2<<20))
	c.SetReadDeadline(time.Now().Add(5 * time.Second))
	_, _, err = c.ReadMessage()
	var ce *CloseError
	if !errors.As(err, &ce) || ce.Code != CloseTooBig {
		t.Fatalf("want CloseTooBig, got %v", err)
	}
	resp, err := http.Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUpgradeRequired {
		t.Fatalf("plain GET status %d", resp.StatusCode)
	}
	if _, _, err := Dial(context.Background(), "ftp://x", nil); err == nil {
		t.Fatal("bad scheme accepted")
	}
}

func TestAQuietConnectionStillAnswersPings(t *testing.T) {
	accepted := make(chan *Conn, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := Accept(w, r, nil)
		if err == nil {
			accepted <- c
		}
	}))
	t.Cleanup(srv.Close)
	client, _, err := Dial(t.Context(), "ws"+strings.TrimPrefix(srv.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer client.CloseNow()
	server := <-accepted
	defer server.CloseNow()
	const writeTimeout = 200 * time.Millisecond
	client.WriteTimeout, server.WriteTimeout = writeTimeout, writeTimeout
	if err := errors.Join(client.WriteText("hello"), server.WriteText("welcome")); err != nil {
		t.Fatal(err)
	}
	time.Sleep(2 * writeTimeout)
	if err := client.Ping([]byte("still there")); err != nil {
		t.Fatalf("a ping after a quiet time failed: %v", err)
	}
	go func() {
		for {
			if _, _, err := server.ReadMessage(); err != nil {
				return
			}
		}
	}()
	time.Sleep(2 * writeTimeout)
	if err := client.Ping([]byte("and now")); err != nil {
		t.Fatalf("a second ping failed: %v", err)
	}
	client.SetReadDeadline(time.Now().Add(5 * time.Second))
	if _, text, err := client.ReadMessage(); err != nil || string(text) != "welcome" {
		t.Fatalf("got %q, %v", text, err)
	}
	pong, err := client.readFrame(0)
	if err != nil || pong.op != OpPong || string(pong.payload) != "still there" {
		t.Fatalf("the ping was answered with %+v, %v", pong, err)
	}
}

func TestOnlyAConnectionThatWentSilentIsGivenUp(t *testing.T) {
	accepted := make(chan *Conn, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := Accept(w, r, nil)
		if err == nil {
			accepted <- c
		}
	}))
	t.Cleanup(srv.Close)
	client, _, err := Dial(t.Context(), "ws"+strings.TrimPrefix(srv.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer client.CloseNow()
	server := <-accepted
	defer server.CloseNow()
	const silence = 500 * time.Millisecond
	client.ReadTimeout = silence
	slow := strings.Repeat("x", 8)
	go func() {
		server.conn.Write([]byte{0x80 | OpText, byte(len(slow))})
		for i := range len(slow) {
			time.Sleep(silence / 4)
			server.conn.Write([]byte{slow[i]})
		}
	}()
	if _, text, err := client.ReadMessage(); err != nil || string(text) != slow {
		t.Fatalf("a message that takes longer than the limit but never stops: %q, %v", text, err)
	}
	began := time.Now()
	_, _, err = client.ReadMessage()
	if !errors.Is(err, os.ErrDeadlineExceeded) || time.Since(began) < silence/2 {
		t.Fatalf("a silent connection ended after %v with %v", time.Since(began), err)
	}
}

// rawConn upgrades a connection by hand and sends bytes as they are.
func rawConn(t *testing.T, srv *httptest.Server) *Conn {
	t.Helper()
	c, _, err := Dial(t.Context(), "ws"+strings.TrimPrefix(srv.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.CloseNow() })
	c.SetReadDeadline(time.Now().Add(5 * time.Second))
	return c
}

func (c *Conn) wantClose(t *testing.T, name string, code int) {
	t.Helper()
	_, _, err := c.ReadMessage()
	var ce *CloseError
	if !errors.As(err, &ce) || ce.Code != code {
		t.Errorf("%s: got %v, want close code %d", name, err, code)
	}
}

func TestAMessageInPiecesStaysWithinTheLimit(t *testing.T) {
	const limit = 100
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := Accept(w, r, nil)
		if err != nil {
			return
		}
		defer c.CloseNow()
		c.MaxMessage = limit
		for {
			op, msg, err := c.ReadMessage()
			if err != nil {
				return
			}
			c.WriteMessage(op, msg)
		}
	}))
	defer srv.Close()
	full := bytes.Repeat([]byte("x"), limit)
	c := rawConn(t, srv)
	c.writeFrameRaw(t, OpBinary, false, full)
	c.writeFrameRaw(t, OpContinuation, true, nil)
	if _, got, err := c.ReadMessage(); err != nil || !bytes.Equal(got, full) {
		t.Fatalf("a message as long as the limit gave %d bytes, %v", len(got), err)
	}
	c.writeFrameRaw(t, OpBinary, false, full)
	c.writeFrameRaw(t, OpContinuation, true, []byte("y"))
	c.wantClose(t, "one byte more", CloseTooBig)

	huge := rawConn(t, srv)
	huge.writeFrameRaw(t, OpBinary, false, full)
	huge.conn.Write([]byte{0x80 | OpContinuation, 0x80 | 127, 0x40, 0, 0, 0, 0, 0, 0, 0})
	huge.wantClose(t, "a huge piece", CloseTooBig)
}

func TestFramesThatBreakTheRulesCloseTheConnection(t *testing.T) {
	srv := echoServer(t)
	for name, c := range map[string]struct {
		code   int
		frames [][]byte
	}{
		"a reserved bit":               {CloseProtocolError, [][]byte{{0xc0 | OpText, 0x80, 0, 0, 0, 0}}},
		"no mask":                      {CloseProtocolError, [][]byte{{0x80 | OpText, 0}}},
		"an unknown kind":              {CloseProtocolError, [][]byte{{0x80 | 3, 0x80, 0, 0, 0, 0}}},
		"a ping in pieces":             {CloseProtocolError, [][]byte{{OpPing, 0x80, 0, 0, 0, 0}}},
		"a long ping":                  {CloseProtocolError, [][]byte{{0x80 | OpPing, 0x80 | 126, 0, 126}}},
		"an impossible length":         {CloseProtocolError, [][]byte{{0x80 | OpText, 0x80 | 127, 0xff, 0, 0, 0, 0, 0, 0, 0}}},
		"a piece without a start":      {CloseProtocolError, [][]byte{{0x80, 0x80, 0, 0, 0, 0}}},
		"a second start":               {CloseProtocolError, [][]byte{{OpText, 0x80, 0, 0, 0, 0}, {OpText, 0x80, 0, 0, 0, 0}}},
		"text that is not UTF-8":       {CloseInvalidPayload, [][]byte{{0x80 | OpText, 0x81, 0, 0, 0, 0, 0xff}}},
		"a close frame without a code": {CloseNormal, [][]byte{{0x80 | OpPong, 0x80, 0, 0, 0, 0}, {0x80 | OpClose, 0x80, 0, 0, 0, 0}}},
	} {
		raw := rawConn(t, srv)
		for _, f := range c.frames {
			raw.conn.Write(f)
		}
		raw.wantClose(t, name, c.code)
	}
	for name, cut := range map[string][]byte{
		"a short length": {0x80 | OpText, 0x80 | 126, 0},
		"a long length":  {0x80 | OpText, 0x80 | 127, 0},
		"the mask":       {0x80 | OpText, 0x81, 0},
		"the text":       {0x80 | OpText, 0x82, 0, 0, 0, 0, 'x'},
	} {
		raw := rawConn(t, srv)
		raw.NetConn().Write(cut)
		raw.NetConn().(*net.TCPConn).CloseWrite()
		if _, _, err := raw.ReadMessage(); err == nil {
			t.Errorf("a frame cut off in %s was answered", name)
		}
	}
	if raw := rawConn(t, srv); raw.LocalAddr().String() == raw.RemoteAddr().String() {
		t.Error("both ends have the same address")
	}
	if text := (&CloseError{Code: CloseTooBig, Reason: "too long"}).Error(); !strings.Contains(text, "1009 too long") {
		t.Errorf("the close error reads %q", text)
	}
}

func TestBadUpgradeRequestsAreRefused(t *testing.T) {
	upgrade := func(change func(h http.Header)) *http.Request {
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		for k, v := range map[string]string{"Connection": "Upgrade", "Upgrade": "websocket",
			"Sec-Websocket-Version": "13", "Sec-Websocket-Key": "AAAAAAAAAAAAAAAAAAAAAA=="} {
			r.Header.Set(k, v)
		}
		if change != nil {
			change(r.Header)
		}
		return r
	}
	for name, c := range map[string]struct {
		request *http.Request
		status  int
	}{
		"an old version":                {upgrade(func(h http.Header) { h.Set("Sec-Websocket-Version", "8") }), http.StatusUpgradeRequired},
		"a short key":                   {upgrade(func(h http.Header) { h.Set("Sec-Websocket-Key", "AAAA") }), http.StatusBadRequest},
		"a connection that cannot turn": {upgrade(nil), http.StatusInternalServerError},
	} {
		w := httptest.NewRecorder()
		if _, err := Accept(w, c.request, nil); !errors.Is(err, ErrBadHandshake) || w.Code != c.status {
			t.Errorf("%s: got status %d, %v, want %d", name, w.Code, err, c.status)
		}
	}
}

func TestDialReportsServersThatDoNotAnswerProperly(t *testing.T) {
	plain := httptest.NewServer(http.NotFoundHandler())
	defer plain.Close()
	if _, resp, err := Dial(t.Context(), plain.URL, nil); !errors.Is(err, ErrBadHandshake) || resp.StatusCode != http.StatusNotFound {
		t.Errorf("a web page gave %v, %v", resp, err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			c.Close()
		}
	}()
	short, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	if _, _, err := Dial(short, "ws://"+ln.Addr().String(), nil); err == nil {
		t.Error("a server that hangs up was accepted")
	}
	if _, _, err := Dial(short, "ws://%zz", nil); err == nil {
		t.Error("a broken address was accepted")
	}
	ended, stop := context.WithCancel(t.Context())
	stop()
	for _, address := range []string{"ws://127.0.0.1", "wss://127.0.0.1"} {
		if _, _, err := Dial(ended, address, nil); err == nil {
			t.Errorf("%s was reached after the caller gave up", address)
		}
	}
	secure := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if c, err := Accept(w, r, nil); err == nil {
			c.Close(CloseNormal, "")
		}
	}))
	defer secure.Close()
	roots := secure.Client().Transport.(*http.Transport).TLSClientConfig
	c, _, err := Dial(t.Context(), "wss"+strings.TrimPrefix(secure.URL, "https"), &DialOptions{TLS: roots})
	if err != nil {
		t.Fatal(err)
	}
	c.wantClose(t, "over TLS", CloseNormal)
}
