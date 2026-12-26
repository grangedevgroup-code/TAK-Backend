package server

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/cot"
)

func TestRepeatedMessages(t *testing.T) {
	s := newTestServer(t, func(c *Config) { c.Replay = "sa" })
	s.dir.AddUser("ftsadmin", "fts-password", true, nil)
	secret, _, err := s.dir.CreateToken("ftsadmin", "api", "test", time.Hour, 0)
	if err != nil {
		t.Fatal(err)
	}
	auth := map[string]string{"Content-Type": "application/json", "Authorization": "Bearer " + secret}
	api := "http://127.0.0.1:" + strconv.Itoa(s.Config().Ports.API)
	st, body := doReq(
		t,
		http.DefaultClient,
		"POST",
		api+"/ManageGeoObject/postGeoObject",
		strings.NewReader(
			`{"latitude":38.9,"longitude":-77.0,"attitude":"friendly","geoObject":"Ground","name":"Checkpoint","timeout":120,"repeat":true}`,
		),
		auth,
	)
	if st != 200 {
		t.Fatalf("post: %d %s", st, body)
	}
	uid := strings.TrimSpace(string(body))

	late := dialTCP(t, s)
	late.send(saXML("ANDROID-late", "LATE", 1, 1))
	late.expect(
		func(e *cot.Event) bool { return e.UID == uid },
		"repeated object sent to a device that connected later",
	)

	st, body = doReq(t, http.DefaultClient, "GET", api+"/ManageGeoObject/GetRepeatedMessages", nil, auth)
	var got struct {
		Messages map[string]string `json:"messages"`
	}
	if st != 200 || json.Unmarshal(body, &got) != nil || !strings.Contains(got.Messages[uid], "Checkpoint") {
		t.Fatalf("list: %d %s", st, body)
	}

	st, body = doReq(t, http.DefaultClient, "DELETE", api+"/ManageGeoObject/DeleteRepeatedMessage?ids="+uid, nil, auth)
	if st != 200 {
		t.Fatalf("delete: %d %s", st, body)
	}
	late.expect(func(e *cot.Event) bool { return e.Type == "t-x-d-d" }, "delete for the repeated object")
	if len(s.repeatedList()) != 0 {
		t.Fatal("repeated message still stored")
	}
	st, _ = doReq(t, http.DefaultClient, "DELETE", api+"/ManageGeoObject/DeleteRepeatedMessage?ids="+uid, nil, auth)
	if st != http.StatusInternalServerError {
		t.Fatalf("deleting twice returned %d", st)
	}
}

func TestAnAlertToOnePersonIsRepeatedOnlyToThem(t *testing.T) {
	s := newTestServer(t, nil)
	for _, name := range []string{"alice", "bob", "carol"} {
		addMember(t, s, name, "Blue")
	}
	source := signedInDevice(t, s, "alice", "A", "Medic")
	bob := signedInDevice(t, s, "bob", "B", "Bravo")
	carol := signedInDevice(t, s, "carol", "C", "Charlie")
	alert := func(uid string, address ...string) {
		e := cot.New(uid, "b-a-o-tbl", "h-e", time.Minute)
		e.Detail.AddNew("emergency", "type", "911 Alert").Text = "Medic"
		if len(address) > 0 {
			e.Detail.AddNew("marti").AddNew("dest", address...)
		}
		s.hub.Publish(NewMessage(e, source, source.InMask()))
	}
	alert("for-all")
	alert("for-bob", "callsign", "Bravo")
	alert("for-mission", "mission", "search")
	drain(bob, 100*time.Millisecond)
	drain(carol, 100*time.Millisecond)

	s.hub.RepeatEmergencies()
	if got := drain(bob, 200*time.Millisecond); len(got) != 2 || !got["for-all"] || !got["for-bob"] {
		t.Errorf("Bravo was sent %v again", got)
	}
	if got := drain(carol, 200*time.Millisecond); len(got) != 1 || !got["for-all"] {
		t.Errorf("Charlie was sent %v again", got)
	}
}

func TestARepeatedObjectWithoutGroupsStaysHidden(t *testing.T) {
	s := newTestServer(t, nil)
	addMember(t, s, "bob", "Blue")
	bob := signedInDevice(t, s, "bob", "B", "Bravo")
	add := func(uid string, groups GroupMask, everyone bool) {
		m := NewMessage(cot.New(uid, "b-m-p-s-m", "h-e", time.Minute), nil, groups)
		m.Everyone = everyone
		if _, err := s.addRepeated(m, "chief"); err != nil {
			t.Fatal(err)
		}
	}
	add("for-nobody", s.dir.Mask(nil), false)
	add("for-blue", s.dir.Mask([]string{"Blue"}), false)
	add("for-all", s.dir.Mask(nil), true)
	want := func(what string) {
		t.Helper()
		if got := drain(bob, 200*time.Millisecond); len(got) != 2 || !got["for-blue"] || !got["for-all"] {
			t.Errorf("%s sent %v", what, got)
		}
	}
	s.sendRepeated(bob)
	want("connecting")
	s.repeatAll()
	want("the next repeat")
	if found, err := s.removeRepeated("for-nobody"); !found || err != nil {
		t.Fatal(found, err)
	}
	if got := drain(bob, 200*time.Millisecond); len(got) != 0 {
		t.Errorf("a device was told about an object it could not see: %v", got)
	}
}

func TestRepeatedObjectsAreManagedFromTheDashboard(t *testing.T) {
	s := newTestServer(t, nil)
	admin := adminHeaders(t, s)
	runCalls(t, s, admin, []apiCall{
		{"POST", "/api/repeated/none", "", 404, ""},
		{"GET", "/api/repeated", "", 200, "[]"},
	})
	for _, uid := range []string{"older", "newer"} {
		s.hub.Publish(NewMessage(cot.New(uid, "b-m-p-s-m", "h-e", time.Minute), nil, s.dir.Mask([]string{"__ANON__"})))
		runCalls(t, s, admin, []apiCall{{"POST", "/api/repeated/" + uid, "", 200, `"uid":"` + uid + `"`}})
	}
	_, body := doReq(t, http.DefaultClient, "GET", plainURL(s, "/api/repeated"), nil, admin)
	var list []RepeatedMessage
	if err := json.Unmarshal(body, &list); err != nil || len(list) != 2 || list[0].UID != "newer" || list[0].XML != "" {
		t.Errorf("the repeated objects are %s, %v", body, err)
	}
	runCalls(t, s, admin, []apiCall{
		{"DELETE", "/api/repeated/newer", "", 204, ""},
		{"DELETE", "/api/repeated/newer", "", 404, ""},
	})
	breakStorage(t, s)
	runCalls(t, s, admin, []apiCall{
		{"POST", "/api/repeated/older", "", 500, "could not save the repeated message"},
		{"DELETE", "/api/repeated/older", "", 500, "could not save"},
	})
}
