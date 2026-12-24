package server

import (
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"
)

func TestSecurityAndSignInSettingsPages(t *testing.T) {
	s := newTestServer(t, nil)
	admin := adminHeaders(t, s)
	member := addMember(t, s, "mia", "Red")
	const security, signIn = "/Marti/api/security/config", "/Marti/api/authentication/config"
	runCalls(t, s, member, []apiCall{
		{"GET", security, "", 403, ""}, {"PUT", security, "{}", 403, ""}, {"GET", signIn, "", 403, ""}, {"PUT", signIn, "{}", 403, ""},
		{"GET", "/Marti/api/security/verifyConfig", "", 403, ""}, {"POST", "/Marti/api/repeater/period", "5000", 403, ""},
	})
	runCalls(t, s, admin, []apiCall{
		{"PUT", security, "[", 400, "expected a security configuration"},
		{"PUT", security, `{"validityDays":0}`, 400, "between 1 and 3650"},
		{"PUT", security, `{"validityDays":90,"caType":"MicrosoftCA","mscaUserName":"ca","mscaPassword":"ca-secret","mscaTemplateName":"TAK","mscaUrl":"https://ca.example.org","x509addAnon":true}`, 200, `"restartRequired":false`},
		{"PUT", security, `{"enableEnrollment":false}`, 200, `"restartRequired":true`},
		{"PUT", security, `{"mscaPassword":"********","enableEnrollment":true}`, 200, `"restartRequired":true`},
		{"GET", security, "", 200, `"validityDays":90`},
		{"GET", "/Marti/api/security/verifyConfig", "", 200, "Successfully verified"},
		{"GET", signIn, "", 200, "AuthenticationConfigInfo"},
		{"POST", signIn, "", 400, "LDAP is not configured"},
		{"PUT", signIn, "[", 400, "expected an authentication configuration"},
		{"PUT", signIn, `{"groupNameExtractorRegex":"("}`, 400, "groupNameExtractorRegex"},
		{"PUT", signIn, `{"url":"ldap://127.0.0.1:1","userstring":"uid={username},dc=x","serviceAccountDN":"cn=svc","serviceAccountCredential":"svc-secret","userBaseRDN":"dc=x","loginWithEmail":true,"nestedGroupLookup":true,"nestedGroupMaxSearchDepth":4}`, 200, `"enabled":true`},
		{"PUT", signIn, `{"serviceAccountCredential":"********","enabled":true}`, 200, `"serviceAccountCredential":"********"`},
		{"GET", signIn, "", 200, "ldap://127.0.0.1:1"},
		{"POST", signIn, "", 400, "LDAP test failed"},
		{"GET", "/Marti/api/util/isLdapAdmin", "", 200, "true"},
		{"POST", "/Marti/api/repeater/period", "5", 400, "between 1000 and 3600000"},
		{"POST", "/Marti/api/repeater/period", "7000", 200, ""},
		{"GET", "/Marti/api/repeater/period", "", 200, "7000"},
		{"POST", "/files/api/config", `{"uploadSizeLimit":-1}`, 400, "positive number"},
		{"POST", "/files/api/config", `{"uploadSizeLimit":321}`, 200, "321"},
		{"GET", "/Marti/files/api/config", "", 200, "321"},
		{"GET", "/vbm/api/config", "", 200, ""}, {"GET", "/vbm/api/classification", "", 200, ""},
	})
	cfg := s.Config()
	ca, ldap := cfg.Certificates.External, cfg.LDAP
	if ca.Mode != "certsrv" || ca.Username != "ca" || ca.Password != "ca-secret" || ca.Template != "TAK" || !cfg.AllowAnonymous || cfg.Ports.Enroll == 0 {
		t.Errorf("the security settings are %+v", ca)
	}
	if ldap.BindPassword != "svc-secret" || ldap.UserDN != "uid={user},dc=x" || ldap.BaseDN != "dc=x" || ldap.NestedMaxDepth != 4 || !ldap.LoginWithEmail || !ldap.NestedGroups {
		t.Errorf("the sign-in settings are %+v", ldap)
	}
	_, body := doReq(t, http.DefaultClient, "GET", plainURL(s, signIn), nil, admin)
	if strings.Contains(string(body), "svc-secret") {
		t.Error("the sign-in page shows the saved password")
	}
	runCalls(t, s, admin, []apiCall{
		{"PUT", security, `{"caType":"TAKServer","x509addAnonymous":false,"enableEnrollment":false}`, 200, `"restartRequired":true`},
	})
	if cfg := s.Config(); cfg.Certificates.External.Mode != "" || cfg.AllowAnonymous || cfg.Ports.Enroll != 0 {
		t.Errorf("mode %q, anonymous %v, enroll port %d", cfg.Certificates.External.Mode, cfg.AllowAnonymous, cfg.Ports.Enroll)
	}
	breakStorage(t, s)
	runCalls(t, s, admin, []apiCall{
		{"PUT", security, "{}", 400, "error"}, {"PUT", signIn, "{}", 400, "error"},
		{"POST", "/files/api/config", `{"uploadSizeLimit":5}`, 500, "error"}, {"POST", "/Marti/api/repeater/period", "9000", 500, "error"},
	})
}

var inviteLink = regexp.MustCompile(`/register/token/[A-Za-z0-9_.~-]+`)

func TestInvitationsCreateAccounts(t *testing.T) {
	s, mail := emailServer(t, func(c *EmailConfig) { c.AllowRegistration, c.ApproveRegistrations = true, true })
	freshSignInLimit(t)
	admin := adminHeaders(t, s)
	const invite, signUp = "/register/admin/invite?emailAddress=", "/register/user?emailAddress="
	runCalls(t, s, admin, []apiCall{
		{"POST", invite + "nobody", "", 400, "valid email address"},
		{"POST", invite + "kai@example.org&group=" + url.QueryEscape("bad\x00group"), "", 400, "invalid group name"},
		{"POST", signUp + "nobody", "", 400, "valid email address"},
		{"GET", "/register/token/none", "", 400, "Link expired"},
		{"POST", invite + "kai@example.org&group=Red", "", 200, "invitation sent"},
	})
	link := inviteLink.FindString(mail.last(t))
	runCalls(t, s, nil, []apiCall{{"GET", link, "", 200, "Account created"}, {"GET", link, "", 400, "Link expired"}})
	kai, found := s.dir.User("kai@example.org")
	if !found || kai.Pending != "approval" || !kai.Disabled || strings.Join(kai.In, ",") != "Red" {
		t.Errorf("the account is %+v", kai)
	}
	if msg := mail.last(t); !strings.Contains(msg, "Password: ") {
		t.Errorf("the account email says %q", msg)
	}
	runCalls(t, s, admin, []apiCall{
		{"GET", "/register/admin/users", "", 200, `"emailAddress":"kai@example.org"`},
		{"POST", invite + "KAI@example.org", "", 200, "invitation sent"},
	})
	runCalls(t, s, nil, []apiCall{
		{"GET", inviteLink.FindString(mail.last(t)), "", 409, "Account exists"},
		{"POST", signUp + "zoe@example.org", "", 200, "Check your email"},
	})
	runCalls(t, s, nil, []apiCall{{"GET", inviteLink.FindString(mail.last(t)), "", 200, "Account created"}})
	unreadable, lost := s.acct.issue(inviteKind, "[", time.Minute), s.acct.issue(inviteKind, `{"email":"lee@example.org"}`, time.Minute)
	runCalls(t, s, nil, []apiCall{{"GET", "/register/token/" + unreadable, "", 400, "Invalid link"}})
	if _, err := s.UpdateConfig(func(c *Config) error { c.Email.Port = 1; return nil }); err != nil {
		t.Fatal(err)
	}
	runCalls(t, s, admin, []apiCall{{"POST", invite + "pat@example.org", "", 503, "could not be sent"}, {"POST", signUp + "pat@example.org", "", 503, "could not be sent"}})
	breakStorage(t, s)
	runCalls(t, s, nil, []apiCall{{"GET", "/register/token/" + lost, "", 400, "Account not created"}})
}

func TestSignUpFollowsTheRules(t *testing.T) {
	s, _ := emailServer(t, func(c *EmailConfig) { c.AllowRegistration = false })
	freshSignInLimit(t)
	runCalls(t, s, nil, []apiCall{{"POST", "/register/user?emailAddress=zoe@example.org", "", 403, "not open"}})
	if got := userNameFromEmail("Zoe+Field" + strings.Repeat("x", 80) + "@Example.org"); len(got) != 64 || !strings.HasPrefix(got, "zoefieldxxx") {
		t.Errorf("the user name is %q", got)
	}
}
