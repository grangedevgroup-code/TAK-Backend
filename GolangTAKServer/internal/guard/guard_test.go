package guard

import (
	"bytes"
	"crypto/tls"
	"io"
	"log/slog"
	"net"
	"strings"
	"testing"
	"time"
)

type testGuard struct {
	*Connections
	ln   net.Listener
	logs *bytes.Buffer
}

func startGuard(t *testing.T, most int, replaced time.Duration) *testGuard {
	t.Helper()
	tcp, err := net.ListenTCP("tcp", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	logs := &bytes.Buffer{}
	all := newConnections(slog.New(slog.NewTextHandler(logs, nil)), most)
	all.replacedAfter = replaced
	ln := all.Listener(tcp)
	t.Cleanup(func() { ln.Close() })
	return &testGuard{all, ln, logs}
}

// connect opens a connection and returns both ends.
func (g *testGuard) connect(t *testing.T) (client, accepted net.Conn) {
	t.Helper()
	client, err := net.Dial("tcp", g.ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { client.Close() })
	accepted, err = g.ln.Accept()
	if err != nil {
		t.Fatal(err)
	}
	return client, accepted
}

func isEnded(c net.Conn) bool {
	c.SetReadDeadline(time.Now().Add(5 * time.Second))
	_, err := c.Read(make([]byte, 1))
	return err != nil && !strings.Contains(err.Error(), "timeout")
}

func TestASilentClientMakesRoomWhenTheServerIsFull(t *testing.T) {
	g := startGuard(t, 4, time.Minute)
	member, accepted := g.connect(t)
	SignedIn(tls.Server(accepted, &tls.Config{MinVersion: tls.VersionTLS12}))
	SignedIn(accepted)
	silent, unheard := g.connect(t)
	talking, heard := g.connect(t)
	for _, one := range []net.Conn{unheard, heard} {
		one.(*conn).heard.Store(time.Now().Add(-time.Hour).UnixNano())
	}
	talking.Write([]byte("hello"))
	io.ReadFull(heard, make([]byte, 5))
	g.connect(t)
	if !isEnded(silent) {
		t.Error("the silent client was not closed")
	}
	accepted.Write([]byte("x"))
	if _, err := io.ReadFull(member, make([]byte, 1)); err != nil {
		t.Errorf("the client that signed in was closed: %v", err)
	}
	if g.open != 3 || len(g.strangers) != 2 {
		t.Errorf("%d connections are counted, %d of them without a sign-in", g.open, len(g.strangers))
	}
	heard.Close()
	heard.Close()
	accepted.Close()
	if g.open != 1 {
		t.Errorf("%d connections are counted after two were closed", g.open)
	}
}

func TestClientsThatSaidSomethingLatelyStay(t *testing.T) {
	g := startGuard(t, 4, time.Hour)
	g.connect(t)
	g.connect(t)
	refused, err := net.Dial("tcp", g.ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer refused.Close()
	go g.ln.Accept()
	if !isEnded(refused) {
		t.Error("strangers got more than half of the places")
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.open != 2 || g.refused != 1 || strings.Count(g.logs.String(), "a connection was refused") != 1 {
		t.Errorf("%d connections are open and %d were refused: %s", g.open, g.refused, g.logs)
	}
}

func TestTheOldestSilentClientGoesFirst(t *testing.T) {
	const silence = 200 * time.Millisecond
	// Windows moves its clock on in steps of up to 16 ms.
	const clockStep = 20 * time.Millisecond
	g := startGuard(t, 4, silence)
	first, _ := g.connect(t)
	time.Sleep(clockStep)
	second, _ := g.connect(t)
	time.Sleep(silence + clockStep)
	g.connect(t)
	if !isEnded(first) {
		t.Error("the client that was silent the longest is still there")
	}
	g.connect(t)
	if !isEnded(second) {
		t.Error("the next one is still there")
	}
}

func TestTheOldestGoesFirstAlsoAfterHoursOfSilence(t *testing.T) {
	g := startGuard(t, 6, time.Second)
	var clients []net.Conn
	for _, silence := range []time.Duration{3 * time.Hour, 5 * time.Hour, 5*time.Hour - 3*time.Second} {
		client, accepted := g.connect(t)
		accepted.(*conn).heard.Store(time.Now().Add(-silence).UnixNano())
		clients = append(clients, client)
	}
	for _, next := range []int{1, 2, 0} {
		g.connect(t)
		if !isEnded(clients[next]) {
			t.Fatalf("client %d is still there, although it was silent the longest", next)
		}
	}
}

func TestConnectionsFitInMemoryAndOpenFiles(t *testing.T) {
	const byMemory = 10000
	for files, want := range map[uint64]int{0: byMemory, 1 << 62: byMemory, 1024: 768, 1: 1, 8192: 8192 - reservedDescriptors} {
		if got := mostFor(byMemory, files); got != want {
			t.Errorf("%d open files allow %d connections, want %d", files, got, want)
		}
	}
	if New(slog.Default()).most < 1 {
		t.Error("this computer allows no connections")
	}
	SignedIn(nil)
}
