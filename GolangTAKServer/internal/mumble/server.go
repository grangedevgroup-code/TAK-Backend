package mumble

import (
	"bufio"
	"crypto/rand"
	"crypto/tls"
	"encoding/binary"
	"errors"
	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/guard"
	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/memory"
	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/textcut"
	"io"
	"log/slog"
	"maps"
	"net"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/safe"
)

const (
	msgVersion = iota
	msgUDPTunnel
	msgAuthenticate
	msgPing
	msgReject
	msgServerSync
	msgChannelRemove
	msgChannelState
	msgUserRemove
	msgUserState
	msgBanList
	msgTextMessage
	msgPermissionDenied
	msgACL
	msgQueryUsers
	msgCryptSetup
	msgContextActionModify
	msgContextAction
	msgUserList
	msgVoiceTarget
	msgPermissionQuery
	msgCodecVersion
	msgUserStats
	msgRequestBlob
	msgServerConfig
	msgSuggestConfig
)

const (
	permWrite       = 0x1
	permTraverse    = 0x2
	permEnter       = 0x4
	permSpeak       = 0x8
	permMuteDeafen  = 0x10
	permMove        = 0x20
	permWhisper     = 0x100
	permTextMessage = 0x200
	permListen      = 0x800
	permKick        = 0x10000

	userPerms  = permTraverse | permEnter | permSpeak | permWhisper | permTextMessage | permListen
	adminPerms = userPerms | permWrite | permMuteDeafen | permMove | permKick

	maxMessageBytes   = 8 << 20
	maxSignInBytes    = 64 << 10
	packetQueue       = 1024
	maxTextChars      = 5000
	maxImageTextChars = 131072
	maxCommentChars   = 5000
	maxBandwidthBPS   = 558000
	serverVersion     = 1<<16 | 4<<8

	acceptRetryPause     = 50 * time.Millisecond
	handshakeTimeout     = 15 * time.Second
	signInTimeout        = 30 * time.Second
	idleReadTimeout      = 45 * time.Second
	writeTimeout         = 15 * time.Second
	maxNameChars         = 128
	maxVoiceTargetID     = 30
	serverLoopbackTarget = 31
)

type Channel struct {
	ID          uint32
	Parent      uint32
	Name        string
	Description string
	Group       string
	Position    int
}

type Identity struct {
	Name   string
	Groups []string
	Admin  bool
	// Guest is set for people without an account, who never replace someone already connected.
	Guest bool
	// Holds reports whether the sign-in still counts, or is nil when it always does.
	Holds func() bool
}

type AuthFunc func(user, pass, remote string) (*Identity, error)

var ErrRejected = errors.New("rejected")

type UserInfo struct {
	Session  uint32    `json:"session"`
	Name     string    `json:"name"`
	Channel  string    `json:"channel"`
	Remote   string    `json:"remote"`
	Muted    bool      `json:"muted"`
	Deafened bool      `json:"deafened"`
	Since    time.Time `json:"since"`
}

type Server struct {
	Auth AuthFunc
	// Joined is told the name of an account whose connection was just listed.
	Joined   func(name string)
	Log      *slog.Logger
	Name     string
	Welcome  string
	MaxUsers int

	mu          sync.Mutex
	channels    map[uint32]*Channel
	nextChannel uint32
	users       map[uint32]*user
	nextSession uint32
	lns         []net.Listener
	closed      bool
	wg          sync.WaitGroup
	handlers    safe.Handlers

	udp *net.UDPConn

	VoicePackets atomic.Int64
}

type target struct {
	sessions []uint32
	channels []uint32
	children bool
}

type user struct {
	s         *Server
	nc        net.Conn
	session   uint32
	name      string
	guest     bool
	holds     func() bool
	access    atomic.Pointer[access]
	channel   uint32
	selfMute  bool
	selfDeaf  bool
	mute      bool
	deaf      bool
	comment   string
	listening map[uint32]bool
	targets   map[uint32]target
	out       *memory.Queue[*memory.Packet]
	done      chan struct{}
	closeOnce sync.Once
	since     time.Time
	lastSeen  atomic.Int64
	crypt     *cryptState
	udpAddr   atomic.Pointer[net.UDPAddr]
	opus      bool
}

// access is what a user may do, replaced as a whole when the account changes.
type access struct {
	groups []string
	admin  bool
}

func (u *user) isAdmin() bool {
	a := u.access.Load()
	return a != nil && a.admin
}

func (u *user) inGroup(name string) bool {
	a := u.access.Load()
	return a != nil && slices.Contains(a.groups, name)
}

func NewServer(name string) *Server {
	s := &Server{
		Name:        name,
		MaxUsers:    200,
		channels:    map[uint32]*Channel{},
		users:       map[uint32]*user{},
		nextChannel: 1,
		nextSession: 1,
		Log:         slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
	s.channels[0] = &Channel{ID: 0, Name: name}
	return s
}

func (s *Server) SetChannels(list []Channel) {
	s.mu.Lock()
	byName := map[string]*Channel{}
	for _, c := range s.channels {
		if c.ID != 0 {
			byName[c.Name] = c
		}
	}
	keep := map[uint32]bool{0: true}
	var added []*Channel
	for _, c := range list {
		if old, ok := byName[c.Name]; ok {
			changed := *old
			changed.Description, changed.Group, changed.Position = c.Description, c.Group, c.Position
			s.channels[old.ID] = &changed
			keep[old.ID] = true
			continue
		}
		nc := c
		nc.ID = s.nextChannel
		s.nextChannel++
		s.channels[nc.ID] = &nc
		keep[nc.ID] = true
		added = append(added, &nc)
	}
	var removed []uint32
	for id := range s.channels {
		if !keep[id] {
			removed = append(removed, id)
			delete(s.channels, id)
		}
	}
	var moved []*user
	for _, u := range s.users {
		if !keep[u.channel] {
			u.channel = 0
			moved = append(moved, u)
		}
		for id := range u.listening {
			if !keep[id] {
				delete(u.listening, id)
			}
		}
	}
	users := s.userList()
	s.mu.Unlock()
	for _, c := range added {
		for _, u := range users {
			u.send(msgChannelState, s.channelState(c, u))
		}
	}
	for _, u := range moved {
		s.broadcast(msgUserState, pbBuf(nil).Uint(userStateSession, uint64(u.session)).Uint(userStateChannel, 0))
	}
	for _, id := range removed {
		s.broadcast(msgChannelRemove, pbBuf(nil).Uint(channelRemoveChannel, uint64(id)))
	}
}

func (s *Server) userList() []*user {
	out := make([]*user, 0, len(s.users))
	for _, u := range s.users {
		out = append(out, u)
	}
	return out
}

// present lists the users without those whose connection is closed, who are removed once their last message is handled.
func (s *Server) present() []*user {
	return slices.DeleteFunc(s.userList(), (*user).isClosed)
}

func (s *Server) Users() []UserInfo {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []UserInfo
	for _, u := range s.present() {
		ch := ""
		if c, ok := s.channels[u.channel]; ok {
			ch = c.Name
		}
		out = append(
			out,
			UserInfo{
				Session:  u.session,
				Name:     u.name,
				Channel:  ch,
				Remote:   u.nc.RemoteAddr().String(),
				Muted:    u.mute || u.selfMute,
				Deafened: u.deaf || u.selfDeaf,
				Since:    u.since,
			},
		)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// Refresh applies a changed account to its connected users, or disconnects them when the account is gone.
func (s *Server) Refresh(name string, id *Identity) {
	s.mu.Lock()
	var gone, moved []*user
	for _, u := range s.users {
		if u.guest || !strings.EqualFold(u.name, name) {
			continue
		}
		if id == nil || (u.holds != nil && !u.holds()) {
			gone = append(gone, u)
			continue
		}
		u.access.Store(&access{groups: id.Groups, admin: id.Admin && u.isAdmin()})
		if c, ok := s.channels[u.channel]; ok && !s.canEnter(u, c) {
			u.channel = 0
			moved = append(moved, u)
		}
		for cid := range u.listening {
			if c, ok := s.channels[cid]; !ok || !s.canEnter(u, c) {
				delete(u.listening, cid)
			}
		}
	}
	s.mu.Unlock()
	for _, u := range gone {
		s.Kick(u.session, "your account changed; sign in again")
	}
	for _, u := range moved {
		s.broadcast(msgUserState, pbBuf(nil).Uint(userStateSession, uint64(u.session)).Uint(userStateChannel, 0))
	}
}

func (s *Server) Kick(session uint32, reason string) bool {
	s.mu.Lock()
	u, ok := s.users[session]
	s.mu.Unlock()
	if ok {
		u.sendNow(msgUserRemove, pbBuf(nil).Uint(userRemoveSession, uint64(session)).Str(userRemoveReason, reason))
		u.close()
	}
	return ok
}

func (s *Server) Serve(ln net.Listener) error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		ln.Close()
		return net.ErrClosed
	}
	s.lns = append(s.lns, ln)
	s.mu.Unlock()
	for {
		nc, err := ln.Accept()
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return nil
			}
			time.Sleep(acceptRetryPause)
			continue
		}
		s.handlers.Go(s.Log, "voice connection", nc, func() { s.serveConn(nc) })
	}
}

func (s *Server) Close() {
	s.mu.Lock()
	s.closed = true
	for _, l := range s.lns {
		l.Close()
	}
	if s.udp != nil {
		s.udp.Close()
	}
	s.mu.Unlock()
	s.handlers.Stop()
	s.wg.Wait()
}

func frame(typ uint16, payload []byte) []byte {
	out := make([]byte, 6, 6+len(payload))
	binary.BigEndian.PutUint16(out, typ)
	binary.BigEndian.PutUint32(out[2:], uint32(len(payload)))
	return append(out, payload...)
}

func (u *user) send(typ uint16, payload []byte) {
	if !u.offer(typ, payload) {
		u.close()
	}
}

// offer queues a message and reports whether the user can go on, which only voice may miss.
func (u *user) offer(typ uint16, payload []byte) bool {
	return u.out.Offer(memory.NewPacket(frame(typ, payload))) || typ == msgUDPTunnel
}

func (u *user) sendNow(typ uint16, payload []byte) {
	u.nc.SetWriteDeadline(time.Now().Add(5 * time.Second))
	u.nc.Write(frame(typ, payload))
}

func (u *user) isClosed() bool {
	select {
	case <-u.done:
		return true
	default:
		return false
	}
}

func (u *user) close() {
	u.closeOnce.Do(func() {
		close(u.done)
		u.out.Close()
		u.nc.Close()
	})
}

func (s *Server) broadcast(typ uint16, payload []byte) {
	s.mu.Lock()
	users := s.userList()
	s.mu.Unlock()
	for _, u := range users {
		u.send(typ, payload)
	}
}

func (s *Server) canEnter(u *user, c *Channel) bool {
	return c.Group == "" || u.isAdmin() || u.inGroup(c.Group)
}

func (s *Server) perms(u *user, c *Channel) uint64 {
	if !s.canEnter(u, c) {
		return permTraverse
	}
	if u.isAdmin() {
		return adminPerms
	}
	return userPerms
}

func (s *Server) channelState(c *Channel, u *user) []byte {
	b := pbBuf(nil).Uint(channelStateChannel, uint64(c.ID))
	if c.ID != 0 {
		b = b.Uint(channelStateParent, uint64(c.Parent))
	}
	b = b.Str(channelStateName, c.Name)
	if c.Description != "" {
		b = b.Str(channelStateDescription, c.Description)
	}
	b = b.Int(channelStatePosition, int64(c.Position))
	if c.Group != "" {
		b = b.Bool(channelStateEnterRestricted, true).Bool(channelStateCanEnter, s.canEnter(u, c))
	}
	return b
}

func (u *user) state(full bool) []byte {
	b := pbBuf(
		nil,
	).Uint(userStateSession, uint64(u.session)).
		Str(userStateName, u.name).
		Uint(userStateChannel, uint64(u.channel))
	if full || u.selfMute {
		b = b.Bool(userStateSelfMute, u.selfMute)
	}
	if full || u.selfDeaf {
		b = b.Bool(userStateSelfDeaf, u.selfDeaf)
	}
	if u.mute {
		b = b.Bool(userStateMute, true)
	}
	if u.deaf {
		b = b.Bool(userStateDeaf, true)
	}
	if u.comment != "" {
		b = b.Str(userStateComment, u.comment)
	}
	for id := range u.listening {
		b = b.Uint(userStateListenAdd, uint64(id))
	}
	return b
}

func (s *Server) serveConn(nc net.Conn) {
	defer nc.Close()
	if tc, ok := nc.(*tls.Conn); ok {
		if err := guard.Handshake(tc, handshakeTimeout); err != nil {
			return
		}
	}
	br := bufio.NewReader(nc)
	held := memory.Reading.Hold(true, func() { nc.Close() })
	defer held.Close()
	u := &user{
		s:         s,
		nc:        nc,
		out:       memory.NewQueue[*memory.Packet](memory.Waiting, packetQueue),
		done:      make(chan struct{}),
		listening: map[uint32]bool{},
		targets:   map[uint32]target{},
		since:     time.Now(),
	}
	u.lastSeen.Store(time.Now().UnixNano())
	go u.writer()
	defer s.remove(u)
	u.send(
		msgVersion,
		pbBuf(
			nil,
		).Uint(versionV1, serverVersion).
			Uint(versionV2, serverVersionV2).
			Str(versionRelease, "GolangTAKServer").
			Str(versionOS, "GolangTAKServer").
			Str(versionOSVersion, ""),
	)
	authed := false
	for {
		deadline := time.Now().Add(idleReadTimeout)
		if !authed {
			deadline = u.since.Add(signInTimeout)
		}
		nc.SetReadDeadline(deadline)
		var hdr [6]byte
		if _, err := io.ReadFull(br, hdr[:]); err != nil {
			return
		}
		typ := binary.BigEndian.Uint16(hdr[:])
		n := binary.BigEndian.Uint32(hdr[2:])
		if n > maxMessageBytes || (!authed && n > maxSignInBytes) {
			return
		}
		payload, err := held.Read(br, int(n), 0)
		if err != nil {
			return
		}
		u.lastSeen.Store(time.Now().UnixNano())
		if !authed {
			switch typ {
			case msgVersion, msgPing:
				if typ == msgPing {
					u.send(msgPing, pingReply(payload))
				}
				continue
			case msgAuthenticate:
				if !s.authenticate(u, payload) {
					return
				}
				authed = true
				held.SignedIn()
				guard.SignedIn(u.nc)
				continue
			default:
				return
			}
		}
		if err := s.handle(u, typ, payload); err != nil {
			return
		}
	}
}

func (u *user) writer() {
	bw := bufio.NewWriter(u.nc)
	for {
		select {
		case <-u.done:
			return
		case <-u.out.Ready():
			packet, ok := u.out.Next()
			if !ok {
				continue
			}
			u.nc.SetWriteDeadline(time.Now().Add(writeTimeout))
			if _, err := bw.Write(packet.Data); err != nil {
				u.close()
				return
			}
			if u.out.Len() == 0 {
				if err := bw.Flush(); err != nil {
					u.close()
					return
				}
			}
		}
	}
}

func pingReply(payload []byte) []byte {
	m, _ := pbParse(payload)
	return pbBuf(nil).Uint(pingTimestamp, m.uint(pingTimestamp))
}

func (s *Server) reject(u *user, kind int, reason string) {
	u.sendNow(msgReject, pbBuf(nil).Uint(rejectType, uint64(kind)).Str(rejectReason, reason))
}

func validName(n string) bool {
	if n == "" || len(n) > maxNameChars {
		return false
	}
	for _, r := range n {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	return true
}

func sameHost(a, b net.Conn) bool {
	first, _, err1 := net.SplitHostPort(a.RemoteAddr().String())
	second, _, err2 := net.SplitHostPort(b.RemoteAddr().String())
	return err1 == nil && err2 == nil && first == second
}

func (s *Server) authenticate(u *user, payload []byte) bool {
	m, err := pbParse(payload)
	if err != nil {
		return false
	}
	name := strings.TrimSpace(m.str(authenticateUsername))
	if !validName(name) {
		s.reject(u, rejectInvalidUsername, "invalid user name")
		return false
	}
	u.opus = m.bool(authenticateOpus)
	id, err := s.Auth(name, m.str(authenticatePassword), u.nc.RemoteAddr().String())
	if err != nil {
		s.reject(u, rejectWrongPassword, "wrong user name or password; use your TAK server account")
		s.Log.Warn("voice sign-in failed", "user", name, "remote", u.nc.RemoteAddr().String())
		return false
	}
	u.name, u.guest, u.holds = id.Name, id.Guest, id.Holds
	u.access.Store(&access{groups: id.Groups, admin: id.Admin})
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return false
	}
	var old *user
	for _, o := range s.users {
		if strings.EqualFold(o.name, u.name) {
			old = o
		}
	}
	if old != nil && u.guest && !(old.guest && sameHost(old.nc, u.nc)) {
		s.mu.Unlock()
		s.reject(u, rejectUsernameInUse, "someone with this name is already connected")
		return false
	}
	if old == nil && s.MaxUsers > 0 && len(s.users) >= s.MaxUsers {
		s.mu.Unlock()
		s.reject(u, rejectServerFull, "the voice server is full")
		return false
	}
	u.session = s.nextSession
	s.nextSession++
	u.crypt = newCryptState()
	s.users[u.session] = u
	s.mu.Unlock()
	// The account may have changed after the sign-in and before this connection was listed.
	if s.Joined != nil && !u.guest {
		s.Joined(u.name)
	}
	if old != nil {
		old.sendNow(
			msgUserRemove,
			pbBuf(
				nil,
			).Uint(userRemoveSession, uint64(old.session)).
				Str(userRemoveReason, "signed in from another device"),
		)
		old.close()
	}
	u.send(
		msgCryptSetup,
		pbBuf(
			nil,
		).Bytes(cryptSetupKey, u.crypt.key[:]).
			Bytes(cryptSetupClientNonce, u.crypt.decryptIV[:]).
			Bytes(cryptSetupServerNonce, u.crypt.encryptIV[:]),
	)
	u.send(
		msgCodecVersion,
		pbBuf(
			nil,
		).Int(codecVersionAlpha, celtAlphaBitstream).
			Int(codecVersionBeta, 0).
			Bool(codecVersionPreferAlpha, true).
			Bool(codecVersionOpus, true),
	)
	rights := s.introduce(u)
	welcome := s.Welcome
	if welcome == "" {
		welcome = "Welcome to " + s.Name + " voice."
	}
	u.send(
		msgServerSync,
		pbBuf(
			nil,
		).Uint(serverSyncSession, uint64(u.session)).
			Uint(serverSyncMaxBandwidth, maxBandwidthBPS).
			Str(serverSyncWelcome, welcome).
			Uint(serverSyncPermissions, rights),
	)
	u.send(
		msgServerConfig,
		pbBuf(
			nil,
		).Uint(serverConfigMaxBandwidth, maxBandwidthBPS).
			Str(serverConfigWelcome, welcome).
			Bool(serverConfigAllowHTML, true).
			Uint(serverConfigMessageLength, maxTextChars).
			Uint(serverConfigImageMessageLength, maxImageTextChars).
			Uint(serverConfigMaxUsers, uint64(s.MaxUsers)).
			Bool(serverConfigRecordingAllowed, false),
	)
	s.Log.Info("voice user connected", "user", u.name, "remote", u.nc.RemoteAddr().String())
	return true
}

// introduce shows a new user the channels and people, tells the others about them, and returns their rights in the root channel.
func (s *Server) introduce(u *user) uint64 {
	var full []*user
	tell := func(to *user, typ uint16, payload []byte) {
		if !to.offer(typ, payload) {
			full = append(full, to)
		}
	}
	// Whoever leaves or joins after this lock is announced after these lists.
	s.mu.Lock()
	for _, id := range slices.Sorted(maps.Keys(s.channels)) {
		tell(u, msgChannelState, s.channelState(s.channels[id], u))
	}
	others := s.present()
	for _, o := range others {
		if o != u {
			tell(u, msgUserState, o.state(true))
		}
	}
	mine := u.state(true)
	for _, o := range others {
		tell(o, msgUserState, mine)
	}
	rights := s.perms(u, s.channels[0])
	s.mu.Unlock()
	// Closing can wait for the other side, which must not hold up everybody else.
	for _, o := range full {
		o.close()
	}
	return rights
}

func (s *Server) remove(u *user) {
	u.close()
	s.mu.Lock()
	cur, ok := s.users[u.session]
	if ok && cur == u {
		delete(s.users, u.session)
	}
	s.mu.Unlock()
	if ok && cur == u {
		s.broadcast(msgUserRemove, pbBuf(nil).Uint(userRemoveSession, uint64(u.session)))
		s.Log.Info("voice user disconnected", "user", u.name)
	}
}

func (s *Server) handle(u *user, typ uint16, payload []byte) error {
	switch typ {
	case msgPing:
		m, _ := pbParse(payload)
		b := pbBuf(nil).Uint(pingTimestamp, m.uint(pingTimestamp))
		if u.crypt != nil {
			b = b.Uint(pingGood, uint64(u.crypt.good.Load())).
				Uint(pingLate, uint64(u.crypt.late.Load())).
				Uint(pingLost, uint64(u.crypt.lost.Load())).
				Uint(pingResync, 0)
		}
		u.send(msgPing, b)
	case msgUDPTunnel:
		// Voice sent over TCP means the UDP path stopped working.
		u.udpAddr.Store(nil)
		s.voice(u, payload, false)
	case msgUserState:
		return s.userState(u, payload)
	case msgTextMessage:
		s.textMessage(u, payload)
	case msgVoiceTarget:
		m, err := pbParse(payload)
		if err != nil {
			return nil
		}
		id := uint32(m.uint(voiceTargetID))
		if id < 1 || id > maxVoiceTargetID {
			return nil
		}
		var t target
		for _, raw := range m.all(voiceTargetTargets) {
			tm, err := pbParse(raw)
			if err != nil {
				continue
			}
			for _, sid := range tm.uints(targetSession) {
				t.sessions = append(t.sessions, uint32(sid))
			}
			if tm.has(targetChannel) {
				t.channels = append(t.channels, uint32(tm.uint(targetChannel)))
				t.children = t.children || tm.bool(targetChildren)
			}
		}
		s.mu.Lock()
		if len(t.sessions)+len(t.channels) == 0 {
			delete(u.targets, id)
		} else {
			u.targets[id] = t
		}
		s.mu.Unlock()
	case msgPermissionQuery:
		m, _ := pbParse(payload)
		id := uint32(m.uint(permissionQueryChannel))
		s.mu.Lock()
		c, ok := s.channels[id]
		s.mu.Unlock()
		if ok {
			u.send(
				msgPermissionQuery,
				pbBuf(nil).Uint(permissionQueryChannel, uint64(id)).Uint(permissionQueryPermissions, s.perms(u, c)),
			)
		}
	case msgCryptSetup:
		m, _ := pbParse(payload)
		if civ := m.bytes(cryptSetupClientNonce); len(civ) == 16 {
			u.crypt.mu.Lock()
			copy(u.crypt.decryptIV[:], civ)
			u.crypt.mu.Unlock()
		} else {
			u.crypt.mu.Lock()
			nonce := slices.Clone(u.crypt.encryptIV[:])
			u.crypt.mu.Unlock()
			u.send(msgCryptSetup, pbBuf(nil).Bytes(cryptSetupServerNonce, nonce))
		}
	case msgUserStats:
		m, _ := pbParse(payload)
		sid := uint32(m.uint(userStatsSession))
		s.mu.Lock()
		o, ok := s.users[sid]
		s.mu.Unlock()
		if ok {
			b := pbBuf(
				nil,
			).Uint(userStatsSession, uint64(sid)).
				Uint(userStatsOnlineSeconds, uint64(time.Since(o.since)/time.Second)).
				Uint(userStatsIdleSeconds, uint64(time.Since(time.Unix(0, o.lastSeen.Load()))/time.Second)).
				Bool(userStatsOpus, o.opus)
			u.send(msgUserStats, b)
		}
	case msgRequestBlob:
		m, _ := pbParse(payload)
		for _, sid := range m.uints(requestBlobUserComment) {
			s.mu.Lock()
			o, ok := s.users[uint32(sid)]
			var comment string
			if ok {
				comment = o.comment
			}
			s.mu.Unlock()
			if ok {
				u.send(msgUserState, pbBuf(nil).Uint(userStateSession, sid).Str(userStateComment, comment))
			}
		}
		for _, cid := range m.uints(requestBlobChannelDescription) {
			s.mu.Lock()
			c, ok := s.channels[uint32(cid)]
			s.mu.Unlock()
			if ok {
				u.send(
					msgChannelState,
					pbBuf(nil).Uint(channelStateChannel, cid).Str(channelStateDescription, c.Description),
				)
			}
		}
	case msgACL,
		msgBanList,
		msgQueryUsers,
		msgUserList,
		msgChannelState,
		msgChannelRemove,
		msgContextAction,
		msgUserRemove:
		if typ == msgUserRemove && u.isAdmin() {
			m, _ := pbParse(payload)
			s.Kick(uint32(m.uint(userRemoveSession)), firstNonEmpty(m.str(userRemoveReason), "removed by "+u.name))
			return nil
		}
		u.send(
			msgPermissionDenied,
			pbBuf(
				nil,
			).Uint(permissionDeniedType, denyPermission).
				Uint(permissionDeniedPermission, permWrite).
				Uint(permissionDeniedSession, uint64(u.session)).
				Str(permissionDeniedReason, "managed by the TAK server"),
		)
	}
	return nil
}

func firstNonEmpty(v ...string) string {
	for _, s := range v {
		if s != "" {
			return s
		}
	}
	return ""
}

func (s *Server) userState(u *user, payload []byte) error {
	m, err := pbParse(payload)
	if err != nil {
		return nil
	}
	sid := u.session
	if m.has(userStateSession) {
		sid = uint32(m.uint(userStateSession))
	}
	s.mu.Lock()
	t, ok := s.users[sid]
	if !ok {
		s.mu.Unlock()
		return nil
	}
	self := t == u
	if !self && !u.isAdmin() {
		s.mu.Unlock()
		u.send(
			msgPermissionDenied,
			pbBuf(
				nil,
			).Uint(permissionDeniedType, denyPermission).
				Uint(permissionDeniedPermission, permMove).
				Uint(permissionDeniedSession, uint64(sid)),
		)
		return nil
	}
	out := pbBuf(nil).Uint(userStateSession, uint64(sid)).Uint(userStateActor, uint64(u.session))
	changed := false
	if m.has(userStateChannel) {
		cid := uint32(m.uint(userStateChannel))
		c, ok := s.channels[cid]
		if !ok || !s.canEnter(t, c) {
			s.mu.Unlock()
			u.send(
				msgPermissionDenied,
				pbBuf(
					nil,
				).Uint(permissionDeniedType, denyPermission).
					Uint(permissionDeniedPermission, permEnter).
					Uint(permissionDeniedChannel, uint64(cid)).
					Uint(permissionDeniedSession, uint64(sid)),
			)
			return nil
		}
		t.channel = cid
		out = out.Uint(userStateChannel, uint64(cid))
		changed = true
	}
	if self && m.has(userStateSelfMute) {
		t.selfMute = m.bool(userStateSelfMute)
		if !t.selfMute {
			t.selfDeaf = false
		}
		out = out.Bool(userStateSelfMute, t.selfMute)
		changed = true
	}
	if self && m.has(userStateSelfDeaf) {
		t.selfDeaf = m.bool(userStateSelfDeaf)
		if t.selfDeaf {
			t.selfMute = true
			out = out.Bool(userStateSelfMute, true)
		}
		out = out.Bool(userStateSelfDeaf, t.selfDeaf)
		changed = true
	}
	if u.isAdmin() && !self && m.has(userStateMute) {
		t.mute = m.bool(userStateMute)
		out = out.Bool(userStateMute, t.mute)
		changed = true
	}
	if u.isAdmin() && !self && m.has(userStateDeaf) {
		t.deaf = m.bool(userStateDeaf)
		out = out.Bool(userStateDeaf, t.deaf)
		changed = true
	}
	if self && m.has(userStateComment) {
		c := textcut.Bytes(m.str(userStateComment), maxCommentChars)
		t.comment = c
		out = out.Str(userStateComment, c)
		changed = true
	}
	if self {
		for _, id := range m.uints(userStateListenAdd) {
			if c, ok := s.channels[uint32(id)]; ok && s.canEnter(t, c) && len(t.listening) < 32 {
				t.listening[uint32(id)] = true
				out = out.Uint(userStateListenAdd, id)
				changed = true
			}
		}
		for _, id := range m.uints(userStateListenRemove) {
			delete(t.listening, uint32(id))
			out = out.Uint(userStateListenRemove, id)
			changed = true
		}
	}
	s.mu.Unlock()
	if changed {
		s.broadcast(msgUserState, out)
	}
	return nil
}

// channelTree adds a channel and the channels below it that the user may enter.
func (s *Server) channelTree(u *user, id uint32, out map[uint32]bool) {
	if c, ok := s.channels[id]; !ok || !s.canEnter(u, c) {
		return
	}
	out[id] = true
	for _, c := range s.channels {
		if c.ID != 0 && c.Parent == id && !out[c.ID] {
			s.channelTree(u, c.ID, out)
		}
	}
}

func (s *Server) textMessage(u *user, payload []byte) {
	m, err := pbParse(payload)
	if err != nil {
		return
	}
	text := m.str(textMessageMessage)
	if text == "" {
		return
	}
	if len(text) > maxImageTextChars || (len(text) > maxTextChars && !strings.Contains(text, "<img")) {
		u.send(msgPermissionDenied, pbBuf(nil).Uint(permissionDeniedType, denyTextTooLong))
		return
	}
	s.mu.Lock()
	recipients := map[*user]bool{}
	for _, sid := range m.uints(textMessageSession) {
		if o, ok := s.users[uint32(sid)]; ok {
			recipients[o] = true
		}
	}
	chans := map[uint32]bool{}
	for _, cid := range m.uints(textMessageChannel) {
		chans[uint32(cid)] = true
	}
	for _, cid := range m.uints(textMessageTree) {
		s.channelTree(u, uint32(cid), chans)
	}
	for cid := range chans {
		c, ok := s.channels[cid]
		if !ok || !s.canEnter(u, c) {
			continue
		}
		for _, o := range s.users {
			if o.channel == cid {
				recipients[o] = true
			}
		}
	}
	delete(recipients, u)
	s.mu.Unlock()
	msg := pbBuf(nil).Uint(textMessageActor, uint64(u.session))
	for _, sid := range m.uints(textMessageSession) {
		msg = msg.Uint(textMessageSession, sid)
	}
	for _, cid := range m.uints(textMessageChannel) {
		msg = msg.Uint(textMessageChannel, cid)
	}
	for _, cid := range m.uints(textMessageTree) {
		msg = msg.Uint(textMessageTree, cid)
	}
	msg = msg.Str(textMessageMessage, text)
	for o := range recipients {
		o.send(msgTextMessage, msg)
	}
}

func appendVarint(b []byte, v uint64) []byte {
	switch {
	case v < 0x80:
		return append(b, byte(v))
	case v < 0x4000:
		return append(b, byte(v>>8)|0x80, byte(v))
	case v < 0x200000:
		return append(b, byte(v>>16)|0xc0, byte(v>>8), byte(v))
	case v < 0x10000000:
		return append(b, byte(v>>24)|0xe0, byte(v>>16), byte(v>>8), byte(v))
	case v < 0x100000000:
		return append(b, 0xf0, byte(v>>24), byte(v>>16), byte(v>>8), byte(v))
	}
	return append(
		b,
		0xf4,
		byte(v>>56),
		byte(v>>48),
		byte(v>>40),
		byte(v>>32),
		byte(v>>24),
		byte(v>>16),
		byte(v>>8),
		byte(v),
	)
}

func (s *Server) voice(u *user, data []byte, viaUDP bool) {
	if len(data) < 2 {
		return
	}
	kind := data[0] >> 5
	tgt := data[0] & 0x1f
	if kind == 1 {
		u.sendVoice(data, viaUDP)
		return
	}
	s.mu.Lock()
	if u.mute || u.selfMute {
		s.mu.Unlock()
		return
	}
	type dest struct {
		u    *user
		flag byte
	}
	var dests []dest
	seen := map[*user]bool{u: true}
	add := func(o *user, flag byte) {
		if seen[o] || o.deaf || o.selfDeaf {
			return
		}
		seen[o] = true
		dests = append(dests, dest{o, flag})
	}
	switch {
	case tgt == serverLoopbackTarget:
		dests = append(dests, dest{u, 0})
	case tgt == 0:
		if c, ok := s.channels[u.channel]; ok && s.canEnter(u, c) {
			for _, o := range s.users {
				if o.channel == u.channel || o.listening[u.channel] {
					add(o, 0)
				}
			}
		}
	default:
		t, ok := u.targets[uint32(tgt)]
		if !ok {
			break
		}
		for _, sid := range t.sessions {
			if o, ok := s.users[sid]; ok {
				add(o, 2)
			}
		}
		chans := map[uint32]bool{}
		for _, cid := range t.channels {
			if c, ok := s.channels[cid]; ok && s.canEnter(u, c) {
				if t.children {
					s.channelTree(u, cid, chans)
				} else {
					chans[cid] = true
				}
			}
		}
		for _, o := range s.users {
			if chans[o.channel] {
				add(o, 1)
			}
		}
	}
	s.mu.Unlock()
	if len(dests) == 0 {
		return
	}
	s.VoicePackets.Add(1)
	for _, d := range dests {
		pkt := make([]byte, 0, len(data)+6)
		pkt = append(pkt, kind<<5|d.flag)
		pkt = appendVarint(pkt, uint64(u.session))
		pkt = append(pkt, data[1:]...)
		d.u.sendVoice(pkt, false)
	}
}

func (u *user) sendVoice(pkt []byte, preferUDP bool) {
	if addr := u.udpAddr.Load(); addr != nil && u.s.udp != nil {
		u.s.udp.WriteToUDP(u.crypt.encrypt(pkt), addr)
		return
	}
	u.send(msgUDPTunnel, pkt)
}

func randomBytes(b []byte) { rand.Read(b) }
