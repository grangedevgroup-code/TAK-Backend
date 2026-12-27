package server

import (
	"crypto/x509"
	"io"
	"testing"
	"time"

	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/cot"
	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/takproto"
)

func clientFor(s *Server, uid string) *Client {
	var found *Client
	for _, c := range s.hub.Clients() {
		if c.UID() == uid {
			found = c
		}
	}
	return found
}

func TestCertificateNamesDecideTheAccount(t *testing.T) {
	s := newTestServer(t, func(c *Config) { c.AllowAnonymous = false })
	for name, want := range map[string]string{"newcomer": "newcomer", "two words / slash": "two words / slash", SelfTestUser: SelfTestUser} {
		id, err := s.identityFromCert(&x509.Certificate{Subject: x509Name(name)})
		if err != nil || id.Name != want || id.Admin {
			t.Errorf("%q signed in as %+v, %v", name, id, err)
		}
	}
	if _, ok := s.dir.User("newcomer"); !ok {
		t.Error("no account was made for the certificate's name")
	}
	if _, err := s.identityFromCert(&x509.Certificate{}); err == nil {
		t.Error("a certificate without a name was accepted")
	}
	nameless, _ := clientPair(t, s, "")
	if c, err := dialTLS(t, s, nameless); err == nil {
		if _, err := c.next(linkWait); err == nil {
			t.Error("a connection with a nameless certificate stayed open")
		}
	}
}

func TestDamagedMessagesDoNotEndTheConnection(t *testing.T) {
	s := newTestServer(t, nil)
	c, other := dialTCP(t, s), dialTCP(t, s)
	c.send(saXML("STEADY", "STEADY", 1, 1))
	other.expect(uidIs("STEADY"), "the first event")
	c.send("<event uid='X' type='a-f-G'></wrong></event>")
	c.send("<other/>")
	c.send("<auth/>")
	c.send("<auth><cot username='' password=''/></auth>")
	for _, data := range [][]byte{{0xff, 0xff}, takproto.MarshalControl(takproto.Control{})} {
		c.send(string(takproto.AppendStreamFrame(nil, data)))
	}
	c.send(saXML("STEADY", "STILL", 2, 2))
	other.expect(func(e *cot.Event) bool { return e.UID == "STEADY" && e.Callsign() == "STILL" }, "an event after the damaged ones")
}

func TestDevicesReportTheirStateAndHide(t *testing.T) {
	s := newTestServer(t, nil)
	c, other := dialTCP(t, s), dialTCP(t, s)
	c.send(saXML("DEVICE", "DEVICE", 1, 1))
	other.expect(uidIs("DEVICE"), "the device")
	control := func(kind, detail string) {
		t.Helper()
		c.send(`<event version="2.0" uid="DEVICE" type="` + kind + `" how="m-g" time="2026-01-01T00:00:00Z" start="2026-01-01T00:00:00Z" stale="2036-01-01T00:00:00Z"><point lat="0" lon="0" hae="0" ce="1" le="1"/><detail>` + detail + `</detail></event>`)
	}
	control("t-x-c-m", `<stats battery="37" heap_free_size="12"/>`)
	control("t-x-c-m", "")
	waitFor(t, "the battery level", linkWait, func() bool { return clientFor(s, "DEVICE").Info().Battery == "37" })
	control("t-x-c-i-e", "")
	c.send(saXML("DEVICE", "HIDDEN", 3, 3))
	control("t-x-c-i-d", "")
	c.send(saXML("DEVICE", "SHOWN", 4, 4))
	seen := other.expect(func(e *cot.Event) bool { return e.Callsign() == "HIDDEN" || e.Callsign() == "SHOWN" }, "the device after it hid")
	if seen.Callsign() != "SHOWN" {
		t.Error("a hidden device's position was sent")
	}
	control("t-x-c-f", `<subscription><geospatialFilter filterTAKClients="false"><boundingBox minLatitude="10" minLongitude="10" maxLatitude="20" maxLongitude="20"/></geospatialFilter></subscription>`)
	waitFor(t, "the area filter", linkWait, func() bool { return clientFor(s, "DEVICE").geo.Load() != nil })
	control("t-x-c-f", "")
	waitFor(t, "the area filter to go", linkWait, func() bool { return clientFor(s, "DEVICE").geo.Load() == nil })
}

func TestTooManyConnectionsAreRefused(t *testing.T) {
	for name, limit := range map[string]func(*Config){
		"per address": func(c *Config) { c.Limits.MaxPerIP = 1 },
		"in all":      func(c *Config) { c.Limits.MaxClients = 1 },
	} {
		s := newTestServer(t, limit)
		dialTCP(t, s)
		waitFor(t, "the first client", linkWait, func() bool { return s.hub.Count() == 1 })
		second := dialTCP(t, s)
		second.conn.SetReadDeadline(time.Now().Add(linkWait))
		if _, err := io.ReadAll(second.conn); err != nil {
			t.Errorf("%s: the second connection was not closed: %v", name, err)
		}
		if s.hub.Count() != 1 {
			t.Errorf("%s: %d clients are connected", name, s.hub.Count())
		}
	}
}

func TestAStreamPasswordIsChecked(t *testing.T) {
	s := newTestServer(t, func(c *Config) { c.AllowAnonymous = false })
	if _, err := s.dir.AddUser("blue", "blue-password", false, nil); err != nil {
		t.Fatal(err)
	}
	wrong := dialTCP(t, s)
	wrong.send(saXML("EARLY", "EARLY", 1, 1))
	wrong.send(`<auth><cot username="blue" password="wrong" uid="B-1"/></auth>`)
	wrong.conn.SetReadDeadline(time.Now().Add(linkWait))
	if _, err := io.ReadAll(wrong.conn); err != nil {
		t.Errorf("the connection stayed open after a wrong password: %v", err)
	}
	if s.hub.CachedEvent("EARLY", anyMessage) != nil {
		t.Error("an event sent before signing in was kept")
	}
	right := dialTCP(t, s)
	right.send(`<auth><cot username="blue" password="blue-password" uid="B-1"/></auth>` + saXML("B-1", "BLUE", 1, 1))
	waitFor(t, "the signed-in device", linkWait, func() bool { return s.hub.CachedEvent("B-1", anyMessage) != nil })
	right.send(`<auth><cot username="boss" password="other" uid="B-1"/></auth>` + saXML("B-1", "SAME", 1, 1))
	waitFor(t, "the same user's next event", linkWait, func() bool { return s.hub.CachedEvent("B-1", anyMessage).Event.Callsign() == "SAME" })
	if got := clientFor(s, "B-1").Identity().Name; got != "blue" {
		t.Errorf("the device now belongs to %s", got)
	}
}
