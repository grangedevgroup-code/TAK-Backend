package server

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/acme/acmetest"
)

func TestLetsEncryptCertificateUse(t *testing.T) {
	s := newTestServer(t, nil)
	k, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(7),
		Subject:      pkix.Name{CommonName: "tak.example.org"},
		DNSNames:     []string{"tak.example.org"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(60 * 24 * time.Hour),
	}
	der, _ := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &k.PublicKey, k)
	certFile, keyFile, _ := s.acmePaths()
	os.WriteFile(certFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600)
	kd, _ := x509.MarshalECPrivateKey(k)
	os.WriteFile(keyFile, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: kd}), 0o600)
	s.loadACMECert()

	peer := func(name string) *x509.Certificate { return shownCertificate(t, s, name) }
	if c := peer("tak.example.org"); c.Subject.CommonName != "tak.example.org" {
		t.Fatalf("by name: %s", c.Subject.CommonName)
	}
	if c := peer("127.0.0.1"); c.Subject.CommonName == "tak.example.org" {
		t.Fatal("the public certificate was used for an IP address")
	}
	if c := peer("other.example.org"); c.Subject.CommonName == "tak.example.org" {
		t.Fatal("the public certificate was used for another name")
	}

	s.acme.challenges.Store("abc", "abc.thumb")
	st, body := doReq(t, http.DefaultClient, "GET", plainURL(s, "/.well-known/acme-challenge/abc"), nil, nil)
	if st != 200 || string(body) != "abc.thumb" {
		t.Fatalf("challenge: %d %s", st, body)
	}
	if st, _ := doReq(t, http.DefaultClient, "GET", plainURL(s, "/.well-known/acme-challenge/nope"), nil, nil); st != 404 {
		t.Fatal("unknown challenge answered")
	}
	if s.needsACME() {
		t.Fatal("a certificate valid for 60 days should not be renewed yet")
	}
}

// shownCertificate connects to a server under a name and returns the certificate it shows.
func shownCertificate(t *testing.T, s *Server, name string) *x509.Certificate {
	t.Helper()
	conn, err := tls.DialWithDialer(
		&net.Dialer{Timeout: 5 * time.Second},
		"tcp",
		"127.0.0.1:"+strconv.Itoa(s.Config().Ports.Enroll),
		&tls.Config{ServerName: name, InsecureSkipVerify: true},
	)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	return conn.ConnectionState().PeerCertificates[0]
}

// certificateServer is a server that gets its public certificate from a test authority.
func certificateServer(t *testing.T) (*Server, *acmetest.CA) {
	t.Helper()
	port := freePort(t)
	ca := acmetest.New(t, "http://127.0.0.1:"+strconv.Itoa(port))
	s := newTestServer(t, func(c *Config) {
		c.ACME = ACMEConfig{
			Enabled: true, Email: "ops@example.org", Directory: ca.Directory(), ChallengePort: port,
			Domains: []string{" TAK.example.org ", "tak.example.org", "192.0.2.1", "", "map.example.org"},
		}
	})
	waitFor(t, "the first certificate", 20*time.Second, func() bool { return s.acme.cert.Load() != nil })
	return s, ca
}

func TestAPublicCertificateIsRequestedAndRenewed(t *testing.T) {
	s, _ := certificateServer(t)
	first := shownCertificate(t, s, "map.example.org")
	if first.Issuer.CommonName != acmetest.Issuer || !slices.Equal(first.DNSNames, []string{"tak.example.org", "map.example.org"}) {
		t.Fatalf("the server shows a certificate from %s for %v", first.Issuer.CommonName, first.DNSNames)
	}
	runCalls(t, s, adminHeaders(t, s), []apiCall{
		{"GET", "/api/letsencrypt", "", http.StatusOK, `"issuer":"` + acmetest.Issuer + `"`},
		{"GET", "/api/letsencrypt", "", http.StatusOK, "map.example.org"},
		{"POST", "/api/letsencrypt", "", http.StatusAccepted, "ok"},
	})
	waitFor(t, "a renewed certificate", 20*time.Second, func() bool {
		return shownCertificate(t, s, "tak.example.org").SerialNumber.Cmp(first.SerialNumber) > 0
	})
	renewed := s.acme.cert.Load()
	if err := s.renewACME(false); err != nil || s.acme.cert.Load() != renewed {
		t.Errorf("a new certificate was replaced: %v", err)
	}
	_, err := s.UpdateConfig(func(c *Config) error {
		c.ACME.Domains = append(slices.Clone(c.ACME.Domains), "new.example.org")
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.renewACME(false); err != nil || s.acme.cert.Load().Leaf.VerifyHostname("new.example.org") != nil {
		t.Errorf("an added name did not get a certificate: %v", err)
	}
}

func TestAFailedRequestKeepsTheOldCertificate(t *testing.T) {
	s, ca := certificateServer(t)
	old := shownCertificate(t, s, "tak.example.org")
	certFile, keyFile, accountFile := s.acmePaths()
	saved := func() string {
		cert, _ := os.ReadFile(certFile)
		key, _ := os.ReadFile(keyFile)
		return string(cert) + string(key)
	}
	before := saved()
	fails := func(why string) {
		t.Helper()
		err := s.renewACME(true)
		if err == nil || !strings.Contains(err.Error(), why) {
			t.Errorf("the request gave %v instead of %q", err, why)
		}
		runCalls(t, s, adminHeaders(t, s), []apiCall{{"GET", "/api/letsencrypt", "", http.StatusOK, why}})
		if saved() != before || shownCertificate(t, s, "tak.example.org").SerialNumber.Cmp(old.SerialNumber) != 0 {
			t.Errorf("the old certificate was lost when %s", why)
		}
	}
	ca.Reply("/order", http.StatusForbidden, `{"detail":"the name is on a block list"}`)
	fails("the name is on a block list")
	ca.Restore()

	busy, err := net.Listen("tcp", "127.0.0.1:"+strconv.Itoa(s.Config().ACME.ChallengePort))
	if err != nil {
		t.Fatal(err)
	}
	fails("is needed for Let's Encrypt validation")
	busy.Close()

	blocked := filepath.Join(filepath.Dir(keyFile), "blocked")
	if err := os.Rename(keyFile, blocked); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(keyFile, "in the way"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := s.renewACME(true); err == nil {
		t.Error("a certificate whose key could not be saved was reported as installed")
	}
	os.RemoveAll(keyFile)
	if err := os.Rename(blocked, keyFile); err != nil {
		t.Fatal(err)
	}
	if saved() != before {
		t.Error("the certificate was replaced without its key")
	}

	if err := os.WriteFile(accountFile, []byte("damaged"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := s.renewACME(true); err != nil {
		t.Fatalf("a damaged account key stopped the renewal: %v", err)
	}
	s.acme.mu.Lock()
	defer s.acme.mu.Unlock()
	if s.acme.lastErr != "" {
		t.Errorf("the page still shows %q after a certificate was installed", s.acme.lastErr)
	}
}

func TestAPublicCertificateNeedsANameAndTheSetting(t *testing.T) {
	s := newTestServer(t, nil)
	runCalls(t, s, adminHeaders(t, s), []apiCall{
		{"GET", "/api/letsencrypt", "", http.StatusOK, `"enabled":false`},
		{"POST", "/api/letsencrypt", "", http.StatusBadRequest, "turn on Let's Encrypt first"},
	})
	if s.autoACME() {
		t.Error("a certificate would be requested without a public name")
	}
	if err := s.renewACME(true); err == nil || !strings.Contains(err.Error(), "add at least one DNS name") {
		t.Errorf("a request without names gave %v", err)
	}
	busy, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer busy.Close()
	_, err = s.UpdateConfig(func(c *Config) error {
		c.ACMEDomain = "tak.example.org"
		c.ACME.ChallengePort = busy.Addr().(*net.TCPAddr).Port
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if !s.autoACME() || !slices.Equal(s.acmeTargets(), []string{"tak.example.org"}) {
		t.Errorf("the public name was not used, only %v", s.acmeTargets())
	}
	if err := s.renewACME(true); err != nil {
		t.Errorf("a port that is in use was reported although nobody asked for a certificate: %v", err)
	}
}
