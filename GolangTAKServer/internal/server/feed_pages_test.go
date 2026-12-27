package server

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/pki"
)

func TestPredicateFeedsAreManagedAndHidden(t *testing.T) {
	s := newTestServer(t, nil)
	admin, red, blue := adminHeaders(t, s), addMember(t, s, "red", "Red"), addMember(t, s, "blue", "Blue")
	const path = "/Marti/api/datafeeds/predicate"
	runCalls(t, s, admin, []apiCall{
		{"POST", path, `{`, 400, "expected a predicate data feed"},
		{"POST", path, `{"name":"Any"}`, 200, `"name":"Any"`},
		{"POST", path, `{"uuid":"P-1","filterGroups":["Red"],"predicate":"type = 'a'"}`, 200, `"name":"P-1"`},
		{"POST", path, `{"uuid":"P-1"}`, 409, "already exists"},
		{"PUT", path, `{"name":"x"}`, 400, "empty uuid"},
		{"PUT", path, `{"uuid":"P-2"}`, 404, "no such predicate"},
		{"PUT", path, `{"uuid":"P-1","name":"Named"}`, 200, `"filterGroups":["Red"]`},
	})
	runCalls(t, s, red, []apiCall{{"GET", path + "/P-1", "", 200, "Named"}, {"GET", path + "/P-2", "", 404, "no such predicate"}})
	runCalls(t, s, blue, []apiCall{{"GET", path + "/P-1", "", 404, "no such predicate"}})
	runCalls(t, s, admin, []apiCall{
		{"PUT", path + "?updateGroups=true", `{"uuid":"P-1"}`, 200, `"filterGroups":[]`},
		{"DELETE", path + "/P-1", "", 200, ""},
		{"DELETE", path + "/P-1", "", 404, "no such predicate"},
	})
	breakStorage(t, s)
	runCalls(t, s, admin, []apiCall{{"POST", path, `{"uuid":"P-3"}`, 500, ""}})
}

func TestDataFeedPagesFollowGroups(t *testing.T) {
	s, port := newFeedServer(t)
	admin, member, blue := adminHeaders(t, s), addMember(t, s, "sensor", "Sensors"), addMember(t, s, "blue", "Blue")
	conn := dialPort(t, port)
	conn.send(feedEvent("UAS-1", "a-f-A", "UAS1", 5, 5))
	waitFor(t, "the feed to hold the event", 5*time.Second, func() bool { return feedLatest(s, "feed-sensors", "UAS-1") != nil })
	const path = "/Marti/api/datafeeds"
	inside, outside := `[[0,0],[10,0],[10,10],[0,10]]`, `[{"lat":20,"lon":20},{"latitude":30,"lng":20},{"lat":30,"longitude":30}]`
	runCalls(t, s, member, []apiCall{
		{"GET", path + "/stats", "", 200, "feed-sensors"},
		{"POST", path + "/bounds/polygon", inside, 200, `"data":["feed-sensors"]`},
		{"POST", path + "/bounds/polygon", outside, 200, `"data":[]`},
		{"GET", path + "/bounds/polygon?polygon=%5B%5B0,0%5D,%5B10,0%5D,%5B10,10%5D%5D", "", 200, `"data":["feed-sensors"]`},
		{"POST", path + "/bounds/polygon", `["a","b","c"]`, 400, ""},
		{"POST", path + "/bounds/polygon", `not a shape`, 400, ""},
		{"GET", path + "/bounds/10,0,0,10", "", 200, `"data":["feed-sensors"]`},
		{"GET", path + "/bounds/10,0,0", "", 400, ""},
		{"GET", path + "/bounds/10,0,0,east", "", 400, ""},
	})
	runCalls(t, s, blue, []apiCall{
		{"GET", path + "/stats/feed-sensors", "", 404, ""},
		{"POST", path + "/bounds/polygon", inside, 200, `"data":[]`},
		{"GET", path + "/bounds/10,0,0,10", "", 200, `"data":[]`},
	})
	if _, body := doReq(t, http.DefaultClient, "GET", plainURL(s, path+"/stats"), nil, blue); strings.Contains(string(body), "feed-sensors") {
		t.Errorf("another group sees the feed: %s", body)
	}
	next := itoa(freePort(t))
	runCalls(t, s, admin, []apiCall{
		{"GET", "/api/datafeeds", "", 200, "feed-sensors"},
		{"POST", path, `{`, 400, "expected a data feed with a name"},
		{"PUT", path + "/Sensors", `{`, 400, "expected a data feed"},
		{"PUT", path + "/none", `{}`, 404, "no such data feed"},
		{"PUT", path + "/Sensors", `{"port":70000,"enabled":true}`, 400, "out of range"},
		{"PUT", path + "/Sensors", `{"port":` + next + `,"auth":"X509","group":"127.0.0.1","iface":"","archive":false,"enabled":true}`, 200, "feed-sensors"},
		{"DELETE", path + "/none", "", 404, "no such data feed"},
	})
	if f := s.Config().DataFeeds[0]; f.Protocol != "tls" || f.Archive || itoa(f.Port) != next {
		t.Errorf("the feed was saved as %+v", f)
	}
	breakStorage(t, s)
	runCalls(t, s, admin, []apiCall{{"DELETE", path + "/Sensors", "", 500, ""}})
}

func TestDataFeedsThatCannotStartSayWhy(t *testing.T) {
	s := newTestServer(t, nil)
	for want, f := range map[string]DataFeedConfig{
		"is not valid":              {Protocol: "tcp", Port: -1},
		"multicast address":         {Protocol: "mcast", Port: 9000, Address: "10.0.0.1"},
		"no such network interface": {Protocol: "mcast", Port: 9000, Address: "239.1.1.1", Interface: "no-such-card"},
		"not supported":             {Protocol: "smoke", Port: 9000},
		"http or https URL":         {Protocol: "traccar", URL: "ftp://example"},
	} {
		f.Name, f.UUID = "feed", "feed"
		if err := s.startDataFeed(t.Context(), f); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%+v: %v, want %q", f, err, want)
		}
	}
}

type fakeService func(r *http.Request) (int, string)

func (f fakeService) RoundTrip(r *http.Request) (*http.Response, error) {
	status, body := f(r)
	if status == 0 {
		return nil, errors.New(body)
	}
	return &http.Response{StatusCode: status, Status: http.StatusText(status), Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
}

func TestAISHubAnswers(t *testing.T) {
	s := newTestServer(t, func(c *Config) {
		c.Feeds.AIS = AISFeed{Username: "key", South: 1, West: 2, North: 3, East: 4, MMSI: "111", IMO: "222", IntervalSec: 60, Group: "Boats"}
	})
	vessel := `{"MMSI":366111222,"LATITUDE":"47.6","LONGITUDE":-122.4,"HEADING":90,"NAME":"FERRY"}`
	for _, c := range []struct {
		status int
		body   string
		count  int
		fail   string
	}{
		{200, `[{"ERROR":false},[` + vessel + `,{"MMSI":1}]]`, 1, ""},
		{200, `[{"ERROR":false}]`, 0, ""},
		{200, `[]`, 0, "empty response"},
		{200, `[{"ERROR":true,"ERROR_MESSAGE":"Too frequent requests!"}]`, 0, "Too frequent"},
		{200, `[{"ERROR":false},{}]`, 0, "json"},
		{200, `nonsense`, 0, "invalid"},
		{403, `denied`, 0, "check the API key"},
		{500, `broken`, 0, "HTTP 500: broken"},
		{0, `no route`, 0, "no route"},
	} {
		var asked string
		hc := &http.Client{Transport: fakeService(func(r *http.Request) (int, string) {
			asked = r.URL.RawQuery
			return c.status, c.body
		})}
		n, err := s.pollAIS(t.Context(), hc)
		if n != c.count || (err == nil) != (c.fail == "") || (err != nil && !strings.Contains(err.Error(), c.fail)) {
			t.Errorf("%d %s: %d %v", c.status, c.body, n, err)
		}
		if !strings.Contains(asked, "imo=222") || !strings.Contains(asked, "latmin=1") || !strings.Contains(asked, "mmsi=111") {
			t.Errorf("the question was %s", asked)
		}
	}
	found := slices.ContainsFunc(s.hub.Cached(), func(m *Message) bool {
		return m.Event.Callsign() == "FERRY" && slices.Equal(s.dir.Names(m.Groups), []string{"Boats"})
	})
	if !found {
		t.Error("the vessel did not reach its group")
	}
}

func clientPair(t *testing.T, s *Server, name string) (*tls.Certificate, *x509.Certificate) {
	t.Helper()
	key, err := pki.NewKey(2048)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := s.pki.CA.IssueClient(name, key.Public(), false, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	return &tls.Certificate{PrivateKey: key, Certificate: [][]byte{cert.Raw}, Leaf: cert}, cert
}

func TestLinkCertificatesComeFromPEMAndPKCS12(t *testing.T) {
	s := newTestServer(t, nil)
	dir := t.TempDir()
	write := func(name string, data []byte) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	pair, cert := clientPair(t, s, "north")
	keyPEM, err := pki.KeyPEM(pair.PrivateKey)
	if err != nil {
		t.Fatal(err)
	}
	ca := s.pki.CA.Cert
	packed, err := pki.EncodePKCS12(pair.PrivateKey, cert, []*x509.Certificate{ca}, "secret", "")
	if err != nil {
		t.Fatal(err)
	}
	store, err := pki.EncodeTrustStore([]*x509.Certificate{ca}, "secret")
	if err != nil {
		t.Fatal(err)
	}
	broken := []byte("-----BEGIN CERTIFICATE-----\nnot base64\n-----END CERTIFICATE-----\n")
	pemFile := write("client.pem", slices.Concat(pki.CertPEM(cert), pki.CertPEM(ca), keyPEM))
	p12File, storeFile := write("client.p12", packed), write("trust.p12", store)
	caFile, badPEM, junk := write("ca.pem", pki.CertPEM(ca)), write("bad.pem", broken), write("junk.p12", []byte("junk"))
	config := func(certFile, trustFile string) (*tls.Config, error) {
		return s.peers.tlsConfig(PeerConfig{CertFile: certFile, TrustFile: trustFile, CertPass: "secret", Insecure: certFile == ""}, "north.example")
	}
	for _, file := range []string{pemFile, p12File} {
		cfg, err := config(file, "")
		if err != nil || len(cfg.Certificates) != 1 || len(cfg.Certificates[0].Certificate) != 2 || cfg.RootCAs == nil || cfg.InsecureSkipVerify {
			t.Errorf("%s gave %+v, %v", filepath.Base(file), cfg, err)
		}
	}
	for _, file := range []string{caFile, storeFile} {
		cfg, err := config("", file)
		if err != nil || cfg.RootCAs == nil || !cfg.InsecureSkipVerify {
			t.Errorf("%s gave %+v, %v", filepath.Base(file), cfg, err)
			continue
		}
		if _, err := cert.Verify(x509.VerifyOptions{Roots: cfg.RootCAs, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageAny}}); err != nil {
			t.Errorf("%s does not trust its own authority: %v", filepath.Base(file), err)
		}
	}
	if cfg, err := config(storeFile, ""); err != nil || len(cfg.Certificates) != 0 {
		t.Errorf("a trust store used as a certificate gave %+v, %v", cfg, err)
	}
	missing := filepath.Join(dir, "missing")
	for _, file := range []string{missing, badPEM, junk, caFile} {
		if _, err := config(file, ""); err == nil {
			t.Errorf("%s was accepted as a client certificate", filepath.Base(file))
		}
	}
	for _, file := range []string{missing, badPEM, junk} {
		if _, err := config("", file); err == nil {
			t.Errorf("%s was accepted as a trust store", filepath.Base(file))
		}
	}
	if _, err := s.UpdateConfig(func(c *Config) error {
		c.Certificates.Password = "secret"
		c.Federation.TrustPEM = []string{storeFile, missing, caFile, string(broken)}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := cert.Verify(x509.VerifyOptions{Roots: s.federationTrust(), KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageAny}}); err != nil {
		t.Errorf("the federation does not trust the store it was given: %v", err)
	}
}

func TestLinksThatCannotConnectSayWhy(t *testing.T) {
	s := newTestServer(t, nil)
	closed := itoa(freePort(t))
	for _, c := range []struct{ url, want string }{
		{"carrier://north", "unsupported peer URL scheme"},
		{"tcp://127.0.0.1:" + closed, "refused"},
		{"tls://127.0.0.1:" + closed, "refused"},
		{"ws://127.0.0.1:" + closed, "refused"},
		{"https://127.0.0.1:" + closed, "refused"},
		{"fed://127.0.0.1:" + closed, "refused"},
		{"fed2://127.0.0.1:" + closed, "refused"},
		{"tcp://bad\x7fhost", "invalid"},
	} {
		link := &peerLink{cfg: PeerConfig{Name: "north", URL: c.url, Direction: "both"}}
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		err := s.peers.connect(ctx, link)
		cancel()
		if err == nil || (!strings.Contains(err.Error(), c.want) && !strings.Contains(err.Error(), "actively")) {
			t.Errorf("%q: %v, want %q", c.url, err, c.want)
		}
		if !strings.HasPrefix(c.url, "t") && !strings.HasPrefix(c.url, "fed") {
			continue
		}
		link.cfg.CertFile = filepath.Join(t.TempDir(), "missing")
		if strings.HasPrefix(c.url, "tcp") {
			continue
		}
		if err := s.peers.connect(t.Context(), link); err == nil || strings.Contains(err.Error(), "refused") {
			t.Errorf("%q used a missing certificate: %v", c.url, err)
		}
	}
	if got := redactURL("tcp://user:hidden@north:1"); strings.Contains(got, "hidden") || !strings.Contains(got, "user") {
		t.Errorf("the address is shown as %s", got)
	}
}

func TestAPartnerServerFetchesOnlySharedFiles(t *testing.T) {
	partner := newTestServer(t, nil)
	s := newTestServer(t, func(c *Config) {
		c.Ports.Federation = freePort(t)
		c.Federation.Enabled = true
		c.Federation.HTTPSPort = freePort(t)
		c.Federation.Groups = []string{"Shared"}
		c.Federation.TrustPEM = []string{string(partner.pki.CA.CertPEM)}
	})
	for _, g := range []string{"Shared", "Secret"} {
		if _, err := s.dir.EnsureGroup(g, "", false); err != nil {
			t.Fatal(err)
		}
	}
	shared, secret := storeTestFile(t, s, "SHARED", "shared data", "red", "Shared"), storeTestFile(t, s, "SECRET", "secret data", "red", "Secret")
	pair, cert := clientPair(t, partner, "north")
	client := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{Certificates: []tls.Certificate{*pair}, InsecureSkipVerify: true}}}
	defer client.CloseIdleConnections()
	base := "https://127.0.0.1:" + itoa(s.Config().FederationHTTPSPort()) + "/Marti/sync"
	call := func(method, path, body string, status int, want string) {
		t.Helper()
		got, answer := doReq(t, client, method, base+path, strings.NewReader(body), nil)
		if got != status || !strings.Contains(string(answer), want) {
			t.Errorf("%s %s: %d %.200s, want %d with %q", method, path, got, answer, status, want)
		}
	}
	call("GET", "/content?hash="+shared.Hash, "", 200, "shared data")
	call("GET", "/content?uid=SHARED", "", 200, "shared data")
	call("GET", "/content?hash="+secret.Hash, "", 404, "File not found")
	call("GET", "/missionquery?hash="+shared.Hash, "", 200, "hash=SHARED")
	call("GET", "/missionquery?hash="+secret.Hash, "", 404, "File not found")
	call("PUT", "/missionupload?filename=plan", "new data", 200, "/Marti/sync/content?hash=")
	call("PUT", "/missionupload?filename=plan&hash="+shared.Hash, "other data", 400, "does not match its hash")
	if _, err := s.UpdateConfig(func(c *Config) error {
		c.Federation.FileFilter = FedFileFilter{Enabled: true}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	call("PUT", "/missionupload?filename=settings.pref", "x", 403, "blocked")
	prefs, err := buildZip([]zipEntry{{Name: "settings.pref", Data: []byte("x")}})
	if err != nil {
		t.Fatal(err)
	}
	call("PUT", "/missionupload?filename=plan", string(prefs), 400, "blocked")
	if err := s.res.blobs.Delete(shared.Hash); err != nil {
		t.Fatal(err)
	}
	call("GET", "/content?hash="+shared.Hash, "", 404, "content missing")
	if _, err := s.UpdateConfig(func(c *Config) error {
		c.Federation.Federates = []FederateConfig{{ID: certFingerprint(cert), Name: "north", Disabled: true}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/content?uid=SHARED", "/missionquery?hash=" + shared.Hash} {
		call("GET", path, "", 403, "federate not allowed")
	}
	call("POST", "/missionupload?filename=plan", "x", 403, "federate not allowed")
	if other, _ := s.federateFromTLS(&http.Request{}); other != nil {
		t.Error("a request without a certificate was taken for a federate")
	}
	if (Config{}).FederationHTTPSPort() != 0 {
		t.Error("the file port is open although federation is off")
	}
}
