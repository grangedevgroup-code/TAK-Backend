package server

import (
	"bufio"
	"crypto/tls"
	"encoding/binary"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"testing"
	"time"
)

// Message numbers of the Mumble protocol.
const (
	mumbleVersion      = 0
	mumbleAuthenticate = 2
	mumbleReject       = 4
	mumbleServerSync   = 5
)

// callVoice signs in to the voice server and reports whether it let the user in.
func callVoice(t *testing.T, s *Server, name, password string) (*tls.Conn, bool) {
	t.Helper()
	conn, err := tls.Dial("tcp", "127.0.0.1:"+strconv.Itoa(s.Config().Voice.Port), &tls.Config{RootCAs: s.pki.ClientPool(), ServerName: "127.0.0.1"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	conn.SetDeadline(time.Now().Add(10 * time.Second))
	send := func(kind uint16, payload []byte) {
		head := binary.BigEndian.AppendUint32(binary.BigEndian.AppendUint16(nil, kind), uint32(len(payload)))
		conn.Write(append(head, payload...))
	}
	text := func(field byte, v string) []byte { return append([]byte{field<<3 | 2, byte(len(v))}, v...) }
	const opusField = 5 << 3
	send(mumbleVersion, []byte{1 << 3, 1})
	send(mumbleAuthenticate, append(append(text(1, name), text(2, password)...), opusField, 1))
	r := bufio.NewReader(conn)
	for {
		var head [6]byte
		if _, err := io.ReadFull(r, head[:]); err != nil {
			t.Logf("the connection of %s ended before an answer: %v", name, err)
			return conn, false
		}
		if _, err := io.CopyN(io.Discard, r, int64(binary.BigEndian.Uint32(head[2:]))); err != nil {
			t.Fatal(err)
		}
		switch binary.BigEndian.Uint16(head[:]) {
		case mumbleServerSync:
			return conn, true
		case mumbleReject:
			return conn, false
		}
	}
}

func TestVoiceSignInFollowsTheAccounts(t *testing.T) {
	s := newTestServer(t, func(c *Config) {
		c.Voice = VoiceConfig{Enabled: true, Port: freePort(t), Anonymous: true, MaxUsers: 10}
	})
	alice := addMember(t, s, "alice", "Blue")
	admin := adminHeaders(t, s)
	runCalls(t, s, alice, []apiCall{{"GET", "/api/voice", "", 200, `"users":[]`}})
	if _, in := callVoice(t, s, "alice", "wrong"); in {
		t.Error("a wrong password was accepted")
	}
	if _, in := callVoice(t, s, "ALICE", ""); in {
		t.Error("a guest took the name of an account")
	}
	if _, in := callVoice(t, s, "visitor", ""); !in {
		t.Error("a guest was refused while guests are allowed")
	}
	conn, in := callVoice(t, s, "alice", "alice-password")
	if !in {
		t.Fatal("the right password was refused")
	}
	st, body := doReq(t, http.DefaultClient, "GET", plainURL(s, "/api/voice"), nil, alice)
	page := jsonMap(t, body)
	if st != 200 || page["enabled"] != true || page["url"] != fmt.Sprintf("mumble://127.0.0.1:%d/", s.Config().Voice.Port) {
		t.Fatalf("the voice page is %d %s", st, body)
	}
	users := page["users"].([]any)
	i := slices.IndexFunc(users, func(u any) bool { return u.(map[string]any)["name"] == "alice" })
	if len(users) != 2 || i < 0 {
		t.Fatalf("the users are %v", users)
	}
	session := fmt.Sprint("/api/voice/users/", users[i].(map[string]any)["session"])
	runCalls(t, s, alice, []apiCall{{"DELETE", session, "", 403, ""}})
	runCalls(t, s, admin, []apiCall{
		{"DELETE", "/api/voice/users/none", "", 404, "no voice user"},
		{"DELETE", "/api/voice/users/999999", "", 404, "no voice user"},
		{"DELETE", session, "", 204, ""},
	})
	if _, err := io.Copy(io.Discard, conn); err != nil {
		t.Errorf("the removed user's connection ended with %v", err)
	}
	if _, err := s.UpdateConfig(func(c *Config) error { c.Voice.Anonymous = false; return nil }); err != nil {
		t.Fatal(err)
	}
	if _, in := callVoice(t, s, "late", ""); in {
		t.Error("a guest was let in after guests were turned off")
	}
}

func TestVoicePagesWithoutAVoiceServer(t *testing.T) {
	s := newTestServer(t, nil)
	s.refreshVoiceUser("nobody")
	s.refreshVoiceChannels()
	runCalls(t, s, adminHeaders(t, s), []apiCall{
		{"GET", "/api/voice", "", 200, `"enabled":false`},
		{"DELETE", "/api/voice/users/1", "", 404, "the voice server is off"},
	})
}
