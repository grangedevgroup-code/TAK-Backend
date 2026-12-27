package server

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/websocket"
)

// userSocket is an open web connection in a test, with a channel that closes when the server ends it.
type userSocket struct {
	conn  *websocket.Conn
	ended chan struct{}
}

func openUserSocket(t *testing.T, s *Server, path string, headers map[string]string) userSocket {
	t.Helper()
	h := http.Header{}
	for k, v := range headers {
		h.Set(k, v)
	}
	conn, _, err := websocket.Dial(t.Context(), strings.Replace(plainURL(s, path), "http://", "ws://", 1), &websocket.DialOptions{Header: h})
	if err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	t.Cleanup(func() { conn.CloseNow() })
	socket := userSocket{conn, make(chan struct{})}
	go func() {
		defer close(socket.ended)
		for {
			if _, _, err := conn.ReadMessage(); err != nil {
				return
			}
		}
	}()
	return socket
}

func (u userSocket) endsWithin(wait time.Duration) bool {
	select {
	case <-u.ended:
		return true
	case <-time.After(wait):
		return false
	}
}

func TestOpenConnectionsEndWhenTheAccountChanges(t *testing.T) {
	const stillOpen = 300 * time.Millisecond
	changes := map[string]struct {
		change func(*Server) error
		ends   bool
	}{
		"a note": {func(s *Server) error {
			_, err := s.dir.UpdateUser("blue", func(u *User) error { u.Note = "x"; return nil })
			return err
		}, false},
		"a lost group": {func(s *Server) error { return s.dir.SetGroups("blue", []string{"Red"}, []string{"Red"}) }, true},
		"lost rights": {func(s *Server) error {
			_, err := s.dir.UpdateUser("blue", func(u *User) error { u.Admin = false; return nil })
			return err
		}, true},
		"a password": {func(s *Server) error { return s.dir.SetPassword("blue", "another-password") }, true},
		"being blocked": {func(s *Server) error {
			_, err := s.dir.UpdateUser("blue", func(u *User) error { u.Disabled = true; return nil })
			return err
		}, true},
		"deletion": {func(s *Server) error { _, err := s.dir.DeleteUser("blue"); return err }, true},
	}
	for name, c := range changes {
		t.Run(name, func(t *testing.T) {
			s := newTestServer(t, nil)
			blue, other := addMember(t, s, "blue", "Blue"), addMember(t, s, "other", "Blue")
			if _, err := s.dir.UpdateUser("blue", func(u *User) error { u.Admin = true; return nil }); err != nil {
				t.Fatal(err)
			}
			open := map[string]userSocket{}
			for _, path := range []string{"/api/stream", "/api/calls/ws", "/api/logs/stream", "/api/plugins/intercept?types=none"} {
				open[path] = openUserSocket(t, s, path, blue)
			}
			untouched := openUserSocket(t, s, "/api/stream", other)
			device := dialTCP(t, s)
			device.send(`<auth><cot username="blue" password="blue-password" uid="B-1"/></auth>` + saXML("B-1", "BLUE", 1, 1))
			waitFor(t, "the device to sign in", linkWait, func() bool {
				return s.hub.CachedEvent("B-1", anyMessage) != nil && clientFor(s, "B-1").Identity().Name == "blue"
			})
			if err := c.change(s); err != nil {
				t.Fatal(err)
			}
			for path, socket := range open {
				if c.ends && !socket.endsWithin(linkWait) {
					t.Errorf("%s stayed open", path)
				}
				if !c.ends && socket.endsWithin(stillOpen) {
					t.Errorf("%s was ended", path)
				}
			}
			if untouched.endsWithin(stillOpen) {
				t.Error("another user's connection was ended")
			}
			isSignedOut := name == "a password" || name == "being blocked" || name == "deletion"
			waitFor(t, "the device to be left or closed", linkWait, func() bool { return (clientFor(s, "B-1") == nil) == isSignedOut })
		})
	}
}

func TestADeletedTokenEndsItsConnections(t *testing.T) {
	s := newTestServer(t, nil)
	password := addMember(t, s, "blue", "Blue")
	open := map[string]userSocket{}
	ids := map[string]string{}
	for _, name := range []string{"gone", "kept"} {
		secret, token, err := s.dir.CreateToken("blue", "api", name, time.Hour, 0)
		if err != nil {
			t.Fatal(err)
		}
		open[name] = openUserSocket(t, s, "/api/stream", map[string]string{"Authorization": "Bearer " + secret})
		ids[name] = token.ID
	}
	if err := s.dir.SetPassword("blue", "another-password"); err != nil {
		t.Fatal(err)
	}
	password["Authorization"] = basicAuth("blue", "another-password")["Authorization"]
	runCalls(t, s, password, []apiCall{
		{"DELETE", "/api/tokens/none", "", 404, "no such token"},
		{"DELETE", "/api/tokens/" + ids["gone"], "", 200, ""},
	})
	if !open["gone"].endsWithin(linkWait) {
		t.Error("the deleted token's connection stayed open")
	}
	if open["kept"].endsWithin(300 * time.Millisecond) {
		t.Error("the other token's connection was ended")
	}
}

func TestCallsAreOnlyDeclinedByInvitedPeople(t *testing.T) {
	s := newTestServer(t, nil)
	alice, bob, carol := dialCalls(t, s, "calla", []string{"Blue"}), dialCalls(t, s, "callb", []string{"Blue"}), dialCalls(t, s, "callc", []string{"Blue"})
	const room = "room-0002"
	alice.send(map[string]any{"t": "ring", "room": "x", "to": []string{"callb"}})
	bob.expectNone("ring", 200*time.Millisecond)
	alice.send(map[string]any{"t": "ring", "room": room, "to": []string{"callb"}})
	bob.expect("ring")
	alice.send(map[string]any{"t": "join", "room": room})
	alice.expect("peers")
	carol.send(map[string]any{"t": "ring", "room": room, "to": []string{"callb"}})
	bob.expectNone("ring", 200*time.Millisecond)
	carol.send(map[string]any{"t": "decline", "room": room})
	alice.expectNone("declined", 200*time.Millisecond)
	bob.c.WriteText("not json")
	bob.send(map[string]any{"t": "decline", "room": room})
	if got := alice.expect("declined"); got["user"] != "callb" {
		t.Errorf("declined by %v", got)
	}
	const second = "room-0003"
	alice.send(map[string]any{"t": "ring", "room": second, "to": []string{"callb"}})
	alice.send(map[string]any{"t": "join", "room": second})
	alice.expect("peers")
	bob.send(map[string]any{"t": "join", "room": room})
	if got := bob.expect("error"); !strings.Contains(got["error"].(string), "ended") {
		t.Errorf("an ended call gave %v", got)
	}
}

func TestAFullCallTurnsPeopleAway(t *testing.T) {
	s := newTestServer(t, nil)
	h := newCallHub()
	s.calls = h
	conn := func(user string) *callConn {
		c := &callConn{id: user, user: user, groups: []string{"Blue"}, out: make(chan []byte, 64)}
		h.conns[c] = true
		return c
	}
	first := conn("first")
	s.callMessage(first, []byte(`{"t":"ring","room":"full-room","to":[]}`))
	for i := range maxRoomSize {
		c := conn("member" + itoa(i))
		h.rooms["full-room"].invited[c.user] = true
		s.callMessage(c, []byte(`{"t":"join","room":"full-room"}`))
	}
	late := conn("late")
	h.rooms["full-room"].invited["late"] = true
	s.callMessage(late, []byte(`{"t":"join","room":"full-room"}`))
	if got := string(<-late.out); !strings.Contains(got, "the call is full") {
		t.Errorf("a late caller was told %s", got)
	}
	if len(h.rooms["full-room"].members) != maxRoomSize {
		t.Errorf("%d people are in the call", len(h.rooms["full-room"].members))
	}
	slow := &callConn{out: make(chan []byte)}
	h.sendLocked(slow, map[string]string{"t": "dropped"})
}

func TestCallRelaySettings(t *testing.T) {
	for text, want := range map[string][2]int{"50000-50010": {50000, 50010}, " 50000 - 50001 ": {50000, 50001}, "50010-50000": {49160, 49200}, "x": {49160, 49200}, "80-90": {49160, 49200}} {
		if a, b := RelayRange(CallsConfig{RelayPorts: text}); a != want[0] || b != want[1] {
			t.Errorf("%q gives %d-%d", text, a, b)
		}
	}
	port := freePort(t)
	s := newTestServer(t, func(c *Config) {
		c.Calls = CallsConfig{TURNPort: port, RelayAddress: "127.0.0.1"}
		c.Address = "2001:db8::5"
	})
	request := func(host string) *http.Request { return &http.Request{Host: host} }
	servers := s.iceServers(request("tak.example:8080"), "blue")
	if len(servers) != 2 {
		t.Fatalf("offered %v", servers)
	}
	urls := strings.Join(servers[0]["urls"].([]string), " ")
	if urls != "stun:tak.example:"+itoa(port)+" stun:[2001:db8::5]:"+itoa(port) || servers[1]["credential"] == "" {
		t.Errorf("offered %s", urls)
	}
	if _, err := s.UpdateConfig(func(c *Config) error { c.Address = ""; return nil }); err != nil {
		t.Fatal(err)
	}
	if got := s.iceServers(request("localhost"), "blue"); len(got) != 0 {
		t.Errorf("a page on this computer was offered %v", got)
	}
}
