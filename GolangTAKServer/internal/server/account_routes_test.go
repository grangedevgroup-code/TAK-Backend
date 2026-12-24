package server

import (
	"crypto/tls"
	"errors"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

var sixDigitCode = regexp.MustCompile(`\b\d{6}\b`)

func currentCode(t *testing.T, secret string) string {
	t.Helper()
	code, err := totpAt(secret, time.Now().Unix()/totpStepSeconds)
	if err != nil {
		t.Fatal(err)
	}
	return code
}

func TestAccountEmailAndTwoFactorByEmail(t *testing.T) {
	freshSignInLimit(t)
	s, mail := emailServer(t, nil)
	mia := addMember(t, s, "mia", "Night")
	runCalls(t, s, mia, []apiCall{
		{"GET", "/api/account", "", 200, `"emailEnabled":true`},
		{"PUT", "/api/account/email", "{", 400, ""},
		{"PUT", "/api/account/email", `{"email":"mia@example.org","password":"wrong"}`, 403, "password is not correct"},
		{"PUT", "/api/account/email", `{"email":"Mia <mia@example.org>","password":"mia-password"}`, 400, "not a valid email"},
		{"POST", "/api/account/2fa/enable", "{", 400, ""},
		{"POST", "/api/account/2fa/enable", `{"method":"email"}`, 400, "add an email address first"},
		{"POST", "/api/account/2fa/enable", `{"method":"carrier pigeon"}`, 400, "method must be"},
		{"PUT", "/api/account/email", `{"email":"mia@example.org","password":"mia-password"}`, 200, `"ok":true`},
		{"POST", "/api/account/2fa/enable", `{"method":"email","code":"123456"}`, 400, ""},
		{"POST", "/api/account/2fa/enable", `{"method":"email"}`, 200, `"codeSent":true`},
	})
	code := sixDigitCode.FindString(mail.last(t))
	runCalls(t, s, mia, []apiCall{
		{"POST", "/api/account/2fa/enable", `{"method":"email","code":"` + code + `"}`, 200, "recoveryCodes"},
	})
	jar, _ := cookiejar.New(nil)
	browser := &http.Client{Jar: jar}
	status, first := postJSON(t, browser, plainURL(s, "/api/login"), map[string]string{"username": "mia", "password": "mia-password"}, nil)
	if status != http.StatusOK || first["twoFactor"] != "email" {
		t.Fatalf("sign-in: %d %v", status, first)
	}
	emailed := sixDigitCode.FindString(mail.last(t))
	verify := func(challenge any, code string) int {
		t.Helper()
		status, _ := postJSON(t, browser, plainURL(s, "/api/login/verify"), map[string]any{"challenge": challenge, "code": code}, nil)
		return status
	}
	if verify("unknown", emailed) != http.StatusUnauthorized || verify(first["challenge"], "000000x") != http.StatusUnauthorized {
		t.Error("a wrong code or sign-in was accepted")
	}
	if verify(first["challenge"], emailed) != http.StatusOK {
		t.Error("the emailed code was refused")
	}
	if status, _ := doReq(t, browser, "GET", plainURL(s, "/api/me"), nil, nil); status != http.StatusOK {
		t.Errorf("not signed in after the second step: %d", status)
	}
	form := url.Values{"username": {"mia"}, "password": {"mia-password"}}.Encode()
	if status, body := doReq(t, http.DefaultClient, "POST", plainURL(s, "/login"), strings.NewReader(form), map[string]string{"Content-Type": "application/x-www-form-urlencoded"}); status != http.StatusForbidden || !strings.Contains(string(body), "two-step") {
		t.Errorf("the plain form skipped the second step: %d %s", status, body)
	}
	if _, err := s.UpdateConfig(func(c *Config) error { c.Email.Port = 1; return nil }); err != nil {
		t.Fatal(err)
	}
	if status, _ := postJSON(t, http.DefaultClient, plainURL(s, "/api/login"), map[string]string{"username": "mia", "password": "mia-password"}, nil); status != http.StatusServiceUnavailable {
		t.Errorf("a code that could not be sent: %d", status)
	}
}

func TestTwoFactorIsTurnedOff(t *testing.T) {
	freshSignInLimit(t)
	s := newTestServer(t, nil)
	admin := adminHeaders(t, s)
	twoStepAdmin(t, s)
	jar, _ := cookiejar.New(nil)
	browser := &http.Client{Jar: jar}
	signIn := func() map[string]string {
		t.Helper()
		_, first := postJSON(t, browser, plainURL(s, "/api/login"), map[string]string{"username": stepUser, "password": stepPassword}, nil)
		u, _ := s.dir.User(stepUser)
		if status, answer := postJSON(t, browser, plainURL(s, "/api/login/verify"), map[string]any{"challenge": first["challenge"], "code": currentCode(t, u.TOTP)}, nil); status != http.StatusOK {
			t.Fatalf("second step: %d %v", status, answer)
		}
		_, me := doReq(t, browser, "GET", plainURL(s, "/api/me"), nil, nil)
		return map[string]string{"X-CSRF-Token": jsonField(t, me, "csrf")}
	}
	csrf := signIn()
	turnOff := func(body string) int {
		t.Helper()
		status, _ := doReq(t, browser, "DELETE", plainURL(s, "/api/account/2fa"), strings.NewReader(body), csrf)
		return status
	}
	if turnOff("{") != http.StatusBadRequest || turnOff(`{"password":"wrong"}`) != http.StatusForbidden {
		t.Error("the second step was turned off without the password")
	}
	if status := turnOff(`{"password":"` + stepPassword + `"}`); status != http.StatusOK {
		t.Fatalf("turning it off: %d", status)
	}
	if u, _ := s.dir.User(stepUser); u.TwoFactor != "" || u.TOTP != "" {
		t.Error("the second step is still on")
	}
	if _, err := s.dir.UpdateUser(stepUser, func(u *User) error { u.TwoFactor, u.Recovery = "email", []string{"x"}; return nil }); err != nil {
		t.Fatal(err)
	}
	runCalls(t, s, admin, []apiCall{
		{"DELETE", "/api/users/nobody/2fa", "", 404, ""},
		{"DELETE", "/api/users/" + stepUser + "/2fa", "", 204, ""},
	})
	if u, _ := s.dir.User(stepUser); u.TwoFactor != "" || u.Recovery != nil {
		t.Error("an administrator could not reset the second step")
	}
}

func TestSignInChallengesExpire(t *testing.T) {
	freshSignInLimit(t)
	s := newTestServer(t, nil)
	twoStepAdmin(t, s)
	begin := func() string {
		t.Helper()
		_, first := postJSON(t, http.DefaultClient, plainURL(s, "/api/login"), map[string]string{"username": stepUser, "password": stepPassword}, nil)
		return first["challenge"].(string)
	}
	verify := func(challenge, code string) int {
		t.Helper()
		status, _ := postJSON(t, http.DefaultClient, plainURL(s, "/api/login/verify"), map[string]string{"challenge": challenge, "code": code}, nil)
		return status
	}
	u, _ := s.dir.User(stepUser)
	expire := func(challenge string) {
		s.acct.mu.Lock()
		s.acct.challenges[challenge].expires = time.Now().Add(-time.Second)
		s.acct.mu.Unlock()
	}
	old := begin()
	expire(old)
	if verify(old, currentCode(t, u.TOTP)) != http.StatusUnauthorized {
		t.Error("an old sign-in was finished")
	}
	stale := begin()
	expire(stale)
	guessed := begin()
	s.acct.mu.Lock()
	_, kept := s.acct.challenges[stale]
	s.acct.mu.Unlock()
	if kept {
		t.Error("old sign-ins pile up")
	}
	for range maxCodeTries {
		if verify(guessed, "000000") != http.StatusUnauthorized {
			t.Fatal("a guess was accepted")
		}
	}
	if verify(guessed, currentCode(t, u.TOTP)) == http.StatusOK {
		t.Error("the right code worked after too many guesses")
	}
	authLimiter = newLimiter(authLimiter.max, authLimiter.window)
	waiting := begin()
	if _, err := s.dir.UpdateUser(stepUser, func(u *User) error { u.Disabled = true; return nil }); err != nil {
		t.Fatal(err)
	}
	if verify(waiting, currentCode(t, u.TOTP)) != http.StatusUnauthorized {
		t.Error("a disabled account signed in")
	}
	authLimiter = newLimiter(1, time.Minute)
	authLimiter.fail("127.0.0.1")
	for path, body := range map[string]map[string]string{"/api/login/verify": {"code": "1"}, "/api/password/forgot": {"login": "x"}} {
		if status, _ := postJSON(t, http.DefaultClient, plainURL(s, path), body, nil); status != http.StatusTooManyRequests {
			t.Errorf("%s was not slowed down: %d", path, status)
		}
	}
}

func TestRegistrationProblems(t *testing.T) {
	freshSignInLimit(t)
	s, mail := emailServer(t, func(e *EmailConfig) {
		e.AllowRegistration = true
		e.BlockedDomains = []string{"", "spam.example"}
		e.RegistrationGroups = []string{"Newcomers"}
	})
	admin := adminHeaders(t, s)
	if _, err := s.dir.UpdateUser("boss", func(u *User) error { u.Email = "boss@example.org"; return nil }); err != nil {
		t.Fatal(err)
	}
	register := func(user, email, password string) string {
		return `{"username":"` + user + `","email":"` + email + `","password":"` + password + `"}`
	}
	open := map[string]string{"Content-Type": "application/json", "X-Requested-With": "x"}
	runCalls(t, s, open, []apiCall{
		{"GET", "/api/auth/options", "", 200, `"registration":true`},
		{"POST", "/api/register", "{", 400, ""},
		{"POST", "/api/register", register("new", "New <new@example.org>", "new-password"), 400, "valid email address"},
		{"POST", "/api/register", register("new", "new@mail.spam.example", "new-password"), 403, "cannot be created"},
		{"POST", "/api/register", register("new", "new@example.org", "bad@password"), 400, "cannot contain"},
		{"POST", "/api/register", register("new", "BOSS@example.org", "new-password"), 409, "already uses"},
		{"POST", "/api/register", register("new", "new@example.org", "short"), 400, ""},
		{"POST", "/api/register", register("new", "new@example.org", "new-password"), 200, "Check your email"},
		{"POST", "/api/register/verify", "{", 400, ""},
		{"POST", "/api/register/verify", `{"token":"wrong"}`, 400, ""},
		{"POST", "/api/password/forgot", "{", 400, ""},
		{"POST", "/api/password/reset", "{", 400, ""},
		{"POST", "/api/password/reset", `{"password":"short"}`, 400, ""},
	})
	_, token, _ := strings.Cut(strings.TrimSpace(mail.last(t)), "/#/verify/")
	runCalls(t, s, open, []apiCall{{"POST", "/api/register/verify", `{"token":"` + strings.TrimSpace(token) + `"}`, 200, "Your account is ready"}})
	if u, _ := s.dir.User("new"); u.Disabled || u.Pending != "" || !slices.Contains(u.In, "Newcomers") {
		t.Errorf("the new account: %+v", u)
	}
	runCalls(t, s, admin, []apiCall{
		{"POST", "/api/users/new/approve", "", 404, "no account waiting"},
		{"POST", "/api/settings/email/test", "{}", 400, "enter an address"},
		{"POST", "/api/settings/email/test", `{"to":"not an address"}`, 502, "bad email address"},
		{"POST", "/api/settings/email/test", `{"to":"boss@example.org"}`, 200, `"ok":true`},
	})
	mail.last(t)
	if _, err := s.UpdateConfig(func(c *Config) error { c.Email.Port = 1; return nil }); err != nil {
		t.Fatal(err)
	}
	runCalls(t, s, open, []apiCall{{"POST", "/api/register", register("late", "late@example.org", "late-password"), 503, "could not be sent"}})
	if _, left := s.dir.User("late"); left {
		t.Error("an account that can never be confirmed was kept")
	}
	if _, err := s.UpdateConfig(func(c *Config) error { c.Email.AllowRegistration = false; return nil }); err != nil {
		t.Fatal(err)
	}
	runCalls(t, s, open, []apiCall{{"POST", "/api/register", "{}", 404, "not open"}})
	authLimiter = newLimiter(1, time.Minute)
	authLimiter.fail("127.0.0.1")
	if _, err := s.UpdateConfig(func(c *Config) error { c.Email.AllowRegistration = true; return nil }); err != nil {
		t.Fatal(err)
	}
	runCalls(t, s, open, []apiCall{{"POST", "/api/register", "{}", 429, ""}})
}

func TestMailServerProblemsAreReported(t *testing.T) {
	s, mail := emailServer(t, nil)
	set := func(change func(e *EmailConfig)) error {
		t.Helper()
		if _, err := s.UpdateConfig(func(c *Config) error { change(&c.Email); return nil }); err != nil {
			t.Fatal(err)
		}
		return s.sendMail("mia@example.org", "Señal", "body")
	}
	if err := set(func(*EmailConfig) {}); err != nil {
		t.Fatal(err)
	}
	if text := mail.last(t); !strings.Contains(text, "Subject: =?utf-8?q?Se=C3=B1al?=") {
		t.Errorf("the subject was sent as %s", text)
	}
	if err := set(func(e *EmailConfig) { e.Security = "starttls" }); err == nil || !strings.Contains(err.Error(), "STARTTLS") {
		t.Errorf("no STARTTLS: %v", err)
	}
	var unencrypted tls.RecordHeaderError
	if err := set(func(e *EmailConfig) { e.Security = "tls" }); !errors.As(err, &unencrypted) {
		t.Errorf("TLS to a plain port: %v", err)
	}
	if err := set(func(e *EmailConfig) { e.Security, e.Username, e.Password = "none", "user", "pw" }); err == nil {
		t.Error("a mail server without sign-in accepted a password")
	}
	if err := set(func(e *EmailConfig) { e.From, e.Username = "nobody", "" }); err == nil || !strings.Contains(err.Error(), "bad sender") {
		t.Errorf("a broken sender: %v", err)
	}
	for security, port := range map[string]int{"tls": 465, "starttls": 587} {
		err := set(func(e *EmailConfig) { e.From, e.Host, e.Port, e.Security = "tak@example.org", "127.0.0.1", 0, security })
		if err == nil || !strings.Contains(err.Error(), ":"+strconv.Itoa(port)) {
			t.Errorf("the usual %s port was not used: %v", security, err)
		}
	}
	if err := set(func(e *EmailConfig) { e.Enabled = false }); !errors.Is(err, errEmailOff) {
		t.Errorf("email turned off: %v", err)
	}
}

func TestSessionLengthFollowsTheSetting(t *testing.T) {
	s := newTestServer(t, func(c *Config) { c.Web.SessionMinutes = 5 })
	adminHeaders(t, s)
	body := strings.NewReader(`{"username":"boss","password":"boss-password"}`)
	req, _ := http.NewRequest("POST", plainURL(s, "/api/login"), body)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Requested-With", "x")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	const fiveMinutesInSeconds = 300
	if cookies := resp.Cookies(); len(cookies) != 1 || cookies[0].MaxAge != fiveMinutesInSeconds {
		t.Errorf("the session cookie: %v", cookies)
	}
}

func TestAccountRulesForOddValues(t *testing.T) {
	if domainAllowed(EmailConfig{}, "no-at-sign") {
		t.Error("an address without a domain was allowed")
	}
	if _, ok := registrationGroups(EmailConfig{}, "no-at-sign", ""); ok {
		t.Error("an address without a domain may register")
	}
	if _, err := totpAt("not base32!", 1); err == nil {
		t.Error("a broken secret gave a code")
	}
	a := &accountSecurity{lastStep: map[string]int64{}}
	if a.checkTOTP("mia", "not base32!", "123456") {
		t.Error("a broken secret accepted a code")
	}
}
