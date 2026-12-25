package server

import (
	"archive/zip"
	"bytes"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/pki"
)

func zipText(t *testing.T, data []byte) map[string]string {
	t.Helper()
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatalf("%v in %.100q", err, data)
	}
	out := map[string]string{}
	for _, f := range z.File {
		r, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		text, err := io.ReadAll(r)
		r.Close()
		if err != nil {
			t.Fatal(err)
		}
		out[f.Name[strings.LastIndex(f.Name, "/")+1:]] = string(text)
	}
	return out
}

func TestKeyStoresAreMadeForTheRightPerson(t *testing.T) {
	s := newTestServer(t, nil)
	blue, admin := addMember(t, s, "blue", "Blue"), adminHeaders(t, s)
	const page = "/Marti/api/tls/makeClientKeyStore"
	runCalls(t, s, nil, []apiCall{{"GET", page, "", 401, ""}})
	runCalls(t, s, blue, []apiCall{{"GET", page + "?cn=boss", "", 403, "only create certificates for yourself"}})
	runCalls(t, s, admin, []apiCall{{"GET", page + "?cn=nobody", "", 404, "no such user"}})
	for user, call := range map[string]struct {
		headers map[string]string
		query   string
	}{"own": {blue, "?clientUid=B-1"}, "chosen by an administrator": {admin, "?cn=blue&clientUid=B-2"}} {
		status, body := doReq(t, http.DefaultClient, http.MethodGet, plainURL(s, page+call.query), nil, call.headers)
		store, err := pki.DecodePKCS12(body, s.Config().Certificates.Password)
		if status != http.StatusOK || err != nil {
			t.Fatalf("%s: %d %v", user, status, err)
		}
		if store.Cert == nil || store.Cert.Subject.CommonName != "blue" {
			t.Errorf("%s: the certificate is for %v", user, store.Cert)
		}
	}
	u, _ := s.dir.User("blue")
	if len(u.Certs) != 2 {
		t.Errorf("%d certificates are recorded, want 2", len(u.Certs))
	}
}

func TestBadCertificateRequestsAreRefused(t *testing.T) {
	s := newTestServer(t, nil)
	blue := addMember(t, s, "blue", "Blue")
	_, request := newCSR(t, "blue")
	secret, _, err := s.dir.CreateToken("blue", "enroll", "code", time.Hour, 1)
	if err != nil {
		t.Fatal(err)
	}
	const page = "/Marti/api/tls/signClient/v2?clientUid=B-1"
	runCalls(t, s, nil, []apiCall{{"POST", page, request, 401, ""}})
	runCalls(t, s, blue, []apiCall{{"POST", page, "not a request", 400, "invalid certificate request"}})
	code := basicAuth("blue", secret)
	code["Accept"] = "text/plain"
	runCalls(t, s, code, []apiCall{{"POST", page, request, 200, "signedCert"}, {"POST", page, request, 401, ""}})
	breakStorage(t, s)
	runCalls(t, s, blue, []apiCall{
		{"POST", page, request, 500, "could not save the certificate record"},
		{"POST", "/Marti/api/tls/signClient", request, 500, "could not save the certificate record"},
		{"GET", "/Marti/api/tls/makeClientKeyStore", "", 500, "could not save the certificate record"},
	})
}

func TestProfilesHoldWhatTheAdministratorSetUp(t *testing.T) {
	s := newTestServer(t, nil)
	blue, red := addMember(t, s, "blue", "Blue"), addMember(t, s, "red", "Red")
	hash := uploadPackage(t, s, "notes.txt", []byte("file for the tool"), "B-1")
	runCalls(t, s, blue, []apiCall{{"GET", "/Marti/api/device/profile/connection", "", 204, ""}, {"GET", "/Marti/api/device/profile/tool/planner", "", 204, ""}})
	for _, item := range []ProfileItem{
		{Kind: "pref", Key: "everyone", Class: "string", Value: "yes", Enrollment: true, Connection: true},
		{Kind: "pref", Key: "tool_key", Class: "boolean", Value: "true", Tool: "planner"},
		{Kind: "pref", Key: "blue_key", Class: "string", Value: "blue", Tool: "Planner", Group: "Blue"},
		{Kind: "pref", Key: "device_key", Class: "string", Value: "device", Tool: "planner", ClientUID: "B-9"},
		{Kind: "file", Name: "notes.txt", Hash: hash, Tool: "planner"},
		{Kind: "file", Name: "lost.txt", Hash: strings.Repeat("0", 64), Tool: "planner"},
	} {
		if _, err := s.profiles.PutItem(item); err != nil {
			t.Fatal(err)
		}
	}
	profile := func(headers map[string]string, path string) map[string]string {
		t.Helper()
		status, body := doReq(t, http.DefaultClient, http.MethodGet, plainURL(s, path), nil, headers)
		if status != http.StatusOK {
			t.Fatalf("%s gave %d %.200s", path, status, body)
		}
		return zipText(t, body)
	}
	for path, wanted := range map[string]string{
		"/Marti/api/tls/profile/enrollment?clientUid=B-1":       "everyone",
		"/Marti/api/device/profile/connection?syncSecago=3600":  "everyone",
		"/Marti/api/device/profile/tool/planner?syncSecago=600": "tool_key",
	} {
		if files := profile(blue, path); !strings.Contains(files["preference.pref"], wanted) {
			t.Errorf("%s holds %v", path, files)
		}
	}
	mine, theirs := profile(blue, "/Marti/api/device/profile/tool/planner?clientUid=B-9"), profile(red, "/Marti/api/device/profile/tool/planner")
	if !strings.Contains(mine["preference.pref"], "blue_key") || !strings.Contains(mine["preference.pref"], "device_key") || mine["notes.txt"] != "file for the tool" {
		t.Errorf("the member's profile holds %v", mine)
	}
	if strings.Contains(theirs["preference.pref"], "blue_key") || strings.Contains(theirs["preference.pref"], "device_key") {
		t.Errorf("another group's profile holds %v", theirs)
	}
	if _, listed := mine["lost.txt"]; listed {
		t.Error("a file that is gone is in the profile")
	}
	page := "/Marti/api/device/profile/tool/" + url.PathEscape("no such tool")
	runCalls(t, s, blue, []apiCall{{"GET", page, "", 204, ""}})
}

func TestAProfileIsNotGivenToSomeoneNamingAnotherDevice(t *testing.T) {
	s := newTestServer(t, nil)
	blue, red, admin := addMember(t, s, "blue", "Blue"), addMember(t, s, "red", "Red"), adminHeaders(t, s)
	device := signedInDevice(t, s, "blue", "B-1", "BLUE")
	s.devices.Seen(device, "connected")
	for _, item := range []ProfileItem{{Key: "group_key", Value: "for blue", Group: "Blue"}, {Key: "device_key", Value: "for B-1", ClientUID: "B-1"}} {
		item.Enrollment, item.Connection = true, true
		if _, err := s.profiles.PutItem(item); err != nil {
			t.Fatal(err)
		}
	}
	plan := storeTestFile(t, s, "PLAN", "blue's plan", "blue", "Blue")
	if _, err := s.res.Update(plan.UID, func(r *Resource) { r.Enrollment, r.Connection = true, true }); err != nil {
		t.Fatal(err)
	}
	seen := func(headers map[string]string, path string) string {
		_, body := doReq(t, http.DefaultClient, http.MethodGet, plainURL(s, path), nil, headers)
		if len(body) == 0 {
			return ""
		}
		files := zipText(t, body)
		return files["preference.pref"] + files["file.txt"]
	}
	for _, online := range []bool{true, false} {
		if !online {
			s.hub.Remove(device)
		}
		for _, path := range []string{"/Marti/api/tls/profile/enrollment?clientUid=B-1", "/Marti/api/device/profile/connection?clientUid=B-1"} {
			for _, secret := range []string{"group_key", "device_key", "blue's plan"} {
				if strings.Contains(seen(red, path), secret) {
					t.Errorf("online %v: someone else got %s from %s", online, secret, path)
				}
				if !strings.Contains(seen(blue, path), secret) {
					t.Errorf("online %v: the owner did not get %s from %s", online, secret, path)
				}
			}
			if !strings.Contains(seen(admin, path), "device_key") {
				t.Errorf("online %v: an administrator did not get the device's profile from %s", online, path)
			}
		}
	}
}
