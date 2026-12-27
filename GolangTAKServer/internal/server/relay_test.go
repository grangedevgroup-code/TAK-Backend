package server

import (
	"net"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/cot"
	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/takproto"
)

func testEvent(t *testing.T, uid, callsign string) *cot.Event {
	t.Helper()
	e, err := cot.Parse([]byte(saXML(uid, callsign, 1, 1)))
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func sendDatagram(t *testing.T, address string, data []byte) {
	t.Helper()
	conn, err := net.Dial("udp", address)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := conn.Write(data); err != nil {
		t.Fatal(err)
	}
}

func TestALinkLimitedToAMissingGroupIsNotPublic(t *testing.T) {
	s := newTestServer(t, nil)
	public := s.dir.Anonymous().In
	for name, c := range map[string]*Client{
		"relay":    s.relayClient(KindMesh, "mesh", "multicast", []string{"Search"}),
		"federate": s.fedClient(KindFederation, "partner", "127.0.0.1:1", &fedPolicy{in: []string{"Rescue"}, out: []string{"Rescue"}}),
		"bad name": s.relayClient(KindMesh, "mesh", "multicast", []string{"\n"}),
	} {
		if c.InMask().Intersects(public) || c.OutMask().Intersects(public) {
			t.Errorf("the %s limited to a missing group reaches public traffic", name)
		}
	}
	if _, ok := s.dir.Group("Rescue"); !ok {
		t.Error("the group a federate is limited to was not made")
	}
	if !s.relayClient(KindMesh, "mesh", "multicast", nil).InMask().Intersects(public) {
		t.Error("a relay without groups lost public traffic")
	}
}

func TestContactsBehindOtherServersFollowGroups(t *testing.T) {
	s := newTestServer(t, nil)
	red, blue := addMember(t, s, "red", "Red"), addMember(t, s, "blue", "Blue")
	link := s.relayClient(KindPeer, "north", "127.0.0.1:1", []string{"Red"})
	s.hub.Add(link)
	s.ingestRelay(link, testEvent(t, "NORTH-1", "NorthOne"), "127.0.0.1:1")
	quiet := NewMessage(testEvent(t, "NORTH-2", "NorthTwo"), link, link.InMask())
	s.hub.Identify(link, quiet)
	signedInDevice(t, s, "red", "RED-1", "RedOne")
	s.ingestRelay(link, testEvent(t, "RED-1", "RedOne"), "127.0.0.1:1")
	list := func(auth map[string]string) string {
		_, body := doReq(t, http.DefaultClient, "GET", plainURL(s, "/Marti/api/contacts/all"), nil, auth)
		return string(body)
	}
	if got := list(red); !strings.Contains(got, "NorthOne") || !strings.Contains(got, "NorthTwo") || strings.Count(got, "RED-1") != 1 {
		t.Errorf("a member of the group sees %s", got)
	}
	if got := list(blue); got != "[]\n" && got != "[]" {
		t.Errorf("another group sees %s", got)
	}
}

func TestUDPInputPublishesDatagrams(t *testing.T) {
	port := freeUDPPort(t)
	s := newTestServer(t, func(c *Config) { c.Ports.UDP = port })
	address := "127.0.0.1:" + itoa(port)
	viewer := dialTCP(t, s)
	viewer.send(saXML("VIEWER", "VIEWER", 1, 1))
	waitFor(t, "the viewer to sign on", 5*time.Second, func() bool { return s.hub.ByUID("VIEWER") != nil })
	for _, data := range [][]byte{{takproto.Magic, 1, 2}, {}, []byte("not an event"), cot.New("ping", "t-x-c-t", "m-g", time.Minute).XML()} {
		sendDatagram(t, address, data)
	}
	if err := SendUDP(address, testEvent(t, "PLAIN", "PLAIN"), false); err != nil {
		t.Fatal(err)
	}
	if err := SendUDP(address, testEvent(t, "PACKED", "PACKED"), true); err != nil {
		t.Fatal(err)
	}
	if err := SendUDP("no port", testEvent(t, "X", "X"), true); err == nil {
		t.Error("a target without a port was accepted")
	}
	seen := map[string]bool{}
	viewer.expect(func(e *cot.Event) bool {
		seen[e.UID] = true
		return seen["PLAIN"] && seen["PACKED"]
	}, "both datagrams")
	looped := testEvent(t, "LOOPED", "LOOPED")
	looped.AddFlowTag(s.FlowKey(), time.Now())
	SendUDP(address, looped, false)
	if _, err := s.UpdateConfig(func(c *Config) error { c.AllowAnonymous = false; return nil }); err != nil {
		t.Fatal(err)
	}
	SendUDP(address, testEvent(t, "CLOSED", "CLOSED"), false)
	viewer.expectNone(func(e *cot.Event) bool { return e.UID == "LOOPED" || e.UID == "CLOSED" }, "refused datagrams", 500*time.Millisecond)

	taken := newTestServer(t, nil)
	if _, err := taken.UpdateConfig(func(c *Config) error { c.Ports.UDP = port; return nil }); err != nil {
		t.Fatal(err)
	}
	if err := taken.startUDP(); err == nil {
		t.Error("a taken UDP port gave no error")
	}
}

// needsMulticast skips the test where a firewall or missing network keeps multicast from coming back.
func needsMulticast(t *testing.T, group string) {
	t.Helper()
	addr, err := net.ResolveUDPAddr("udp4", group)
	if err != nil {
		t.Fatal(err)
	}
	conn, err := net.ListenMulticastUDP("udp4", nil, addr)
	if err != nil {
		t.Skipf("multicast is not available: %v", err)
	}
	defer conn.Close()
	conn.SetReadDeadline(time.Now().Add(time.Second))
	if err := SendUDP(group, testEvent(t, "PROBE", "PROBE"), false); err != nil {
		t.Skipf("multicast is not available: %v", err)
	}
	if _, err := conn.Read(make([]byte, maxUDPBytes)); err != nil {
		t.Skipf("multicast does not come back: %v", err)
	}
}

func TestMeshBridgeCarriesTrafficBothWays(t *testing.T) {
	port := freeUDPPort(t)
	group := net.JoinHostPort("239.255.77.77", itoa(port))
	needsMulticast(t, group)
	for _, packed := range []bool{false, true} {
		s := newTestServer(t, func(c *Config) {
			c.Mesh = MeshConfig{Enabled: true, Send: true, Protobuf: packed, TTL: 2, Interface: "no-such-card", Groups: []string{group, "10.0.0.1:1", "bad"}}
		})
		if !slices.ContainsFunc(s.hub.Clients(), func(c *Client) bool { return c.Kind == KindMesh }) {
			t.Fatal("the mesh bridge did not start")
		}
		addr, _ := net.ResolveUDPAddr("udp4", group)
		radio, err := net.ListenMulticastUDP("udp4", nil, addr)
		if err != nil {
			t.Fatal(err)
		}
		viewer := dialTCP(t, s)
		viewer.send(saXML("VIEWER", "VIEWER", 1, 1))
		buf := make([]byte, maxUDPBytes)
		radio.SetReadDeadline(time.Now().Add(5 * time.Second))
		for {
			n, err := radio.Read(buf)
			if err != nil {
				t.Fatalf("the mesh never heard the viewer: %v", err)
			}
			if events := decodeDatagram(buf[:n]); len(events) == 1 && events[0].UID == "VIEWER" {
				if (buf[0] == takproto.Magic) != packed {
					t.Errorf("the message format does not follow the setting, first byte %x", buf[0])
				}
				break
			}
		}
		radio.Close()
		if err := SendUDP(group, testEvent(t, "RADIO", "RADIO"), packed); err != nil {
			t.Fatal(err)
		}
		viewer.expect(func(e *cot.Event) bool { return e.UID == "RADIO" }, "the radio on the mesh")
		s.Stop()
	}
}

func TestMeshSendSkipsWhatDoesNotFit(t *testing.T) {
	s := newTestServer(t, nil)
	c := s.relayClient(KindMesh, "mesh", "multicast", nil)
	listener, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	out, err := net.DialUDP("udp4", nil, listener.LocalAddr().(*net.UDPAddr))
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()
	groups := []*meshGroup{{out: nil}, {out: out, chat: true}, {out: out}}
	seen := newDedupe()
	huge := testEvent(t, "HUGE", strings.Repeat("x", maxUDPPayload))
	for _, e := range []*cot.Event{cot.New("ping", "t-x-c-t", "m-g", time.Minute), huge, testEvent(t, "FITS", "FITS")} {
		meshSend(c, groups, seen, NewMessage(e, nil, c.InMask()), false)
	}
	buf := make([]byte, maxUDPBytes)
	listener.SetReadDeadline(time.Now().Add(5 * time.Second))
	n, err := listener.Read(buf)
	if err != nil || !strings.Contains(string(buf[:n]), "FITS") {
		t.Errorf("sent %.80q, %v", buf[:n], err)
	}
	if seen.recent(huge) || !seen.recent(testEvent(t, "FITS", "FITS")) && seen.recent(testEvent(t, "OTHER", "OTHER")) {
		t.Error("the record of sent messages is wrong")
	}
	for i := range maxDedupeEntries + 1 {
		seen.seen[[16]byte{byte(i), byte(i >> 8), byte(i >> 16), 1}] = time.Now().Add(-2 * dedupeWindow)
	}
	seen.mark(testEvent(t, "LAST", "LAST"))
	if len(seen.seen) > 2 {
		t.Errorf("%d old entries were kept", len(seen.seen))
	}
}

func TestInputsAreCheckedAndManaged(t *testing.T) {
	s := newTestServer(t, nil)
	admin := adminHeaders(t, s)
	port, second := freePort(t), freeUDPPort(t)
	path := "/Marti/api/inputs"
	runCalls(t, s, admin, []apiCall{
		{"POST", path, `{`, 400, "expected an input"},
		{"POST", path, `{"protocol":"tcp","port":9000}`, 400, "needs a name"},
		{"POST", path, `{"name":"a","protocol":"carrier pigeon","port":9000}`, 400, "not supported"},
		{"POST", path, `{"name":"a","protocol":"tcp","port":70000}`, 400, "out of range"},
		{"POST", path, `{"name":"a","protocol":"tcp","port":9000,"auth":"wink"}`, 400, "not supported"},
		{"POST", path, `{"name":"a","protocol":"tcp","port":9000,"area":"somewhere"}`, 400, "input a"},
		{"POST", path, `{"name":"north","protocol":"udp","port":` + itoa(second) + `,"archiveOnly":true,"coreVersion":2,"quicConnectionTimeoutSeconds":30,"enabled":true}`, 200, `"archiveOnly":true`},
		{"POST", path, `{"name":"north","protocol":"udp","port":9001}`, 400, "already exists"},
		{"POST", path, `{"name":"secure","protocol":"tls","port":` + itoa(port) + `}`, 200, `"auth":"X509"`},
		{"POST", path, `{"name":"cast","protocol":"mcast","port":9002,"group":"10.1.1.1"}`, 200, `"group":"10.1.1.1"`},
		{"POST", path, `{"name":"card","protocol":"mcast","port":9002,"group":"239.1.1.1","iface":"no-such-card"}`, 200, `"iface":"no-such-card"`},
		{"GET", path, "", 200, `"id":"stdtcp"`},
		{"GET", path + "?excludeDataFeeds=true", "", 200, `"id":"north"`},
		{"GET", path + "/north", "", 200, `"running":true`},
		{"GET", path + "/cast", "", 200, `"running":false`},
		{"GET", path + "/card", "", 200, `"running":false`},
		{"GET", path + "/none", "", 404, "no such input"},
		{"PUT", path + "/none", `{}`, 404, ""},
		{"PUT", path + "/secure", `{"enabled":false}`, 200, `"enabled":false`},
		{"GET", path + "/secure", "", 200, `"running":false`},
		{"DELETE", path + "/none", "", 404, ""},
		{"GET", path + "/config", "", 200, `"latestSA":true`},
		{"PUT", path + "/config", `{`, 400, "expected messaging settings"},
		{"PUT", path + "/config", `{"latestSA":false,"archive":false}`, 200, `"archive":false`},
		{"GET", path + "/config", "", 200, `"latestSA":false`},
		{"PUT", path + "/config", `{"latestSA":true,"archive":true}`, 200, `"archive":true`},
	})
	if err := SendUDP("127.0.0.1:"+itoa(second), testEvent(t, "KEPT", "KEPT"), false); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the event to reach the history", 5*time.Second, func() bool {
		return len(storedEvents(t, s.history, historyQuery{UID: "KEPT", Limit: 1})) == 1
	})
	if s.hub.CachedEvent("KEPT", anyMessage) != nil {
		t.Error("an archive-only input sent its event to devices")
	}
	runCalls(t, s, admin, []apiCall{{"DELETE", path + "/north", "", 200, ""}, {"GET", path + "/north", "", 404, ""}})
	breakStorage(t, s)
	runCalls(t, s, admin, []apiCall{
		{"PUT", path + "/config", `{"archive":false}`, 500, ""},
		{"DELETE", path + "/secure", "", 500, ""},
	})
}

func SendUDP(target string, e *cot.Event, proto bool) error {
	addr, err := net.ResolveUDPAddr("udp", target)
	if err != nil {
		return err
	}
	conn, err := net.DialUDP("udp", nil, addr)
	if err != nil {
		return err
	}
	defer conn.Close()
	var b []byte
	if proto {
		b = takproto.MeshFrame(takproto.Marshal(e))
	} else {
		b = e.XML()
	}
	_, err = conn.Write(b)
	return err
}
