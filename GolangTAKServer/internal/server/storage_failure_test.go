package server

import (
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// breakStorage makes every later save fail, as a full or removed disk would.
func breakStorage(t *testing.T, s *Server) {
	t.Helper()
	config := ConfigPath(s.DataDir)
	err := errors.Join(
		s.dir.users.Close(), s.dir.groups.Close(), s.dir.tokens.Close(), s.dir.revoked.Close(), s.missions.db.Close(), s.missions.cots.Close(),
		s.res.db.Close(), s.videos.db.Close(), s.profiles.items.Close(), s.profiles.plugins.Close(), s.fedSeen.Close(),
		s.props.Close(), s.repeated.db.Close(), s.predFeeds.Close(), s.clientLogs.Close(), s.devices.db.Close(), s.devProfiles.profiles.Close(), s.devProfiles.files.Close(),
		os.Remove(config), os.MkdirAll(filepath.Join(config, "in-the-way"), 0o700),
	)
	if err != nil {
		t.Fatal(err)
	}
}

func TestWritesReportAFullDisk(t *testing.T) {
	s := newTestServer(t, nil)
	other := newTestServer(t, nil)
	admin := adminHeaders(t, s)
	if _, err := s.dir.AddUser("mia", "mia-password", false, nil); err != nil {
		t.Fatal(err)
	}
	if err := s.dir.RecordCert("mia", CertRecord{Serial: "abc"}); err != nil {
		t.Fatal(err)
	}
	testMission(t, s, "Storm", "public", "Red")
	hash, _, err := s.res.blobs.Put(strings.NewReader("data"), s.uploadLimit())
	if err != nil {
		t.Fatal(err)
	}
	video := feedFromURL("rtsp://192.0.2.5/gate")
	video.UID = "video-1"
	plugin, pluginErr := s.profiles.PutPlugin(Plugin{Package: "org.example.tool", Hash: hash})
	item, itemErr := s.profiles.PutItem(ProfileItem{Kind: "pref", Key: "old"})
	_, configErr := s.UpdateConfig(func(c *Config) error {
		c.Federation.Federates = []FederateConfig{{ID: "ab12", Name: "North", GroupHopLimits: map[string]int{"Red": 1}}}
		c.Peers = []PeerConfig{{Name: "East", URL: "fed2://192.0.2.9:9001"}}
		return nil
	})
	_, token, tokenErr := s.dir.CreateToken("mia", "api", "old", 0, 0)
	file := Resource{UID: "file-1", Hash: hash, Name: "plan.txt"}
	fileErr := s.res.db.Put(file.UID, file)
	stored := errors.Join(
		s.devices.db.Put("PHONE-1", Device{UID: "PHONE-1"}), s.props.Put("PHONE-1", uidProps{UID: "PHONE-1", Props: map[string][]string{"a": {"b"}}}),
		s.repeated.db.Put("REPEAT-1", RepeatedMessage{UID: "REPEAT-1"}), s.predFeeds.Put("FEED-1", PredicateFeed{}),
		s.clientLogs.Put("7", ClientLog{ID: 7}), s.devProfiles.profiles.Put("8", DeviceProfile{ID: 8, Name: "Field"}),
	)
	if err := errors.Join(stored, s.videos.Put(video), pluginErr, itemErr, configErr, tokenErr, fileErr); err != nil {
		t.Fatal(err)
	}
	breakStorage(t, s)
	for _, c := range []struct{ method, path, body string }{
		{"POST", "/api/users", `{"name":"new","password":"new-password"}`},
		{"PUT", "/api/users/mia", `{"password":"other-password"}`},
		{"PUT", "/api/users/mia", `{"in":["Day"]}`},
		{"PUT", "/api/users/mia", `{"note":"changed"}`},
		{"POST", "/api/users/mia/revoke", ""},
		{"POST", "/api/certs/abcd/revoke", ""},
		{"POST", "/api/groups", `{"name":"New"}`},
		{"POST", "/api/tokens", `{"name":"new"}`},
		{"DELETE", "/api/tokens/" + token.ID, ""},
		{"POST", "/api/files?name=new.txt", "text"},
		{"PUT", "/api/files/" + file.UID, `{"name":"renamed.txt"}`},
		{"POST", "/api/missions", `{"name":"New"}`},
		{"DELETE", "/api/missions/Storm", ""},
		{"POST", "/api/video", `{"url":"rtsp://192.0.2.6/yard"}`},
		{"DELETE", "/api/video/video-1", ""},
		{"POST", "/api/profiles", `{"kind":"pref","key":"new"}`},
		{"DELETE", "/api/profiles/" + item.ID, ""},
		{"POST", "/api/plugins?package=org.example.new", "bytes"},
		{"DELETE", "/api/plugins/" + plugin.ID, ""},
		{"PUT", "/api/settings", `{"replay":"none"}`},
		{"DELETE", "/api/devices/PHONE-1", ""},
		{"PUT", "/Marti/api/properties/PHONE-1", `{"color":"red"}`},
		{"DELETE", "/Marti/api/properties/PHONE-1/a", ""},
		{"DELETE", "/Marti/api/properties/PHONE-1/all", ""},
		{"DELETE", "/api/repeated/REPEAT-1", ""},
		{"DELETE", "/Marti/api/datafeeds/predicate/FEED-1", ""},
		{"DELETE", "/Marti/ErrorLog?id=7", ""},
		{"DELETE", "/Marti/api/device/profile/Field/directories", ""},
		{"DELETE", "/Marti/api/device/profile/Field", ""},
		{"PUT", "/Marti/api/federatedetails", `{"id":"ab12","notes":"changed"}`},
		{"DELETE", "/Marti/api/federatedetails/ab12", ""},
		{"POST", "/Marti/api/federategroups", `{"federateId":"ab12","group":"Another"}`},
		{"POST", "/Marti/api/federategroups", `{"federateId":"ab12","group":"Red"}`},
		{"DELETE", "/Marti/api/federategroups/ab12?group=Red", ""},
		{"POST", "/Marti/api/federategroupsmap/ab12?remoteGroup=a&localGroup=Unseen", ""},
		{"POST", "/Marti/api/federategroupsmap/ab12?remoteGroup=a&localGroup=Red", ""},
		{"POST", "/Marti/api/federate-outbound-groups-hop-limit/ab12", `{"Red":2}`},
		{"DELETE", "/Marti/api/federate-outbound-groups-hop-limit/ab12?group=Red", ""},
		{"PUT", "/Marti/api/federatemissions/ab12", `{"missions":[]}`},
		{"POST", "/Marti/api/federatecagroups", `{"caId":"ff","group":"Unseen 2"}`},
		{"POST", "/Marti/api/federatecagroups", `{"caId":"ff","group":"Red"}`},
		{"DELETE", "/Marti/api/federatecagroups/ff?group=Red", ""},
		{"POST", "/Marti/api/federatecahops", `{"caId":"ff","maxHops":1}`},
		{"POST", "/Marti/api/federatecatokenauth", `{"caId":"ff"}`},
		{"POST", "/Marti/api/federatecertificates", string(other.pki.CA.CertPEM)},
		{"DELETE", "/Marti/api/federatecertificates/ff", ""},
		{"POST", "/Marti/api/outgoingconnections", `{"name":"New","address":"192.0.2.7"}`},
		{"DELETE", "/Marti/api/outgoingconnections/East", ""},
		{"POST", "/Marti/api/outgoingconnectionstatus/East?newStatus=true", ""},
		{"PUT", "/Marti/api/federationconfig", `{"maxHops":9}`},
	} {
		status, body := doReq(t, http.DefaultClient, c.method, plainURL(s, c.path), strings.NewReader(c.body), admin)
		if reason := string(body); status < http.StatusBadRequest || !strings.Contains(reason, "closed") && !strings.Contains(reason, "config.json") {
			t.Errorf("%s %s %s must report the failed save, got %d %.200s", c.method, c.path, c.body, status, reason)
		}
	}
	if got := s.Config(); got.Replay == "none" || len(got.Peers) != 1 || len(got.Federation.CAs) != 0 {
		t.Error("settings that could not be saved were applied")
	}
}
