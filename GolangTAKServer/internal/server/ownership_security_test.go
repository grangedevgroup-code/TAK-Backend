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

func TestListingAFileInAChecklistGivesNoControlOverIt(t *testing.T) {
	s := newTestServer(t, nil)
	alice, bob := missionCaller(t, s, "alice"), missionCaller(t, s, "bob")
	alice("POST", "/Marti/api/excheck/checklist?clientUid=A", checklistXML("list", "task", "Mine"), "")
	alice("POST", "/Marti/api/excheck/template?clientUid=A", checklistXML("template", "step", "Mine"), "")
	alice("POST", "/Marti/sync/upload?uid=plan&name=plan.txt", "private plan", "")
	files := []string{"plan", "task", "template"}
	before := map[string]string{}
	hashes := []string{}
	for _, uid := range files {
		before[uid] = fileContent(t, s, uid)
		res, _ := s.res.Get(uid)
		hashes = append(hashes, `"`+res.Hash+`"`)
	}
	list := func(checklist string) {
		t.Helper()
		if st, b := bob("POST", "/Marti/api/excheck/checklist?clientUid=B", checklistXML(checklist, checklist+"-task", "Trap"), ""); st != http.StatusOK {
			t.Fatalf("create: %d %s", st, b)
		}
		st, b := bob("PUT", "/Marti/api/missions/"+checklist+"/contents?creatorUid=B", `{"hashes":[`+strings.Join(hashes, ",")+`]}`, "")
		if st != http.StatusOK {
			t.Fatalf("list the files: %d %s", st, b)
		}
	}
	unchanged := func(after string) {
		t.Helper()
		for _, uid := range files {
			if got := fileContent(t, s, uid); got != before[uid] || got == "" {
				t.Errorf("%s changed %s to %q", after, uid, got)
			}
		}
	}
	list("trap")
	for _, uid := range files {
		if st, _ := bob("PUT", "/Marti/api/excheck/checklist/trap/task/"+uid, `<checklistTask><uid>`+uid+`</uid></checklistTask>`, ""); st != http.StatusForbidden {
			t.Errorf("replacing %s: %d", uid, st)
		}
	}
	unchanged("saving a task")
	if st, b := alice("PUT", "/Marti/api/excheck/checklist/list/task/task", `<checklistTask><uid>task</uid><value>Mine</value></checklistTask>`, ""); st != http.StatusOK {
		t.Errorf("another listing stopped the owner: %d %s", st, b)
	}
	before["task"] = fileContent(t, s, "task")
	for _, uid := range files {
		if st, _ := bob("DELETE", "/Marti/api/excheck/checklist/trap/task/"+uid, "", ""); st != http.StatusOK {
			t.Errorf("unlisting %s: %d", uid, st)
		}
	}
	unchanged("removing a task")
	hashes = hashes[:1]
	list("second")
	if st, _ := bob("POST", "/Marti/api/excheck/second/stop", "", ""); st != http.StatusOK {
		t.Errorf("stopping: %d", st)
	}
	unchanged("stopping the checklist")
	if _, ok := s.res.Get("second-task"); ok {
		t.Error("the stopped checklist left its own task behind")
	}
}

func TestARefusedChecklistLeavesNothingBehind(t *testing.T) {
	s := newTestServer(t, nil)
	alice, bob := missionCaller(t, s, "alice"), missionCaller(t, s, "bob")
	alice("POST", "/Marti/sync/upload?uid=plan&name=plan.txt", "private plan", "")
	if st, _ := bob("POST", "/Marti/api/excheck/checklist?clientUid=B", checklistXML("fresh", "plan", "Forged"), ""); st != http.StatusForbidden {
		t.Errorf("status %d", st)
	}
	if _, ok := s.missions.Get("fresh"); ok {
		t.Error("the refused checklist still exists")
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
	remove := func(who map[string]string, uid string) int {
		st, _ := doReq(t, http.DefaultClient, "DELETE", api+"/ManageEmergency/deleteEmergency", strings.NewReader(`{"uid":"`+uid+`"}`), who)
		return st
	}
	if hidden, unknown := remove(blue, "red-alert"), remove(blue, "no-alert"); hidden != unknown || len(s.hub.Emergencies()) != 1 {
		t.Errorf("%d alerts are left after another group's cancel, which got %d while an unknown alert gets %d", len(s.hub.Emergencies()), hidden, unknown)
	}
	if st := remove(addMember(t, s, "rolf", "Red"), "red-alert"); st != http.StatusForbidden || len(s.hub.Emergencies()) != 1 {
		t.Errorf("another user in the group canceled the alert: %d", st)
	}
	if st := remove(red, "red-alert"); st != http.StatusOK || len(s.hub.Emergencies()) != 0 {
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

func TestDevicesOfOtherGroupsAreHidden(t *testing.T) {
	s := newTestServer(t, nil)
	red, blue := redAndBlue(t, s)
	signedInDevice(t, s, "ruth", "ruth-phone", "Ruth")
	day := time.Now().UTC().Format("2006-01-02")
	for _, path := range []string{"/api/devices", "/Marti/api/uidsearch?startDate=" + day + "&endDate=" + day} {
		if _, b := doReq(t, http.DefaultClient, "GET", plainURL(s, path), nil, red); !strings.Contains(string(b), "ruth-phone") {
			t.Errorf("%s hides a device from its own group: %s", path, b)
		}
		if _, b := doReq(t, http.DefaultClient, "GET", plainURL(s, path), nil, blue); strings.Contains(string(b), "ruth-phone") {
			t.Errorf("%s shows another group's device: %s", path, b)
		}
	}
}

func TestFilesStayPrivateWhenEveryGroupIsOff(t *testing.T) {
	s := newTestServer(t, nil)
	red, blue := redAndBlue(t, s)
	off := `[{"name":"Red","direction":"IN","active":false},{"name":"Red","direction":"OUT","active":false}]`
	if st, b := doReq(t, http.DefaultClient, "PUT", plainURL(s, "/Marti/api/groups/active"), strings.NewReader(off), red); st != http.StatusOK {
		t.Fatalf("groups: %d %s", st, b)
	}
	upload := plainURL(s, "/Marti/sync/upload?name=quiet.txt&uid=quiet-file")
	if st, b := doReq(t, http.DefaultClient, "POST", upload, strings.NewReader("quiet"), red); st != http.StatusOK {
		t.Fatalf("upload: %d %s", st, b)
	}
	for who, headers := range map[string]map[string]string{"a guest": nil, "another group": blue} {
		if st, _ := doReq(t, http.DefaultClient, "GET", plainURL(s, "/Marti/sync/content?uid=quiet-file"), nil, headers); st == http.StatusOK {
			t.Errorf("%s read the file", who)
		}
	}
}

func TestMissionExternalDataAcceptsAnyJSON(t *testing.T) {
	s := newTestServer(t, nil)
	redAndBlue(t, s)
	testMission(t, s, "outside", "public", "Red")
	admin := adminHeaders(t, s)
	path := plainURL(s, "/Marti/api/missions/outside/externaldata")
	for body, want := range map[string]int{"null": http.StatusBadRequest, `{"id":{"a":1}}`: http.StatusOK, `{"id":["b"]}`: http.StatusOK} {
		for range 2 {
			if st, b := doReq(t, http.DefaultClient, "POST", path, strings.NewReader(body), admin); st != want {
				t.Errorf("%s: %d %s", body, st, b)
			}
		}
	}
}

func TestDirectMessagesStayBetweenTheirPeople(t *testing.T) {
	s := newTestServer(t, nil)
	red, _ := redAndBlue(t, s)
	if _, err := s.dir.AddUser("rose", "password-rose", false, []string{"Red"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.dir.AddUser("ross", "password-ross", false, []string{"Red"}); err != nil {
		t.Fatal(err)
	}
	signedInDevice(t, s, "ruth", "ruth-phone", "Ruth")
	signedInDevice(t, s, "ross", "ross-phone", "Ross")
	rose, ross := basicAuth("rose", "password-rose"), basicAuth("ross", "password-ross")
	event := `<event version="2.0" uid="secret-point" type="b-m-p-s-m" how="m-g" time="` + cot.FormatTime(time.Now()) + `" start="` + cot.FormatTime(time.Now()) +
		`" stale="` + cot.FormatTime(time.Now().Add(time.Hour)) + `"><point lat="1" lon="1" hae="0" ce="9" le="9"/><detail><marti><dest uid="ross-phone"/></marti></detail></event>`
	watcher, err := s.dir.Identity("rose", viaOAuth)
	if err != nil {
		t.Fatal(err)
	}
	live := s.hub.Subscribe(4, func(m *Message) bool { return s.messageVisible(watcher, m) })
	defer s.hub.Unsubscribe(live)
	if st, b := doReq(t, http.DefaultClient, "POST", plainURL(s, "/api/cot"), strings.NewReader(event), red); st != http.StatusOK {
		t.Fatalf("send: %d %s", st, b)
	}
	page := plainURL(s, "/Marti/api/cot/xml/secret-point")
	waitFor(t, "the message to reach history", 5*time.Second, func() bool {
		st, _ := doReq(t, http.DefaultClient, "GET", page, nil, ross)
		return st == http.StatusOK
	})
	if st, _ := doReq(t, http.DefaultClient, "GET", page, nil, red); st != http.StatusOK {
		t.Errorf("the sender cannot read it: %d", st)
	}
	if st, _ := doReq(t, http.DefaultClient, "GET", page, nil, rose); st == http.StatusOK {
		t.Error("another member of the group read it")
	}
	if live.Len() > 0 {
		t.Error("another member of the group saw it live")
	}
}
