package server

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// savedRecording puts a recording that ended at this time into the server's folder.
func savedRecording(t *testing.T, s *Server, path, file string, end time.Time, groups ...string) string {
	t.Helper()
	full := filepath.Join(s.recordingsDir(), filepath.FromSlash(path), file)
	if err := os.MkdirAll(filepath.Dir(full), 0o700); err != nil {
		t.Fatal(err)
	}
	details, err := json.Marshal(recordingMeta{Path: path, File: file, Start: end.Add(-time.Minute), End: end, Groups: groups})
	if err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string][]byte{full: []byte("video"), full + ".json": details} {
		if err := os.WriteFile(name, content, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return full
}

func TestRecordingsAreStartedAndStoppedByHand(t *testing.T) {
	rtsp := freePort(t)
	s := newTestServer(t, func(c *Config) {
		c.Video = VideoServerConfig{Enabled: true, RTSPPort: rtsp, RecordPaths: []string{" ", "/always/"}}
	})
	admin := adminHeaders(t, s)
	addMember(t, s, "pilot", "Air")
	for name, want := range map[string]bool{"always": true, "always/on": true, "alwaysnot": false, "live/uas1": false} {
		if s.shouldRecord(name) != want {
			t.Errorf("recording %s is not %v", name, want)
		}
	}
	pub := publishTestVideo(t, "rtsp://pilot:pilot-password@127.0.0.1:"+strconv.Itoa(rtsp)+"/live/uas1")
	defer pub.Close()
	waitFor(t, "the stream", 5*time.Second, func() bool { _, ok := s.live.reg.Get("live/uas1"); return ok })
	const control = "/api/video-record/live/uas1"
	runCalls(t, s, admin, []apiCall{
		{"POST", "/api/video-record/live/none", "", 404, "no live stream"},
		{"DELETE", control, "", 404, "not being recorded"},
		{"POST", control, "", 204, ""},
		{"POST", control, "", 409, "already being recorded"},
	})
	time.Sleep(1500 * time.Millisecond)
	runCalls(t, s, admin, []apiCall{{"DELETE", control, "", 204, ""}})
	waitFor(t, "the recording to be saved", 10*time.Second, func() bool { return len(s.recordings()) == 1 && !s.isRecording("live/uas1") })
	r := s.recordings()[0]
	if strings.Join(r.Groups, ",") != "Air" || r.Duration <= 0 || r.Size == 0 {
		t.Errorf("the recording is %+v", r)
	}
	if err := os.RemoveAll(s.recordingsDir()); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(s.recordingsDir(), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	runCalls(t, s, admin, []apiCall{{"POST", control, "", 204, ""}})
	waitFor(t, "the recorder to give up without its folder", 10*time.Second, func() bool { return !s.isRecording("live/uas1") })
}

func TestRecordingsAreKeptWithinTheirGroupAndTime(t *testing.T) {
	s := newTestServer(t, func(c *Config) { c.Video.RecordDays = 7 })
	admin, air, sea := adminHeaders(t, s), addMember(t, s, "pilot", "Air"), addMember(t, s, "diver", "Sea")
	now := time.Now().UTC()
	recent := savedRecording(t, s, "live/uas1", "new.mp4", now, "Air")
	savedRecording(t, s, "live/uas1", "newer.mp4", now.Add(time.Minute), "Air")
	old := savedRecording(t, s, "live/uas1", "old.mp4", now.AddDate(0, 0, -8), "Air")
	stuck := savedRecording(t, s, "live/uas1", "stuck.mp4", now.AddDate(0, 0, -9), "Air")
	broken := savedRecording(t, s, "live/uas1", "broken.mp4", now, "Air")
	if err := os.WriteFile(broken+".json", []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(stuck); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(stuck, "in-the-way"), 0o700); err != nil {
		t.Fatal(err)
	}
	const files = "/api/video/recordings"
	runCalls(t, s, air, []apiCall{
		{"GET", files, "", 200, `"file":"newer.mp4"`},
		{"GET", files + "/live/uas1/new.mp4", "", 200, "video"},
		{"GET", files + "/live/uas1/broken.mp4", "", 404, "not found"},
		{"GET", files + "/new.mp4", "", 404, "not found"},
		{"DELETE", files + "/live/uas1/new.mp4", "", 403, ""},
	})
	runCalls(t, s, sea, []apiCall{{"GET", files, "", 200, "[]"}, {"GET", files + "/live/uas1/new.mp4", "", 404, "not found"}})
	resp, err := http.NewRequest("GET", plainURL(s, files+"/live/uas1/new.mp4?download=1"), nil)
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range air {
		resp.Header.Set(k, v)
	}
	got, err := http.DefaultClient.Do(resp)
	if err != nil {
		t.Fatal(err)
	}
	got.Body.Close()
	if name := got.Header.Get("Content-Disposition"); !strings.Contains(name, "live-uas1-new.mp4") {
		t.Errorf("the download is named %s", name)
	}
	s.expireRecordings()
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Error("an old recording was kept")
	}
	for _, kept := range []string{recent, stuck + ".json"} {
		if _, err := os.Stat(kept); err != nil {
			t.Errorf("%s is gone", filepath.Base(kept))
		}
	}
	runCalls(t, s, admin, []apiCall{
		{"DELETE", files + "/live/uas1/stuck.mp4", "", 500, "error"},
		{"DELETE", files + "/live/uas1/new.mp4", "", 204, ""},
		{"GET", files + "/live/uas1/new.mp4", "", 404, "not found"},
		{"POST", "/api/video-record/live/uas1", "", 404, "off"},
	})
	if s.startRecording(nil) || s.stopRecording("live/uas1") || s.isRecording("live/uas1") {
		t.Error("something is recorded while the video server is off")
	}
}
