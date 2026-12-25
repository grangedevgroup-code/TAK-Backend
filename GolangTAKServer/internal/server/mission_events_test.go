package server

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/cot"
)

func missionEventTo(t *testing.T, s *Server, from *Client, e *cot.Event, missions ...string) {
	t.Helper()
	var to []cot.Dest
	for _, name := range missions {
		to = append(to, cot.Dest{Mission: name})
	}
	s.onMissionCoT(NewMessage(e, from, from.InMask()), to)
}

func sharedMission(t *testing.T, s *Server, name string) Mission {
	t.Helper()
	m, ok := s.missions.Get(name)
	if !ok {
		t.Fatalf("the mission %s is gone", name)
	}
	return m
}

func TestDevicesAddChangeAndRemoveMissionObjects(t *testing.T) {
	s := newTestServer(t, nil)
	mate := addMember(t, s, "mate", "Blue")
	addMember(t, s, "blue", "Blue")
	testMission(t, s, "alpha", "public", "Blue")
	blue, watcher := signedInDevice(t, s, "blue", "B-1", "BLUE"), signedInDevice(t, s, "mate", "M-1", "MATE")
	runCalls(t, s, mate, []apiCall{{"PUT", "/Marti/api/missions/alpha/subscription?uid=M-1", "", 201, "token"}})
	drain(watcher, 50*time.Millisecond)

	missionEventTo(t, s, blue, testEvent(t, "OBJECT-1", "FIRST"), "no-such-mission", "alpha")
	missionEventTo(t, s, blue, testEvent(t, "OBJECT-1", "SECOND"), "alpha")
	if m := sharedMission(t, s, "alpha"); len(m.Items) != 1 || m.Items[0].Callsign != "SECOND" || len(m.Changes) != 1 {
		t.Errorf("the mission holds %+v with %d changes", m.Items, len(m.Changes))
	}
	chat := cot.Chat("B-1", "BLUE", "alpha", "alpha", "to the team", nil)
	missionEventTo(t, s, blue, chat, "alpha")
	got := drain(watcher, 300*time.Millisecond)
	if !got["OBJECT-1"] || !got[chat.UID] || len(got) < 3 {
		t.Errorf("the subscriber received %v", got)
	}

	gone := cot.New("DELETE-1", "t-x-d-d", "h-g-i-g-o", time.Minute)
	for _, uid := range []string{"NEVER-THERE", "OBJECT-1"} {
		gone.Detail.AddNew("link", "uid", uid, "relation", "none", "type", "none")
	}
	missionEventTo(t, s, blue, gone, "alpha")
	m := sharedMission(t, s, "alpha")
	if _, stored := s.missions.CoT("alpha", "OBJECT-1"); stored || len(m.Items) != 0 || len(m.Changes) != 2 || m.Changes[1].Type != "REMOVE_CONTENT" {
		t.Errorf("after the removal the mission holds %+v and %+v", m.Items, m.Changes)
	}
	if got := drain(watcher, 300*time.Millisecond); !got["DELETE-1"] || len(got) < 2 {
		t.Errorf("the subscriber heard only %v of the removal", got)
	}
}

func TestOnlyWritersChangeAMissionFromTheirDevice(t *testing.T) {
	s := newTestServer(t, nil)
	adminHeaders(t, s)
	addMember(t, s, "blue", "Blue")
	addMember(t, s, "red", "Red")
	for name, change := range map[string]func(*Mission){
		"viewing": func(m *Mission) { m.DefaultRole = RoleReadOnly },
		"invited": func(m *Mission) { m.InviteOnly = true },
		"open":    func(*Mission) {},
	} {
		testMission(t, s, name, "public", "Blue")
		if _, err := s.missions.Update(name, func(m *Mission) error { change(m); return nil }); err != nil {
			t.Fatal(err)
		}
	}
	devices := map[string]*Client{"blue": signedInDevice(t, s, "blue", "B-1", "BLUE"), "red": signedInDevice(t, s, "red", "R-1", "RED"), "boss": signedInDevice(t, s, "boss", "C-1", "BOSS")}
	for user, device := range devices {
		missionEventTo(t, s, device, testEvent(t, "FROM-"+user, user), "viewing", "invited", "open")
	}
	for name, writers := range map[string]string{"viewing": "FROM-boss", "invited": "FROM-boss", "open": "FROM-blue FROM-boss"} {
		m := sharedMission(t, s, name)
		for user := range devices {
			if got, want := m.item("FROM-"+user) != nil, strings.Contains(writers, "FROM-"+user); got != want {
				t.Errorf("%s changed the %s mission: %v, want %v", user, name, got, want)
			}
		}
	}
	if _, err := s.UpdateConfig(func(c *Config) error { c.MissionPolicy.StrictUIDMembership = true; return nil }); err != nil {
		t.Fatal(err)
	}
	missionEventTo(t, s, devices["blue"], testEvent(t, "LATER", "blue"), "open")
	if m := sharedMission(t, s, "open"); m.item("LATER") != nil {
		t.Error("someone who is not a member changed the mission while membership is strict")
	}
}

func TestMissionPackagesAndPolicies(t *testing.T) {
	s := newTestServer(t, func(c *Config) {
		c.MissionPolicy.DeleteRequiresOwner = true
		c.MissionPolicy.AllowGroupChange = true
	})
	admin := adminHeaders(t, s)
	blue := addMember(t, s, "blue", "Blue")
	if _, err := s.dir.EnsureGroup("Green", "", false); err != nil {
		t.Fatal(err)
	}
	const alpha = "/Marti/api/missions/alpha"
	runCalls(t, s, blue, []apiCall{
		{"PUT", alpha + "?creatorUid=B-1&group=Blue", "", 201, "alpha"},
		{"PUT", alpha + "/contents/missionpackage?creatorUid=B-1", "package bytes", 200, "alpha.zip"},
		{"GET", alpha + "/changes", "", 200, "ADD_CONTENT"},
		{"GET", alpha + "/keywords", "", 200, ""},
		{"PUT", "/Marti/api/missions/citrap/subscription?uid=B-1", "", 201, "token"},
		{"GET", "/Marti/api/missions/citrap", "", 200, "Reports"},
		{"POST", alpha + "/externaldata?creatorUid=B-1", `{"id":"E-1","name":"first"}`, 200, "E-1"},
		{"POST", alpha + "/externaldata?creatorUid=B-1", `{"id":"E-1","name":"second"}`, 200, "second"},
		{"POST", alpha + "/externaldata?creatorUid=B-1", `null`, 400, "expected a JSON object"},
	})
	m := sharedMission(t, s, "alpha")
	if len(m.Contents) != 1 || len(m.ExternalData) != 1 {
		t.Fatalf("the mission holds %+v and %+v", m.Contents, m.ExternalData)
	}
	if res, ok := s.res.Get(m.Contents[0].UID); !ok || !res.Package || res.Submitter != "blue" || res.Groups[0] != "Blue" {
		t.Errorf("the package is stored as %+v", res)
	}
	runCalls(t, s, admin, []apiCall{{"PUT", alpha + "?creatorUid=C-1&group=Green", "", 200, "alpha"}})
	if m := sharedMission(t, s, "alpha"); len(m.Groups) != 1 || m.Groups[0] != "Green" {
		t.Errorf("the mission's groups are %v", m.Groups)
	}
	runCalls(t, s, blue, []apiCall{{"GET", alpha, "", 403, "not in a group"}, {"DELETE", alpha, "", 403, "not in a group"}})
	runCalls(t, s, admin, []apiCall{{"DELETE", alpha + "?deepDelete=true", "", 200, "alpha"}})
	if _, ok := s.res.Get(m.Contents[0].UID); ok {
		t.Error("the mission's package outlived it")
	}
}

func TestInvitationsMatchTheDeviceOrThePerson(t *testing.T) {
	s := newTestServer(t, nil)
	users := map[string]map[string]string{"blue": addMember(t, s, "blue", "Blue"), "red": addMember(t, s, "red", "Red")}
	testMission(t, s, "alpha", "public", "Blue")
	s.devices.Seen(signedInDevice(t, s, "blue", "B-1", "Medic"), "connected")
	s.devices.Seen(signedInDevice(t, s, "red", "R-1", "Scout"), "connected")
	for _, invite := range []MissionInvite{
		{Type: "clientUid", Invitee: "B-1"}, {Type: "clientUid", Invitee: "B-1", Username: "blue"}, {Type: "callsign", Invitee: "medic"},
		{Type: "userName", Invitee: "Blue"}, {Type: "group", Invitee: "Blue"},
	} {
		for uid, user := range map[string]string{"B-1": "blue", "R-1": "red"} {
			id, err := s.dir.Identity(user, KindTLS)
			if err != nil {
				t.Fatal(err)
			}
			if got := s.inviteMatches(invite, uid, id); got != (user == "blue") {
				t.Errorf("an invitation for %s %s matches %s: %v", invite.Type, invite.Invitee, user, got)
			}
		}
	}
	id, _ := s.dir.Identity("blue", KindTLS)
	for _, invite := range []MissionInvite{{Type: "team", Invitee: "No Team"}, {Type: "planet", Invitee: "B-1"}, {Type: "callsign", Invitee: ""}} {
		if s.inviteMatches(invite, "B-1", id) {
			t.Errorf("an invitation for %s %q matches", invite.Type, invite.Invitee)
		}
	}
	status, _ := doReq(t, http.DefaultClient, http.MethodGet, plainURL(s, "/Marti/api/missions/all/invitations?clientUid=B-1"), nil, users["red"])
	if status != http.StatusOK {
		t.Errorf("reading invitations gave %d", status)
	}
}

func TestRoleChangesNeedAKnownRole(t *testing.T) {
	s := newTestServer(t, nil)
	owner := addMember(t, s, "owner", "Blue")
	addMember(t, s, "mate", "Blue")
	testMission(t, s, "roles", "public", "Blue")
	if _, err := s.missions.Update("roles", func(m *Mission) error {
		m.Subs = []MissionSub{{ClientUID: "O-1", Username: "owner", Role: RoleOwner}, {ClientUID: "M-1", Username: "mate", Role: RoleReadOnly}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	path := "/Marti/api/missions/roles/subscription?creatorUid=O-1"
	runCalls(t, s, owner, []apiCall{
		{"POST", path, `[1]`, 400, "expected a JSON list"},
		{"POST", path, `[{"clientUid":"M-1"}]`, 400, "invalid role for M-1"},
		{"POST", path, `[{"username":"mate","role":" "}]`, 400, "invalid role for mate"},
		{"POST", path, `[{"clientUid":"M-1","role":{"type":"KING"}}]`, 400, "invalid role for M-1"},
		{"GET", "/Marti/api/missions/roles/role?uid=M-1", "", 200, ""},
	})
	m, _ := s.missions.Get("roles")
	if m.Subs[1].Role != RoleReadOnly {
		t.Errorf("a refused change made the member %s", m.Subs[1].Role)
	}
	runCalls(t, s, owner, []apiCall{{"POST", path, `[{"username":"mate","role":"MISSION_SUBSCRIBER"}]`, 200, ""}})
	if m, _ = s.missions.Get("roles"); m.Subs[1].Role != RoleSubscriber {
		t.Errorf("the member is %s after the change", m.Subs[1].Role)
	}
}
