package server

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func TestCoreConfigAPI(t *testing.T) {
	s := newTestServer(t, func(c *Config) {
		c.Certificates.Password = "ca-secret-value"
		c.LDAP.BindPassword = "ldap-secret-value"
	})
	a := adminHeaders(t, s)
	s.dir.AddUser("plain", "plain-password", false, []string{"Blue"})
	user := map[string]string{"basic": "plain:plain-password"}

	for _, path := range []string{"/Marti/api/config", "/Marti/api/cachedConfig", "/Marti/api/cachedInputConfig"} {
		if st, _ := doReq(t, http.DefaultClient, "GET", plainURL(s, path), nil, user); st != http.StatusForbidden &&
			st != http.StatusUnauthorized {
			t.Fatalf("%s for a non-admin: %d", path, st)
		}
	}

	st, body := doReq(t, http.DefaultClient, "GET", plainURL(s, "/Marti/api/config"), nil, a)
	if st != 200 {
		t.Fatalf("config: %d %s", st, body)
	}
	for _, secret := range []string{"ca-secret-value", "ldap-secret-value"} {
		if strings.Contains(string(body), secret) {
			t.Fatalf("config leaks %q", secret)
		}
	}
	var cfg struct {
		Network struct {
			Input []struct {
				Name string `json:"name"`
				Port int    `json:"port"`
			} `json:"input"`
			Connector []struct {
				Name string `json:"name"`
				Port int    `json:"port"`
			} `json:"connector"`
		} `json:"network"`
		Federation struct {
			FederationServer struct {
				V2Port int `json:"v2Port"`
			} `json:"federationServer"`
		} `json:"federation"`
	}
	if err := json.Unmarshal(body, &cfg); err != nil {
		t.Fatal(err)
	}
	ports := s.Config().Ports
	found := map[string]int{}
	for _, in := range cfg.Network.Input {
		found[in.Name] = in.Port
	}
	if found["stdssl"] != ports.TLS || found["stdtcp"] != ports.TCP {
		t.Fatalf("inputs %v, want ssl %d tcp %d", found, ports.TLS, ports.TCP)
	}
	if len(cfg.Network.Connector) == 0 || cfg.Network.Connector[0].Port != ports.HTTPS {
		t.Fatalf("connectors %+v", cfg.Network.Connector)
	}

	st, body = doReq(t, http.DefaultClient, "GET", plainURL(s, "/Marti/api/cachedInputConfig"), nil, a)
	var inputs []map[string]any
	if st != 200 || json.Unmarshal(body, &inputs) != nil || len(inputs) != len(cfg.Network.Input) {
		t.Fatalf("cachedInputConfig: %d %s", st, body)
	}
}

func TestUserManagementRootPath(t *testing.T) {
	s := newTestServer(t, nil)
	a := adminHeaders(t, s)
	st, body := doReq(
		t,
		http.DefaultClient,
		"POST",
		plainURL(s, "/user-management/api/new-user"),
		strings.NewReader(`{"username":"rootpath","password":"Root-path-password-1","groupList":["Blue"]}`),
		a,
	)
	if st != 200 {
		t.Fatalf("new-user: %d %s", st, body)
	}
	st, body = doReq(t, http.DefaultClient, "GET", plainURL(s, "/user-management/api/list-users"), nil, a)
	if st != 200 || !strings.Contains(string(body), "rootpath") {
		t.Fatalf("list-users: %d %s", st, body)
	}
	if st, body = doReq(t, http.DefaultClient, "GET", plainURL(s, "/Marti/api"), nil, a); st != 200 {
		t.Fatalf("cot searches: %d %s", st, body)
	}
}
