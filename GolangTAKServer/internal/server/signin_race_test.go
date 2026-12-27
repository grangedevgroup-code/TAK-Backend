package server

import (
	"bufio"
	"context"
	"encoding/base64"
	"errors"
	"io"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/mqtt"
	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/mumble"
	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/websocket"
)

// endingChanges are the changes to an account after which its open connections must end.
var endingChanges = map[string]func(*Server) error{
	"deletion":   func(s *Server) error { _, err := s.dir.DeleteUser("blue"); return err },
	"a password": func(s *Server) error { return s.dir.SetPassword("blue", "another-password") },
	"being blocked": func(s *Server) error {
		_, err := s.dir.UpdateUser("blue", func(u *User) error { u.Disabled = true; return nil })
		return err
	},
}

func isClosedWithin(conn net.Conn, wait time.Duration) bool {
	conn.SetReadDeadline(time.Now().Add(wait))
	_, err := io.Copy(io.Discard, conn)
	var slow net.Error
	return !errors.As(err, &slow) || !slow.Timeout()
}

func TestAWebSocketEndsWhenTheAccountChangesDuringTheSignIn(t *testing.T) {
	for name, change := range endingChanges {
		s := newTestServer(t, nil)
		addMember(t, s, "blue", "Blue")
		page := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			id, err := s.dir.Identity("blue", viaPassword)
			if err != nil {
				t.Error(err)
			}
			if err := change(s); err != nil {
				t.Error(err)
			}
			conn, closeSocket, err := s.acceptUserSocket(w, r.WithContext(context.WithValue(r.Context(), keyIdentity, id)), time.Second)
			if err != nil {
				t.Error(err)
				return
			}
			defer closeSocket()
			conn.ReadMessage()
		}))
		conn, _, err := websocket.Dial(t.Context(), strings.Replace(page.URL, "http://", "ws://", 1), nil)
		if err != nil {
			t.Fatal(err)
		}
		conn.SetReadDeadline(time.Now().Add(linkWait))
		if _, _, err := conn.ReadMessage(); err == nil || errors.Is(err, context.DeadlineExceeded) || strings.Contains(err.Error(), "timeout") {
			t.Errorf("after %s the web socket stayed open: %v", name, err)
		}
		conn.CloseNow()
		page.Close()
	}
}

func TestADeletedTokenNoLongerCounts(t *testing.T) {
	s := newTestServer(t, nil)
	addMember(t, s, "blue", "Blue")
	secret, token, err := s.dir.CreateToken("blue", "api", "script", time.Hour, 0)
	if err != nil {
		t.Fatal(err)
	}
	id, err := s.dir.CheckToken("192.0.2.1", secret)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.refreshed(id); err != nil {
		t.Errorf("a token that exists was refused: %v", err)
	}
	if err := s.dir.DeleteToken(token.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.refreshed(id); err == nil {
		t.Error("a deleted token still counts")
	}
}

func TestADeviceEndsWhenTheAccountChangesDuringTheSignIn(t *testing.T) {
	for name, change := range endingChanges {
		s := newTestServer(t, nil)
		addMember(t, s, "blue", "Blue")
		id, err := s.dir.Identity("blue", viaPassword)
		if err != nil {
			t.Fatal(err)
		}
		withCertificate, withPassword := s.hub.NewClient(KindTLS, "192.0.2.10:1", id), s.hub.NewClient(KindTCP, "192.0.2.11:1", nil)
		if !s.admit(withPassword) {
			t.Fatal("a device without a sign-in was refused")
		}
		if err := change(s); err != nil {
			t.Fatal(err)
		}
		if !s.admit(withCertificate) || !withCertificate.IsClosed() {
			t.Errorf("after %s the device stayed connected", name)
		}
		if s.signIn(withPassword, id) == nil || !withPassword.IsClosed() {
			t.Errorf("after %s the device signed in", name)
		}
	}
}

// changingWriter changes an account after a request was signed in and before its web connection is listed.
type changingWriter struct {
	http.ResponseWriter
	change func()
}

func (w changingWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	w.change()
	return http.NewResponseController(w.ResponseWriter).Hijack()
}

func TestADeviceOnAWebSocketEndsWhenTheAccountChangesDuringTheSignIn(t *testing.T) {
	changes := maps.Clone(endingChanges)
	changes["nothing"] = func(*Server) error { return nil }
	for name, change := range changes {
		s := newTestServer(t, nil)
		addMember(t, s, "blue", "Blue")
		port := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			s.serveWebSocketPort(changingWriter{w, func() {
				if err := change(s); err != nil {
					t.Error(err)
				}
			}}, r)
		}))
		signIn := &websocket.DialOptions{Header: http.Header{"Authorization": {"Basic " + base64.StdEncoding.EncodeToString([]byte("blue:blue-password"))}}}
		conn, _, err := websocket.Dial(t.Context(), strings.Replace(port.URL, "http://", "ws://", 1), signIn)
		if err != nil {
			t.Fatal(err)
		}
		const stillOpen = 500 * time.Millisecond
		conn.SetReadDeadline(time.Now().Add(stillOpen))
		_, _, err = conn.ReadMessage()
		var slow net.Error
		isOpen := errors.As(err, &slow) && slow.Timeout()
		if isOpen != (name == "nothing") {
			t.Errorf("after %s the device is connected %v: %v", name, isOpen, err)
		}
		conn.CloseNow()
		port.Close()
	}
}

func TestAnOldPasswordEndsAlsoWhenItWasBeingChecked(t *testing.T) {
	s := newTestServer(t, nil)
	addMember(t, s, "blue", "Blue")
	const address, changed = "192.0.2.1", "another-password"
	if _, err := s.dir.CheckPassword(address, "blue", "blue-password"); err != nil {
		t.Fatal(err)
	}
	checkedBefore := s.dir.verified["blue"]
	if err := s.dir.SetPassword("blue", changed); err != nil {
		t.Fatal(err)
	}
	s.dir.verified["blue"] = checkedBefore
	if _, err := s.dir.CheckPassword(address, "blue", "blue-password"); err == nil {
		t.Error("the old password still works")
	}
	if _, err := s.dir.CheckPassword(address, "blue", changed); err != nil {
		t.Errorf("the new password was refused: %v", err)
	}
}

func TestADeviceGetsTheGroupsItsUserHasNow(t *testing.T) {
	s := newTestServer(t, nil)
	addMember(t, s, "blue", "Blue")
	addMember(t, s, "red", "Red")
	id, err := s.dir.Identity("blue", viaPassword)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.dir.SetGroups("blue", []string{"Red"}, []string{"Red"}); err != nil {
		t.Fatal(err)
	}
	c := s.hub.NewClient(KindTLS, "192.0.2.10:1", id)
	if !s.admit(c) || c.IsClosed() {
		t.Fatal("the device was refused")
	}
	if got := s.dir.Names(c.Identity().In); strings.Join(got, ",") != "Red" {
		t.Errorf("the device is in %v", got)
	}
}

func newVoiceAndRadioServer(t *testing.T) *Server {
	t.Helper()
	s := newTestServer(t, func(c *Config) {
		c.Voice = VoiceConfig{Enabled: true, Port: freePort(t), MaxUsers: 10}
		c.Meshtastic = MeshtasticConfig{Enabled: true, BrokerPort: freePort(t), Root: "msh/US", Channels: []MeshtasticChannel{{Name: "LongFast", Key: "AQ=="}}}
	})
	addMember(t, s, "blue", "Blue")
	addMember(t, s, "other", "Blue")
	return s
}

func dialRadio(t *testing.T, s *Server, user string) *mqtt.Client {
	t.Helper()
	url := "mqtt://127.0.0.1:" + strconv.Itoa(s.Config().Meshtastic.BrokerPort)
	c, err := mqtt.Dial(t.Context(), url, mqtt.ClientOptions{ClientID: user, Username: user, Password: user + "-password"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c
}

func radioEndsWithin(c *mqtt.Client, wait time.Duration) bool {
	select {
	case <-c.Done():
		return true
	case <-time.After(wait):
		return false
	}
}

func TestVoiceAndRadioEndWithTheAccount(t *testing.T) {
	const stillOpen = 300 * time.Millisecond
	for name, change := range endingChanges {
		s := newVoiceAndRadioServer(t)
		voice, isIn := callVoice(t, s, "blue", "blue-password")
		otherVoice, isOtherIn := callVoice(t, s, "other", "other-password")
		if !isIn || !isOtherIn {
			t.Fatal("the voice server refused an account")
		}
		radio, otherRadio := dialRadio(t, s, "blue"), dialRadio(t, s, "other")
		if err := change(s); err != nil {
			t.Fatal(err)
		}
		if !isClosedWithin(voice, linkWait) {
			t.Errorf("after %s the voice connection stayed open", name)
		}
		if !radioEndsWithin(radio, linkWait) {
			t.Errorf("after %s the radio connection stayed open", name)
		}
		if isClosedWithin(otherVoice, stillOpen) || radioEndsWithin(otherRadio, stillOpen) {
			t.Errorf("%s ended another user's connection", name)
		}
	}
}

func TestVoiceAndRadioEndWhenTheAccountChangesDuringTheSignIn(t *testing.T) {
	for name, change := range endingChanges {
		s := newVoiceAndRadioServer(t)
		checkVoice, checkRadio := s.voice.Auth, s.mesh.broker.Auth
		s.voice.Auth = func(user, pass, remote string) (*mumble.Identity, error) {
			id, err := checkVoice(user, pass, remote)
			return id, errors.Join(err, change(s))
		}
		voice, _ := callVoice(t, s, "blue", "blue-password")
		if !isClosedWithin(voice, linkWait) {
			t.Errorf("after %s the voice connection stayed open", name)
		}
		s = newVoiceAndRadioServer(t)
		checkRadio = s.mesh.broker.Auth
		s.mesh.broker.Auth = func(clientID, user, pass string, remote net.Addr) (func() bool, bool) {
			holds, ok := checkRadio(clientID, user, pass, remote)
			return holds, ok && change(s) == nil
		}
		url := "mqtt://127.0.0.1:" + strconv.Itoa(s.Config().Meshtastic.BrokerPort)
		radio, err := mqtt.Dial(t.Context(), url, mqtt.ClientOptions{ClientID: "blue", Username: "blue", Password: "blue-password"})
		if err == nil && !radioEndsWithin(radio, linkWait) {
			t.Errorf("after %s the radio connection stayed open", name)
		}
	}
}
