package server

import (
	"crypto/sha256"
	"encoding/hex"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/cot"
	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/takproto"
)

func sendPackageTo(t *testing.T, from *testClient, s *Server, toUID, name string) string {
	t.Helper()
	hash := uploadPackage(t, s, name, []byte("package "+name+" "+time.Now().String()), "SENDER")
	e := cot.New(cot.NewUID(), "b-f-t-r", "h-e", time.Minute)
	e.Detail.AddNew(
		"fileshare",
		"filename",
		name+".zip",
		"senderUrl",
		s.clientContentURL(hash),
		"sizeInBytes",
		"10",
		"sha256",
		hash,
		"senderUid",
		"SENDER",
		"senderCallsign",
		"SENDER",
		"name",
		name,
	)
	e.SetDests([]cot.Dest{{UID: toUID}})
	from.send(e.String())
	return hash
}

func expectPackage(t *testing.T, rx *testClient, s *Server, hash string) {
	t.Helper()
	got := rx.expect(func(e *cot.Event) bool {
		fs := e.D("fileshare")
		return e.Type == "b-f-t-r" && fs != nil && strings.EqualFold(fs.Attr("sha256"), hash)
	}, "federated data package announcement")
	if url := got.D("fileshare").Attr("senderUrl"); !strings.HasPrefix(
		url,
		s.clientContentURL(hash)[:strings.Index(s.clientContentURL(hash), "/Marti")],
	) {
		t.Fatalf("senderUrl not rewritten to the receiving server: %s", url)
	}
	waitFor(t, "the package to be stored on the receiving server", 5*time.Second, func() bool {
		res, ok := s.res.Get(hash)
		return ok && s.res.blobs.Exists(res.Hash)
	})
}

func TestFederatedDataPackagesV2(t *testing.T) {
	a, b := fed2Pair(t, nil)
	cb := dialTCP(t, b)
	ca := dialTCP(t, a)
	cb.send(saXML("B-RX", "BRX", 1, 1))
	ca.expect(uidIs("B-RX"), "remote contact")
	hash := sendPackageTo(t, ca, a, "B-RX", "plan-v2")
	expectPackage(t, cb, b, hash)
}

func TestFederatedDataPackagesV1(t *testing.T) {
	a := newTestServer(t, nil)
	fport := freePort(t)
	b := newTestServer(t, func(c *Config) {
		c.Federation.Enabled = true
		c.Ports.Federation = freePort(t)
		c.Federation.HTTPSPort = fport
	})
	if _, err := b.UpdateConfig(func(c *Config) error {
		c.Federation.TrustPEM = []string{string(a.pki.CA.CertPEM)}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := a.UpdateConfig(func(c *Config) error {
		c.Federation.TrustPEM = []string{string(b.pki.CA.CertPEM)}
		c.Federation.HTTPSPort = fport
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	trust := filepath.Join(t.TempDir(), "b-ca.pem")
	os.WriteFile(trust, b.pki.CA.CertPEM, 0o600)
	addPeer(
		t,
		a,
		PeerConfig{
			Name:      "fed-b",
			URL:       "fed://127.0.0.1:" + strconv.Itoa(b.Config().Ports.Federation),
			Enabled:   true,
			Direction: "both",
			TrustFile: trust,
		},
	)
	waitPeer(t, a, "fed-b")
	cb := dialTCP(t, b)
	ca := dialTCP(t, a)
	cb.send(saXML("B-RX1", "BRX1", 1, 1))
	ca.expect(uidIs("B-RX1"), "remote contact")
	hash := sendPackageTo(t, ca, a, "B-RX1", "plan-v1")
	expectPackage(t, cb, b, hash)
}

// fileShare announces a stored file from a device to the given receivers.
func fileShare(t *testing.T, s *Server, from *Client, res Resource, dests ...cot.Dest) *Message {
	t.Helper()
	e := cot.New("SHARE-"+res.Name, "b-f-t-r", "h-e", time.Minute)
	e.Detail.AddNew("fileshare", "sha256", res.Hash, "senderUrl", s.clientContentURL(res.UID))
	e.SetDests(dests)
	return NewMessage(e, from, from.InMask())
}

// passedOn returns the address a federate is told to fetch the shared file from, or nothing when it was told nothing.
func passedOn(c *Client) string {
	if m, ok := c.out.Next(); ok {
		return m.Event.D("fileshare").Attr("senderUrl")
	}
	return ""
}

func TestPackagesForOlderPartnersFallBackToTheirOwnAddress(t *testing.T) {
	port := freePort(t)
	far := newTestServer(t, func(c *Config) {
		c.Federation.Enabled, c.Ports.Federation, c.Federation.HTTPSPort = true, freePort(t), port
	})
	s := newTestServer(t, nil)
	trust := func(at, other *Server) {
		if _, err := at.UpdateConfig(func(c *Config) error {
			c.Federation.TrustPEM, c.Federation.HTTPSPort = []string{string(other.pki.CA.CertPEM)}, port
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	trust(far, s)
	fed := testFederate(t, s, "Blue")
	addMember(t, s, "alice", "Blue")
	alice := signedInDevice(t, s, "alice", "A", "Alpha")
	drain(fed, 50*time.Millisecond)
	push := func(host string, m *Message) string {
		s.pushV1Package(fed, host, m)
		return passedOn(fed)
	}
	plan := storeTestFile(t, s, "PLAN", "the plan", "alice", "Blue")
	own := s.clientContentURL("PLAN")
	if got := push("127.0.0.1", fileShare(t, s, alice, plan)); got != own {
		t.Errorf("a partner nobody trusts was told %q", got)
	}
	trust(s, far)
	if got := push("127.0.0.1", fileShare(t, s, alice, plan)); !strings.HasPrefix(got, far.clientContentURL("")) {
		t.Errorf("the partner was told %q after taking the file", got)
	}
	if got := push("127.0.0.1", fileShare(t, s, alice, plan)); !strings.HasPrefix(got, far.clientContentURL("")) {
		t.Errorf("the partner was told %q for a file it already has", got)
	}
	if got := push("", fileShare(t, s, alice, plan)); got != own {
		t.Errorf("a partner without an address was told %q", got)
	}
	filter := func(at *Server, on bool) {
		if _, err := at.UpdateConfig(func(c *Config) error {
			c.Federation.FileFilter = FedFileFilter{Enabled: on, Extensions: []string{".txt"}}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	other := storeTestFile(t, s, "OTHER", "another file", "alice", "Blue")
	filter(far, true)
	if got := push("127.0.0.1", fileShare(t, s, alice, other)); got != s.clientContentURL("OTHER") {
		t.Errorf("a partner that refused the file was told %q", got)
	}
	filter(s, true)
	if got := push("127.0.0.1", fileShare(t, s, alice, other)); got != "" {
		t.Errorf("a blocked file was announced from %q", got)
	}
	filter(s, false)
	if err := s.res.blobs.Delete(other.Hash); err != nil {
		t.Fatal(err)
	}
	if got := push("127.0.0.1", fileShare(t, s, alice, other)); got != s.clientContentURL("OTHER") {
		t.Errorf("a file missing on the disk was announced from %q", got)
	}
}

func TestPackagesForNewerPartnersKeepTheirReceivers(t *testing.T) {
	s := newTestServer(t, nil)
	fed := testFederate(t, s, "Blue")
	addMember(t, s, "alice", "Blue")
	alice := signedInDevice(t, s, "alice", "A", "Alpha")
	plan := storeTestFile(t, s, "PLAN", "the plan", "alice", "Blue")
	rol, sent, _ := s.packageAnnounceROL(fed, fileShare(t, s, alice, plan, cot.Dest{UID: "PHONE"}, cot.Dest{Callsign: "Bravo"}))
	for _, want := range []string{`PHONE`, `Bravo`, `"size":8`, plan.Hash} {
		if !sent || !strings.Contains(rol.Program, want) {
			t.Errorf("the announcement %q lacks %s", rol.Program, want)
		}
	}
	red := storeTestFile(t, s, "RED", "not for alice", "remy", "Red")
	if _, sent, plain := s.packageAnnounceROL(fed, fileShare(t, s, alice, red)); sent || !plain {
		t.Error("a file the sender may not see was announced")
	}
	relayed := fileShare(t, s, alice, plan)
	relayed.Hops, relayed.passed = 2, []takproto.Provenance{{ServerID: "first"}, {ServerID: "second"}}
	if rol, sent, _ := s.packageAnnounceROL(fed, relayed); !sent || rol.CurrentHops != 3 || len(rol.Provenance) != 3 ||
		rol.Provenance[0].ServerID != "first" || rol.Provenance[2].ServerID != s.Config().NodeID {
		t.Errorf("a relayed file went on as hop %d through %v", rol.CurrentHops, rol.Provenance)
	}
	for name, limit := range map[string]func(*fedPolicy){
		"the partner":         func(p *fedPolicy) { p.maxHops = 2 },
		"the partner's group": func(p *fedPolicy) { p.maxHops, p.hopLimits = 9, map[string]int{"Blue": 2} },
	} {
		changePolicy(fed, limit)
		if _, sent, plain := s.packageAnnounceROL(fed, relayed); sent || plain {
			t.Errorf("a file went further than the hops allowed for %s", name)
		}
	}
	changePolicy(fed, func(p *fedPolicy) { p.maxHops, p.hopLimits = 4, nil })
	if _, err := s.UpdateConfig(func(c *Config) error {
		c.Federation.FileFilter = FedFileFilter{Enabled: true, Extensions: []string{"txt"}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, sent, plain := s.packageAnnounceROL(fed, fileShare(t, s, alice, plan)); sent || plain {
		t.Error("a blocked file was announced")
	}
}

func TestAPackageStaysInItsGroups(t *testing.T) {
	s := newTestServer(t, nil)
	red, blue := testFederate(t, s, "Red"), testFederate(t, s, "Blue")
	addMember(t, s, "alice", "Blue")
	alice := signedInDevice(t, s, "alice", "A", "Alpha")
	plan := storeTestFile(t, s, "PLAN", "the plan", "alice", "Blue")
	drain(red, 50*time.Millisecond)
	drain(blue, 50*time.Millisecond)
	s.hub.Publish(fileShare(t, s, alice, plan))
	if got := passedOn(blue); got == "" {
		t.Error("the partner of the sender's group was told nothing")
	}
	if got := passedOn(red); got != "" {
		t.Errorf("a partner of another group was told %q", got)
	}
}

// Every server passes a package on under a new event ID, so only the package's own trail can end the circle.
func TestAPackageGoesOnceAroundARingOfServers(t *testing.T) {
	ring := make([]*Server, 3)
	var authorities []string
	for i := range ring {
		ring[i] = newTestServer(t, func(c *Config) { c.Federation.Enabled, c.Ports.FederationV2 = true, freePort(t) })
		authorities = append(authorities, string(ring[i].pki.CA.CertPEM))
	}
	for _, s := range ring {
		if _, err := s.UpdateConfig(func(c *Config) error { c.Federation.TrustPEM = authorities; return nil }); err != nil {
			t.Fatal(err)
		}
	}
	for i, s := range ring {
		next := ring[(i+1)%len(ring)]
		trust := filepath.Join(t.TempDir(), "ca.pem")
		if err := os.WriteFile(trust, next.pki.CA.CertPEM, 0o600); err != nil {
			t.Fatal(err)
		}
		addPeer(t, s, PeerConfig{
			Name: "next", URL: "fed2://127.0.0.1:" + strconv.Itoa(next.Config().Ports.FederationV2),
			Enabled: true, Direction: "both", TrustFile: trust,
		})
	}
	for _, s := range ring {
		waitPeer(t, s, "next")
		waitFor(t, "both neighbours", 5*time.Second, func() bool { return len(s.fed.clients()) == 2 })
	}
	watchers := make([]*testClient, len(ring))
	for i, s := range ring {
		watchers[i] = dialTCP(t, s)
	}
	sender := dialTCP(t, ring[0])
	hash := uploadPackage(t, ring[0], "ring", []byte("passed around"), "SENDER")
	share := cot.New(cot.NewUID(), "b-f-t-r", "h-e", time.Minute)
	share.Detail.AddNew("fileshare", "filename", "ring.zip", "senderUrl", ring[0].clientContentURL(hash), "sha256", hash, "name", "ring")
	sender.send(share.String())
	for i, w := range watchers {
		told := 0
		for {
			e, err := w.next(time.Second)
			if err != nil {
				break
			}
			if e.Type == "b-f-t-r" {
				told++
			}
			if told > 2 {
				break
			}
		}
		// The two far servers hear of it from both sides; the sender's own server only from the sender.
		if want := min(i, 1) + 1; told != want {
			t.Errorf("a device on server %d was told %d times, not %d", i, told, want)
		}
	}
}

func TestPackagesFromPartnersAreChecked(t *testing.T) {
	s := newTestServer(t, nil)
	fed := testFederate(t, s, "Blue")
	addMember(t, s, "alice", "Blue")
	alice := signedInDevice(t, s, "alice", "A", "Alpha")
	drain(alice, 50*time.Millisecond)
	const content = "a partner's plan"
	sum := sha256.Sum256([]byte(content))
	hash := hex.EncodeToString(sum[:])
	announce := func(op string, body map[string]any, data string) string {
		sendROL(s, fed, op, "package", body, data)
		for {
			select {
			case <-alice.out.Ready():
				m, ok := alice.out.Next()
				if !ok {
					continue
				}
				if fs := m.Event.D("fileshare"); fs != nil {
					return fs.Attr("filename")
				}
			case <-time.After(100 * time.Millisecond):
				return ""
			}
		}
	}
	plan := map[string]any{"sha256": hash, "filename": "plan.zip", "senderUid": `{"callsigns":["Alpha"],"uids":[]}`}
	for name, got := range map[string]string{
		"an unknown change":   announce("remove", plan, content),
		"a missing hash":      announce("announce", map[string]any{"filename": "plan.zip"}, content),
		"a missing file":      announce("announce", plan, ""),
		"another file's hash": announce("announce", plan, "something else"),
	} {
		if got != "" {
			t.Errorf("%s was announced as %s", name, got)
		}
	}
	filter := func(on bool) {
		if _, err := s.UpdateConfig(func(c *Config) error {
			c.Federation.FileFilter = FedFileFilter{Enabled: on, Extensions: []string{"zip"}}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	filter(true)
	if got := announce("announce", plan, content); got != "" {
		t.Errorf("a blocked file was announced as %s", got)
	}
	filter(false)
	if got := announce("announce", plan, content); got != "plan.zip" || fileContent(t, s, hash) != content {
		t.Errorf("the partner's file was announced as %q", got)
	}
	breakStorage(t, s)
	if got := announce("announce", map[string]any{"sha256": strings.Repeat("0", 64)}, content); got != "" {
		t.Errorf("an unusable file was announced as %s", got)
	}
}

func TestPartnerPortsFollowTheSettings(t *testing.T) {
	c := Config{}
	c.Federation.Enabled, c.Ports.Federation = true, 9000
	if c.FederationHTTPSPort() != defaultFedPackagesPort || c.FederationTokenPort() != 0 {
		t.Errorf("the usual ports are %d and %d", c.FederationHTTPSPort(), c.FederationTokenPort())
	}
	c.Federation.HTTPSPort, c.Federation.Token.Enabled = -1, true
	if c.FederationHTTPSPort() != 0 || c.FederationTokenPort() != defaultFedTokenPort {
		t.Errorf("the ports are %d and %d", c.FederationHTTPSPort(), c.FederationTokenPort())
	}
	c.Federation.Token.Port = 9100
	if c.FederationTokenPort() != 9100 {
		t.Errorf("the token port is %d", c.FederationTokenPort())
	}
	s := newTestServer(t, func(c *Config) { c.Ports.HTTPS = 0 })
	if got := s.clientContentURL("x"); !strings.HasPrefix(got, "http://") {
		t.Errorf("files are fetched from %s without an HTTPS port", got)
	}
	taken, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer taken.Close()
	if _, err := s.UpdateConfig(func(c *Config) error {
		c.Federation.Enabled, c.Federation.HTTPSPort = true, taken.Addr().(*net.TCPAddr).Port
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.startFederationHTTPS(); err == nil {
		t.Error("a file transfer port that is in use was opened")
	}
}
