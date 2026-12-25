package server

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/cot"
	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/grpcx"
	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/takproto"
)

const maxTestMessage = 1 << 20

// changePolicy gives a connected federate a copy of its rules with one change.
func changePolicy(c *Client, change func(*fedPolicy)) {
	policy := *c.fedPol()
	change(&policy)
	c.fedp.Store(&policy)
}

func TestPlainEventsFollowAPartnersMissionRules(t *testing.T) {
	s := newTestServer(t, nil)
	fed := testFederate(t, s, "Blue")
	for _, name := range []string{"Shared", "Private"} {
		testMission(t, s, name, "public", "Blue")
	}
	testMission(t, s, "Checklist", "ExCheck", "Blue")
	changePolicy(fed, func(p *fedPolicy) { p.missions = map[string]bool{"private": false} })
	addMember(t, s, "blue", "Blue")
	member := signedInDevice(t, s, "blue", "MEMBER", "MEMBER")
	bystander := signedInDevice(t, s, "blue", "BYSTANDER", "BYSTANDER")
	if _, err := s.missions.Update("Shared", func(m *Mission) error {
		m.Subs = append(m.Subs, MissionSub{ClientUID: "MEMBER", Role: RoleSubscriber})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	drain(member, 50*time.Millisecond)
	drain(bystander, 50*time.Millisecond)
	guid := func(name string) string { return sharedMission(t, s, name).GUID }
	cases := map[string]struct {
		dests   []cot.Dest
		marks   []string
		mission string
		stored  bool
	}{
		"by-name":        {[]cot.Dest{{Mission: "Shared"}}, nil, "Shared", true},
		"by-id":          {[]cot.Dest{{MissionGUID: guid("Shared")}}, nil, "Shared", true},
		"by-mark":        {nil, []string{guid("Shared")}, "Shared", true},
		"named-and-mark": {[]cot.Dest{{Mission: "Shared"}}, []string{guid("Private")}, "Shared", true},
		"blocked-name":   {[]cot.Dest{{Mission: "Private"}}, nil, "Private", false},
		"blocked-id":     {[]cot.Dest{{MissionGUID: guid("Private")}}, nil, "Private", false},
		"blocked-mark":   {nil, []string{guid("Private")}, "Private", false},
		"unknown-mark":   {nil, []string{"no-such-id"}, "", false},
		"not-shared":     {nil, []string{guid("Checklist")}, "Checklist", false},
	}
	for uid, c := range cases {
		e := testEvent(t, uid, uid)
		e.SetDests(c.dests)
		s.federatedIn(fed, &takproto.FedEvent{Event: e, Groups: []string{"Blue"}, MissionGUIDs: c.marks})
		if c.mission != "" {
			m := sharedMission(t, s, c.mission)
			if stored := m.item(uid) != nil; stored != c.stored {
				t.Errorf("%s: stored in %s is %v", uid, c.mission, stored)
			}
		}
	}
	got := drain(member, 200*time.Millisecond)
	for uid, c := range cases {
		if got[uid] != c.stored {
			t.Errorf("%s: the mission's member received it is %v", uid, got[uid])
		}
	}
	for uid := range drain(bystander, 200*time.Millisecond) {
		if _, ok := cases[uid]; ok {
			t.Errorf("%s was shown to someone outside the mission", uid)
		}
	}
	plain := testEvent(t, "plain", "plain")
	s.federatedIn(fed, &takproto.FedEvent{Event: plain, Groups: []string{"Blue"}})
	if !drain(bystander, 200*time.Millisecond)["plain"] {
		t.Error("an event without a mission did not arrive")
	}
}

func TestDevicesMayAddressAMissionByItsID(t *testing.T) {
	s := newTestServer(t, nil)
	addMember(t, s, "blue", "Blue")
	testMission(t, s, "ops", "public", "Blue")
	sender := signedInDevice(t, s, "blue", "SENDER", "SENDER")
	bystander := signedInDevice(t, s, "blue", "BYSTANDER", "BYSTANDER")
	if _, err := s.missions.Update("ops", func(m *Mission) error {
		m.Subs = append(m.Subs, MissionSub{ClientUID: "SENDER", Username: "blue", Role: RoleOwner})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	drain(bystander, 50*time.Millisecond)
	e, err := cot.Parse([]byte(strings.Replace(saXML("MARK", "MARK", 1, 1), "<detail>",
		`<detail><marti><dest mission-guid="`+sharedMission(t, s, "ops").GUID+`"/></marti>`, 1)))
	if err != nil {
		t.Fatal(err)
	}
	s.hub.Publish(NewMessage(e, sender, sender.InMask()))
	m := sharedMission(t, s, "ops")
	if m.item("MARK") == nil {
		t.Error("the mission did not get the object")
	}
	if drain(bystander, 200*time.Millisecond)["MARK"] {
		t.Error("someone outside the mission received the object")
	}
}

func TestWhatLeavesForAPartner(t *testing.T) {
	s := newTestServer(t, nil)
	fed := testFederate(t, s, "Blue", "Red")
	addMember(t, s, "blue", "Blue")
	addMember(t, s, "both", "Blue")
	if err := s.dir.SetGroups("both", []string{"Blue", "Red"}, []string{"Blue", "Red"}); err != nil {
		t.Fatal(err)
	}
	blue, both := signedInDevice(t, s, "blue", "BLUE-1", "BLUE-1"), signedInDevice(t, s, "both", "BOTH-1", "BOTH-1")
	testMission(t, s, "Shared", "public", "Blue")
	testMission(t, s, "Private", "public", "Blue")
	if _, err := s.UpdateConfig(func(c *Config) error {
		c.DataFeeds = []DataFeedConfig{{UUID: "feed-1", Name: "Ships"}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	changePolicy(fed, func(p *fedPolicy) {
		p.noAlerts, p.maxHops = true, 3
		p.hopLimits = map[string]int{"Red": 1}
		p.missions = map[string]bool{"Private": false}
	})
	message := func(from *Client, change func(*Message)) *Message {
		m := NewMessage(testEvent(t, "OBJECT", "OBJECT"), from, from.InMask())
		if change != nil {
			change(m)
		}
		return m
	}
	to := func(dests ...cot.Dest) func(*Message) { return func(m *Message) { m.Event.SetDests(dests) } }
	for name, m := range map[string]*Message{
		"plain XML only":         message(blue, func(m *Message) { m.ForceXML = true }),
		"a protocol change":      message(blue, func(m *Message) { m.SwitchProto = true }),
		"an alert":               message(blue, func(m *Message) { m.Event.Type = "b-a-o-tbl" }),
		"one hop too many":       message(blue, func(m *Message) { m.Hops = 3 }),
		"a leaver without a uid": message(blue, func(m *Message) { m.Disconnect = true }),
		"a blocked mission":      message(blue, to(cot.Dest{Mission: "Private"})),
	} {
		if f, ok := s.fedOutEvent(fed, m); ok {
			t.Errorf("%s left as %+v", name, f)
		}
	}
	sent := func(m *Message) takproto.FedEvent {
		t.Helper()
		f, ok := s.fedOutEvent(fed, m)
		if !ok {
			t.Fatal("the message was kept back")
		}
		return f
	}
	if f := sent(message(both, nil)); !slices.Equal(f.Groups, []string{"Blue", "Red"}) || f.CurrentHops != 1 || f.MaxHops != 3 {
		t.Errorf("a first hop left as %+v", f)
	}
	if f := sent(message(both, func(m *Message) { m.Hops = 1 })); !slices.Equal(f.Groups, []string{"Blue"}) || f.CurrentHops != 2 {
		t.Errorf("a second hop left as %+v", f)
	}
	if f := sent(message(both, func(m *Message) { m.Everyone, m.Hops = true, 0 })); !slices.Equal(f.Groups, []string{"Blue", "Red"}) {
		t.Errorf("a message to everyone left for %v", f.Groups)
	}
	if f := sent(message(blue, func(m *Message) { m.Announce = "BLUE-1" })); f.Contact == nil || f.Contact.Operation != takproto.CRUDCreate {
		t.Errorf("an arrival left as %+v", f)
	}
	left := message(blue, func(m *Message) { m.Event, m.Disconnect = cot.DeleteFor("BLUE-1", "a-f-G"), true })
	if f := sent(left); f.Contact == nil || f.Contact.Operation != takproto.CRUDDelete || f.Contact.UID != "BLUE-1" {
		t.Errorf("a departure left as %+v", f)
	}
	if f := sent(message(blue, func(m *Message) { m.Feed = "feed-1" })); f.FeedUID != "feed-1" {
		t.Errorf("a feed event left with feed %q", f.FeedUID)
	}
	shared := sharedMission(t, s, "Shared").GUID
	f := sent(message(blue, to(cot.Dest{UID: "SOMEONE"}, cot.Dest{Mission: "Shared"}, cot.Dest{Mission: "Private"}, cot.Dest{Mission: "Elsewhere"})))
	if want := []cot.Dest{{UID: "SOMEONE"}, {Mission: "Shared"}, {Mission: "Elsewhere"}}; !slices.Equal(f.Event.Dests(), want) || !slices.Equal(f.MissionGUIDs, []string{shared}) {
		t.Errorf("a mission event left for %+v with %v", f.Event.Dests(), f.MissionGUIDs)
	}
	changePolicy(fed, func(p *fedPolicy) { p.hopLimits = map[string]int{"Blue": 1} })
	if _, ok := s.fedOutEvent(fed, message(blue, func(m *Message) { m.Hops = 1 })); ok {
		t.Error("a message left after every group's hop limit")
	}
}

func TestPartnerRulesComeFromTheAuthorityAndThePartner(t *testing.T) {
	s := newTestServer(t, func(c *Config) {
		c.Federation.Groups, c.Federation.MaxHops = []string{"Default"}, 0
		c.Federation.CAs = []FederateCAConfig{{Fingerprint: "AA:BB", InboundGroups: []string{"CA-In"}, OutboundGroups: []string{"CA-Out"}, MaxHops: 7}}
		blocked := false
		c.Federation.Federates = []FederateConfig{{
			ID: "CC:DD", Name: "Partner", InboundGroups: []string{"In"}, OutboundGroups: []string{"Out"}, GroupMap: map[string][]string{"Far": {"Near", "Missing"}},
			MaxHops: 2, UseGroupHops: true, GroupHopLimits: map[string]int{"Out": 1}, NoAlerts: true, NoArchive: true, MissionsDefault: &blocked,
			Missions: map[string]bool{"Open": true},
		}}
	})
	if p := s.fedPolicyFor("", "stranger", "", nil); !slices.Equal(p.in, []string{"Default"}) || p.maxHops != DefaultConfig().Federation.MaxHops || !p.missionAllowed("any") {
		t.Errorf("an unknown federate gets %+v", p)
	}
	if p := s.fedPolicyFor("", "stranger", "aabb", []string{"Link"}); !slices.Equal(p.in, []string{"CA-In"}) || !slices.Equal(p.out, []string{"CA-Out"}) || p.maxHops != 7 {
		t.Errorf("a federate of a known authority gets %+v", p)
	}
	p := s.fedPolicyFor("ccdd", "stranger", "aabb", nil)
	if p.name != "Partner" || !slices.Equal(p.in, []string{"In"}) || !slices.Equal(p.out, []string{"Out"}) || p.maxHops != 2 || p.hopLimits["Out"] != 1 || !p.noAlerts || !p.noArchive {
		t.Errorf("a known federate gets %+v", p)
	}
	if p.missionAllowed("closed") || !p.missionAllowed("OPEN") {
		t.Error("the mission rules were not used")
	}
	if _, err := s.dir.EnsureGroup("Near", "", false); err != nil {
		t.Fatal(err)
	}
	fed := s.fedClient(KindFederation, "Partner", "192.0.2.1:9000", p)
	groups := func(remote ...string) string {
		mask, ok := s.inboundMask(fed, remote)
		if !ok {
			return "refused"
		}
		return strings.Join(s.dir.Names(mask), " ")
	}
	for remote, want := range map[string]string{"Far": "Near", "In": "In", "Other": "refused"} {
		if got := groups(remote); got != want {
			t.Errorf("traffic for %s arrives in %s", remote, got)
		}
	}
	s.federatedIn(fed, &takproto.FedEvent{Event: testEvent(t, "REFUSED", "REFUSED"), Groups: []string{"Other"}})
	if s.hub.CachedEvent("REFUSED") != nil {
		t.Error("an event for an unmapped group was taken")
	}
	changePolicy(fed, func(p *fedPolicy) { p.fallback = true })
	if got := groups("Other"); got != "In" {
		t.Errorf("unmapped traffic falls back to %s", got)
	}
	if got := groups(); got != "In" {
		t.Errorf("traffic without groups arrives in %s", got)
	}
}

func TestPartnerEventsKeepTheirFeedAndArchiveRules(t *testing.T) {
	s := newTestServer(t, nil)
	for _, feed := range []PredicateFeed{{UUID: "open", Name: "Open", Federated: true}, {UUID: "closed", Name: "Closed"}} {
		if err := s.predFeeds.Put(feed.UUID, feed); err != nil {
			t.Fatal(err)
		}
	}
	fed := testFederate(t, s, "Blue")
	arrived := s.hub.Subscribe(8, func(m *Message) bool { return m.Source == fed })
	send := func(uid string, change func(*takproto.FedEvent)) *Message {
		f := &takproto.FedEvent{Event: testEvent(t, uid, uid), Groups: []string{"Blue"}, CurrentHops: 2}
		change(f)
		s.federatedIn(fed, f)
		select {
		case m := <-arrived.C:
			return m
		default:
			return nil
		}
	}
	if m := send("OPEN", func(f *takproto.FedEvent) { f.FeedUID = "open" }); m == nil || m.Feed != "open" || m.Hops != 2 || m.NoHistory {
		t.Errorf("an event of a shared feed arrived as %+v", m)
	}
	if m := send("CLOSED", func(f *takproto.FedEvent) { f.FeedUID = "closed" }); m == nil || m.Feed != "" {
		t.Errorf("an event of a feed that is not shared arrived as %+v", m)
	}
	changePolicy(fed, func(p *fedPolicy) { p.noArchive = true })
	if m := send("UNSAVED", func(*takproto.FedEvent) {}); m == nil || !m.NoHistory {
		t.Errorf("an event that must not be saved arrived as %+v", m)
	}
	own := []takproto.Provenance{{ServerID: s.Config().NodeID}}
	if m := send("LOOP", func(f *takproto.FedEvent) { f.Provenance = own }); m != nil {
		t.Error("an event that started here came back")
	}
	if m := send("ECHO", func(f *takproto.FedEvent) { f.Event.AddFlowTag(s.FlowKey(), time.Now()) }); m != nil {
		t.Error("an event that passed here came back")
	}
}

// partnerCaller makes calls on another server's federation port with a chosen certificate.
type partnerCaller struct {
	client *http.Client
	base   string
}

func newPartnerCaller(t *testing.T, s *Server, port int, cert *tls.Certificate) partnerCaller {
	t.Helper()
	roots := x509.NewCertPool()
	roots.AddCert(s.pki.CA.Cert)
	settings := &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}
	if cert != nil {
		settings.Certificates = []tls.Certificate{*cert}
	}
	transport := &http.Transport{TLSClientConfig: settings, ForceAttemptHTTP2: true}
	t.Cleanup(transport.CloseIdleConnections)
	return partnerCaller{&http.Client{Transport: transport}, "https://127.0.0.1:" + strconv.Itoa(port)}
}

func (p partnerCaller) call(t *testing.T, method string, body []byte) ([]byte, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	return grpcx.Unary(ctx, p.client, p.base, figService+method, nil, body, maxTestMessage)
}

func (p partnerCaller) refused(t *testing.T, code int, method string, body []byte) {
	t.Helper()
	_, err := p.call(t, method, body)
	var status *grpcx.Status
	if !errors.As(err, &status) || status.Code != code {
		t.Errorf("%s gave %v", method, err)
	}
}

func partnerServer(t *testing.T) (*Server, *Server) {
	t.Helper()
	far := newTestServer(t, nil)
	near := newTestServer(t, func(c *Config) {
		c.Federation.Enabled = true
		c.Ports.FederationV2 = freePort(t)
		c.Federation.TrustPEM = []string{string(far.pki.CA.CertPEM)}
	})
	return near, far
}

func TestEveryCallOfAPartnerIsAnswered(t *testing.T) {
	near, far := partnerServer(t)
	partner := newPartnerCaller(t, near, near.Config().Ports.FederationV2, far.pki.ServerCert())
	event := func(uid string) []byte {
		return takproto.MarshalFed(takproto.FedEvent{Event: testEvent(t, uid, uid)})
	}
	arrived := near.hub.Subscribe(8, func(m *Message) bool { return m.Source != nil && m.Source.Kind == KindFederation })
	answer, err := partner.call(t, "getIdentity", nil)
	if id, decodeErr := takproto.UnmarshalIdentity(answer); err != nil || decodeErr != nil || id.ServerID != near.Config().NodeID {
		t.Errorf("the identity is %+v, %v, %v", id, err, decodeErr)
	}
	answer, err = partner.call(t, "Getx509Identity", nil)
	if blob, decodeErr := takproto.UnmarshalBlob(answer); err != nil || decodeErr != nil || !slices.Equal(blob.Data, near.pki.ServerCert().Certificate[0]) {
		t.Errorf("the certificate answer failed with %v, %v", err, decodeErr)
	}
	if _, err := partner.call(t, "SendOneEvent", event("ONE")); err != nil {
		t.Error(err)
	}
	if _, err := partner.call(t, "SendOneEvent", []byte{0xff, 1, 2}); err != nil {
		t.Errorf("a broken event ended the call with %v", err)
	}
	for method, body := range map[string][]byte{
		"ServerEventStream":          event("STREAMED"),
		"ClientFederateGroupsStream": takproto.MarshalFederateGroups(takproto.FederateGroups{Groups: []string{"Far"}}),
		"ServerROLStream":            {0xff},
	} {
		answer, err := partner.call(t, method, body)
		if sub, decodeErr := takproto.UnmarshalSubscription(answer); err != nil || decodeErr != nil || sub.Identity.ServerID != near.Config().NodeID {
			t.Errorf("%s answered %+v, %v, %v", method, sub, err, decodeErr)
		}
	}
	for _, method := range []string{"BinaryMessageStream", "SendOneBlob"} {
		if _, err := partner.call(t, method, []byte{1}); err != nil {
			t.Errorf("%s gave %v", method, err)
		}
	}
	partner.refused(t, grpcx.Unimplemented, "NoSuchCall", nil)
	got := map[string]bool{}
	for len(arrived.C) > 0 {
		got[(<-arrived.C).Event.UID] = true
	}
	if !got["ONE"] || !got["STREAMED"] {
		t.Errorf("only %v arrived", got)
	}
	resp, err := partner.client.Get(partner.base + "/")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnsupportedMediaType {
		t.Errorf("a browser gets %d", resp.StatusCode)
	}
}

func TestPartnersThatMayNotConnect(t *testing.T) {
	near, far := partnerServer(t)
	port := near.Config().Ports.FederationV2
	if _, err := newPartnerCaller(t, near, port, nil).call(t, "HealthCheck", nil); err == nil {
		t.Error("a caller without a certificate was let in")
	}
	fingerprint := certFingerprint(far.pki.ServerCert().Leaf)
	if _, err := near.UpdateConfig(func(c *Config) error {
		c.Federation.Federates = []FederateConfig{{ID: fingerprint, Name: "Far", Disabled: true}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	newPartnerCaller(t, near, port, far.pki.ServerCert()).refused(t, grpcx.PermissionDenied, "HealthCheck", nil)
	if err := near.verifyFederate(tls.ConnectionState{}); err == nil {
		t.Error("a missing certificate was accepted")
	}
	if err := near.mayFederate(nil); err == nil {
		t.Error("a missing certificate may federate")
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	issued, err := near.pki.CA.IssueServer("own", []string{"127.0.0.1"}, key, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if err := near.mayFederate(issued); err == nil {
		t.Error("a certificate of this server may federate without being set up")
	}
	if _, err := near.UpdateConfig(func(c *Config) error {
		c.Federation.Federates = []FederateConfig{{ID: certFingerprint(issued), Name: "Own"}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := near.mayFederate(issued); err != nil {
		t.Errorf("a partner that was set up is refused with %v", err)
	}
	if err := near.dir.RevokeCert(issued.SerialNumber.Text(16)); err != nil {
		t.Fatal(err)
	}
	if err := near.mayFederate(issued); err == nil || !strings.Contains(err.Error(), "revoked") {
		t.Errorf("a revoked partner gives %v", err)
	}
}

func TestAPartnerLearnsWhoIsHere(t *testing.T) {
	s := newTestServer(t, nil)
	fed := testFederate(t, s, "Blue")
	addMember(t, s, "blue", "Blue")
	addMember(t, s, "red", "Red")
	signedInDevice(t, s, "blue", "BLUE-1", "BRAVO")
	signedInDevice(t, s, "red", "RED-1", "ROMEO")
	var sent []takproto.FedEvent
	if err := s.fedInitial(fed, []string{"Blue"}, func(f takproto.FedEvent) error { sent = append(sent, f); return nil }); err != nil {
		t.Fatal(err)
	}
	if len(sent) != 1 || sent[0].Contact.UID != "BLUE-1" || sent[0].Contact.Callsign != "BRAVO" || !slices.Equal(sent[0].Groups, []string{"Blue"}) {
		t.Errorf("the partner was told %+v", sent)
	}
	broken := errors.New("connection lost")
	if err := s.fedInitial(fed, []string{"Blue"}, func(takproto.FedEvent) error { return broken }); !errors.Is(err, broken) {
		t.Errorf("a lost connection gave %v", err)
	}
	s.federatedIn(fed, &takproto.FedEvent{Contact: &takproto.ContactEntry{Operation: takproto.CRUDCreate, UID: "FAR-1", Callsign: "FOXTROT"}})
	s.fed.add(&fedConn{c: fed, name: "partner", dir: "inbound", since: time.Now(), version: "v1"})
	status := s.federationStatus()["federates"].([]FederateStatus)
	if len(status) != 1 || status[0].Contacts != 1 || status[0].Name != "partner" || status[0].Direction != "inbound" {
		t.Errorf("the status page shows %+v", status)
	}
}
