package server

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"
)

// tableURL is the address of the port that serves the FreeTAKServer tables.
func tableURL(s *Server) string {
	return "http://127.0.0.1:" + strconv.Itoa(s.Config().Ports.API)
}

func TestConnectedServersAreListedOnBothEnds(t *testing.T) {
	a, b := fed2Pair(t, nil)
	list := func(s *Server) []map[string]any {
		var env struct{ Data []map[string]any }
		_, body := doReq(t, http.DefaultClient, "GET", plainURL(s, "/Marti/api/activeconnections"), nil, adminHeaders(t, s))
		if err := json.Unmarshal(body, &env); err != nil {
			t.Fatalf("%v: %s", err, body)
		}
		return env.Data
	}
	waitFor(t, "both servers to list the connection", 10*time.Second, func() bool { return len(list(a)) == 1 && len(list(b)) == 1 })
	if out := list(a)[0]; out["direction"] == "INBOUND" || !strings.HasPrefix(out["connectionId"].(string), "fed2://") {
		t.Errorf("the calling server shows %v", out)
	}
	if in := list(b)[0]; in["direction"] != "INBOUND" || in["remoteAddress"] != "127.0.0.1" || !strings.Contains(in["federateId"].(string), ":") {
		t.Errorf("the called server shows %v", in)
	}
	table := func(s *Server) string {
		_, body := doReq(t, http.DefaultClient, "GET", tableURL(s)+"/FederationTable", nil, adminHeaders(t, s))
		return string(body)
	}
	if got := table(a); !strings.Contains(got, `"initiator":"Self"`) || !strings.Contains(got, `"status":"Enabled"`) {
		t.Errorf("the calling server's table is %s", got)
	}
	if got := table(b); !strings.Contains(got, `"initiator":"Remote"`) || !strings.Contains(got, `"federations":[]`) {
		t.Errorf("the called server's table is %s", got)
	}
}

func TestFederationTableChangesLinks(t *testing.T) {
	s := newTestServer(t, nil)
	runCallsAt(t, tableURL(s), adminHeaders(t, s), []apiCall{
		{"POST", "/FederationTable", `{"outgoingFederations":[{"name":"north","address":"127.0.0.1","status":"Disabled"}]}`, 200, "updated"},
		{"POST", "/FederationTable", `{"outgoingFederations":[{"name":"south","address":"127.0.0.1","port":9444,"protocol":"v2","status":"disabled"}]}`, 200, ""},
		{"GET", "/FederationTable", "", 200, "fed://127.0.0.1:9000"},
		{"GET", "/FederationTable", "", 200, "fed2://127.0.0.1:9444"},
		{"GET", "/FederationTable", "", 200, `"status":"Disabled"`},
		{"POST", "/FederationTable", `{"outgoingFederations":[{"name":"north","address":"127.0.0.1"}]}`, 400, "already exists"},
		{"POST", "/FederationTable", `{"outgoingFederations":[{"name":"east"}]}`, 400, "name and address are required"},
		{"POST", "/FederationTable", "{", 400, "not valid JSON"},
		{"PUT", "/FederationTable", `{"federations":[{"id":"north","name":"far north","status":"Enabled"}]}`, 200, ""},
		{"PUT", "/FederationTable", `{"federations":[{"id":"north"}]}`, 400, "no federation north"},
		{"DELETE", "/FederationTable", `{"federations":[{"id":"south"}]}`, 200, ""},
	})
	peers := s.Config().Peers
	if len(peers) != 1 || peers[0].Name != "far north" || !peers[0].Enabled {
		t.Errorf("the links are %+v", peers)
	}
	if host, port := peerHostPort("://"); host != "://" || port != 0 {
		t.Errorf("a broken address became %s and %d", host, port)
	}
}

func TestChecklistsAreOnlyDeletedByTheirOwners(t *testing.T) {
	s := newTestServer(t, nil)
	testMission(t, s, "Patrol", exTool, "Blue")
	member := addMember(t, s, "blair", "Blue")
	outsider := addMember(t, s, "remy", "Red")
	admin := adminHeaders(t, s)
	const remove = `{"ExCheck":{"Checklists":[{"uid":"Patrol"},{"uid":"none"}],"Templates":[{"uid":"none"}]}}`
	runCallsAt(t, tableURL(s), member, []apiCall{
		{"GET", "/ExCheckTable", "", 200, `"uid":"Patrol"`},
		{"DELETE", "/ExCheckTable", remove, 200, "deleted"},
		{"GET", "/ExCheckTable", "", 200, `"uid":"Patrol"`},
	})
	runCallsAt(t, tableURL(s), outsider, []apiCall{{"GET", "/ExCheckTable", "", 200, `"Checklists":[]`}})
	runCallsAt(t, tableURL(s), admin, []apiCall{
		{"DELETE", "/ExCheckTable", "{", 400, "not valid JSON"},
		{"DELETE", "/ExCheckTable", remove, 200, "deleted"},
		{"GET", "/ExCheckTable", "", 200, `"Checklists":[]`},
	})
	testMission(t, s, "Patrol", exTool, "Blue")
	breakStorage(t, s)
	runCallsAt(t, tableURL(s), admin, []apiCall{{"DELETE", "/ExCheckTable", remove, 500, "could not save the checklist"}})
}
