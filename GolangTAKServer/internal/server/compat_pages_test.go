package server

import (
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/cot"
)

func TestFileDetailsAreSetOneByOne(t *testing.T) {
	s := newTestServer(t, nil)
	alice := addMember(t, s, "alice", "Blue")
	bob := addMember(t, s, "bob", "Blue")
	storeTestFile(t, s, "F1", "content", "alice", "Blue")
	const meta = "/Marti/api/sync/metadata/F1/"
	runCalls(t, s, alice, []apiCall{
		{"PUT", meta + "tool", `"maps"`, 200, ""},
		{"PUT", meta + "name", "../plan.kml", 200, ""},
		{"PUT", meta + "fileName", "", 200, ""},
		{"PUT", meta + "mimeType", "text/xml", 200, ""},
		{"PUT", meta + "creatorUid", "PHONE", 200, ""},
		{"PUT", meta + "Keywords", "one, two", 200, ""},
		{"PUT", meta + "Expiration", "4102444800", 200, ""},
		{"PUT", meta + "Expiration", "soon", 400, "expiration must be a number"},
		{"PUT", meta + "latitude", "38.5", 200, ""},
		{"PUT", meta + "longitude", "-77.25", 200, ""},
		{"PUT", meta + "altitude", "12", 200, ""},
		{"PUT", meta + "latitude", "north", 400, "latitude must be a number"},
		{"PUT", meta + "longitude", "NaN", 400, "longitude must be a number"},
		{"PUT", meta + "color", "red", 400, "unknown metadata field color"},
		{"PUT", strings.Replace(meta, "F1", "none", 1) + "tool", "x", 404, "File not found"},
		{"GET", "/Marti/api/resources/F1", "", 200, "plan.kml"},
		{"GET", "/Marti/api/resources/none", "", 404, "resource not found"},
	})
	res, _ := s.res.Get("F1")
	if res.Tool != "maps" || res.Name != "_plan.kml" || res.MIMEType != "text/xml" || res.CreatorUID != "PHONE" || !slices.Equal(res.Keywords, []string{"one", "two"}) ||
		res.Expiration != 4102444800 || res.Lat != 38.5 || res.Lon != -77.25 || res.Alt != 12 {
		t.Errorf("the file is %+v", res)
	}
	const file = "/Marti/api/files/F1/metadata"
	runCalls(t, s, bob, []apiCall{{"PUT", meta + "tool", "x", 403, ""}, {"PUT", file, "", 403, ""}})
	runCalls(t, s, alice, []apiCall{
		{"PUT", file + "?expiration=never", "", 400, "expiration must be seconds"},
		{"PUT", file + "?expiration=-1&keywords=", "", 200, ""},
		{"PUT", strings.Replace(file, "F1", "none", 1), "", 404, "File not found"},
	})
	if res, _ := s.res.Get("F1"); res.Expiration != -1 || len(res.Keywords) != 0 {
		t.Errorf("the file is %+v", res)
	}
	runCalls(t, s, alice, []apiCall{{"PUT", meta + "submitter", "bob", 200, ""}, {"PUT", meta + "tool", "x", 403, ""}})
	runCalls(t, s, bob, []apiCall{{"PUT", file + "?user=alice", "", 200, ""}})
	breakStorage(t, s)
	runCalls(t, s, alice, []apiCall{{"PUT", meta + "tool", "x", 500, "could not save"}, {"PUT", file + "?expiration=5", "", 500, "could not save"}})
}

func TestStoredEventsAreFoundByUID(t *testing.T) {
	s := newTestServer(t, nil)
	alice := addMember(t, s, "alice", "Blue")
	remy := addMember(t, s, "remy", "Red")
	publish := func(uid string) {
		e := cot.New(uid, "b-m-p-s-m", "h-e", time.Minute)
		e.Detail.AddNew("remarks").Text = "note of " + uid
		s.hub.Publish(NewMessage(e, nil, s.dir.Mask([]string{"Blue"})))
	}
	publish("LIVE")
	publish("GONE")
	waitFor(t, "the events to be saved", 5*time.Second, func() bool { return len(storedEvents(t, s.history, historyQuery{UID: "GONE"})) == 1 })
	s.hub.cmu.Lock()
	s.hub.cache.remove("GONE", anyMessage)
	s.hub.cmu.Unlock()
	const one, many = "/Marti/GetCotData", "/Marti/api/cot"
	runCalls(t, s, alice, []apiCall{
		{"GET", one, "", 400, "must be specified"},
		{"GET", one + "?uid=LIVE", "", 200, `"remarks":"note of LIVE"`},
		{"GET", one + "?cotId=LIVE&xml=1", "", 200, "<event"},
		{"GET", one + "?uid=GONE", "", 200, "note of GONE"},
		{"GET", one + "?uid=NONE", "", 404, "no event for uid NONE"},
		{"POST", many, `["LIVE","GONE","NONE"]`, 200, "note of GONE"},
		{"POST", many + "?uid=LIVE", "", 200, "note of LIVE"},
		{"POST", many, "LIVE", 400, "expected a JSON list"},
		{"GET", "/Marti/GetTime", "", 200, `"iso":"`},
		{"GET", "/Marti/api/ver", "", 200, s.Version},
		{"GET", "/Marti/api/util/isLdapAdmin", "", 200, "false"},
	})
	runCalls(t, s, remy, []apiCall{
		{"GET", one + "?uid=LIVE", "", 404, "no event"},
		{"GET", one + "?uid=GONE", "", 404, "no event"},
		{"POST", many, `["LIVE","GONE"]`, 200, "<events></events>"},
	})
	noRedirect := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	if st, _ := doReq(t, noRedirect, "GET", plainURL(s, "/Marti/api/home"), nil, alice); st != http.StatusFound {
		t.Errorf("the home page answered %d", st)
	}
}

func TestMembersAndConnectionsAreListed(t *testing.T) {
	s := newTestServer(t, nil)
	alice := addMember(t, s, "alice", "Blue")
	remy := addMember(t, s, "remy", "Red")
	admin := adminHeaders(t, s)
	phone := signedInDevice(t, s, "alice", "PHONE-A", "Alpha")
	testFederate(t, s, "Blue")
	const users = "/Marti/api/users/"
	id := strconv.FormatUint(phone.ID, 10)
	runCalls(t, s, alice, []apiCall{
		{"GET", users + "all", "", 200, `"callsign":"Alpha"`},
		{"GET", users + "all", "", 200, `"connectionType":"FEDERATE"`},
		{"GET", users + "all", "", 200, "ROLE_USER"},
		{"GET", users + id, "", 200, `"uid":"PHONE-A"`},
		{"GET", users + "none", "", 404, "no such connection"},
	})
	runCalls(t, s, remy, []apiCall{{"GET", users + "all", "", 200, `"data":[]`}, {"GET", users + id, "", 404, "no such connection"}})
	const members = "/Marti/api/groups/members"
	runCalls(t, s, admin, []apiCall{
		{"GET", members, "", 200, `"Red":["remy"]`},
		{"GET", members + "?groupNameFilter=blu", "", 200, `"data":{"Blue":["alice"]}`},
	})
}

func TestOperatingPicturesAndPropertiesArePaged(t *testing.T) {
	s := newTestServer(t, nil)
	alice := addMember(t, s, "alice", "Blue")
	remy := addMember(t, s, "remy", "Red")
	admin := adminHeaders(t, s)
	for _, name := range []string{"cop-a", "cop-b", "cop-c"} {
		testMission(t, s, name, s.copTool(), "Blue")
	}
	if _, err := s.missions.Update("cop-c", func(m *Mission) error { m.PasswordHash = "set"; return nil }); err != nil {
		t.Fatal(err)
	}
	const cops, count = "/Marti/api/cops", "/Marti/api/missioncount"
	runCalls(t, s, alice, []apiCall{
		{"GET", cops + "?offset=1&size=1", "", 200, `"name":"cop-b"`},
		{"GET", cops + "?offset=9", "", 200, `"data":[]`},
		{"GET", cops + "/hierarchy", "", 200, `"data":[]`},
		{"GET", count + "?tool=vbm", "", 200, `"data":3`},
		{"GET", count + "?tool=vbm&passwordProtected=false", "", 200, `"data":2`},
		{"GET", "/Marti/vbm/api/config", "", 200, "{"},
	})
	runCalls(t, s, remy, []apiCall{{"GET", count + "?tool=vbm", "", 200, `"data":0`}, {"GET", cops, "", 200, `"data":[]`}})
	const props = "/Marti/api/properties/dev-1"
	runCalls(t, s, admin, []apiCall{
		{"GET", props + "/all", "", 200, `"data":{}`},
		{"GET", props + "/color", "", 200, `"data":[]`},
		{"PUT", props, "{}", 400, "expected"},
		{"PUT", props, `{"":"x"}`, 400, "key and value are required"},
		{"PUT", props, `{"size":5}`, 200, `"size":"5"`},
		{"DELETE", props + "/all", "", 200, ""},
		{"DELETE", props + "/size", "", 200, ""},
		{"GET", props + "/all", "", 200, `"data":{}`},
		{"POST", "/Marti/vbm/api/config", "{", 400, ""},
	})
	breakStorage(t, s)
	runCalls(t, s, admin, []apiCall{
		{"PUT", props, `{"size":5}`, 500, "could not save the device properties"},
		{"DELETE", props + "/all", "", 500, "could not save the device properties"},
		{"POST", "/Marti/vbm/api/config", "{}", 500, "could not save the classification settings"},
	})
}

func TestTheArchiveSwitchStopsSavingEvents(t *testing.T) {
	s := newTestServer(t, nil)
	admin := adminHeaders(t, s)
	publish := func(uid string) {
		s.hub.Publish(NewMessage(cot.New(uid, "b-m-p-s-m", "h-e", time.Minute), nil, s.dir.Mask([]string{"Blue"})))
	}
	const config = "/Marti/api/inputs/config"
	runCalls(t, s, admin, []apiCall{{"PUT", config, `{"archive":false}`, 200, `"archive":false`}})
	publish("UNSAVED")
	runCalls(t, s, admin, []apiCall{{"PUT", config, `{"archive":true}`, 200, `"archive":true`}})
	publish("SAVED")
	waitFor(t, "the second event to be saved", 5*time.Second, func() bool { return len(storedEvents(t, s.history, historyQuery{UID: "SAVED"})) == 1 })
	if n := len(storedEvents(t, s.history, historyQuery{UID: "UNSAVED"})); n != 0 {
		t.Error("an event was saved while the archive was off")
	}
	runCalls(t, s, admin, []apiCall{{"PUT", "/Marti/api/retention/policy", `{"cot":null}`, 200, `"cot":null`}})
	if r := s.Config().Retention; !r.SaveHistory || r.HistoryDays != 0 {
		t.Errorf("keeping events forever gave %+v", r)
	}
}
