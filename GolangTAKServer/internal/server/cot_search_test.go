package server

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/cot"
)

// receivedBy starts a CoT search that sends its results to a new TCP port and returns what arrived.
func receivedBy(t *testing.T, s *Server, headers map[string]string, form url.Values) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	form.Set("hostName", "127.0.0.1")
	form.Set("port", strconv.Itoa(ln.Addr().(*net.TCPAddr).Port))
	if st, body := doReq(t, http.DefaultClient, "POST", plainURL(s, "/Marti/CotQueryServlet"), strings.NewReader(form.Encode()), headers); st != http.StatusOK {
		t.Fatalf("the search gave %d %s", st, body)
	}
	ln.(*net.TCPListener).SetDeadline(time.Now().Add(10 * time.Second))
	conn, err := ln.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(10 * time.Second))
	got, err := io.ReadAll(conn)
	if err != nil {
		t.Fatal(err)
	}
	return string(got)
}

func TestSearchesFindEventsInAnArea(t *testing.T) {
	s := newTestServer(t, nil)
	headers := adminHeaders(t, s)
	headers["Content-Type"] = "application/x-www-form-urlencoded"
	for uid, at := range map[string][2]float64{"NEAR": {10, 20}, "FAR": {50, 60}, "DATELINE": {5, 179.9}} {
		e := cot.New(uid, "a-f-G", "m-g", time.Minute)
		e.Point.Lat, e.Point.Lon = at[0], at[1]
		s.hub.Publish(NewMessage(e, nil, s.dir.Mask([]string{"__ANON__"})))
	}
	waitFor(t, "the events to be saved", 5*time.Second, func() bool { return len(storedEvents(t, s.history, historyQuery{Limit: 10})) >= 3 })
	for name, c := range map[string]struct {
		form url.Values
		want string
	}{
		"everything":          {url.Values{}, "NEAR FAR DATELINE"},
		"a circle":            {url.Values{"searchArea": {"circle"}, "centerLatitude": {"10"}, "centerLongitude": {"20"}, "radius": {"1000"}}, "NEAR"},
		"a rectangle":         {url.Values{"searchArea": {"Rectangle"}, "rectangleTop": {"55"}, "rectangleBottom": {"45"}, "rectangleLeft": {"55"}, "rectangleRight": {"65"}}, "FAR"},
		"across 180 degrees":  {url.Values{"searchArea": {"rectangle"}, "rectangleTop": {"10"}, "rectangleBottom": {"0"}, "rectangleLeft": {"170"}, "rectangleRight": {"-170"}}, "DATELINE"},
		"a replay":            {url.Values{"replayMode": {"true"}, "replaySpeed": {"1000"}}, "NEAR FAR DATELINE"},
		"another kind of CoT": {url.Values{"cotType": {"b-m-p"}}, ""},
		"another time":        {url.Values{"maximumStartTime": {"2001-03-29T16:41:03.5Z"}}, ""},
	} {
		got := receivedBy(t, s, headers, c.form)
		for _, uid := range []string{"NEAR", "FAR", "DATELINE"} {
			if found, wanted := strings.Contains(got, `uid="`+uid+`"`), strings.Contains(c.want, uid); found != wanted {
				t.Errorf("%s: %s was sent: %v, want %v", name, uid, found, wanted)
			}
		}
	}
	runCalls(t, s, headers, []apiCall{
		{"POST", "/Marti/CotQueryServlet", "hostName=127.0.0.1&port=0", 400, "Invalid port number"},
		{"POST", "/Marti/CotQueryServlet", "hostName=127.0.0.1&port=9&minimumStartTime=yesterday", 400, "Invalid date format"},
		{"POST", "/Marti/CotQueryServlet", "hostName=127.0.0.1&port=9&searchArea=circle&centerLatitude=x&centerLongitude=1&radius=5", 400, "centerLatitude must be a number"},
		{"GET", "/Marti/api/cot/search/date", "", 200, "java.util.Date"},
		{"GET", "/Marti/api/cot/search/none", "", 404, "no such search"},
		{"GET", "/Marti/api/cot/search", "", 200, "DONE"},
	})
}

func TestSearchResultsGoOutByUDPAndFailuresAreShown(t *testing.T) {
	s := newTestServer(t, nil)
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer pc.Close()
	events := []*cot.Event{cot.New("FIRST", "a-f-G", "m-g", time.Minute), cot.New("SECOND", "a-f-G", "m-g", time.Minute)}
	events[1].Time = events[0].Time.Add(100 * time.Millisecond)
	var found historyHits
	for _, e := range events {
		found.hits = append(found.hits, historyHit{uid: e.UID, xml: e.String(), time: e.Time})
	}
	s.cotSearch.put(&cotSearch{ID: "udp", Active: true})
	s.deliverCotSearch(t.Context(), "udp", "udp", pc.LocalAddr().String(), found, true, 1)
	buf := make([]byte, maxUDPTestBytes)
	for _, e := range events {
		pc.SetReadDeadline(time.Now().Add(5 * time.Second))
		n, _, err := pc.ReadFrom(buf)
		if err != nil || !strings.Contains(string(buf[:n]), e.UID) {
			t.Fatalf("got %q, %v, want %s", buf[:n], err, e.UID)
		}
	}
	s.cotSearch.put(&cotSearch{ID: "closed", Active: true})
	s.deliverCotSearch(t.Context(), "closed", "tcp", "127.0.0.1:"+strconv.Itoa(freePort(t)), found, false, 1)
	states := map[string]cotSearch{}
	for _, c := range s.cotSearch.snapshot() {
		states[c.ID] = c
	}
	if c := states["udp"]; c.Status != "DONE" || c.Active || c.BytesSent == 0 {
		t.Errorf("the finished search is %+v", c)
	}
	if c := states["closed"]; c.Status != "ERROR" || c.Active || c.Message == "" {
		t.Errorf("the failed search is %+v", c)
	}
	for i := range maxCotSearches * 2 {
		s.cotSearch.put(&cotSearch{ID: fmt.Sprint("old-", i), Timestamp: time.Unix(int64(i), 0)})
	}
	if n := len(s.cotSearch.snapshot()); n > maxCotSearches {
		t.Errorf("%d searches are kept", n)
	}
}

const maxUDPTestBytes = 64 << 10
