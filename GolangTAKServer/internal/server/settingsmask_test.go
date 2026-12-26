package server

import (
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestSettingsHideOAuthSecretAndPeerTokens(t *testing.T) {
	s := newTestServer(t, func(c *Config) {
		c.OAuth = OAuthConfig{Enabled: false, ClientID: "tak", ClientSecret: "oidc-secret-value"}
		c.Peers = []PeerConfig{{Name: "partner", URL: "fed2://partner.example:9001", Token: "peer-token-value"}}
	})
	admin := adminHeaders(t, s)
	st, b := doReq(t, http.DefaultClient, "GET", plainURL(s, "/api/settings"), nil, admin)
	if st != http.StatusOK {
		t.Fatalf("settings %d", st)
	}
	if strings.Contains(string(b), "oidc-secret-value") || strings.Contains(string(b), "peer-token-value") {
		t.Fatal("settings returned a secret")
	}
	if st, b := doReq(t, http.DefaultClient, "PUT", plainURL(s, "/api/settings"), strings.NewReader(`{"oauth":{"clientSecret":"********","clientId":"tak2"},"peers":[{"name":"partner","url":"fed2://partner.example:9001","token":"********"}]}`), admin); st != http.StatusOK {
		t.Fatalf("update %d %s", st, b)
	}
	cfg := s.Config()
	if cfg.OAuth.ClientSecret != "oidc-secret-value" || cfg.OAuth.ClientID != "tak2" {
		t.Fatalf("oauth after masked update: %+v", cfg.OAuth)
	}
	if len(cfg.Peers) != 1 || cfg.Peers[0].Token != "peer-token-value" {
		t.Fatalf("peer token after masked update: %+v", cfg.Peers)
	}
}

func TestSettingsKeepPeerPasswordWhenMasked(t *testing.T) {
	s := newTestServer(t, func(c *Config) {
		c.Peers = []PeerConfig{
			{
				Name:     "link",
				URL:      "tak://other.example:8089",
				Username: "u",
				Password: "peer-password",
				CertPass: "cert-password",
			},
		}
	})
	admin := adminHeaders(t, s)
	if st, b := doReq(t, http.DefaultClient, "PUT", plainURL(s, "/api/settings"), strings.NewReader(`{"peers":[{"name":"link","url":"tak://other.example:8089","username":"u","password":"********","certPassword":"********"}]}`), admin); st != http.StatusOK {
		t.Fatalf("update %d %s", st, b)
	}
	if p := s.Config().Peers[0]; p.Password != "peer-password" || p.CertPass != "cert-password" {
		t.Fatalf("peer secrets after masked update: %+v", p)
	}
}

func TestSettingsNeverReturnASavedSecret(t *testing.T) {
	secrets := []string{"cluster-hidden", "camera-hidden", "mqtt-hidden", "channel-hidden", "code-hidden"}
	s := newTestServer(t, func(c *Config) {
		c.Cluster.Secret = secrets[0]
		c.Video.Sources = []VideoSource{{Name: "gate", URL: "rtsp://viewer:" + secrets[1] + "@camera.example/live"}}
		c.Meshtastic.Upstream = "mqtt://node:" + secrets[2] + "@mqtt.example:1883"
		c.Meshtastic.Channels = []MeshtasticChannel{{Name: "LongFast", Key: "AQ=="}, {Name: "team", Key: secrets[3]}}
		c.Email.Whitelist = []RegistrationWhitelist{{Domain: "example.org", Token: secrets[4]}}
	})
	admin := adminHeaders(t, s)
	before := s.Config()
	_, shown := doReq(t, http.DefaultClient, "GET", plainURL(s, "/api/settings"), nil, admin)
	for _, secret := range secrets {
		if strings.Contains(string(shown), secret) {
			t.Errorf("the settings page returned %s", secret)
		}
	}
	if !strings.Contains(string(shown), "AQ==") {
		t.Error("the public channel key is hidden")
	}
	if st, b := doReq(t, http.DefaultClient, "PUT", plainURL(s, "/api/settings"), strings.NewReader(string(shown)), admin); st != http.StatusOK {
		t.Fatalf("saving the page unchanged: %d %s", st, b)
	}
	after := s.Config()
	if after.Cluster.Secret != before.Cluster.Secret || after.Video.Sources[0].URL != before.Video.Sources[0].URL ||
		after.Meshtastic.Upstream != before.Meshtastic.Upstream || after.Meshtastic.Channels[1] != before.Meshtastic.Channels[1] ||
		after.Email.Whitelist[0].Token != before.Email.Whitelist[0].Token {
		t.Error("saving the page unchanged lost a secret")
	}
	moved := `{"videoServer":{"sources":[{"name":"gate","url":"rtsp://viewer:********@elsewhere.example/live","enabled":true}]}}`
	if st, _ := doReq(t, http.DefaultClient, "PUT", plainURL(s, "/api/settings"), strings.NewReader(moved), admin); st != http.StatusBadRequest {
		t.Errorf("a saved password was moved to another server: %d", st)
	}
}

func TestASavedSecretIsNeverSentToANewServer(t *testing.T) {
	s := newTestServer(t, func(c *Config) {
		c.LDAP.URL, c.LDAP.BindPassword = "ldaps://directory.example", "saved"
		c.Email.Host, c.Email.Password = "mail.example", "saved"
		c.Telegram.Token = "saved"
		c.OAuth.ClientSecret = "saved"
		c.Email.Whitelist = []RegistrationWhitelist{{Domain: "a.example", Token: "first"}, {Domain: "a.example", Token: "second"}}
	})
	admin := adminHeaders(t, s)
	put := func(body string) (int, string) {
		st, b := doReq(t, http.DefaultClient, "PUT", plainURL(s, "/api/settings"), strings.NewReader(body), admin)
		return st, string(b)
	}
	for _, moved := range []string{
		`{"ldap":{"url":"ldaps://other.example"}}`,
		`{"ldap":{"url":"ldaps://other.example","bindPassword":"********"}}`,
		`{"email":{"host":"mail.other.example"}}`,
		`{"telegram":{"apiUrl":"https://other.example"}}`,
		`{"oauth":{"issuer":"https://other.example"}}`,
		`{"oauth":{"tokenEndpoint":"https://other.example/token"}}`,
	} {
		if st, b := put(moved); st != http.StatusBadRequest || !strings.Contains(b, "again") {
			t.Errorf("%s was accepted: %d %s", moved, st, b)
		}
	}
	if st, b := put(`{"email":{"port":2525},"name":"Renamed"}`); st != http.StatusOK {
		t.Fatalf("an ordinary change: %d %s", st, b)
	}
	c := s.Config()
	if c.LDAP.BindPassword != "saved" || c.Email.Password != "saved" || c.Telegram.Token != "saved" || c.OAuth.ClientSecret != "saved" ||
		c.Email.Whitelist[0].Token != "first" || c.Email.Whitelist[1].Token != "second" || c.Email.Port != 2525 {
		t.Errorf("an ordinary change lost a secret: %+v", c.Email)
	}
	if st, b := put(`{"email":{"host":"mail.other.example","password":"entered"}}`); st != http.StatusOK || s.Config().Email.Password != "entered" {
		t.Errorf("a new password: %d %s", st, b)
	}
}

func TestARemovedListEntryLeavesNothingBehind(t *testing.T) {
	s := newTestServer(t, func(c *Config) {
		c.Email.Whitelist = []RegistrationWhitelist{{Domain: "a.example", Token: "first", Groups: []string{"Red"}}, {Domain: "b.example"}}
		c.Peers = []PeerConfig{{Name: "north", URL: "tls://north.example:8089", Token: "north-token", Area: "1,1,2,2"}, {Name: "south", URL: "tls://south.example:8089"}}
	})
	admin := adminHeaders(t, s)
	body := `{"email":{"whitelist":[{"domain":"b.example"}]},"peers":[{"name":"south","url":"tls://south.example:8089"}]}`
	if st, b := doReq(t, http.DefaultClient, "PUT", plainURL(s, "/api/settings"), strings.NewReader(body), admin); st != http.StatusOK {
		t.Fatalf("saving: %d %s", st, b)
	}
	c := s.Config()
	if len(c.Email.Whitelist) != 1 || c.Email.Whitelist[0].Domain != "b.example" || c.Email.Whitelist[0].Token != "" || len(c.Email.Whitelist[0].Groups) != 0 {
		t.Errorf("the rule that stayed is %+v", c.Email.Whitelist)
	}
	if len(c.Peers) != 1 || c.Peers[0].Name != "south" || c.Peers[0].Token != "" || c.Peers[0].Area != "" {
		t.Errorf("the link that stayed is %+v", c.Peers)
	}
}

func TestSavingSaysWhenARestartIsNeeded(t *testing.T) {
	s := newTestServer(t, nil)
	admin := adminHeaders(t, s)
	save := func(body string, restart bool) {
		t.Helper()
		st, b := doReq(t, http.DefaultClient, "PUT", plainURL(s, "/api/settings"), strings.NewReader(body), admin)
		if st != http.StatusOK || jsonMap(t, b)["restartRequired"] != restart {
			t.Errorf("%s: %d %s, want a restart %v", body, st, b, restart)
		}
	}
	save(`{"name":"Renamed","repeater":{"intervalSec":7}}`, false)
	if got := s.repeatInterval(); got != 7*time.Second {
		t.Errorf("alerts are repeated every %v", got)
	}
	save(`{"calls":{"turnPort":3490}}`, true)
	save(`{"calls":{"turnPort":3490}}`, false)
	save(`{"federation":{"tokenAuth":{"enabled":true,"port":9102}}}`, true)
	save(`{"federation":{"httpsPort":9103}}`, true)
	save(`{"voice":{"welcome":"Hello"}}`, true)
	save(`{"cluster":{"dial":["https://node.example"]}}`, true)
	save(`{"bind":"127.0.0.1"}`, s.Config().Bind != "127.0.0.1")
}

func TestScheduledWorkRuns(t *testing.T) {
	s := newTestServer(t, func(c *Config) { c.Retention.Schedule, c.Retention.Archive.Schedule = "* * * * *", "* * * * *" })
	ran := func(id string) bool {
		s.jobs.mu.Lock()
		defer s.jobs.mu.Unlock()
		j := s.jobs.jobs[id]
		return j != nil && j.runs > 0
	}
	s.everyMinute(time.Now())
	for _, id := range []string{"cleanup", "missionarchive", "sync", "repeated"} {
		if !ran(id) {
			t.Errorf("%s did not run", id)
		}
	}
	if _, err := s.UpdateConfig(func(c *Config) error { c.Retention.Schedule = ""; return nil }); err != nil {
		t.Fatal(err)
	}
	s.jobs.mu.Lock()
	s.jobs.jobs["updates"].paused = true
	s.jobs.mu.Unlock()
	s.everyHour()
	for _, id := range []string{"certificate", "cluster-files"} {
		if !ran(id) {
			t.Errorf("%s did not run", id)
		}
	}
	if got := s.followAddresses("192.0.2.1", "192.0.2.2"); got != "192.0.2.2" {
		t.Errorf("the address is remembered as %s", got)
	}
}
