package server

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/cot"
	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/takproto"
)

// testFederate is a connected federate whose traffic lands in these groups.
func testFederate(t *testing.T, s *Server, groups ...string) *Client {
	t.Helper()
	if _, err := s.UpdateConfig(func(c *Config) error { c.Federation.Enabled = true; return nil }); err != nil {
		t.Fatal(err)
	}
	c := s.fedClient(KindFederation, "partner", "192.0.2.1:9000", s.fedPolicyFor("", "partner", "", groups))
	s.hub.Add(c)
	return c
}

func testMission(t *testing.T, s *Server, name, tool, group string) {
	t.Helper()
	if _, err := s.dir.EnsureGroup(group, "", false); err != nil {
		t.Fatal(err)
	}
	_, err := s.missions.db.Update(s.missions.key(name), func(Mission, bool) (Mission, bool, error) {
		return Mission{
			Name: name, GUID: cot.NewUID(), Tool: tool, Groups: []string{group}, Expiration: -1, DefaultRole: RoleSubscriber,
			Logs: []MissionLog{{ID: "entry", Content: "original"}},
		}, true, nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func sendROL(s *Server, c *Client, op, resource string, body any, data string) {
	rol := takproto.ROL{Program: rolProgram(op, resource, body), Groups: []string{"unknown"}}
	if data != "" {
		rol.Payload = []takproto.Blob{{Data: []byte(data)}}
	}
	s.handleROL(c, rol, "partner-node")
}

func TestAFederateCannotDeleteThroughOtherChanges(t *testing.T) {
	s := newTestServer(t, nil)
	fed := testFederate(t, s, "Blue")
	testMission(t, s, "ops", "public", "Blue")
	entry := rolLogEntry{ID: "entry", MissionNames: []string{"ops"}}
	sendROL(s, fed, "update", "mission", rolLogUpdate{ID: "entry", LogEntry: entry, Type: "DELETE_LOG_ENTRY"}, "")
	sendROL(s, fed, "assign", "mission", rolExpiration{MissionName: "ops", MissionExpiration: 1}, "")
	m, _ := s.missions.Get("ops")
	if len(m.Logs) != 1 {
		t.Error("a log entry was deleted while federated deletes are off")
	}
	if m.Expiration == 1 {
		t.Error("the mission was set to expire while federated deletes are off")
	}
}

func TestAFederateChangesOnlyMissionsSharedWithIt(t *testing.T) {
	s := newTestServer(t, nil)
	fed := testFederate(t, s, "Blue")
	testMission(t, s, "hidden", "public", "Red")
	testMission(t, s, "checklist", exTool, "Blue")
	testMission(t, s, "shared", "public", "Blue")
	for _, name := range []string{"hidden", "checklist", "shared"} {
		entry := rolLogEntry{ID: "added", Content: "from the partner", MissionNames: []string{name}}
		sendROL(s, fed, "update", "mission", rolLogUpdate{ID: "added", LogEntry: entry, Type: "ADD_UPDATE_LOG_ENTRY"}, "")
	}
	for name, want := range map[string]int{"hidden": 1, "checklist": 1, "shared": 2} {
		if m, _ := s.missions.Get(name); len(m.Logs) != want {
			t.Errorf("%s has %d log entries, want %d", name, len(m.Logs), want)
		}
	}
}

func TestAFederateCannotTouchOtherGroupsFiles(t *testing.T) {
	s := newTestServer(t, nil)
	fed := testFederate(t, s, "Blue")
	s.dir.EnsureGroup("Red", "", false)
	private := storeTestFile(t, s, "plan", "private plan", "alice", "Red")
	testMission(t, s, "ops", "public", "Blue")
	soon := int64(1)
	sendROL(s, fed, "update", "resource", rolResource{Hash: private.Hash, Name: "renamed", Expiration: &soon}, "")
	sendROL(s, fed, "create", "resource", rolResource{UID: "plan", Name: "plan"}, "forged plan")
	sendROL(s, fed, "update", "mission", rolMissionUpdate{
		MissionName: "ops", ChangeType: "ADD_CONTENT", Content: rolContent{Hashes: []string{private.Hash}},
	}, "")
	res, _ := s.res.Get("plan")
	if res.Name != private.Name || res.Expiration != private.Expiration {
		t.Errorf("the file details changed to %q, expiring %d", res.Name, res.Expiration)
	}
	if got := fileContent(t, s, "plan"); got != "private plan" {
		t.Errorf("the file was replaced with %q", got)
	}
	if m, _ := s.missions.Get("ops"); len(m.Contents) != 0 {
		t.Error("a file the federate may not see was put in a shared mission")
	}
}

func TestAFederateCannotRemoveAnotherContact(t *testing.T) {
	s := newTestServer(t, nil)
	fed := testFederate(t, s, s.dir.AnonGroup())
	watcher, local := dialTCP(t, s), dialTCP(t, s)
	watcher.send(saXML("WATCHER", "Watcher", 1, 1))
	local.send(saXML("LOCAL", "Local", 2, 2))
	waitFor(t, "the local device", 5*time.Second, func() bool { return s.hub.CachedEvent("LOCAL", anyMessage) != nil })
	s.federatedIn(fed, &takproto.FedEvent{Contact: &takproto.ContactEntry{UID: "LOCAL", Operation: takproto.CRUDDelete}})
	if s.hub.CachedEvent("LOCAL", anyMessage) == nil {
		t.Error("the federate removed a local device from the map")
	}
}

func TestAUserCannotSendAFederateAFileTheyMayNotSee(t *testing.T) {
	s := newTestServer(t, nil)
	s.dir.EnsureGroup("Red", "", false)
	private := storeTestFile(t, s, "", "private plan", "alice", "Red")
	fed := testFederate(t, s, s.dir.AnonGroup())
	sender := s.hub.NewClient(KindTCP, "192.0.2.2:1", s.dir.Anonymous())
	share := cot.New("share", "b-f-t-r", "h-e", time.Minute)
	share.Detail.AddNew("fileshare", "sha256", private.Hash, "filename", "plan.zip")
	if _, ok, _ := s.packageAnnounceROL(fed, NewMessage(share, sender, sender.InMask())); ok {
		t.Error("the file was attached for the federate")
	}
}

func TestProtectedMissionsStayProtectedOnFederates(t *testing.T) {
	s := newTestServer(t, nil)
	testFederate(t, s, "Blue")
	testMission(t, s, "locked", "public", "Blue")
	m, _ := s.missions.Update("locked", func(m *Mission) error { m.PasswordHash = HashPassword("secret-1"); return nil })
	meta := missionMetaOf(m)
	meta.Name, meta.GUID = "copy", cot.NewUID()
	if !s.rolCreateMission(meta, []string{s.dir.AnonGroup()}, "partner-node", nil) {
		t.Fatal("the mission was not created")
	}
	path := "/Marti/api/missions/copy"
	if st, _ := doReq(t, http.DefaultClient, "GET", plainURL(s, path), nil, nil); st != http.StatusUnauthorized {
		t.Errorf("the copy opened without the password: %d", st)
	}
	if st, _ := doReq(t, http.DefaultClient, "GET", plainURL(s, path+"?password=secret-1"), strings.NewReader(""), nil); st != http.StatusOK {
		t.Errorf("the copy did not open with the password: %d", st)
	}
}

func TestAFederatedMissionNeedsAUsableName(t *testing.T) {
	s := newTestServer(t, nil)
	groups := []string{s.dir.AnonGroup()}
	for _, name := range []string{"", "  ", "two\nlines", "a\rb", "nul\x00", strings.Repeat("n", maxNameChars+1)} {
		if s.rolCreateMission(rolMissionMeta{Name: name}, groups, "partner-node", nil) {
			t.Errorf("a partner made a mission named %.20q", name)
		}
	}
	if !s.rolCreateMission(rolMissionMeta{Name: "Search north"}, groups, "partner-node", nil) {
		t.Error("an ordinary mission was refused")
	}
}

func TestAFederatedMissionCannotReuseALocalID(t *testing.T) {
	s := newTestServer(t, nil)
	groups := []string{s.dir.AnonGroup()}
	s.rolCreateMission(rolMissionMeta{Name: "local", GUID: "same-id"}, groups, "", nil)
	s.rolCreateMission(rolMissionMeta{Name: "remote", GUID: "same-id"}, groups, "partner-node", nil)
	remote, ok := s.missions.Get("remote")
	if !ok || remote.GUID == "" || remote.GUID == "same-id" {
		t.Errorf("remote mission has ID %q", remote.GUID)
	}
}
