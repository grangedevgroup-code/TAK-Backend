package server

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/cot"
)

func ftsBase(s *Server) string { return "http://127.0.0.1:" + strconv.Itoa(s.Config().Ports.API) }

func ftsPost(t *testing.T, s *Server, headers map[string]string, path, body string) string {
	t.Helper()
	status, answer := doReq(t, http.DefaultClient, "POST", ftsBase(s)+path, strings.NewReader(body), headers)
	if status != http.StatusOK {
		t.Fatalf("%s %s: %d %s", path, body, status, answer)
	}
	return strings.TrimSpace(string(answer))
}

func TestFTSRefusesIncompleteRequests(t *testing.T) {
	s := newTestServer(t, nil)
	mia := addMember(t, s, "mia", "Night")
	var calls []apiCall
	for path, want := range map[string]string{
		"POST /ManageGeoObject/postGeoObject":         "latitude and longitude are required",
		"POST /ManageChat/postChatToAll":              "message is required",
		"POST /ManagePresence/postPresence":           "latitude and longitude are required",
		"POST /ManageRoute/postRoute":                 "latitudeDest and longitudeDest are required",
		"POST /Sensor/postDrone":                      "latitude and longitude are required",
		"POST /Sensor/postSPI":                        "latitude and longitude are required",
		"POST /ManageVideoStream/postVideoStream":     "streamAddress is required",
		"DELETE /ManageEmergency/deleteEmergency":     "uid is required",
		"DELETE /ManageVideoStream/deleteVideoStream": "",
		"PUT /DataPackageTable":                       "",
		"DELETE /DataPackageTable":                    "",
		"POST /BroadcastDataPackage":                  "",
		"POST /ManageEmergency/postEmergency":         "",
	} {
		method, page, _ := strings.Cut(path, " ")
		calls = append(calls, apiCall{method, page, "{", 400, "not valid JSON"})
		if want != "" {
			calls = append(calls, apiCall{method, page, "", 400, want})
		}
	}
	calls = append(calls,
		apiCall{"PUT", "/ManageGeoObject/putGeoObject", `{"latitude":1,"longitude":1}`, 400, "uid is a required parameter"},
		apiCall{"POST", "/BroadcastDataPackage", `{"uid":"missing"}`, 404, "data package not found"},
		apiCall{"GET", "/GenerateQR?datapackage_id=missing", "", 404, "data package not found"},
	)
	runCallsAt(t, ftsBase(s), mia, calls)
}

func TestFTSPlacesObjects(t *testing.T) {
	s := newTestServer(t, nil)
	mia := addMember(t, s, "mia", "Night")
	event := func(uid string) *cot.Event {
		t.Helper()
		m := s.hub.CachedEvent(uid, anyMessage)
		if m == nil {
			t.Fatalf("%s was not published", uid)
		}
		return m.Event
	}
	near := func(what string, got, want float64) {
		t.Helper()
		if got-want > 0.001 || want-got > 0.001 {
			t.Errorf("%s is %f, want %f", what, got, want)
		}
	}
	const degreeMeters = "111194.93"
	moved := event(ftsPost(t, s, mia, "/ManageGeoObject/postGeoObject", `{"latitude":"40","longitude":-105,"distance":`+degreeMeters+`,"bearing":180,"attitude":"friend","name":"Post","remarks":"look here","timeout":60}`))
	near("latitude", moved.Point.Lat, 39)
	if moved.Remarks() != "look here" || !strings.HasPrefix(moved.Type, "a-f-") || time.Until(moved.Stale) > time.Minute {
		t.Errorf("placed %s", moved)
	}
	north := event(ftsPost(t, s, mia, "/ManageGeoObject/postGeoObject", `{"latitude":40,"longitude":-105,"distance":`+degreeMeters+`}`))
	near("latitude without a bearing", north.Point.Lat, 41)
	runCallsAt(t, ftsBase(s), mia, []apiCall{
		{"GET", "/ManageGeoObject/getGeoObject?latitude=39&longitude=-105&radius=1000", "", 200, "Post"},
		{"GET", "/ManageGeoObject/getGeoObject?latitude=39&longitude=-105&attitude=hostile", "", 200, "[]"},
		{"GET", "/ManageGeoObject/getGeoObject?latitude=10&longitude=10", "", 200, "[]"},
		{"GET", "/RecentCoT", "", 200, "Post"},
		{"GET", "/Alive", "", 200, "API Alive"},
		{"GET", "/URL", "", 200, "SSLCOTURL"},
		{"GET", "/checkStatus", "", 200, "CoTService"},
		{"GET", "/manageAPI/getHelp", "", 200, "/ManageRoute/postRoute"},
		{"GET", "/MissionTable", "", 200, ""},
		{"GET", "/AuthenticateUser?username=mia&password=mia-password", "", 200, `"uid":"mia"`},
		{"GET", "/AuthenticateUser?username=mia&password=wrong", "", 403, "invalid credentials"},
		{"GET", "/ManageSystemUser/getAll", "", 403, ""},
	})
	runCallsAt(t, ftsBase(s), adminHeaders(t, s), []apiCall{{"GET", "/ManageSystemUser/getAll", "", 200, `"Name":"mia"`}})
	person := event(ftsPost(t, s, mia, "/ManagePresence/postPresence", `{"latitude":1,"longitude":2,"name":"Scout","team":"Red","role":"Medic","remarks":"resting","uid":"scout-1"}`))
	if team, role := person.Team(); person.UID != "scout-1" || person.Callsign() != "Scout" || team != "Red" || role != "Medic" || person.Remarks() != "resting" {
		t.Errorf("presence %s", person)
	}
	route := event(ftsPost(t, s, mia, "/ManageRoute/postRoute", `{"latitude":1,"longitude":2,"latitudeDest":3,"longitudeDest":4,"routeName":"Home","endName":"Camp"}`))
	if links := route.Links(); len(links) != 2 || route.Callsign() != "Home" || !strings.Contains(route.String(), `callsign="Camp"`) || !strings.Contains(route.String(), `point="3.0,4.0"`) {
		t.Errorf("route %s", route)
	}
	alert := ftsPost(t, s, mia, "/ManageEmergency/postEmergency", `{"latitude":1,"longitude":2,"name":"Scout","remarks":"hurry"}`)
	runCallsAt(t, ftsBase(s), mia, []apiCall{
		{"GET", "/ManageEmergency/getEmergency", "", 200, "hurry"},
		{"DELETE", "/ManageEmergency/deleteEmergency", `{"uid":"` + alert + `"}`, 200, "success"},
		{"POST", "/ManageChat/postChatToAll", `{"detail":{"remarks":{"INTAG":"nested text"}}}`, 200, "success"},
		{"POST", "/SendGeoChat", `{"message":12.5}`, 200, "success"},
	})
	waitFor(t, "the chat to be stored", 5*time.Second, func() bool {
		_, body := doReq(t, http.DefaultClient, "GET", plainURL(s, "/api/cot/history?type=b-t-f"), nil, mia)
		return strings.Contains(string(body), "nested text") && strings.Contains(string(body), "12.5")
	})
}

func TestFTSDronesShowOnlyVideoTheirPilotMaySee(t *testing.T) {
	s := newTestServer(t, nil)
	mia, otto := addMember(t, s, "mia", "Night"), addMember(t, s, "otto", "Day")
	feed := ftsPost(t, s, mia, "/ManageVideoStream/postVideoStream", `{"streamAddress":"rtsp://user:pw@192.0.2.5:8554/roof","alias":"Roof"}`)
	runCallsAt(t, ftsBase(s), mia, []apiCall{
		{"GET", "/ManageVideoStream/getVideoStream", "", 200, "192.0.2.5"},
		{"POST", "/ManageVideoStream/postVideoStream", `{"streamAddress":"192.0.2.9","streamPort":554,"streamPath":"gate"}`, 200, ""},
		{"POST", "/ManageVideoStream/postVideoStream", `{"streamAddress":"192.0.2.9","streamPort":554,"streamPath":"gate"}`, 201, "already exists"},
	})
	drone := `{"latitude":1,"longitude":2,"name":"Hawk","VideoURLUID":"` + feed + `"}`
	own := s.hub.CachedEvent(ftsPost(t, s, mia, "/Sensor/postDrone", drone), anyMessage)
	if own == nil || !strings.Contains(own.Event.String(), "192.0.2.5") {
		t.Error("the pilot's own video is missing")
	}
	other := s.hub.CachedEvent(ftsPost(t, s, otto, "/Sensor/postDrone", drone), anyMessage)
	if other == nil || strings.Contains(other.Event.String(), "192.0.2.5") {
		t.Error("a drone shows the video address of another group")
	}
	pair := jsonMap(t, []byte(ftsPost(t, s, mia, "/Sensor/postDrone", `{"latitude":1,"longitude":2,"SPILatitude":3,"SPILongitude":4,"SPIName":"Target"}`)))
	target := s.hub.CachedEvent(pair["SPI_uid"].(string), anyMessage)
	if target == nil || target.Event.Callsign() != "Target" || target.Event.Links()[0].UID != pair["uid"] {
		t.Errorf("the point the drone looks at: %v", pair)
	}
	if uid := ftsPost(t, s, mia, "/Sensor/postSPI", `{"latitude":1,"longitude":2,"uid":"spot-1"}`); uid != "spot-1" || s.hub.CachedEvent(uid, anyMessage) == nil {
		t.Errorf("a point of interest was stored as %s", uid)
	}
	runCallsAt(t, ftsBase(s), otto, []apiCall{{"DELETE", "/ManageVideoStream/deleteVideoStream", `{"uid":"` + feed + `"}`, 200, ""}})
	if _, kept := s.videos.Get(feed); !kept {
		t.Error("another group deleted the video feed")
	}
	runCallsAt(t, ftsBase(s), mia, []apiCall{
		{"DELETE", "/ManageVideoStream/deleteVideoStream", `{"uid":"` + feed + `"}`, 200, "success"},
		{"DELETE", "/ManageVideoStream/deleteVideoStream", `{"streamAddress":"192.0.2.9","streamPath":"gate"}`, 200, "success"},
	})
	if left := s.videos.All(); len(left) != 0 {
		t.Errorf("%d feeds left", len(left))
	}
}

func TestFTSDataPackages(t *testing.T) {
	s := newTestServer(t, nil)
	mia, otto := addMember(t, s, "mia", "Night"), addMember(t, s, "otto", "Day")
	hash := ftsPost(t, s, mia, "/DataPackageTable?filename=plan.zip&creatorUid=mia-phone", "package bytes")
	res, ok := s.res.Find(hash, func(Resource) bool { return true })
	if !ok || res.Name != "plan.zip" || res.CreatorUID != "mia-phone" {
		t.Fatalf("stored as %+v", res)
	}
	key := strconv.FormatInt(res.Key, 10)
	edit := `{"DataPackages":["no",{"PrimaryKey":` + key + `,"Privacy":1,"Name":"new plan.zip","Keywords":"a,b"}]}`
	runCallsAt(t, ftsBase(s), otto, []apiCall{
		{"GET", "/DataPackageTable", "", 200, `"DataPackages":[]`},
		{"PUT", "/DataPackageTable", edit, 200, ""},
		{"DELETE", "/DataPackageTable", `{"DataPackages":[{"hash":"` + hash + `"}]}`, 200, ""},
		{"GET", "/GenerateQR?datapackage_id=" + res.UID, "", 404, ""},
	})
	runCallsAt(t, ftsBase(s), mia, []apiCall{
		{"GET", "/DataPackageTable", "", 200, `"Name":"plan.zip"`},
		{"PUT", "/DataPackageTable", edit, 200, "success"},
		{"GET", "/DataPackageTable", "", 200, `"Privacy":1`},
		{"GET", "/DataPackageTable", "", 200, `"Keywords":"a,b"`},
		{"GET", "/GenerateQR?datapackage_id=" + res.UID, "", 200, "\x89PNG"},
		{"POST", "/BroadcastDataPackage", `{"DataPackageUID":"` + res.UID + `"}`, 200, ""},
		{"DELETE", "/DataPackageTable", `{"DataPackages":[{"Hash":"` + hash + `"}]}`, 200, "success"},
		{"GET", "/DataPackageTable", "", 200, `"DataPackages":[]`},
	})
	if _, err := s.UpdateConfig(func(c *Config) error { c.Limits.MaxUploadMB = 1; return nil }); err != nil {
		t.Fatal(err)
	}
	const overOneMegabyte = 1<<20 + 1
	if status, _ := doReq(t, http.DefaultClient, "POST", ftsBase(s)+"/DataPackageTable?filename=big.zip", strings.NewReader(strings.Repeat("x", overOneMegabyte)), mia); status != http.StatusRequestEntityTooLarge {
		t.Errorf("a file over the limit: %d", status)
	}
}

func TestLegacyHTTPSourceKeepsItsQuery(t *testing.T) {
	f := feedFromURL("rtsp://cam.example.org:8554/roof")
	if u, err := url.Parse(f.URL()); err != nil || u.Hostname() != "cam.example.org" || u.Port() != "8554" {
		t.Errorf("a feed address became %s", f.URL())
	}
}
