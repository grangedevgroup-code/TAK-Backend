package revocation

import (
	"bytes"
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"encoding/pem"
	"errors"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type testCA struct {
	cert *x509.Certificate
	key  crypto.Signer
}

func newCA(t *testing.T, cn string) *testCA {
	t.Helper()
	k, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: cn},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(24 * time.Hour),
		IsCA:                  true,
		BasicConstraintsValid: true,
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &k.PublicKey, k)
	if err != nil {
		t.Fatal(err)
	}
	c, _ := x509.ParseCertificate(der)
	return &testCA{cert: c, key: k}
}

func (ca *testCA) issue(
	t *testing.T,
	cn string,
	serial int64,
	ocspURL string,
	eku ...x509.ExtKeyUsage,
) *x509.Certificate {
	t.Helper()
	k, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if len(eku) == 0 {
		eku = []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(serial),
		Subject:      pkix.Name{CommonName: cn},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(24 * time.Hour),
		ExtKeyUsage:  eku,
	}
	if ocspURL != "" {
		tmpl.OCSPServer = []string{ocspURL}
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, ca.cert, &k.PublicKey, ca.key)
	if err != nil {
		t.Fatal(err)
	}
	c, _ := x509.ParseCertificate(der)
	return c
}

func (ca *testCA) crl(t *testing.T, next time.Time, serials ...int64) []byte {
	t.Helper()
	var entries []x509.RevocationListEntry
	for _, s := range serials {
		entries = append(
			entries,
			x509.RevocationListEntry{SerialNumber: big.NewInt(s), RevocationTime: time.Now().Add(-time.Minute)},
		)
	}
	this := time.Now().Add(-time.Minute)
	if !this.Before(next) {
		this = next.Add(-time.Hour)
	}
	der, err := x509.CreateRevocationList(
		rand.Reader,
		&x509.RevocationList{
			Number:                    big.NewInt(time.Now().UnixNano()),
			ThisUpdate:                this,
			NextUpdate:                next,
			RevokedCertificateEntries: entries,
		},
		ca.cert,
		ca.key,
	)
	if err != nil {
		t.Fatal(err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "X509 CRL", Bytes: der})
}

func TestCRLRevokesAndReloads(t *testing.T) {
	ca := newCA(t, "CA")
	good, bad := ca.issue(t, "good", 10, ""), ca.issue(t, "bad", 11, "")
	path := filepath.Join(t.TempDir(), "ca.crl")
	os.WriteFile(path, ca.crl(t, time.Now().Add(time.Hour), 11), 0o600)
	c := New()
	now := time.Now()
	c.Now = func() time.Time { return now }
	if errs := c.Configure(Config{CRLFiles: []string{path}}); len(errs) > 0 {
		t.Fatal(errs)
	}
	if err := c.Check(context.Background(), [][]*x509.Certificate{{good, ca.cert}}); err != nil {
		t.Fatalf("good: %v", err)
	}
	if err := c.Check(context.Background(), [][]*x509.Certificate{{bad, ca.cert}}); !errors.Is(err, ErrRevoked) {
		t.Fatalf("bad: %v", err)
	}
	os.WriteFile(path, ca.crl(t, time.Now().Add(time.Hour), 10, 11, 12), 0o600)
	now = now.Add(31 * time.Second)
	if err := c.Check(context.Background(), [][]*x509.Certificate{{good, ca.cert}}); !errors.Is(err, ErrRevoked) {
		t.Fatalf("after reload: %v", err)
	}
	if info := c.CRLs(); len(info) != 1 || info[0].Revoked != 3 || !info[0].Loaded {
		t.Fatalf("crl info %+v", info)
	}
}

func (ca *testCA) crlV1(t *testing.T, serials ...int64) []byte {
	t.Helper()
	type entry struct {
		SerialNumber   *big.Int
		RevocationDate time.Time
	}
	type tbs struct {
		Signature  pkix.AlgorithmIdentifier
		Issuer     asn1.RawValue
		ThisUpdate time.Time
		NextUpdate time.Time
		Revoked    []entry
	}
	alg := pkix.AlgorithmIdentifier{Algorithm: asn1.ObjectIdentifier{1, 2, 840, 10045, 4, 3, 2}}
	var revoked []entry
	for _, s := range serials {
		revoked = append(revoked, entry{big.NewInt(s), time.Now().Add(-time.Minute).UTC().Truncate(time.Second)})
	}
	body, err := asn1.Marshal(
		tbs{
			Signature:  alg,
			Issuer:     asn1.RawValue{FullBytes: ca.cert.RawSubject},
			ThisUpdate: time.Now().Add(-time.Minute).UTC().Truncate(time.Second),
			NextUpdate: time.Now().Add(time.Hour).UTC().Truncate(time.Second),
			Revoked:    revoked,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(body)
	sig, err := ca.key.Sign(rand.Reader, digest[:], crypto.SHA256)
	if err != nil {
		t.Fatal(err)
	}
	der, err := asn1.Marshal(
		certificateList{
			TBS:                asn1.RawValue{FullBytes: body},
			SignatureAlgorithm: alg,
			Signature:          asn1.BitString{Bytes: sig, BitLength: 8 * len(sig)},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	return der
}

func TestVersion1CRLFromTAKScripts(t *testing.T) {
	ca := newCA(t, "TAK CA")
	good, bad := ca.issue(t, "good", 50, ""), ca.issue(t, "bad", 51, "")
	der := ca.crlV1(t, 51)
	if _, err := x509.ParseRevocationList(der); err == nil {
		t.Log("stdlib now accepts v1 CRLs")
	}
	l, err := ParseCRL(der)
	if err != nil || l.Version != 1 || l.Revoked() != 1 || l.CheckSignatureFrom(ca.cert) != nil {
		t.Fatalf("v1 crl %+v %v", l, err)
	}
	path := filepath.Join(t.TempDir(), "ca.crl")
	os.WriteFile(path, der, 0o600)
	c := New()
	if errs := c.Configure(Config{CRLFiles: []string{path}, Strict: true}); len(errs) > 0 {
		t.Fatal(errs)
	}
	if err := c.Check(context.Background(), [][]*x509.Certificate{{good, ca.cert}}); err != nil {
		t.Fatalf("good: %v", err)
	}
	if err := c.Check(context.Background(), [][]*x509.Certificate{{bad, ca.cert}}); !errors.Is(err, ErrRevoked) {
		t.Fatalf("bad: %v", err)
	}
	other := newCA(t, "TAK CA")
	if err := l.CheckSignatureFrom(other.cert); err == nil {
		t.Fatal("crl signature accepted from a different key with the same name")
	}
}

func TestCRLFromOtherIssuerIgnoredUnlessStrict(t *testing.T) {
	ca, other := newCA(t, "CA"), newCA(t, "Other")
	leaf := ca.issue(t, "leaf", 11, "")
	path := filepath.Join(t.TempDir(), "other.crl")
	os.WriteFile(path, other.crl(t, time.Now().Add(time.Hour), 11), 0o600)
	c := New()
	c.Configure(Config{CRLFiles: []string{path}})
	if err := c.Check(context.Background(), [][]*x509.Certificate{{leaf, ca.cert}}); err != nil {
		t.Fatalf("lenient: %v", err)
	}
	c.Configure(Config{CRLFiles: []string{path}, Strict: true})
	if err := c.Check(context.Background(), [][]*x509.Certificate{{leaf, ca.cert}}); !errors.Is(err, ErrUndetermined) {
		t.Fatalf("strict: %v", err)
	}
	expired := filepath.Join(t.TempDir(), "expired.crl")
	os.WriteFile(expired, ca.crl(t, time.Now().Add(-time.Minute)), 0o600)
	c.Configure(Config{CRLFiles: []string{expired}, Strict: true})
	if err := c.Check(context.Background(), [][]*x509.Certificate{{leaf, ca.cert}}); !errors.Is(err, ErrUndetermined) {
		t.Fatalf("expired crl in strict mode: %v", err)
	}
	c.Skip = func(x *x509.Certificate) bool { return x.SerialNumber.Int64() == 11 }
	if err := c.Check(context.Background(), [][]*x509.Certificate{{leaf, ca.cert}}); err != nil {
		t.Fatalf("skipped issuer: %v", err)
	}
}

func ocspServer(
	t *testing.T,
	ca *testCA,
	responder *x509.Certificate,
	rkey crypto.Signer,
	revoked map[int64]bool,
	hits *atomic.Int64,
) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		body, _ := io.ReadAll(r.Body)
		serial, nh, kh, oid, err := ParseRequest(body)
		if err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		st := Good
		if revoked[serial.Int64()] {
			st = Revoked
		}
		resp, err := CreateResponse(
			ca.cert,
			responder,
			rkey,
			serial,
			nh,
			kh,
			oid,
			ResponseTemplate{
				Status:     st,
				ThisUpdate: time.Now().Add(-time.Minute),
				NextUpdate: time.Now().Add(time.Hour),
				RevokedAt:  time.Now().Add(-time.Hour),
			},
		)
		if err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		w.Header().Set("Content-Type", "application/ocsp-response")
		w.Write(resp)
	}))
}

func TestOCSPGoodRevokedAndCache(t *testing.T) {
	ca := newCA(t, "CA")
	var hits atomic.Int64
	srv := ocspServer(t, ca, ca.cert, ca.key, map[int64]bool{21: true}, &hits)
	defer srv.Close()
	good, bad := ca.issue(t, "good", 20, srv.URL), ca.issue(t, "bad", 21, srv.URL)
	c := New()
	c.Configure(Config{OCSP: true, Strict: true})
	if err := c.Check(context.Background(), [][]*x509.Certificate{{good, ca.cert}}); err != nil {
		t.Fatalf("good: %v", err)
	}
	if err := c.Check(context.Background(), [][]*x509.Certificate{{bad, ca.cert}}); !errors.Is(err, ErrRevoked) {
		t.Fatalf("bad: %v", err)
	}
	c.Check(context.Background(), [][]*x509.Certificate{{good, ca.cert}})
	if hits.Load() != 2 {
		t.Fatalf("expected cached responses, responder hit %d times", hits.Load())
	}
}

func TestOCSPDelegatedResponderAndOverride(t *testing.T) {
	ca, other := newCA(t, "CA"), newCA(t, "Other")
	rk, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(99),
		Subject:      pkix.Name{CommonName: "ocsp"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageOCSPSigning},
	}
	der, _ := x509.CreateCertificate(rand.Reader, tmpl, ca.cert, &rk.PublicKey, ca.key)
	responder, _ := x509.ParseCertificate(der)
	var hits atomic.Int64
	srv := ocspServer(t, ca, responder, rk, map[int64]bool{31: true}, &hits)
	defer srv.Close()
	leaf := ca.issue(t, "leaf", 31, "")
	c := New()
	c.Configure(Config{OCSP: true, Responder: srv.URL})
	if err := c.Check(context.Background(), [][]*x509.Certificate{{leaf, ca.cert}}); !errors.Is(err, ErrRevoked) {
		t.Fatalf("delegated: %v", err)
	}
	ok := ca.issue(t, "ok", 32, "")
	if err := c.Check(context.Background(), [][]*x509.Certificate{{ok, ca.cert}}); err != nil {
		t.Fatalf("delegated good: %v", err)
	}
	var hits2 atomic.Int64
	forged := ocspServer(t, ca, other.cert, other.key, map[int64]bool{}, &hits2)
	defer forged.Close()
	c.Configure(Config{OCSP: true, Responder: forged.URL, Strict: true})
	if err := c.Check(context.Background(), [][]*x509.Certificate{{ok, ca.cert}}); !errors.Is(err, ErrUndetermined) {
		t.Fatalf("forged responder accepted: %v", err)
	}
}

func TestOCSPUnreachableSoftAndStrict(t *testing.T) {
	ca := newCA(t, "CA")
	leaf := ca.issue(t, "leaf", 40, "http://127.0.0.1:1/ocsp")
	c := New()
	c.Client = &http.Client{Timeout: time.Second}
	c.Configure(Config{OCSP: true})
	if err := c.Check(context.Background(), [][]*x509.Certificate{{leaf, ca.cert}}); err != nil {
		t.Fatalf("soft fail: %v", err)
	}
	c.Configure(Config{OCSP: true, Strict: true})
	if err := c.Check(context.Background(), [][]*x509.Certificate{{leaf, ca.cert}}); !errors.Is(err, ErrUndetermined) {
		t.Fatalf("strict: %v", err)
	}
}

func TestDisabledCheckerAllows(t *testing.T) {
	c := New()
	if c.Enabled() {
		t.Fatal("enabled without config")
	}
	if err := c.Check(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
}

func ParseRequest(b []byte) (serial *big.Int, nameHash, keyHash []byte, hashOID asn1.ObjectIdentifier, err error) {
	var req ocspRequest
	rest, err := asn1.Unmarshal(b, &req)
	if err != nil || len(rest) > 0 || len(req.TBSRequest.RequestList) == 0 {
		return nil, nil, nil, nil, errors.New("ocsp: malformed request")
	}
	id := req.TBSRequest.RequestList[0].Cert
	return id.SerialNumber, id.IssuerNameHash, id.IssuerKeyHash, id.HashAlgorithm.Algorithm, nil
}

type ResponseTemplate struct {
	Status     Status
	ThisUpdate time.Time
	NextUpdate time.Time
	RevokedAt  time.Time
}

func CreateResponse(
	issuer, responder *x509.Certificate,
	key crypto.Signer,
	serial *big.Int,
	nameHash, keyHash []byte,
	hashOID asn1.ObjectIdentifier,
	t ResponseTemplate,
) ([]byte, error) {
	status := asn1.RawValue{Class: asn1.ClassContextSpecific, Tag: 0}
	switch t.Status {
	case Revoked:
		inner, err := asn1.Marshal(revokedInfo{RevocationTime: t.RevokedAt.UTC()})
		if err != nil {
			return nil, err
		}
		var rv asn1.RawValue
		asn1.Unmarshal(inner, &rv)
		status = asn1.RawValue{Class: asn1.ClassContextSpecific, Tag: 1, IsCompound: true, Bytes: rv.Bytes}
	case Unknown:
		status = asn1.RawValue{Class: asn1.ClassContextSpecific, Tag: 2}
	}
	keyBits, err := publicKeyBits(responder)
	if err != nil {
		return nil, err
	}
	kh := sha1.Sum(keyBits)
	rid, err := asn1.Marshal(kh[:])
	if err != nil {
		return nil, err
	}
	sr := singleResponse{
		CertID: certID{
			HashAlgorithm:  pkix.AlgorithmIdentifier{Algorithm: hashOID, Parameters: asn1.NullRawValue},
			IssuerNameHash: nameHash,
			IssuerKeyHash:  keyHash,
			SerialNumber:   serial,
		},
		Status:     status,
		ThisUpdate: t.ThisUpdate.UTC(),
		NextUpdate: t.NextUpdate.UTC(),
	}
	tbs, err := asn1.Marshal(
		responseData{
			ResponderID: asn1.RawValue{Class: asn1.ClassContextSpecific, Tag: 2, IsCompound: true, Bytes: rid},
			ProducedAt:  time.Now().UTC().Truncate(time.Second),
			Responses:   []singleResponse{sr},
		},
	)
	if err != nil {
		return nil, err
	}
	h := crypto.SHA256
	d := h.New()
	d.Write(tbs)
	var sigAlg asn1.ObjectIdentifier
	var opts crypto.SignerOpts = h
	digest := d.Sum(nil)
	switch responder.PublicKeyAlgorithm {
	case x509.RSA:
		sigAlg = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 1, 11}
	case x509.ECDSA:
		sigAlg = asn1.ObjectIdentifier{1, 2, 840, 10045, 4, 3, 2}
	case x509.Ed25519:
		sigAlg = asn1.ObjectIdentifier{1, 3, 101, 112}
		digest, opts = tbs, crypto.Hash(0)
	default:
		return nil, errors.New("ocsp: unsupported responder key")
	}
	sig, err := key.Sign(rand.Reader, digest, opts)
	if err != nil {
		return nil, err
	}
	br := basicResponse{
		TBSResponseData:    asn1.RawValue{FullBytes: tbs},
		SignatureAlgorithm: pkix.AlgorithmIdentifier{Algorithm: sigAlg},
		Signature:          asn1.BitString{Bytes: sig, BitLength: 8 * len(sig)},
	}
	if !bytes.Equal(responder.Raw, issuer.Raw) {
		br.Certificates = []asn1.RawValue{{FullBytes: responder.Raw}}
	}
	basic, err := asn1.Marshal(br)
	if err != nil {
		return nil, err
	}
	return asn1.Marshal(ocspResponse{Status: 0, Response: responseBytes{ResponseType: oidBasicOCSP, Response: basic}})
}

// answer builds a signed response about one certificate and lets change edit its parts first.
func (ca *testCA) answer(t *testing.T, cert *x509.Certificate, key crypto.Signer, change func(data *responseData, basic *basicResponse)) []byte {
	t.Helper()
	b, err := CreateRequest(cert, ca.cert)
	if err != nil {
		t.Fatal(err)
	}
	serial, nameHash, keyHash, hash, err := ParseRequest(b)
	if err != nil {
		t.Fatal(err)
	}
	full, err := CreateResponse(ca.cert, ca.cert, key, serial, nameHash, keyHash, hash,
		ResponseTemplate{ThisUpdate: time.Now().Add(-time.Minute), NextUpdate: time.Now().Add(time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	if change == nil {
		return full
	}
	var resp ocspResponse
	var basic basicResponse
	var data responseData
	asn1.Unmarshal(full, &resp)
	asn1.Unmarshal(resp.Response.Response, &basic)
	asn1.Unmarshal(basic.TBSResponseData.FullBytes, &data)
	change(&data, &basic)
	raw, err := asn1.Marshal(data)
	if err != nil {
		t.Fatal(err)
	}
	basic.TBSResponseData = asn1.RawValue{FullBytes: raw}
	digest := sha256.Sum256(raw)
	opts := crypto.SignerOpts(crypto.SHA256)
	if basic.SignatureAlgorithm.Algorithm.Equal(oidRSAPSS) {
		opts = &rsa.PSSOptions{SaltLength: rsa.PSSSaltLengthEqualsHash, Hash: crypto.SHA256}
	}
	sig, err := key.Sign(rand.Reader, digest[:], opts)
	if err != nil {
		t.Fatal(err)
	}
	basic.Signature = asn1.BitString{Bytes: sig, BitLength: 8 * len(sig)}
	return wrap(t, basic)
}

func wrap(t *testing.T, basic basicResponse) []byte {
	t.Helper()
	inner, err := asn1.Marshal(basic)
	if err != nil {
		t.Fatal(err)
	}
	out, err := asn1.Marshal(ocspResponse{Response: responseBytes{ResponseType: oidBasicOCSP, Response: inner}})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestOCSPAnswersThatProveNothingAreRefused(t *testing.T) {
	ca := newCA(t, "CA")
	leaf := ca.issue(t, "leaf", 41, "")
	must := func(b []byte, err error) []byte {
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	good := ca.answer(t, leaf, ca.key, nil)
	if r, err := ParseResponse(good, leaf, ca.cert, time.Now()); err != nil || r.Status != Good {
		t.Fatalf("a good answer gave %v, %v", r, err)
	}
	for name, c := range map[string]struct {
		answer []byte
		reason string
	}{
		"garbage":         {[]byte("no"), "malformed response"},
		"bytes left over": {append(bytes.Clone(good), 0), "malformed response"},
		"try later":       {must(asn1.Marshal(struct{ Status asn1.Enumerated }{3})), "status 3"},
		"another kind": {must(asn1.Marshal(ocspResponse{Response: responseBytes{ResponseType: oidSHA1, Response: []byte{1}}})),
			"unsupported response type"},
		"a broken body": {must(asn1.Marshal(ocspResponse{Response: responseBytes{ResponseType: oidBasicOCSP, Response: []byte{1}}})),
			"malformed basic response"},
		"broken data": {wrap(t, basicResponse{TBSResponseData: asn1.RawValue{FullBytes: []byte{5, 0}},
			SignatureAlgorithm: pkix.AlgorithmIdentifier{Algorithm: oidSHA1}}), "malformed response data"},
		"an unknown signature": {ca.answer(t, leaf, ca.key, func(_ *responseData, b *basicResponse) {
			b.SignatureAlgorithm.Algorithm = oidSHA1
		}), "unsupported signature algorithm"},
		"PSS without a hash": {ca.answer(t, leaf, ca.key, func(_ *responseData, b *basicResponse) {
			b.SignatureAlgorithm.Algorithm = oidRSAPSS
		}), "unsupported signature algorithm"},
		"another signer": {ca.answer(t, leaf, newCA(t, "CA").key, nil), "bad response signature"},
		"the future": {ca.answer(t, leaf, ca.key, func(d *responseData, _ *basicResponse) {
			d.Responses[0].ThisUpdate = time.Now().Add(time.Hour).UTC()
		}), "not yet valid"},
		"the past": {ca.answer(t, leaf, ca.key, func(d *responseData, _ *basicResponse) {
			d.Responses[0].NextUpdate = time.Now().Add(-time.Hour).UTC()
		}), "expired"},
		"another certificate": {ca.answer(t, leaf, ca.key, func(d *responseData, _ *basicResponse) {
			d.Responses[0].CertID.SerialNumber = big.NewInt(42)
		}), "does not cover"},
		"another authority": {ca.answer(t, leaf, ca.key, func(d *responseData, _ *basicResponse) {
			d.Responses[0].CertID.IssuerKeyHash = make([]byte, sha1.Size)
		}), "does not cover"},
		"an unknown hash": {ca.answer(t, leaf, ca.key, func(d *responseData, _ *basicResponse) {
			d.Responses[0].CertID.HashAlgorithm.Algorithm = oidBasicOCSP
		}), "does not cover"},
	} {
		if r, err := ParseResponse(c.answer, leaf, ca.cert, time.Now()); err == nil || !strings.Contains(err.Error(), c.reason) {
			t.Errorf("%s: got %v, %v, want an error with %q", name, r, err, c.reason)
		}
	}
	if _, _, _, _, err := ParseRequest([]byte("no")); err == nil {
		t.Error("a broken request was read")
	}
}

func TestOCSPAnswersInEveryHash(t *testing.T) {
	ca := newCA(t, "CA")
	leaf := ca.issue(t, "leaf", 51, "")
	for name, oid := range map[string]asn1.ObjectIdentifier{"SHA-1": oidSHA1, "SHA-256": oidSHA256, "SHA-384": oidSHA384, "SHA-512": oidSHA512} {
		answer := ca.answer(t, leaf, ca.key, func(d *responseData, _ *basicResponse) {
			h, _ := hashFor(oid)
			id, err := makeCertID(h, oid, leaf, ca.cert)
			if err != nil {
				t.Fatal(err)
			}
			d.Responses[0].CertID = id
			d.Responses[0].Status = asn1.RawValue{Class: asn1.ClassContextSpecific, Tag: 2}
		})
		if r, err := ParseResponse(answer, leaf, ca.cert, time.Now()); err != nil || r.Status != Unknown {
			t.Errorf("%s: got %v, %v", name, r, err)
		}
	}
}

func TestOCSPAnswersFromEveryKindOfKey(t *testing.T) {
	rsaKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	_, edKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	for name, key := range map[string]crypto.Signer{"RSA": rsaKey, "Ed25519": edKey} {
		tmpl := newCA(t, name).cert
		tmpl.SignatureAlgorithm, tmpl.PublicKey = x509.UnknownSignatureAlgorithm, key.Public()
		der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, key.Public(), key)
		if err != nil {
			t.Fatal(err)
		}
		cert, _ := x509.ParseCertificate(der)
		ca := &testCA{cert: cert, key: key}
		leaf := ca.issue(t, "leaf", 61, "")
		if r, err := ParseResponse(ca.answer(t, leaf, key, nil), leaf, cert, time.Now()); err != nil || r.Status != Good {
			t.Errorf("%s: got %v, %v", name, r, err)
		}
		if name != "RSA" {
			continue
		}
		hash, err := asn1.Marshal(struct {
			Hash pkix.AlgorithmIdentifier `asn1:"explicit,tag:0"`
			Mask pkix.AlgorithmIdentifier `asn1:"explicit,tag:1"`
			Salt int                      `asn1:"explicit,tag:2"`
		}{pkix.AlgorithmIdentifier{Algorithm: oidSHA256}, pkix.AlgorithmIdentifier{Algorithm: oidSHA256}, sha256.Size})
		if err != nil {
			t.Fatal(err)
		}
		pss := ca.answer(t, leaf, key, func(_ *responseData, b *basicResponse) {
			b.SignatureAlgorithm = pkix.AlgorithmIdentifier{Algorithm: oidRSAPSS, Parameters: asn1.RawValue{FullBytes: hash}}
		})
		if r, err := ParseResponse(pss, leaf, cert, time.Now()); err != nil || r.Status != Good {
			t.Errorf("RSA-PSS: got %v, %v", r, err)
		}
	}
	for want, oid := range map[x509.SignatureAlgorithm]asn1.ObjectIdentifier{x509.SHA384WithRSAPSS: oidSHA384, x509.SHA512WithRSAPSS: oidSHA512} {
		params, _ := asn1.Marshal(struct {
			Hash pkix.AlgorithmIdentifier `asn1:"explicit,tag:0"`
		}{pkix.AlgorithmIdentifier{Algorithm: oid}})
		if got := signatureAlgorithm(pkix.AlgorithmIdentifier{Algorithm: oidRSAPSS, Parameters: asn1.RawValue{FullBytes: params}}); got != want {
			t.Errorf("got %v, want %v", got, want)
		}
	}
}
