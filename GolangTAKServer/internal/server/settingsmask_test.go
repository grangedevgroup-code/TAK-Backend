package server

import (
	"net/http"
	"strings"
	"testing"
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
