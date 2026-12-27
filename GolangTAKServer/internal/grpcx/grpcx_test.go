package grpcx

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

const testLimit = 1000

// startServer answers gRPC calls over HTTP/2 without TLS and returns its address and a client for it.
func startServer(t *testing.T, handler http.HandlerFunc) (string, *http.Client) {
	t.Helper()
	srv := httptest.NewUnstartedServer(handler)
	protocols := &http.Protocols{}
	protocols.SetHTTP1(true)
	protocols.SetUnencryptedHTTP2(true)
	srv.Config.Protocols = protocols
	srv.Start()
	t.Cleanup(srv.Close)
	only2 := &http.Protocols{}
	only2.SetUnencryptedHTTP2(true)
	transport := &http.Transport{Protocols: only2}
	t.Cleanup(transport.CloseIdleConnections)
	return srv.URL, &http.Client{Transport: transport}
}

func compressed(t *testing.T, msg []byte) []byte {
	t.Helper()
	var b bytes.Buffer
	w := gzip.NewWriter(&b)
	w.Write(msg)
	w.Close()
	out := Frame(b.Bytes())
	out[0] = 1
	return out
}

func TestMessagesAreReadWithinTheLimit(t *testing.T) {
	long := bytes.Repeat([]byte("x"), testLimit+1)
	read := func(b []byte, encoding string) ([]byte, error) {
		return ReadMessage(bufio.NewReader(bytes.NewReader(b)), testLimit, encoding, nil)
	}
	for name, c := range map[string]struct {
		frame    []byte
		encoding string
		want     string
	}{
		"plain":      {Frame([]byte("hello")), "", "hello"},
		"empty":      {Frame(nil), "", ""},
		"compressed": {compressed(t, []byte("hello")), "GZIP", "hello"},
		"full size":  {compressed(t, long[1:]), "gzip", string(long[1:])},
	} {
		if got, err := read(c.frame, c.encoding); err != nil || string(got) != c.want {
			t.Errorf("%s: got %d bytes, %v", name, len(got), err)
		}
	}
	huge := make([]byte, 5)
	binary.BigEndian.PutUint32(huge[1:], 1<<32-1)
	notGzip := Frame([]byte("not gzip"))
	notGzip[0] = 1
	broken := compressed(t, []byte("hello"))
	broken[len(broken)-1] ^= 0xff
	for name, c := range map[string]struct {
		frame    []byte
		encoding string
		want     error
	}{
		"nothing":              {nil, "", io.EOF},
		"a cut off header":     {[]byte{0, 0}, "", io.ErrUnexpectedEOF},
		"a missing body":       {Frame([]byte("hello"))[:5], "", io.ErrUnexpectedEOF},
		"a cut off body":       {Frame([]byte("hello"))[:7], "", io.ErrUnexpectedEOF},
		"too long":             {Frame(long), "", ErrTooLarge},
		"the largest number":   {huge, "", ErrTooLarge},
		"too long once opened": {compressed(t, long), "gzip", ErrTooLarge},
		"an unknown packing":   {compressed(t, []byte("hello")), "zstd", nil},
		"something not packed": {notGzip, "gzip", nil},
		"damaged packed bytes": {broken, "gzip", nil},
	} {
		got, err := read(c.frame, c.encoding)
		if err == nil || c.want != nil && !errors.Is(err, c.want) {
			t.Errorf("%s: got %d bytes, %v, want %v", name, len(got), err, c.want)
		}
	}
}

func TestStatusTextSurvivesTheHeader(t *testing.T) {
	const text = "50% done\nnächste Zeile"
	encoded := percentEncode(text)
	if strings.ContainsAny(encoded, "\n\r") || percentDecode(encoded) != text {
		t.Errorf("%q became %q and then %q", text, encoded, percentDecode(encoded))
	}
	if got := percentDecode("100%"); got != "100%" {
		t.Errorf("a stray percent sign became %q", got)
	}
}

func TestCallsCarryMessagesAndStatus(t *testing.T) {
	base, hc := startServer(t, func(w http.ResponseWriter, r *http.Request) {
		if !IsGRPC(r) {
			http.Error(w, "not gRPC", http.StatusUnsupportedMediaType)
			return
		}
		st := NewServerStream(w, r, testLimit)
		first, err := st.Recv()
		if err != nil {
			st.Finish(err)
			return
		}
		switch strings.TrimPrefix(st.Request().URL.Path, "/") {
		case "echo":
			st.Send(append([]byte(st.Request().Header.Get("Extra")), first...))
			st.Finish(nil)
		case "refuse":
			st.Finish(Errorf(PermissionDenied, "not %s", "allowed\n"))
		case "fail":
			st.Finish(errors.New("disk full"))
		case "late":
			st.Send(first)
			st.Finish(Errorf(PermissionDenied, "changed my mind"))
		case "empty":
			st.Finish(nil)
		case "odd":
			w.Header().Set("Grpc-Status", "what")
			w.WriteHeader(http.StatusOK)
		}
	})
	call := func(method string) (string, error) {
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		got, err := Unary(ctx, hc, base+"/", "/"+method, http.Header{"Extra": {"hi "}}, []byte("there"), testLimit)
		return string(got), err
	}
	if got, err := call("echo"); err != nil || got != "hi there" {
		t.Errorf("echo gave %q, %v", got, err)
	}
	for method, want := range map[string]Status{
		"refuse": {Code: PermissionDenied, Message: "not allowed\n"},
		"fail":   {Code: Unknown, Message: "disk full"},
		"late":   {Code: PermissionDenied, Message: "changed my mind"},
		"odd":    {Code: Unknown},
	} {
		_, err := call(method)
		var st *Status
		if !errors.As(err, &st) || *st != want {
			t.Errorf("%s gave %v, want %v", method, err, &want)
		}
	}
	if _, err := call("empty"); err == nil || !strings.Contains(err.Error(), "without a response") {
		t.Errorf("a call without a response gave %v", err)
	}
}

func TestServersThatDoNotSpeakGRPCAreRefused(t *testing.T) {
	base, hc := startServer(t, func(w http.ResponseWriter, r *http.Request) { http.Error(w, "gone", http.StatusGone) })
	old := httptest.NewServer(http.NotFoundHandler())
	defer old.Close()
	closed := httptest.NewServer(http.NotFoundHandler())
	closed.Close()
	for name, c := range map[string]struct {
		client  *http.Client
		address string
		reason  string
	}{
		"a missing page":   {hc, base, "HTTP 410"},
		"an old server":    {http.DefaultClient, old.URL, "over HTTP/2"},
		"a closed port":    {hc, closed.URL, "refused"},
		"a broken address": {hc, "http://%zz", "invalid URL"},
	} {
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		_, err := Unary(ctx, c.client, c.address, "x", nil, bytes.Repeat([]byte("x"), testLimit), testLimit)
		cancel()
		if err == nil || !strings.Contains(err.Error(), c.reason) {
			t.Errorf("%s gave %v, want an error with %q", name, err, c.reason)
		}
	}
}
