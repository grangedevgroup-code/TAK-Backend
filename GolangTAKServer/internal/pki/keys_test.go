package pki

import (
	"bytes"
	"crypto"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestOldEncryptedKeysAreRead(t *testing.T) {
	key, err := NewKey(0)
	if err != nil {
		t.Fatal(err)
	}
	der := x509.MarshalPKCS1PrivateKey(key)
	var last *pem.Block
	for _, kind := range []x509.PEMCipher{x509.PEMCipherDES, x509.PEMCipher3DES, x509.PEMCipherAES128, x509.PEMCipherAES192, x509.PEMCipherAES256} {
		block, err := x509.EncryptPEMBlock(rand.Reader, "RSA PRIVATE KEY", der, []byte("secret"), kind)
		if err != nil {
			t.Fatal(err)
		}
		got, err := ParseKeyPEM(pem.EncodeToMemory(block), "secret")
		if err != nil || !key.Equal(got) {
			t.Errorf("cipher %v: %v", kind, err)
		}
		if _, err := ParseKeyPEM(pem.EncodeToMemory(block), ""); err == nil || !strings.Contains(err.Error(), "password") {
			t.Errorf("without a password: %v", err)
		}
		if got, err := ParseKeyPEM(pem.EncodeToMemory(block), "wrong"); err == nil {
			t.Errorf("a wrong password opened %v", got)
		}
		last = block
	}
	iv := strings.Split(last.Headers["DEK-Info"], ",")[1]
	for _, info := range []string{"", "AES-256-CBC", "AES-256-CBC,zz", "AES-256-CBC,00", "AES-256-CBC," + iv[:16], "RC2-CBC," + iv} {
		last.Headers["DEK-Info"] = info
		if _, err := ParseKeyPEM(pem.EncodeToMemory(last), "secret"); err == nil {
			t.Errorf("a key with the cipher %q was read", info)
		}
	}
}

func TestEveryKeyTypeIsReadAndCompared(t *testing.T) {
	curve, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	_, edwards, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	sec1, err := x509.MarshalECPrivateKey(curve)
	if err != nil {
		t.Fatal(err)
	}
	edPEM, err := KeyPEM(edwards)
	if err != nil {
		t.Fatal(err)
	}
	other := ca(t).Cert.PublicKey
	for _, c := range []struct {
		pem  []byte
		want crypto.PublicKey
	}{
		{append(ca(t).CertPEM, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: sec1})...), curve.Public()},
		{edPEM, edwards.Public()},
	} {
		got, err := ParseKeyPEM(c.pem, "")
		if err != nil {
			t.Fatal(err)
		}
		if !PublicKeysEqual(c.want, got.Public()) || PublicKeysEqual(c.want, other) || PublicKeysEqual(other, c.want) {
			t.Errorf("%T was compared wrongly", c.want)
		}
	}
	if PublicKeysEqual("a", "a") || keyID("a") != nil {
		t.Error("text was taken for a key")
	}
	if _, err := KeyPEM("a"); err == nil {
		t.Error("text was saved as a key")
	}
}

func TestKeysThatCannotSignAreRefused(t *testing.T) {
	exchange, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	noSigner, err := KeyPEM(exchange)
	if err != nil {
		t.Fatal(err)
	}
	junk := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: []byte("junk")})
	locked := pem.EncodeToMemory(&pem.Block{Type: "ENCRYPTED PRIVATE KEY", Bytes: []byte("junk")})
	short := pem.EncodeToMemory(&pem.Block{Type: "ENCRYPTED PRIVATE KEY", Bytes: []byte{0x30, 0}})
	for _, data := range [][]byte{nil, ca(t).CertPEM, noSigner, junk, locked, short} {
		if key, err := ParseKeyPEM(data, "secret"); err == nil {
			t.Errorf("%q was read as %T", data, key)
		}
	}
}

func TestOnlyAMatchingAuthorityIsLoaded(t *testing.T) {
	authority := ca(t)
	key, err := NewKey(0)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := authority.IssueClient("erin", &key.PublicKey, false, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	keyPEM, err := KeyPEM(key)
	if err != nil {
		t.Fatal(err)
	}
	broken := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: []byte("junk")})
	for why, c := range map[string][2][]byte{
		"no certificate":            {keyPEM, keyPEM},
		"a broken certificate":      {broken, keyPEM},
		"no key":                    {authority.CertPEM, nil},
		"another certificate's key": {authority.CertPEM, keyPEM},
		"a user's certificate":      {CertPEM(cert), keyPEM},
	} {
		if _, err := LoadCA(c[0], c[1], ""); err == nil {
			t.Errorf("an authority was loaded from %s", why)
		}
	}
	withoutID := *authority.Cert
	withoutID.SubjectKeyId = nil
	signed, err := (&CA{Cert: &withoutID, Key: authority.Key}).IssueClient("finn", &key.PublicKey, false, time.Hour)
	if err != nil || !bytes.Equal(signed.AuthorityKeyId, keyID(authority.Cert.PublicKey)) {
		t.Errorf("a certificate from an authority without a key ID: %v", err)
	}
	if _, err := authority.IssueClient("gail", "not a key", false, time.Hour); err == nil {
		t.Error("a certificate was issued for text")
	}
}

func TestBrokenCertificateRequestsAreRefused(t *testing.T) {
	key, err := NewKey(0)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{}, key)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ParseCSR([]byte(base64.RawURLEncoding.EncodeToString(der))); err != nil {
		t.Errorf("a request in web base64: %v", err)
	}
	forged := bytes.Clone(der)
	forged[len(forged)-1] ^= 1
	for _, body := range [][]byte{nil, []byte("!!!"), []byte("AAAA"), forged, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: forged})} {
		if _, err := ParseCSR(body); err == nil {
			t.Errorf("a broken request of %d bytes was accepted", len(body))
		}
	}
}

func TestLongNamesAreLeftOutOfCertificates(t *testing.T) {
	dns, ips := NormalizeNames([]string{strings.Repeat("a", maxDNSNameLen+1), "TAK.example", "tak.example", "", "10.0.0.2", "10.0.0.1"})
	if len(dns) != 1 || dns[0] != "TAK.example" || len(ips) != 2 || ips[0].String() != "10.0.0.1" {
		t.Errorf("names %v, addresses %v", dns, ips)
	}
}

func TestReplacingAFileNeverLosesBothCopies(t *testing.T) {
	dir := t.TempDir()
	empty, full, file := filepath.Join(dir, "empty"), filepath.Join(dir, "full"), filepath.Join(dir, "file")
	if err := os.MkdirAll(filepath.Join(full, "inside"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(empty, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{empty, file, file, filepath.Join(dir, "new", "file")} {
		if err := WriteFileAtomic(path, []byte("content"), 0o600); err != nil {
			t.Errorf("%s: %v", path, err)
		}
		if got, err := os.ReadFile(path); err != nil || string(got) != "content" {
			t.Errorf("%s holds %q, %v", path, got, err)
		}
	}
	for _, path := range []string{full, filepath.Join(file, "x")} {
		if WriteFileAtomic(path, []byte("content"), 0o600) == nil {
			t.Errorf("%s was written", path)
		}
	}
	left, err := filepath.Glob(filepath.Join(dir, ".tmp-*"))
	if err != nil || len(left) != 0 {
		t.Errorf("temporary files stayed: %v %v", left, err)
	}
}

func TestFilesThatBelongTogetherAreReplacedTogether(t *testing.T) {
	dir := t.TempDir()
	key, cert, blocked := filepath.Join(dir, "ca.key"), filepath.Join(dir, "ca.pem"), filepath.Join(dir, "ca.pem", "inside")
	if err := WriteFilesAtomic(File{key, []byte("old key"), 0o600}, File{cert, []byte("old cert"), 0o644}); err != nil {
		t.Fatal(err)
	}
	if WriteFilesAtomic(File{key, []byte("new key"), 0o600}, File{blocked, []byte("new cert"), 0o644}) == nil {
		t.Error("a file was written inside another file")
	}
	for path, want := range map[string]string{key: "old key", cert: "old cert"} {
		if got, err := os.ReadFile(path); err != nil || string(got) != want {
			t.Errorf("%s holds %q, %v after a failed change", path, got, err)
		}
	}
	fresh := filepath.Join(dir, "new.key")
	inTheWay := filepath.Join(dir, "folder.pem")
	if err := os.MkdirAll(filepath.Join(inTheWay, "inside"), 0o700); err != nil {
		t.Fatal(err)
	}
	if WriteFilesAtomic(File{fresh, []byte("new"), 0o600}, File{key, []byte("new key"), 0o644}, File{inTheWay, []byte("new cert"), 0o644}) == nil {
		t.Error("a folder was replaced by a file")
	}
	if got, err := os.ReadFile(key); err != nil || string(got) != "old key" {
		t.Errorf("the key holds %q, %v although its certificate could not be replaced", got, err)
	}
	if info, err := os.Stat(key); err != nil || info.Mode().Perm()&0o077 != 0 && runtime.GOOS != "windows" {
		t.Errorf("the key that was put back is open to others: %v %v", info.Mode(), err)
	}
	if _, err := os.Stat(fresh); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a new file stayed without the others: %v", err)
	}
	if WriteFilesAtomic(File{inTheWay, []byte("new key"), 0o600}, File{cert, []byte("new cert"), 0o644}) == nil {
		t.Error("a folder was replaced by a file")
	}
	if got, err := os.ReadFile(cert); err != nil || string(got) != "old cert" {
		t.Errorf("the certificate holds %q, %v although its key could not be replaced", got, err)
	}
	if left, err := filepath.Glob(filepath.Join(dir, ".tmp-*")); err != nil || len(left) != 0 {
		t.Errorf("temporary files stayed: %v %v", left, err)
	}
}
