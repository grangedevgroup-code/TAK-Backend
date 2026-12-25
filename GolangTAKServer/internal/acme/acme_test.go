package acme_test

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/acme"
	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/acme/acmetest"
)

var names = []string{"tak.example.org", "map.example.org"}

// answers is a web server that answers the challenges it was given.
type answers struct {
	sync.Map
}

func (a *answers) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	v, ok := a.Load(strings.TrimPrefix(r.URL.Path, "/.well-known/acme-challenge/"))
	if !ok {
		http.NotFound(w, r)
		return
	}
	w.Write([]byte(v.(string)))
}

func (a *answers) solve(token, keyAuth string) func() {
	a.Store(token, keyAuth)
	return func() { a.Delete(token) }
}

func newKey(t *testing.T) *ecdsa.PrivateKey {
	t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func setup(t *testing.T) (*acmetest.CA, *answers) {
	a := &answers{}
	solver := httptest.NewServer(a)
	t.Cleanup(solver.Close)
	return acmetest.New(t, solver.URL), a
}

func TestObtainCertificate(t *testing.T) {
	ca, a := setup(t)
	c := &acme.Client{Directory: ca.Directory(), Key: newKey(t), Email: "ops@example.org"}
	ca.RejectNonces(2)
	for range 2 {
		chain, err := c.Obtain(context.Background(), names, newKey(t), a.solve)
		if err != nil {
			t.Fatal(err)
		}
		block, _ := pem.Decode(chain)
		cert, err := x509.ParseCertificate(block.Bytes)
		if err != nil || !slices.Equal(cert.DNSNames, names) || cert.Issuer.CommonName != acmetest.Issuer {
			t.Fatalf("certificate for %v: %v", cert.DNSNames, err)
		}
	}
	a.Range(func(token, _ any) bool {
		t.Errorf("the answer for %v is still served", token)
		return true
	})
}

func TestRefusalsSayWhy(t *testing.T) {
	ca, a := setup(t)
	refuse := func(token, _ string) func() { return a.solve(token, "wrong") }
	for _, c := range []struct {
		path   string
		status int
		body   string
		solve  acme.Solver
		want   string
	}{
		{"/dir", 503, "busy", a.solve, "HTTP 503"},
		{"/dir", 200, "busy", a.solve, "invalid character"},
		{"/dir", 200, `{"newNonce":"http://[::1"}`, a.solve, "missing ']'"},
		{"/dir", 200, "{}", a.solve, "lists no addresses"},
		{"/nonce", 200, "", a.solve, "no nonce"},
		{"/account", 201, "{}", a.solve, "the account has no location"},
		{"/account", 403, `{"type":"unauthorized","detail":"the account is blocked"}`, a.solve, "the account is blocked"},
		{"/order", 429, `{"detail":"too many certificates"}`, a.solve, "too many certificates"},
		{"/order", 500, "<html>", a.solve, "HTTP 500"},
		{"/order", 200, "<html>", a.solve, "invalid character"},
		{"/authz/map.example.org", 404, "", a.solve, "HTTP 404"},
		{"/authz/tak.example.org", 200, `{"status":"pending","identifier":{"value":"tak.example.org"}}`, a.solve, "no http-01 challenge for tak.example.org"},
		{"/authz/tak.example.org", 200, `{"status":"invalid","identifier":{"value":"tak.example.org"},"challenges":[{"type":"http-01","url":"` + strings.TrimSuffix(ca.Directory(), "/dir") +
			`/challenge/tak.example.org","error":{"detail":"no route to host"}}]}`, a.solve, "tak.example.org failed validation: no route to host"},
		{"", 0, "", refuse, "tak.example.org failed validation"},
		{"/challenge/tak.example.org", 400, `{"detail":"the order is gone"}`, a.solve, "the order is gone"},
		{"/finalize", 403, `{"detail":"the request was refused"}`, a.solve, "the request was refused"},
		{"/order/1", 200, `{"status":"invalid"}`, a.solve, "the order became invalid"},
		{"/cert", 500, `{"detail":"no certificate"}`, a.solve, "no certificate"},
		{"/cert", 200, "<html>", a.solve, "not PEM"},
	} {
		ca.Restore()
		if c.path != "" {
			ca.Reply(c.path, c.status, c.body)
		}
		client := &acme.Client{Directory: ca.Directory(), Key: newKey(t)}
		_, err := client.Obtain(context.Background(), names, newKey(t), c.solve)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s answering %d %q gave %v", c.path, c.status, c.body, err)
		}
	}
	ca.Restore()
	ca.RejectNonces(3)
	client := &acme.Client{Directory: ca.Directory(), Key: newKey(t)}
	if err := client.Register(context.Background()); err == nil || !strings.Contains(err.Error(), "rejecting nonces") {
		t.Errorf("refused nonces gave %v", err)
	}
	for _, address := range []string{"http://[::1", "ftp://127.0.0.1/", "http://127.0.0.1:1/"} {
		client := &acme.Client{Directory: address, Key: newKey(t)}
		if err := client.Register(context.Background()); err == nil {
			t.Errorf("%s was used as a directory", address)
		}
	}
}

func TestWaitingEndsWithTheContext(t *testing.T) {
	ca, a := setup(t)
	ca.Reply("/order/1", 200, `{"status":"processing"}`)
	ctx, cancel := context.WithCancel(context.Background())
	client := &acme.Client{Directory: ca.Directory(), Key: newKey(t), HTTP: &http.Client{Transport: cancelAt{"/order/1", cancel}}}
	if _, err := client.Obtain(ctx, names, newKey(t), a.solve); err == nil || !strings.Contains(err.Error(), "context canceled") {
		t.Errorf("a stopped request gave %v", err)
	}
}

// cancelAt sends requests and calls stop once a path has been answered.
type cancelAt struct {
	path string
	stop context.CancelFunc
}

func (c cancelAt) RoundTrip(r *http.Request) (*http.Response, error) {
	resp, err := http.DefaultTransport.RoundTrip(r.WithContext(context.WithoutCancel(r.Context())))
	if r.URL.Path == c.path {
		c.stop()
	}
	return resp, err
}
