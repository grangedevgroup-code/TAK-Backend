// Package acmetest is a small certificate authority that speaks ACME to tests.
package acmetest

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// Issuer is the name of the authority in the certificates it issues.
const Issuer = "Fake ACME CA"

const (
	certificateLife = 90 * 24 * time.Hour
	coordinateBytes = 32
)

type reply struct {
	status int
	body   string
}

// CA issues a certificate for any names whose challenge the solver answers.
type CA struct {
	// Solver is the address of the web server that answers challenges.
	Solver string

	t         testing.TB
	server    *httptest.Server
	mux       *http.ServeMux
	key       *ecdsa.PrivateKey
	cert      *x509.Certificate
	mu        sync.Mutex
	nonces    map[string]bool
	accounts  map[string]*ecdsa.PublicKey
	replies   map[string]reply
	badNonces int
	names     []string
	checked   map[string]string
	issued    []byte
	serial    int64
}

// request is a signed request whose signature and nonce were right.
type request struct {
	payload []byte
	account string
	key     *ecdsa.PublicKey
}

// New starts an authority that stops at the end of the test.
func New(t testing.TB, solver string) *CA {
	f := &CA{
		Solver: solver, t: t, mux: http.NewServeMux(), serial: 1,
		nonces: map[string]bool{}, accounts: map[string]*ecdsa.PublicKey{}, replies: map[string]reply{}, checked: map[string]string{},
	}
	f.key, _ = ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	root := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: Issuer}, IsCA: true, BasicConstraintsValid: true,
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), KeyUsage: x509.KeyUsageCertSign,
	}
	der, _ := x509.CreateCertificate(rand.Reader, root, root, &f.key.PublicKey, f.key)
	f.cert, _ = x509.ParseCertificate(der)
	f.server = httptest.NewServer(f.mux)
	t.Cleanup(f.server.Close)
	f.plain("/dir", func(w http.ResponseWriter) {
		writeJSON(w, map[string]string{"newNonce": f.url("/nonce"), "newAccount": f.url("/account"), "newOrder": f.url("/order")})
	})
	f.plain("/nonce", f.nonce)
	f.signed("/account", f.account)
	f.signed("/order", f.order)
	f.signed("/authz/{name}", f.authorization)
	f.signed("/challenge/{name}", f.challenge)
	f.signed("/finalize", f.finalize)
	f.signed("/order/1", func(w http.ResponseWriter, _ *http.Request, _ request) {
		writeJSON(w, map[string]string{"status": "valid", "certificate": f.url("/cert"), "finalize": f.url("/finalize")})
	})
	f.signed("/cert", func(w http.ResponseWriter, _ *http.Request, _ request) {
		w.Write(f.issued)
		w.Write(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: f.cert.Raw}))
	})
	return f
}

// Directory is the address a client starts from.
func (f *CA) Directory() string { return f.url("/dir") }

// Reply makes a path answer with this status and body until Restore is called.
func (f *CA) Reply(path string, status int, body string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.replies[path] = reply{status, body}
}

// Restore makes every path answer as it should again.
func (f *CA) Restore() {
	f.mu.Lock()
	defer f.mu.Unlock()
	clear(f.replies)
}

// RejectNonces refuses the next signed requests as if their nonce was too old.
func (f *CA) RejectNonces(n int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.badNonces = n
}

func (f *CA) url(path string) string { return f.server.URL + path }

func writeJSON(w http.ResponseWriter, v any) { json.NewEncoder(w).Encode(v) }

func (f *CA) replaced(w http.ResponseWriter, path string) bool {
	f.mu.Lock()
	r, ok := f.replies[path]
	f.mu.Unlock()
	if ok {
		w.WriteHeader(r.status)
		io.WriteString(w, r.body)
	}
	return ok
}

func (f *CA) plain(path string, answer func(w http.ResponseWriter)) {
	f.mux.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) {
		if !f.replaced(w, path) {
			answer(w)
		}
	})
}

func (f *CA) signed(pattern string, answer func(w http.ResponseWriter, r *http.Request, rq request)) {
	f.mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
		rq, ok := f.verify(r)
		f.nonce(w)
		if !ok {
			w.WriteHeader(http.StatusBadRequest)
			writeJSON(w, map[string]string{"type": "urn:ietf:params:acme:error:badNonce", "detail": "the nonce is too old"})
			return
		}
		if !f.replaced(w, r.URL.Path) {
			answer(w, r, rq)
		}
	})
}

func (f *CA) nonce(w http.ResponseWriter) {
	n := rand.Text()
	f.mu.Lock()
	f.nonces[n] = true
	f.mu.Unlock()
	w.Header().Set("Replay-Nonce", n)
}

func decode(s string) []byte {
	b, _ := base64.RawURLEncoding.DecodeString(s)
	return b
}

// verify checks the signature of a request and returns false when its nonce was refused.
func (f *CA) verify(r *http.Request) (request, bool) {
	var jws struct{ Protected, Payload, Signature string }
	json.NewDecoder(r.Body).Decode(&jws)
	var head struct {
		Nonce, URL, Kid string
		JWK             struct{ X, Y string }
	}
	json.Unmarshal(decode(jws.Protected), &head)
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.nonces[head.Nonce] {
		f.t.Errorf("%s came with a wrong or used nonce", r.URL.Path)
	}
	delete(f.nonces, head.Nonce)
	if f.badNonces > 0 {
		f.badNonces--
		return request{}, false
	}
	rq := request{payload: decode(jws.Payload), account: head.Kid, key: f.accounts[head.Kid]}
	if head.Kid == "" {
		rq.key = &ecdsa.PublicKey{Curve: elliptic.P256(), X: new(big.Int).SetBytes(decode(head.JWK.X)), Y: new(big.Int).SetBytes(decode(head.JWK.Y))}
		rq.account = f.url("/account/" + head.JWK.X)
		f.accounts[rq.account] = rq.key
	}
	signature := decode(jws.Signature)
	sum := sha256.Sum256([]byte(jws.Protected + "." + jws.Payload))
	if rq.key == nil || len(signature) != 2*coordinateBytes ||
		!ecdsa.Verify(rq.key, sum[:], new(big.Int).SetBytes(signature[:coordinateBytes]), new(big.Int).SetBytes(signature[coordinateBytes:])) {
		f.t.Errorf("%s came with a wrong signature", r.URL.Path)
	}
	if head.URL != f.url(r.URL.Path) {
		f.t.Errorf("%s was signed for %s", r.URL.Path, head.URL)
	}
	return rq, true
}

func (f *CA) account(w http.ResponseWriter, _ *http.Request, rq request) {
	if !strings.Contains(string(rq.payload), `"termsOfServiceAgreed":true`) {
		f.t.Error("the terms were not agreed to")
	}
	w.Header().Set("Location", rq.account)
	w.WriteHeader(http.StatusCreated)
	writeJSON(w, map[string]string{"status": "valid"})
}

func (f *CA) order(w http.ResponseWriter, _ *http.Request, rq request) {
	var body struct {
		Identifiers []struct{ Type, Value string }
	}
	json.Unmarshal(rq.payload, &body)
	f.mu.Lock()
	defer f.mu.Unlock()
	f.names = nil
	clear(f.checked)
	var checks []string
	for _, id := range body.Identifiers {
		f.names = append(f.names, id.Value)
		f.checked[id.Value] = "pending"
		checks = append(checks, f.url("/authz/"+id.Value))
	}
	w.Header().Set("Location", f.url("/order/1"))
	w.WriteHeader(http.StatusCreated)
	writeJSON(w, map[string]any{"status": "pending", "authorizations": checks, "finalize": f.url("/finalize")})
}

func token(name string) string { return "token-" + strings.ReplaceAll(name, ".", "-") }

func (f *CA) authorization(w http.ResponseWriter, r *http.Request, _ request) {
	name := r.PathValue("name")
	f.mu.Lock()
	defer f.mu.Unlock()
	writeJSON(w, map[string]any{"status": f.checked[name], "identifier": map[string]string{"value": name}, "challenges": []map[string]string{
		{"type": "dns-01", "url": f.url("/dns"), "token": "unused"},
		{"type": "http-01", "url": f.url("/challenge/" + name), "token": token(name)},
	}})
}

// thumbprint is the hash of an account key that proves who answered a challenge.
func thumbprint(k *ecdsa.PublicKey) string {
	coordinate := func(n *big.Int) string {
		return base64.RawURLEncoding.EncodeToString(n.FillBytes(make([]byte, coordinateBytes)))
	}
	sum := sha256.Sum256([]byte(`{"crv":"P-256","kty":"EC","x":"` + coordinate(k.X) + `","y":"` + coordinate(k.Y) + `"}`))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

func (f *CA) challenge(w http.ResponseWriter, r *http.Request, rq request) {
	name := r.PathValue("name")
	result := "invalid"
	resp, err := http.Get(f.Solver + "/.well-known/acme-challenge/" + token(name))
	if err == nil {
		answer, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if string(answer) == token(name)+"."+thumbprint(rq.key) {
			result = "valid"
		}
	}
	f.mu.Lock()
	f.checked[name] = result
	f.mu.Unlock()
	writeJSON(w, map[string]string{"status": "processing"})
}

func (f *CA) finalize(w http.ResponseWriter, _ *http.Request, rq request) {
	var body struct{ CSR string }
	json.Unmarshal(rq.payload, &body)
	csr, err := x509.ParseCertificateRequest(decode(body.CSR))
	if err != nil || csr.CheckSignature() != nil {
		f.t.Errorf("the certificate request cannot be used: %v", err)
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if !slices.Equal(csr.DNSNames, f.names) {
		f.t.Errorf("the certificate request names %v and the order names %v", csr.DNSNames, f.names)
	}
	f.serial++
	leaf := &x509.Certificate{
		SerialNumber: big.NewInt(f.serial), Subject: pkix.Name{CommonName: csr.DNSNames[0], SerialNumber: strconv.FormatInt(f.serial, 10)}, DNSNames: csr.DNSNames,
		NotBefore: time.Now().Add(-time.Minute), NotAfter: time.Now().Add(certificateLife),
	}
	der, _ := x509.CreateCertificate(rand.Reader, leaf, f.cert, csr.PublicKey, f.key)
	f.issued = pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	writeJSON(w, map[string]string{"status": "processing", "finalize": f.url("/finalize")})
}
