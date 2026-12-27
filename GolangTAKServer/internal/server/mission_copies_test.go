package server

import (
	"archive/zip"
	"bytes"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/cot"
)

func drawLine(s *Server, from *Client, uid, to string) {
	e := cot.New(uid, "u-d-f", "h-e", time.Hour)
	e.Point = cot.Point{Lat: 47, Lon: -122}
	e.Detail.AddNew("contact", "callsign", uid)
	if to != "" {
		e.Detail.AddNew("marti").AddNew("dest", "callsign", to)
	}
	s.hub.Publish(NewMessage(e, from, from.InMask()))
}

// packedItems returns the names of the objects in a mission's package.
func packedItems(t *testing.T, s *Server, who map[string]string, mission string) string {
	t.Helper()
	status, body := doReq(t, http.DefaultClient, "GET", plainURL(s, "/Marti/api/missions/"+mission+"/archive"), nil, who)
	if status != http.StatusOK {
		t.Fatalf("package: %d %s", status, body)
	}
	z, err := zip.NewReader(bytes.NewReader(body), int64(len(body)))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, f := range z.File {
		if !strings.HasSuffix(f.Name, ".cot") {
			continue
		}
		r, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		content, err := io.ReadAll(r)
		r.Close()
		if err != nil || !bytes.Contains(content, []byte(`lat="47.0"`)) {
			t.Errorf("%s has no place in it: %v %s", f.Name, err, content)
		}
		names = append(names, strings.TrimSuffix(strings.TrimPrefix(f.Name, "cot/"), ".cot"))
	}
	return strings.Join(names, " ")
}

func TestAMissionKeepsObjectsKnownOnlyFromHistory(t *testing.T) {
	dir := t.TempDir()
	s := newTestServerIn(t, dir, nil)
	ann := addMember(t, s, "ann", "Blue")
	addMember(t, s, "bob", "Blue")
	addMember(t, s, "rita", "Red")
	bob, rita := signedInDevice(t, s, "bob", "B", "Bravo"), signedInDevice(t, s, "rita", "R", "Romeo")
	drawLine(s, bob, "first-line", "")
	drawLine(s, bob, "second-line", "")
	drawLine(s, rita, "red-line", "")
	drawLine(s, bob, "private-line", "Bravo")
	s.Stop()

	s = newTestServerIn(t, dir, nil)
	const mission = "/Marti/api/missions/patrol"
	runCalls(t, s, ann, []apiCall{
		{"PUT", mission + "?tool=public&group=Blue", "", 201, ""},
		{"PUT", mission + "/contents", `{"uids":["first-line","second-line","red-line","private-line","never-seen"]}`, 200, "first-line"},
	})
	if got := packedItems(t, s, ann, "patrol"); got != "first-line second-line" {
		t.Errorf("the package holds %q", got)
	}
}

func TestAMissionNeverSharesAnObjectMeantForOnePerson(t *testing.T) {
	s := newTestServer(t, nil)
	addMember(t, s, "ann", "Blue")
	bobSignIn, carol := addMember(t, s, "bob", "Blue"), addMember(t, s, "carol", "Blue")
	ann := signedInDevice(t, s, "ann", "A", "Alpha")
	signedInDevice(t, s, "bob", "B", "Bravo")
	drawLine(s, ann, "for-bob", "Bravo")
	const mission = "/Marti/api/missions/patrol"
	runCalls(t, s, bobSignIn, []apiCall{
		{"PUT", mission + "?tool=public&group=Blue", "", 201, ""},
		{"PUT", mission + "/contents", `{"uids":["for-bob"]}`, 200, "for-bob"},
	})
	if got := packedItems(t, s, carol, "patrol"); got != "" {
		t.Errorf("the package holds %q, which was sent to Bravo only", got)
	}
	if _, body := doReq(t, http.DefaultClient, "GET", plainURL(s, mission+"/cot"), nil, carol); strings.Contains(string(body), "for-bob") {
		t.Errorf("the mission's objects hold what was sent to Bravo only: %s", body)
	}
}

func TestOfferedFilesAreLinkedWhereACertificateSignsIn(t *testing.T) {
	s := newTestServer(t, func(c *Config) { c.Address = "tak.example.org"; c.ExtraNames = []string{"tak.example.net"} })
	https := s.Config().Ports.HTTPS
	for used, want := range map[string]string{
		"tak.example.net:8080": "tak.example.net",
		"127.0.0.1:8080":       "tak.example.org",
		"[::1]:8080":           "tak.example.org",
		"localhost":            "tak.example.org",
		"evil.example.com":     "tak.example.org",
		"":                     "tak.example.org",
	} {
		link, err := url.Parse(s.offeredFileURL(&http.Request{Host: used}, "a b"))
		if err != nil {
			t.Fatal(err)
		}
		if link.Scheme != "https" || link.Hostname() != want || link.Port() != itoa(https) || link.Query().Get("hash") != "a b" {
			t.Errorf("a page opened on %q gives devices the link %s", used, link)
		}
	}
	if _, err := s.UpdateConfig(func(c *Config) error { c.Ports.HTTPS = 0; return nil }); err != nil {
		t.Fatal(err)
	}
	if link := s.offeredFileURL(&http.Request{Host: "tak.example.org:8080"}, "a"); !strings.HasPrefix(link, "http://tak.example.org:") {
		t.Errorf("a server without HTTPS gives devices the link %s", link)
	}
}

func TestAMissionSentFromAPlainPageCanBeDownloaded(t *testing.T) {
	s := newTestServer(t, nil)
	ann := addMember(t, s, "ann", "Blue")
	addMember(t, s, "bob", "Blue")
	bob := signedInDevice(t, s, "bob", "B", "Bravo")
	received(bob)
	const mission = "/Marti/api/missions/patrol"
	runCalls(t, s, ann, []apiCall{
		{"PUT", mission + "?tool=public&group=Blue", "", 201, ""},
		{"POST", mission + "/send?contacts=B", "", 200, ""},
	})
	for _, e := range received(bob) {
		if share := e.D("fileshare"); share != nil {
			if link := share.Attr("senderUrl"); !strings.HasPrefix(link, "https://") {
				t.Errorf("the device is given %s", link)
			}
			return
		}
	}
	t.Error("the mission was not offered")
}
