package server

import (
	"bytes"
	"mime/multipart"
	"net/http"
	"slices"
	"strings"
	"testing"
)

const (
	ldapPath = "/Marti/api/ldap-user-management"
	annDN    = "uid=ann,ou=people,dc=x"
	benDN    = "uid=ben,ou=people,dc=x"
	blueDN   = "cn=Blue,ou=groups,dc=x"
	redDN    = "cn=Red,ou=groups,dc=x"
	nestedDN = "cn=Nested,ou=field,ou=groups,dc=x"
	otherDN  = "cn=Payroll,ou=office,dc=x"
)

func directoryServer(t *testing.T, change func(c *LDAPConfig)) (*Server, *testDirectory, map[string]string) {
	t.Helper()
	d := newTestDirectory(t)
	person := func(uid, surname string) map[string][]string {
		return map[string][]string{"objectClass": {"person"}, "uid": {uid}, "cn": {uid}, "sn": {surname}, "mail": {uid + "@x.org"}}
	}
	d.put("ou=people,dc=x", map[string][]string{"objectClass": {"organizationalUnit"}})
	d.put(annDN, person("ann", "North"))
	d.put(benDN, person("ben", "South"))
	group := func(name string, members ...string) map[string][]string {
		return map[string][]string{"objectClass": {"groupOfNames"}, "cn": {name}, "member": members}
	}
	d.put(blueDN, group("Blue", annDN, benDN))
	d.put(redDN, group("Red", annDN))
	d.put(nestedDN, group("Nested", annDN, benDN))
	d.put(otherDN, group("Payroll", annDN, benDN))
	s := newTestServer(t, func(c *Config) {
		c.LDAP = LDAPConfig{
			Enabled: true, URL: d.url, BindDN: testDirectoryDN, BindPassword: testDirectoryPw,
			BaseDN: "ou=people,dc=x", GroupBaseDN: "ou=groups,dc=x", BulkImport: true,
		}
		if change != nil {
			change(&c.LDAP)
		}
	})
	return s, d, adminHeaders(t, s)
}

func TestDirectoryUsersAreCreatedChangedAndDeleted(t *testing.T) {
	s, d, admin := directoryServer(t, nil)
	runCalls(t, s, admin, []apiCall{
		{"GET", ldapPath + "/users", "", 200, `"uid":"ann"`},
		{"GET", ldapPath + "/users?surname=sou", "", 200, `"uid":"ben"`},
		{"GET", ldapPath + "/users?surname=nobody", "", 200, `[]`},
		{"GET", ldapPath + "/users/none", "", 404, "not found"},
		{"POST", ldapPath + "/users", "{", 400, "expected a user"},
		{"POST", ldapPath + "/users", `{"uid":"a,b","password":"x"}`, 400, "invalid uid"},
		{"POST", ldapPath + "/users", `{"uid":"cy"}`, 400, "password is required"},
		{"POST", ldapPath + "/users", `{"uid":"cy","password":"cy-password","givenName":"Cy","surname":"East","callSign":"CY","role":"Medic","color":"Red","groups":["Blue","New"]}`, 200, `"commonName":"Cy East"`},
		{"POST", ldapPath + "/users", `{"uid":"cy","password":"cy-password"}`, 400, "68"},
		{"GET", ldapPath + "/users/cy", "", 200, `"groups":["Blue","New"]`},
		{"PUT", ldapPath + "/users/cy", "{", 400, "expected a user"},
		{"PUT", ldapPath + "/users/cy", `{"uid":"dee"}`, 400, "not permitted"},
		{"PUT", ldapPath + "/users/none", `{}`, 404, "not found"},
		{"PUT", ldapPath + "/users/cy", `{"callSign":"CY-2","groups":["Red"]}`, 200, `"callSign":"CY-2"`},
		{"DELETE", ldapPath + "/users/none", "", 404, "not found"},
	})
	if d.has("cn=New,ou=groups,dc=x") {
		t.Error("a group that lost its only member was kept")
	}
	if !slices.Equal(d.get(redDN, "member"), []string{annDN, "uid=cy,ou=people,dc=x"}) || len(d.get(blueDN, "member")) != 2 {
		t.Errorf("groups after a change: Red %v, Blue %v", d.get(redDN, "member"), d.get(blueDN, "member"))
	}
	runCalls(t, s, admin, []apiCall{{"DELETE", ldapPath + "/users/ann", "", 200, ""}})
	if d.has(annDN) {
		t.Error("the user is still in the directory")
	}
	for _, dn := range []string{blueDN, redDN, nestedDN} {
		if slices.Contains(d.get(dn, "member"), annDN) {
			t.Errorf("%s still lists the deleted user", dn)
		}
	}
	if len(d.get(otherDN, "member")) != 2 {
		t.Error("a group outside the group folder was changed")
	}
}

func TestDirectoryGroupsAreChanged(t *testing.T) {
	s, d, admin := directoryServer(t, nil)
	ann := ldapPath + "/users/ann/groups/"
	blue := ldapPath + "/groups/Blue"
	runCalls(t, s, admin, []apiCall{
		{"GET", ldapPath + "/groups", "", 200, `"memberCount":2`},
		{"GET", blue + "/users", "", 200, `"uid":"ben"`},
		{"GET", ldapPath + "/groups/None/users", "", 404, "not found"},
		{"POST", ann + "add", "{", 400, "list of groups"},
		{"POST", ldapPath + "/users/none/groups/add", `["Blue"]`, 404, "not found"},
		{"POST", ann + "add", `["Blue","Green"]`, 200, ""},
		{"POST", ann + "remove", `["Green","Nested","None"]`, 200, ""},
		{"POST", blue + "/users/remove", "{", 400, "list of uids"},
		{"POST", blue + "/users/remove", `["ann","none"]`, 200, ""},
		{"POST", blue + "/users/remove", `["ann"]`, 200, ""},
		{"POST", blue + "/users/add", `["ann"]`, 200, ""},
		{"POST", ann + "sync", `["Red"]`, 200, ""},
		{"GET", ldapPath + "/users/ann", "", 200, `"groups":["Payroll","Red"]`},
		{"DELETE", blue, "", 200, ""},
		{"DELETE", blue, "", 404, "32"},
	})
	if !slices.Equal(d.get(nestedDN, "member"), []string{benDN}) {
		t.Errorf("a group in a sub-folder kept %v", d.get(nestedDN, "member"))
	}
}

func TestAGroupWithAHiddenMemberListIsNeverDeleted(t *testing.T) {
	s, d, admin := directoryServer(t, nil)
	d.hideMembers = true
	runCalls(t, s, admin, []apiCall{{"POST", ldapPath + "/groups/Blue/users/remove", `["ann"]`, 200, ""}})
	if !slices.Equal(d.get(blueDN, "member"), []string{benDN}) {
		t.Fatalf("the group now holds %v", d.get(blueDN, "member"))
	}
}

func TestDirectoryAccountsAreLocked(t *testing.T) {
	s, d, admin := directoryServer(t, nil)
	lock := ldapPath + "/users/ann/lock"
	runCalls(t, s, admin, []apiCall{
		{"POST", ldapPath + "/users/none/lock", "", 404, "not found"},
		{"POST", lock + "?lock=false", "", 200, ""},
		{"POST", lock, "", 200, ""},
		{"GET", ldapPath + "/users/ann", "", 200, `"pwdAccountLockedTime":"000001010000Z"`},
		{"POST", lock + "?lock=false", "", 200, ""},
	})
	if got := d.get(annDN, "pwdAccountLockedTime"); len(got) != 0 {
		t.Errorf("still locked: %v", got)
	}
}

func TestActiveDirectoryKeepsAccountFlagsAndGroups(t *testing.T) {
	s, d, admin := directoryServer(t, func(c *LDAPConfig) { c.Style = "AD" })
	const neverExpires = "66048"
	d.entries[annDN]["userAccountControl"] = []string{neverExpires}
	lock := ldapPath + "/users/ann/lock"
	runCalls(t, s, admin, []apiCall{{"POST", lock, "", 200, ""}})
	if got := d.get(annDN, "userAccountControl"); !slices.Equal(got, []string{"66050"}) {
		t.Errorf("flags after locking: %v", got)
	}
	runCalls(t, s, admin, []apiCall{{"POST", lock + "?lock=false", "", 200, ""}})
	if got := d.get(annDN, "userAccountControl"); !slices.Equal(got, []string{neverExpires}) {
		t.Errorf("flags after unlocking: %v", got)
	}
	doReq(t, http.DefaultClient, "POST", plainURL(s, ldapPath+"/groups/Red/users/remove"), strings.NewReader(`["ann"]`), admin)
	if !d.has(redDN) {
		t.Error("an Active Directory group was deleted with its last member")
	}
	if adLockFlags("", true) != "514" {
		t.Error("an account without flags did not get the normal ones")
	}
}

func TestDirectoryProblemsAreReported(t *testing.T) {
	const refused = 50
	s, d, admin := directoryServer(t, nil)
	d.refuse = refused
	runCalls(t, s, admin, []apiCall{
		{"POST", ldapPath + "/users", `{"uid":"cy","password":"cy-password"}`, 400, "50"},
		{"PUT", ldapPath + "/users/ann", `{"email":"new@x.org"}`, 400, "50"},
		{"PUT", ldapPath + "/users/ann", `{"groups":["Fresh"]}`, 400, "50"},
		{"PUT", ldapPath + "/users/ann", `{"groups":[]}`, 400, "50"},
		{"DELETE", ldapPath + "/users/ann", "", 400, "50"},
		{"POST", ldapPath + "/users/ann/lock", "", 400, "50"},
		{"POST", ldapPath + "/users/ann/groups/add", `["Fresh"]`, 400, "50"},
		{"POST", ldapPath + "/users/ann/groups/remove", `["Blue"]`, 400, "50"},
		{"POST", ldapPath + "/groups/Blue/users/remove", `["ann"]`, 400, "50"},
	})
	d.refuse = ldapSuccess
	d.dropAfterModify = true
	runCalls(t, s, admin, []apiCall{{"PUT", ldapPath + "/users/ann", `{"email":"new@x.org"}`, 502, "could not be read back"}})
	d.dropAfterModify = false
	d.noTAKSchema = true
	runCalls(t, s, admin, []apiCall{{"POST", ldapPath + "/users", `{"uid":"dee","password":"dee-password","callSign":"DEE"}`, 200, `"callSign":""`}})

	if _, err := s.UpdateConfig(func(c *Config) error { c.LDAP.BindPassword = "wrong"; return nil }); err != nil {
		t.Fatal(err)
	}
	runCalls(t, s, admin, []apiCall{
		{"GET", ldapPath + "/users", "", 502, "LDAP"},
		{"GET", ldapPath + "/isLdapTakComplient", "", 200, "false"},
	})
	if _, err := s.UpdateConfig(func(c *Config) error { c.LDAP = LDAPConfig{}; return nil }); err != nil {
		t.Fatal(err)
	}
	for _, c := range []apiCall{
		{"GET", "/users", "", 400, ""}, {"GET", "/users/ann", "", 400, ""}, {"POST", "/users", "{}", 400, ""}, {"PUT", "/users/ann", "{}", 400, ""},
		{"DELETE", "/users/ann", "", 400, ""}, {"POST", "/users/ann/lock", "", 400, ""}, {"POST", "/users/ann/groups/add", "[]", 400, ""},
		{"GET", "/groups", "", 400, ""}, {"GET", "/groups/Blue/users", "", 400, ""}, {"POST", "/groups/Blue/users/add", "[]", 400, ""},
		{"DELETE", "/groups/Blue", "", 400, ""},
	} {
		c.path, c.want = ldapPath+c.path, "not configured"
		runCalls(t, s, admin, []apiCall{c})
	}
}

func TestDirectoryUsersAreImportedFromCSV(t *testing.T) {
	s, d, admin := directoryServer(t, nil)
	send := func(page, csv string) (int, string) {
		t.Helper()
		var form bytes.Buffer
		mw := multipart.NewWriter(&form)
		part, err := mw.CreateFormFile("file", "users.csv")
		if err != nil {
			t.Fatal(err)
		}
		part.Write([]byte(csv))
		mw.Close()
		headers := map[string]string{"Authorization": admin["Authorization"], "Content-Type": mw.FormDataContentType()}
		st, b := doReq(t, http.DefaultClient, "POST", plainURL(s, ldapPath+page), &form, headers)
		return st, string(b)
	}
	good := "username,password,firstName,lastName,groups\neve,eve-password,Eve,West,Blue; Green\nann,taken,Ann\n"
	steps := []struct {
		page, csv string
		status    int
		want      string
	}{
		{"/users/validateBulkImport", good, 200, `"valid":true`},
		{"/users/validateBulkImport", "only a header", 400, "CSV is not valid"},
		{"/users/bulkImport", "uid,password\nbad name!,x\nfay,\n", 400, "line 3: password missing for fay"},
		{"/users/bulkImport", good, 200, `"created":1`},
	}
	for _, step := range steps {
		if st, b := send(step.page, step.csv); st != step.status || !strings.Contains(b, step.want) {
			t.Errorf("%s %q: got %d %s", step.page, step.csv, st, b)
		}
	}
	if !slices.Contains(d.get("cn=Green,ou=groups,dc=x", "member"), "uid=eve,ou=people,dc=x") {
		t.Error("the imported user is not in the new group")
	}
	runCalls(t, s, admin, []apiCall{
		{"GET", ldapPath + "/isBulkImportEnabled", "", 200, "true"},
		{"GET", ldapPath + "/isLdapTakComplient", "", 200, "true"},
		{"POST", ldapPath + "/users/bulkImport", "x", 400, "upload a CSV file"},
	})
	if _, err := s.UpdateConfig(func(c *Config) error { c.LDAP.BulkImport = false; return nil }); err != nil {
		t.Fatal(err)
	}
	if st, _ := send("/users/bulkImport", good); st != http.StatusForbidden {
		t.Errorf("an import ran while it was off: %d", st)
	}
}

func TestDirectoryUsersSignIn(t *testing.T) {
	s, d, _ := directoryServer(t, func(c *LDAPConfig) {
		c.GroupNameRegex = "^cn=([^,]+),"
		c.GroupPrefix, c.AdminGroup, c.ReadOnlyGroup = "tak_", "Chiefs", "Watchers"
		c.ReadGroupSuffix, c.WriteGroupSuffix = "_READ", "_WRITE"
		c.CallsignAttribute, c.ColorAttribute, c.RoleAttribute = "takCallSign", "takColor", "takRole"
		c.LoginWithEmail = true
	})
	member := func(name string, dns ...string) {
		d.put("cn="+name+",ou=groups,dc=x", map[string][]string{"objectClass": {"groupOfNames"}, "cn": {name}, "member": dns})
	}
	member("tak_Alpha", annDN, benDN)
	member("tak_Bravo_READ", annDN)
	member("tak_Charlie_WRITE", annDN, benDN)
	member("Chiefs", annDN)
	member("Watchers", benDN)
	for dn, extra := range map[string]map[string]string{
		annDN: {"userPassword": "ann-password", "takCallSign": " ANN-1 ", "takColor": "Red", "takRole": "Medic"}, benDN: {"userPassword": "ben-password"},
	} {
		for k, v := range extra {
			d.entries[dn][k] = []string{v}
		}
	}
	signIn := func(name, password string) int {
		t.Helper()
		st, _ := doReq(t, http.DefaultClient, "GET", plainURL(s, "/api/me"), nil, basicAuth(name, password))
		return st
	}
	if signIn("ann", "wrong") == http.StatusOK || signIn("nobody", "x") == http.StatusOK {
		t.Fatal("a wrong name or password signed in")
	}
	if signIn("ann", "ann-password") != http.StatusOK || signIn("ben", "ben-password") != http.StatusOK {
		t.Fatal("directory users could not sign in")
	}
	ann, _ := s.dir.User("ann")
	if !ann.Admin || ann.Callsign != "ANN-1" || ann.Team != "Red" || ann.TeamRole != "Medic" ||
		!slices.Equal(ann.In, []string{"Alpha", "Charlie"}) || !slices.Equal(ann.Out, []string{"Alpha", "Bravo"}) {
		t.Errorf("ann's rights: %+v", ann)
	}
	ben, _ := s.dir.User("ben")
	if ben.Admin || len(ben.In) != 0 || !slices.Equal(ben.Out, []string{"Alpha"}) {
		t.Errorf("a read-only user's rights: %+v", ben)
	}
	if _, err := s.UpdateConfig(func(c *Config) error { c.LDAP.TrustFile = "/nowhere/ca.pem"; return nil }); err != nil {
		t.Fatal(err)
	}
	if err := s.ldapCheckService(s.Config().LDAP); err == nil {
		t.Error("a missing trust file was ignored")
	}
	if _, err := s.ldapAuth("ann", "ann-password"); err == nil {
		t.Error("a sign-in ignored the missing trust file")
	}
}
