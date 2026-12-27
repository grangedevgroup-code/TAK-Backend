package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/cot"
	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/websocket"
)

func addMember(t *testing.T, s *Server, name, group string) map[string]string {
	t.Helper()
	if _, err := s.dir.AddUser(name, name+"-password", false, []string{group}); err != nil {
		t.Fatal(err)
	}
	return basicAuth(name, name+"-password")
}

func jsonMap(t *testing.T, body []byte) map[string]any {
	t.Helper()
	var out map[string]any
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("%v in %.300s", err, body)
	}
	return out
}

func dialSocket(t *testing.T, s *Server, path string, headers map[string]string) *websocket.Conn {
	t.Helper()
	h := http.Header{}
	for k, v := range headers {
		h.Set(k, v)
	}
	conn, _, err := websocket.Dial(context.Background(), "ws"+strings.TrimPrefix(plainURL(s, path), "http"), &websocket.DialOptions{Header: h})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.CloseNow() })
	return conn
}

func readUntil(t *testing.T, conn *websocket.Conn, want string) {
	t.Helper()
	conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	for {
		_, data, err := conn.ReadMessage()
		if err != nil {
			t.Fatalf("waiting for %q: %v", want, err)
		}
		if strings.Contains(string(data), want) {
			return
		}
	}
}

// freshSignInLimit keeps this test's wrong passwords from counting against other tests.
func freshSignInLimit(t *testing.T) {
	t.Helper()
	shared := authLimiter
	authLimiter = newLimiter(shared.max, shared.window)
	t.Cleanup(func() { authLimiter = shared })
}

func TestDashboardSessionStartsAndEnds(t *testing.T) {
	s := newTestServer(t, nil)
	adminHeaders(t, s)
	jar, _ := cookiejar.New(nil)
	browser := &http.Client{Jar: jar}
	json := map[string]string{"Content-Type": "application/json", "X-Requested-With": "GolangTAKServer"}
	call := func(method, path, body string) (int, string) {
		t.Helper()
		status, answer := doReq(t, browser, method, plainURL(s, path), strings.NewReader(body), json)
		return status, string(answer)
	}
	if status, _ := call("POST", "/api/login", "{"); status != http.StatusBadRequest {
		t.Errorf("a broken sign-in body: %d", status)
	}
	if status, _ := call("POST", "/api/login", `{"username":"boss","password":"wrong"}`); status != http.StatusUnauthorized {
		t.Errorf("a wrong password: %d", status)
	}
	if status, body := call("POST", "/api/login", `{"username":"boss","password":"boss-password"}`); status != http.StatusOK {
		t.Fatalf("sign-in: %d %s", status, body)
	}
	status, body := call("GET", "/api/me", "")
	if status != http.StatusOK || !strings.Contains(body, `"csrf"`) {
		t.Fatalf("the session is not in use: %d %s", status, body)
	}
	json["X-CSRF-Token"] = jsonField(t, []byte(body), "csrf")
	if status, _ := call("PUT", "/api/me/password", "{"); status != http.StatusBadRequest {
		t.Errorf("a broken password body: %d", status)
	}
	if status, _ := call("PUT", "/api/me/password", `{"current":"wrong","password":"another-password"}`); status != http.StatusForbidden {
		t.Errorf("a wrong current password: %d", status)
	}
	if status, _ := call("PUT", "/api/me/password", `{"current":"boss-password","password":"short"}`); status != http.StatusBadRequest {
		t.Errorf("a short new password: %d", status)
	}
	if status, body := call("PUT", "/api/me/password", `{"current":"boss-password","password":"another-password"}`); status != http.StatusOK {
		t.Errorf("changing the password: %d %s", status, body)
	}
	if status, _ := call("GET", "/api/me", ""); status != http.StatusOK {
		t.Error("changing the password signed out the browser that changed it")
	}
	if status, _ := call("POST", "/api/logout", ""); status != http.StatusOK {
		t.Errorf("sign-out: %d", status)
	}
	if status, _ := call("GET", "/api/me", ""); status == http.StatusOK {
		t.Error("the session still works after signing out")
	}
}

func TestRepeatedWrongPasswordsAreSlowedDown(t *testing.T) {
	s := newTestServer(t, nil)
	adminHeaders(t, s)
	freshSignInLimit(t)
	last := 0
	for range 60 {
		last, _ = doReq(t, http.DefaultClient, "POST", plainURL(s, "/api/login"), strings.NewReader(`{"username":"boss","password":"wrong"}`), map[string]string{"Content-Type": "application/json", "X-Requested-With": "x"})
		if last == http.StatusTooManyRequests {
			break
		}
	}
	if last != http.StatusTooManyRequests {
		t.Fatalf("guessing was never slowed down: %d", last)
	}
	form := url.Values{"username": {"boss"}, "password": {"boss-password"}}.Encode()
	status, _ := doReq(t, http.DefaultClient, "POST", plainURL(s, "/login"), strings.NewReader(form), map[string]string{"Content-Type": "application/x-www-form-urlencoded"})
	if status != http.StatusTooManyRequests {
		t.Errorf("the sign-in form still answers: %d", status)
	}
}

func TestConnectionDetails(t *testing.T) {
	s := newTestServer(t, func(c *Config) { c.ExtraNames = []string{"tak.example.org", " TAK.example.org "} })
	admin := adminHeaders(t, s)
	status, body := doReq(t, http.DefaultClient, "GET", plainURL(s, "/api/connect"), nil, admin)
	got := jsonMap(t, body)
	port := strconv.Itoa(s.Config().Ports.WebSocket)
	if status != http.StatusOK || got["websocketUrl"] != "ws://127.0.0.1:"+port+"/" || got["host"] != "127.0.0.1" {
		t.Fatalf("connection details: %d %.500s", status, body)
	}
	names := 0
	for _, h := range got["hosts"].([]any) {
		if strings.EqualFold(h.(string), "tak.example.org") {
			names++
		}
	}
	if names != 1 {
		t.Errorf("the extra name is listed %d times", names)
	}
	proxied := map[string]string{"Authorization": admin["Authorization"], "X-Forwarded-Proto": "https"}
	_, body = doReq(t, http.DefaultClient, "GET", plainURL(s, "/api/connect"), nil, proxied)
	if !strings.HasPrefix(jsonMap(t, body)["websocketUrl"].(string), "wss://") {
		t.Errorf("behind an HTTPS proxy: %.300s", body)
	}
	_, body = doReq(t, http.DefaultClient, "GET", plainURL(s, "/api/connect?host=field.example.org"), nil, proxied)
	if got := jsonMap(t, body); got["websocketUrl"] != "ws://field.example.org:"+port+"/" || !strings.HasPrefix(got["tlsConnect"].(string), "field.example.org:") {
		t.Errorf("another host name: %.300s", body)
	}
	if _, err := s.UpdateConfig(func(c *Config) error { c.Ports.TCP = 0; return nil }); err != nil {
		t.Fatal(err)
	}
	if _, body = doReq(t, http.DefaultClient, "GET", plainURL(s, "/api/connect"), nil, admin); !strings.HasSuffix(jsonMap(t, body)["tcpConnect"].(string), strconv.Itoa(s.Config().Ports.TCPAlt)+":tcp") {
		t.Errorf("the second TCP port is not offered: %.300s", body)
	}
}

func TestQRCodesAndCertificatesDownload(t *testing.T) {
	s := newTestServer(t, nil)
	admin := adminHeaders(t, s)
	runCalls(t, s, admin, []apiCall{
		{"GET", "/api/qr", "", 400, "data parameter is required"},
		{"GET", "/api/qr?data=" + strings.Repeat("x", maxQRDataChars+1), "", 400, "data parameter is required"},
		{"GET", "/api/qr?data=hello", "", 200, "<svg"},
		{"GET", "/api/qr?data=hello&format=png", "", 200, "\x89PNG"},
		{"GET", "/api/ca.pem", "", 200, "BEGIN CERTIFICATE"},
		{"GET", "/api/truststore.p12", "", 200, "\x30"},
	})
}

func TestEnrollmentCodesAndPackageLinks(t *testing.T) {
	s := newTestServer(t, nil)
	admin := adminHeaders(t, s)
	mia := addMember(t, s, "mia", "Night")
	runCalls(t, s, mia, []apiCall{
		{"POST", "/api/connect/enroll", "{", 400, ""},
		{"POST", "/api/connect/enroll", `{"user":"boss"}`, 403, "only create enrollment codes for yourself"},
		{"POST", "/api/connect/enroll", `{"hours":2,"uses":1,"host":"field.example.org"}`, 200, "field.example.org"},
		{"POST", "/api/package/link", "{", 400, ""},
		{"POST", "/api/package/link", `{"user":"boss"}`, 403, "only create links for yourself"},
		{"POST", "/api/package/link", `{"type":"wrong"}`, 400, "unknown package type"},
		{"GET", "/api/package?user=boss", "", 403, "your own connection package"},
	})
	runCalls(t, s, admin, []apiCall{
		{"POST", "/api/connect/enroll", `{"user":"nobody"}`, 400, ""},
		{"GET", "/api/package?user=nobody", "", 400, ""},
		{"GET", "/api/package?type=wrong", "", 400, "unknown package type"},
		{"GET", "/dl/not-a-link", "", 404, "expired or was already used"},
	})
	link := func(body string) string {
		t.Helper()
		status, answer := doReq(t, http.DefaultClient, "POST", plainURL(s, "/api/package/link"), strings.NewReader(body), mia)
		if status != http.StatusOK {
			t.Fatalf("%s: %d %s", body, status, answer)
		}
		return jsonField(t, answer, "url")
	}
	plain := link(`{"type":"enroll","plain":true,"minutes":5}`)
	if !strings.HasPrefix(plain, plainURL(s, "/dl/")) {
		t.Fatalf("a plain link: %s", plain)
	}
	if status, data := doReq(t, http.DefaultClient, "GET", plain, nil, nil); status != http.StatusOK || !strings.HasPrefix(string(data), "PK") {
		t.Errorf("the link gave no package: %d", status)
	}
	if status, _ := doReq(t, http.DefaultClient, "GET", plain, nil, nil); status != http.StatusNotFound {
		t.Errorf("a one-time link worked twice: %d", status)
	}
	secure, _ := url.Parse(link(`{}`))
	if secure.Scheme != "https" {
		t.Errorf("links use HTTPS unless asked otherwise: %s", secure)
	}
	expired := strings.TrimPrefix(link(`{"plain":true}`), plainURL(s, ""))
	removed := strings.TrimPrefix(link(`{"plain":true}`), plainURL(s, ""))
	s.linkMu.Lock()
	s.links[strings.TrimPrefix(expired, "/dl/")].expires = time.Now().Add(-time.Second)
	s.linkMu.Unlock()
	runCalls(t, s, nil, []apiCall{{"GET", expired, "", 404, "expired or was already used"}})
	s.linkMu.Lock()
	s.links["old"] = &downloadLink{expires: time.Now().Add(-time.Second)}
	s.linkMu.Unlock()
	link(`{}`)
	s.linkMu.Lock()
	_, kept := s.links["old"]
	s.linkMu.Unlock()
	if kept {
		t.Error("expired links pile up")
	}
	if _, err := s.dir.DeleteUser("mia"); err != nil {
		t.Fatal(err)
	}
	runCalls(t, s, nil, []apiCall{{"GET", removed, "", 500, ""}})
}

func TestClientListAndDisconnect(t *testing.T) {
	s := newTestServer(t, nil)
	admin := adminHeaders(t, s)
	day, night := addMember(t, s, "dana", "Day"), addMember(t, s, "nils", "Night")
	phone := signedInDevice(t, s, "dana", "dana-phone", "Dana")
	runCalls(t, s, day, []apiCall{{"GET", "/api/clients", "", 200, "dana-phone"}, {"DELETE", "/api/clients/1", "", 403, ""}})
	if _, body := doReq(t, http.DefaultClient, "GET", plainURL(s, "/api/clients"), nil, night); strings.Contains(string(body), "dana-phone") {
		t.Error("another group's device is listed")
	}
	id := strconv.FormatUint(phone.ID, 10)
	runCalls(t, s, admin, []apiCall{
		{"GET", "/api/status", "", 200, `"clientsByKind":{"`},
		{"DELETE", "/api/clients/999999", "", 404, "no such client"},
		{"DELETE", "/api/clients/" + id, "", 200, `"ok":true`},
	})
	if _, body := doReq(t, http.DefaultClient, "GET", plainURL(s, "/api/clients"), nil, admin); strings.Contains(string(body), "dana-phone") {
		t.Error("a disconnected device is still listed")
	}
	waitFor(t, "the device to be disconnected", 5*time.Second, phone.IsClosed)
	s.hub.Remove(phone)
	waitFor(t, "the device to be listed as disconnected", 5*time.Second, func() bool {
		_, body := doReq(t, http.DefaultClient, "GET", plainURL(s, "/api/devices"), nil, admin)
		return strings.Contains(string(body), `"Disconnected"`)
	})
	runCalls(t, s, admin, []apiCall{{"DELETE", "/api/devices/dana-phone", "", 200, `"ok":true`}})
	for _, c := range s.hub.Clients() {
		if c.Internal() {
			runCalls(t, s, admin, []apiCall{{"DELETE", "/api/clients/" + strconv.FormatUint(c.ID, 10), "", 400, "built-in listener"}})
		}
	}
}

func TestEventsHistoryAndTracks(t *testing.T) {
	s := newTestServer(t, nil)
	admin := adminHeaders(t, s)
	day, night := addMember(t, s, "dana", "Day"), addMember(t, s, "nils", "Night")
	post := func(headers map[string]string, query, body string, status int, want string) {
		t.Helper()
		runCalls(t, s, headers, []apiCall{{"POST", "/api/cot" + query, body, status, want}})
	}
	post(day, "", "not an event", 400, "no valid CoT events")
	post(day, "?groups=Night", saXML("dana-1", "Dana", 40, -105), 403, "not in group Night")
	post(day, "?groups=Day", saXML("dana-1", "Dana", 40, -105)+saXML("dana-1", "Dana", 40.01, -105), 200, `"published":2`)
	signedInDevice(t, s, "dana", "dana-1", "Dana")
	post(admin, "?groups=Night", saXML("night-1", "Owl", 41, -106), 200, `"published":1`)
	waitFor(t, "the events to be stored", 5*time.Second, func() bool {
		_, body := doReq(t, http.DefaultClient, "GET", plainURL(s, "/api/cot/history?uid=dana-1"), nil, day)
		return strings.Count(string(body), `"uid":"dana-1"`) == 2
	})
	runCalls(t, s, day, []apiCall{
		{"GET", "/api/cot/latest?uid=dana-1&xml=1", "", 200, `callsign=\"Dana\"`},
		{"GET", "/api/cot/latest?uid=night-1", "", 200, "[]"},
		{"GET", "/api/cot/latest?type=b-", "", 200, "[]"},
		{"GET", "/api/cot/history?format=xml&uid=dana-1", "", 200, "<events><event"},
		{"GET", "/api/tracks?minutes=5", "", 200, `"dana-1":{"callsign":"Dana"`},
		{"GET", "/api/tracks?uid=night-1", "", 200, "{}"},
		{"GET", "/api/kml", "", 200, "Dana"},
		{"GET", "/Marti/ExportMissionKML?startTime=2020-01-01T00:00:00Z&endTime=2099-01-01T00:00:00Z&uid=dana-1", "", 200, "Dana"},
	})
	for _, path := range []string{"/api/kml", "/api/kml?uid=dana-1", "/api/tracks?uid=dana-1", "/api/cot/history?format=xml"} {
		if _, body := doReq(t, http.DefaultClient, "GET", plainURL(s, path), nil, night); strings.Contains(string(body), "Dana") {
			t.Errorf("%s shows another group's track", path)
		}
	}
}

func TestChatFromTheDashboard(t *testing.T) {
	s := newTestServer(t, nil)
	day := addMember(t, s, "dana", "Day")
	signedInDevice(t, s, "dana", "dana-phone", "Dana")
	if _, err := s.dir.AddUser("otto", "otto-password", false, []string{"Day"}); err != nil {
		t.Fatal(err)
	}
	away := signedInDevice(t, s, "otto", "otto-phone", "Otto")
	s.hub.Remove(away)
	waitFor(t, "the device to leave", 5*time.Second, func() bool { return s.hub.ByUID("otto-phone") == nil })
	runCalls(t, s, day, []apiCall{
		{"POST", "/api/chat", `{"message":" "}`, 400, "message is required"},
		{"POST", "/api/chat", `{"message":"hi","to":"nobody"}`, 404, "no contact called nobody"},
		{"POST", "/api/chat", `{"message":"to all","to":"All Chat Rooms"}`, 200, "All Chat Rooms"},
		{"POST", "/api/chat", `{"message":"by id","to":"dana-phone"}`, 200, "dana-phone"},
		{"POST", "/api/chat", `{"message":"by name","to":"Dana"}`, 200, "dana-phone"},
		{"POST", "/api/chat", `{"message":"later","to":"Otto"}`, 200, "otto-phone"},
		{"GET", "/api/cot/latest?type=b-t-f", "", 200, ""},
	})
	view := viewOf(NewMessage(cot.Chat("x", "Dana", "Ops", "Ops", "hello", nil), nil, nil), false)
	if view.Callsign != "Dana" || view.To != "Ops" || view.Chat != "hello" || view.Source != "server" {
		t.Errorf("a chat message shows as %+v", view)
	}
}

func TestOnlyPeopleWhoSeeAnEventCanClearIt(t *testing.T) {
	s := newTestServer(t, nil)
	admin := adminHeaders(t, s)
	day, night := addMember(t, s, "dana", "Day"), addMember(t, s, "nils", "Night")
	alert := func(uid string) string {
		e := cot.New(uid, "b-a-o-tbl", "m-g", time.Minute)
		e.Detail.AddNew("contact", "callsign", "Dana")
		e.Detail.AddNew("emergency", "type", "911 Alert").Text = "Dana"
		return e.String()
	}
	cancel := cot.New("dana-911", "b-a-o-can", "m-g", time.Minute)
	cancel.Detail.AddNew("emergency", "cancel", "true").Text = "Dana"
	runCalls(t, s, day, []apiCall{
		{"POST", "/api/cot", saXML("dana-1", "Dana", 40, -105), 200, ""},
		{"POST", "/api/cot", alert("dana-911"), 200, ""},
		{"POST", "/api/cot", alert("dana-912"), 200, ""},
	})
	runCalls(t, s, night, []apiCall{
		{"DELETE", "/api/cot/dana-1", "", 200, ""},
		{"DELETE", "/api/cot/dana-912", "", 200, ""},
		{"POST", "/api/cot", cancel.String(), 200, ""},
	})
	runCalls(t, s, day, []apiCall{
		{"GET", "/api/cot/latest", "", 200, "dana-1"},
		{"GET", "/api/emergencies", "", 200, "dana-911"},
		{"GET", "/api/emergencies", "", 200, "dana-912"},
		{"POST", "/api/cot", cancel.String(), 200, ""},
		{"DELETE", "/api/cot/dana-1", "", 200, ""},
	})
	runCalls(t, s, admin, []apiCall{
		{"GET", "/api/cot/latest?uid=dana-1", "", 200, "[]"},
		{"DELETE", "/api/cot/dana-912", "", 200, ""},
		{"GET", "/api/emergencies", "", 200, "[]"},
	})
}

func TestLiveEventsAndLogsOverWebSocket(t *testing.T) {
	s := newTestServer(t, nil)
	admin := adminHeaders(t, s)
	day, night := addMember(t, s, "dana", "Day"), addMember(t, s, "nils", "Night")
	short, full, xml := dialSocket(t, s, "/api/stream", day), dialSocket(t, s, "/api/stream?format=full", day), dialSocket(t, s, "/api/stream?format=xml", day)
	other := dialSocket(t, s, "/api/stream", night)
	logs := dialSocket(t, s, "/api/logs/stream", admin)
	time.Sleep(100 * time.Millisecond)
	runCalls(t, s, day, []apiCall{{"POST", "/api/cot", saXML("dana-1", "Dana", 40, -105), 200, ""}})
	runCalls(t, s, night, []apiCall{{"POST", "/api/cot", saXML("nils-1", "Nils", 40, -105), 200, ""}})
	readUntil(t, short, `"uid":"dana-1"`)
	readUntil(t, full, `"xml":"`)
	readUntil(t, xml, `uid="dana-1"`)
	other.SetReadDeadline(time.Now().Add(5 * time.Second))
	if _, first, err := other.ReadMessage(); err != nil || !strings.Contains(string(first), "nils-1") {
		t.Errorf("the other group's stream started with %s %v", first, err)
	}
	s.log.Info("a line for the log stream")
	readUntil(t, logs, "a line for the log stream")
	runCalls(t, s, admin, []apiCall{
		{"GET", "/api/logs?n=5", "", 200, "a line for the log stream"},
		{"GET", "/api/logs", "", 200, "a line for the log stream"},
		{"GET", "/api/stream", "", 426, ""},
		{"GET", "/api/logs/stream", "", 426, ""},
	})
	short.CloseNow()
	s.Stop()
	xml.SetReadDeadline(time.Now().Add(5 * time.Second))
	for {
		if _, _, err := xml.ReadMessage(); err != nil {
			if isTimeout(err) {
				t.Error("the stream stayed open after the server stopped")
			}
			break
		}
	}
}
