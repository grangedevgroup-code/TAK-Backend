package server

import (
	"archive/zip"
	"bytes"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDeviceProfilePages(t *testing.T) {
	s := newTestServer(t, nil)
	admin := adminHeaders(t, s)
	member, outsider := addMember(t, s, "mia", "Red"), addMember(t, s, "zoe", "Blue")
	const base = "/Marti/api/device/profile/"
	if err := os.MkdirAll(filepath.Join(s.profileDirRoot(), "maps"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.profileDirRoot(), "maps", "area.kml"), []byte("area"), 0o600); err != nil {
		t.Fatal(err)
	}
	long := strings.Repeat("x", maxProfileNameChars+1)
	runCalls(t, s, admin, []apiCall{
		{"POST", base + long, "", 400, "invalid profile name"}, {"POST", base + "kit?type=Enrollment&group=Red", "", 200, `"applyOnEnrollment":true`},
		{"POST", base + "KIT", "", 409, "already exists"}, {"POST", base + "other", "", 200, `"applyOnConnect":true`},
		{"GET", base + "none", "", 404, "no profile named none"}, {"PUT", base + "none", "{}", 404, ""}, {"DELETE", base + "none", "", 404, "no such profile"},
		{"GET", base + "none/files", "", 404, ""}, {"PUT", base + "none/file?filename=a", "a", 404, ""}, {"DELETE", base + "none/directories", "", 404, ""},
		{"GET", base + "none/missionpackage", "", 404, ""}, {"GET", base + "kit/missionpackage", "", 404, "has no files"},
		{"PUT", base + "kit", "[", 400, "expected a JSON profile"}, {"PUT", base + "kit", `{"name":"other"}`, 409, "already exists"},
		{"PUT", base + "kit", `{"name":" Field kit ","active":true,"applyOnEnrollment":false,"applyOnConnect":true,"groups":["Red"]}`, 200, `"name":"Field kit"`},
		{"PUT", base + "Field%20kit/file", "a", 400, "filename is required"},
		{"PUT", base + "Field%20kit/file?filename=plan.txt", "first", 200, `"id":1`}, {"PUT", base + "Field%20kit/file?filename=plan.txt", "second", 200, `"id":1`},
		{"GET", base + "Field%20kit/file/1", "", 200, "second"}, {"GET", base + "other/file/1", "", 404, "no such file"}, {"DELETE", base + "other/file/1", "", 404, "no such file"},
		{"PUT", base + "Field%20kit/directories/maps", "", 200, "maps"}, {"GET", base + "Field%20kit/directories", "", 200, "maps"},
	})
	entries, err := filepath.Glob(filepath.Join(s.DataDir, "profile-files", "*", "*"))
	if err != nil || len(entries) > 1 {
		t.Errorf("replacing a file left %d copies, error %v", len(entries), err)
	}
	runCalls(t, s, member, []apiCall{{"GET", base + "Field%20kit/missionpackage", "", 200, "plan.txt"}, {"HEAD", base + "Field%20kit/missionpackage", "", 200, ""}})
	runCalls(t, s, outsider, []apiCall{{"GET", base + "Field%20kit/missionpackage", "", 403, "your groups"}})

	device := signedInDevice(t, s, "mia", "PHONE-1", "Mia")
	runCalls(t, s, admin, []apiCall{
		{"POST", base + "Field%20kit/send", "[]", 400, "client UIDs"}, {"POST", base + "other/send", `["PHONE-1"]`, 400, "has no files"},
		{"POST", base + "Field%20kit/send", `["Mia"," "]`, 200, ""},
	})
	if m, ok := device.out.Next(); !ok {
		t.Error("the profile was not sent to the device")
	} else if m.Event.Type != "b-f-t-r" || !strings.Contains(m.Event.String(), "Field kit.zip") {
		t.Errorf("the device received %s", m.Event)
	}
	connected := plainURL(s, base+"connection?clientUid=PHONE-1&syncSecago=60")
	if st, body := doReq(t, http.DefaultClient, "GET", connected, nil, member); st != 200 || !strings.Contains(string(body), "area.kml") {
		t.Errorf("the connection profile is %d %.200q", st, body)
	}
	runCalls(t, s, admin, []apiCall{
		{"PUT", base + "Field%20kit", `{"type":"Tool","tool":"medic","groupNames":[]}`, 200, `"tool":"medic"`},
		{"GET", base + "tool/medic/file?clientUid=PHONE-1&syncSecago=60&relativePath=plan.txt", "", 200, "plan.txt"},
		{"GET", base + "tool/medic/file?relativePath=none.txt", "", 204, ""}, {"GET", base + "tool/none/file", "", 204, ""},
	})
	file := s.devProfiles.filesOf(1)[0]
	s.devProfiles.blobs.Delete(file.Hash)
	runCalls(t, s, admin, []apiCall{
		{"GET", base + "Field%20kit/file/1", "", 404, "file data missing"}, {"DELETE", base + "Field%20kit/file/1", "", 200, ""},
		{"DELETE", base + "Field%20kit/directories", "", 200, ""}, {"PUT", base + "Field%20kit", `{"active":false}`, 200, `"active":false`},
		{"GET", base + "tool/medic/file", "", 204, ""}, {"DELETE", base + "1", "", 200, ""},
	})
	breakStorage(t, s)
	runCalls(t, s, admin, []apiCall{
		{"POST", base + "late", "", 500, "error"}, {"PUT", base + "other", "{}", 500, "error"}, {"PUT", base + "other/file?filename=a", "a", 500, "error"},
	})
}

func TestAFileThatCannotBeReadDoesNotSpoilAProfile(t *testing.T) {
	s := newTestServer(t, nil)
	admin := adminHeaders(t, s)
	folder := filepath.Join(s.profileDirRoot(), "maps")
	if err := os.MkdirAll(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	for name, mode := range map[string]os.FileMode{"area.kml": 0o600, "locked.kml": 0} {
		if err := os.WriteFile(filepath.Join(folder, name), []byte(name), mode); err != nil {
			t.Fatal(err)
		}
	}
	for name, target := range map[string]string{"folder": t.TempDir(), "gone": filepath.Join(folder, "none")} {
		if err := os.Symlink(target, filepath.Join(folder, name)); err != nil {
			t.Log("this system makes no links:", err)
		}
	}
	const base = "/Marti/api/device/profile/kit"
	runCalls(t, s, admin, []apiCall{{"POST", base, "", 200, ""}, {"PUT", base + "/directories/maps", "", 200, "maps"}})
	status, body := doReq(t, http.DefaultClient, "GET", plainURL(s, base+"/missionpackage"), nil, admin)
	archive, err := zip.NewReader(bytes.NewReader(body), int64(len(body)))
	if status != http.StatusOK || err != nil {
		t.Fatalf("the package is %d with %d bytes: %v", status, len(body), err)
	}
	if _, err := archive.Open("maps/area.kml"); err != nil {
		t.Error("the file that can be read is missing:", err)
	}
	if _, err := archive.Open("maps/gone"); err == nil {
		t.Error("a link to nothing is in the package")
	}
}
