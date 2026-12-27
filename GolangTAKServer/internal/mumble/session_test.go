package mumble

import (
	"crypto/tls"
	"net"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func signIn(t *testing.T, addr, name, pass string) *testClient {
	t.Helper()
	c, err := dialClient(t, addr, name, pass)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.nc.Close() })
	return c
}

func aboutUser(session uint32, field int, check func(pbMsg) bool) func([]byte) bool {
	return func(p []byte) bool {
		m, _ := pbParse(p)
		return uint32(m.uint(userStateSession)) == session && m.has(field) && check(m)
	}
}

func adminServer(t *testing.T) (*Server, string) {
	t.Helper()
	s, addr := startTestServer(t)
	accounts := s.Auth
	s.Auth = func(user, pass, remote string) (*Identity, error) {
		if user == "chief" {
			return &Identity{Name: "chief", Admin: true}, nil
		}
		return accounts(user, pass, remote)
	}
	return s, addr
}

func TestUserStatesReachEveryone(t *testing.T) {
	s, addr := adminServer(t)
	a, b, chief := signIn(t, addr, "alpha", "a"), signIn(t, addr, "bravo", "b"), signIn(t, addr, "chief", "")
	set := func(from *testClient, about uint32, field int, on bool) {
		from.write(msgUserState, pbBuf(nil).Uint(userStateSession, uint64(about)).Bool(field, on))
	}
	for _, on := range []bool{true, false} {
		set(a, a.session, userStateSelfDeaf, on)
		b.expect(msgUserState, aboutUser(a.session, userStateSelfDeaf, func(m pbMsg) bool { return m.bool(userStateSelfDeaf) == on }))
	}
	set(a, a.session, userStateSelfMute, false)
	b.expect(msgUserState, aboutUser(a.session, userStateSelfMute, func(m pbMsg) bool { return !m.bool(userStateSelfMute) }))
	for _, field := range []int{userStateMute, userStateDeaf} {
		set(chief, a.session, field, true)
		b.expect(msgUserState, aboutUser(a.session, field, func(m pbMsg) bool { return m.bool(field) }))
	}
	set(b, a.session, userStateMute, false)
	b.expect(msgPermissionDenied, nil)
	a.write(msgUDPTunnel, opusPacket(0, 1))
	b.expectNone(msgUDPTunnel, 200*time.Millisecond)

	long := strings.Repeat("é", maxCommentChars)
	a.write(msgUserState, pbBuf(nil).Str(userStateComment, "x"+long))
	b.expect(msgUserState, aboutUser(a.session, userStateComment, func(m pbMsg) bool {
		comment := m.str(userStateComment)
		return utf8.ValidString(comment) && len(comment) == maxCommentChars-1
	}))
	listen := uint64(a.chans["Lobby"])
	a.write(msgUserState, pbBuf(nil).Uint(userStateListenAdd, listen).Uint(userStateListenAdd, uint64(a.chans["Red"])))
	b.expect(msgUserState, aboutUser(a.session, userStateListenAdd, func(m pbMsg) bool {
		channels := m.uints(userStateListenAdd)
		return len(channels) == 1 && channels[0] == listen
	}))

	late := signIn(t, addr, "bravo", "b")
	b.expect(msgUserRemove, nil)
	for _, u := range s.Users() {
		if u.Name == "alpha" && (!u.Muted || !u.Deafened) {
			t.Errorf("the user list shows %+v", u)
		}
	}
	a.write(msgUserState, pbBuf(nil).Uint(userStateListenRemove, listen))
	late.expect(msgUserState, aboutUser(a.session, userStateListenRemove, func(pbMsg) bool { return true }))
}

func TestVoiceRequestsAreAnswered(t *testing.T) {
	s, addr := adminServer(t)
	s.SetChannels([]Channel{{Name: "Blue", Group: "Blue", Description: "Blue team only"}, {Name: "Lobby"}})
	a, b, chief := signIn(t, addr, "alpha", "a"), signIn(t, addr, "bravo", "b"), signIn(t, addr, "chief", "")
	permissions := func(c *testClient, channel uint32) uint64 {
		c.write(msgPermissionQuery, pbBuf(nil).Uint(permissionQueryChannel, uint64(channel)))
		m, _ := pbParse(c.expect(msgPermissionQuery, nil))
		return m.uint(permissionQueryPermissions)
	}
	blue := a.chans["Blue"]
	if mine, others, admins := permissions(a, blue), permissions(b, blue), permissions(chief, blue); mine != userPerms || others != permTraverse || admins != adminPerms {
		t.Errorf("permissions are %x, %x and %x", mine, others, admins)
	}
	a.write(msgPing, pbBuf(nil).Uint(pingTimestamp, 77))
	a.expect(msgPing, func(p []byte) bool { m, _ := pbParse(p); return m.uint(pingTimestamp) == 77 && m.has(pingGood) })
	a.write(msgCryptSetup, nil)
	a.expect(msgCryptSetup, func(p []byte) bool { m, _ := pbParse(p); return len(m.bytes(cryptSetupServerNonce)) == 16 })
	a.write(msgCryptSetup, pbBuf(nil).Bytes(cryptSetupClientNonce, make([]byte, 16)))
	a.write(msgUserStats, pbBuf(nil).Uint(userStatsSession, uint64(b.session)))
	a.expect(msgUserStats, func(p []byte) bool { m, _ := pbParse(p); return m.has(userStatsIdleSeconds) && m.bool(userStatsOpus) })
	b.write(msgUserState, pbBuf(nil).Str(userStateComment, "on call"))
	a.expect(msgUserState, aboutUser(b.session, userStateComment, func(pbMsg) bool { return true }))
	a.write(msgRequestBlob, pbBuf(nil).Uint(requestBlobUserComment, uint64(b.session)).Uint(requestBlobChannelDescription, uint64(blue)))
	a.expect(msgUserState, aboutUser(b.session, userStateComment, func(m pbMsg) bool { return m.str(userStateComment) == "on call" }))
	a.expect(msgChannelState, func(p []byte) bool { m, _ := pbParse(p); return m.str(channelStateDescription) == "Blue team only" })
	for _, kind := range []uint16{msgACL, msgBanList, msgUserList, msgChannelRemove, msgUserRemove} {
		a.write(kind, nil)
		a.expect(msgPermissionDenied, nil)
	}

	a.write(msgTextMessage, pbBuf(nil).Uint(textMessageSession, uint64(b.session)).Str(textMessageMessage, strings.Repeat("x", maxTextChars+1)))
	a.expect(msgPermissionDenied, func(p []byte) bool { m, _ := pbParse(p); return m.uint(permissionDeniedType) == denyTextTooLong })
	a.write(msgTextMessage, pbBuf(nil).Uint(textMessageSession, uint64(b.session)))
	a.write(msgTextMessage, pbBuf(nil).Uint(textMessageSession, uint64(b.session)).Str(textMessageMessage, "just you"))
	b.expect(msgTextMessage, func(p []byte) bool { m, _ := pbParse(p); return m.str(textMessageMessage) == "just you" })
	b.write(msgUserState, pbBuf(nil).Uint(userStateChannel, uint64(b.chans["Lobby"])))
	a.expect(msgUserState, aboutUser(b.session, userStateChannel, func(pbMsg) bool { return true }))
	a.write(msgTextMessage, pbBuf(nil).Uint(textMessageTree, 0).Uint(textMessageChannel, 999).Str(textMessageMessage, "everyone"))
	b.expect(msgTextMessage, func(p []byte) bool { m, _ := pbParse(p); return m.str(textMessageMessage) == "everyone" })

	whole := pbBuf(nil).Uint(targetChannel, 0).Bool(targetChildren, true)
	a.write(msgVoiceTarget, pbBuf(nil).Uint(voiceTargetID, 3).Bytes(voiceTargetTargets, []byte{0xff}).Bytes(voiceTargetTargets, whole))
	a.write(msgUDPTunnel, opusPacket(3, 1))
	if got := b.expect(msgUDPTunnel, nil); got[0]&0x1f != 1 {
		t.Errorf("a shout arrived with header %x", got[0])
	}
	a.write(msgVoiceTarget, pbBuf(nil).Uint(voiceTargetID, 3))
	a.write(msgVoiceTarget, pbBuf(nil).Uint(voiceTargetID, maxVoiceTargetID+1))
	a.write(msgUDPTunnel, opusPacket(3, 2))
	b.expectNone(msgUDPTunnel, 200*time.Millisecond)
	a.write(msgUDPTunnel, opusPacket(serverLoopbackTarget, 3))
	a.expect(msgUDPTunnel, nil)
	a.write(msgUDPTunnel, []byte{1<<5 | 1, 5})
	a.expect(msgUDPTunnel, func(p []byte) bool { return p[0]>>5 == 1 })

	for _, kind := range []uint16{msgUserState, msgTextMessage, msgVoiceTarget} {
		a.write(kind, []byte{0xff})
	}
	a.write(msgUserState, pbBuf(nil).Uint(userStateSession, 999))
	chief.write(msgUserRemove, pbBuf(nil).Uint(userRemoveSession, uint64(a.session)))
	b.expect(msgUserRemove, func(p []byte) bool { m, _ := pbParse(p); return uint32(m.uint(userRemoveSession)) == a.session })
	if s.Kick(a.session, "") {
		t.Error("a removed user could be removed again")
	}
}

func TestChangedChannelsReachConnectedUsers(t *testing.T) {
	s, addr := startTestServer(t)
	a, b := signIn(t, addr, "alpha", "a"), signIn(t, addr, "bravo", "b")
	lobby := uint64(a.chans["Lobby"])
	a.write(msgUserState, pbBuf(nil).Uint(userStateChannel, lobby).Uint(userStateListenAdd, lobby))
	b.expect(msgUserState, aboutUser(a.session, userStateChannel, func(pbMsg) bool { return true }))
	s.SetChannels([]Channel{{Name: "Blue", Group: "Blue"}, {Name: "Dispatch"}})
	b.expect(msgChannelState, func(p []byte) bool { m, _ := pbParse(p); return m.str(channelStateName) == "Dispatch" })
	b.expect(msgUserState, aboutUser(a.session, userStateChannel, func(m pbMsg) bool { return m.uint(userStateChannel) == 0 }))
	b.expect(msgChannelRemove, nil)
}

func TestWhoIsDisconnectedLeavesTheListAtOnce(t *testing.T) {
	s, addr := startTestServer(t)
	for range 20 {
		a := signIn(t, addr, "alpha", "a")
		if !s.Kick(a.session, "") {
			t.Fatal("a connected user was not found")
		}
		if listed := s.Users(); len(listed) != 0 {
			t.Fatalf("a disconnected user is still listed: %v", listed)
		}
	}
}

func TestANewcomerIsNotShownWhoLeftMeanwhile(t *testing.T) {
	s, addr := startTestServer(t)
	a := signIn(t, addr, "alpha", "a")
	isConnected := func() bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.users[a.session] != nil
	}
	s.Joined = func(string) {
		s.Kick(a.session, "")
		for deadline := time.Now().Add(5 * time.Second); isConnected() && time.Now().Before(deadline); {
			time.Sleep(time.Millisecond)
		}
	}
	if b := signIn(t, addr, "bravo", "b"); b.shown[a.session] {
		t.Error("someone who left during the sign-in is shown as connected")
	}
}

func TestAReplacedConnectionIsNotShownToTheNewOne(t *testing.T) {
	_, addr := startTestServer(t)
	first := signIn(t, addr, "alpha", "a")
	if second := signIn(t, addr, "alpha", "a"); second.shown[first.session] {
		t.Error("the replaced connection is shown to the new one")
	}
}

func TestSignInLimits(t *testing.T) {
	s, addr := startTestServer(t)
	if _, err := dialClient(t, addr, "bad\x01name", "a"); err == nil || !strings.Contains(err.Error(), "invalid user name") {
		t.Errorf("a control character in the name gave %v", err)
	}
	s.mu.Lock()
	s.MaxUsers = 1
	s.mu.Unlock()
	signIn(t, addr, "alpha", "a")
	if _, err := dialClient(t, addr, "bravo", "b"); err == nil || !strings.Contains(err.Error(), "full") {
		t.Errorf("a full server gave %v", err)
	}
	for name, messages := range map[string][][]byte{
		"a request before sign-in": {frame(msgTextMessage, nil)},
		"an unreadable sign-in":    {frame(msgAuthenticate, []byte{0xff})},
		"a huge first message":     {{0, msgPing, 0xff, 0, 0, 0}},
	} {
		nc, err := tls.Dial("tcp", addr, &tls.Config{InsecureSkipVerify: true})
		if err != nil {
			t.Fatal(err)
		}
		c := &testClient{t: t, nc: nc, msgs: make(chan [2]any, 100)}
		c.write(msgPing, pbBuf(nil).Uint(pingTimestamp, 1))
		for _, m := range messages {
			nc.Write(m)
		}
		nc.SetReadDeadline(time.Now().Add(5 * time.Second))
		buf := make([]byte, 4096)
		for err == nil {
			_, err = nc.Read(buf)
		}
		if timeout, ok := err.(net.Error); ok && timeout.Timeout() {
			t.Errorf("%s kept the connection open", name)
		}
		nc.Close()
	}
	s.Close()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Serve(ln); err != net.ErrClosed {
		t.Errorf("a closed server answered %v", err)
	}
}
