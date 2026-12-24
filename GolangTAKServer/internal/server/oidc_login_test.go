package server

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const (
	testIssuer      = "https://idp.example"
	providerMinutes = 5 * time.Minute
)

func b64Text(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

// signedToken makes a provider token with the algorithm that fits the key, using PSS for RSA.
func signedToken(t *testing.T, key crypto.Signer, kid string, claims map[string]any) string {
	t.Helper()
	alg, hash, opts := "PS256", crypto.SHA256, crypto.SignerOpts(&rsa.PSSOptions{SaltLength: rsa.PSSSaltLengthEqualsHash, Hash: crypto.SHA256})
	switch key.(type) {
	case *ecdsa.PrivateKey:
		alg, opts = "ES256", crypto.SHA256
	case ed25519.PrivateKey:
		alg, hash, opts = "EdDSA", 0, crypto.Hash(0)
	}
	body, err := json.Marshal(claims)
	if err != nil {
		t.Fatal(err)
	}
	signed := b64Text([]byte(`{"alg":"`+alg+`","kid":"`+kid+`"}`)) + "." + b64Text(body)
	digest := []byte(signed)
	if hash != 0 {
		sum := sha256.Sum256(digest)
		digest = sum[:]
	}
	var sig []byte
	if ec, ok := key.(*ecdsa.PrivateKey); ok {
		r, s, signErr := ecdsa.Sign(rand.Reader, ec, digest)
		if signErr != nil {
			t.Fatal(signErr)
		}
		const p256Bytes = 32
		sig = append(r.FillBytes(make([]byte, p256Bytes)), s.FillBytes(make([]byte, p256Bytes))...)
	} else if sig, err = key.Sign(rand.Reader, digest, opts); err != nil {
		t.Fatal(err)
	}
	return signed + "." + b64Text(sig)
}

func publicPEM(t *testing.T, key crypto.Signer) string {
	t.Helper()
	der, err := x509.MarshalPKIXPublicKey(key.Public())
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}))
}

func newECKey(t *testing.T) *ecdsa.PrivateKey {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return key
}

func providerClaims(user string) map[string]any {
	return map[string]any{"iss": testIssuer, "aud": "tak", "preferred_username": user, "exp": time.Now().Add(providerMinutes).Unix()}
}

func bearerStatus(t *testing.T, s *Server, token string) int {
	t.Helper()
	st, _ := doReq(t, http.DefaultClient, "GET", plainURL(s, "/api/me"), nil, map[string]string{"Authorization": "Bearer " + token})
	return st
}

func TestDashboardSignInThroughTheProvider(t *testing.T) {
	keys, sign := fakeIdP(t)
	issuer := keys.URL + "/realms/tak"
	challenge := ""
	var provider *httptest.Server
	provider = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/doc" {
			json.NewEncoder(w).Encode(map[string]string{
				"issuer": issuer, "jwks_uri": issuer + "/certs", "authorization_endpoint": provider.URL + "/auth?tenant=1",
				"token_endpoint": provider.URL + "/token", "end_session_endpoint": provider.URL + "/bye",
			})
			return
		}
		sum := sha256.Sum256([]byte(r.FormValue("code_verifier")))
		if r.FormValue("client_secret") != "hush" || b64Text(sum[:]) != challenge || r.FormValue("code") == "bad" {
			w.WriteHeader(http.StatusBadRequest)
			json.NewEncoder(w).Encode(map[string]string{"error_description": "no"})
			return
		}
		token := "opaque"
		if r.FormValue("code") == "good" {
			claims := providerClaims("pat")
			claims["iss"] = issuer
			token = sign(claims)
		}
		json.NewEncoder(w).Encode(map[string]string{"access_token": "opaque", "id_token": token})
	}))
	t.Cleanup(provider.Close)
	s := newTestServer(t, func(c *Config) {
		c.AllowAnonymous = false
		c.OAuth = OAuthConfig{Enabled: true, DiscoveryURL: provider.URL + "/doc", ClientID: "tak", ClientSecret: "hush"}
	})
	browser := func() (*http.Client, func(path string) (*http.Response, string)) {
		jar, err := cookiejar.New(nil)
		if err != nil {
			t.Fatal(err)
		}
		c := &http.Client{Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
		return c, func(path string) (*http.Response, string) {
			t.Helper()
			resp, err := c.Get(plainURL(s, path))
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			b, err := io.ReadAll(resp.Body)
			if err != nil {
				t.Fatal(err)
			}
			return resp, string(b)
		}
	}
	begin := func(get func(string) (*http.Response, string), next string) string {
		t.Helper()
		resp, b := get("/login/auth?next=" + url.QueryEscape(next))
		loc, err := url.Parse(resp.Header.Get("Location"))
		if err != nil || resp.StatusCode != http.StatusFound || loc.Query().Get("tenant") != "1" {
			t.Fatalf("sign-in start: %d %s %s", resp.StatusCode, resp.Header.Get("Location"), b)
		}
		challenge = loc.Query().Get("code_challenge")
		return loc.Query().Get("state")
	}
	for _, c := range []struct {
		name, query string
		status      int
	}{
		{"wrong state", "code=good&state=other", 400}, {"refused by the provider", "error=access_denied&state=STATE", 401},
		{"bad code", "code=bad&state=STATE", 502}, {"unreadable token", "code=strange&state=STATE", 401},
	} {
		_, get := browser()
		state := begin(get, "/")
		if resp, b := get("/login/redirect?" + strings.ReplaceAll(c.query, "STATE", state)); resp.StatusCode != c.status {
			t.Errorf("%s: got %d %s, want %d", c.name, resp.StatusCode, b, c.status)
		}
		if resp, _ := get("/api/me"); resp.StatusCode == http.StatusOK {
			t.Errorf("%s: the browser is signed in", c.name)
		}
	}
	_, get := browser()
	if resp, _ := get("/login/redirect?code=good&state=x"); resp.StatusCode != http.StatusBadRequest {
		t.Errorf("a sign-in this browser never started got %d", resp.StatusCode)
	}
	state := begin(get, "//evil.example")
	resp, b := get("/login/redirect?code=good&state=" + state)
	if resp.StatusCode != http.StatusOK || strings.Contains(b, "evil") || !strings.Contains(b, `href="/"`) {
		t.Fatalf("sign-in: %d %s", resp.StatusCode, b)
	}
	if resp, b := get("/api/me"); resp.StatusCode != http.StatusOK || !strings.Contains(b, `"pat"`) {
		t.Fatalf("after signing in: %d %s", resp.StatusCode, b)
	}
	if _, b := get("/login/.well-known/openid-configuration"); !strings.Contains(b, "end_session_endpoint") {
		t.Errorf("provider document: %s", b)
	}
	if resp, _ := get("/logout"); !strings.HasPrefix(resp.Header.Get("Location"), provider.URL+"/bye?client_id=tak") {
		t.Errorf("sign-out went to %s", resp.Header.Get("Location"))
	}
	if resp, _ := get("/api/me"); resp.StatusCode == http.StatusOK {
		t.Error("still signed in after signing out")
	}
}

func TestSignInPagesWithoutAProvider(t *testing.T) {
	s := newTestServer(t, nil)
	runCalls(t, s, nil, []apiCall{
		{"GET", "/login/auth", "", 404, "not configured"},
		{"GET", "/login/authserver", "", 200, ""},
		{"GET", "/login/.well-known/openid-configuration", "", 200, "/oauth/token"},
		{"GET", "/token/access", "", 401, "sign in"},
		{"GET", "/token/callsign", "", 401, "sign in"},
	})
	if _, err := s.UpdateConfig(func(c *Config) error {
		c.OAuth = OAuthConfig{Enabled: true, ClientID: "tak", Issuer: "http://127.0.0.1:1"}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	runCalls(t, s, nil, []apiCall{{"GET", "/login/auth", "", 502, "unavailable"}, {"GET", "/login/authserver", "", 200, "Identity provider"}})
	if got := localPath("/map?x=1"); got != "/map?x=1" {
		t.Errorf("a local page became %s", got)
	}
}

func TestProviderKeysOfEveryKindSignIn(t *testing.T) {
	rsaKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	_, edKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	ecKey := newECKey(t)
	pkcs1 := string(pem.EncodeToMemory(&pem.Block{Type: "RSA PUBLIC KEY", Bytes: x509.MarshalPKCS1PublicKey(&rsaKey.PublicKey)}))
	file := filepath.Join(t.TempDir(), "ed.pem")
	if err := os.WriteFile(file, []byte(publicPEM(t, edKey)), 0o600); err != nil {
		t.Fatal(err)
	}
	s := newTestServer(t, func(c *Config) {
		c.AllowAnonymous = false
		c.OAuth = OAuthConfig{Enabled: true, Audience: "tak", PublicKeys: []string{pkcs1, publicPEM(t, ecKey), file}}
	})
	for name, key := range map[string]crypto.Signer{"rsa": rsaKey, "ec": ecKey, "ed": edKey} {
		good := signedToken(t, key, "", providerClaims("user-"+name))
		if st := bearerStatus(t, s, good); st != http.StatusOK {
			t.Errorf("%s token: got %d", name, st)
		}
		if st := bearerStatus(t, s, good[:len(good)-8]+"AAAAAAAA"); st == http.StatusOK {
			t.Errorf("%s token with a changed signature was accepted", name)
		}
	}
	bad := map[string]func(c map[string]any){
		"another app":      func(c map[string]any) { c["aud"] = "other" },
		"not valid yet":    func(c map[string]any) { c["nbf"] = time.Now().Add(time.Hour).Unix() },
		"without an end":   func(c map[string]any) { delete(c, "exp") },
		"an unusable name": func(c map[string]any) { c["preferred_username"] = "bad/name" },
	}
	for name, change := range bad {
		claims := providerClaims("mallory")
		change(claims)
		if st := bearerStatus(t, s, signedToken(t, ecKey, "", claims)); st == http.StatusOK {
			t.Errorf("a token for %s was accepted", name)
		}
	}
	for _, header := range []string{`{"alg":"none"}`, `{"alg":"HS256"}`, `{"alg":"RS999"}`, `{}`, `x`} {
		body := signedToken(t, ecKey, "", providerClaims("mallory"))
		forged := b64Text([]byte(header)) + body[strings.Index(body, "."):]
		if _, err := s.verifyExternalJWT(s.Config().OAuth, forged); err == nil {
			t.Errorf("a token with the header %s was accepted", header)
		}
	}
}

func TestProviderKeyFormatsAreChecked(t *testing.T) {
	ec := newECKey(t)
	public, err := ec.PublicKey.ECDH()
	if err != nil {
		t.Fatal(err)
	}
	point := public.Bytes()
	const p256Bytes = 32
	x, y := b64Text(point[1:1+p256Bytes]), b64Text(point[1+p256Bytes:])
	_, ed, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	for name, k := range map[string]map[string]any{
		"EC": {"kty": "EC", "crv": "P-256", "x": x, "y": y}, "Ed25519": {"kty": "OKP", "x": b64Text(ed.Public().(ed25519.PublicKey))},
	} {
		if _, err := parseJWK(k); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	for name, k := range map[string]map[string]any{
		"off the curve": {"kty": "EC", "crv": "P-256", "x": x, "y": x}, "unknown curve": {"kty": "EC", "crv": "P-1"},
		"wrong curve": {"kty": "EC", "crv": "P-384", "x": x, "y": y}, "too large curve": {"kty": "EC", "crv": "P-521", "x": x, "y": y},
		"bad x": {"kty": "EC", "crv": "P-256", "x": "*"}, "bad y": {"kty": "EC", "crv": "P-256", "x": x, "y": "*"},
		"weak RSA": {"kty": "RSA", "n": "AQAB", "e": "AQAB"}, "bad n": {"kty": "RSA", "n": "*"}, "bad e": {"kty": "RSA", "n": "AQAB", "e": "*"},
		"short Ed25519": {"kty": "OKP", "x": "AQAB"}, "unknown type": {"kty": "oct"},
	} {
		if _, err := parseJWK(k); err == nil {
			t.Errorf("a key that is %s was accepted", name)
		}
	}
}

func TestAChangedProviderEndsTrustInTheOldOne(t *testing.T) {
	first, second := newECKey(t), newECKey(t)
	s := newTestServer(t, func(c *Config) {
		c.AllowAnonymous = false
		c.OAuth = OAuthConfig{Enabled: true, Audience: "tak", PublicKeys: []string{publicPEM(t, first)}}
	})
	seen := signedToken(t, first, "", providerClaims("pat"))
	if st := bearerStatus(t, s, seen); st != http.StatusOK {
		t.Fatalf("the first provider's token: %d", st)
	}
	if _, err := s.UpdateConfig(func(c *Config) error { c.OAuth.PublicKeys = []string{publicPEM(t, second)}; return nil }); err != nil {
		t.Fatal(err)
	}
	for name, token := range map[string]string{"a token used before": seen, "a new token": signedToken(t, first, "", providerClaims("pam"))} {
		if st := bearerStatus(t, s, token); st == http.StatusOK {
			t.Errorf("%s from the removed key still signs in", name)
		}
	}
	if st := bearerStatus(t, s, signedToken(t, second, "", providerClaims("pat"))); st != http.StatusOK {
		t.Errorf("the new provider's token: %d", st)
	}
}

func TestTheIssuerIsCheckedWhileTheProviderIsDown(t *testing.T) {
	key := newECKey(t)
	const down = "http://127.0.0.1:1"
	s := newTestServer(t, func(c *Config) {
		c.AllowAnonymous = false
		c.OAuth = OAuthConfig{Enabled: true, Audience: "tak", Issuer: down, PublicKeys: []string{publicPEM(t, key)}}
	})
	if st := bearerStatus(t, s, signedToken(t, key, "", providerClaims("mallory"))); st == http.StatusOK {
		t.Error("a token from another issuer was accepted")
	}
	claims := providerClaims("pat")
	claims["iss"] = down
	if st := bearerStatus(t, s, signedToken(t, key, "", claims)); st != http.StatusOK {
		t.Errorf("the provider's own token: %d", st)
	}
	if _, err := s.UpdateConfig(func(c *Config) error { c.OAuth.Issuer, c.OAuth.DiscoveryURL = "", down; return nil }); err != nil {
		t.Fatal(err)
	}
	if st := bearerStatus(t, s, signedToken(t, key, "", claims)); st == http.StatusOK {
		t.Error("a token was accepted while its issuer could not be checked")
	}
}

func TestABrokenGroupPatternLetsNobodyIn(t *testing.T) {
	key := newECKey(t)
	s := newTestServer(t, func(c *Config) {
		c.AllowAnonymous = false
		c.OAuth = OAuthConfig{Enabled: true, Audience: "tak", GroupNameRegex: "tak_(", PublicKeys: []string{publicPEM(t, key)}}
	})
	claims := providerClaims("pat")
	claims["groups"] = []string{"Payroll", "/org/tak_Blue"}
	if st := bearerStatus(t, s, signedToken(t, key, "", claims)); st == http.StatusOK {
		t.Error("a sign-in ignored the broken group pattern")
	}
	if err := validateConfig(&Config{OAuth: OAuthConfig{GroupNameRegex: "("}}); err == nil {
		t.Error("the settings accept a broken pattern")
	}
	if _, err := s.UpdateConfig(func(c *Config) error {
		c.OAuth.GroupNameRegex, c.OAuth.AddAnonymous = "^tak_(.+)$", true
		c.OAuth.AdminClaimName, c.OAuth.AdminClaimValue = "realm.roles", "chief"
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	claims["realm"] = map[string]any{"roles": "medic chief"}
	if st := bearerStatus(t, s, signedToken(t, key, "", claims)); st != http.StatusOK {
		t.Fatalf("sign-in: %d", st)
	}
	if u, _ := s.dir.User("pat"); !u.Admin || strings.Join(u.In, ",") != "Blue,"+s.dir.AnonGroup() {
		t.Errorf("rights from the token: %+v", u)
	}
}

func TestTheProviderTrustFileIsUsed(t *testing.T) {
	provider := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(`{"issuer":"x"}`)) }))
	t.Cleanup(provider.Close)
	s := newTestServer(t, nil)
	file := filepath.Join(t.TempDir(), "ca.pem")
	c := OAuthConfig{Enabled: true, DiscoveryURL: provider.URL, TrustFile: file}
	if _, err := s.oidcDiscover(c); err == nil {
		t.Error("an unknown certificate was trusted while the trust file is missing")
	}
	if err := os.WriteFile(file, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: provider.Certificate().Raw}), 0o600); err != nil {
		t.Fatal(err)
	}
	c.Name = "again"
	if d, err := s.oidcDiscover(c); err != nil || d.Issuer != "x" {
		t.Errorf("with the trust file: %+v %v", d, err)
	}
}

func TestIssuedTokensAreListedRevokedAndCleared(t *testing.T) {
	s := newTestServer(t, nil)
	admin := adminHeaders(t, s)
	past, later := time.Now().Add(-time.Hour), time.Now().Add(time.Hour)
	for jti, expires := range map[string]time.Time{"old": past, "live": later, "keep": later} {
		if err := s.oidc.issued.Put(jti, issuedToken{JTI: jti, User: "pat", Expires: expires}); err != nil {
			t.Fatal(err)
		}
	}
	runCalls(t, s, admin, []apiCall{
		{"GET", "/Marti/api/token?expired=true", "", 200, `"token":"old"`},
		{"DELETE", "/Marti/api/token/revoke/none", "", 404, "no such token"},
		{"DELETE", "/Marti/api/token/revoke/old,live", "", 200, ""},
	})
	if !s.oidc.isRevoked("live") || !s.oidc.isRevoked("old") {
		t.Error("a revoked token still works")
	}
	s.oidc.prune()
	if s.oidc.isRevoked("old") || !s.oidc.isRevoked("live") {
		t.Error("clearing old entries touched the wrong ones")
	}
	if err := s.oidc.revoked.Close(); err != nil {
		t.Fatal(err)
	}
	runCalls(t, s, admin, []apiCall{{"DELETE", "/Marti/api/token/keep", "", 500, "could not save"}})
}
