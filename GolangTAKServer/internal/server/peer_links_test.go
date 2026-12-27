package server

import (
	"bufio"
	"net"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/takproto"
)

const linkWait = 10 * time.Second

func linkStatus(s *Server, name string) PeerStatus {
	for _, p := range s.peerStatus() {
		if p.Name == name {
			return p
		}
	}
	return PeerStatus{}
}

func changePeers(t *testing.T, s *Server, change func(*PeerConfig)) {
	t.Helper()
	if _, err := s.UpdateConfig(func(c *Config) error {
		for i := range c.Peers {
			change(&c.Peers[i])
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	s.reloadPeers()
}

// farEnd is a listener that plays the server at the other end of a link.
type farEnd struct {
	t  *testing.T
	ln net.Listener
}

func newFarEnd(t *testing.T) farEnd {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	return farEnd{t, ln}
}

func (f farEnd) accept() (net.Conn, *bufio.Reader) {
	f.t.Helper()
	f.ln.(*net.TCPListener).SetDeadline(time.Now().Add(linkWait))
	conn, err := f.ln.Accept()
	if err != nil {
		f.t.Fatal(err)
	}
	f.t.Cleanup(func() { conn.Close() })
	conn.SetReadDeadline(time.Now().Add(linkWait))
	return conn, bufio.NewReader(conn)
}

func readText(t *testing.T, r *bufio.Reader, text string) string {
	t.Helper()
	var got strings.Builder
	for !strings.Contains(got.String(), text) {
		b, err := r.ReadByte()
		if err != nil {
			t.Fatalf("no %q in %q: %v", text, got.String(), err)
		}
		got.WriteByte(b)
	}
	return got.String()
}

func TestALinkSignsInStaysOpenAndReconnects(t *testing.T) {
	s := newTestServer(t, nil)
	s.peers.times.streamPing, s.peers.times.presence = 50*time.Millisecond, 80*time.Millisecond
	s.peers.times.firstRetry, s.peers.times.lastRetry = 10*time.Millisecond, 20*time.Millisecond
	far := newFarEnd(t)
	addPeer(t, s, PeerConfig{Name: "far", URL: "tcp://north:p%40ss@" + far.ln.Addr().String(), Enabled: true})
	conn, r := far.accept()
	if login := readText(t, r, "</auth>"); !strings.Contains(login, `username="north"`) || !strings.Contains(login, `password="p@ss"`) {
		t.Fatalf("signed in with %s", login)
	}
	for range 2 {
		readText(t, r, s.UID()+"-ping")
		readText(t, r, `platform="GolangTAKServer"`)
	}
	near := dialTCP(t, s)
	frame := takproto.AppendStreamFrame(nil, takproto.Marshal(testEvent(t, "FAR-1", "FAR")))
	if _, err := conn.Write(frame); err != nil {
		t.Fatal(err)
	}
	near.expect(uidIs("FAR-1"), "an event sent as protobuf")
	for range 3 {
		conn.Close()
		waitFor(t, "the link to say it closed", linkWait, func() bool {
			return strings.Contains(linkStatus(s, "far").Error, "remote closed the connection") || linkStatus(s, "far").Attempts > 1
		})
		conn, r = far.accept()
		readText(t, r, "</auth>")
	}
	if got := linkStatus(s, "far"); got.Attempts < 4 || strings.Contains(got.URL, "p%40ss") {
		t.Errorf("the link shows %+v", got)
	}
	changePeers(t, s, func(p *PeerConfig) { p.Enabled = false })
	waitFor(t, "the link to go", linkWait, func() bool { return len(s.peerStatus()) == 0 })
}

func TestAWebSocketLinkSignsInAndStaysOpen(t *testing.T) {
	far := newTestServer(t, func(c *Config) { c.AllowAnonymous = false })
	if _, err := far.dir.AddUser("north", "north-password", false, nil); err != nil {
		t.Fatal(err)
	}
	s := newTestServer(t, nil)
	s.peers.times.webSocketPing, s.peers.times.presence = 30*time.Millisecond, 50*time.Millisecond
	addPeer(t, s, PeerConfig{
		Name:     "far",
		URL:      "http://127.0.0.1:" + itoa(far.Config().Ports.WebSocket) + "/",
		Username: "north",
		Password: "north-password",
		Enabled:  true,
	})
	waitPeer(t, s, "far")
	away := s.UID()
	seen := far.hub.Subscribe(16, func(m *Message) bool { return m.Event.UID == away })
	defer far.hub.Unsubscribe(seen)
	for range 3 {
		select {
		case <-seen.Ready():
			seen.Next()
		case <-time.After(linkWait):
			t.Fatal("the server's presence was not sent again")
		}
	}
	if got := linkStatus(s, "far"); got.State != "connected" || got.Attempts != 1 {
		t.Errorf("the link did not stay open: %+v", got)
	}
	for _, c := range far.hub.Clients() {
		c.Close()
	}
	waitFor(t, "the link to notice", linkWait, func() bool { return linkStatus(s, "far").Attempts > 1 || linkStatus(s, "far").State == "waiting" })
}

func TestAWebSocketLinkToAQuietServerStaysOpen(t *testing.T) {
	far := newTestServer(t, nil)
	s := newTestServer(t, nil)
	s.peers.times.webSocketPing, s.peers.times.silence = 50*time.Millisecond, 500*time.Millisecond
	addPeer(t, s, PeerConfig{Name: "far", URL: "ws://127.0.0.1:" + itoa(far.Config().Ports.WebSocket) + "/", Enabled: true, NoPresence: true})
	waitPeer(t, s, "far")
	time.Sleep(3 * s.peers.times.silence)
	if got := linkStatus(s, "far"); got.State != "connected" || got.Attempts != 1 {
		t.Errorf("a server that answers every ping was let go: %+v", got)
	}
}

func TestAChangedLinkSettingTakesEffect(t *testing.T) {
	far := newTestServer(t, nil)
	s := newTestServer(t, nil)
	addPeer(t, s, PeerConfig{Name: "far", URL: "tcp://127.0.0.1:" + itoa(far.Config().Ports.TCP), Enabled: true})
	waitPeer(t, s, "far")
	near, away := dialTCP(t, s), dialTCP(t, far)
	near.send(saXML("BEFORE", "BEFORE", 1, 1))
	away.expect(uidIs("BEFORE"), "an event sent without an area")
	changePeers(t, s, func(p *PeerConfig) { p.Area = "10,10,20,20" })
	waitPeer(t, s, "far")
	near.send(saXML("OUTSIDE", "OUTSIDE", 1, 1))
	near.send(saXML("INSIDE", "INSIDE", 15, 15))
	away.expect(uidIs("INSIDE"), "an event inside the new area")
	if far.hub.CachedEvent("OUTSIDE", anyMessage) != nil {
		t.Error("an event outside the new area was sent")
	}
	changePeers(t, s, func(p *PeerConfig) { p.Area, p.Direction = "", "in" })
	waitPeer(t, s, "far")
	away.send(saXML("INCOMING", "INCOMING", 2, 2))
	near.expect(uidIs("INCOMING"), "an event over a link that only receives")
	near.send(saXML("KEPT", "KEPT", 2, 2))
	away.expectNone(uidIs("KEPT"), "an event over a link that only receives", 500*time.Millisecond)
}

func TestUDPLinksSendBothFormats(t *testing.T) {
	s := newTestServer(t, nil)
	for _, c := range []struct{ protocol, start string }{{"xml", "<"}, {"protobuf", "\xbf\x01\xbf"}} {
		ln, err := net.ListenPacket("udp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer ln.Close()
		addPeer(t, s, PeerConfig{Name: c.protocol, URL: "udp://" + ln.LocalAddr().String(), Protocol: c.protocol, Enabled: true})
		waitFor(t, "the link to start", linkWait, func() bool { return linkStatus(s, c.protocol).State == "sending" })
		s.Publish(testEvent(t, "OUT-"+c.protocol, "OUT"))
		ln.SetReadDeadline(time.Now().Add(linkWait))
		packet := make([]byte, maxUDPPayload)
		n, _, err := ln.ReadFrom(packet)
		if err != nil || !strings.HasPrefix(string(packet[:n]), c.start) || !strings.Contains(string(packet[:n]), "OUT-"+c.protocol) {
			t.Errorf("%s: %v %q", c.protocol, err, packet[:n])
		}
	}
}

func TestLinkAddresses(t *testing.T) {
	for address, want := range map[string]string{
		"tcp://north":         "north:" + itoa(defaultTCPPort),
		"STCP://north":        "north:" + itoa(defaultTCPPort),
		"tls://north":         "north:" + itoa(defaultTLSPort),
		"ssl://north:1234":    "north:1234",
		"tls://[2001:db8::1]": "[2001:db8::1]:" + itoa(defaultTLSPort),
	} {
		u, err := url.Parse(address)
		if err != nil {
			t.Fatal(err)
		}
		if got := linkAddress(u); got != want {
			t.Errorf("%s connects to %s, want %s", address, got, want)
		}
	}
	s := newTestServer(t, nil)
	addPeer(t, s, PeerConfig{Name: "typo", URL: "tls://user:hidden word@north:1", Enabled: true})
	waitFor(t, "the mistake to show", linkWait, func() bool { return strings.Contains(linkStatus(s, "typo").Error, "invalid link address") })
	if got := linkStatus(s, "typo"); got.URL != invalidLinkAddress {
		t.Errorf("the address is shown as %s", got.URL)
	}
	if logged := strings.Join(s.logs.Tail(100), "\n"); strings.Contains(logged, "hidden") || !strings.Contains(logged, "typo") {
		t.Errorf("the log holds %s", logged)
	}
	if got := (&Server{}).peerStatus(); got == nil || len(got) != 0 {
		t.Errorf("a stopped server lists links %v", got)
	}
}
