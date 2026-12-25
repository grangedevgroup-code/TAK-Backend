package server

import (
	"archive/zip"
	"bytes"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestGroupPagesFollowTheAccount(t *testing.T) {
	s := newTestServer(t, nil)
	admin, blue := adminHeaders(t, s), addMember(t, s, "blue", "Blue")
	const active = "/Marti/api/groups/active"
	guest := map[string]string{}
	runCalls(t, s, guest, []apiCall{
		{"GET", "/Marti/api/node/id", "", 200, s.Config().NodeID},
		{"GET", "/Marti/api/util/user/roles", "", 200, "ROLE_ANONYMOUS"},
		{"GET", "/Marti/api/groups/all", "", 200, s.dir.AnonGroup()},
		{"PUT", active, `[]`, 200, ""},
		{"PUT", active + "bits", `[]`, 200, ""},
	})
	group, _ := s.dir.Group("Blue")
	runCalls(t, s, blue, []apiCall{
		{"GET", "/Marti/api/util/user/roles", "", 200, "ROLE_USER"},
		{"GET", "/Marti/api/groups/groupCacheEnabled", "", 200, "java.lang.Boolean"},
		{"GET", "/Marti/api/groups/Blue/in", "", 200, `"direction":"IN"`},
		{"GET", "/Marti/api/groups/Blue/sideways", "", 200, `"direction":"OUT"`},
		{"GET", "/Marti/api/groups/None/in", "", 404, "no such group"},
		{"GET", "/Marti/api/groups/update/blue", "", 200, "true"},
		{"PUT", active, `{`, 400, "expected a JSON list"},
		{"PUT", active, `[{"name":"Blue","direction":"UP","active":true}]`, 400, "IN or OUT"},
		{"PUT", active, `[{"name":"Red","direction":"IN","active":true}]`, 403, "not in group Red"},
		{"PUT", active, `[{"name":"Blue","direction":"IN","active":false}]`, 200, ""},
		{"GET", "/Marti/api/groups/all", "", 200, `"active":false`},
		{"PUT", active + "bits", `{`, 400, "bit positions"},
		{"PUT", active + "bits", `[` + itoa(group.Bit) + `]`, 200, ""},
		{"PUT", active + "Force?username=blue", `[]`, 403, ""},
	})
	if u, _ := s.dir.User("blue"); len(u.Inactive) != 0 {
		t.Errorf("groups still turned off: %v", u.Inactive)
	}
	runCalls(t, s, admin, []apiCall{
		{"GET", "/Marti/api/util/user/roles", "", 200, "ROLE_ADMIN"},
		{"PUT", active + "Force?username=none", `[]`, 404, "no such user"},
		{"PUT", active + "Force?username=blue", `{`, 400, "expected a JSON list"},
		{"PUT", active + "Force?username=blue", `[{"name":"Blue","direction":"OUT","active":false}]`, 200, ""},
		{"POST", "/Marti/api/groups/update", `{`, 400, "user names"},
		{"POST", "/Marti/api/groups/update", `["blue","none"]`, 200, "true"},
	})
	if u, _ := s.dir.User("blue"); !slices.Contains(u.Inactive, "Blue|OUT") {
		t.Errorf("the administrator's choice was not saved: %v", u.Inactive)
	}
	breakStorage(t, s)
	runCalls(t, s, blue, []apiCall{{"PUT", active, `[{"name":"Blue","direction":"OUT","active":true}]`, 500, ""}})
}

func TestDevicePagesShowOnlyTheViewersGroups(t *testing.T) {
	s := newTestServer(t, nil)
	red, blue := addMember(t, s, "red", "Red"), addMember(t, s, "blue", "Blue")
	c := signedInDevice(t, s, "red", "RED-1", "RedOne")
	s.hub.Publish(NewMessage(testEvent(t, "RED-1", "RedOne"), c, c.InMask()))
	for uid, dev := range map[string]Device{
		"RED-1":   {Callsign: "RedOne", User: "red"},
		"RED-OLD": {Callsign: "RedOld", User: "red", LastSeen: time.Now().Add(-time.Hour)},
		"GUEST":   {Callsign: "Guest", LastSeen: time.Now().Add(-time.Hour)},
	} {
		dev.UID = uid
		s.devices.mu.Lock()
		s.devices.live[uid] = dev
		s.devices.mu.Unlock()
	}
	const endpoints = "/Marti/api/clientEndPoints"
	fetch := func(auth map[string]string, path string) string {
		status, body := doReq(t, http.DefaultClient, "GET", plainURL(s, path), nil, auth)
		if status != http.StatusOK {
			t.Errorf("GET %s: %d %.200s", path, status, body)
		}
		return string(body)
	}
	check := func(what, got string, want, hidden []string) {
		t.Helper()
		for _, w := range want {
			if !strings.Contains(got, w) {
				t.Errorf("%s lacks %s: %.500s", what, w, got)
			}
		}
		for _, h := range hidden {
			if strings.Contains(got, h) {
				t.Errorf("%s shows %s: %.500s", what, h, got)
			}
		}
	}
	check("the device list", fetch(red, endpoints), []string{"RED-1", "RED-OLD", `"lastStatus":"Connected"`, `"lastStatus":"Disconnected"`}, nil)
	check("the connected list", fetch(red, endpoints+"?showCurrentlyConnectedClients=true"), []string{"RED-1"}, []string{"RED-OLD"})
	check("the recent list", fetch(red, endpoints+"?secAgo=60"), []string{"RED-1"}, []string{"RED-OLD"})
	check("another group's list", fetch(blue, endpoints), nil, []string{"RED-1", "RED-OLD"})
	check("the subscriptions", fetch(red, "/Marti/api/subscriptions/all"), []string{"RedOne"}, nil)
	check("another group's subscriptions", fetch(blue, "/Marti/api/subscriptions/all"), nil, []string{"RedOne"})
	box := "/Marti/api/cot/sa?left=%s&right=5&top=5&bottom=0"
	check("the map area", fetch(red, strings.Replace(box, "%s", "0", 1)), []string{"RED-1"}, nil)
	check("an area elsewhere", fetch(red, strings.Replace(box, "%s", "4", 1)), nil, []string{"RED-1"})
	check("another group's map", fetch(blue, "/Marti/api/cot/sa"), nil, []string{"RED-1"})
	waitFor(t, "the event to reach the history", 5*time.Second, func() bool {
		return strings.Contains(fetch(red, "/Marti/api/cot/xml/RED-1/all?secago=60"), "RedOne")
	})
	stamp := func(d time.Duration) string { return url.QueryEscape(time.Now().Add(d).UTC().Format(time.RFC3339)) }
	check("the hour", fetch(red, "/Marti/api/cot/xml/RED-1/all?start="+stamp(-time.Hour)+"&end="+stamp(time.Hour)), []string{"RedOne"}, nil)
	check("an earlier hour", fetch(red, "/Marti/api/cot/xml/RED-1/all?start="+stamp(-2*time.Hour)+"&end="+stamp(-time.Hour)), nil, []string{"RedOne"})
	check("another group's history", fetch(blue, "/Marti/api/cot/xml/RED-1/all"), nil, []string{"RedOne"})
}

func TestFilePagesSearchAndEdit(t *testing.T) {
	s := newTestServer(t, nil)
	red, blue := addMember(t, s, "red", "Red"), addMember(t, s, "blue", "Blue")
	upload := "/Marti/sync/upload?name=plan.txt&uid=PLAN&keywords=alpha,beta&tool=maps&creatorUid=PHONE&latitude=47.5"
	runCalls(t, s, red, []apiCall{
		{"POST", upload, "the plan", 200, `"Latitude":"47.5"`},
		{"PUT", "/Marti/sync/content?name=plain.txt&uid=PLAIN", "plain", 200, `"Keywords":[]`},
	})
	plan, _ := s.res.Get("PLAN")
	const search = "/Marti/sync/search"
	for query, count := range map[string]string{
		"": "2", "?tool=maps": "1", "?uid=PLAN": "1", "?hash=" + plan.Hash: "1", "?name=PLAN": "1", "?mimetype=none/none": "0",
		"?creatorUid=PHONE": "1", "?keywords=BETA": "1", "?keyword=gamma": "0", "?creatorUid=OTHER": "0", "?hash=" + strings.Repeat("0", 64): "0",
	} {
		runCalls(t, s, red, []apiCall{{"GET", search + query, "", 200, `"resultCount":` + count}})
	}
	file := "/Marti/api/files/" + plan.Hash
	meta := "/Marti/sync/content?hash=" + plan.Hash
	runCalls(t, s, blue, []apiCall{
		{"GET", search, "", 200, `"resultCount":0`},
		{"GET", meta, "", 404, "File not found"},
		{"GET", file, "", 404, "File not found"},
		{"DELETE", file, "", 404, "File not found"},
		{"GET", "/Marti/sync/missionquery?hash=" + plan.Hash, "", 404, "File not found"},
		{"GET", "/Marti/api/files/metadata", "", 200, `"data":[]`},
	})
	reader := addMember(t, s, "reader", "Red")
	runCalls(t, s, reader, []apiCall{
		{"GET", meta, "", 200, "the plan"},
		{"DELETE", file, "", 403, "only the submitter"},
	})
	runCalls(t, s, red, []apiCall{
		{"GET", "/Marti/sync/content", "", 400, "hash or uid is required"},
		{"GET", "/Marti/sync/missionquery?hash=" + plan.Hash, "", 200, "/Marti/sync/content?hash=PLAN"},
		{"GET", "/Marti/api/files/metadata?name=plan", "", 200, "plan.txt"},
		{"GET", "/Marti/api/files/metadata?name=other", "", 200, `"data":[]`},
		{"GET", "/Marti/api/files/metadata?missionPackage=true", "", 200, `"data":[]`},
	})
	if err := s.res.blobs.Delete(plan.Hash); err != nil {
		t.Fatal(err)
	}
	runCalls(t, s, red, []apiCall{
		{"GET", meta, "", 404, "File content missing"},
		{"DELETE", file, "", 200, ""},
		{"DELETE", "/Marti/sync/delete?uid=PLAN", "", 404, "File not found"},
	})
	breakStorage(t, s)
	runCalls(t, s, red, []apiCall{
		{"POST", upload, "again", 500, "upload failed"},
		{"DELETE", "/Marti/sync/delete?uid=PLAIN", "", 500, ""},
	})
}

func TestFileDetailsNeedTheSubmitter(t *testing.T) {
	s := newTestServer(t, nil)
	red, reader, blue := addMember(t, s, "red", "Red"), addMember(t, s, "reader", "Red"), addMember(t, s, "blue", "Blue")
	res := storeTestFile(t, s, "NOTE", "a note", "red", "Red")
	base := "/Marti/api/sync/metadata/" + res.Hash
	for _, part := range []string{"/tool", "/keywords"} {
		runCalls(t, s, blue, []apiCall{{"PUT", base + part, `["k"]`, 404, "File not found"}})
		runCalls(t, s, reader, []apiCall{{"PUT", base + part, `["k"]`, 403, "only the submitter"}})
	}
	runCalls(t, s, reader, []apiCall{{"PUT", base + "/expiration?expiration=5", "", 404, "File not found"}})
	runCalls(t, s, red, []apiCall{
		{"GET", base + "/tool", "", 200, "a note"},
		{"PUT", base + "/tool", `""`, 200, ""},
		{"PUT", base + "/keywords", `{`, 400, "list of keywords"},
		{"PUT", base + "/keywords", `["a","b"]`, 200, ""},
		{"PUT", base + "/keywords", `["b","c"]`, 200, ""},
		{"PUT", base + "/expiration?expiration=soon", "", 400, "seconds since 1970"},
		{"PUT", base + "/expiration?expiration=4102444800", "", 200, ""},
	})
	saved, _ := s.res.Get("NOTE")
	if saved.Tool != "public" || !slices.Equal(saved.Keywords, []string{"a", "b", "c"}) || saved.Expiration != 4102444800 {
		t.Errorf("the details are %+v", saved)
	}
	breakStorage(t, s)
	runCalls(t, s, red, []apiCall{
		{"PUT", base + "/tool", `"maps"`, 500, ""},
		{"PUT", base + "/keywords", `["d"]`, 500, ""},
		{"PUT", base + "/expiration?expiration=-1", "", 500, ""},
	})
}

func TestOldFilesAreRemoved(t *testing.T) {
	s := newTestServer(t, func(c *Config) { c.Retention.FileDays, c.Retention.PackageDays = 30, 10 })
	age := func(uid string, days int, change func(*Resource)) {
		t.Helper()
		storeTestFile(t, s, uid, "content of "+uid, "red", "Red")
		if _, err := s.res.Update(uid, func(r *Resource) {
			r.Submitted = time.Now().AddDate(0, 0, -days)
			change(r)
		}); err != nil {
			t.Fatal(err)
		}
	}
	age("ENDED", 0, func(r *Resource) { r.Expiration = 5 })
	age("OLD", 40, func(*Resource) {})
	age("OLD-PACKAGE", 20, func(r *Resource) { r.Package = true })
	age("RECENT", 20, func(*Resource) {})
	age("PROFILE", 400, func(r *Resource) { r.Connection = true })
	s.expireResources()
	for uid, kept := range map[string]bool{"ENDED": false, "OLD": false, "OLD-PACKAGE": false, "RECENT": true, "PROFILE": true} {
		if _, ok := s.res.Get(uid); ok != kept {
			t.Errorf("%s kept is %v, want %v", uid, ok, kept)
		}
	}
}

func TestPluginRepositoryPages(t *testing.T) {
	s := newTestServer(t, nil)
	const repo = "/api/packages"
	runCalls(t, s, nil, []apiCall{{"GET", repo + "/repositories.inf", "", 404, ""}, {"GET", repo + "/none.apk", "", 404, ""}})
	apk, icon := storeTestFile(t, s, "", "apk data", ""), storeTestFile(t, s, "", "icon data", "")
	for _, pl := range []Plugin{
		{ID: "1", Name: "Tracker", Package: "org.example.tracker", File: "tracker.apk", Hash: apk.Hash, Icon: "tracker.png", IconHash: icon.Hash, ATAKVersion: "5.5.0", Size: 8, Connection: true},
		{Name: "Anywhere", Package: "org.example.any", File: "any.apk", Hash: strings.Repeat("0", 64), Enrollment: true},
	} {
		if _, err := s.profiles.PutPlugin(pl); err != nil {
			t.Fatal(err)
		}
	}
	runCalls(t, s, nil, []apiCall{
		{"GET", repo + "/repositories.inf", "", 200, "5.5.0\n"},
		{"GET", repo + "/product.inf", "", 200, "Android,plugin,org.example.tracker,Tracker"},
		{"GET", repo + "/5.4.0/product.inf", "", 200, "Anywhere"},
		{"GET", repo + "/tracker.apk", "", 200, "apk data"},
		{"GET", repo + "/5.5.0/tracker.png", "", 200, "icon data"},
		{"GET", repo + "/any.apk", "", 404, ""},
		{"HEAD", repo + "/product.infz", "", 200, ""},
	})
	_, old := doReq(t, http.DefaultClient, "GET", plainURL(s, repo+"/5.4.0/product.inf"), nil, nil)
	if strings.Contains(string(old), "Tracker") {
		t.Error("a plugin for another ATAK version is listed")
	}
	_, packed := doReq(t, http.DefaultClient, "GET", plainURL(s, repo+"/product.infz"), nil, nil)
	zr, err := zip.NewReader(bytes.NewReader(packed), int64(len(packed)))
	if err != nil || len(zr.File) != 2 || zr.File[1].Name != "tracker.png" {
		t.Fatalf("the packed list: %v %v", zr, err)
	}
	f, _ := zr.File[1].Open()
	if data, _ := io.ReadAll(f); string(data) != "icon data" {
		t.Errorf("the packed icon is %q", data)
	}
	for class, want := range map[string]string{"class java.lang.boolean": "Boolean", "int": "Integer", "Long": "Long", "double": "Float", "": "String"} {
		if got := javaClass(class); got != "class java.lang."+want {
			t.Errorf("%q became %q", class, got)
		}
	}
	if bundle := s.profileEntries(false, profileFor{}, 0); len(bundle.files) != 1 || bundle.files[0].Name != "tracker.apk" {
		t.Errorf("a connecting device gets %d files", len(bundle.files))
	}
	s.profiles.plugins.Update("1", func(p Plugin, _ bool) (Plugin, bool, error) {
		p.Updated = time.Now().Add(-time.Hour)
		return p, true, nil
	})
	if bundle := s.profileEntries(false, profileFor{}, 60); len(bundle.files) != 0 {
		t.Error("a device that is up to date gets old files again")
	}
}
