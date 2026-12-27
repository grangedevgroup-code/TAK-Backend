package turn

import (
	"bytes"
	"encoding/binary"
	"log/slog"
	"net"
	"strings"
	"testing"
	"time"
)

const (
	testSecret  = "turn-secret"
	testChannel = 0x4001
)

var loopback = net.IPv4(127, 0, 0, 1)

// freeRelayPorts finds ports for the relay, because Windows may keep the usual ones for itself.
func freeRelayPorts(t *testing.T) (first, last int) {
	t.Helper()
	const lowest, highest, wanted = 20000, 48000, 10
	for first = lowest; first < highest; first += wanted {
		var open []*net.UDPConn
		for port := first; port < first+wanted; port++ {
			if conn, err := net.ListenUDP("udp", &net.UDPAddr{Port: port}); err == nil {
				open = append(open, conn)
			}
		}
		for _, conn := range open {
			conn.Close()
		}
		if len(open) == wanted {
			return first, first + wanted - 1
		}
	}
	t.Fatal("no free ports for the relay")
	return 0, 0
}

func startTURN(t *testing.T, cfg Config) *Server {
	t.Helper()
	if cfg.PortMin == 0 {
		cfg.PortMin, cfg.PortMax = freeRelayPorts(t)
	}
	cfg.Realm, cfg.Secret = "test", []byte(testSecret)
	srv, err := Listen("127.0.0.1:0", cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(srv.Close)
	return srv
}

func signedInClient(t *testing.T, srv *Server) *testClient {
	t.Helper()
	conn, err := net.ListenUDP("udp", &net.UDPAddr{IP: loopback})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	user, pass := Credentials([]byte(testSecret), "alice", time.Hour)
	return &testClient{t: t, conn: conn, srv: srv.Addr(), user: user, key: longTermKey(user, "test", pass), nonc: []byte(srv.nonce())}
}

// ask sends a signed request and returns the error code of the answer, or 0 for success.
func (c *testClient) ask(method uint16, attrs ...attr) int {
	c.t.Helper()
	return c.askAs(txid(), method, attrs...)
}

func (c *testClient) askAs(id [txidLen]byte, method uint16, attrs ...attr) int {
	c.t.Helper()
	b := newBuilder(method, classRequest, id)
	for _, a := range attrs {
		b.add(a.typ, a.value)
	}
	m := c.roundTrip(b, method, true)
	v, failed := m.get(attrErrorCode)
	if !failed {
		return 0
	}
	return int(v[2])*100 + int(v[3])
}

func (c *testClient) expect(name string, want, got int) {
	c.t.Helper()
	if got != want {
		c.t.Errorf("%s: got %d, want %d", name, got, want)
	}
}

var overUDP = attr{attrRequestedTransport, []byte{protocolUDP, 0, 0, 0}}

func channelNumber(n uint16) attr {
	return attr{attrChannelNumber, binary.BigEndian.AppendUint16(nil, n)}
}

func TestBadRelayRequestsAreRefused(t *testing.T) {
	public := net.IPv4(203, 0, 113, 9)
	srv := startTURN(t, Config{MaxPerUser: 1})
	c := signedInClient(t, srv)
	peer := func(ip net.IP, id [txidLen]byte) attr {
		return attr{attrXorPeerAddress, xorAddr(&net.UDPAddr{IP: ip, Port: 5000}, id)}
	}
	bind := func(ip net.IP, channel uint16) int {
		id := txid()
		return c.askAs(id, methodChannelBind, channelNumber(channel), peer(ip, id))
	}
	permit := func(ip net.IP) int {
		id := txid()
		return c.askAs(id, methodCreatePermission, peer(ip, id))
	}
	c.expect("refresh before an allocation", 437, c.ask(methodRefresh))
	c.expect("permission before an allocation", 437, permit(public))
	c.expect("channel before an allocation", 437, bind(public, testChannel))
	c.expect("a relay over TCP", 442, c.ask(methodAllocate, attr{attrRequestedTransport, []byte{6, 0, 0, 0}}))
	c.expect("no transport", 442, c.ask(methodAllocate))
	c.expect("an unknown request", 400, c.ask(0x00B))
	c.expect("allocation without a lifetime", 0, c.ask(methodAllocate, overUDP, lifetimeAttr(0)))
	c.expect("a second allocation", 437, c.ask(methodAllocate, overUDP))
	c.expect("one allocation too many", 486, signedInClient(t, srv).ask(methodAllocate, overUDP))
	c.expect("a permission for nobody", 400, c.ask(methodCreatePermission))
	c.expect("a permission for a broken address", 400, c.ask(methodCreatePermission, attr{attrXorPeerAddress, []byte{1}}))
	c.expect("a permission for this computer", 403, permit(loopback))
	c.expect("a permission", 0, permit(public))
	c.expect("a channel without a peer", 400, c.ask(methodChannelBind, channelNumber(testChannel)))
	c.expect("a channel number out of range", 400, bind(public, 1))
	c.expect("a channel to this computer", 400, bind(loopback, testChannel))
	c.expect("a channel", 0, bind(public, testChannel))
	c.expect("the same channel again", 0, bind(public, testChannel))
	c.expect("the channel for another peer", 400, bind(net.IPv4(203, 0, 113, 10), testChannel))
	c.expect("a second channel for the peer", 400, bind(public, testChannel+1))

	good := c.nonc
	for name, nonce := range map[string]string{"a short nonce": "1", "a forged nonce": "5f000000" + "0123456789abcdef"} {
		c.nonc = []byte(nonce)
		c.expect(name, 438, c.ask(methodRefresh))
	}
	c.nonc = good
	user := c.user
	c.user = "alice"
	c.expect("a name without a time", 401, c.ask(methodRefresh))
	c.user = user

	m := c.roundTrip(newBuilder(methodRefresh, classRequest, txid()).add(attrLifetime, []byte{0, 1, 0, 0}), methodRefresh, true)
	if v, _ := m.get(attrLifetime); time.Duration(binary.BigEndian.Uint32(v))*time.Second != maxLifetime {
		t.Errorf("a long lifetime became %x", v)
	}
	srv.dropExpired(time.Now())
	if srv.Allocations() != 1 {
		t.Error("an allocation in use was dropped")
	}
	srv.dropExpired(time.Now().Add(2 * maxLifetime))
	if srv.Allocations() != 0 {
		t.Error("an old allocation was kept")
	}
}

func TestTheRelayRunsOutOfPorts(t *testing.T) {
	busy, err := net.ListenUDP("udp", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer busy.Close()
	port := busy.LocalAddr().(*net.UDPAddr).Port
	var log bytes.Buffer
	srv := startTURN(t, Config{PortMin: port, PortMax: port, Log: slog.New(slog.NewTextHandler(&log, nil))})
	c := signedInClient(t, srv)
	for range 2 {
		c.expect("an allocation without a free port", 508, c.ask(methodAllocate, overUDP))
	}
	srv.Close()
	if said := strings.Count(log.String(), "calls.relayPorts"); said != 1 {
		t.Errorf("the log says %d times what to do about the ports: %s", said, log.String())
	}
	for _, address := range []string{"nowhere", busy.LocalAddr().String()} {
		if srv, err := Listen(address, Config{}); err == nil {
			srv.Close()
			t.Errorf("the relay started on %s", address)
		}
	}
}

func TestCallsWorkWhenTheUsualRelayPortsAreTaken(t *testing.T) {
	for port := DefaultRelayPortMin; port <= DefaultRelayPortMax; port++ {
		// A port that cannot be opened is taken already.
		if busy, err := net.ListenUDP("udp", &net.UDPAddr{Port: port}); err == nil {
			defer busy.Close()
		}
	}
	var log bytes.Buffer
	const usualPorts = DefaultRelayPortMax - DefaultRelayPortMin + 1
	srv := startTURN(t, Config{PortMin: DefaultRelayPortMin, PortMax: DefaultRelayPortMax, MaxPerUser: 2 * usualPorts, Log: slog.New(slog.NewTextHandler(&log, nil))})
	for range usualPorts {
		c := signedInClient(t, srv)
		c.expect("a relay on another port", 0, c.ask(methodAllocate, overUDP))
	}
	c := signedInClient(t, srv)
	c.expect("more relays than there are usual ports", 508, c.ask(methodAllocate, overUDP))
	srv.Close()
	if said := strings.Count(log.String(), "other relay ports"); said != 1 {
		t.Errorf("the log says %d times that other ports are used: %s", said, log.String())
	}
}

func TestOldPermissionsAndChannelsEnd(t *testing.T) {
	srv := startTURN(t, Config{AllowPeer: func(net.IP) bool { return true }})
	c := signedInClient(t, srv)
	peer, err := net.ListenUDP("udp", &net.UDPAddr{IP: loopback})
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close()
	address := peer.LocalAddr().(*net.UDPAddr)
	id := txid()
	send := func(extra ...attr) {
		b := newBuilder(methodSend, classIndication, id)
		for _, a := range extra {
			b.add(a.typ, a.value)
		}
		c.conn.WriteToUDP(b.fingerprint(), srv.Addr())
	}
	to, text := attr{attrXorPeerAddress, xorAddr(address, id)}, attr{attrData, []byte("lost")}
	channelData := []byte{0x40, 0x01, 0, 4, 'l', 'o', 's', 't'}
	send(to, text)
	c.conn.WriteToUDP(channelData, srv.Addr())
	c.conn.WriteToUDP([]byte("not a relay message"), srv.Addr())
	c.conn.WriteToUDP(newBuilder(methodBinding, classSuccess, txid()).fingerprint(), srv.Addr())
	c.expect("an allocation", 0, c.ask(methodAllocate, overUDP))
	c.expect("a channel", 0, c.askAs(id, methodChannelBind, channelNumber(testChannel), to))
	a := srv.allocation(c.conn.LocalAddr().(*net.UDPAddr))
	past := time.Now().Add(-time.Second)
	a.mu.Lock()
	a.chExpire[testChannel] = past
	a.mu.Unlock()
	send(to)
	send(attr{attrXorPeerAddress, []byte{1}}, text)
	c.conn.WriteToUDP(channelData, srv.Addr())
	c.conn.WriteToUDP(channelData[:6], srv.Addr())
	send(to, attr{attrData, []byte("arrives")})
	buf := make([]byte, 64)
	peer.SetReadDeadline(time.Now().Add(5 * time.Second))
	n, from, err := peer.ReadFromUDP(buf)
	if err != nil || string(buf[:n]) != "arrives" {
		t.Fatalf("the peer got %q, %v", buf[:n], err)
	}
	peer.WriteToUDP([]byte("reply"), &net.UDPAddr{IP: loopback, Port: from.Port})
	c.conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	n, _, err = c.conn.ReadFromUDP(buf)
	if m, parseErr := parse(buf[:n]); err != nil || parseErr != nil || m.method != methodData {
		t.Errorf("the client got %x after its channel ended, %v", buf[:n], err)
	}
	a.mu.Lock()
	a.perms = map[string]time.Time{"203.0.113.9": past, loopback.String(): past}
	a.mu.Unlock()
	send(to, text)
	c.expect("a new permission", 0, c.askAs(id, methodCreatePermission, to))
	a.mu.Lock()
	if len(a.perms) != 1 {
		t.Errorf("old permissions were kept: %v", a.perms)
	}
	a.mu.Unlock()
	peer.SetReadDeadline(time.Now().Add(200 * time.Millisecond))
	if n, _, err := peer.ReadFromUDP(buf); err == nil {
		t.Errorf("the peer got %q without a permission", buf[:n])
	}
	srv.Close()
	srv.Close()
	m, err := parse(newBuilder(methodAllocate, classRequest, txid()).add(overUDP.typ, overUDP.value).fingerprint())
	if err != nil {
		t.Fatal(err)
	}
	srv.allocate(address, m, c.key, "alice")
	if srv.Allocations() != 0 {
		t.Error("a stopped relay opened a port")
	}
}
