package server

import (
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/cot"
)

func TestQoSLimiters(t *testing.T) {
	s := newTestServer(t, nil)
	a := adminHeaders(t, s)
	put := func(path, body string) {
		t.Helper()
		if st, b := doReq(t, http.DefaultClient, "PUT", plainURL(s, path), strings.NewReader(body), a); st != 200 {
			t.Fatalf("%s: %d %s", path, st, b)
		}
	}
	put("/Marti/api/qos/delivery/set", `[{"clientThresholdCount":0,"reportingRateLimitSeconds":60}]`)
	put("/Marti/api/qos/delivery/enable", "true")
	tx := dialTCP(t, s)
	rx := dialTCP(t, s)
	rx.send(saXML("RX", "RX", 1, 1))
	tx.send(saXML("TX", "TX", 1, 1))
	rx.expect(func(e *cot.Event) bool { return e.UID == "TX" }, "first report delivered")
	tx.send(saXML("TX", "TX", 2, 2))
	rx.expectNone(
		func(e *cot.Event) bool { return e.UID == "TX" },
		"second report within the limit",
		600*time.Millisecond,
	)
	_, b := doReq(t, http.DefaultClient, "GET", plainURL(s, "/Marti/api/qos/ratelimit/delivery/active"), nil, a)
	if !strings.Contains(string(b), `"data":60`) {
		t.Fatalf("active delivery limit: %s", b)
	}
	put("/Marti/api/qos/delivery/enable", "false")
	put("/Marti/api/qos/read/set", `[{"clientThresholdCount":0,"reportingRateLimitSeconds":60}]`)
	put("/Marti/api/qos/read/enable", "true")
	tx2 := dialTCP(t, s)
	tx2.send(saXML("TX2", "TX2", 1, 1))
	rx.expect(func(e *cot.Event) bool { return e.UID == "TX2" }, "first read accepted")
	tx2.send(saXML("TX2", "TX2", 3, 3))
	rx.expectNone(func(e *cot.Event) bool { return e.UID == "TX2" }, "second read dropped", 600*time.Millisecond)
	chat := cot.New("chat-1", "b-t-f", "h-g-i-g-o", time.Minute)
	tx2.send(chat.String())
	rx.expect(func(e *cot.Event) bool { return e.UID == "chat-1" }, "chat is never limited")
	_, b = doReq(t, http.DefaultClient, "GET", plainURL(s, "/Marti/api/qos/conf"), nil, a)
	if !strings.Contains(string(b), `"readRateLimiter":{"enabled":true`) {
		t.Fatalf("qos conf: %s", b)
	}
}

func TestAFloodingDeviceIsCutBack(t *testing.T) {
	s := newTestServer(t, nil)
	admin := adminHeaders(t, s)
	const qos = "/Marti/api/qos/"
	runCalls(t, s, admin, []apiCall{
		{"GET", qos + "ratelimit/dos/active", "", 200, `"data":-1`},
		{"GET", qos + "ratelimit/read/active", "", 200, `"data":-1`},
		{"PUT", qos + "dos/enable", "yes", 400, "send true or false"},
		{"PUT", qos + "read/set", "[]", 400, "send a list"},
		{"PUT", qos + "read/set", `[{"clientThresholdCount":-1}]`, 400, "cannot be negative"},
		{"PUT", qos + "read/set", `[{"clientThresholdCount":5,"reportingRateLimitSeconds":9},{"clientThresholdCount":0,"reportingRateLimitSeconds":3}]`, 200, ""},
		{"PUT", qos + "read/enable", "true", 200, ""},
		{"GET", qos + "ratelimit/read/active", "", 200, `"data":3`},
		{"PUT", qos + "read/enable", "false", 200, ""},
		{"PUT", qos + "dos/enable", "true", 200, ""},
		{"GET", qos + "ratelimit/dos/active", "", 200, `"data":6000`},
	})
	if _, err := s.UpdateConfig(func(c *Config) error { c.QoS.DOSRules = []DOSRule{{0, 3}, {100, 1}}; return nil }); err != nil {
		t.Fatal(err)
	}
	addMember(t, s, "alice", "Blue")
	c := signedInDevice(t, s, "alice", "A", "Alpha")
	allowed := func() int {
		n := 0
		for range 6 {
			if s.hub.qosAllowRead(c, NewMessage(cot.New("marker", "b-m-p", "h-e", time.Minute), c, c.InMask())) {
				n++
			}
		}
		return n
	}
	if n := allowed(); n != 3 {
		t.Errorf("%d of 6 messages were let through, want 3", n)
	}
	c.qos.dosStart = time.Now().Add(-time.Hour)
	if n := allowed(); n != 3 {
		t.Errorf("%d of 6 messages were let through in the next interval, want 3", n)
	}
	if !s.hub.qosAllowRead(c, NewMessage(cot.New("chat", "b-t-f", "h-e", time.Minute), c, c.InMask())) {
		t.Error("a chat message was held back")
	}
	if _, err := s.UpdateConfig(func(c *Config) error {
		c.QoS = QoSConfig{DeliveryEnabled: true, DeliveryRules: []QoSRule{{0, 1}}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-time.Hour)
	c.qos.delivered = map[string]time.Time{}
	for i := range maxTrackedUIDs {
		c.qos.delivered[strconv.Itoa(i)] = old
	}
	if !s.hub.qosAllowDelivery(c, NewMessage(testEvent(t, "new", "NEW"), nil, c.InMask())) || len(c.qos.delivered) != 1 {
		t.Errorf("%d objects are remembered after a cleanup", len(c.qos.delivered))
	}
	breakStorage(t, s)
	runCalls(t, s, admin, []apiCall{
		{"PUT", qos + "read/enable", "true", 500, "error"},
		{"PUT", qos + "delivery/set", `[{"clientThresholdCount":0,"reportingRateLimitSeconds":60}]`, 500, "error"},
	})
}
