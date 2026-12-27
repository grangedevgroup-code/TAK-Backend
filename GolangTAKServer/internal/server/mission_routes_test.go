package server

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/cot"
)

const (
	missionsPath = "/Marti/api/missions"
	opsPath      = missionsPath + "/ops"
	secretSpot   = "61.5"
)

// opsMission creates the mission ops in the group Red as ruth's device R.
func opsMission(t *testing.T, s *Server) (red, blue map[string]string) {
	t.Helper()
	red, blue = redAndBlue(t, s)
	runCalls(t, s, red, []apiCall{{"PUT", opsPath + "?creatorUid=R", "", 201, `"name":"ops"`}})
	return red, blue
}

func savedMission(t *testing.T, s *Server, name string) Mission {
	t.Helper()
	m, ok := s.missions.Get(name)
	if !ok {
		t.Fatalf("the mission %s is gone", name)
	}
	return m
}

// publishMarker puts an object on the map that only one group receives.
func publishMarker(t *testing.T, s *Server, uid, group string) {
	t.Helper()
	e := cot.New(uid, "a-h-G", "h-e", time.Hour)
	e.Point = cot.Point{Lat: 61.5, Lon: 24.5, Ce: 1, Le: 1}
	e.Detail.AddNew("contact", "callsign", "Target")
	e.Detail.AddNew("usericon", "iconsetpath", "icons/target.png")
	e.Detail.AddNew("color", "argb", "-65536")
	s.hub.Publish(NewMessage(e, nil, s.dir.Mask([]string{group})))
	if s.hub.CachedEvent(uid, anyMessage) == nil {
		t.Fatalf("%s is not on the map", uid)
	}
}

func TestAnObjectIDDoesNotRevealAnotherGroupsObject(t *testing.T) {
	s := newTestServer(t, nil)
	red, blue := redAndBlue(t, s)
	publishMarker(t, s, "hidden", "Red")
	mine := missionsPath + "/mine"
	runCalls(t, s, blue, []apiCall{
		{"PUT", mine + "?creatorUid=B", "", 201, ""},
		{"PUT", mine + "/contents?creatorUid=B", `{"uids":["hidden"]}`, 200, `"data":"hidden"`},
	})
	for _, page := range []string{mine, mine + "/changes", mine + "/cot", mine + "/kml", mine + "/archive", "/Marti/GetCotData?uid=hidden"} {
		_, b := doReq(t, http.DefaultClient, "GET", plainURL(s, page), nil, blue)
		if strings.Contains(string(b), secretSpot) || strings.Contains(string(b), "Target") {
			t.Errorf("%s shows an object of another group: %.300s", page, b)
		}
	}
	if x, ok := s.missions.CoT("mine", "hidden"); ok {
		t.Errorf("a hidden object was saved in the mission: %s", x)
	}
	runCalls(t, s, red, []apiCall{
		{"PUT", missionsPath + "/theirs?creatorUid=R", "", 201, ""},
		{"PUT", missionsPath + "/theirs/contents?creatorUid=R", `{"uids":["hidden"]}`, 200, `"iconsetPath":"icons/target.png"`},
		{"GET", missionsPath + "/theirs/cot", "", 200, secretSpot},
		{"GET", missionsPath + "/theirs/kml", "", 200, "24.5,61.5"},
	})
}

func TestCancelingAnUnknownAlertDoesNotRevealAPosition(t *testing.T) {
	s := newTestServer(t, nil)
	_, blue := redAndBlue(t, s)
	publishMarker(t, s, "hidden", "Red")
	api := "http://127.0.0.1:" + itoa(s.Config().Ports.API)
	doReq(t, http.DefaultClient, "DELETE", api+"/ManageEmergency/deleteEmergency", strings.NewReader(`{"uid":"hidden"}`), blue)
	id, err := s.dir.Identity("ben", KindTLS)
	if err != nil {
		t.Fatal(err)
	}
	if m := s.visibleEvent(id, "hidden"); m != nil && m.Event.Point.Lat == 61.5 {
		t.Error("the cancel message carries another group's position")
	}
}

func TestAFederateCannotPullAnotherGroupsObjectIntoAMission(t *testing.T) {
	s := newTestServer(t, nil)
	testMission(t, s, "Shared", "public", "Blue")
	if _, err := s.dir.EnsureGroup("Red", "", false); err != nil {
		t.Fatal(err)
	}
	publishMarker(t, s, "hidden", "Red")
	publishMarker(t, s, "shown", "Blue")
	c := testFederate(t, s, "Blue")
	update := rolMissionUpdate{MissionName: "Shared", ChangeType: "ADD_CONTENT", CreatorUID: "F"}
	update.Content.UIDs = []string{"hidden", "shown"}
	if !s.rolMissionContent(c, update, []string{"Blue"}, "partner") {
		t.Fatal("the change was refused")
	}
	m := savedMission(t, s, "Shared")
	if it := m.item("hidden"); it == nil || it.Lat != 0 || it.Callsign != "" {
		t.Errorf("the mission shows a hidden object: %+v", it)
	}
	if it := m.item("shown"); it == nil || it.Callsign != "Target" {
		t.Errorf("a shared object lost its details: %+v", it)
	}
	if _, ok := s.missions.CoT("Shared", "hidden"); ok {
		t.Error("a hidden object was saved in the mission")
	}
}

func TestReadingAMissionPageNeverChangesIt(t *testing.T) {
	s := newTestServer(t, nil)
	red, _ := opsMission(t, s)
	runCalls(t, s, red, []apiCall{
		{"PUT", missionsPath + "/base?creatorUid=R", "", 201, ""},
		{"PUT", opsPath + "/keywords", `["alpha"]`, 200, `"alpha"`},
		{"PUT", opsPath + "/parent/base", "", 200, ""},
		{"POST", opsPath + "/externaldata", `{"id":"x","name":"Weather"}`, 200, "Weather"},
		{"GET", opsPath + "/keywords", "", 200, `["alpha"]`},
	})
	before := savedMission(t, s, "ops")
	for _, page := range []string{
		"/keywords", "/keywords/alpha", "/password", "/password?password=x", "/expiration?expiration=5", "/invite/group/Blue",
		"/parent/base", "/parent/guid/none", "/externaldata", "/externaldata/x", "/contents", "/role?clientUid=R", "/subscription?uid=R",
	} {
		for _, method := range []string{"GET", "HEAD"} {
			doReq(t, http.DefaultClient, method, plainURL(s, opsPath+page), nil, red)
		}
	}
	after := savedMission(t, s, "ops")
	same := slices.Equal(before.Keywords, after.Keywords) && before.PasswordHash == after.PasswordHash && before.Expiration == after.Expiration &&
		len(before.Invites) == len(after.Invites) && before.Parent == after.Parent && len(before.ExternalData) == len(after.ExternalData) &&
		len(before.Changes) == len(after.Changes)
	if !same {
		t.Errorf("reading changed the mission from %+v to %+v", before, after)
	}
}

func TestMissionSettingsAreSavedAndChecked(t *testing.T) {
	s := newTestServer(t, nil)
	red, blue := opsMission(t, s)
	runCalls(t, s, red, []apiCall{
		{"PUT", missionsPath + "/%20", "", 400, "invalid mission name"},
		{"PUT", missionsPath + "/x?group=None", "", 404, "group not found"},
		{"PUT", missionsPath + "/x?group=Blue", "", 403, "not a member"},
		{"PUT", opsPath + "?creatorUid=R&description=Search&chatRoom=Room&baseLayer=Topo&bbox=1,2,3,4&path=a/b&classification=Open&tool=public" +
			"&defaultRole=MISSION_READONLY_SUBSCRIBER&inviteOnly=false&expiration=4102444800&keywords=a,b", "", 200, `"baseLayer":"Topo"`},
		{"GET", opsPath, "", 200, `"expiration":4102444800`},
		{"GET", missionsPath + "?tool=other", "", 200, `"data":[]`},
		{"DELETE", opsPath + "/keywords/a", "", 200, `"keywords":["b"]`},
		{"DELETE", opsPath + "/keywords", "", 200, `"keywords":[]`},
		{"PUT", opsPath + "/keywords", "{", 400, "list of keywords"},
		{"PUT", opsPath + "/expiration?expiration=soon", "", 400, "seconds since 1970"},
		{"PUT", opsPath + "/expiration?expiration=-1", "", 200, ""},
		{"PUT", opsPath + "/password", "", 400, "password is required"},
		{"PUT", opsPath + "/password?password=Secret-2026", "", 200, ""},
		{"GET", missionsPath + "?tool=public", "", 200, `"type":"Mission"`},
		{"GET", missionsPath + "?passwordProtected=true", "", 200, `"name":"ops"`},
		{"DELETE", opsPath + "/password", "", 200, ""},
		{"POST", opsPath + "/externaldata", "[", 400, "expected JSON"},
		{"POST", opsPath + "/externaldata", "null", 400, "JSON object"},
		{"POST", opsPath + "/externaldata", `{"id":7,"name":"First"}`, 200, "First"},
		{"POST", opsPath + "/externaldata", `{"id":7,"name":"Second"}`, 200, "Second"},
		{"DELETE", opsPath + "/externaldata/7", "", 200, `"externalData":[]`},
	})
	m := savedMission(t, s, "ops")
	if m.PasswordHash != "" || m.Expiration != -1 || m.DefaultRole != RoleReadOnly || m.ChatRoom != "Room" || m.BBox != "1,2,3,4" {
		t.Errorf("saved mission: %+v", m)
	}
	runCalls(t, s, blue, []apiCall{{"PUT", opsPath + "?description=Taken", "", 403, "only the mission owner"}})
}

func TestReadOnlyMembersCannotChangeAMission(t *testing.T) {
	s := newTestServer(t, nil)
	opsMission(t, s)
	if _, err := s.dir.AddUser("rae", "password-rae", false, []string{"Red"}); err != nil {
		t.Fatal(err)
	}
	runCalls(t, s, basicAuth("ruth", "password-ruth"), []apiCall{{"PUT", opsPath + "?creatorUid=R&defaultRole=MISSION_READONLY_SUBSCRIBER", "", 200, ""},
		{"POST", missionsPath + "/logs/entries", `{"id":"L1","missionNames":["ops"],"content":"start"}`, 201, ""}})
	refused := "does not allow"
	runCalls(t, s, basicAuth("rae", "password-rae"), []apiCall{
		{"GET", opsPath + "/role", "", 200, RoleReadOnly},
		{"DELETE", opsPath, "", 403, refused},
		{"PUT", opsPath + "/contents", `{"uids":["x"]}`, 403, refused},
		{"DELETE", opsPath + "/contents?uid=x", "", 403, refused},
		{"PUT", opsPath + "/contents/missionpackage", "", 403, refused},
		{"PUT", opsPath + "/keywords", `["x"]`, 403, refused},
		{"PUT", opsPath + "/password?password=x", "", 403, refused},
		{"PUT", opsPath + "/expiration?expiration=1", "", 403, refused},
		{"PUT", opsPath + "/role?clientUid=R&role=" + RoleOwner, "", 403, refused},
		{"PUT", opsPath + "/invite/group/Red", "", 403, refused},
		{"DELETE", opsPath + "/invite/group/Red", "", 403, refused},
		{"PUT", opsPath + "/parent/ops", "", 403, refused},
		{"POST", opsPath + "/externaldata", "{}", 403, refused},
		{"POST", missionsPath + "/logs/entries", `{"missionNames":["ops"],"content":"no"}`, 403, refused},
		{"DELETE", missionsPath + "/logs/entries/L1", "", 403, refused},
		{"GET", missionsPath + "/logs/entries/L1", "", 200, "start"},
	})
	runCalls(t, s, basicAuth("ben", "password-ben"), []apiCall{
		{"GET", opsPath, "", 403, "not in a group"},
		{"DELETE", opsPath, "", 403, "not in a group"},
		{"GET", missionsPath + "/logs/entries/L1", "", 404, "not found"},
		{"DELETE", missionsPath + "/logs/entries/L1", "", 404, "not found"},
		{"GET", missionsPath + "/all/logs", "", 200, `"data":[]`},
		{"GET", missionsPath + "/all/subscriptions", "", 200, `"data":[]`},
	})
}

func TestALogEntryIsSavedInEveryMissionOrInNone(t *testing.T) {
	s := newTestServer(t, nil)
	red, _ := opsMission(t, s)
	entries := missionsPath + "/logs/entries"
	runCalls(t, s, red, []apiCall{
		{"PUT", missionsPath + "/second?creatorUid=R", "", 201, ""},
		{"POST", entries, "{", 400, "expected a log entry"},
		{"POST", entries, `{"missionNames":[]}`, 400, "expected a log entry"},
		{"POST", entries, `{"missionNames":["ops","missing"],"content":"half"}`, 404, "mission not found: missing"},
	})
	if logs := savedMission(t, s, "ops").Logs; len(logs) != 0 {
		t.Errorf("a refused entry was saved: %+v", logs)
	}
	runCalls(t, s, red, []apiCall{
		{"POST", entries, `{"id":"both","missionNames":["ops","second"],"content":"seen","dtg":"2026-01-02T03:04:05Z"}`, 201, "2026-01-02T03:04:05"},
		{"POST", entries, `{"id":"one","missionNames":["ops"],"content":"only here"}`, 201, ""},
		{"PUT", entries, `{"id":"one","missionNames":["ops","second"],"content":"half"}`, 404, "not found in second"},
		{"GET", entries + "/one", "", 200, "only here"},
		{"PUT", entries, `{"id":"both","missionNames":["ops","second"],"content":"edited","keywords":["k"],"dtg":"2026-02-02T03:04:05Z"}`, 200, "2026-02-02"},
		{"GET", opsPath + "/log", "", 200, "edited"},
		{"GET", missionsPath + "/second?logs=true", "", 200, "edited"},
		{"DELETE", entries + "/both", "", 200, ""},
		{"DELETE", entries + "/both", "", 404, "not found"},
		{"GET", missionsPath + "/all/logs", "", 200, "only here"},
	})
}

func TestSomeoneElsesCopyOfALogIDDoesNotBlockDeletingIt(t *testing.T) {
	s := newTestServer(t, nil)
	red, _ := opsMission(t, s)
	testMission(t, s, "aaa", "public", "Red")
	if _, err := s.missions.Update("aaa", func(m *Mission) error { m.DefaultRole = RoleReadOnly; return nil }); err != nil {
		t.Fatal(err)
	}
	runCalls(t, s, red, []apiCall{
		{"POST", missionsPath + "/logs/entries", `{"id":"entry","missionNames":["ops"],"content":"mine"}`, 201, ""},
		{"DELETE", missionsPath + "/logs/entries/entry", "", 200, ""},
		{"DELETE", missionsPath + "/logs/entries/entry", "", 403, "does not allow"},
	})
	if len(savedMission(t, s, "ops").Logs) != 0 || len(savedMission(t, s, "aaa").Logs) != 1 {
		t.Error("the wrong log entry was deleted")
	}
}

func TestMissionMembersAreInvitedAndRemoved(t *testing.T) {
	s := newTestServer(t, nil)
	red, _ := opsMission(t, s)
	for _, name := range []string{"rae", "roy"} {
		if _, err := s.dir.AddUser(name, "password-"+name, false, []string{"Red"}); err != nil {
			t.Fatal(err)
		}
	}
	signedInDevice(t, s, "rae", "RAE-1", "Rae")
	rae := basicAuth("rae", "password-rae")
	runCalls(t, s, red, []apiCall{
		{"PUT", opsPath + "?creatorUid=R&inviteOnly=true", "", 200, ""},
		{"PUT", opsPath + "/invite/pigeon/x", "", 400, "invalid invitation type"},
		{"POST", opsPath + "/invite", "{", 400, "list of invitations"},
		{"POST", opsPath + "/invite?creatorUid=R", `[{"type":"callsign","invitee":"Rae","role":{"type":"MISSION_SUBSCRIBER"}},{"type":"team","invitee":"None"},
			{"type":"username","invitee":"rae"},{"type":"clientUid","invitee":"RAE-1"},{"type":"group","invitee":"Green"}]`, 200, ""},
		{"GET", opsPath + "/invitations", "", 200, `"invitee":"Rae"`},
		{"DELETE", opsPath + "/invite/team/None", "", 200, ""},
		{"PUT", opsPath + "/role", "", 400, "clientUid is required"},
		{"PUT", opsPath + "/role?clientUid=RAE-1&role=king", "", 400, "invalid role"},
	})
	runCalls(t, s, basicAuth("roy", "password-roy"), []apiCall{{"PUT", opsPath + "/subscription?uid=ROY-1", "", 403, ""}})
	runCalls(t, s, rae, []apiCall{
		{"GET", opsPath + "/subscription?uid=RAE-1", "", 404, "not subscribed"},
		{"DELETE", opsPath + "/subscription?uid=RAE-1", "", 404, "not subscribed"},
		{"PUT", opsPath + "/subscription", "", 400, "uid is required"},
		{"GET", missionsPath + "/all/invitations?clientUid=RAE-1", "", 200, `"missionName":"ops"`},
		{"PUT", opsPath + "/subscription?uid=RAE-1&secago=60", "", 201, "missionChanges"},
		{"GET", opsPath + "/subscription?uid=RAE-1", "", 200, `"username":"rae"`},
		{"GET", opsPath + "/contacts", "", 200, `"callsign":"Rae"`},
		{"GET", opsPath + "/subscriptions", "", 200, `["R","RAE-1"]`},
		{"GET", opsPath + "/subscriptions/roles", "", 200, `"clientUid":"RAE-1"`},
		{"GET", missionsPath + "/all/subscriptions", "", 200, `"clientUid":"RAE-1"`},
		{"DELETE", opsPath + "/subscription?uid=RAE-1&disconnectOnly=true", "", 200, ""},
		{"GET", opsPath + "/subscription?uid=RAE-1", "", 200, ""},
	})
	runCalls(t, s, red, []apiCall{
		{"PUT", opsPath + "/role?clientUid=RAE-1&role=" + RoleReadOnly, "", 200, ""},
		{"PUT", opsPath + "/role?clientUid=ROY-1&role=" + RoleSubscriber, "", 200, ""},
	})
	runCalls(t, s, rae, []apiCall{{"GET", opsPath + "/role?uid=RAE-1", "", 200, RoleReadOnly}})
	runCalls(t, s, red, []apiCall{{"PUT", opsPath + "/role?clientUid=RAE-1", "", 200, ""}})
	runCalls(t, s, rae, []apiCall{{"GET", opsPath + "/subscription?uid=RAE-1", "", 404, "not subscribed"}})
	runCalls(t, s, basicAuth("roy", "password-roy"), []apiCall{
		{"PUT", opsPath + "/subscription?uid=ROY-1", "", 201, RoleSubscriber},
		{"DELETE", opsPath + "/subscription?uid=ROY-1", "", 200, ""},
	})
}

func TestMissionChangesAreListedAsTheOfficialServerListsThem(t *testing.T) {
	s := newTestServer(t, nil)
	red, _ := opsMission(t, s)
	file := storeTestFile(t, s, "plan", "the plan", "ruth", "Red")
	publishMarker(t, s, "marker", "Red")
	runCalls(t, s, red, []apiCall{
		{"PUT", opsPath + "/contents?creatorUid=R", `{"uids":["marker"]}`, 200, "marker"},
		{"PUT", opsPath + "/contents?creatorUid=R", `{"hashes":["` + file.Hash + `"]}`, 200, file.Hash},
		{"DELETE", opsPath + "/contents?creatorUid=R&hash=" + file.Hash, "", 200, ""},
		{"PUT", opsPath + "/keywords", `["one"]`, 200, ""},
	})
	type change struct {
		Type       string `json:"type"`
		ContentUID string `json:"contentUid"`
		Resource   struct {
			Hash string `json:"hash"`
		} `json:"contentResource"`
	}
	brief := func(list []change) []string {
		var out []string
		for _, c := range list {
			out = append(out, strings.TrimSpace(c.Type+" "+c.ContentUID+c.Resource.Hash))
		}
		return out
	}
	latest := []string{"REMOVE_CONTENT " + file.Hash, "ADD_CONTENT marker", "CREATE_MISSION"}
	everyStep := []string{"REMOVE_CONTENT " + file.Hash, "ADD_CONTENT " + file.Hash, "ADD_CONTENT marker", "CREATE_MISSION"}
	for query, want := range map[string][]string{"": latest, "?squashed=true": latest, "?squashed=false": everyStep} {
		var answer struct{ Data []change }
		_, body := doReq(t, http.DefaultClient, "GET", plainURL(s, opsPath+"/changes"+query), nil, red)
		if err := json.Unmarshal(body, &answer); err != nil || !slices.Equal(brief(answer.Data), want) {
			t.Errorf("changes%s: %v %v", query, brief(answer.Data), err)
		}
	}
	var whole struct {
		Data []struct {
			Changes []change `json:"missionChanges"`
		}
	}
	_, body := doReq(t, http.DefaultClient, "GET", plainURL(s, opsPath+"?changes=true"), nil, red)
	slices.Reverse(everyStep)
	if err := json.Unmarshal(body, &whole); err != nil || len(whole.Data) != 1 || !slices.Equal(brief(whole.Data[0].Changes), everyStep) {
		t.Errorf("the mission with its changes: %s %v", body, err)
	}
}

func TestMissionFilesObjectsAndParents(t *testing.T) {
	s := newTestServer(t, nil)
	red, _ := opsMission(t, s)
	file := storeTestFile(t, s, "plan", "the plan", "ruth", "Red")
	publishMarker(t, s, "marker", "Red")
	runCalls(t, s, red, []apiCall{
		{"PUT", opsPath + "/contents", "{", 400, "hashes and/or uids"},
		{"PUT", opsPath + "/contents", `{"hashes":["none"]}`, 404, "no file with hash"},
		{"PUT", opsPath + "/contents?creatorUid=R", `{"hashes":["` + file.Hash + `"],"uids":["marker"]}`, 200, file.Hash},
		{"PUT", opsPath + "/contents?creatorUid=R", `{"hashes":["` + file.Hash + `"],"uids":["marker"]}`, 200, file.Hash},
		{"DELETE", opsPath + "/contents?hash=none", "", 404, "content not found"},
		{"DELETE", opsPath + "/contents?uid=none", "", 404, "content not found"},
		{"DELETE", opsPath + "/contents?hash=" + file.Hash + "&uid=marker", "", 200, `"contents":[]`},
		{"GET", opsPath + "/changes?squashed=true", "", 200, "REMOVE_CONTENT"},
		{"GET", opsPath + "/changes?end=2001-01-01T00:00:00Z", "", 200, `"data":[]`},
		{"GET", opsPath + "?changes=true&start=2999-01-01T00:00:00Z", "", 200, `"missionChanges":[]`},
		{"PUT", opsPath + "/contents?creatorUid=R", `{"hashes":["` + file.Hash + `"]}`, 200, file.Hash},

		{"PUT", missionsPath + "/base?creatorUid=R", "", 201, ""},
		{"GET", opsPath + "/parent", "", 404, "no parent"},
		{"PUT", opsPath + "/parent/missing", "", 404, "parent mission not found"},
		{"PUT", opsPath + "/parent/OPS", "", 400, "its own parent"},
		{"PUT", opsPath + "/parent/base", "", 200, ""},
		{"GET", opsPath + "/parent", "", 200, `"name":"base"`},
		{"GET", missionsPath + "/base/children", "", 200, `"name":"ops"`},
		{"DELETE", missionsPath + "/base", "", 200, ""},
		{"GET", opsPath + "/parent", "", 404, "no parent"},
		{"DELETE", opsPath + "/parent", "", 200, ""},
		{"DELETE", opsPath + "?deepDelete=true", "", 200, `"name":"ops"`},
	})
	if _, ok := s.res.Get(file.UID); ok {
		t.Error("a deep delete kept the mission's file")
	}
}

func TestMissionObjectsArriveFromDevices(t *testing.T) {
	s := newTestServer(t, nil)
	red, _ := opsMission(t, s)
	device := signedInDevice(t, s, "ruth", "R", "Ruth")
	send := func(e *cot.Event) {
		s.onMissionCoT(NewMessage(e, device, device.InMask()), []cot.Dest{{Mission: "missing"}, {MissionGUID: "missing"}, {Mission: "ops"}})
	}
	marker := cot.New("marker", "a-h-G", "h-e", time.Hour)
	marker.Point = cot.Point{Lat: 1, Lon: 2}
	send(marker)
	marker.Point.Lat = 3
	send(marker)
	m := savedMission(t, s, "ops")
	if it := m.item("marker"); it == nil || it.Lat != 3 || len(m.Items) != 1 {
		t.Fatalf("mission objects: %+v", m.Items)
	}
	runCalls(t, s, red, []apiCall{{"GET", opsPath + "/cot", "", 200, `uid="marker"`}})
	send(cot.DeleteFor("marker", "a-h-G"))
	send(cot.DeleteFor("marker", "a-h-G"))
	if m = savedMission(t, s, "ops"); len(m.Items) != 0 {
		t.Errorf("a deleted object is still in the mission: %+v", m.Items)
	}
	if _, ok := s.missions.CoT("ops", "marker"); ok {
		t.Error("the saved copy of a deleted object is still there")
	}
}

func TestMissionChangesReportAFullDisk(t *testing.T) {
	s := newTestServer(t, nil)
	red, _ := opsMission(t, s)
	runCalls(t, s, red, []apiCall{
		{"PUT", missionsPath + "/base?creatorUid=R", "", 201, ""},
		{"PUT", opsPath + "/contents?creatorUid=R", `{"uids":["old"]}`, 200, ""},
		{"POST", missionsPath + "/logs/entries", `{"id":"L1","missionNames":["ops"],"content":"start"}`, 201, ""},
		{"PUT", opsPath + "/subscription?uid=R2", "", 201, ""},
	})
	breakStorage(t, s)
	entries := missionsPath + "/logs/entries"
	runCalls(t, s, red, []apiCall{
		{"PUT", missionsPath + "/new?creatorUid=R", "", 500, ""},
		{"PUT", opsPath + "/contents?creatorUid=R", `{"uids":["new"]}`, 500, ""},
		{"DELETE", opsPath + "/contents?uid=old", "", 500, "could not save"},
		{"PUT", opsPath + "/subscription?uid=R3", "", 500, ""},
		{"DELETE", opsPath + "/subscription?uid=R2", "", 500, "could not save"},
		{"PUT", opsPath + "/role?clientUid=R9&role=" + RoleSubscriber, "", 500, ""},
		{"PUT", opsPath + "/keywords", `["k"]`, 500, "could not save"},
		{"PUT", opsPath + "/password?password=x", "", 500, "could not save"},
		{"PUT", opsPath + "/expiration?expiration=4102444800", "", 500, "could not save"},
		{"PUT", opsPath + "/invite/group/Red", "", 500, "could not save"},
		{"DELETE", opsPath + "/invite/group/Red", "", 500, "could not save"},
		{"PUT", opsPath + "/parent/base", "", 500, "could not save"},
		{"POST", opsPath + "/externaldata", `{"id":"x"}`, 500, "could not save"},
		{"POST", entries, `{"missionNames":["ops"],"content":"new"}`, 500, "could not save"},
		{"PUT", entries, `{"id":"L1","missionNames":["ops"],"content":"edit"}`, 500, "could not save"},
		{"DELETE", entries + "/L1", "", 500, "could not save"},
		{"DELETE", opsPath, "", 500, ""},
	})
}
