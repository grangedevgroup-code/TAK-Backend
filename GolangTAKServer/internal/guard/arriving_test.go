package guard

import (
	"crypto/tls"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/memory"
)

const (
	largeHeaderBytes = 100000
	countWait        = 5 * time.Second
	lookPause        = 2 * time.Millisecond
)

// serveWeb starts a web server behind a guard, where every request is answered with "ok".
func serveWeb(t *testing.T, isEncrypted bool) *httptest.Server {
	t.Helper()
	g := startGuard(t, 10, time.Minute)
	web := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, "ok") }))
	web.Listener.Close()
	web.Listener = g.ln
	web.EnableHTTP2 = isEncrypted
	CountHeaders(web.Config)
	if isEncrypted {
		web.StartTLS()
	} else {
		web.Start()
	}
	t.Cleanup(web.Close)
	return web
}

func waitForUse(t *testing.T, what string, isReached func(used int64) bool) {
	t.Helper()
	for until := time.Now().Add(countWait); !isReached(memory.Reading.Used()); time.Sleep(lookPause) {
		if time.Now().After(until) {
			t.Fatalf("%s: %d bytes are counted", what, memory.Reading.Used())
		}
	}
}

func TestHeadersAreCountedUntilTheRequestIsOver(t *testing.T) {
	free := memory.Reading.Used()
	web := serveWeb(t, false)
	conn, err := net.Dial("tcp", web.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	for range 2 {
		io.WriteString(conn, "GET / HTTP/1.1\r\nHost: a\r\nX: "+strings.Repeat("x", largeHeaderBytes))
		waitForUse(t, "headers without an end", func(used int64) bool { return used-free >= largeHeaderBytes })
		io.WriteString(conn, "\r\n\r\n")
		waitForUse(t, "after the answer", func(used int64) bool { return used == free })
	}
}

func TestManyRequestsOnOneConnectionAreNotAddedUp(t *testing.T) {
	const requests = 200
	for name, isEncrypted := range map[string]bool{"HTTP/1.1": false, "HTTP/2.0": true} {
		free := memory.Reading.Used()
		client := serveWeb(t, isEncrypted)
		for range requests {
			ask, err := http.NewRequest(http.MethodGet, client.URL, nil)
			if err != nil {
				t.Fatal(err)
			}
			ask.Header.Set("X", strings.Repeat("x", 1000))
			answer, err := client.Client().Do(ask)
			if err != nil {
				t.Fatal(err)
			}
			io.Copy(io.Discard, answer.Body)
			answer.Body.Close()
			if answer.Proto != name {
				t.Fatalf("asked over %s, not %s", answer.Proto, name)
			}
			if used := memory.Reading.Used(); used != free {
				t.Fatalf("%s: %d bytes are counted for small requests", name, used-free)
			}
		}
	}
}

func TestSignsOfLifeOverHTTP2AreNotAddedUp(t *testing.T) {
	const (
		pings    = 2000
		settings = "\x00\x00\x00\x04\x00\x00\x00\x00\x00"
		ping     = "\x00\x00\x08\x06\x00\x00\x00\x00\x0012345678"
	)
	free := memory.Reading.Used()
	web := serveWeb(t, true)
	conn, err := tls.Dial("tcp", web.Listener.Addr().String(), &tls.Config{InsecureSkipVerify: true, NextProtos: []string{protocolHTTP2}})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(countWait))
	io.WriteString(conn, "PRI * HTTP/2.0\r\n\r\nSM\r\n\r\n"+settings)
	go func() {
		for range pings {
			io.WriteString(conn, ping)
		}
	}()
	if _, err := io.CopyN(io.Discard, conn, int64(pings*len(ping))); err != nil {
		t.Fatalf("the server did not answer every sign of life: %v", err)
	}
	if used := memory.Reading.Used(); used != free {
		t.Errorf("%d bytes are counted for a quiet connection", used-free)
	}
}

func TestHeadersEndTheConnectionWhenThereIsNoMemory(t *testing.T) {
	total := memory.Total()
	memory.Divide(largeHeaderBytes)
	defer memory.Divide(total)
	web := serveWeb(t, false)
	conn, err := net.Dial("tcp", web.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	io.WriteString(conn, "GET / HTTP/1.1\r\nHost: a\r\nX: "+strings.Repeat("x", largeHeaderBytes))
	conn.SetReadDeadline(time.Now().Add(countWait))
	if answer, err := io.ReadAll(conn); err != nil && strings.Contains(err.Error(), "timeout") {
		t.Errorf("the connection went on without memory: %q", answer)
	}
}

func TestAHandshakeEndsInTime(t *testing.T) {
	const within = 100 * time.Millisecond
	g := startGuard(t, 10, time.Minute)
	_, accepted := g.connect(t)
	began := time.Now()
	if err := Handshake(tls.Server(accepted, &tls.Config{MinVersion: tls.VersionTLS12}), within); err == nil {
		t.Error("a handshake with a silent client worked")
	}
	if took := time.Since(began); took < within || took > countWait {
		t.Errorf("the handshake was given up after %s", took)
	}
}
