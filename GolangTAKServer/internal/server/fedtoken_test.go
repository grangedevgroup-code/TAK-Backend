package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func fedTokenServer(t *testing.T) (*Server, string) {
	t.Helper()
	b := newTestServer(t, func(c *Config) {
		c.Federation.Enabled = true
		c.Ports.FederationV2 = freePort(t)
		c.Federation.Token = FedTokenConfig{Enabled: true, Port: freePort(t)}
	})
	trust := filepath.Join(t.TempDir(), "b-ca.pem")
	if err := os.WriteFile(trust, b.pki.CA.CertPEM, 0o600); err != nil {
		t.Fatal(err)
	}
	return b, trust
}

func TestFederationTokenManual(t *testing.T) {
	b, trust := fedTokenServer(t)
	a := newTestServer(t, nil)
	h := adminHeaders(t, b)
	st, body := doReq(
		t,
		http.DefaultClient,
		"POST",
		plainURL(b, "/Marti/api/generateAndSaveFederationJwtToken"),
		strings.NewReader(`{"expiration":-1,"attributes":{"name":"partner-a"}}`),
		h,
	)
	if st != 200 {
		t.Fatalf("generate token: %d %s", st, body)
	}
	tok := strings.TrimSuffix(strings.SplitN(strings.SplitN(string(body), `"data":"`, 2)[1], `"`, 2)[0], `"`)
	if !looksLikeJWT(tok) {
		t.Fatalf("no token in %s", body)
	}
	addPeer(
		t,
		a,
		PeerConfig{
			Name:      "tok-b",
			URL:       "fed2://127.0.0.1:" + strconv.Itoa(b.Config().Federation.Token.Port),
			Enabled:   true,
			Direction: "both",
			TrustFile: trust,
			Token:     tok,
		},
	)
	waitPeer(t, a, "tok-b")
	checkBothWays(t, a, b, "fedtoken")
	if _, err := b.UpdateConfig(func(c *Config) error { c.Federation.Federates = nil; return nil }); err != nil {
		t.Fatal(err)
	}
	if _, err := b.fig2.tokenSession(&http.Request{Header: http.Header{"Authorization": {"Bearer " + tok}}, RemoteAddr: "x"}); err == nil {
		t.Fatal("token accepted after the federate was removed")
	}
}

func TestFederationTokenAutomatic(t *testing.T) {
	b, trust := fedTokenServer(t)
	a := newTestServer(t, nil)
	if _, err := b.UpdateConfig(func(c *Config) error {
		c.Federation.TrustPEM = []string{string(a.pki.CA.CertPEM)}
		c.Federation.CAs = []FederateCAConfig{{Fingerprint: certFingerprint(a.pki.CA.Cert), AllowTokenAuth: true, TokenAuthDays: 1}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	addPeer(
		t,
		a,
		PeerConfig{
			Name:      "auto-b",
			URL:       "fed2://127.0.0.1:" + strconv.Itoa(b.Config().Federation.Token.Port),
			Enabled:   true,
			Direction: "both",
			TrustFile: trust,
			Token:     "auto",
		},
	)
	waitPeer(t, a, "auto-b")
	checkBothWays(t, a, b, "fedauto")
	waitFor(t, "token federate listed", 5*time.Second, func() bool {
		for _, f := range b.fed.clients() {
			if f.version == "v2 token" {
				return true
			}
		}
		return false
	})
}

func TestFederationTokensThatCannotBeUsed(t *testing.T) {
	s, _ := fedTokenServer(t)
	payload := func(c fedTokenClaims) string {
		b, err := json.Marshal(c)
		if err != nil {
			t.Fatal(err)
		}
		return s.signToken(b)
	}
	good := s.signFedToken(fedTokenClaims{Name: "partner"})
	head, _, _ := strings.Cut(good, ".")
	for token, want := range map[string]string{
		"nonsense":               "not a federation token from this server",
		good[:len(good)-8]:       "not signed by this server",
		s.signToken([]byte("[")): "not complete",
		payload(fedTokenClaims{Aud: "other", Name: "partner"}):                                             "not a federation token",
		payload(fedTokenClaims{Aud: fedAudience}):                                                          "not a federation token",
		payload(fedTokenClaims{Aud: fedAudience, Name: "partner", Exp: time.Now().Add(-time.Hour).Unix()}): "has expired",
		head: "not a federation token from this server",
	} {
		if _, err := s.parseFedToken(token); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%.40s gives %v, want %q", token, err, want)
		}
	}
	claims, err := s.parseFedToken(good)
	if err != nil || claims.Name != "partner" {
		t.Fatalf("a new token gives %+v, %v", claims, err)
	}
	if err := s.fedTokenAllowed(claims); err == nil {
		t.Error("a token nobody saved is allowed")
	}
	if err := s.fedTokenAllowed(fedTokenClaims{Name: "partner", Group: "gone"}); err == nil {
		t.Error("a token of a hub group that is gone is allowed")
	}
	allow := func(change func(c *FederationConfig)) {
		t.Helper()
		if _, err := s.UpdateConfig(func(c *Config) error { change(&c.Federation); return nil }); err != nil {
			t.Fatal(err)
		}
	}
	allow(func(c *FederationConfig) {
		c.Federates = []FederateConfig{{ID: "partner", Name: "partner", TokenFederate: true}}
	})
	if err := s.fedTokenAllowed(claims); err != nil {
		t.Errorf("a saved partner is refused: %v", err)
	}
	allow(func(c *FederationConfig) { c.Federates[0].Disabled = true })
	if err := s.fedTokenAllowed(claims); err == nil {
		t.Error("a partner that is turned off is allowed")
	}
}

func TestFederationTokenPages(t *testing.T) {
	s, _ := fedTokenServer(t)
	admin := adminHeaders(t, s)
	const show, save = "/Marti/api/generateFederationJwtToken", "/Marti/api/generateAndSaveFederationJwtToken"
	ask := func(path, body string) fedTokenClaims {
		t.Helper()
		status, answer := doReq(t, http.DefaultClient, "POST", plainURL(s, path), strings.NewReader(body), admin)
		if status != http.StatusOK {
			t.Fatalf("%s %s: %d %s", path, body, status, answer)
		}
		token, _ := jsonMap(t, answer)["data"].(string)
		claims, err := s.parseFedToken(token)
		if err != nil {
			t.Fatalf("%s %s: %v", path, body, err)
		}
		return claims
	}
	if c := ask(show, `{}`); !strings.HasPrefix(c.Name, "token-federate-") || c.Exp != 0 {
		t.Errorf("a token without details is %+v", c)
	}
	nextYear := time.Now().AddDate(1, 0, 0).Unix()
	for sent, want := range map[int64]int64{nextYear: nextYear, nextYear * 1000: nextYear, 3600: time.Now().Unix() + 3600} {
		if c := ask(show, fmt.Sprintf(`{"expiration":%d,"attributes":{"clientName":"far"}}`, sent)); c.Name != "far" || c.Exp < want || c.Exp > want+30 {
			t.Errorf("an end of %d became %d, want %d", sent, c.Exp, want)
		}
	}
	ask(save, `{"attributes":{"name":"Partner"}}`)
	ask(save, fmt.Sprintf(`{"expiration":%d,"attributes":{"name":"partner"}}`, nextYear))
	if list := s.Config().Federation.Federates; len(list) != 1 || list[0].TokenExpiration != nextYear || !list[0].TokenFederate {
		t.Errorf("the saved partners are %+v", list)
	}
	runCalls(t, s, admin, []apiCall{{"POST", show, "[", 400, "expected a token request"}, {"POST", save, "[", 400, "expected a token request"}})
	breakStorage(t, s)
	runCalls(t, s, admin, []apiCall{{"POST", save, `{"attributes":{"name":"late"}}`, 500, ""}})
}
