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
	"os"
	"path/filepath"
	"testing"
	"time"
)

// publicAuthority signs web certificates the test server trusts.
type publicAuthority struct {
	t    *testing.T
	key  *ecdsa.PrivateKey
	cert *x509.Certificate
}

func newPublicAuthority(t *testing.T) *publicAuthority {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	a := &publicAuthority{t: t, key: key}
	a.cert = a.sign(&x509.Certificate{
		Subject: pkix.Name{CommonName: "Public test authority"}, NotAfter: time.Now().Add(48 * time.Hour),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign,
	}, nil, key)
	return a
}

func (a *publicAuthority) sign(c, parent *x509.Certificate, key *ecdsa.PrivateKey) *x509.Certificate {
	a.t.Helper()
	c.SerialNumber, c.NotBefore = big.NewInt(time.Now().UnixNano()), time.Now().Add(-time.Hour)
	if parent == nil {
		parent = c
	}
	der, err := x509.CreateCertificate(rand.Reader, c, parent, &key.PublicKey, a.key)
	if err != nil {
		a.t.Fatal(err)
	}
	signed, err := x509.ParseCertificate(der)
	if err != nil {
		a.t.Fatal(err)
	}
	return signed
}

// issue writes a certificate and its key and returns where they are.
func (a *publicAuthority) issue(name string, life time.Duration) (string, string) {
	a.t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		a.t.Fatal(err)
	}
	leaf := a.sign(&x509.Certificate{
		Subject: pkix.Name{CommonName: name}, DNSNames: []string{name}, NotAfter: time.Now().Add(life), ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}, a.cert, key)
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		a.t.Fatal(err)
	}
	dir := a.t.TempDir()
	certFile, keyFile := filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem")
	chain := append(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: leaf.Raw}), pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: a.cert.Raw})...)
	if err := os.WriteFile(certFile, chain, 0o600); err != nil {
		a.t.Fatal(err)
	}
	if err := os.WriteFile(keyFile, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER}), 0o600); err != nil {
		a.t.Fatal(err)
	}
	return certFile, keyFile
}

func TestATrustedCertificateIsShownForItsName(t *testing.T) {
	authority := newPublicAuthority(t)
	certFile, keyFile := authority.issue("tak.example.org", 24*time.Hour)
	s := newTestServer(t, func(c *Config) {
		c.Address = "tak.example.org"
		c.Certificates.PublicCertFile, c.Certificates.PublicKeyFile = certFile, keyFile
	})
	if s.refreshPublicCert(true) != nil {
		t.Fatal("a certificate from an unknown authority was used")
	}
	if trusted, _ := s.EnrollTrust(); trusted {
		t.Error("enrollment says devices trust this server")
	}
	s.pubCert.roots = x509.NewCertPool()
	s.pubCert.roots.AddCert(authority.cert)
	if s.refreshPublicCert(true) == nil {
		t.Fatal("the configured certificate is not used")
	}
	if trusted, source := s.EnrollTrust(); !trusted || source != "configured certificate" {
		t.Errorf("enrollment says %v from %q", trusted, source)
	}
	for name, public := range map[string]bool{"tak.example.org": true, "other.example.org": false, "": false} {
		if got := s.publicCertFor(&tls.ClientHelloInfo{ServerName: name}) != nil; got != public {
			t.Errorf("someone asking for %q gets the public certificate: %v", name, got)
		}
	}
	newer, newerKey := authority.issue("tak.example.org", 30*time.Hour)
	if _, err := s.UpdateConfig(func(c *Config) error {
		c.Certificates.PublicCertFile, c.Certificates.PublicKeyFile = newer, newerKey
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	before := s.publicCertFor(nil).Leaf.NotAfter
	if after := s.refreshPublicCert(true).cert.Leaf.NotAfter; !after.After(before) {
		t.Errorf("the newer certificate, valid until %v, is not used", after)
	}
	ending, endingKey := authority.issue("tak.example.org", time.Minute)
	if _, err := s.UpdateConfig(func(c *Config) error {
		c.Certificates.PublicCertFile, c.Certificates.PublicKeyFile = ending, endingKey
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if s.refreshPublicCert(true) != nil || s.publicCertFor(nil) != nil {
		t.Error("a certificate that is about to end is still used")
	}
}
