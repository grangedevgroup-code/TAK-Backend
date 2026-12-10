package server

import (
	"encoding/json"
	"net/http"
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
