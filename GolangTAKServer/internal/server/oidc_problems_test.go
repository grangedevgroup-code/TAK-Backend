package server

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"fmt"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

// scriptedProvider answers each path with the text in its map, or an error for an empty one.
func scriptedProvider(t *testing.T, pages map[string]string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if pages[r.URL.Path] == "" {
			http.Error(w, "out of order", http.StatusInternalServerError)
			return
		}
		fmt.Fprint(w, pages[r.URL.Path])
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestABrokenProviderSignsNobodyIn(t *testing.T) {
	s := newTestServer(t, nil)
	pages := map[string]string{"/text": "not json", "/empty": "{}"}
	provider := scriptedProvider(t, pages)
	pages["/keys-down"] = `{"jwks_uri":"` + provider.URL + `/down"}`
	pages["/keys-text"] = `{"jwks_uri":"` + provider.URL + `/text"}`
	pages["/keys-gone"] = `{"jwks_uri":"http://127.0.0.1:1"}`
	token := signedToken(t, newECKey(t), "k", providerClaims("mallory"))
	for path, want := range map[string]string{
		"/down": "500", "/text": "invalid character", "/keys-down": "key list returned 500", "/keys-text": "invalid character", "/keys-gone": "refused",
		"/empty": "does not match the identity provider's keys",
	} {
		c := OAuthConfig{Enabled: true, DiscoveryURL: provider.URL + path}
		s.oidcHTTPClient(c)
		if _, err := s.verifyExternalJWT(c, token); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", path, err)
		}
	}
	for name, c := range map[string]OAuthConfig{
		"no token address": {Enabled: true, DiscoveryURL: provider.URL + "/empty"}, "no provider": {Enabled: true, DiscoveryURL: provider.URL + "/down"},
		"token server gone": {Enabled: true, TokenEndpoint: "http://127.0.0.1:1"},
	} {
		if _, err := s.oidcTokenRequest(c, url.Values{}); err == nil {
			t.Errorf("%s: the sign-in went on", name)
		}
	}
	if _, err := s.oidcTokenRequest(OAuthConfig{Enabled: true, TokenEndpoint: provider.URL + "/text"}, url.Values{}); err == nil || !strings.Contains(err.Error(), "did not answer with JSON") {
		t.Errorf("a token answer that is not JSON gave %v", err)
	}
	if _, err := s.oidcIdentity(token); err == nil || !strings.Contains(err.Error(), "off") {
		t.Errorf("with external sign-in off: %v", err)
	}
}

func TestTokensAreReadStrictly(t *testing.T) {
	key := newECKey(t)
	s := newTestServer(t, nil)
	c := OAuthConfig{Enabled: true, PublicKeys: []string{publicPEM(t, key)}}
	header := b64Text([]byte(`{"alg":"ES256"}`))
	sign := func(body string) string {
		signed := header + "." + body
		h := crypto.SHA256.New()
		h.Write([]byte(signed))
		r, v, err := ecdsa.Sign(rand.Reader, key, h.Sum(nil))
		if err != nil {
			t.Fatal(err)
		}
		const p256Bytes = 32
		return signed + "." + b64Text(append(r.FillBytes(make([]byte, p256Bytes)), v.FillBytes(make([]byte, p256Bytes))...))
	}
	for name, token := range map[string]string{
		"two parts": "a.b", "a bad header": "*.b.c", "a bad signature text": header + ".e30.*", "an odd signature": header + ".e30.AAAA",
		"a body that is not base64": sign("*"), "a body that is not json": sign(b64Text([]byte("x"))),
	} {
		if _, err := s.verifyExternalJWT(c, token); err == nil {
			t.Errorf("a token with %s was accepted", name)
		}
	}
	if got := s.jtiOf(header + "." + b64Text([]byte(`{"jti":"abc","pad":"`+strings.Repeat("x", 60)+`"}`)) + ".sig"); got != "abc" {
		t.Errorf("the token's ID is %s", got)
	}
	for _, sealed := range []string{"nodot", "*.x", s.signBlob([]byte("a")) + "*", b64Text([]byte("b")) + s.signBlob([]byte("a"))[2:]} {
		if _, ok := s.openBlob(sealed); ok {
			t.Errorf("%s was opened", sealed)
		}
	}
}

func TestLongerRSASignaturesAreAccepted(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	signed := []byte("text")
	for alg, hash := range map[string]crypto.Hash{"RS384": crypto.SHA384, "RS512": crypto.SHA512} {
		h := hash.New()
		h.Write(signed)
		sig, err := rsa.SignPKCS1v15(rand.Reader, key, hash, h.Sum(nil))
		if err != nil {
			t.Fatal(err)
		}
		if !verifyJWTSignature(alg, &key.PublicKey, signed, sig) || verifyJWTSignature(alg, &key.PublicKey, []byte("other"), sig) {
			t.Errorf("%s signatures are not checked", alg)
		}
		for _, wrong := range []string{"RS256", "XX512", "RS", "XXX12"} {
			if verifyJWTSignature(wrong, &key.PublicKey, signed, sig) {
				t.Errorf("a signature made with %s passed as %s", alg, wrong)
			}
		}
	}
}

func TestProviderKeysWithoutAName(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	jwk := func(use string) map[string]string {
		return map[string]string{"kty": "RSA", "use": use, "n": b64Text(key.N.Bytes()), "e": b64Text(big.NewInt(int64(key.E)).Bytes())}
	}
	keys, err := json.Marshal(map[string]any{"keys": []map[string]string{jwk("enc"), {"kty": "oct"}, jwk("sig")}})
	if err != nil {
		t.Fatal(err)
	}
	pages := map[string]string{"/keys": string(keys)}
	provider := scriptedProvider(t, pages)
	s := newTestServer(t, func(c *Config) {
		c.AllowAnonymous = false
		c.OAuth = OAuthConfig{
			Enabled: true, Audience: "tak", Issuer: testIssuer, JWKSURL: provider.URL + "/keys", DiscoveryURL: provider.URL + "/doc",
			AdminClaimName: "chief", RedirectURI: "https://tak.example/login/redirect", ClientID: "tak",
		}
	})
	pages["/doc"] = `{"authorization_endpoint":"` + provider.URL + `/auth"}`
	claims := providerClaims("pat")
	claims["chief"] = true
	token := map[string]string{"Authorization": "Bearer " + signedToken(t, key, "", claims)}
	runCalls(t, s, token, []apiCall{{"GET", "/api/me", "", 200, "pat"}, {"GET", "/token/callsign", "", 200, "pat"}, {"GET", "/Marti/api/util/isAdmin", "", 200, "true"}})

	browser := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	for path, want := range map[string]string{
		"/login/auth": "redirect_uri=" + url.QueryEscape("https://tak.example/login/redirect"), "/login/refresh?next=/map": "/login/auth?next=%2Fmap", "/logout": "/",
	} {
		resp, err := browser.Get(plainURL(s, path))
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if to := resp.Header.Get("Location"); resp.StatusCode != http.StatusFound || !strings.Contains(to, want) {
			t.Errorf("%s: %d to %s", path, resp.StatusCode, to)
		}
	}

	soon := time.Now().Add(time.Hour)
	fill := func(expires time.Time) {
		s.oidc.mu.Lock()
		defer s.oidc.mu.Unlock()
		for i := range maxCachedIDTokens + 1 {
			s.oidc.idCache[fmt.Sprint(i)] = oidcCached{user: "x", expires: expires}
		}
	}
	for name, expires := range map[string]time.Time{"old": time.Now().Add(-time.Hour), "current": soon} {
		fill(expires)
		if st := bearerStatus(t, s, signedToken(t, key, "", providerClaims("user-"+name))); st != http.StatusOK {
			t.Errorf("signing in with a full cache of %s sign-ins: %d", name, st)
		}
		s.oidc.mu.Lock()
		if n := len(s.oidc.idCache); n > maxCachedIDTokens {
			t.Errorf("%d %s sign-ins are remembered", n, name)
		}
		s.oidc.mu.Unlock()
	}
}

func TestRevokedTokensAreForgottenAfterTheyExpire(t *testing.T) {
	dir := t.TempDir()
	o, err := openOIDC(dir)
	if err != nil {
		t.Fatal(err)
	}
	for jti, expires := range map[string]time.Time{"old": time.Now().Add(-time.Hour), "live": time.Now().Add(time.Hour)} {
		if err := o.revoked.Put(jti, issuedToken{JTI: jti, Expires: expires}); err != nil {
			t.Fatal(err)
		}
	}
	o.Close()
	if o, err = openOIDC(dir); err != nil {
		t.Fatal(err)
	}
	defer o.Close()
	if o.isRevoked("old") || !o.isRevoked("live") || o.revoked.Len() != 1 {
		t.Error("the list of revoked tokens is wrong after a restart")
	}
	o.record(oauthClaims{}, "x", false)
	if o.issued.Len() != 0 {
		t.Error("a token without an ID was recorded")
	}
	if (*oidcState)(nil).isRevoked("live") {
		t.Error("a token is revoked without a list")
	}
}
