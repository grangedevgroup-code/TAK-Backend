package server

import (
	"slices"
	"strings"
	"testing"

	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/memory"
	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/takproto"
)

const missionQueue = 100

// hubPartner connects a pretend federate with its own identity and returns what is sent to it.
func hubPartner(t *testing.T, s *Server, name string) (*Client, rolTarget, *memory.Queue[*memory.Packet]) {
	t.Helper()
	p := &fedPolicy{id: strings.ToLower(name), name: name, in: []string{"Blue", "Red"}, out: []string{"Blue", "Red"}, maxHops: 5, missionOn: true}
	c := s.fedClient(KindFederation, name, "127.0.0.1:1", p)
	out := memory.NewQueue[*memory.Packet](memory.Waiting, missionQueue)
	link := &fig2Link{c: c, allowed: s.dir.Names(c.OutMask()), rolOut: out, done: make(chan struct{}), node: name + "-node"}
	s.fig2Out.Store(name, link)
	return c, rolTarget{c: c, allowed: link.allowed, out: out, done: link.done, node: link.node}, out
}

func TestMissionsFollowTheHubPolicy(t *testing.T) {
	policy := FederationHubConfig{
		Enabled: true,
		Nodes:   []HubNode{{ID: "a", Type: hubNodeFederate, Federate: "Alpha"}, {ID: "b", Type: hubNodeFederate, Federate: "Bravo"}},
		Edges:   []HubEdge{{From: "a", To: "b", Filter: "allowed", AllowedGroups: []string{"Blue"}}},
	}
	s := newTestServer(t, func(c *Config) { c.Federation.Enabled, c.FederationHub = true, policy })
	for _, group := range []string{"Blue", "Red"} {
		if _, err := s.dir.EnsureGroup(group, "", false); err != nil {
			t.Fatal(err)
		}
	}
	alpha, _, toAlpha := hubPartner(t, s, "Alpha")
	_, bravo, toBravo := hubPartner(t, s, "Bravo")
	fromAlpha := func(name, group string) {
		s.handleROL(alpha, takproto.ROL{Program: rolProgram("create", "mission", rolMissionMeta{Name: name}), Groups: []string{group}}, "Alpha-node")
	}
	fromAlpha("Closed", "Red")
	fromAlpha("Open", "Blue")
	if sent := strings.Join(sentPrograms(toBravo), "\n"); strings.Contains(sent, "Closed") || !strings.Contains(sent, "Open") {
		t.Errorf("the hub passed on %q", sent)
	}
	closed, _ := s.missions.Get("Closed")
	open, _ := s.missions.Get("Open")
	if closed.Name == "" || open.Name == "" {
		t.Fatal("the hub did not keep the missions")
	}
	s.rolMissionLog(closed, MissionLog{ID: "log-1"}, false)
	s.rolMissionLog(open, MissionLog{ID: "log-2"}, false)
	if sent := strings.Join(sentPrograms(toBravo), "\n"); strings.Contains(sent, "Closed") || !strings.Contains(sent, "Open") {
		t.Errorf("a change made here sent %q", sent)
	}
	if sent := strings.Join(sentPrograms(toAlpha), "\n"); !strings.Contains(sent, "Closed") {
		t.Errorf("a change did not go back to the mission's own server, only %q", sent)
	}
	testMission(t, s, "Local", "public", "Red")
	if _, err := s.missions.Update("Closed", func(m *Mission) error { m.Description = "changed"; return nil }); err != nil {
		t.Fatal(err)
	}
	s.rolSnapshot(t.Context(), bravo)
	if sent := strings.Join(sentPrograms(toBravo), "\n"); strings.Contains(sent, "Closed") || !strings.Contains(sent, "Open") || !strings.Contains(sent, "Local") {
		t.Errorf("a reconnecting federate got %q", sent)
	}

	if _, err := s.UpdateConfig(func(c *Config) error { c.FederationHub.BrokerOnly = true; return nil }); err != nil {
		t.Fatal(err)
	}
	fromAlpha("Relayed", "Blue")
	if sent := strings.Join(sentPrograms(toBravo), "\n"); !strings.Contains(sent, "Relayed") {
		t.Errorf("the relay passed on %q", sent)
	}
	if _, kept := s.missions.Get("Relayed"); kept {
		t.Error("a relay-only hub kept a mission for its own devices")
	}
}

func TestAMissionKeptFromAFederateStaysClosedInEveryKindOfChange(t *testing.T) {
	s, fed := sharedServer(t)
	target, out := partnerLink(t, s, fed)
	testMission(t, s, "Shared", "public", "Blue")
	testMission(t, s, "Private", "public", "Blue")
	policy := *fed.fedPol()
	policy.missions = map[string]bool{"private": false}
	fed.fedp.Store(&policy)
	private, _ := s.missions.Get("Private")
	s.rolMissionLog(private, MissionLog{ID: "log-1", Content: "secret"}, false)
	s.rolSnapshot(t.Context(), target)
	if sent := strings.Join(sentPrograms(out), "\n"); strings.Contains(sent, "Private") || !strings.Contains(sent, "Shared") {
		t.Errorf("the federate was sent %q", sent)
	}
	before := len(private.Logs)
	entry := rolLogEntry{Content: "both", MissionNames: []string{"Shared", "Private"}}
	sendROL(s, fed, "update", "mission", rolLogUpdate{ID: "both", LogEntry: entry, Type: "ADD_UPDATE_LOG_ENTRY"}, "")
	entry.MissionNames = []string{"PRIVATE"}
	sendROL(s, fed, "update", "mission", rolLogUpdate{ID: "hidden", LogEntry: entry, Type: "ADD_UPDATE_LOG_ENTRY"}, "")
	sendROL(s, fed, "assign", "mission", rolHierarchy{MissionName: "Shared", ParentMissionName: "Private"}, "")
	private, _ = s.missions.Get("Private")
	shared, _ := s.missions.Get("Shared")
	if len(private.Logs) != before {
		t.Errorf("the federate wrote %+v in a mission it is kept from", private.Logs)
	}
	if !slices.ContainsFunc(shared.Logs, func(l MissionLog) bool { return l.Content == "both" }) || shared.Parent != "" {
		t.Errorf("the shared mission is %+v", shared)
	}
}

func TestAFederateCannotMakeAMissionItsOwnAncestor(t *testing.T) {
	s, fed := sharedServer(t)
	for _, name := range []string{"Storm", "Flood"} {
		sendROL(s, fed, "create", "mission", rolMissionMeta{Name: name}, "")
	}
	for _, pair := range [][2]string{{"Storm", "Flood"}, {"Flood", "Storm"}, {"Flood", "Flood"}} {
		sendROL(s, fed, "assign", "mission", rolHierarchy{MissionName: pair[0], ParentMissionName: pair[1]}, "")
	}
	storm, _ := s.missions.Get("Storm")
	flood, _ := s.missions.Get("Flood")
	if storm.Parent != "Flood" || flood.Parent != "" {
		t.Errorf("Storm is under %q and Flood is under %q", storm.Parent, flood.Parent)
	}
}
