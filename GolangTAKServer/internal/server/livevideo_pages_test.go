package server

import (
	"context"
	"crypto/tls"
	"net"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/media"
)

const cameraPassword = "hunter-two"

func busyPort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	return ln.Addr().(*net.TCPAddr).Port
}

func TestLiveVideoFilesAndSources(t *testing.T) {
	rtsp, rtsps, rtmp := freePort(t), freePort(t), freePort(t)
	s := newTestServer(t, func(c *Config) {
		c.Video = VideoServerConfig{
			Enabled: true, RTSPPort: rtsp, RTSPSPort: rtsps, RTMPPort: rtmp,
			Sources: []VideoSource{
				{Name: "gate", URL: "rtsp://cam:" + cameraPassword + "@127.0.0.1:" + strconv.Itoa(freePort(t)) + "/main", Enabled: true},
				{Name: "drone", URL: "udp://127.0.0.1:0", Enabled: true},
				{Name: "../bad path", URL: "rtsp://127.0.0.1/x", Enabled: true},
				{Name: "loop", Path: "relay/loop", URL: "rtsp://pilot:pilot-password@127.0.0.1:" + strconv.Itoa(rtsp) + "/live/uas1", Enabled: true},
				{Name: "closed", URL: "rtsp://127.0.0.1/y", Groups: []string{"Secret"}},
			},
		}
	})
	admin := adminHeaders(t, s)
	pilot := addMember(t, s, "pilot", "Air")
	address := "rtsps://pilot:pilot-password@127.0.0.1:" + strconv.Itoa(rtsps) + "/live/uas1"
	secure, err := media.Dial(context.Background(), address, &tls.Config{RootCAs: s.pki.ClientPool(), ServerName: "127.0.0.1"})
	if err != nil {
		t.Fatalf("the secure port: %v", err)
	}
	secure.Close()
	pub := publishTestVideo(t, "rtsp://pilot:pilot-password@127.0.0.1:"+strconv.Itoa(rtsp)+"/live/uas1")
	defer pub.Close()

	page := func(headers map[string]string, path string) (int, string) {
		st, body := doReq(t, http.DefaultClient, "GET", plainURL(s, path), nil, headers)
		return st, string(body)
	}
	const streams = "/api/video/streams"
	waitFor(t, "the camera error", 10*time.Second, func() bool {
		_, body := page(admin, streams)
		return strings.Contains(body, `"error":"`) && strings.Contains(body, "refused")
	})
	waitFor(t, "the relayed source", 20*time.Second, func() bool {
		_, body := page(admin, streams)
		return strings.Contains(body, `"path":"relay/loop"`) && strings.Contains(body, `"live":true`)
	})
	_, all := page(admin, streams)
	if strings.Contains(all, cameraPassword) || !strings.Contains(all, `"closed"`) {
		t.Errorf("the admin sees %s", all)
	}
	if _, some := page(pilot, streams); strings.Contains(some, `"closed"`) {
		t.Errorf("a source of another group is listed in %s", some)
	}

	const live = "/api/video/live/live/uas1/"
	playlist := ""
	waitFor(t, "a playlist", 20*time.Second, func() bool {
		st, body := page(pilot, live+"index.m3u8")
		playlist = body
		return st == http.StatusOK && strings.Contains(body, ".m4s")
	})
	segment := ""
	for _, line := range strings.Split(playlist, "\n") {
		if strings.HasSuffix(line, ".m4s") {
			segment = strings.TrimSpace(line)
		}
	}
	for _, c := range []struct {
		path string
		want int
		part string
	}{
		{live + "init.mp4", 200, "ftyp"},
		{live + segment, 200, "moof"},
		{live + "seg99999.m4s", 404, "expired"},
		{live + "segx.m4s", 404, "expired"},
		{live + "other.txt", 404, "not found"},
		{"/api/video/live/nothing", 404, "not found"},
		{"/api/video/live/live/none/init.mp4", 404, "no live stream"},
	} {
		if st, body := page(pilot, c.path); st != c.want || !strings.Contains(body, c.part) {
			t.Errorf("%s gave %d %.200q", c.path, st, body)
		}
	}
	stop := func(path string, headers map[string]string) int {
		st, _ := doReq(t, http.DefaultClient, "DELETE", plainURL(s, "/api/video/streams/"+path), nil, headers)
		return st
	}
	if st := stop("live/uas1", pilot); st != http.StatusForbidden {
		t.Errorf("a member stopping a stream got %d", st)
	}
	if st := stop("live/none", admin); st != http.StatusNotFound {
		t.Errorf("stopping no stream gave %d", st)
	}
	if st := stop("live/uas1", admin); st != http.StatusNoContent {
		t.Errorf("stopping the stream gave %d", st)
	}
	if _, ok := s.live.reg.Get("live/uas1"); ok {
		t.Error("the stream is still live")
	}
}

func TestVideoServerSurvivesBusyPorts(t *testing.T) {
	udp, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer udp.Close()
	some := newTestServer(t, func(c *Config) {
		c.Video = VideoServerConfig{Enabled: true, RTSPPort: freePort(t), RTSPSPort: busyPort(t), RTMPPort: busyPort(t), RTPPort: udp.LocalAddr().(*net.UDPAddr).Port}
	})
	if some.live == nil {
		t.Error("a busy secure port stopped the whole video server")
	}
	none := newTestServer(t, func(c *Config) { c.Video = VideoServerConfig{Enabled: true, RTSPPort: busyPort(t)} })
	if none.live != nil {
		t.Error("the video server says it runs without its port")
	}
	admin := adminHeaders(t, none)
	runCalls(t, none, admin, []apiCall{
		{"GET", "/api/video/streams", "", 200, `"enabled":false`},
		{"GET", "/api/video/live/live/uas1/init.mp4", "", 404, "off"},
		{"DELETE", "/api/video/streams/live/uas1", "", 404, "off"},
	})
}

func TestVideoAddressesFollowTheRequestWhenNoneIsSet(t *testing.T) {
	s := newTestServer(t, func(c *Config) { c.Address = ""; c.Video = VideoServerConfig{Enabled: true, RTSPPort: freePort(t)} })
	r, _ := http.NewRequest("GET", "/", nil)
	r.Host = "tak.example.org:8443"
	if got := s.rtspURL(r, "live/NAME"); !strings.HasPrefix(got, "rtsp://tak.example.org:") {
		t.Errorf("the address is %s", got)
	}
}
