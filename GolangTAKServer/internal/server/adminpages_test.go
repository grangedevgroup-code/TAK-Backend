package server

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/pki"
)

func TestAdminManagesUsers(t *testing.T) {
	s := newTestServer(t, nil)
	admin := adminHeaders(t, s)
	runCalls(t, s, admin, []apiCall{
		{"POST", "/api/users", "{", 400, ""},
		{"POST", "/api/users", `{"name":"mia","password":"short"}`, 400, ""},
		{"POST", "/api/users", `{"name":"mia","password":"mia-password","callsign":" Mia ","team":"Red","teamRole":"Medic","note":"nights","groups":["Night"]}`, 200, `"callsign":"Mia"`},
		{"POST", "/api/users", `{"name":"mia","password":"mia-password"}`, 400, ""},
		{"GET", "/api/users", "", 200, `"name":"mia"`},
		{"GET", "/api/users/mia", "", 200, `"teamRole":"Medic"`},
		{"GET", "/api/users/nobody", "", 404, ""},
		{"PUT", "/api/users/mia", "{", 400, ""},
		{"PUT", "/api/users/nobody", "{}", 404, ""},
		{"PUT", "/api/users/boss", `{"admin":false}`, 400, "your own administrator access"},
		{"PUT", "/api/users/mia", `{"password":"short"}`, 400, ""},
		{"PUT", "/api/users/mia", `{"in":["bad\ngroup"]}`, 400, "invalid group name"},
		{"PUT", "/api/users/mia", `{"password":"new-password","in":["Day"],"out":["Night"],"admin":true,"callsign":"Mimi","team":"Blue","teamRole":"HQ","note":"days"}`, 200, `"callsign":"Mimi"`},
	})
	u, _ := s.dir.User("mia")
	if !u.Admin || u.Team != "Blue" || u.TeamRole != "HQ" || u.Note != "days" || !slices.Equal(u.In, []string{"Day"}) || !slices.Equal(u.Out, []string{"Night"}) {
		t.Errorf("the account was not updated: %+v", u)
	}
	if !checkHash(u.Hash, "new-password") || checkHash(u.Hash, "mia-password") {
		t.Error("the new password did not replace the old one")
	}
	status, body := doReq(t, http.DefaultClient, "POST", plainURL(s, "/api/users"), strings.NewReader(`{"name":"gus"}`), admin)
	var created struct {
		Password string `json:"password"`
	}
	json.Unmarshal(body, &created)
	if gus, _ := s.dir.User("gus"); status != 200 || created.Password == "" || !checkHash(gus.Hash, created.Password) {
		t.Errorf("a new user without a password needs a generated one: %d", status)
	}
	runCalls(t, s, admin, []apiCall{
		{"DELETE", "/api/users/boss", "", 400, "your own account"},
		{"DELETE", "/api/users/BOSS", "", 404, ""},
		{"DELETE", "/api/users/nobody", "", 404, ""},
	})
}

func TestGroupsOfAnAccountCountForBothDirections(t *testing.T) {
	s := newTestServer(t, nil)
	admin := adminHeaders(t, s)
	for _, step := range []struct {
		method, path, body string
		in, out            []string
	}{
		{"POST", "/api/users", `{"name":"mia","password":"mia-password","groups":["Night"]}`, []string{"Night"}, []string{"Night"}},
		{"PUT", "/api/users/mia", `{"groups":["Day"]}`, []string{"Day"}, []string{"Day"}},
		{"PUT", "/api/users/mia", `{"groups":["Day"],"out":["Night"]}`, []string{"Day"}, []string{"Night"}},
		{"PUT", "/api/users/mia", `{"note":"days"}`, []string{"Day"}, []string{"Night"}},
		{"DELETE", "/api/users/mia", "", nil, nil},
		{"POST", "/api/users", `{"name":"mia","password":"mia-password","in":["Day"],"out":["Night"],"disabled":true}`, []string{"Day"}, []string{"Night"}},
	} {
		runCalls(t, s, admin, []apiCall{{step.method, step.path, step.body, http.StatusOK, ""}})
		if u, _ := s.dir.User("mia"); !slices.Equal(u.In, step.in) || !slices.Equal(u.Out, step.out) {
			t.Errorf("%s %s: receives from %v and sends to %v", step.method, step.body, u.In, u.Out)
		}
	}
	if u, _ := s.dir.User("mia"); !u.Disabled {
		t.Error("an account that is made as a disabled one can sign in")
	}
}

func TestClosedAccountsAreDisconnected(t *testing.T) {
	s := newTestServer(t, nil)
	admin := adminHeaders(t, s)
	for name, call := range map[string]apiCall{
		"disabled": {"PUT", "/api/users/disabled", `{"disabled":true}`, 200, `"disabled":true`},
		"deleted":  {"DELETE", "/api/users/deleted", "", 200, `"ok":true`},
		"revoked":  {"POST", "/api/users/revoked/revoke", "", 200, `"revoked":1`},
	} {
		if _, err := s.dir.AddUser(name, "user-password", false, nil); err != nil {
			t.Fatal(err)
		}
		if err := s.dir.RecordCert(name, CertRecord{Serial: "serial-of-" + name}); err != nil {
			t.Fatal(err)
		}
		device := signedInDevice(t, s, name, name+"-phone", name)
		runCalls(t, s, admin, []apiCall{call})
		waitFor(t, "the "+name+" user's device to be disconnected", 5*time.Second, device.IsClosed)
	}
	bystander := signedInDevice(t, s, "boss", "boss-phone", "Boss")
	runCalls(t, s, admin, []apiCall{{"POST", "/api/users/revoked/revoke", "", 200, `"revoked":0`}})
	if bystander.IsClosed() {
		t.Error("another user's device was disconnected")
	}
}

func TestRevokingACertificateDisconnectsOnlyItsDevice(t *testing.T) {
	s := newTestServer(t, nil)
	admin := adminHeaders(t, s)
	device := signedInDevice(t, s, "boss", "boss-phone", "Boss")
	leaf := s.pki.ServerLeaf()
	withCert := *device.Identity()
	withCert.Cert = leaf
	device.SetIdentity(&withCert)
	other := signedInDevice(t, s, "boss", "boss-tablet", "Boss 2")
	runCalls(t, s, admin, []apiCall{{"POST", "/api/certs/" + strings.ToUpper(pki.SerialHex(leaf)) + "/revoke", "", 200, `"ok":true`}})
	waitFor(t, "the device to be disconnected", 5*time.Second, device.IsClosed)
	if other.IsClosed() {
		t.Error("a device without that certificate was disconnected")
	}
}

func TestAdminManagesGroupsAndTokens(t *testing.T) {
	s := newTestServer(t, nil)
	admin := adminHeaders(t, s)
	red, _ := redAndBlue(t, s)
	runCalls(t, s, admin, []apiCall{
		{"POST", "/api/groups", "{", 400, ""},
		{"POST", "/api/groups", `{"name":"\n"}`, 400, "invalid group name"},
		{"POST", "/api/groups", `{"name":"Search","description":"search team"}`, 200, `"description":"search team"`},
		{"GET", "/api/groups", "", 200, `"name":"Search"`},
		{"DELETE", "/api/groups/Search", "", 200, `"ok":true`},
		{"DELETE", "/api/groups/Search", "", 400, ""},
		{"DELETE", "/api/groups/__ANON__", "", 400, "default group"},
	})
	runCalls(t, s, red, []apiCall{
		{"POST", "/api/tokens", "{", 400, ""},
		{"POST", "/api/tokens", `{"user":"boss"}`, 403, "only create tokens for yourself"},
		{"POST", "/api/tokens", `{"name":"weather script","days":2}`, 200, `"token":"`},
		{"GET", "/api/tokens", "", 200, "weather script"},
		{"DELETE", "/api/tokens/unknown", "", 404, "no such token"},
	})
	runCalls(t, s, admin, []apiCall{{"POST", "/api/tokens", `{"user":"nobody"}`, 400, ""}})
	for _, token := range s.dir.Tokens() {
		if token.User == "boss" {
			runCalls(t, s, red, []apiCall{{"DELETE", "/api/tokens/" + token.ID, "", 404, "no such token"}})
			continue
		}
		if left := time.Until(token.Expires); left < 47*time.Hour || left > 48*time.Hour {
			t.Errorf("a two day token lasts %v", left)
		}
		runCalls(t, s, red, []apiCall{{"DELETE", "/api/tokens/" + token.ID, "", 200, `"ok":true`}})
	}
	if _, body := doReq(t, http.DefaultClient, "GET", plainURL(s, "/api/tokens"), nil, red); string(bytes.TrimSpace(body)) != "[]" {
		t.Errorf("a user sees tokens that are not theirs: %s", body)
	}
}

func TestDashboardFiles(t *testing.T) {
	s := newTestServer(t, nil)
	admin := adminHeaders(t, s)
	red, blue := redAndBlue(t, s)
	var file Resource
	status, body := doReq(t, http.DefaultClient, "POST", plainURL(s, "/api/files?name=plan.zip&keywords=ops&enrollment=true"), strings.NewReader("zip bytes"), red)
	if err := json.Unmarshal(body, &file); err != nil || status != 200 {
		t.Fatalf("upload: %d %s", status, body)
	}
	if !file.Package || !file.Enrollment || !slices.Contains(file.Keywords, "missionpackage") || !slices.Contains(file.Keywords, "ops") {
		t.Errorf("a zip must be marked as a data package: %+v", file)
	}
	path := "/api/files/" + file.UID
	runCalls(t, s, blue, []apiCall{{"PUT", path, "{}", 404, "file not found"}, {"POST", path + "/share", "{}", 404, "file not found"}, {"GET", "/api/files", "", 200, "[]"}})
	runCalls(t, s, red, []apiCall{
		{"PUT", path, "{", 400, ""},
		{"PUT", path, `{"name":" ","tool":"private","keywords":["new"],"enrollment":false,"connection":true,"expiration":99}`, 200, `"name":"plan.zip"`},
		{"PUT", path, `{"name":"../route.zip","groups":["Blue"]}`, 200, `route.zip"`},
		{"GET", "/api/files", "", 200, `route.zip"`},
	})
	saved, _ := s.res.Get(file.UID)
	if saved.Tool != "private" || !slices.Equal(saved.Keywords, []string{"new"}) || saved.Enrollment || !saved.Connection || saved.Expiration != 99 || strings.Contains(saved.Name, "/") {
		t.Errorf("the file details were not saved: %+v", saved)
	}
	if slices.Contains(saved.Groups, "Blue") {
		t.Error("a user shared a file with a group they are not in")
	}
	if _, err := s.res.Update(file.UID, func(x *Resource) { x.Groups = nil }); err != nil {
		t.Fatal(err)
	}
	shared := s.hub.Subscribe(8, func(m *Message) bool { return m.Event.Type == "b-f-t-r" })
	defer s.hub.Unsubscribe(shared)
	signedInDevice(t, s, "boss", "boss-phone", "Boss")
	runCalls(t, s, admin, []apiCall{{"POST", path + "/share", `{"to":["boss-phone","Someone",""],"host":"tak.example"}`, 200, "https://tak.example:"}})
	select {
	case <-shared.Ready():
		m, _ := shared.Next()
		dests := m.Event.Dests()
		if len(dests) != 2 || dests[0].UID != "boss-phone" || dests[1].Callsign != "Someone" || !m.Everyone {
			t.Errorf("the share went to %+v", dests)
		}
	case <-time.After(5 * time.Second):
		t.Error("sharing a file sent nothing")
	}
	runCalls(t, s, red, []apiCall{{"POST", path + "/share", `{"host":"evil.example"}`, 200, "https://127.0.0.1:"}})
}

func TestDashboardMissions(t *testing.T) {
	s := newTestServer(t, nil)
	admin := adminHeaders(t, s)
	red, blue := redAndBlue(t, s)
	runCalls(t, s, red, []apiCall{
		{"POST", "/api/missions", "{", 400, ""},
		{"POST", "/api/missions", `{"name":" "}`, 400, "mission name is required"},
		{"POST", "/api/missions", `{"name":"Storm","description":"flood","password":"storm-pass"}`, 200, `"name":"Storm"`},
		{"POST", "/api/missions", `{"name":"Storm"}`, 400, "already exists"},
		{"GET", "/api/missions", "", 200, `"changes":1`},
		{"GET", "/api/missions/None", "", 404, ""},
	})
	runCalls(t, s, blue, []apiCall{
		{"GET", "/api/missions", "", 200, "[]"},
		{"GET", "/api/missions/Storm", "", 404, ""},
		{"DELETE", "/api/missions/Storm", "", 404, "mission not found"},
	})
	runCalls(t, s, admin, []apiCall{
		{"POST", "/api/users", `{"name":"rex","password":"password-rex","groups":["Red"]}`, 200, ""},
		{"GET", "/api/missions/Storm", "", 200, `"mayDelete":true`},
		{"POST", "/api/missions", `{"name":"Lost","groups":["Missing"]}`, 400, "no such group"},
		{"GET", "/api/missions/Storm", "", 200, `"subscriptions":[]`},
	})
	if m, _ := s.missions.Get("Storm"); m.PasswordHash == "" || m.DefaultRole != RoleSubscriber || !slices.Equal(m.Groups, []string{"Red"}) {
		t.Errorf("the mission was saved as %+v", m)
	}
	runCalls(t, s, basicAuth("rex", "password-rex"), []apiCall{
		{"GET", "/api/missions", "", 200, "Storm"},
		{"DELETE", "/api/missions/Storm", "", 403, "only the mission creator"},
	})
	runCalls(t, s, red, []apiCall{
		{"GET", "/api/missions/Storm", "", 200, `"mayDelete":true`},
		{"DELETE", "/api/missions/Storm", "", 200, `"ok":true`},
		{"DELETE", "/api/missions/Storm", "", 404, ""},
	})
}

func TestDashboardVideos(t *testing.T) {
	s := newTestServer(t, nil)
	admin := adminHeaders(t, s)
	red, blue := redAndBlue(t, s)
	runCalls(t, s, red, []apiCall{
		{"POST", "/api/video", `{"alias":"x"}`, 400, "stream URL is required"},
		{"POST", "/api/video", `{"alias":"Gate","url":"rtsp://192.0.2.5:554/gate","latitude":"1","longitude":"2"}`, 200, `"alias":"Gate"`},
		{"GET", "/api/video", "", 200, "rtsp://192.0.2.5/gate"},
	})
	feed := s.videos.All()[0]
	runCalls(t, s, blue, []apiCall{{"GET", "/api/video", "", 200, "[]"}, {"POST", "/api/video/" + feed.UID + "/share", "", 404, "video not found"}})
	sent := s.hub.Subscribe(4, func(m *Message) bool { return m.Event.Type == "b-i-v" })
	defer s.hub.Unsubscribe(sent)
	runCalls(t, s, admin, []apiCall{{"POST", "/api/video/" + feed.UID + "/share", "", 200, `"ok":true`}, {"DELETE", "/api/video/" + feed.UID, "", 200, ""}})
	select {
	case <-sent.Ready():
		m, _ := sent.Next()
		if m.Everyone {
			t.Error("a group's video was shared with everyone")
		}
	case <-time.After(5 * time.Second):
		t.Error("sharing a video sent nothing")
	}
	if len(s.videos.All()) != 0 {
		t.Error("the video was not deleted")
	}
}

func TestDeviceProfilesAndPlugins(t *testing.T) {
	s := newTestServer(t, nil)
	admin := adminHeaders(t, s)
	hash, _, err := s.res.blobs.Put(strings.NewReader("profile file"), s.uploadLimit())
	if err != nil {
		t.Fatal(err)
	}
	runCalls(t, s, admin, []apiCall{
		{"POST", "/api/profiles", "{", 400, ""},
		{"POST", "/api/profiles", `{"kind":"pref"}`, 400, "preference key is required"},
		{"POST", "/api/profiles", `{"kind":"file","hash":"` + strings.Repeat("0", 64) + `"}`, 400, "upload the file first"},
		{"POST", "/api/profiles", `{"kind":"file","name":"map.xml","hash":"` + hash + `"}`, 200, hash},
		{"POST", "/api/profiles", `{"kind":"pref","key":"locationTeam","value":"Red"}`, 200, "locationTeam"},
		{"GET", "/api/profiles", "", 200, "locationTeam"},
		{"POST", "/api/plugins?file=tool.apk", "not an apk", 400, "package name"},
		{"POST", "/api/plugins?file=tool.apk&package=org.example.tool&version=1", "first", 200, `"version":"1"`},
		{"POST", "/api/plugins?file=tool.apk&package=org.example.tool&version=2", "second", 200, `"version":"2"`},
		{"GET", "/api/plugins", "", 200, "org.example.tool"},
	})
	if plugins := s.profiles.Plugins(); len(plugins) != 1 || plugins[0].Version != "2" {
		t.Fatalf("a newer upload must replace the older one: %+v", plugins)
	}
	runCalls(t, s, admin, []apiCall{{"DELETE", "/api/plugins/" + s.profiles.Plugins()[0].ID, "", 200, `"ok":true`}, {"GET", "/api/plugins", "", 200, "[]"}})
	for _, item := range s.profiles.Items() {
		runCalls(t, s, admin, []apiCall{{"DELETE", "/api/profiles/" + item.ID, "", 200, `"ok":true`}})
	}
	if left := s.profiles.Items(); len(left) != 0 {
		t.Errorf("profiles left: %+v", left)
	}
}

func TestSettingsThatCannotWorkAreRefused(t *testing.T) {
	cases := map[string]func(c *Config){
		"tcp port 70000 is out of range": func(c *Config) { c.Ports.TCP = 70000 },
		"http and tls both use":          func(c *Config) { c.Ports.TLS = c.Ports.HTTP },
		"retention schedule":             func(c *Config) { c.Retention.Schedule = "nonsense" },
		"mission archive schedule":       func(c *Config) { c.Retention.Archive.Schedule = "nonsense" },
		"federation file transfer port":  func(c *Config) { c.Federation.Enabled, c.Federation.HTTPSPort = true, c.Ports.HTTP },
		"federation token port": func(c *Config) {
			c.Federation.Enabled, c.Federation.Token = true, FedTokenConfig{Enabled: true, Port: c.Ports.HTTP}
		},
		"unknown TLS cipher suite": func(c *Config) { c.Web.TLSCiphers = []string{"weak"} },
		"an input needs a name":    func(c *Config) { c.Inputs = []InputConfig{{}} },
		"two inputs are named": func(c *Config) {
			c.Inputs = []InputConfig{{Name: "a", Protocol: "tcp", Port: 41001}, {Name: "a", Protocol: "tcp", Port: 41002}}
		},
		"input a and https both use": func(c *Config) {
			c.Inputs = []InputConfig{{Name: "a", Protocol: "tcp", Port: c.Ports.HTTPS}}
		},
		"letsEncrypt.challengePort":      func(c *Config) { c.ACME.Enabled, c.ACME.ChallengePort = true, c.Ports.HTTPS },
		"voice.port":                     func(c *Config) { c.Voice.Enabled, c.Voice.Port = true, c.Ports.HTTP },
		"videoServer.rtspPort":           func(c *Config) { c.Video = VideoServerConfig{Enabled: true, RTSPPort: c.Ports.HTTP} },
		"RTP port must be even":          func(c *Config) { c.Video = VideoServerConfig{Enabled: true, RTPPort: 41003} },
		"videoServer.rtcpPort":           func(c *Config) { c.Video = VideoServerConfig{Enabled: true, RTPPort: 41004}; c.Ports.UDP = 41005 },
		"server name cannot be empty":    func(c *Config) { c.Name = " " },
		"server address cannot be empty": func(c *Config) { c.Address = "" },
		"replay must be":                 func(c *Config) { c.Replay = "some" },
		"ADS-B center":                   func(c *Config) { c.Feeds.ADSB = ADSBFeed{Enabled: true, Lat: 91} },
		"ADS-B radius":                   func(c *Config) { c.Feeds.ADSB = ADSBFeed{Enabled: true, RadiusNM: 251} },
		"ADS-B URL":                      func(c *Config) { c.Feeds.ADSB = ADSBFeed{Enabled: true, RadiusNM: 250, URL: "file:///etc/passwd"} },
		"LDAP server URL":                func(c *Config) { c.LDAP = LDAPConfig{Enabled: true, URL: "http://directory"} },
		"LDAP needs a base DN":           func(c *Config) { c.LDAP = LDAPConfig{Enabled: true, URL: "ldaps://directory"} },
		"broker port is out of range":    func(c *Config) { c.Meshtastic = MeshtasticConfig{Enabled: true, BrokerPort: -1} },
		"Meshtastic broker and http":     func(c *Config) { c.Meshtastic = MeshtasticConfig{Enabled: true, BrokerPort: c.Ports.HTTP} },
		"built-in broker or an upstream": func(c *Config) { c.Meshtastic = MeshtasticConfig{Enabled: true} },
		"upstream broker URL":            func(c *Config) { c.Meshtastic = MeshtasticConfig{Enabled: true, Upstream: "http://broker"} },
		"every Meshtastic channel needs a name": func(c *Config) {
			c.Meshtastic = MeshtasticConfig{Enabled: true, BrokerPort: 41006, Channels: []MeshtasticChannel{{}}}
		},
		"downlink channel is not in the channel": func(c *Config) {
			c.Meshtastic = MeshtasticConfig{Enabled: true, Upstream: "mqtt://broker", DownlinkChannel: "far"}
		},
		"AIS feed needs an AISHub user name": func(c *Config) { c.Feeds.AIS = AISFeed{Enabled: true} },
		"AIS area must be south < north": func(c *Config) {
			c.Feeds.AIS = AISFeed{Enabled: true, Username: "u", South: 5, North: 1, West: 1, East: 2}
		},
	}
	base := newTestServer(t, nil).Config()
	if err := validateConfig(&base); err != nil {
		t.Fatalf("the starting settings are refused: %v", err)
	}
	for want, change := range cases {
		c, err := cloneConfig(base)
		if err != nil {
			t.Fatal(err)
		}
		change(&c)
		if err := validateConfig(&c); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("want an error with %q, got %v", want, err)
		}
	}
}

func TestSettingsPageAppliesChanges(t *testing.T) {
	s := newTestServer(t, nil)
	admin := adminHeaders(t, s)
	runCalls(t, s, admin, []apiCall{
		{"PUT", "/api/settings", "{", 400, ""},
		{"PUT", "/api/settings", `{"replay":"some"}`, 400, "replay must be"},
		{"PUT", "/api/settings", `{"peers":[{"name":"far","area":"nowhere"}]}`, 400, "link far"},
		{"PUT", "/api/settings", `{"replay":"sa"}`, 200, `"restartRequired":false`},
		{"PUT", "/api/settings", `{"extraNames":["tak.example"]}`, 200, `"restartRequired":false`},
		{"PUT", "/api/settings", `{"voice":{"enabled":false,"port":41010}}`, 200, `"restartRequired":true`},
		{"POST", "/api/certs/server/renew", "", 200, "tak.example"},
	})
	if s.Config().Replay != "sa" {
		t.Error("a refused change replaced an accepted one, or the accepted one was lost")
	}
	if !slices.Contains(s.pki.ServerLeaf().DNSNames, "tak.example") {
		t.Errorf("the server certificate does not cover the new name: %v", s.pki.ServerLeaf().DNSNames)
	}
}

func TestBackupHoldsTheDataButNotTheControlToken(t *testing.T) {
	s := newTestServer(t, nil)
	admin := adminHeaders(t, s)
	hash, _, err := s.res.blobs.Put(strings.NewReader("stored file"), s.uploadLimit())
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{".tmp-half", ".upload-half"} {
		if err := os.WriteFile(filepath.Join(s.DataDir, name), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, withFiles := range []bool{false, true} {
		path := "/api/backup"
		if withFiles {
			path += "?files=true"
		}
		status, body := doReq(t, http.DefaultClient, "GET", plainURL(s, path), nil, admin)
		archive, err := zip.NewReader(bytes.NewReader(body), int64(len(body)))
		if err != nil {
			t.Fatalf("backup: %d %v", status, err)
		}
		names, stored := []string{}, false
		for _, f := range archive.File {
			names = append(names, f.Name)
			stored = stored || strings.HasPrefix(f.Name, "files/") && strings.Contains(f.Name, hash)
		}
		if stored != withFiles {
			t.Errorf("files asked for %v, included %v", withFiles, stored)
		}
		if !slices.Contains(names, "config.json") || !slices.Contains(names, "db/users.jsonl") {
			t.Errorf("the backup lacks the settings or users: %v", names)
		}
		for _, private := range []string{"control.token", "golangtakserver.lock", ".tmp-half", ".upload-half"} {
			if slices.Contains(names, private) {
				t.Errorf("the backup holds %s", private)
			}
		}
	}
}
