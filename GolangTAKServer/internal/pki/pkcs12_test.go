package pki

import (
	"bytes"
	"crypto/x509"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// opensslStore writes a key, its certificate and its authority to a PKCS12 file with these options.
func opensslStore(t *testing.T, options ...string) (data []byte, commonName string) {
	t.Helper()
	bin := openssl(t)
	authority := ca(t)
	key, err := NewKey(2048)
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
	dir := t.TempDir()
	source, target := filepath.Join(dir, "all.pem"), filepath.Join(dir, "store.p12")
	if err := os.WriteFile(source, bytes.Join([][]byte{keyPEM, CertPEM(cert), CertPEM(authority.Cert)}, nil), 0o600); err != nil {
		t.Fatal(err)
	}
	args := append([]string{"pkcs12", "-export", "-in", source, "-passout", "pass:secret", "-out", target}, options...)
	if out, err := exec.Command(bin, args...).CombinedOutput(); err != nil {
		t.Skipf("this OpenSSL cannot write %v: %v %s", options, err, out)
	}
	data, err = os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	return data, "erin"
}

func TestStoresInEveryCipherAreRead(t *testing.T) {
	for name, options := range map[string][]string{
		"AES-128":      {"-keypbe", "AES-128-CBC", "-certpbe", "AES-128-CBC", "-macalg", "sha512"},
		"AES-192":      {"-keypbe", "AES-192-CBC", "-certpbe", "AES-192-CBC", "-macalg", "sha1"},
		"triple DES":   {"-keypbe", "DES-EDE3-CBC", "-certpbe", "DES-EDE3-CBC"},
		"no cipher":    {"-keypbe", "NONE", "-certpbe", "NONE"},
		"no signature": {"-nomac"},
	} {
		t.Run(name, func(t *testing.T) {
			data, want := opensslStore(t, options...)
			got, err := DecodePKCS12(data, "secret")
			if err != nil || got.Cert == nil || got.Cert.Subject.CommonName != want || got.Key == nil || len(got.Certs) != 2 {
				t.Fatalf("read %+v, %v", got, err)
			}
			if name != "no cipher" {
				if _, err := DecodePKCS12(data, "wrong"); err == nil {
					t.Error("a wrong password was accepted")
				}
			}
		})
	}
	data, _ := opensslStore(t, "-keypbe", "CAMELLIA-128-CBC", "-certpbe", "CAMELLIA-128-CBC")
	if _, err := DecodePKCS12(data, "secret"); err != ErrUnsupportedPKCS12 {
		t.Errorf("an unknown cipher gave %v", err)
	}
}

func TestDamagedStoresAreRefusedSafely(t *testing.T) {
	for _, options := range [][]string{{"-nomac", "-iter", "1"}, {"-keypbe", "NONE", "-certpbe", "NONE", "-nomac"}, {"-iter", "1", "-maciter"}} {
		data, _ := opensslStore(t, options...)
		for i := range data {
			for _, change := range []byte{0x01, 0x80, 0xff} {
				damaged := bytes.Clone(data)
				damaged[i] ^= change
				DecodePKCS12(damaged, "secret")
			}
			if _, err := DecodePKCS12(data[:i], "secret"); err == nil {
				t.Fatalf("a store cut after %d of %d bytes was accepted", i, len(data))
			}
		}
	}
	if _, err := EncodeTrustStore(nil, "secret"); err == nil {
		t.Error("an empty trust store was written")
	}
	authority := ca(t)
	if _, err := EncodePKCS12("not a key", authority.Cert, []*x509.Certificate{}, "secret", ""); err == nil {
		t.Error("a store without a real key was written")
	}
	if _, err := parseRounds(elem{tag: 0x02, content: []byte{0x7f, 0xff, 0xff, 0xff}}); err != ErrUnsupportedPKCS12 {
		t.Errorf("two billion rounds gave %v", err)
	}
}
