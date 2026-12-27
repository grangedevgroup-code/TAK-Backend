package server

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/media"
	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/pki"
)

const roofCamera = "live/roof"

// videoServer runs a server with a camera of the Blue group's pilot on it.
func videoServer(t *testing.T) *Server {
	t.Helper()
	port := freePort(t)
	s := newTestServer(t, func(c *Config) { c.Video = VideoServerConfig{Enabled: true, RTSPPort: port} })
	addMember(t, s, "pilot", "Blue")
	camera := publishTestVideo(t, streamAddress(s, "pilot:pilot-password@", roofCamera))
	t.Cleanup(func() { camera.Close() })
	waitFor(t, "the camera", 5*time.Second, func() bool {
		_, ok := s.videos.Get(streamFeedUID(roofCamera))
		return ok
	})
	return s
}

func streamAddress(s *Server, signIn, path string) string {
	return "rtsp://" + signIn + "127.0.0.1:" + strconv.Itoa(s.Config().Video.RTSPPort) + "/" + path
}

func canWatch(address string) bool {
	c, err := media.Dial(context.Background(), address, nil)
	if err != nil {
		return false
	}
	defer c.Close()
	_, err = c.Describe()
	return err == nil
}

// play watches a stream and returns a channel that closes when the server ends it.
func play(t *testing.T, address string) <-chan struct{} {
	t.Helper()
	c, err := media.Dial(context.Background(), address, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	desc, err := c.Describe()
	if err != nil {
		t.Fatalf("%s: %v", address, err)
	}
	if err := c.SetupPlay(desc); err != nil {
		t.Fatalf("%s: %v", address, err)
	}
	playing, ended := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(ended)
		var once sync.Once
		c.ReadPackets(20*time.Second, func(media.Packet) { once.Do(func() { close(playing) }) })
	}()
	select {
	case <-playing:
	case <-time.After(5 * time.Second):
		t.Fatalf("%s did not play", address)
	}
	return ended
}

func endsWithin(ended <-chan struct{}, wait time.Duration) bool {
	select {
	case <-ended:
		return true
	case <-time.After(wait):
		return false
	}
}

// listedVideo returns the address of the roof camera in the list that ATAK loads.
func listedVideo(t *testing.T, s *Server, who map[string]string) string {
	t.Helper()
	status, body := doReq(t, http.DefaultClient, "GET", plainURL(s, "/Marti/api/video"), nil, who)
	var list struct {
		VideoConnections []struct {
			UUID  string `json:"uuid"`
			Feeds []struct {
				URL string `json:"url"`
			} `json:"feeds"`
		} `json:"videoConnections"`
	}
	if err := json.Unmarshal(body, &list); status != http.StatusOK || err != nil {
		t.Fatalf("video list: %d %s", status, body)
	}
	for _, v := range list.VideoConnections {
		if v.UUID == streamFeedUID(roofCamera) {
			return v.Feeds[0].URL
		}
	}
	return ""
}

func TestListedVideoPlaysWithoutAskingForASignIn(t *testing.T) {
	s := videoServer(t)
	ann, rita := addMember(t, s, "ann", "Blue"), addMember(t, s, "rita", "Red")
	address := listedVideo(t, s, ann)
	play(t, address)
	if other := listedVideo(t, s, rita); other != "" {
		t.Errorf("another group is given %s", other)
	}
	if canWatch(streamAddress(s, "", roofCamera)) {
		t.Error("the stream plays without a sign-in")
	}

	status, body := doReq(t, http.DefaultClient, "GET", plainURL(s, "/Marti/vcm"), nil, ann)
	var old struct {
		Feeds []struct {
			Address string `xml:"address"`
			Port    string `xml:"port"`
			Path    string `xml:"path"`
		} `xml:"feed"`
	}
	if err := xml.Unmarshal(body, &old); status != http.StatusOK || err != nil || len(old.Feeds) != 1 {
		t.Fatalf("old video list: %d %v %s", status, err, body)
	}
	if feed := old.Feeds[0]; !canWatch("rtsp://" + feed.Address + ":" + feed.Port + feed.Path) {
		t.Errorf("the old video list does not play: %+v", feed)
	}

	secret, _, err := s.dir.CreateToken("ann", "api", "test", time.Hour, 0)
	if err != nil {
		t.Fatal(err)
	}
	if got := listedVideo(t, s, map[string]string{"Authorization": "Bearer " + secret}); strings.Contains(got, videoPassLogin) {
		t.Errorf("an API token, which can be deleted, was given the pass %s", got)
	}
}

func TestAVideoPassOpensOnlyWhatItWasMadeFor(t *testing.T) {
	s := videoServer(t)
	ann := addMember(t, s, "ann", "Blue")
	address, err := url.Parse(listedVideo(t, s, ann))
	if err != nil {
		t.Fatal(err)
	}
	pass, _ := address.User.Password()
	if !canWatch(streamAddress(s, videoPassLogin+":"+pass+"@", roofCamera)) {
		t.Fatal("the pass does not work")
	}
	if len(address.User.String()) > maxVideoSignInChars {
		t.Errorf("players cut off a sign-in of %d characters", len(address.User.String()))
	}
	other := publishTestVideo(t, streamAddress(s, "pilot:pilot-password@", "live/other"))
	defer other.Close()
	waitFor(t, "the other camera", 5*time.Second, func() bool {
		_, ok := s.videos.Get(streamFeedUID("live/other"))
		return ok
	})
	holder := &passHolder{kind: videoPassUser, who: []byte("ann")}
	forged := []byte(pass)
	forged[0] ^= 1
	for name, address := range map[string]string{
		"for another stream":  streamAddress(s, videoPassLogin+":"+pass+"@", "live/other"),
		"that was changed":    streamAddress(s, videoPassLogin+":"+string(forged)+"@", roofCamera),
		"that is over":        streamAddress(s, videoPassLogin+":"+s.signVideoPass(holder, roofCamera, time.Now().Add(-time.Second))+"@", roofCamera),
		"of nobody":           streamAddress(s, videoPassLogin+":"+s.signVideoPass(&passHolder{videoPassUser, []byte("nobody")}, roofCamera, time.Now().Add(time.Hour))+"@", roofCamera),
		"that is no pass":     streamAddress(s, videoPassLogin+":AAAA@", roofCamera),
		"of an unknown owner": streamAddress(s, videoPassLogin+":"+s.signVideoPass(&passHolder{videoPassCertificate, []byte{9}}, roofCamera, time.Now().Add(time.Hour))+"@", roofCamera),
	} {
		if canWatch(address) {
			t.Errorf("a pass %s opens the stream", name)
		}
	}
	sender, err := media.Dial(context.Background(), streamAddress(s, videoPassLogin+":"+s.signVideoPass(holder, "live/new", time.Now().Add(time.Hour))+"@", "live/new"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer sender.Close()
	desc, err := media.ParseSDP(videoSDP())
	if err != nil {
		t.Fatal(err)
	}
	if sender.Announce(desc) == nil {
		t.Error("a pass to watch can be used to send")
	}
	if tooLong := (&passHolder{kind: videoPassUser, who: []byte(strings.Repeat("a", 100))}); s.signVideoPass(tooLong, roofCamera, time.Now().Add(time.Hour)) != "" {
		t.Error("a pass was made that players cut off")
	}
	if err := s.dir.SetPassword("ann", "another-password"); err != nil {
		t.Fatal(err)
	}
	if canWatch(address.String()) {
		t.Error("the pass outlived the password")
	}
}

func TestAnAccountNamedLikeThePassesKeepsItsPassword(t *testing.T) {
	s := videoServer(t)
	addMember(t, s, videoPassLogin, "Blue")
	if !canWatch(streamAddress(s, videoPassLogin+":"+videoPassLogin+"-password@", roofCamera)) {
		t.Error("the account cannot sign in with its password")
	}
}

func TestOpenVideoEndsWithTheAccessToIt(t *testing.T) {
	s := videoServer(t)
	certificate := func(name string) (string, *Identity) {
		_, cert, err := s.pki.NewClientP12(name, time.Hour, false)
		if err != nil {
			t.Fatal(err)
		}
		if err := s.dir.RecordCert(name, CertRecord{Serial: pki.SerialHex(cert), Created: time.Now()}); err != nil {
			t.Fatal(err)
		}
		id, err := s.dir.Identity(name, KindTLS)
		if err != nil {
			t.Fatal(err)
		}
		id.Cert = cert
		return pki.SerialHex(cert), id
	}
	feed, _ := s.videos.Get(streamFeedUID(roofCamera))
	viewers := map[string]<-chan struct{}{}
	serials := map[string]string{}
	for _, name := range []string{"stays", "disabled", "deleted", "moved", "new-password", "revoked"} {
		addMember(t, s, name, "Blue")
		viewers[name+" with a password"] = play(t, streamAddress(s, name+":"+name+"-password@", roofCamera))
		serial, id := certificate(name)
		serials[name] = serial
		viewers[name+" with a certificate's pass"] = play(t, s.watchableFeed(s.videoPassHolder(id), feed).URL())
	}
	changes := map[string]error{
		"disable": func() error {
			_, err := s.dir.UpdateUser("disabled", func(u *User) error { u.Disabled = true; return nil })
			return err
		}(),
		"delete":   func() error { _, err := s.dir.DeleteUser("deleted"); return err }(),
		"move":     s.dir.SetGroups("moved", []string{"Red"}, []string{"Red"}),
		"password": s.dir.SetPassword("new-password", "another-password"),
		"revoke":   s.dir.RevokeCert(serials["revoked"]),
	}
	for change, err := range changes {
		if err != nil {
			t.Fatalf("%s: %v", change, err)
		}
	}
	goesOn := map[string]bool{
		"stays with a password": true, "stays with a certificate's pass": true,
		"new-password with a certificate's pass": true, "revoked with a password": true,
	}
	for viewer, ended := range viewers {
		if !goesOn[viewer] && !endsWithin(ended, 5*time.Second) {
			t.Errorf("%s went on watching", viewer)
		}
	}
	for viewer := range goesOn {
		if endsWithin(viewers[viewer], 50*time.Millisecond) {
			t.Errorf("%s was cut off", viewer)
		}
	}
}

func TestAStreamFollowsItsSendersGroups(t *testing.T) {
	s := videoServer(t)
	addMember(t, s, "ann", "Blue")
	rita := addMember(t, s, "rita", "Red")
	viewer := play(t, streamAddress(s, "ann:ann-password@", roofCamera))
	if err := s.dir.SetGroups("pilot", []string{"Red"}, []string{"Red"}); err != nil {
		t.Fatal(err)
	}
	if !endsWithin(viewer, 5*time.Second) {
		t.Error("the group the sender left goes on watching")
	}
	if !canWatch(listedVideo(t, s, rita)) {
		t.Error("the sender's new group cannot watch")
	}
	st, _ := s.live.reg.Get(roofCamera)
	if _, err := s.dir.UpdateUser("pilot", func(u *User) error { u.Disabled = true; return nil }); err != nil {
		t.Fatal(err)
	}
	if !endsWithin(st.Done(), 5*time.Second) {
		t.Error("a disabled account goes on sending")
	}
}

func TestVideoOnTheWebPageEndsWithTheAccessToIt(t *testing.T) {
	s := videoServer(t)
	addMember(t, s, "ann", "Blue")
	req, err := http.NewRequest("GET", plainURL(s, "/api/video/live/"+roofCamera+"/live.mp4"), nil)
	if err != nil {
		t.Fatal(err)
	}
	req.SetBasicAuth("ann", "ann-password")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if _, err := io.ReadFull(resp.Body, make([]byte, 2048)); resp.StatusCode != http.StatusOK || err != nil {
		t.Fatalf("the video did not start: %d %v", resp.StatusCode, err)
	}
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		io.Copy(io.Discard, resp.Body)
	}()
	if endsWithin(ended, viewerCheckEvery+500*time.Millisecond) {
		t.Fatal("the video ended by itself")
	}
	if err := s.dir.SetGroups("ann", []string{"Red"}, []string{"Red"}); err != nil {
		t.Fatal(err)
	}
	if !endsWithin(ended, viewerCheckEvery+3*time.Second) {
		t.Error("the video goes on for somebody who left the group")
	}
}

func TestASharedVideoPlaysForThoseWhoGetIt(t *testing.T) {
	s := videoServer(t)
	ann, chief := addMember(t, s, "ann", "Blue"), adminHeaders(t, s)
	addMember(t, s, "bob", "Blue")
	bob := signedInDevice(t, s, "bob", "B", "Bravo")
	received(bob)
	sharedAddress := func(who map[string]string, uid string) string {
		t.Helper()
		if status, body := doReq(t, http.DefaultClient, "POST", plainURL(s, "/api/video/"+uid+"/share"), strings.NewReader("{}"), who); status != http.StatusOK {
			t.Fatalf("share: %d %s", status, body)
		}
		for _, e := range received(bob) {
			if e.Type == "b-i-v" {
				return e.D("__video").Attr("url")
			}
		}
		t.Fatal("the video was not shared")
		return ""
	}
	if address := sharedAddress(ann, streamFeedUID(roofCamera)); !canWatch(address) {
		t.Errorf("the shared address does not play: %s", address)
	}

	secret := publishTestVideo(t, func() string {
		addMember(t, s, "spy", "Red")
		return streamAddress(s, "spy:spy-password@", "live/secret")
	}())
	defer secret.Close()
	waitFor(t, "the secret camera", 5*time.Second, func() bool {
		_, ok := s.videos.Get(streamFeedUID("live/secret"))
		return ok
	})
	lure := feedFromURL(streamAddress(s, "", "live/secret"))
	lure.UID, lure.Alias, lure.Groups, lure.Creator = "lure", "Traffic", []string{"Blue"}, "ann"
	if err := s.videos.Put(lure); err != nil {
		t.Fatal(err)
	}
	if address := sharedAddress(chief, "lure"); canWatch(address) {
		t.Error("an administrator's share opened a stream of another group")
	}
}

func TestASavedVideoKeepsNobodysPass(t *testing.T) {
	s := videoServer(t)
	ann := addMember(t, s, "ann", "Blue")
	body, err := json.Marshal(map[string]string{"alias": "Copy", "url": listedVideo(t, s, ann)})
	if err != nil {
		t.Fatal(err)
	}
	if status, answer := doReq(t, http.DefaultClient, "POST", plainURL(s, "/api/video"), strings.NewReader(string(body)), ann); status != http.StatusOK {
		t.Fatalf("save: %d %s", status, answer)
	}
	for _, f := range s.videos.All() {
		if strings.Contains(f.Address, videoPassLogin) {
			t.Errorf("%s was saved with a pass", f.Alias)
		}
	}
}
