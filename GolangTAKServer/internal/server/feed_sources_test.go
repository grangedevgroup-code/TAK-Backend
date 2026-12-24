package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestAircraftMessages(t *testing.T) {
	st := &sbsState{tracks: map[string]*sbsTrack{}}
	now := time.Now()
	message := func(hex, callsign, altitude, speed, track, lat, lon, squawk, emergency string) string {
		return strings.Join([]string{
			"MSG", "3", "1", "1", hex, "1", "", "", "", "", callsign, altitude, speed, track, lat, lon, "", squawk, "", emergency, "", "0",
		}, ",")
	}
	if a := st.line(message("ABC", "", "", "", "", "1", "2", "", ""), now); a != nil {
		t.Error("a short address was accepted")
	}
	if a := st.line(message("ABC123", "", "", "", "", "", "", "", ""), now); a != nil {
		t.Error("an aircraft without a position was reported")
	}
	a := st.line(message("ABC123", "DAL55", "+12000", "250", "90", "40", "-75", "7700", "-1"), now)
	if a == nil || a.Flight != "DAL55" || string(a.AltBaro) != "12000" || *a.Speed != 250 || *a.Track != 90 || a.Squawk != "7700" || a.Emergency != "general" {
		t.Fatalf("the aircraft was read as %+v", a)
	}
	if again := st.line(message("ABC123", "", "", "", "", "40.1", "-75", "", "0"), now.Add(time.Second)); again != nil {
		t.Error("the aircraft was reported twice within two seconds")
	}
	a = st.line(message("ABC123", "", "NaN", "Inf", "", "", "", "", "0"), now.Add(3*time.Second))
	if a == nil || *a.Lat != 40.1 || string(a.AltBaro) != "12000" || *a.Speed != 250 || a.Emergency != "" {
		t.Errorf("unreadable numbers changed the aircraft to %+v", a)
	}
	for i := range maxTrackedAircraft + 1 {
		st.line(message(fmt.Sprintf("%06x", i), "", "", "", "", "1", "2", "", ""), now)
	}
	st.line(message("fffffe", "", "", "", "", "1", "2", "", ""), now.Add(10*time.Minute))
	if len(st.tracks) != 1 {
		t.Errorf("%d aircraft from ten minutes ago are still tracked", len(st.tracks)-1)
	}
	lat, lon := 95.0, 10.0
	if e := adsbEvent(adsbAircraft{Hex: "abc123", Lat: &lat, Lon: &lon}, time.Minute); e != nil {
		t.Error("an aircraft off the globe was put on the map")
	}
}

func TestTrackerReportsInEveryForm(t *testing.T) {
	for category, want := range map[string]string{
		"bus": "a-f-G-E-V-C", "Bicycle": "a-f-G-E-V", "ship": "a-f-S-X", "plane": "a-f-A-C-F", "helicopter": "a-f-A-C-H", "animal": "a-f-G", "person": "a-f-G-U-C",
	} {
		if got := trackerType(category); got != want {
			t.Errorf("%s is shown as %s, want %s", category, got, want)
		}
	}
	noon := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	for _, text := range []string{
		"2026-12-24T12:00:00Z", "2026-12-24T12:00:00.000+0000", "2026-12-24T14:00:00+0200", "2026-12-24 12:00:00", strconv.FormatInt(noon.Unix(), 10), strconv.FormatInt(noon.UnixMilli(), 10),
	} {
		if got := parseFixTime(text); !got.Equal(noon) {
			t.Errorf("%s was read as %s", text, got)
		}
	}
	if !parseFixTime("yesterday").IsZero() || !parseFixTime(" ").IsZero() {
		t.Error("an unreadable time was accepted")
	}
	altitude, accuracy, battery := 100.0, 7.0, 63.6
	e := trackerEvent(trackerFix{ID: "t", Lat: 1, Lon: 2, Time: time.Now().Add(time.Hour), Alt: &altitude, Accuracy: &accuracy, Battery: &battery, Status: "online"}, time.Hour)
	if e == nil || e.Point.Hae != altitude || e.Point.Ce != accuracy || e.Detail.Child("status").Attr("battery") != "64" || !strings.Contains(e.Detail.Child("remarks").Text, "Status online") {
		t.Fatalf("the tracker became %v", e)
	}
	for name, fx := range map[string]trackerFix{
		"no name": {Lat: 1, Lon: 2}, "off the globe": {ID: "t", Lat: 91, Lon: 2}, "no position": {ID: "t"}, "old": {ID: "t", Lat: 1, Lon: 2, Time: time.Now().Add(-2 * time.Hour)},
	} {
		if trackerEvent(fx, time.Hour) != nil {
			t.Errorf("a tracker with %s was put on the map", name)
		}
	}
}

func TestTrackerAppRequests(t *testing.T) {
	port := freePort(t)
	s := newTestServer(t, func(c *Config) {
		c.DataFeeds = []DataFeedConfig{{UUID: "f", Name: "Phones", Protocol: "osmand", Port: port, Sync: true, Enabled: true}}
	})
	base := "http://127.0.0.1:" + strconv.Itoa(port) + "/"
	for _, call := range []struct {
		method, query, body string
		status              int
		uid                 string
	}{
		{"GET", "?deviceid=a&location=10.5,20.5&hdop=4&heading=90", "", 200, "a"},
		{"GET", "?id=b&lat=1&lng=2&altitude=30", "", 200, "b"},
		{"POST", "", "id=c&lat=1&lon=2&name=Car", 200, "c"},
		{"POST", "", `{"device_id":"d","location":{"coords":{"latitude":1,"longitude":2,"speed":-1,"heading":-1},"battery":{"level":-1}}}`, 200, "d"},
		{"POST", "", `{"device_id":"","location":{}}`, 400, ""},
		{"POST", "", `{broken`, 400, ""},
		{"GET", "?id=e&location=10.5", "", 400, ""},
		{"GET", "?lat=1&lon=2", "", 400, ""},
		{"DELETE", "?id=e&lat=1&lon=2", "", 405, ""},
	} {
		st, body := doReq(t, http.DefaultClient, call.method, base+call.query, strings.NewReader(call.body), nil)
		if st != call.status {
			t.Errorf("%s %s %s: %d %s", call.method, call.query, call.body, st, body)
		}
		if call.uid != "" && feedLatest(s, "f", "traccar-"+call.uid) == nil {
			t.Errorf("tracker %s is not on the map", call.uid)
		}
	}
	if e := feedLatest(s, "f", "traccar-d"); e != nil && (e.Detail.Child("track") != nil || e.Detail.Child("status") != nil) {
		t.Errorf("unknown values were shown: %s", e.String())
	}
}

func TestPolledFeedsReportEveryFailure(t *testing.T) {
	s := newTestServer(t, nil)
	c := s.feedClient(DataFeedConfig{UUID: "f"}, "test")
	pages := map[string]string{"/api/devices": `[{"id":1,"name":"Van"},{"id":2,"disabled":true}]`, "/bad/api/devices": "not json", "/half/api/devices": "[]"}
	pages["/api/positions"] = `[{"deviceId":1,"latitude":1,"longitude":2,"attributes":{}},{"deviceId":2,"latitude":1,"longitude":2},{"deviceId":3,"latitude":1,"longitude":2}]`
	var authorization atomic.Value
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		authorization.Store(r.Header.Get("Authorization"))
		if r.URL.Path == "/locked/api/devices" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if pages[r.URL.Path] == "" {
			http.NotFound(w, r)
			return
		}
		io.WriteString(w, pages[r.URL.Path])
	}))
	defer srv.Close()
	hc := &http.Client{Timeout: 5 * time.Second}
	for path, want := range map[string]string{"/locked": "refused the user name", "/bad": "invalid character", "/half": "HTTP 404", "/gone": "HTTP 404"} {
		if err := s.pollTraccar(t.Context(), hc, DataFeedConfig{URL: srv.URL + path}, c); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", path, err)
		}
	}
	for _, address := range []string{"http://127.0.0.1:1", "http://bad host"} {
		if err := s.pollDump1090(t.Context(), hc, DataFeedConfig{URL: address}, c); err == nil {
			t.Errorf("%s answered", address)
		}
	}
	if err := s.pollTraccar(t.Context(), hc, DataFeedConfig{UUID: "f", URL: srv.URL, Password: "token"}, c); err != nil {
		t.Fatal(err)
	}
	if authorization.Load() != "Bearer token" {
		t.Errorf("the token was sent as %v", authorization.Load())
	}
}

func TestPolledFeedRecoversAfterAFailure(t *testing.T) {
	var working atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !working.Load() {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		io.WriteString(w, `{"aircraft":[{"hex":"abc123","lat":1,"lon":2}]}`)
	}))
	defer srv.Close()
	s := newTestServer(t, func(c *Config) {
		c.DataFeeds = []DataFeedConfig{{UUID: "f", Name: "Planes", Protocol: "dump1090", URL: srv.URL + "/data.json?key=1", Interval: 1, Sync: true, Enabled: true}}
	})
	problem := func() string {
		_, body := doReq(t, http.DefaultClient, "GET", plainURL(s, "/api/datafeeds"), nil, feedAdmin(t, s))
		return string(body)
	}
	waitFor(t, "the failure to be shown", 5*time.Second, func() bool { return strings.Contains(problem(), "HTTP 502") })
	working.Store(true)
	waitFor(t, "the aircraft", 15*time.Second, func() bool { return feedLatest(s, "f", "ICAO-ABC123") != nil })
	waitFor(t, "the failure to be cleared", 5*time.Second, func() bool { return !strings.Contains(problem(), "HTTP 502") })
}

func TestShipReceiversOverTCP(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			io.WriteString(conn, "noise\r\n!AIVDM,1,1,,A,15RTgt0PAso;90TKcjM8h6g208CQ,0*4A\r\n")
			conn.Close()
		}
	}()
	s := newTestServer(t, func(c *Config) {
		c.DataFeeds = []DataFeedConfig{{UUID: "f", Name: "Ships", Protocol: "ais", Address: "127.0.0.1", Port: ln.Addr().(*net.TCPAddr).Port, Sync: true, Enabled: true}}
	})
	waitFor(t, "the ship", 5*time.Second, func() bool { return feedLatest(s, "f", "MMSI-371798000") != nil })
	udp, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer udp.Close()
	used := udp.LocalAddr().(*net.UDPAddr).Port
	for name, f := range map[string]DataFeedConfig{
		"a used UDP port": {Protocol: "ais", Port: used}, "a used TCP port": {Protocol: "osmand", Port: busyPort(t)}, "no receiver": {Protocol: "sbs"}, "a bad port": {Protocol: "sbs", Port: -1},
	} {
		f.UUID, f.Name = "g", "g"
		if ours, err := s.startInputFeed(t.Context(), f); !ours || err == nil {
			t.Errorf("%s: %v %v", name, ours, err)
		}
	}
}

func TestMissionFeedPages(t *testing.T) {
	s, _ := newFeedServer(t)
	admin := feedAdmin(t, s)
	const mission = "/Marti/api/missions/watch"
	square := url.Values{"filterPolygon": {"0,0;0,10;10,10"}, "filterCotTypes": {"a-h, a-f"}, "filterCallsign": {" Eagle "}, "uid": {"mf-1"}, "dataFeedUid": {"feed-sensors"}}.Encode()
	runCalls(t, s, admin, []apiCall{
		{"PUT", mission + "?creatorUid=A&tool=public", "", 201, ""},
		{"POST", mission + "/feed?dataFeedUid=none", "", 404, "no data feed"},
		{"POST", mission + "/feed", "", 404, "no data feed"},
		{"POST", mission + "/feed?dataFeedUid=feed-sensors&filterPolygon=1,2", "", 400, "three points"},
		{"POST", mission + "/feed?dataFeedUid=feed-sensors&filterPolygon=1,2;3,4;5", "", 400, "three points"},
		{"POST", mission + "/feed?dataFeedUid=feed-sensors&filterPolygon=1,2;x,4;5,6", "", 400, "three points"},
		{"POST", mission + "/feed?dataFeedUid=feed-sensors&filterPolygon=1,2;3,y;5,6", "", 400, "three points"},
		{"POST", mission + "/feed?" + square, "", 200, `"filterCallsign":"Eagle"`},
		{"POST", mission + "/feed?" + square, "", 200, `"uid":"mf-1"`},
	})
	m, _ := s.missions.Get("watch")
	if len(m.Feeds) != 1 || strings.Join(m.Feeds[0].FilterCotTypes, " ") != "a-f a-h" {
		t.Fatalf("the mission's feeds are %+v", m.Feeds)
	}
	runCalls(t, s, admin, []apiCall{
		{"POST", "/Marti/api/missions/" + m.GUID + "/feed?dataFeedUid=feed-sensors&uid=mf-2", "", 200, `"mf-2"`},
		{"DELETE", mission + "/feed/none", "", 404, "not in the mission"},
	})
	s.missions.db.Close()
	runCalls(t, s, admin, []apiCall{
		{"POST", mission + "/feed?dataFeedUid=feed-sensors", "", 500, "could not save the mission"},
		{"DELETE", mission + "/feed/mf-1", "", 500, "could not save the mission"},
	})
}

func TestMissionFeedFilters(t *testing.T) {
	inside := testEvent(t, "A", "Alpha")
	inside.Point.Lat, inside.Point.Lon = 5, 5
	for polygon, want := range map[string]bool{
		"": true, "0 0,0 10,10 10,10 0": true, "20 20,20 30,30 30": false, "0 0,0 10": false, "0 0,0 x,10 10": false, "0,0 10,10 10": false,
	} {
		ref := missionFeedRef{feed: MissionFeed{FilterPolygon: polygon}, poly: parseFilterPolygon(polygon)}
		if got := ref.matches(inside); got != want {
			t.Errorf("the area %q gave %v", polygon, got)
		}
	}
	if (missionFeedRef{feed: MissionFeed{FilterCallsign: "other"}}).matches(inside) {
		t.Error("another callsign passed the filter")
	}
}

func TestFederationHubPages(t *testing.T) {
	s := newTestServer(t, func(c *Config) {
		c.FederationHub = FederationHubConfig{Enabled: true, DenyUnlisted: true, Nodes: []HubNode{
			{ID: "tok", Type: hubNodeToken}, {ID: "ca", Type: hubNodeCA, CAFingerprint: strings.Repeat("ab", 32), AllowTokenAuth: true},
		}}
		c.Federation.Federates = []FederateConfig{{ID: "west", Name: "West"}}
	})
	admin := adminHeaders(t, s)
	if err := s.fedSeen.Put("west", seenFederate{RemoteGroups: []string{"Their Group"}}); err != nil {
		t.Fatal(err)
	}
	runCalls(t, s, admin, []apiCall{
		{"GET", "/api/fedhub/groups", "", 200, "Their Group"},
		{"POST", "/api/fedhub/nodes/tok/tokens", `{"name":" "}`, 400, "name"},
		{"POST", "/api/fedhub/nodes/ca/tokens", `{"name":"x"}`, 404, "no token group"},
		{"DELETE", "/api/fedhub/nodes/ca/tokens/x", "", 404, "no token group"},
		{"DELETE", "/api/fedhub/nodes/tok/tokens/x", "", 404, "no token with that id"},
		{"PUT", "/api/fedhub/policy", "{", 400, "as JSON"},
		{"PUT", "/api/fedhub/policy", `{"nodes":[{"id":"a","type":"token"},{"id":"a","type":"token"}]}`, 400, "used twice"},
		{"PUT", "/api/fedhub/policy", `{"nodes":[{"type":"federate"}]}`, 400, "needs a federate name"},
	})
	fp := strings.Repeat("ab", 32)
	if !s.hubTokenAllowed(fedTokenClaims{CAFingerprint: fp}) || s.hubTokenAllowed(fedTokenClaims{CAFingerprint: strings.Repeat("cd", 32)}) || s.hubTokenAllowed(fedTokenClaims{}) {
		t.Error("the certificate authority's token rule is wrong")
	}
	listed := s.fedClient(KindFederation, "listed", "x", &fedPolicy{caFP: fp})
	unlisted := s.fedClient(KindFederation, "unlisted", "x", &fedPolicy{caFP: strings.Repeat("cd", 32)})
	outgoing := s.fedClient(KindFederation, "outgoing", "x", &fedPolicy{outbound: true})
	partner := s.fedClient(KindFederation, "partner", "x", &fedPolicy{tokenGroup: "tok", tokenID: "t1"})
	for _, c := range []*Client{listed, unlisted, outgoing, partner} {
		s.hub.Add(c)
		defer s.hub.Remove(c)
	}
	runCalls(t, s, admin, []apiCall{
		{"PUT", "/api/fedhub/policy", `{"enabled":true,"denyUnlisted":true,"nodes":[{"id":"tok","type":"token","tokens":[{"id":"t1","name":"one"}]},{"id":"ca","type":"ca","caFingerprint":"` + fp + `"}]}`, 200, ""},
		{"GET", "/api/fedhub/connections", "", 200, `"direction":"outbound"`},
	})
	if !unlisted.IsClosed() || listed.IsClosed() || outgoing.IsClosed() {
		t.Errorf("after the policy change: unlisted closed %v, listed closed %v, outgoing closed %v", unlisted.IsClosed(), listed.IsClosed(), outgoing.IsClosed())
	}
	runCalls(t, s, admin, []apiCall{{"DELETE", "/api/fedhub/nodes/tok/tokens/t1", "", 200, ""}})
	if !partner.IsClosed() {
		t.Error("a partner stayed connected after its token was deleted")
	}
	breakStorage(t, s)
	runCalls(t, s, admin, []apiCall{{"POST", "/api/fedhub/nodes/tok/tokens", `{"name":"late"}`, 500, ""}})
	if hubTokenStatus(errors.New("disk full")) != http.StatusInternalServerError || validHubFilter("sometimes") || !validHubFilter("Both") {
		t.Error("the hub's answers are wrong")
	}
	for filter, want := range map[string]bool{"allowed": true, "disallowed": false, "both": false, "": true} {
		edge := HubEdge{Filter: filter, AllowedGroups: []string{"Blue"}, DisallowedGroups: []string{"Red"}}
		if got := edge.passes([]string{"Blue", "Red"}, nil); got != want {
			t.Errorf("the %q filter gave %v", filter, got)
		}
	}
}

func TestOlderVideoAndRepeaterPages(t *testing.T) {
	s := newTestServer(t, nil)
	admin := adminHeaders(t, s)
	blue := addMember(t, s, "bea", "Blue")
	red := addMember(t, s, "rex", "Red")
	const video, period = "/Marti/api/video/cam", "/Marti/api/repeater/period"
	feed := `{"alias":"Gate","active":false,"feeds":[{"url":"rtsp://cam.example/live","latitude":"1","longitude":"2","ignoreEmbeddedKLV":"true","networkTimeout":"5"}]}`
	runCalls(t, s, blue, []apiCall{
		{"PUT", video, `{"feeds":[]}`, 400, "at least one feed"},
		{"PUT", video, `nonsense`, 400, "at least one feed"},
		{"PUT", video, feed, 200, `"alias":"Gate"`},
		{"PUT", video, strings.Replace(feed, "Gate", "Back gate", 1), 200, "Back gate"},
		{"GET", period, "", 200, `"data":`},
		{"POST", period, "2000", 403, ""},
		{"GET", "/Marti/api/security/verifyConfig", "", 403, ""},
	})
	saved, _ := s.videos.Get("cam")
	if saved.Creator != "bea" || !saved.IgnoreKLV || saved.Active || saved.Timeout != "5" || strings.Join(saved.Groups, ",") != "Blue" {
		t.Errorf("the video was saved as %+v", saved)
	}
	runCalls(t, s, red, []apiCall{{"PUT", video, feed, 403, "only the creator"}})
	runCalls(t, s, admin, []apiCall{
		{"POST", period, "20", 400, "between 1000 and 3600000"},
		{"POST", period, "soon", 400, "between 1000 and 3600000"},
		{"POST", period, "2000", 200, ""},
		{"GET", "/Marti/api/security/verifyConfig", "", 200, "Successfully"},
		{"GET", "/Marti/api/repeater/remove/none", "", 200, "false"},
	})
	if s.Config().Repeater.IntervalSec != 2 {
		t.Errorf("the period was saved as %d s", s.Config().Repeater.IntervalSec)
	}
	breakStorage(t, s)
	runCalls(t, s, admin, []apiCall{{"POST", period, "3000", 500, ""}, {"PUT", video, feed, 500, ""}})
}

func TestPagedMissionsFilterAndSort(t *testing.T) {
	s := newTestServer(t, nil)
	admin := adminHeaders(t, s)
	red := addMember(t, s, "rex", "Red")
	if _, err := s.dir.EnsureGroup("Blue", "", false); err != nil {
		t.Fatal(err)
	}
	for _, call := range []string{"alpha?keywords=fire&group=Blue&creatorUid=Z", "Bravo?keywords=flood&group=Red&creatorUid=Y", "charlie?group=Red&creatorUid=X&password=secret"} {
		name, query, _ := strings.Cut(call, "?")
		runCalls(t, s, admin, []apiCall{{"PUT", "/Marti/api/missions/" + name + "?tool=public&" + query, "", 201, ""}})
	}
	names := func(headers map[string]string, query string) string {
		t.Helper()
		st, body := doReq(t, http.DefaultClient, "GET", plainURL(s, "/Marti/api/pagedmissions?tool=public&"+query), nil, headers)
		if st != http.StatusOK {
			t.Fatalf("%s: %d %s", query, st, body)
		}
		var page struct {
			Data []struct {
				Name string `json:"name"`
			} `json:"data"`
		}
		if err := json.Unmarshal(body, &page); err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, m := range page.Data {
			out = append(out, m.Name)
		}
		return strings.Join(out, " ")
	}
	guid, _ := s.missions.Get("alpha")
	for query, want := range map[string]string{
		"": "alpha Bravo charlie", "ascending=false": "charlie Bravo alpha", "sort=creatorUid": "charlie Bravo alpha", "sort=createTime": "alpha Bravo charlie",
		"passwordProtected=false": "alpha Bravo", "nameFilter=RAV": "Bravo", "uidFilter=" + guid.GUID: "alpha", "uidFilter=Y": "Bravo",
		"keywordFilter=fire": "alpha", "groupFilter=Red": "Bravo charlie", "pagesize=2&page=1": "charlie", "limit=1": "alpha", "page=9": "", "page=-1&pagesize=1": "alpha",
	} {
		if got := names(admin, query); got != want {
			t.Errorf("%q lists %q, want %q", query, got, want)
		}
	}
	if got := names(red, ""); got != "Bravo charlie" {
		t.Errorf("a red user sees %q", got)
	}
}

func TestMissionsAreSentOnlyWithinTheSendersGroups(t *testing.T) {
	s := newTestServer(t, func(c *Config) { c.StrictGroups = true })
	admin := adminHeaders(t, s)
	blue := addMember(t, s, "bea", "Blue")
	addMember(t, s, "bob", "Blue")
	addMember(t, s, "rex", "Red")
	friend, stranger := signedInDevice(t, s, "bob", "BOB", "Bob"), signedInDevice(t, s, "rex", "REX", "Rex")
	const hashChars = 64
	offered := func(c *Client) bool {
		for uid := range drain(c, 400*time.Millisecond) {
			if len(uid) == hashChars {
				return true
			}
		}
		return false
	}
	drain(friend, 200*time.Millisecond)
	drain(stranger, 200*time.Millisecond)
	const mission = "/Marti/api/missions/share"
	runCalls(t, s, blue, []apiCall{
		{"PUT", mission + "?tool=public&group=Blue", "", 201, ""},
		{"POST", mission + "/send", "", 400, "empty contacts"},
		{"POST", mission + "/send?contacts=BOB,REX", "", 200, ""},
	})
	if !offered(friend) || offered(stranger) {
		t.Error("a mission must reach the contact in the sender's group and nobody else")
	}
	runCalls(t, s, admin, []apiCall{{"POST", mission + "/send?contacts=REX", "", 200, ""}})
	if !offered(stranger) {
		t.Error("an administrator could not send a mission to every contact")
	}
}
