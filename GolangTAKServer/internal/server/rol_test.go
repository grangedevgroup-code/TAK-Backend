package server

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/memory"
	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/takproto"
)

// partnerLink connects a pretend federate and returns what is sent to it.
func partnerLink(t *testing.T, s *Server, c *Client) (rolTarget, *memory.Queue[*memory.Packet]) {
	t.Helper()
	const queued = 100
	out := memory.NewQueue[*memory.Packet](memory.Waiting, queued)
	link := &fig2Link{c: c, allowed: s.dir.Names(c.OutMask()), rolOut: out, done: make(chan struct{}), node: "partner-node"}
	s.fig2Out.Store("partner", link)
	return rolTarget{c: c, allowed: link.allowed, out: out, done: link.done, node: link.node}, out
}

func sentObjects(out *memory.Queue[*memory.Packet]) []takproto.ROL {
	var list []takproto.ROL
	for packet, ok := out.Next(); ok; packet, ok = out.Next() {
		if rol, err := takproto.UnmarshalROL(packet.Data); err == nil {
			list = append(list, rol)
		}
	}
	return list
}

func sentPrograms(out *memory.Queue[*memory.Packet]) []string {
	var list []string
	for _, rol := range sentObjects(out) {
		list = append(list, rol.Program)
	}
	return list
}

func sharedServer(t *testing.T) (*Server, *Client) {
	t.Helper()
	s := newTestServer(t, func(c *Config) { c.Federation.Enabled, c.Federation.AllowDelete = true, true })
	if _, err := s.dir.EnsureGroup("Blue", "", false); err != nil {
		t.Fatal(err)
	}
	return s, testFederate(t, s, "Blue")
}

func TestAFederatedMissionIsBuiltAndRemoved(t *testing.T) {
	s, fed := sharedServer(t)
	change := func(op, resource string, body any) { sendROL(s, fed, op, resource, body, "") }
	change("create", "mission", rolMissionMeta{Name: "Storm", Description: "coast", DefaultRoleID: 3, CreatorUID: "PHONE-9"})
	change("create", "mission", rolMissionMeta{Name: "Storm", Description: "second copy"})
	change("create", "mission", rolMissionMeta{Name: "Checks", Tool: "ExCheck"})
	storm, found := s.missions.Get("Storm")
	if !found || storm.Description != "coast" || storm.DefaultRole != RoleReadOnly || storm.Origin != "partner-node" || !slices.Equal(storm.Groups, []string{"Blue"}) {
		t.Fatalf("the mission is %+v", storm)
	}
	if _, found := s.missions.Get("Checks"); found {
		t.Error("a mission of a private tool was shared")
	}

	lat, lon, alt, expires := 47.5, -122.5, 9.0, int64(4102444800)
	plan := rolResource{Name: "plan.txt", Latitude: &lat, Longitude: &lon, Altitude: &alt, Expiration: &expires, SubmissionTime: "2026-01-02T03:04:05.000Z"}
	sendROL(s, fed, "create", "resource", plan, "plan data")
	sendROL(s, fed, "create", "resource", rolResource{Name: "forged", Hash: strings.Repeat("0", 64)}, "other data")
	files := s.res.All()
	if len(files) != 1 || files[0].Name != "plan.txt" || files[0].Lat != lat || files[0].Alt != alt || files[0].Expiration != expires || files[0].Submitted.Year() != 2026 {
		t.Fatalf("the files are %+v", files)
	}
	hash := files[0].Hash
	soon := int64(4102444000)
	change("update", "resource", rolResource{Hash: hash, Name: "route.txt", MIMEType: "text/csv", Tool: "gps", Keywords: []string{"map"}, Expiration: &soon})
	change("update", "resource", rolResource{Hash: "none"})
	change("remove", "resource", rolResource{Hash: hash})
	if res, _ := s.res.Get(files[0].UID); res.Name != "route.txt" || res.MIMEType != "text/csv" || res.Tool != "gps" || res.Expiration != soon || len(res.Keywords) != 1 {
		t.Errorf("the changed file is %+v", res)
	}

	content := rolContent{Hashes: []string{hash, hash, "bad"}, UIDs: []string{"MARK-1", ""}}
	change("update", "mission", rolMissionUpdate{MissionName: "Storm", ChangeType: "ADD_CONTENT", Content: content})
	change("update", "mission", rolMissionUpdate{MissionName: "Flood", ChangeType: "ADD_CONTENT", MissionDescription: "river", Content: rolContent{UIDs: []string{"MARK-2"}}})
	storm, _ = s.missions.Get("Storm")
	flood, _ := s.missions.Get("Flood")
	if len(storm.Contents) != 1 || len(storm.Items) != 1 || flood.Description != "river" || len(flood.Items) != 1 {
		t.Errorf("Storm has %d files and %d items, Flood is %+v", len(storm.Contents), len(storm.Items), flood)
	}
	entry := rolLogEntry{ID: "log-1", Content: "arrived", MissionNames: []string{"Storm", "none"}}
	change("update", "mission", rolLogUpdate{ID: "log-1", LogEntry: entry, Type: "ADD_UPDATE_LOG_ENTRY"})
	change("update", "mission", rolLogUpdate{ID: "log-1", LogEntry: entry, Type: "ADD_UPDATE_LOG_ENTRY"})
	entry.Content = "left"
	change("update", "mission", rolLogUpdate{ID: "log-1", LogEntry: entry, Type: "ADD_UPDATE_LOG_ENTRY"})
	change("update", "mission", rolLogUpdate{Type: "ADD_UPDATE_LOG_ENTRY"})
	change("assign", "mission", rolHierarchy{MissionName: "Storm", ParentMissionName: "Flood"})
	change("assign", "mission", rolExpiration{MissionName: "Storm", MissionExpiration: expires})
	layer := MapLayer{UID: "LAYER-1", Name: "Roads", URL: "https://tiles.example.org/{z}/{x}/{y}.png"}
	change("update", "mission", rolMapLayerUpdate{MissionName: "Storm", MapLayer: layer, Type: "ADD_MAPLAYER_TO_MISSION"})
	change("create", "data_feed", rolDataFeed{MissionName: "Storm", MissionFeedUID: "MF-1", DataFeedUID: "FEED-1", FeedName: "Buses"})
	change("update", "data_feed", rolDataFeed{MissionName: "Storm", MissionFeedUID: "MF-1", DataFeedUID: "FEED-1", FeedName: "Trains"})
	storm, _ = s.missions.Get("Storm")
	if len(storm.Logs) != 1 || storm.Logs[0].Content != "left" || storm.Parent != "Flood" || storm.Expiration != expires || len(storm.MapLayers) != 1 || len(storm.Feeds) != 1 {
		t.Errorf("the mission is %+v", storm)
	}
	if feed, _ := s.dataFeedConfig("FEED-1"); feed.Name != "Trains" || !feed.Federated {
		t.Errorf("the feed is %+v", feed)
	}

	change("delete", "data_feed", rolDataFeed{MissionName: "Storm", MissionFeedUID: "MF-1", DataFeedUID: "FEED-1"})
	change("update", "mission", rolMapLayerUpdate{MissionName: "Storm", MapLayer: layer, Type: "REMOVE_MAPLAYER_FROM_MISSION"})
	change("update", "mission", rolLogUpdate{ID: "log-1", LogEntry: entry, Type: "DELETE_LOG_ENTRY"})
	change("assign", "mission", rolHierarchy{MissionName: "Storm"})
	change("update", "mission", rolMissionUpdate{MissionName: "Storm", ChangeType: "REMOVE_CONTENT", Content: rolContent{Hashes: []string{hash, "none"}, UIDs: []string{"MARK-1", "none"}}})
	storm, _ = s.missions.Get("Storm")
	if len(storm.Feeds)+len(storm.MapLayers)+len(storm.Logs)+len(storm.Contents)+len(storm.Items) != 0 || storm.Parent != "" {
		t.Errorf("after removing everything the mission is %+v", storm)
	}
	change("delete", "mission", rolMissionMeta{Name: "Storm"})
	if _, found := s.missions.Get("Storm"); found {
		t.Error("the mission was not deleted")
	}
}

func TestUnusableFederatedChangesAreIgnored(t *testing.T) {
	s, fed := sharedServer(t)
	testMission(t, s, "Storm", "public", "Blue")
	before, _ := s.missions.Get("Storm")
	for _, program := range []string{
		"", "create", "create mission\n[];", "create mission\n{};", "delete mission\n{};", `delete mission {"name":"none"};`, `dance mission {"name":"Storm"};`,
		`update mission {"changeType":5};`, `update mission {"changeType":"ADD_CONTENT"};`, `update mission {"changeType":"OTHER","missionName":"Storm"};`,
		`update mission {"changeType":"REMOVE_CONTENT","missionName":"none"};`, `update mission {"other":1};`,
		`update mission {"mapLayer":[]};`, `update mission {"mapLayer":{"uid":"L"},"missionName":"none"};`, `update mission {"mapLayer":{"uid":"L"},"missionName":"Storm","type":"OTHER"};`,
		`update mission {"mapLayer":{"uid":"L"},"missionName":"Storm","type":"ADD_MAPLAYER_TO_MISSION"};`,
		`update mission {"missionUpdateDetailsForLogEntryType":[]};`, `assign mission {"missionExpiration":"soon"};`, `assign mission {"missionExpiration":5,"missionName":"none"};`,
		`assign mission {};`, `assign mission {"missionName":"none"};`, `assign mission {"missionName":"Storm","parentMissionName":"none"};`,
		"create resource\n[];", `create resource {"name":"empty"};`, `update resource {"hash":"` + strings.Repeat("0", 64) + `"};`,
		"create data_feed\n[];", `create data_feed {"dataFeedUid":"F","missionName":"none","missionFeedUid":"M"};`, `dance data_feed {"dataFeedUid":"F","missionName":"Storm","missionFeedUid":"M"};`,
	} {
		s.handleROL(fed, takproto.ROL{Program: program, Groups: []string{"unknown"}}, "partner-node")
	}
	if after, _ := s.missions.Get("Storm"); len(after.Changes) != len(before.Changes) || after.Parent != "" || after.Expiration != before.Expiration {
		t.Errorf("the mission changed to %+v", after)
	}
	own := takproto.ROL{Program: rolProgram("create", "mission", rolMissionMeta{Name: "Echo"}), Provenance: []takproto.Provenance{{ServerID: s.Config().NodeID}}}
	s.handleROL(fed, own, "partner-node")
	if _, err := s.UpdateConfig(func(c *Config) error { c.Federation.NoMissions = true; return nil }); err != nil {
		t.Fatal(err)
	}
	sendROL(s, fed, "create", "mission", rolMissionMeta{Name: "Echo"}, "")
	if _, found := s.missions.Get("Echo"); found {
		t.Error("a mission this server sent, or did not want, was created")
	}
}

func TestMissionChangesGoToFederates(t *testing.T) {
	s, fed := sharedServer(t)
	target, out := partnerLink(t, s, fed)
	testMission(t, s, "Storm", "public", "Blue")
	testMission(t, s, "Secret", "public", "Red")
	testMission(t, s, "Checks", exTool, "Blue")
	hash := storeTestFile(t, s, "plan", "plan data", "mia", "Blue").Hash
	if _, err := s.res.Update("plan", func(r *Resource) { r.Lat = 47.5 }); err != nil {
		t.Fatal(err)
	}
	_, err := s.missions.Update("Storm", func(m *Mission) error {
		m.Contents = []MissionContent{{UID: "plan", Hash: hash}}
		m.Items = []MissionItem{{UID: "MARK-1"}}
		m.MapLayers = []MapLayer{{UID: "LAYER-1", Name: "Roads"}}
		m.Feeds = []MissionFeed{{UID: "MF-1", DataFeedUID: "FEED-1"}, {UID: "MF-2", DataFeedUID: "gone"}}
		m.Parent = "Flood"
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.fedFeeds.Put("FEED-1", dataFeedView{UUID: "FEED-1", Name: "Buses"}); err != nil {
		t.Fatal(err)
	}
	s.rolSnapshot(t.Context(), target)
	snapshot := strings.Join(sentPrograms(out), "\n")
	for _, want := range []string{"create mission", "create resource", `"changeType":"ADD_CONTENT"`, "ADD_UPDATE_LOG_ENTRY", "ADD_MAPLAYER_TO_MISSION", "create data_feed", `"parentMissionName":"Flood"`} {
		if !strings.Contains(snapshot, want) {
			t.Errorf("the snapshot has no %s", want)
		}
	}
	if strings.Contains(snapshot, "Secret") || strings.Contains(snapshot, "Checks") {
		t.Error("the snapshot has a mission the federate may not see")
	}

	storm, _ := s.missions.Get("Storm")
	feed, _ := s.dataFeedConfig("FEED-1")
	file, _ := s.res.Get("plan")
	s.rolMissionCreated(storm)
	s.rolMissionChanged(storm, "ADD_CONTENT", "PHONE-1", &file, nil)
	s.rolMissionChanged(storm, "REMOVE_CONTENT", "PHONE-1", nil, &storm.Items[0])
	s.rolMissionChanged(storm, "OTHER", "PHONE-1", nil, nil)
	s.rolMissionLog(storm, storm.Logs[0], true)
	s.rolMissionParent(storm)
	s.rolMissionExpiration(storm)
	s.rolMissionFeed(storm, storm.Feeds[0], feed, "create")
	s.rolMissionMapLayer(storm, storm.MapLayers[0], "PHONE-1", "UPDATE_MAPLAYER")
	s.rolMissionDeleted(storm, "PHONE-1")
	const changes = 10
	if sent := sentPrograms(out); len(sent) != changes {
		t.Errorf("%d changes were sent, want %d", len(sent), changes)
	}
	private, _ := s.missions.Get("Checks")
	s.rolMissionLog(private, MissionLog{}, false)
	s.rolMissionFeed(private, MissionFeed{}, feed, "create")
	s.rolMissionMapLayer(private, MapLayer{}, "", "")
	if sent := sentPrograms(out); len(sent) != 0 {
		t.Errorf("changes to a private tool were sent as %q", sent)
	}

	full := rolTarget{c: fed, allowed: target.allowed, out: memory.NewQueue[*memory.Packet](memory.Waiting, 0), done: target.done}
	ended, cancel := context.WithCancel(t.Context())
	cancel()
	s.rolSnapshot(ended, full)
	looped := takproto.ROL{Program: "create mission", Provenance: []takproto.Provenance{{ServerID: "partner-node"}}}
	if _, ok := s.rolFor(target, looped, rolAudience{}); ok {
		t.Error("a change went back to the server it came from")
	}
	if _, ok := s.rolFor(target, takproto.ROL{MaxHops: 1, CurrentHops: 1}, rolAudience{}); ok {
		t.Error("a change went further than its hop limit")
	}
}

func TestAFederateCannotUseAnotherGroupsFeed(t *testing.T) {
	s, fed := sharedServer(t)
	hidden := dataFeedView{UUID: "RED-FEED", Name: "Red trackers", Type: "Federation", FilterGroups: []string{"Red"}}
	if _, err := s.dir.EnsureGroup("Red", "", false); err != nil {
		t.Fatal(err)
	}
	if err := s.fedFeeds.Put(hidden.UUID, hidden); err != nil {
		t.Fatal(err)
	}
	sendROL(s, fed, "create", "mission", rolMissionMeta{Name: "Storm"}, "")
	for _, op := range []string{"create", "update"} {
		sendROL(s, fed, op, "data_feed", rolDataFeed{MissionName: "Storm", MissionFeedUID: "MF-1", DataFeedUID: hidden.UUID, FeedName: "Taken"}, "")
	}
	if m, _ := s.missions.Get("Storm"); len(m.Feeds) != 0 {
		t.Errorf("the mission follows another group's feed: %+v", m.Feeds)
	}
	if f, _ := s.dataFeedConfig(hidden.UUID); f.Name != hidden.Name || !slices.Equal(f.FilterGroups, hidden.FilterGroups) {
		t.Errorf("the federate changed the feed to %+v", f)
	}
}

func TestSnapshotsCoverTheTimeAway(t *testing.T) {
	s, fed := sharedServer(t)
	target, _ := partnerLink(t, s, fed)
	storm := Mission{Name: "Storm"}
	if !s.snapshotSince(target, storm).IsZero() {
		t.Error("the snapshot is limited although catching up is off")
	}
	seen := time.Now().Add(-100 * time.Hour)
	set := func(change func(*FedDisruption)) {
		t.Helper()
		if _, err := s.UpdateConfig(func(c *Config) error {
			c.Federation.Disruption.Enabled = true
			change(&c.Federation.Disruption)
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	set(func(*FedDisruption) {})
	if !s.snapshotSince(target, storm).IsZero() {
		t.Error("a federate never seen before gets a limited snapshot")
	}
	policy := fed.fedPol()
	if _, err := s.fedSeen.Update(firstNonEmpty(policy.id, "link:"+policy.name), func(v seenFederate, _ bool) (seenFederate, bool, error) {
		v.LastDisconnected = seen
		return v, true, nil
	}); err != nil {
		t.Fatal(err)
	}
	if got := time.Since(s.snapshotSince(target, storm)); got > 49*time.Hour {
		t.Errorf("the default limit goes back %v", got)
	}
	set(func(d *FedDisruption) { d.Missions = map[string]int{"Storm": -1} })
	if got := s.snapshotSince(target, storm); got.Sub(seen).Abs() > time.Second {
		t.Errorf("an unlimited mission starts at %v, want %v", got, seen)
	}
}

func TestAParentIsSentAfterBothMissions(t *testing.T) {
	near, fed := sharedServer(t)
	target, out := partnerLink(t, near, fed)
	for _, name := range []string{"Alpha", "Zulu"} {
		testMission(t, near, name, "public", "Blue")
	}
	if _, err := near.missions.Update("Alpha", func(m *Mission) error { m.Parent = "Zulu"; return nil }); err != nil {
		t.Fatal(err)
	}
	far, link := sharedServer(t)
	near.rolSnapshot(t.Context(), target)
	for _, rol := range sentObjects(out) {
		far.handleROL(link, rol, "partner-node")
	}
	if m := sharedMission(t, far, "Alpha"); m.Parent != "Zulu" {
		t.Errorf("the other server has the parent %q", m.Parent)
	}
}
