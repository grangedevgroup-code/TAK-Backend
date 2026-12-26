package server

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"
)

const accessTestGroup = "Blue"

// missionCaller signs a new user in and returns a function that sends requests as that user.
func missionCaller(t *testing.T, s *Server, name string) func(method, path, body, bearer string) (int, string) {
	t.Helper()
	if _, err := s.dir.AddUser(name, name+"-password", false, []string{accessTestGroup}); err != nil {
		t.Fatal(err)
	}
	return func(method, path, body, bearer string) (int, string) {
		t.Helper()
		secret, _, err := s.dir.CreateToken(name, "api", "test", time.Hour, 0)
		if err != nil {
			t.Fatal(err)
		}
		hdr := map[string]string{"Authorization": "Bearer " + firstNonEmpty(bearer, secret), "Content-Type": "application/json"}
		st, b := doReq(t, http.DefaultClient, method, plainURL(s, path), strings.NewReader(body), hdr)
		return st, string(b)
	}
}

func tokenIn(t *testing.T, body string) string {
	t.Helper()
	var one struct{ Data struct{ Token string } }
	if json.Unmarshal([]byte(body), &one) == nil && one.Data.Token != "" {
		return one.Data.Token
	}
	var list struct{ Data []struct{ Token string } }
	if json.Unmarshal([]byte(body), &list) == nil && len(list.Data) > 0 {
		return list.Data[0].Token
	}
	return ""
}

func TestAnotherUserCannotSubscribeAsTheOwnersDevice(t *testing.T) {
	s := newTestServer(t, nil)
	alice, bob := missionCaller(t, s, "alice"), missionCaller(t, s, "bob")
	if st, b := alice("PUT", "/Marti/api/missions/ops?creatorUid=A&password=secret", "", ""); st != http.StatusCreated {
		t.Fatalf("create: %d %s", st, b)
	}
	for _, method := range []string{"PUT", "GET"} {
		_, b := bob(method, "/Marti/api/missions/ops/subscription?uid=A", "", "")
		if tok := tokenIn(t, b); tok != "" {
			t.Errorf("%s gave another user a token for the owner's device", method)
			if st, _ := bob("DELETE", "/Marti/api/missions/ops", "", tok); st < 300 {
				t.Errorf("%s token deleted the owner's mission", method)
			}
		}
	}
}

func TestATokenOpensOnlyItsOwnMission(t *testing.T) {
	s := newTestServer(t, nil)
	alice, bob := missionCaller(t, s, "alice"), missionCaller(t, s, "bob")
	alice("PUT", "/Marti/api/missions/ops?creatorUid=A", "", "")
	s.missions.Update("ops", func(m *Mission) error { m.Groups = nil; return nil })
	_, b := bob("PUT", "/Marti/api/missions/mine?creatorUid=A", "", "")
	tok := tokenIn(t, b)
	if tok == "" {
		t.Fatalf("no token for a new mission: %s", b)
	}
	if st, _ := bob("DELETE", "/Marti/api/missions/ops", "", tok); st < 300 {
		t.Fatal("a token for one mission deleted another")
	}
}

func TestAnotherUserCannotChangeAMissionWithTheOwnersUID(t *testing.T) {
	s := newTestServer(t, nil)
	alice, bob := missionCaller(t, s, "alice"), missionCaller(t, s, "bob")
	alice("PUT", "/Marti/api/missions/ops?creatorUid=A&description=first", "", "")
	if st, _ := bob("PUT", "/Marti/api/missions/ops?creatorUid=A&description=changed", "", ""); st < 300 {
		t.Fatalf("another user changed the mission: %d", st)
	}
	if st, _ := bob("DELETE", "/Marti/api/missions/ops/subscription?uid=A", "", ""); st < 300 {
		t.Fatal("another user removed the owner's subscription")
	}
	if m, _ := s.missions.Get("ops"); m.Description != "first" || m.sub("A") == nil {
		t.Fatalf("mission changed: %q", m.Description)
	}
}

func TestProtectedMissionsNeedAPasswordOrInvitationToRead(t *testing.T) {
	s := newTestServer(t, nil)
	alice, bob := missionCaller(t, s, "alice"), missionCaller(t, s, "bob")
	alice("PUT", "/Marti/api/missions/locked?creatorUid=A&password=secret", "", "")
	alice("PUT", "/Marti/api/missions/closed?creatorUid=A&inviteOnly=true", "", "")
	alice("POST", "/Marti/api/missions/logs/entries?creatorUid=A", `{"id":"L1","content":"hidden-note","missionNames":["locked"]}`, "")
	paths := []string{"", "/changes", "/cot", "/kml", "/log", "/contents", "/subscriptions", "/subscriptions/roles", "/contacts", "/archive", "/layers", "/token"}
	for _, name := range []string{"locked", "closed"} {
		for _, p := range paths {
			if st, _ := bob("GET", "/Marti/api/missions/"+name+p+"?creatorUid=B", "", ""); st < 300 {
				t.Errorf("read %s%s without permission", name, p)
			}
			if st, b := alice("GET", "/Marti/api/missions/"+name+p+"?creatorUid=A", "", ""); st == http.StatusForbidden || st == http.StatusUnauthorized {
				t.Errorf("owner refused %s%s: %d %s", name, p, st, b)
			}
		}
	}
	for _, p := range []string{"/Marti/api/missions/logs/entries/L1", "/Marti/api/missions/all/logs"} {
		if _, b := bob("GET", p, "", ""); strings.Contains(b, "hidden-note") {
			t.Errorf("%s showed a log entry of a locked mission", p)
		}
	}
	if st, b := bob("GET", "/Marti/api/missions/locked?creatorUid=B&password=secret", "", ""); st != http.StatusOK {
		t.Errorf("the right password was refused: %d %s", st, b)
	}
	if st, b := bob("PUT", "/Marti/api/missions/locked/subscription?uid=B&password=secret", "", ""); st != http.StatusCreated {
		t.Errorf("subscribe with the password: %d %s", st, b)
	}
	if st, _ := bob("GET", "/Marti/api/missions/locked/changes?creatorUid=B", "", ""); st != http.StatusOK {
		t.Errorf("a subscriber could not read changes: %d", st)
	}
}

func TestSubscribersCannotInviteOwners(t *testing.T) {
	s := newTestServer(t, nil)
	alice, bob := missionCaller(t, s, "alice"), missionCaller(t, s, "bob")
	alice("PUT", "/Marti/api/missions/ops?creatorUid=A", "", "")
	bob("PUT", "/Marti/api/missions/ops/subscription?uid=B", "", "")
	if st, _ := bob("PUT", "/Marti/api/missions/ops/invite/clientUid/B2?creatorUid=B&role=MISSION_OWNER", "", ""); st != http.StatusForbidden {
		t.Errorf("a subscriber invited an owner: %d", st)
	}
	if st, b := bob("PUT", "/Marti/api/missions/ops/invite/clientUid/B2?creatorUid=B&role=MISSION_SUBSCRIBER", "", ""); st != http.StatusOK {
		t.Errorf("a subscriber could not invite a subscriber: %d %s", st, b)
	}
}

func TestGroupInvitationsStayForTheWholeGroup(t *testing.T) {
	s := newTestServer(t, nil)
	alice, bob, carol := missionCaller(t, s, "alice"), missionCaller(t, s, "bob"), missionCaller(t, s, "carol")
	alice("PUT", "/Marti/api/missions/ops?creatorUid=A&inviteOnly=true", "", "")
	if st, b := alice("PUT", "/Marti/api/missions/ops/invite/group/"+accessTestGroup+"?creatorUid=A", "", ""); st != http.StatusOK {
		t.Fatalf("invite: %d %s", st, b)
	}
	if st, _ := bob("PUT", "/Marti/api/missions/ops/subscription?uid=B", "", ""); st != http.StatusCreated {
		t.Errorf("first member: %d", st)
	}
	if st, _ := carol("PUT", "/Marti/api/missions/ops/subscription?uid=C", "", ""); st != http.StatusCreated {
		t.Errorf("second member: %d", st)
	}
}

func TestMissionTokensEndWithAPasswordChangeOrRemoval(t *testing.T) {
	s := newTestServer(t, nil)
	alice, bob := missionCaller(t, s, "alice"), missionCaller(t, s, "bob")
	alice("PUT", "/Marti/api/missions/ops?creatorUid=A&password=first", "", "")
	s.missions.Update("ops", func(m *Mission) error { m.Groups = nil; return nil })
	subscribe := func() string {
		_, b := bob("PUT", "/Marti/api/missions/ops/subscription?uid=B&password=first", "", "")
		return tokenIn(t, b)
	}
	tok := subscribe()
	if st, _ := bob("GET", "/Marti/api/missions/ops/changes", "", tok); st != http.StatusOK {
		t.Fatalf("a fresh token was refused: %d", st)
	}
	if st, b := alice("PUT", "/Marti/api/missions/ops/role?clientUid=B&creatorUid=A", "", ""); st >= 300 {
		t.Fatalf("remove: %d %s", st, b)
	}
	if st, _ := bob("GET", "/Marti/api/missions/ops/changes", "", tok); st < 300 {
		t.Error("a removed subscriber still reads the mission with the old token")
	}
	tok = subscribe()
	if st, b := alice("PUT", "/Marti/api/missions/ops/password?password=second&creatorUid=A", "", ""); st != http.StatusOK {
		t.Fatalf("password: %d %s", st, b)
	}
	if st, _ := bob("GET", "/Marti/api/missions/ops/changes", "", tok); st < 300 {
		t.Error("an old token still works after the password change")
	}
}

func TestMissionContentsNeedAFileTheCallerCanSee(t *testing.T) {
	s := newTestServer(t, nil)
	bob := missionCaller(t, s, "bob")
	s.dir.EnsureGroup("Red", "", false)
	hash := storeTestFile(t, s, "", "red group file", "admin", "Red").Hash
	bob("PUT", "/Marti/api/missions/mine?creatorUid=B", "", "")
	if st, _ := bob("PUT", "/Marti/api/missions/mine/contents?creatorUid=B", `{"hashes":["`+hash+`"]}`, ""); st < 300 {
		t.Fatal("a hidden file was added to a mission")
	}
}

func TestIdleBuiltInMissionsDoNotExpire(t *testing.T) {
	s := newTestServer(t, func(c *Config) { c.Retention.MissionDays = 1 })
	s.ensureExCheckTemplates()
	s.ensureSystemMission("idle", "", nil)
	for _, name := range []string{exTemplates, "idle"} {
		s.missions.Update(name, func(m *Mission) error {
			m.Created, m.Changes = time.Now().Add(-72*time.Hour), nil
			return nil
		})
	}
	s.expireMissions()
	if _, ok := s.missions.Get(exTemplates); !ok {
		t.Error("the checklist template mission expired")
	}
	if _, ok := s.missions.Get("idle"); ok {
		t.Error("an idle mission did not expire")
	}
}

func TestChangingAMissingLogEntryIsAnError(t *testing.T) {
	s := newTestServer(t, nil)
	alice := missionCaller(t, s, "alice")
	alice("PUT", "/Marti/api/missions/ops?creatorUid=A", "", "")
	if st, _ := alice("PUT", "/Marti/api/missions/logs/entries?creatorUid=A", `{"id":"none","content":"x","missionNames":["ops"]}`, ""); st != http.StatusNotFound {
		t.Fatalf("changing a missing log entry: %d", st)
	}
}

func (m *Mission) sub(clientUID string) *MissionSub {
	for i := range m.Subs {
		if m.Subs[i].ClientUID == clientUID {
			return &m.Subs[i]
		}
	}
	return nil
}
