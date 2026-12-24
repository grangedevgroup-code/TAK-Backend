package server

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/cot"
)

// signedInDevice is a connected device that reported this uid and callsign.
func signedInDevice(t *testing.T, s *Server, user, uid, callsign string) *Client {
	t.Helper()
	id, err := s.dir.Identity(user, KindTLS)
	if err != nil {
		t.Fatal(err)
	}
	c := s.hub.NewClient(KindTLS, "192.0.2.10:1", id)
	s.hub.Add(c)
	e, err := cot.Parse([]byte(saXML(uid, callsign, 1, 1)))
	if err != nil {
		t.Fatal(err)
	}
	s.hub.Identify(c, NewMessage(e, c, c.InMask()))
	return c
}

func TestADeviceCannotTakeAnotherUsersCallsign(t *testing.T) {
	s := newTestServer(t, nil)
	missionCaller(t, s, "alice")
	missionCaller(t, s, "bob")
	alice := signedInDevice(t, s, "alice", "A", "Medic")
	signedInDevice(t, s, "bob", "B", "Medic")
	if s.hub.ByCallsign("Medic") != alice {
		t.Error("messages for Medic now go to another user")
	}
}

func TestStoredChatWaitsForItsRecipient(t *testing.T) {
	s := newTestServer(t, nil)
	missionCaller(t, s, "alice")
	missionCaller(t, s, "bob")
	if err := s.chats.db.Put("c", StoredChat{
		ID: "c", UID: "A", User: "alice", XML: saXML("X", "Sender", 1, 1), Expires: time.Now().Add(time.Hour),
	}); err != nil {
		t.Fatal(err)
	}
	s.deliverStored(signedInDevice(t, s, "bob", "A", "Alice"))
	if _, waiting := s.chats.db.Get("c"); !waiting {
		t.Error("another user collected the message")
	}
}

func TestAVideoFeedCannotBeReplacedByAnotherUser(t *testing.T) {
	s := newTestServer(t, nil)
	alice, bob := missionCaller(t, s, "alice"), missionCaller(t, s, "bob")
	feed := func(host string) string {
		return `{"videoConnections":[{"uuid":"cam","alias":"Gate","feeds":[{"url":"rtsp://` + host + `/live"}]}]}`
	}
	if st, b := alice("POST", "/Marti/api/video", feed("first.example"), ""); st != http.StatusOK {
		t.Fatalf("save: %d %s", st, b)
	}
	if st, _ := bob("POST", "/Marti/api/video", feed("other.example"), ""); st != http.StatusForbidden {
		t.Errorf("another user replaced the feed: %d", st)
	}
	bob("POST", "/Marti/vcm", "<feed><uid>cam</uid><address>other.example</address></feed>", "")
	bob("POST", "/Marti/vcu?uuid=cam&address=other.example", "", "")
	if f, _ := s.videos.Get("cam"); f.Address != "first.example" {
		t.Errorf("the feed now points to %s", f.Address)
	}
}

func TestOnlyTheSenderCancelsAnAlert(t *testing.T) {
	s := newTestServer(t, nil)
	missionCaller(t, s, "alice")
	bob := missionCaller(t, s, "bob")
	source := signedInDevice(t, s, "alice", "A", "Medic")
	alert := cot.New("A-9-1-1", "b-a-o-tbl", "h-e", time.Minute)
	alert.Detail.AddNew("emergency", "type", "911 Alert").Text = "Medic"
	s.hub.Publish(NewMessage(alert, source, source.InMask()))
	if len(s.hub.Emergencies()) != 1 {
		t.Fatal("the alert is not active")
	}
	bob("GET", "/Marti/api/repeater/remove/A-9-1-1", "", "")
	bob("DELETE", "/Marti/api/repeater/remove/A-9-1-1", "", "")
	if len(s.hub.Emergencies()) != 1 {
		t.Error("another user cancelled the alert")
	}
}

func checklistXML(uid, task, name string) string {
	return `<checklist><checklistDetails><uid>` + uid + `</uid><name>` + name + `</name></checklistDetails>` +
		`<checklistColumns><checklistColumn><columnName>Step</columnName></checklistColumn></checklistColumns>` +
		`<checklistTasks><checklistTask><uid>` + task + `</uid><number>0</number><value>` + name + `</value></checklistTask></checklistTasks></checklist>`
}

func TestChecklistFilesStayWithTheirAuthors(t *testing.T) {
	s := newTestServer(t, nil)
	alice, bob := missionCaller(t, s, "alice"), missionCaller(t, s, "bob")
	if st, b := alice("POST", "/Marti/api/excheck/checklist?clientUid=A", checklistXML("list", "task", "Mine"), ""); st != http.StatusOK {
		t.Fatalf("create: %d %s", st, b)
	}
	alice("POST", "/Marti/sync/upload?uid=plan&name=plan.txt", "private plan", "")
	bob("POST", "/Marti/api/excheck/template?clientUid=B", checklistXML("plan", "x", "Forged"), "")
	bob("POST", "/Marti/api/excheck/checklist?clientUid=B", checklistXML("other", "plan", "Forged"), "")
	bob("POST", "/Marti/api/excheck/checklist?clientUid=B", checklistXML("third", "task", "Forged"), "")
	if got := fileContent(t, s, "plan"); got != "private plan" {
		t.Errorf("a checklist replaced a file with %q", got)
	}
	if got := fileContent(t, s, "task"); strings.Contains(got, "Forged") {
		t.Error("a new checklist replaced a task of another one")
	}
	if st, b := bob("PUT", "/Marti/api/excheck/checklist/list/task/task?clientUid=B", `<checklistTask><uid>task</uid><status>Complete</status></checklistTask>`, ""); st != http.StatusOK {
		t.Errorf("a team member could not complete a task: %d %s", st, b)
	}
}

func TestLinkingAChecklistKeepsItsColumns(t *testing.T) {
	s := newTestServer(t, nil)
	alice := missionCaller(t, s, "alice")
	alice("POST", "/Marti/api/excheck/checklist?clientUid=A", checklistXML("list", "task", "Mine"), "")
	alice("PUT", "/Marti/api/missions/ops?creatorUid=A", "", "")
	if st, b := alice("PUT", "/Marti/api/excheck/checklist/list/mission/ops?clientUid=A", "", ""); st != http.StatusOK {
		t.Fatalf("link: %d %s", st, b)
	}
	if _, b := alice("GET", "/Marti/api/excheck/checklist/list", "", ""); !strings.Contains(b, "Step") || !strings.Contains(b, "<number>0</number>") {
		t.Errorf("the checklist lost its columns or tasks: %s", b)
	}
}

func TestUsersCreateMissionsOnlyWhereTheyMay(t *testing.T) {
	s := newTestServer(t, func(c *Config) { c.MissionPolicy.CreateGroupsRegex = "^Leads$" })
	bob := missionCaller(t, s, "bob")
	if st, _ := bob("POST", "/api/missions", `{"name":"mine"}`, ""); st != http.StatusForbidden {
		t.Errorf("the mission policy was skipped: %d", st)
	}
}

func TestPluginPagesStayInsideTheirFolder(t *testing.T) {
	for _, rest := range []string{"public/../admin", `public\..\admin`, "public/a/../../admin"} {
		if !climbsOut(rest) {
			t.Errorf("%s was let through", rest)
		}
	}
}

// redAndBlue adds one user to each of two groups that cannot see each other.
func redAndBlue(t *testing.T, s *Server) (red, blue map[string]string) {
	t.Helper()
	for user, group := range map[string]string{"ruth": "Red", "ben": "Blue"} {
		if _, err := s.dir.EnsureGroup(group, "", false); err != nil {
			t.Fatal(err)
		}
		if _, err := s.dir.AddUser(user, "password-"+user, false, []string{group}); err != nil {
			t.Fatal(err)
		}
	}
	return basicAuth("ruth", "password-ruth"), basicAuth("ben", "password-ben")
}

func TestCompatibilityPagesHideOtherGroups(t *testing.T) {
	s := newTestServer(t, nil)
	red, blue := redAndBlue(t, s)
	api := "http://127.0.0.1:" + itoa(s.Config().Ports.API)
	post := func(path, body string) {
		if st, b := doReq(t, http.DefaultClient, "POST", api+path, strings.NewReader(body), red); st >= http.StatusBadRequest {
			t.Fatalf("%s: %d %s", path, st, b)
		}
	}
	place := `"latitude":1,"longitude":1`
	post("/ManageGeoObject/postGeoObject", `{"uid":"red-marker","name":"red-marker","geoObject":"Ground","repeat":"true",`+place+`}`)
	post("/ManageEmergency/postEmergency", `{"uid":"red-alert","name":"red-alert",`+place+`}`)
	post("/ManageVideoStream/postVideoStream", `{"streamAddress":"red-camera.example","streamPath":"live"}`)
	signedInDevice(t, s, "ruth", "red-phone", "red-phone")
	for path, item := range map[string]string{
		"/ManageGeoObject/getGeoObject?latitude=1&longitude=1": "red-marker",
		"/ManageGeoObject/GetRepeatedMessages":                 "red-marker",
		"/RecentCoT":                                           "red-marker",
		"/ManageEmergency/getEmergency":                        "red-alert",
		"/ManageVideoStream/getVideoStream":                    "red-camera",
		"/Clients":                                             "red-phone",
		"/api/emergencies":                                     "red-alert",
	} {
		if _, b := doReq(t, http.DefaultClient, "GET", api+path, nil, red); !strings.Contains(string(b), item) {
			t.Errorf("%s does not show the red group its own %s: %s", path, item, b)
		}
		if _, b := doReq(t, http.DefaultClient, "GET", api+path, nil, blue); strings.Contains(string(b), item) {
			t.Errorf("%s shows %s to the blue group", path, item)
		}
	}
	remove := func(who map[string]string) int {
		st, _ := doReq(t, http.DefaultClient, "DELETE", api+"/ManageEmergency/deleteEmergency", strings.NewReader(`{"uid":"red-alert"}`), who)
		return st
	}
	if st := remove(blue); st != http.StatusForbidden || len(s.hub.Emergencies()) != 1 {
		t.Errorf("another user canceled the alert: %d", st)
	}
	if st := remove(red); st != http.StatusOK || len(s.hub.Emergencies()) != 0 {
		t.Errorf("the sender could not cancel the alert: %d", st)
	}
	stop := api + "/ManageGeoObject/DeleteRepeatedMessage?ids=red-marker"
	doReq(t, http.DefaultClient, "DELETE", stop, nil, blue)
	if len(s.repeatedList()) != 1 {
		t.Error("another user stopped the repeated message")
	}
	doReq(t, http.DefaultClient, "DELETE", stop, nil, red)
	if len(s.repeatedList()) != 0 {
		t.Error("the creator could not stop the repeated message")
	}
}

func TestCallsNobodyJoinsAreRemoved(t *testing.T) {
	h := &callHub{rooms: map[string]*callRoom{
		"old": {created: time.Now().Add(-time.Hour)},
		"new": {created: time.Now()},
	}}
	h.dropEmptyRoomsLocked()
	if h.rooms["old"] != nil || h.rooms["new"] == nil {
		t.Errorf("rooms left: %v", h.rooms)
	}
}

func TestOnlyADevicesOwnerPublishesItsKeys(t *testing.T) {
	s := newTestServer(t, nil)
	alice, bob := missionCaller(t, s, "alice"), missionCaller(t, s, "bob")
	post := func(who func(method, path, body, bearer string) (int, string), uid, device string) int {
		st, _ := who("POST", "/Marti/api/signal/identity?clientUid="+uid, `{"deviceId":`+device+`,"identityKey":"key"}`, "")
		return st
	}
	if st := post(alice, "saved", "2"); st != http.StatusOK {
		t.Fatalf("the owner could not publish keys: %d", st)
	}
	if st := post(bob, "saved", "1"); st != http.StatusForbidden {
		t.Errorf("another user added keys to a known device: %d", st)
	}
	signedInDevice(t, s, "alice", "online", "Online")
	if st := post(bob, "online", "1"); st != http.StatusForbidden {
		t.Errorf("another user added keys to a connected device: %d", st)
	}
	if st := post(alice, "online", "1"); st != http.StatusOK {
		t.Errorf("the owner of the connected device was refused: %d", st)
	}
}

func TestAProfilePackageStaysInItsGroups(t *testing.T) {
	s := newTestServer(t, nil)
	red, blue := redAndBlue(t, s)
	if err := s.saveDeviceProfile(DeviceProfile{ID: 1, Name: "kit", Active: true, Groups: []string{"Red"}}); err != nil {
		t.Fatal(err)
	}
	get := func(who map[string]string) int {
		st, _ := doReq(t, http.DefaultClient, "GET", plainURL(s, "/Marti/api/device/profile/kit/missionpackage"), nil, who)
		return st
	}
	if st := get(blue); st != http.StatusForbidden {
		t.Errorf("another group got the package: %d", st)
	}
	if st := get(red); st == http.StatusForbidden {
		t.Error("the profile's own group was refused")
	}
}
