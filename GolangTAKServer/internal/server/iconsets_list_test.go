package server

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"image/png"
	"net/http"
	"strconv"
	"strings"
	"testing"
)

func TestIconsetsListKeepsAtakIconTypes(t *testing.T) {
	s := newTestServer(t, nil)
	headers := adminToken(t, s)
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	f, _ := zw.Create("iconset.xml")
	f.Write([]byte(`<iconset version="1" name="Google" uid="f7f71666-8b28-4b57-9fbb-e38e61d33b79">` +
		`<icon name="airports.png" type2525b="a-u-A"/></iconset>`))
	for _, name := range []string{"Google/airports.png", "Google/red-pushpin.png"} {
		f, _ = zw.Create(name)
		png.Encode(f, renderTypeIcon("a-u-G", "", "", false))
	}
	zw.Close()
	upload := map[string]string{"Authorization": headers["Authorization"], "Content-Type": "application/zip"}
	if status, body := doReq(t, http.DefaultClient, "POST", plainURL(s, "/Marti/api/iconset"), &buf, upload); status != 200 {
		t.Fatalf("upload: %d %s", status, body)
	}
	status, body := doReq(t, http.DefaultClient, "GET", plainURL(s, "/api/iconsets"), nil, headers)
	var sets []iconsetSummary
	if status != http.StatusOK || json.Unmarshal(body, &sets) != nil || len(sets) != 1 {
		t.Fatalf("list: %d %s", status, body)
	}
	types := map[string]string{}
	for _, ic := range sets[0].Icons {
		types[ic.Name] = ic.Type
	}
	if sets[0].Name != "Google" || types["airports.png"] != "a-u-A" || types["red-pushpin.png"] != "" {
		t.Fatalf("icons lost their types: %+v", sets[0])
	}
}

func iconsetZip(t *testing.T, entries ...zipEntry) string {
	t.Helper()
	data, err := buildZip(entries)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestIconsetPages(t *testing.T) {
	s := newTestServer(t, nil)
	admin := adminHeaders(t, s)
	member := addMember(t, s, "mia", "Red")
	const icons = "/Marti/api"
	runCalls(t, s, admin, []apiCall{
		{"GET", icons + "/iconset/all/uid", "", 200, `"data":[]`},
		{"POST", icons + "/iconset", "", 400, "the file was empty"},
		{"POST", icons + "/iconset", "not a zip", 400, "not a zip file"},
		{"POST", icons + "/iconset", iconsetZip(t, zipEntry{Name: "iconset.xml", Data: []byte("<iconset")}), 400, "could not be read"},
		{"POST", icons + "/iconset", iconsetZip(t, zipEntry{Name: "iconset.xml", Data: []byte(`<iconset name="No ID"/>`)}), 400, "no iconset.xml with a uid"},
		{"POST", icons + "/iconset", iconsetZip(t, zipEntry{Name: "a.png", Data: []byte("x")}), 400, "no iconset.xml with a uid"},
		{"POST", icons + "/iconset", iconsetZip(t, zipEntry{Name: "iconset.xml", Data: []byte(`<iconset uid="set-1" name="Shapes"><icon name="fire.svg" type2525b="a-f-G"/></iconset>`)},
			zipEntry{Name: "top.png", Data: []byte("top")}, zipEntry{Name: "Hazards/fire.svg", Data: []byte("<svg/>")}, zipEntry{Name: "Hazards/notes.txt", Data: []byte("skip")}), 200, "uploaded Shapes"},
	})
	runCalls(t, s, member, []apiCall{
		{"GET", icons + "/iconset/all/uid", "", 200, `"data":["set-1"]`},
		{"GET", icons + "/iconseturl/set-1", "", 200, "/Marti/api/icon/set-1/_/top.png"},
		{"GET", icons + "/iconseturl/none", "", 404, "Invalid request"},
		{"GET", icons + "/icon/set-1/_/top.png", "", 200, "top"},
		{"GET", icons + "/icon/set-1/hazards/fire.svg", "", 200, "<svg/>"},
		{"GET", icons + "/icon/set-1/Hazards/ice.svg", "", 404, "no such icon"},
		{"GET", icons + "/icon/none/_/top.png", "", 404, "no such icon"},
		{"GET", icons + "/iconurl?iconsetpath=set-1/Hazards/fire.svg", "", 200, "/Marti/api/icon/set-1/Hazards/fire.svg"},
		{"GET", icons + "/iconurl?iconsetpath=set-1/top.png", "", 200, "/Marti/api/icon/set-1/_/top.png"},
		{"GET", icons + "/iconurl?iconsetpath=a/b/c/d", "", 400, "not enough information"},
		{"GET", icons + "/iconurl?cotType=a-f-G&relative=true", "", 200, "/Marti/api/iconimage?cotType=a-f-G"},
		{"GET", icons + "/iconurl?medevac=true", "", 200, "http"},
		{"GET", icons + "/iconimage?iconsetpath=set-1/Hazards/fire.svg", "", 200, "<svg/>"},
		{"GET", icons + "/iconimage?iconsetpath=none/fire.svg&color=ff00ff00", "", 200, "PNG"},
		{"GET", icons + "/iconimage?groupName=Red", "", 200, "PNG"},
		{"GET", icons + "/iconimage?cotType=a-n-G", "", 200, "PNG"},
		{"GET", icons + "/iconimage?cotType=b-m-p", "", 200, "PNG"},
		{"GET", icons + "/iconimage?medevac=true", "", 200, "PNG"},
		{"POST", icons + "/iconset", "", 403, ""},
	})
	req, err := http.NewRequest("GET", plainURL(s, icons+"/icon/set-1/Hazards/fire.svg"), nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", member["Authorization"])
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if policy := resp.Header.Get("Content-Security-Policy"); !strings.HasPrefix(policy, "sandbox") {
		t.Errorf("an uploaded drawing may run scripts, its policy is %q", policy)
	}
	for i := range maxCachedIcons + 2 {
		doReq(t, http.DefaultClient, "GET", plainURL(s, icons+"/iconimage?role="+strconv.Itoa(i)), nil, member)
	}
	if n := len(s.icons.cache); n > maxCachedIcons {
		t.Errorf("%d drawn icons are kept", n)
	}
	set, _ := s.icons.sets.Get("set-1")
	s.icons.blobs.Delete(set.Icons[0].Hash)
	runCalls(t, s, member, []apiCall{{"GET", icons + "/icon/set-1/" + firstNonEmpty(set.Icons[0].Group, "_") + "/" + set.Icons[0].Name, "", 404, "icon missing"}})
	s.icons.sets.Close()
	runCalls(t, s, admin, []apiCall{{"POST", icons + "/iconset", iconsetZip(t, zipEntry{Name: "iconset.xml", Data: []byte(`<iconset uid="set-2"/>`)}), 500, "Error saving file"}})
}
