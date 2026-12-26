package server

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"encoding/pem"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"
)

func adminToken(t *testing.T, s *Server) map[string]string {
	t.Helper()
	s.dir.AddUser("root", "root-password", true, nil)
	tok, _, err := s.dir.CreateToken("root", "api", "t", time.Hour, 0)
	if err != nil {
		t.Fatal(err)
	}
	return map[string]string{"Authorization": "Bearer " + tok, "Content-Type": "application/json"}
}

func TestCertAdminAPI(t *testing.T) {
	s := newTestServer(t, nil)
	a := adminToken(t, s)
	s.dir.AddUser("alice", "correct-horse", false, nil)
	c := httpsClient(s, nil)
	enroll := "https://127.0.0.1:" + strconv.Itoa(s.Config().Ports.Enroll)
	for i := 0; i < 2; i++ {
		_, csr := newCSR(t, "alice")
		if st, body := doReq(t, c, "POST", enroll+"/Marti/api/tls/signClient/v2?clientUid=ANDROID-alice&version=3", strings.NewReader(csr), map[string]string{"basic": "alice:correct-horse", "Accept": "application/json"}); st != 200 {
			t.Fatalf("enroll: %d %s", st, body)
		}
		time.Sleep(20 * time.Millisecond)
	}
	get := func(path string) []map[string]any {
		st, body := doReq(t, http.DefaultClient, "GET", plainURL(s, path), nil, a)
		var env struct {
			Data []map[string]any `json:"data"`
		}
		if st != 200 || json.Unmarshal(body, &env) != nil {
			t.Fatalf("%s: %d %s", path, st, body)
		}
		return env.Data
	}
	all := get("/Marti/api/certadmin/cert?username=alice")
	if len(all) != 2 || all[0]["hash"] == "" ||
		!strings.Contains(all[0]["certificate"].(string), "BEGIN CERTIFICATE") {
		t.Fatalf("list: %v", all)
	}
	if active := get("/Marti/api/certadmin/cert/active"); len(active) != 1 {
		t.Fatalf("active: %d", len(active))
	}
	if replaced := get("/Marti/api/certadmin/cert/replaced"); len(replaced) != 1 {
		t.Fatalf("replaced: %d", len(replaced))
	}
	hash := all[0]["hash"].(string)
	st, body := doReq(t, http.DefaultClient, "GET", plainURL(s, "/Marti/api/certadmin/cert/"+hash+"/download"), nil, a)
	if st != 200 || !strings.HasPrefix(string(body), "-----BEGIN CERTIFICATE-----") {
		t.Fatalf("download: %d", st)
	}
	id := strconv.FormatInt(int64(all[0]["id"].(float64)), 10)
	if st, _ := doReq(t, http.DefaultClient, "DELETE", plainURL(s, "/Marti/api/certadmin/cert/revoke/"+id), nil, a); st != 200 {
		t.Fatal("revoke failed")
	}
	if revoked := get("/Marti/api/certadmin/cert/revoked"); len(revoked) != 1 || revoked[0]["revocationDate"] == nil {
		t.Fatalf("revoked: %v", revoked)
	}
	u, _ := s.dir.User("alice")
	if !s.dir.IsRevoked(u.Certs[len(u.Certs)-1].Serial) && !s.dir.IsRevoked(u.Certs[0].Serial) {
		t.Fatal("certificate not revoked in the directory")
	}
	if st, _ := doReq(t, http.DefaultClient, "GET", plainURL(s, "/Marti/api/certadmin/cert"), nil, map[string]string{"basic": "alice:correct-horse"}); st != http.StatusForbidden {
		t.Fatalf("non-admin listed certificates: %d", st)
	}
}

func TestCertificatesAreDownloadedAndDeleted(t *testing.T) {
	s := newTestServer(t, nil)
	admin := adminHeaders(t, s)
	record := func(name string, rec CertRecord) {
		t.Helper()
		if err := s.dir.RecordCert(name, rec); err != nil {
			t.Fatal(err)
		}
	}
	const day = 24 * time.Hour
	for _, name := range []string{"alice", "bob"} {
		addMember(t, s, name, "Blue")
		_, cert := clientPair(t, s, name)
		record(name, newCertRecord(cert, "", "package"))
	}
	record("bob", CertRecord{Serial: "0a0b", Hash: "0a0b", Created: time.Now().Add(-2 * day), Expires: time.Now().Add(-day)})
	const certs = "/Marti/api/certadmin/cert"
	serial := func(name string) string {
		u, _ := s.dir.User(name)
		return u.Certs[0].Serial
	}
	both := serial("alice") + "," + serial("bob") + ", ,0a0b"
	st, body := doReq(t, http.DefaultClient, "GET", plainURL(s, certs+"/download/"+url.PathEscape(both)), nil, admin)
	zr, err := zip.NewReader(bytes.NewReader(body), int64(len(body)))
	if st != 200 || err != nil || len(zr.File) != 2 {
		t.Fatalf("the certificates came as %d, %v", st, err)
	}
	for _, f := range zr.File {
		r, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		text, _ := io.ReadAll(r)
		if block, _ := pem.Decode(text); block == nil || !strings.HasSuffix(f.Name, ".pem") {
			t.Errorf("%s holds %q", f.Name, text)
		}
	}
	runCalls(t, s, admin, []apiCall{
		{"GET", certs + "/expired", "", 200, `"serialNumber":"0a0b"`},
		{"GET", certs + "/0a0b", "", 200, `"userDn":"bob"`},
		{"GET", certs + "/none", "", 404, "certificate not found"},
		{"GET", certs + "/0a0b/download", "", 404, "issued before certificates were kept"},
		{"GET", certs + "/0a0b/odd", "", 404, ""},
		{"DELETE", certs + "/none", "", 404, "certificate not found"},
		{"DELETE", certs + "/delete/0a0b," + serial("alice"), "", 200, ""},
	})
	alice, _ := s.dir.User("alice")
	bob, _ := s.dir.User("bob")
	if len(alice.Certs) != 0 || len(bob.Certs) != 1 || !s.dir.IsRevoked("0a0b") {
		t.Errorf("after deleting two certificates alice has %d and bob %d", len(alice.Certs), len(bob.Certs))
	}
	breakStorage(t, s)
	runCalls(t, s, admin, []apiCall{{"DELETE", certs + "/" + serial("bob"), "", 500, "error"}})
}
