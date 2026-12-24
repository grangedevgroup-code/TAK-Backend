package server

import (
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/media"
)

func TestStreamsStayInTheirPublishersGroup(t *testing.T) {
	port := freePort(t)
	s := newTestServer(t, func(c *Config) {
		c.Video = VideoServerConfig{Enabled: true, RTSPPort: port, RecordMinutes: 1}
	})
	blue, mate, red := addMember(t, s, "blue", "Blue"), addMember(t, s, "mate", "Blue"), addMember(t, s, "red", "Red")
	const off = `[{"name":"Blue","direction":"IN","active":false},{"name":"Blue","direction":"OUT","active":false}]`
	runCalls(t, s, blue, []apiCall{{"PUT", "/Marti/api/groups/active?clientUid=B-1", off, 200, ""}})
	addMember(t, s, "reader", "Blue")
	if _, err := s.dir.UpdateUser("reader", func(u *User) error { u.In = nil; return nil }); err != nil {
		t.Fatal(err)
	}
	for _, publisher := range []string{"blue", "reader"} {
		path := publisher + "/cam"
		camera := publishTestVideo(t, "rtsp://"+publisher+":"+publisher+"-password@127.0.0.1:"+strconv.Itoa(port)+"/"+path)
		defer camera.Close()
		waitFor(t, "the stream to be listed", 5*time.Second, func() bool {
			_, ok := s.videos.Get(streamFeedUID(path))
			return ok
		})
		for name, viewer := range map[string]struct {
			headers map[string]string
			sees    bool
		}{"mate": {mate, true}, "red": {red, false}} {
			for _, page := range []string{"/api/video/streams", "/Marti/vcm"} {
				_, body := doReq(t, http.DefaultClient, http.MethodGet, plainURL(s, page), nil, viewer.headers)
				if got := strings.Contains(string(body), path); got != viewer.sees {
					t.Errorf("%s sees the stream of %s on %s: %v, want %v", name, publisher, page, got, viewer.sees)
				}
			}
		}
	}
}

func TestAStreamIsHiddenUntilItsGroupsAreKnown(t *testing.T) {
	s := newTestServer(t, nil)
	addMember(t, s, "blue", "Blue")
	member, err := s.dir.Identity("blue", "basic")
	if err != nil {
		t.Fatal(err)
	}
	stream := &media.Stream{Name: "new/cam"}
	if s.streamVisible(member, stream) || !s.streamVisible(&Identity{Name: "chief", Admin: true}, stream) {
		t.Error("only administrators may see a stream whose groups are not known yet")
	}
}
