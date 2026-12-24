package server

import (
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/pki"
)

func TestAccountNamesAreUniqueInAnyLetterCase(t *testing.T) {
	s := newTestServer(t, nil)
	admin := adminHeaders(t, s)
	addMember(t, s, "chief", "Blue")
	if _, err := s.dir.AddUser("Chief", "other-password", false, nil); !errors.Is(err, ErrUserExists) {
		t.Errorf("a second account in capitals: %v", err)
	}
	runCalls(t, s, admin, []apiCall{{"POST", "/api/users", `{"name":"CHIEF","password":"other-password"}`, 400, "already exists"}})
	if _, err := s.dir.externalLogin("cHIEF", &ExternalAuth{Admin: true}); !errors.Is(err, ErrUserExists) {
		t.Errorf("an outside account in capitals: %v", err)
	}
	if _, err := s.identityFromCert(&x509.Certificate{Subject: pkix.Name{CommonName: "Chief"}}); !errors.Is(err, ErrUserExists) {
		t.Errorf("a certificate in capitals: %v", err)
	}
	id, err := s.dir.CheckPassword("192.0.2.1", "CHIEF", "chief-password")
	if err != nil || id.Name != "chief" {
		t.Errorf("signing in with capitals gave %+v, %v", id, err)
	}
	if s.dir.UserCount() != 2 {
		t.Errorf("there are %d accounts", s.dir.UserCount())
	}
}

func TestALookalikeAccountGetsNothingOfTheOther(t *testing.T) {
	s := newTestServer(t, nil)
	adminHeaders(t, s)
	addMember(t, s, "chief", "Blue")
	old := User{Name: "Chief", Hash: HashPassword("other-password"), In: []string{"Blue"}, Out: []string{"Blue"}}
	if err := s.dir.users.Put(old.Name, old); err != nil {
		t.Fatal(err)
	}
	lookalike := basicAuth("Chief", "other-password")
	runCalls(t, s, lookalike, []apiCall{
		{"GET", "/Marti/api/tls/makeClientKeyStore?cn=chief", "", 403, "for yourself"},
		{"GET", "/Marti/api/tls/makeClientKeyStore?cn=nobody", "", 403, "for yourself"},
		{"POST", "/api/connect/enroll", `{"user":"chief"}`, 403, ""},
	})
	own, err := s.dir.Identity("Chief", viaPassword)
	if err != nil {
		t.Fatal(err)
	}
	if s.canActFor(own, "chief") || signedInAs(own, "chief") || s.inviteMatches(MissionInvite{Type: "userName", Invitee: "chief"}, "", own) {
		t.Error("the lookalike account may act for the other one")
	}
	if !s.inviteMatches(MissionInvite{Type: "userName", Invitee: "Chief"}, "", own) {
		t.Error("an account's own invitation is refused")
	}
	owner := signedInDevice(t, s, "chief", "A", "Boss")
	taker := signedInDevice(t, s, "Chief", "B", "Boss")
	if mayTakeUID(owner, taker) {
		t.Error("the lookalike account's device takes over the other's callsign")
	}
}

func TestCertificateDownloadsAreForTheRightAccount(t *testing.T) {
	s := newTestServer(t, nil)
	admin := adminHeaders(t, s)
	pilot := addMember(t, s, "pilot", "Air")
	const page = "/Marti/api/tls/makeClientKeyStore"
	runCalls(t, s, admin, []apiCall{{"GET", page + "?cn=nobody", "", 404, "no such user"}})
	for name, headers := range map[string]map[string]string{"their own": pilot, "an administrator's": admin} {
		st, data := doReq(t, http.DefaultClient, "GET", plainURL(s, page+"?cn=pilot&clientUid=P-1"), nil, headers)
		store, err := pki.DecodePKCS12(data, s.Config().Certificates.Password)
		if st != http.StatusOK || err != nil || store.Cert.Subject.CommonName != "pilot" {
			t.Errorf("%s request: %d %v", name, st, err)
		}
	}
	u, _ := s.dir.User("pilot")
	if len(u.Certs) != 2 {
		t.Errorf("the certificates on record are %+v", u.Certs)
	}
}

func TestSingleSignOnFindsTheAccountInAnyLetterCase(t *testing.T) {
	provider, sign := fakeIdP(t)
	s := newTestServer(t, func(c *Config) {
		c.OAuth = OAuthConfig{Enabled: true, Issuer: provider.URL + "/realms/tak", ClientID: "tak"}
	})
	for _, name := range []string{"Medic7", "medic7"} {
		id, err := s.oidcIdentity(sign(map[string]any{
			"iss": provider.URL + "/realms/tak", "aud": "tak", "preferred_username": name, "exp": time.Now().Add(time.Hour).Unix(),
		}))
		if err != nil || id.Name != "Medic7" {
			t.Errorf("signing in as %s gave %+v, %v", name, id, err)
		}
	}
	addMember(t, s, "chief", "Blue")
	token := sign(map[string]any{"iss": provider.URL + "/realms/tak", "aud": "tak", "preferred_username": "CHIEF", "exp": time.Now().Add(time.Hour).Unix()})
	if _, err := s.oidcIdentity(token); err == nil || !strings.Contains(err.Error(), "local account") {
		t.Errorf("the provider took over a local account: %v", err)
	}
}
