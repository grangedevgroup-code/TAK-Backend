package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/update"
)

func TestUpdatesAreCheckedAndRefusedSafely(t *testing.T) {
	answer := `[{"tag_name":"golangtakserver-v9.0.0","html_url":"https://example.org/9","published_at":"2026-01-02T03:04:05Z","assets":[]}]`
	releases := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(answer)) }))
	defer releases.Close()
	t.Setenv("GOLANGTAKSERVER_UPDATE_API", releases.URL)
	s := newTestServer(t, nil)
	admin := adminHeaders(t, s)
	runCalls(t, s, admin, []apiCall{
		{"GET", "/api/update", "", 200, "development build"},
		{"POST", "/api/update/install", "", 409, "development build"},
	})
	if err := s.updateJob(); err != nil {
		t.Errorf("a development build: %v", err)
	}
	if update.InContainer() {
		t.Skip("a container never updates itself")
	}
	s.Version = "1.0.0"
	setUpdates := func(auto bool, hour int) {
		t.Helper()
		if _, err := s.UpdateConfig(func(c *Config) error { c.Updates = UpdatesConfig{Auto: auto, Hour: hour}; return nil }); err != nil {
			t.Fatal(err)
		}
	}
	runCalls(t, s, admin, []apiCall{
		{"POST", "/api/update/check", "", 200, `"available":true`},
		{"GET", "/api/update", "", 200, `"published":"2026-01-02T03:04:05Z"`},
		{"POST", "/api/update/install", "", 409, "no build for this system"},
		{"GET", "/api/update", "", 200, "no build for this system"},
	})
	now := time.Now().Hour()
	const hoursPerDay, halfDay = 24, 12
	setUpdates(true, (now+halfDay)%hoursPerDay)
	if err := s.updateJob(); err != nil {
		t.Errorf("outside the chosen hour: %v", err)
	}
	setUpdates(true, time.Now().Hour())
	if err := s.updateJob(); err == nil || !strings.Contains(err.Error(), "no build") {
		t.Errorf("in the chosen hour: %v", err)
	}
	s.upd.busy = true
	runCalls(t, s, admin, []apiCall{{"POST", "/api/update/install", "", 409, "already being installed"}})
	s.upd.busy = false
	answer = `[{"tag_name":"golangtakserver-v0.9.0"}]`
	runCalls(t, s, admin, []apiCall{{"POST", "/api/update/install", "", 409, "already up to date"}})
	answer = `broken`
	runCalls(t, s, admin, []apiCall{
		{"POST", "/api/update/install", "", 409, "reading the release list"},
		{"POST", "/api/update/check", "", 200, "reading the release list"},
	})
	if s.updateJob() == nil {
		t.Error("the job hid a failed check")
	}
	select {
	case <-s.UpdateExit():
		t.Error("the server asked for a restart although nothing was installed")
	default:
	}
}

func TestVideoAddressesSurviveARoundTrip(t *testing.T) {
	for given, want := range map[string]string{
		"rtsp://cam.example/live":                 "rtsp://cam.example/live",
		"rtsp://cam.example:554/live":             "rtsp://cam.example/live",
		"rtsp://viewer:pass@cam.example:8554/a?b": "rtsp://viewer:pass@cam.example:8554/a?b",
		"rtsp://[2001:db8::1]:8554/a":             "rtsp://[2001:db8::1]:8554/a",
		"rtsp://viewer:pass@[2001:db8::1]:8554/a": "rtsp://viewer:pass@[2001:db8::1]:8554/a",
		"https://cam.example/a%20b/c.m3u8?x=1&y":  "https://cam.example/a%20b/c.m3u8?x=1&y",
		"cam.example":                             "rtsp://cam.example",
		"":                                        "",
	} {
		if got := feedFromURL(given).URL(); got != want {
			t.Errorf("%q became %q, want %q", given, got, want)
		}
	}
	if got := (VideoFeed{Address: "srt://cam:1", Path: "x"}).URL(); got != "srt://cam:1" {
		t.Errorf("a full address became %q", got)
	}
	if got := (VideoFeed{Address: "cam", Path: "live", Port: 8554}).URL(); got != "rtsp://cam:8554/live" {
		t.Errorf("a path without a slash became %q", got)
	}
}

func TestVideoConnectionPages(t *testing.T) {
	s := newTestServer(t, nil)
	red, blue := addMember(t, s, "red", "Red"), addMember(t, s, "blue", "Blue")
	const xmlPath, path = "/Marti/vcm", "/Marti/api/video"
	runCalls(t, s, red, []apiCall{
		{"POST", xmlPath, `<videoConnections`, 400, "invalid XML"},
		{"POST", xmlPath, `<videoConnections><feed><uid>V-1</uid><alias>Gate</alias><address>192.0.2.1</address><port>8554</port><path>/gate</path></feed><feed><alias>empty</alias></feed></videoConnections>`, 200, ""},
		{"POST", xmlPath, `<feed><alias>Gate</alias><address>192.0.2.2</address></feed>`, 200, ""},
		{"GET", xmlPath, "", 200, "<address>192.0.2.2</address>"},
		{"POST", path, `{`, 400, "invalid JSON"},
		{"POST", path, `{"videoConnections":[{"uuid":"C-1","alias":"Tower","feeds":[{"alias":"North","url":"rtsp://192.0.2.3/n"},{"alias":"South","url":"rtsp://192.0.2.3/s"}]}]}`, 200, ""},
		{"GET", path, "", 200, "rtsp://192.0.2.3/n"},
		{"GET", path, "", 200, "rtsp://192.0.2.3/s"},
		{"GET", path + "/V-1", "", 200, `"alias":"Gate"`},
		{"GET", path + "/none", "", 404, "video not found"},
		{"DELETE", path + "/none", "", 404, "video not found"},
	})
	if n := len(s.videos.All()); n != 3 {
		t.Errorf("%d feeds are stored, want 3", n)
	}
	runCalls(t, s, blue, []apiCall{
		{"GET", path + "/V-1", "", 404, "video not found"},
		{"GET", path, "", 200, `"videoConnections":[]`},
		{"DELETE", path + "/V-1", "", 403, "only the creator"},
		{"POST", xmlPath, `<feed><uid>V-1</uid><address>192.0.2.9</address></feed>`, 403, "only the creator"},
	})
	if s.videoVisible(nil, VideoFeed{}) {
		t.Error("a request without an identity sees a feed")
	}
	breakStorage(t, s)
	runCalls(t, s, red, []apiCall{
		{"POST", xmlPath, `<feed><address>192.0.2.9</address></feed>`, 500, ""},
		{"DELETE", path + "/V-1", "", 500, ""},
	})
}
