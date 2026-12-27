package server

import (
	"encoding/pem"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"
)

// apiCall is one request and what its answer must look like.
type apiCall struct {
	method string
	path   string
	body   string
	status int
	want   string
}

func runCalls(t *testing.T, s *Server, headers map[string]string, calls []apiCall) {
	t.Helper()
	runCallsAt(t, plainURL(s, ""), headers, calls)
}

func runCallsAt(t *testing.T, base string, headers map[string]string, calls []apiCall) {
	t.Helper()
	for _, c := range calls {
		status, body := doReq(t, http.DefaultClient, c.method, base+c.path, strings.NewReader(c.body), headers)
		if status != c.status || !strings.Contains(string(body), c.want) {
			t.Errorf("%s %s %s: got %d %.300s, want %d with %q", c.method, c.path, c.body, status, body, c.status, c.want)
		}
	}
}

func savedFederate(t *testing.T, s *Server, id string) FederateConfig {
	t.Helper()
	f, ok := s.federateRecord(id)
	if !ok {
		t.Fatalf("federate %s is not saved", id)
	}
	return f
}

func TestFederateDetailsAreSavedAndDeleted(t *testing.T) {
	s := newTestServer(t, nil)
	admin := adminHeaders(t, s)
	runCalls(t, s, admin, []apiCall{
		{"GET", "/Marti/api/federatedetails/ab12", "", 404, "no such federate"},
		{"PUT", "/Marti/api/federatedetails", "{", 400, "expected a federate"},
		{"PUT", "/Marti/api/federatedetails", `{"name":"no id"}`, 400, "expected a federate"},
		{"PUT", "/Marti/api/federatedetails", `{"id":"ab12","name":"North","notes":"radio room","shareAlerts":false,"archive":false,"automaticGroupMapping":true,
			"maxHops":3,"useGroupHopLimiting":true,"fallbackWhenNoGroupMappings":true,"enabled":false,"inboundGroup":["In"],"outboundGroup":["Out"],
			"missionFederateDefault":false}`, 200, `"name":"North"`},
		{"GET", "/Marti/api/federatedetails/AB:12", "", 200, `"notes":"radio room"`},
		{"GET", "/Marti/api/federates", "", 200, `"maxHops":3`},
	})
	f := savedFederate(t, s, "ab12")
	if !f.NoAlerts || !f.NoArchive || !f.AutoGroupMap || !f.UseGroupHops || !f.FallbackNoMap || !f.Disabled || f.MissionsDefault == nil || *f.MissionsDefault {
		t.Errorf("switches were not saved: %+v", f)
	}
	if !slices.Equal(f.InboundGroups, []string{"In"}) || !slices.Equal(f.OutboundGroups, []string{"Out"}) {
		t.Errorf("groups were not saved: %+v", f)
	}
	runCalls(t, s, admin, []apiCall{
		{"PUT", "/Marti/api/federatedetails", `{"id":"ab12","enabled":true}`, 200, `"notes":"radio room"`},
		{"DELETE", "/Marti/api/federatedetails/ab12", "", 200, ""},
		{"DELETE", "/Marti/api/federatedetails/ab12", "", 404, "no such federate"},
		{"GET", "/Marti/api/federates", "", 200, `"data":[]`},
	})
}

func TestFederateGroupsMissionsAndHopLimits(t *testing.T) {
	s := newTestServer(t, nil)
	admin := adminHeaders(t, s)
	runCalls(t, s, admin, []apiCall{
		{"POST", "/Marti/api/federategroups", `{"federateId":"ab12"}`, 400, "expected federateId"},
		{"POST", "/Marti/api/federategroups", `{"federateId":"ab12","group":"Both","direction":"BOTH"}`, 200, `"direction":"OUTBOUND"`},
		{"POST", "/Marti/api/federategroups", `{"federateId":"ab12","group":"Both","direction":"BOTH"}`, 200, ""},
		{"POST", "/Marti/api/federategroups", `{"federateId":"ab12","group":"Only","direction":"INBOUND"}`, 200, `"group":"Only"`},
		{"GET", "/Marti/api/federategroups/ab12", "", 200, `"group":"Only"`},
		{"DELETE", "/Marti/api/federategroups/ab12?group=Both&direction=OUTBOUND", "", 200, ""},
		{"POST", "/Marti/api/federategroupconfig", "", 200, ""},
		{"POST", "/Marti/api/federategroupsmap/ab12", "", 400, "are required"},
		{"POST", "/Marti/api/federategroupsmap/ab12?remoteGroup=Far&localGroup=Near", "", 200, `"Far":["Near"]`},
		{"POST", "/Marti/api/federategroupsmap/ab12?remoteGroup=Far&localGroup=Close", "", 200, `"Close"`},
		{"GET", "/Marti/api/federatedetails/ab12", "", 200, `"inboundGroupMapping":["Far:Close","Far:Near"]`},
		{"DELETE", "/Marti/api/federategroupsmap/ab12?remoteGroup=Far&localGroup=Near", "", 200, `"Far":["Close"]`},
		{"DELETE", "/Marti/api/federategroupsmap/ab12?remoteGroup=Far&localGroup=Close", "", 200, `"data":{}`},
		{"POST", "/Marti/api/federategroupsmap/ab12?remoteGroup=Far&localGroup=Near", "", 200, ""},
		{"DELETE", "/Marti/api/federategroupsmap/ab12?remoteGroup=Far", "", 200, `"data":{}`},
		{"GET", "/Marti/api/federategroupsmap/unknown", "", 200, `"data":{}`},
		{"POST", "/Marti/api/federate-outbound-groups-hop-limit/ab12", "[", 400, "expected a group"},
		{"POST", "/Marti/api/federate-outbound-groups-hop-limit/ab12", `{"groupName":"Both","hopLimit":2}`, 200, `"hopLimit":2`},
		{"POST", "/Marti/api/federate-outbound-groups-hop-limit/ab12", `{"group":"Only","hopLimit":4}`, 200, `"hopLimit":4`},
		{"POST", "/Marti/api/federate-outbound-groups-hop-limit/ab12", `{"Third":6,"ignored":"text"}`, 200, `"hopLimit":6`},
		{"GET", "/Marti/api/federatedetails/ab12", "", 200, `"groupName":"Third"`},
		{"DELETE", "/Marti/api/federate-outbound-groups-hop-limit/ab12?group=Both", "", 200, `"groupName":"Third"`},
		{"PUT", "/Marti/api/federatemissions/ab12", "[", 400, "expected mission"},
		{"PUT", "/Marti/api/federatemissions/ab12", `{"missionFederateDefault":false,"missions":[{"name":"Storm","enabled":true}]}`, 200, `"name":"Storm"`},
		{"GET", "/Marti/api/federateremotegroups/ab12", "", 200, `"data":[]`},
		{"PUT", "/Marti/api/federatedetails", `{"id":"ab12","federatedGroupMapping":false}`, 200, `"federatedGroupMapping":false`},
	})
	f := savedFederate(t, s, "ab12")
	if !slices.Equal(f.InboundGroups, []string{"Both", "Only"}) || len(f.OutboundGroups) != 0 {
		t.Errorf("groups: in %v out %v", f.InboundGroups, f.OutboundGroups)
	}
	if len(f.GroupHopLimits) != 2 || f.GroupHopLimits["Only"] != 4 || f.GroupHopLimits["Third"] != 6 || !f.UseGroupHops {
		t.Errorf("hop limits: %v", f.GroupHopLimits)
	}
	if !f.Missions["Storm"] || *f.MissionsDefault {
		t.Errorf("missions: %v", f.Missions)
	}
}

func TestFederatesSavedByNameStaySeparate(t *testing.T) {
	s := newTestServer(t, nil)
	admin := adminHeaders(t, s)
	_, err := s.UpdateConfig(func(c *Config) error {
		c.Federation.Federates = []FederateConfig{{Name: "North"}, {Name: "South"}, {Name: "West"}}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	runCalls(t, s, admin, []apiCall{
		{"PUT", "/Marti/api/federatedetails", `{"id":"South","notes":"second"}`, 200, `"name":"South"`},
		{"DELETE", "/Marti/api/federatedetails/West", "", 200, ""},
	})
	left := s.Config().Federation.Federates
	if len(left) != 2 || left[0].Notes != "" || left[1].Notes != "second" {
		t.Errorf("a change to one federate reached another: %+v", left)
	}
}

func TestSeenFederatesAreListedWithTheirContacts(t *testing.T) {
	s := newTestServer(t, nil)
	admin := adminHeaders(t, s)
	partner := testFederate(t, s, "__ANON__")
	partner.mu.Lock()
	partner.remote = map[string]remoteContact{"FAR-1": {callsign: "Faraway"}}
	partner.mu.Unlock()
	s.fed.add(&fedConn{c: partner, name: "Partner", dir: "inbound", since: time.Now(), version: "v1"})
	if err := s.fedSeen.Put("ef56", seenFederate{ID: "ef56", Name: "Quiet"}); err != nil {
		t.Fatal(err)
	}
	seen := s.fedSeen.All()
	if len(seen) != 1 {
		t.Fatalf("the test server starts with other federates: %v", seen)
	}
	record := seenFederate{ID: "cd34", Name: "Partner", RemoteGroups: []string{"Their Group"}, LastDisconnected: time.Now()}
	if err := s.fedSeen.Put("cd34", record); err != nil {
		t.Fatal(err)
	}
	runCalls(t, s, admin, []apiCall{
		{"GET", "/Marti/api/federates", "", 200, `"id":"cd34"`},
		{"GET", "/Marti/api/federatedetails/CD:34", "", 200, `"name":"Partner"`},
		{"GET", "/Marti/api/federateremotegroups/cd34", "", 200, `"Their Group"`},
		{"GET", "/Marti/api/federatecontacts/cd34", "", 200, `"callsign":"Faraway"`},
		{"GET", "/Marti/api/federatecontacts/someone-else", "", 200, `"data":[]`},
		{"GET", "/Marti/api/fednum", "", 200, `"data":1`},
		{"PUT", "/Marti/api/federatedetails", `{"id":"cd34","notes":"kept"}`, 200, `"name":"Partner"`},
		{"GET", "/Marti/api/clearFederationEvents", "", 200, ""},
		{"GET", "/Marti/api/clearFederationEvents", "", 200, ""},
	})
	if cleared, _ := s.fedSeen.Get("cd34"); !cleared.LastDisconnected.Equal(time.Unix(0, 0)) {
		t.Errorf("the last disconnect was kept: %v", cleared.LastDisconnected)
	}
	if listed := s.allFederates(); len(listed) != 2 || listed[0].Notes != "kept" {
		t.Errorf("each federate must be listed once: %+v", listed)
	}
	runCalls(t, s, admin, []apiCall{{"DELETE", "/Marti/api/federatedetails/cd34", "", 200, ""}})
	if _, still := s.fedSeen.Get("cd34"); still {
		t.Error("a deleted federate is still remembered")
	}
}

func TestFederationAuthorities(t *testing.T) {
	s := newTestServer(t, nil)
	other := newTestServer(t, nil)
	admin := adminHeaders(t, s)
	fingerprint := certFingerprint(other.pki.CA.Cert)
	path := "/Marti/api/federatecertificates"
	runCalls(t, s, admin, []apiCall{
		{"GET", path, "", 200, `"data":[]`},
		{"GET", "/Marti/api/federationconfig/verify", "", 200, `"data":true`},
		{"POST", path, "not a certificate", 400, "PEM or DER"},
		{"POST", path, string(other.pki.CA.CertPEM), 200, colonFingerprint(fingerprint)},
		{"POST", path, string(other.pki.CA.CertPEM), 200, `"data":null`},
		{"GET", path, "", 200, colonFingerprint(fingerprint)},
		{"POST", "/Marti/api/federatecagroups", `{"group":"!"}`, 400, "expected caId"},
		{"POST", "/Marti/api/federatecagroups", `{"group":"Allies"}`, 400, "caId is required"},
		{"POST", "/Marti/api/federatecagroups", `{"caId":"` + fingerprint + `","group":"Allies"}`, 200, ""},
		{"GET", "/Marti/api/federatecagroups/" + fingerprint, "", 200, `"direction":"OUTBOUND"`},
		{"DELETE", "/Marti/api/federatecagroups/" + fingerprint + "?group=Allies", "", 200, ""},
		{"GET", "/Marti/api/federatecagroups/" + fingerprint, "", 200, `"data":[]`},
		{"POST", "/Marti/api/federatecahops", "[", 400, "expected caId"},
		{"POST", "/Marti/api/federatecahops", `{"maxHops":2}`, 400, "caId is required"},
		{"POST", "/Marti/api/federatecahops", `{"caId":"` + fingerprint + `","maxHops":2}`, 200, ""},
		{"POST", "/Marti/api/federatecatokenauth", "[", 400, "expected caId"},
		{"POST", "/Marti/api/federatecatokenauth", `{"allowTokenAuth":true}`, 400, "caId is required"},
		{"POST", "/Marti/api/federatecatokenauth", `{"caId":"` + fingerprint + `","allowTokenAuth":true,"tokenAuthDuration":7}`, 200, ""},
		{"GET", path, "", 200, `"tokenAuthDuration":7`},
		{"POST", "/Marti/api/federatecatokenauth", `{"caId":"` + fingerprint + `","allowTokenAuth":true,"tokenAuthDuration":259200000}`, 200, ""},
		{"GET", path, "", 200, `"tokenAuthDuration":3`},
		{"GET", path, "", 200, `"maxHops":2`},
		{"DELETE", path + "/" + url.PathEscape(colonFingerprint(fingerprint)), "", 200, ""},
		{"DELETE", path + "/" + fingerprint, "", 404, "no trusted certificate"},
	})
	if left := s.Config().Federation; len(left.CAs) != 0 || len(left.TrustPEM) != 0 {
		t.Errorf("deleting an authority left its settings behind: %+v", left.CAs)
	}
	der, _ := pem.Decode(other.pki.CA.CertPEM)
	runCalls(t, s, admin, []apiCall{{"POST", path, string(der.Bytes), 200, colonFingerprint(fingerprint)}})
}

func TestOutgoingFederationConnections(t *testing.T) {
	s := newTestServer(t, nil)
	admin := adminHeaders(t, s)
	path := "/Marti/api/outgoingconnections"
	status := "/Marti/api/outgoingconnectionstatus/"
	runCalls(t, s, admin, []apiCall{
		{"POST", path, "[", 400, "expected an outgoing"},
		{"POST", path, `{"address":"192.0.2.9"}`, 400, "displayName is required"},
		{"POST", path, `{"displayName":"East"}`, 400, "address is required"},
		{"PUT", path, `{"displayName":"East","address":"192.0.2.9"}`, 400, "no outgoing connection"},
		{"POST", path, `{"displayName":"East","address":"192.0.2.9","enabled":false}`, 200, `"port":` + itoa(defaultFedV2Port)},
		{"POST", path, `{"displayName":"East","address":"192.0.2.9"}`, 400, "already exists"},
		{"POST", path, `{"name":"Old","address":"192.0.2.10","protocolVersion":1,"enabled":false}`, 200, `"port":` + itoa(defaultFedV1Port)},
		{"GET", path, "", 200, `"displayName":"Old"`},
		{"GET", path + "/East", "", 200, `"connectionStatusValue":"DISABLED"`},
		{"GET", path + "/West", "", 404, "no outgoing connection"},
		{"PUT", path, `{"displayName":"East","port":9111,"useToken":true}`, 200, `"tokenType":"auto"`},
		{"GET", path + "/East", "", 200, `"port":9111`},
		{"PUT", path, `{"displayName":"East","connectionToken":"private-token"}`, 200, `"useToken":true`},
		{"PUT", path, `{"displayName":"East","useToken":false}`, 200, `"useToken":false`},
		{"PUT", path, `{"displayName":"East","protocolVersion":9}`, 200, `"protocolVersion":2`},
		{"GET", status + "West", "", 404, "no outgoing connection"},
		{"GET", status + "East", "", 200, `"data":"DISABLED"`},
		{"POST", status + "East?newStatus=true", "", 200, ""},
		{"GET", path + "/East", "", 200, `"enabled":true`},
		{"POST", status + "East?newStatus=false", "", 200, `"data":"DISABLED"`},
		{"DELETE", path + "/West", "", 404, "no outgoing connection"},
		{"DELETE", path + "/East", "", 200, ""},
		{"GET", path + "/East", "", 404, ""},
	})
	if left := s.Config().Peers; len(left) != 1 || left[0].URL != "fed://192.0.2.10:"+itoa(defaultFedV1Port) {
		t.Errorf("connections left: %+v", left)
	}
}

func TestOutgoingConnectionStatusNames(t *testing.T) {
	s := newTestServer(t, nil)
	peer := PeerConfig{Name: "East", URL: "fed2://192.0.2.9", Enabled: true}
	for state, want := range map[string]string{
		"connected": "CONNECTED", "error": "RETRY_SCHEDULED", "retrying": "RETRY_SCHEDULED", "connecting": "CONNECTING",
	} {
		summary := s.outgoingJSON(peer, &PeerStatus{State: state, Error: "refused", Rx: 5, Tx: 6})["connectionInfoSummary"].(map[string]any)
		if summary["connectionStatusValue"] != want {
			t.Errorf("%s is shown as %v, want %s", state, summary["connectionStatusValue"], want)
		}
		if failed := want == "RETRY_SCHEDULED"; failed != (summary["lastError"] == "refused") {
			t.Errorf("%s shows the error %v", state, summary["lastError"])
		}
	}
}

func TestFederationSettingsPage(t *testing.T) {
	s := newTestServer(t, nil)
	admin := adminHeaders(t, s)
	path := "/Marti/api/federationconfig"
	first, second := freePort(t), freePort(t)
	taken := s.Config().Ports.HTTP
	runCalls(t, s, admin, []apiCall{
		{"GET", path, "", 200, `"fileExtension":["pref"]`},
		{"GET", "/Marti/api/cadownloadenabled", "", 200, `"data":false`},
		{"GET", "/Marti/api/cadownload", "", 403, "disabled"},
		{"PUT", path, "[", 400, "expected a federation"},
		{"PUT", path, `{"serverPortv1":` + itoa(taken) + `}`, 400, "both use"},
		{"PUT", path, `{"enabled":true,"serverPortv1":` + itoa(first) + `,"serverPortv2":` + itoa(second) + `,"allowMissionFederation":false,"allowDataFeedFederation":false,
			"allowFederatedDelete":true,"enableMissionFederationDisruptionTolerance":true,"missionFederationDisruptionToleranceRecencySeconds":60,
			"missionInterval":[{"name":"Storm","interval":30}],"enableDataPackageAndMissionFileFilter":true,"fileExtension":["exe"],"maxHops":4,
			"caDownloadEnabled":true,"federationTokenAuthentication":[{"enabled":false,"port":9555}]}`, 200, `"restartRequired":true`},
		{"GET", path, "", 200, `"interval":30`},
		{"GET", "/Marti/api/cadownload", "", 200, "BEGIN CERTIFICATE"},
		{"PUT", path, `{"maxHops":0}`, 200, `"restartRequired":false`},
	})
	cfg := s.Config()
	f := cfg.Federation
	if !f.Enabled || !f.NoMissions || !f.NoDataFeeds || !f.AllowDelete || !f.Disruption.Enabled || f.Disruption.RecencySeconds != 60 || !f.FileFilter.Enabled ||
		f.MaxHops != 4 || f.Token.Port != 9555 || cfg.Ports.Federation != first || cfg.Ports.FederationV2 != second {
		t.Errorf("settings were not saved: %+v ports %+v", f, cfg.Ports)
	}
	runCalls(t, s, admin, []apiCall{
		{"PUT", path, `{"serverPortEnabled":false,"serverPortEnabledv2":false,"serverPortv1":1,"serverPortv2":2}`, 200, `"serverPortv1":0`},
	})
	if p := s.Config().Ports; p.Federation != 0 || p.FederationV2 != 0 {
		t.Errorf("switched-off ports stayed on: %+v", p)
	}
}
