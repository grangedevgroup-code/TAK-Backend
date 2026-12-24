package server

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

const (
	stepUser     = "chief"
	stepPassword = "chief-password"
)

// twoStepAdmin adds an administrator who uses two-step sign-in.
func twoStepAdmin(t *testing.T, s *Server) {
	t.Helper()
	if _, err := s.dir.AddUser(stepUser, stepPassword, true, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := s.dir.UpdateUser(stepUser, func(u *User) error {
		u.TwoFactor, u.TOTP = "totp", newTOTPSecret()
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func basicAuth(user, password string) map[string]string {
	r, _ := http.NewRequest("GET", "http://localhost", nil)
	r.SetBasicAuth(user, password)
	return map[string]string{"Authorization": r.Header.Get("Authorization"), "Content-Type": "application/json"}
}

func oauthPasswordToken(t *testing.T, s *Server, user, password string) (string, string) {
	t.Helper()
	form := url.Values{"grant_type": {"password"}, "username": {user}, "password": {password}}
	return oauthTokens(t, s, form)
}

func oauthTokens(t *testing.T, s *Server, form url.Values) (string, string) {
	t.Helper()
	st, b := doReq(t, http.DefaultClient, "POST", plainURL(s, "/oauth/token"), strings.NewReader(form.Encode()),
		map[string]string{"Content-Type": "application/x-www-form-urlencoded"})
	if st != http.StatusOK {
		return "", ""
	}
	return jsonField(t, b, "access_token"), jsonField(t, b, "refresh_token")
}

func bearer(token string) map[string]string {
	return map[string]string{"Authorization": "Bearer " + token, "Content-Type": "application/json"}
}

func TestAPasswordAloneDoesNotGetPastTheSecondStep(t *testing.T) {
	s := newTestServer(t, nil)
	twoStepAdmin(t, s)
	access, refresh := oauthPasswordToken(t, s, stepUser, stepPassword)
	renewed, _ := oauthTokens(t, s, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {refresh}})
	_, copied := doReq(t, http.DefaultClient, "GET", plainURL(s, "/token/access"), nil, basicAuth(stepUser, stepPassword))
	signIns := map[string]map[string]string{
		"password":        basicAuth(stepUser, stepPassword),
		"oauth token":     bearer(access),
		"refreshed token": bearer(renewed),
		"copied token":    bearer(string(copied)),
	}
	refused := []struct{ method, path, body string }{
		{"GET", "/api/users", ""},
		{"DELETE", "/api/account/2fa", `{"password":"` + stepPassword + `"}`},
		{"POST", "/api/account/2fa/totp", "{}"},
		{"PUT", "/api/me/password", `{"current":"` + stepPassword + `","password":"another-password"}`},
		{"POST", "/api/tokens", "{}"},
		{"POST", "/api/connect/enroll", "{}"},
		{"POST", "/api/package/link", "{}"},
		{"GET", "/api/package", ""},
		{"GET", "/Marti/api/tls/makeClientKeyStore", ""},
	}
	for how, headers := range signIns {
		if st, _ := doReq(t, http.DefaultClient, "GET", plainURL(s, "/api/me"), nil, headers); st != http.StatusOK {
			t.Errorf("%s: a device could not sign in: %d", how, st)
		}
		for _, r := range refused {
			if st, _ := doReq(t, http.DefaultClient, r.method, plainURL(s, r.path), strings.NewReader(r.body), headers); st != http.StatusForbidden {
				t.Errorf("%s: %s %s answered %d", how, r.method, r.path, st)
			}
		}
	}
	if u, _ := s.dir.User(stepUser); u.TwoFactor == "" {
		t.Error("the second step was turned off with the password alone")
	}
}

func TestAccountsWithoutASecondStepKeepTheirRights(t *testing.T) {
	s := newTestServer(t, nil)
	s.dir.AddUser("boss", "boss-password", true, nil)
	for _, path := range []string{"/api/users", "/api/package?host=127.0.0.1"} {
		if st, b := doReq(t, http.DefaultClient, "GET", plainURL(s, path), nil, basicAuth("boss", "boss-password")); st != http.StatusOK {
			t.Errorf("%s: %d %s", path, st, b)
		}
	}
}

func TestAPasswordChangeEndsSessionsAndTokens(t *testing.T) {
	s := newTestServer(t, nil)
	s.dir.AddUser("ops", "first-password", false, nil)
	u, _ := s.dir.User("ops")
	session := s.dir.NewSession(u, time.Hour)
	access, refresh := oauthPasswordToken(t, s, "ops", "first-password")
	if err := s.dir.SetPassword("ops", "second-password"); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.dir.SessionFor(session.ID); ok {
		t.Error("the dashboard session outlived the password change")
	}
	if st, _ := doReq(t, http.DefaultClient, "GET", plainURL(s, "/api/me"), nil, bearer(access)); st != http.StatusUnauthorized {
		t.Errorf("the access token still works: %d", st)
	}
	if renewed, _ := oauthTokens(t, s, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {refresh}}); renewed != "" {
		t.Error("the refresh token still works")
	}
}

func TestChangingYourOwnPasswordKeepsYouSignedIn(t *testing.T) {
	s := newTestServer(t, nil)
	s.dir.AddUser("ops", "first-password", false, nil)
	u, _ := s.dir.User("ops")
	mine, other := s.dir.NewSession(u, time.Hour), s.dir.NewSession(u, time.Hour)
	headers := map[string]string{"Cookie": sessionCookie + "=" + mine.ID, "X-CSRF-Token": mine.CSRF, "Content-Type": "application/json"}
	body := `{"current":"first-password","password":"second-password"}`
	if st, b := doReq(t, http.DefaultClient, "PUT", plainURL(s, "/api/me/password"), strings.NewReader(body), headers); st != http.StatusOK {
		t.Fatalf("change: %d %s", st, b)
	}
	if _, ok := s.dir.SessionFor(mine.ID); !ok {
		t.Error("the session that changed the password was ended")
	}
	if _, ok := s.dir.SessionFor(other.ID); ok {
		t.Error("another session outlived the password change")
	}
}

func TestSingleUseCodesWorkOnceWhenSentTogether(t *testing.T) {
	s := newTestServer(t, nil)
	s.dir.AddUser("ops", "first-password", false, nil)
	_, tok, err := s.dir.CreateToken("ops", "enroll", "code", time.Hour, 1)
	if err != nil {
		t.Fatal(err)
	}
	link := s.acct.issue("reset", "ops", time.Hour)
	const attempts = 16
	var codes, links atomic.Int32
	var wg sync.WaitGroup
	for range attempts {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if s.dir.ConsumeToken(tok.ID) {
				codes.Add(1)
			}
			if _, ok := s.acct.redeem("reset", link); ok {
				links.Add(1)
			}
		}()
	}
	wg.Wait()
	if codes.Load() != 1 || links.Load() != 1 {
		t.Errorf("enrollment code used %d times, reset link used %d times", codes.Load(), links.Load())
	}
}

func TestARefusedAccountUpdateChangesNothing(t *testing.T) {
	s := newTestServer(t, nil)
	s.dir.AddUser("boss", "boss-password", true, []string{"Blue"})
	body := `{"admin":false,"password":"another-password","in":["Red"]}`
	if st, _ := doReq(t, http.DefaultClient, "PUT", plainURL(s, "/api/users/boss"), strings.NewReader(body), basicAuth("boss", "boss-password")); st != http.StatusBadRequest {
		t.Fatalf("update: %d", st)
	}
	if _, err := s.dir.CheckPassword("1.1.1.1", "boss", "boss-password"); err != nil {
		t.Error("the refused update changed the password")
	}
	if u, _ := s.dir.User("boss"); !containsFold(u.In, "Blue") {
		t.Errorf("the refused update changed the groups to %v", u.In)
	}
}

func TestSingleSignOnRefusesOtherAppsAndDisabledAccounts(t *testing.T) {
	idp, sign := fakeIdP(t)
	issuer := idp.URL + "/realms/tak"
	s := newTestServer(t, func(c *Config) {
		c.OAuth = OAuthConfig{Enabled: true, Issuer: issuer, ClientID: "tak"}
	})
	token := func(audience string) map[string]string {
		return bearer(sign(map[string]any{
			"iss": issuer, "aud": audience, "preferred_username": "medic7", "exp": time.Now().Add(time.Hour).Unix(),
		}))
	}
	status := func(headers map[string]string) int {
		st, _ := doReq(t, http.DefaultClient, "GET", plainURL(s, "/api/me"), nil, headers)
		return st
	}
	if st := status(token("payroll")); st != http.StatusUnauthorized {
		t.Errorf("a token for another app was accepted: %d", st)
	}
	mine := token("tak")
	if st := status(mine); st != http.StatusOK {
		t.Fatalf("sign-in: %d", st)
	}
	s.dir.UpdateUser("medic7", func(u *User) error { u.Disabled = true; return nil })
	if st := status(mine); st != http.StatusUnauthorized {
		t.Errorf("a disabled account still works with a token used before: %d", st)
	}
	if st := status(token("tak")); st != http.StatusUnauthorized {
		t.Errorf("a disabled account signed in with a new token: %d", st)
	}
}

func jsonField(t *testing.T, body []byte, name string) string {
	t.Helper()
	var fields map[string]any
	if err := json.Unmarshal(body, &fields); err != nil {
		t.Fatalf("%v in %s", err, body)
	}
	value, _ := fields[name].(string)
	return value
}

func TestEmailedLinksUseTheServersOwnAddress(t *testing.T) {
	s := newTestServer(t, func(c *Config) { c.Address = "tak.example.org"; c.ExtraNames = []string{"10.0.0.5"} })
	for host, want := range map[string]string{
		"evil.example:8080": "http://tak.example.org:8080", "10.0.0.5:8080": "http://10.0.0.5:8080",
	} {
		r, _ := http.NewRequest(http.MethodPost, "/", nil)
		r.Host = host
		if got := s.publicBase(r); got != want {
			t.Errorf("a request to %s gives links to %s, want %s", host, got, want)
		}
	}
}

func TestANewGroupDoesNotSeeADeletedGroupsMessages(t *testing.T) {
	s := newTestServer(t, nil)
	s.dir.EnsureGroup("Old", "", false)
	before := s.dir.Mask([]string{"Old"})
	if err := s.dir.DeleteGroup("Old"); err != nil {
		t.Fatal(err)
	}
	s.dir.EnsureGroup("New", "", false)
	if s.dir.Mask([]string{"New"}).Intersects(before) {
		t.Error("the new group took over the deleted group's messages")
	}
}
