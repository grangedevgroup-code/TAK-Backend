package ldap

import (
	"bufio"
	"crypto/tls"
	"crypto/x509"
	"net"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"
)

func staffServer(t *testing.T) (*fakeServer, Config) {
	t.Helper()
	f := newFake(t)
	add := func(dn, password string, attrs map[string][]string) {
		f.users[strings.ToLower(dn)] = fakeUser{dn: dn, password: password, attrs: attrs}
	}
	add("dc=example,dc=org", "", map[string][]string{"objectclass": {"domain"}})
	add("uid=alice,dc=example,dc=org", "alice-pw", map[string][]string{"uid": {"alice"}, "memberof": {"cn=Medics,dc=example,dc=org"}})
	add("cn=Medics,dc=example,dc=org", "", map[string][]string{"cn": {"Medics"}, "member": {"uid=alice,dc=example,dc=org"}, "memberof": {"cn=Rescue,dc=example,dc=org"}})
	add("cn=Rescue,dc=example,dc=org", "", map[string][]string{"cn": {"Rescue"}, "memberof": {"cn=Medics,dc=example,dc=org", "cn=County,dc=example,dc=org"}})
	return f, Config{
		URL: "ldap://" + f.ln.Addr().String(), BindDN: "cn=service,dc=example,dc=org", BindPassword: "service-pw",
		BaseDN: "dc=example,dc=org", Timeout: 3 * time.Second,
	}
}

func groupNames(e *Entry) []string {
	var names []string
	for _, g := range e.Groups {
		names = append(names, CommonName(g))
	}
	return names
}

func TestGroupsComeFromFiltersAndNesting(t *testing.T) {
	_, cfg := staffServer(t)
	filtered := cfg
	filtered.GroupFilter = "(member={dn})"
	nested := cfg
	nested.NestedGroups = true
	shallow := nested
	shallow.NestedDepth = 1
	direct := Config{URL: cfg.URL, UserDN: "uid={user},dc=example,dc=org", BaseDN: cfg.BaseDN, Timeout: cfg.Timeout}
	for name, c := range map[string]struct {
		cfg  Config
		want []string
	}{
		"filter":      {filtered, []string{"Medics"}},
		"nested":      {nested, []string{"Medics", "Rescue", "County"}},
		"one level":   {shallow, []string{"Medics", "Rescue"}},
		"direct bind": {direct, []string{"Medics"}},
	} {
		e, err := Authenticate(c.cfg, "alice", "alice-pw")
		if err != nil || !slices.Equal(groupNames(e), c.want) {
			t.Errorf("%s: %+v, %v, want %v", name, e, err, c.want)
		}
	}
	broken := cfg
	broken.GroupFilter = "(member="
	if _, err := Authenticate(broken, "alice", "alice-pw"); err == nil {
		t.Error("a broken group filter let the user in without groups")
	}
	broken = cfg
	broken.UserFilter = "(uid="
	if _, err := Authenticate(broken, "alice", "alice-pw"); err == nil {
		t.Error("a broken user filter was accepted")
	}
	missing := direct
	missing.UserFilter = "(uid=nobody)"
	if _, err := Authenticate(missing, "alice", "alice-pw"); err == nil {
		t.Error("a user missing from the directory was accepted")
	}
}

func TestEncryptedConnections(t *testing.T) {
	f, cfg := staffServer(t)
	web := httptest.NewUnstartedServer(nil)
	web.StartTLS()
	defer web.Close()
	trust := x509.NewCertPool()
	trust.AddCert(web.Certificate())
	cfg.StartTLS = true
	if err := Check(cfg); err == nil || !strings.Contains(err.Error(), "StartTLS refused") {
		t.Errorf("a server without StartTLS: %v", err)
	}
	f.tls = &tls.Config{Certificates: web.TLS.Certificates}
	if err := Check(cfg); err == nil {
		t.Error("an unknown certificate was accepted")
	}
	cfg.RootCAs = trust
	if _, err := Authenticate(cfg, "alice", "alice-pw"); err != nil {
		t.Errorf("signing in after StartTLS: %v", err)
	}
	ln, err := tls.Listen("tcp", "127.0.0.1:0", f.tls)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go f.serve(c)
		}
	}()
	cfg.URL, cfg.StartTLS = "ldaps://"+ln.Addr().String(), false
	if _, err := Authenticate(cfg, "alice", "alice-pw"); err != nil {
		t.Errorf("signing in over ldaps: %v", err)
	}
	cfg.RootCAs = nil
	if _, err := Authenticate(cfg, "alice", "alice-pw"); err == nil {
		t.Error("an unknown certificate was accepted over ldaps")
	}
}

func TestTheConnectionCheckExplainsItself(t *testing.T) {
	f, cfg := staffServer(t)
	if err := Check(cfg); err != nil {
		t.Errorf("a working server: %v", err)
	}
	wrong := cfg
	wrong.BindPassword = "nope"
	if err := Check(wrong); err == nil || !strings.Contains(err.Error(), "service account") {
		t.Errorf("a wrong service password: %v", err)
	}
	anonymous := cfg
	anonymous.BindDN = ""
	if err := Check(anonymous); err == nil || !strings.Contains(err.Error(), "could not be read") {
		t.Errorf("a server that needs an account: %v", err)
	}
	for _, address := range []string{"", "ldap://", "http://example", "ldap://127.0.0.1:1", "ldaps://127.0.0.1:1", "ldap://127.0.0.1", "ldaps://127.0.0.1"} {
		cfg.URL = address
		if err := Check(cfg); err == nil {
			t.Errorf("%q was accepted", address)
		}
		if _, err := Authenticate(cfg, "alice", "alice-pw"); err == nil {
			t.Errorf("signing in at %q was accepted", address)
		}
	}
	f.ln.Close()
}

func TestBrokenServerAnswersNeverSignAnyoneIn(t *testing.T) {
	empty := seq(opSearchDone)
	for name, answers := range map[string]map[byte][]byte{
		"empty bind answer":    {opBindRequest: seq(opBindResponse)},
		"another bind answer":  {opBindRequest: ldapResult(opSearchDone, 0, "")},
		"empty search answer":  {opSearchRequest: empty},
		"another answer":       {opSearchRequest: ldapResult(opBindResponse, 0, "")},
		"entry without fields": {opSearchRequest: seq(opSearchEntry)},
		"busy":                 {opSearchRequest: ldapResult(opSearchDone, 51, "busy")},
		"size limit":           {opSearchRequest: ldapResult(opSearchDone, 4, "")},
	} {
		f, cfg := staffServer(t)
		f.answers = answers
		if e, err := Authenticate(cfg, "alice", "alice-pw"); err == nil {
			t.Errorf("%s: signed in as %+v", name, e)
		}
	}
	f, cfg := staffServer(t)
	cfg.StartTLS = true
	f.answers = map[byte][]byte{opExtendedRequest: ldapResult(opBindResponse, 0, "")}
	if err := Check(cfg); err == nil {
		t.Error("another answer to StartTLS was accepted")
	}
	here, there := net.Pipe()
	c := &conn{c: here, r: bufio.NewReader(here), timeout: time.Second}
	go func() {
		there.Write(seq(tagSequence, encInt(tagInteger, 9), ldapResult(opBindResponse, 0, "")))
		there.Write(seq(tagSequence))
	}()
	if _, err := c.read(1); err == nil {
		t.Error("an answer to another question was used")
	}
	there.Close()
	for _, ask := range []func() error{
		func() error { return c.bind("cn=x", "x") },
		func() error { return c.startTLS(&tls.Config{}) },
		func() error { _, err := c.search("", ScopeBase, "(a=b)", nil, 1); return err },
	} {
		if ask() == nil {
			t.Error("a closed connection answered")
		}
	}
	if got := (&Error{Code: 51}).Error(); got != "ldap: result 51" {
		t.Error(got)
	}
	var none *Entry
	if none.First("cn") != "" || CommonName("plain") != "plain" || CommonName("uid=a,dc=b") != "uid=a,dc=b" || CommonName(`cn=Smith\, J,dc=b`) != "Smith, J" {
		t.Error("a name was read wrong")
	}
}
