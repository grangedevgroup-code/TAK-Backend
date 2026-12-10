package server

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/cot"
)

func TestLocatePageIsPublicWhenEnabled(t *testing.T) {
	s := newTestServer(t, func(c *Config) { c.Locate = LocateConfig{Enabled: true, Public: true, Mission: "locate"} })
	recv := dialTCP(t, s)
	recv.send(saXML("ANDROID-sar", "SAR", 1, 1))
	time.Sleep(200 * time.Millisecond)
	st, body := doReq(t, http.DefaultClient, "GET", plainURL(s, "/locate"), nil, nil)
	if st != 200 || !strings.Contains(string(body), "Share your location") {
		t.Fatalf("page: %d", st)
	}
	form := url.Values{
		"latitude":  {"44.5"},
		"longitude": {"-110.2"},
		"name":      {"Lost Hiker"},
		"remarks":   {"near the creek"},
	}
	st, body = doReq(t, http.DefaultClient, "POST", plainURL(s, "/locate/api?"+form.Encode()), nil, nil)
	if st != 200 {
		t.Fatalf("locate: %d %s", st, body)
	}
	got := recv.expect(func(e *cot.Event) bool { return e.UID == "locate-lost-hiker" }, "located person")
	if got.Callsign() != "Lost Hiker" || got.Point.Lat != 44.5 || got.Remarks() != "near the creek" {
		t.Fatalf("event: %s", got.String())
	}
	waitFor(t, "the report to be added to the locate mission", 5*time.Second, func() bool {
		m, ok := s.missions.Get("locate")
		return ok && m.item("locate-lost-hiker") != nil
	})
	if st, _ := doReq(t, http.DefaultClient, "POST", plainURL(s, "/locate/api?latitude=200&longitude=0&name=x"), nil, nil); st != http.StatusBadRequest {
		t.Fatal("bad latitude accepted")
	}

	off := newTestServer(t, nil)
	if st, _ := doReq(t, http.DefaultClient, "POST", plainURL(off, "/locate/api?"+form.Encode()), nil, nil); st != http.StatusNotFound {
		t.Fatalf("locate while disabled: %d", st)
	}
}
