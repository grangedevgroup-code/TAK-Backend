package server

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// asAdministrator returns a function that sends a request as an administrator and returns the status and the answer.
func asAdministrator(t *testing.T, s *Server) func(method, path, body string) (int, string) {
	t.Helper()
	admin := adminHeaders(t, s)
	return func(method, path, body string) (int, string) {
		t.Helper()
		status, answer := doReq(t, http.DefaultClient, method, plainURL(s, path), strings.NewReader(body), admin)
		return status, string(answer)
	}
}

func TestAChangeOfSettingsKeepsWhatSomebodyElseChanged(t *testing.T) {
	s := newTestServer(t, func(c *Config) { c.Federation.Groups = []string{"Red"} })
	send := asAdministrator(t, s)
	for _, changes := range []string{
		`{"changes":{"address":"first.example"}}`,
		`{"seen":{"federation.groups":["Red"]},"changes":{"federation":{"groups":["Blue"]}}}`,
		`{"changes":{"federation":{"allowFederatedDelete":true}}}`,
	} {
		if status, answer := send("PATCH", "/api/settings", changes); status != http.StatusOK {
			t.Fatalf("%s gave %d %s", changes, status, answer)
		}
	}
	c := s.Config()
	if c.Address != "first.example" || len(c.Federation.Groups) != 1 || !c.Federation.AllowDelete {
		t.Errorf("a change was lost: address %q, groups %v, deleting %v", c.Address, c.Federation.Groups, c.Federation.AllowDelete)
	}
	if status, answer := send("PATCH", "/api/settings", `{"seen":{"federation.groups":["Red"]},"changes":{"federation":{"groups":["Green"]}}}`); status != http.StatusConflict {
		t.Errorf("a list that somebody else changed was replaced: %d %s", status, answer)
	}
	if groups := s.Config().Federation.Groups; len(groups) != 1 || groups[0] != "Blue" {
		t.Errorf("the groups are %v now", groups)
	}
	if status, _ := send("PATCH", "/api/settings", `{"seen":{"federation.groups":["Blue"]},"changes":{"federation":{"groups":[]}}}`); status != http.StatusOK {
		t.Errorf("a list that nobody else changed was refused: %d", status)
	}
	for _, wrong := range []string{`{}`, `{"changes":{"noSuchSetting":1}}`, `{"changes":[]}`} {
		if status, _ := send("PATCH", "/api/settings", wrong); status != http.StatusBadRequest {
			t.Errorf("%s gave %d", wrong, status)
		}
	}
}

func TestAListWithHiddenPasswordsCanBeChanged(t *testing.T) {
	s := newTestServer(t, func(c *Config) {
		c.Peers = []PeerConfig{{Name: "north", URL: "tls://north.example:8089", Username: "link", Password: "secret"}}
	})
	send := asAdministrator(t, s)
	_, answer := send("GET", "/api/settings", "")
	var page struct {
		Peers json.RawMessage `json:"peers"`
	}
	if err := json.Unmarshal([]byte(answer), &page); err != nil {
		t.Fatal(err)
	}
	seen := string(page.Peers)
	next := strings.TrimSuffix(seen, "]") + `,{"name":"south","url":"tls://south.example:8089"}]`
	if status, answer := send("PATCH", "/api/settings", `{"seen":{"peers":`+seen+`},"changes":{"peers":`+next+`}}`); status != http.StatusOK {
		t.Fatalf("the links gave %d %s", status, answer)
	}
	if peers := s.Config().Peers; len(peers) != 2 || peers[0].Password != "secret" {
		t.Errorf("%d links are saved, the first one with its password: %v", len(peers), peers[0].Password == "secret")
	}
}

func TestAChangeOfTheHubPolicyKeepsTheOtherParts(t *testing.T) {
	s := newTestServer(t, func(c *Config) {
		c.FederationHub.Nodes = []HubNode{{ID: "a", Type: "token", Name: "A", Tokens: []HubToken{{ID: "t", Name: "one"}}}}
		c.FederationHub.GroupSets = map[string][]string{"old": {"Red"}}
	})
	send := asAdministrator(t, s)
	const path = "/api/fedhub/policy"
	if status, answer := send("PATCH", path, `{"seen":{"groupSets":{"old":["Red"]}},"changes":{"groupSets":{"new":["Blue"]}}}`); status != http.StatusOK {
		t.Fatalf("the group sets gave %d %s", status, answer)
	}
	if status, answer := send("PATCH", path, `{"changes":{"denyUnlisted":true}}`); status != http.StatusOK {
		t.Fatalf("the switch gave %d %s", status, answer)
	}
	hub := s.Config().FederationHub
	if len(hub.Nodes) != 1 || len(hub.Nodes[0].Tokens) != 1 || len(hub.GroupSets) != 1 || len(hub.GroupSets["new"]) != 1 || !hub.DenyUnlisted {
		t.Errorf("the policy is %+v", hub)
	}
	if status, _ := send("PATCH", path, `{"seen":{"nodes":[]},"changes":{"nodes":[]}}`); status != http.StatusConflict {
		t.Errorf("nodes that somebody else added were removed: %d", status)
	}
}

func TestAChangeOfAMapLayerKeepsWhatIsNotSent(t *testing.T) {
	s := newTestServer(t, nil)
	send := asAdministrator(t, s)
	const path = "/Marti/api/maplayers"
	if status, answer := send("POST", path, `{"uid":"one","name":"Roads","type":"MapTile","url":"https://tiles.example/{z}/{x}/{y}.png","maxZoom":18,"enabled":true}`); status != http.StatusOK {
		t.Fatalf("the layer gave %d %s", status, answer)
	}
	if status, answer := send("PUT", path, `{"uid":"one","description":"County roads"}`); status != http.StatusOK {
		t.Fatalf("the change gave %d %s", status, answer)
	}
	if status, answer := send("PUT", path, `{"uid":"one","maxZoom":null}`); status != http.StatusOK {
		t.Fatalf("taking the zoom away gave %d %s", status, answer)
	}
	layer, _ := s.mapLayers.db.Get("one")
	if layer.Name != "Roads" || layer.Description != "County roads" || !layer.Enabled || layer.MaxZoom != nil {
		t.Errorf("the layer is %+v", layer)
	}
}
