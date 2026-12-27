package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/cot"
)

func TestRetentionRoutesRefuseBadValues(t *testing.T) {
	s := newTestServer(t, nil)
	admin := adminHeaders(t, s)
	storeTestFile(t, s, "plan-1", "plan", "boss")
	const base = "/Marti/api/retention/"
	runCalls(t, s, admin, []apiCall{
		{"PUT", base + "policy", `[`, 400, "expected a map of retention hours"},
		{"PUT", base + "policy", `{"cot":"soon"}`, 400, "cot must be a number of hours or null"},
		{"PUT", base + "policy", `{"cot":"NaN"}`, 400, "cot must be a number of hours or null"},
		{"PUT", base + "policy", `{"cot":[1]}`, 400, "cot must be a number of hours or null"},
		{"PUT", base + "policy", `{"photos":1}`, 400, "unknown retention category photos"},
		{"PUT", base + "policy", `{"missions":"47","missionpackages":"","files":"null","geochat":-4}`, 200, `"missions":48`},
		{"PUT", base + "policy", `{"files":1e300}`, 200, `"files":876000`},
		{"PUT", base + "service/schedule", `"-"`, 200, `"data":"-"`},
		{"PUT", base + "mission/none/expiry/5", "", 404, "mission not found"},
		{"PUT", base + "mission/none/expiry/soon", "", 400, "seconds since 1970"},
		{"PUT", base + "resource/plan-1/expiry/soon", "", 400, "seconds since 1970"},
		{"PUT", base + "resource/none/expiry/5", "", 404, "no such file"},
		{"PUT", base + "resource/plan-1/expiry/4102444800", "", 200, ""},
		{"POST", base + "restoremission", "soon", 400, "send the archive id"},
		{"POST", base + "restoremission?id=77", "", 400, "no archived mission"},
		{"PUT", base + "missionarchiveconfig", `[`, 400, "expected a mission archive configuration"},
		{"PUT", base + "missionarchiveconfig", `{"cronExpression":"soon"}`, 400, "error"},
		{"PUT", base + "missionarchiveconfig", `{"archiveMissionByNoContentActivity":true,"archiveMissionByNoSubscriptionActivity":true}`, 200, `"archiveMissionByNoContentActivity":true`},
	})
	if res, _ := s.res.Get("plan-1"); res.Expiration != 4102444800 {
		t.Errorf("the file expires at %d", res.Expiration)
	}
	breakStorage(t, s)
	runCalls(t, s, admin, []apiCall{
		{"PUT", base + "service/schedule", `"0 0 3 * * *"`, 500, "error"},
		{"PUT", base + "missionarchiveconfig", `{}`, 500, "error"},
		{"PUT", base + "resource/plan-1/expiry/5", "", 500, ""},
	})
}

func TestCronRefusesBadFields(t *testing.T) {
	for _, expr := range []string{"0 */0 * * * *", "0 */x * * * *", "0 9-1 * * * *", "0 x-9 * * * *", "0 1-x * * * *", "0 70 * * * *"} {
		if _, err := parseCron(expr); err == nil {
			t.Errorf("%q was accepted", expr)
		}
	}
	spec, err := parseCron("0 5/20 1 1 * MON")
	if err != nil {
		t.Fatal(err)
	}
	if !spec.min.has(45) || spec.min.has(4) {
		t.Errorf("minutes are %v", spec.min.vals)
	}
}

func TestVeryLongRetentionKeepsEverything(t *testing.T) {
	s := newTestServer(t, func(c *Config) {
		c.Retention.FileDays, c.Retention.MissionDays = math.MaxInt32, math.MaxInt32
		c.Retention.Archive.AfterNoActivityDays, c.Retention.Archive.RemoveAfterDays = 1e300, 1e300
	})
	if _, err := s.UpdateConfig(func(*Config) error { return nil }); err != nil {
		t.Fatal(err)
	}
	storeTestFile(t, s, "plan-1", "plan", "boss")
	_, fileErr := s.res.Update("plan-1", func(r *Resource) { r.Submitted = time.Now() })
	testMission(t, s, "Storm", "public", "Red")
	testMission(t, s, "Flood", "public", "Red")
	_, missionErr := s.missions.Update("Storm", func(m *Mission) error { m.Created = time.Now(); return nil })
	if err := errors.Join(fileErr, missionErr); err != nil {
		t.Fatal(err)
	}
	flood, _ := s.missions.Get("Flood")
	if err := s.archiveMission(flood); err != nil {
		t.Fatal(err)
	}
	s.expireResources()
	s.expireMissions()
	if err := s.runMissionArchive(); err != nil {
		t.Fatal(err)
	}
	_, hasFile := s.res.Get("plan-1")
	_, hasMission := s.missions.Get("Storm")
	if !hasFile || !hasMission || s.archive.db.Len() != 1 {
		t.Errorf("file kept %v, mission kept %v, archived %d", hasFile, hasMission, s.archive.db.Len())
	}
}

func TestArchivedMissionComesBackWhole(t *testing.T) {
	s := newTestServer(t, func(c *Config) {
		c.Retention.Archive = MissionArchiveConfig{AfterNoActivityDays: 1, RemoveAfterDays: 1, ByNoSubscriptionActivity: true}
		c.Retention.FileDays = 1
	})
	old := time.Now().Add(-48 * time.Hour).UTC()
	hash := storeTestFile(t, s, "plan-1", "plan", "boss").Hash
	if _, err := s.res.Update("plan-1", func(r *Resource) { r.Submitted = old }); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"Storm", "exchecktemplates"} {
		testMission(t, s, name, "public", "Red")
	}
	_, err := s.missions.Update("Storm", func(m *Mission) error {
		m.Created = old
		m.Subs = []MissionSub{{ClientUID: "PHONE-1", Created: old.Add(time.Hour)}}
		m.Contents = []MissionContent{{Hash: hash}}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.missions.SetCoT("Storm", "MARK-1", []byte("<event/>")); err != nil {
		t.Fatal(err)
	}
	if err := s.runMissionArchive(); err != nil {
		t.Fatal(err)
	}
	if _, live := s.missions.Get("Storm"); live || s.archive.db.Len() != 1 {
		t.Fatalf("live %v, archived %d", live, s.archive.db.Len())
	}
	if _, found := s.missions.CoT("Storm", "MARK-1"); found {
		t.Error("the archived mission left its map item behind")
	}
	s.expireResources()
	if _, found := s.res.Get("plan-1"); !found {
		t.Error("the file of an archived mission was removed")
	}

	testMission(t, s, "Storm", "public", "Red")
	if _, err := s.restoreMission(1); err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Errorf("restoring over a live mission gave %v", err)
	}
	if err := s.missions.db.Delete(s.missions.key("Storm")); err != nil {
		t.Fatal(err)
	}
	if _, err := s.restoreMission(1); err != nil {
		t.Fatal(err)
	}
	if xml, _ := s.missions.CoT("Storm", "MARK-1"); xml != "<event/>" {
		t.Errorf("the map item came back as %q", xml)
	}
	if err := s.runMissionArchive(); err != nil {
		t.Fatal(err)
	}
	if _, live := s.missions.Get("Storm"); !live {
		t.Error("a restored mission was archived again at once")
	}

	if err := s.archive.db.Put("9", ArchivedMission{ID: 9, Name: "Ancient", ArchivedAt: old, Mission: json.RawMessage(`{}`)}); err != nil {
		t.Fatal(err)
	}
	if err := s.runMissionArchive(); err != nil || s.archive.db.Len() != 0 {
		t.Errorf("old archive entries left %d, error %v", s.archive.db.Len(), err)
	}
}

func TestArchiveFailuresLoseNothing(t *testing.T) {
	s := newTestServer(t, func(c *Config) { c.Retention.Archive.RemoveAfterDays = 1 })
	testMission(t, s, "Storm", "public", "Red")
	storm, _ := s.missions.Get("Storm")
	if err := s.archive.db.Put("3", ArchivedMission{ID: 3, Name: "Broken", Mission: json.RawMessage(`[]`), ArchivedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.restoreMission(3); err == nil {
		t.Error("an unreadable archive entry was restored")
	}
	if err := s.archive.db.Put("4", ArchivedMission{ID: 4, Name: "Flood", Mission: json.RawMessage(`{"name":"Flood"}`), CoT: map[string]string{"a": "b"}}); err != nil {
		t.Fatal(err)
	}
	breakStorage(t, s)
	if _, err := s.restoreMission(4); err == nil || s.archive.db.Len() != 2 {
		t.Errorf("a failed restore gave %v and left %d archive entries", err, s.archive.db.Len())
	}
	if err := s.archiveMission(storm); err == nil || !strings.Contains(err.Error(), "could not be removed from the live list") {
		t.Errorf("archiving without storage gave %v", err)
	}
	s.archive.db.Close()
	if err := s.archiveMission(storm); err == nil {
		t.Error("archiving into a closed archive succeeded")
	}
	if err := s.runMissionArchive(); err == nil {
		t.Error("removing old entries from a closed archive succeeded")
	}
}

func TestChatRetentionRemovesOnlyChat(t *testing.T) {
	s := newTestServer(t, nil)
	line := func(kind string) string {
		b, err := json.Marshal(historyLine{Y: kind})
		if err != nil {
			t.Fatal(err)
		}
		return string(b) + "\n"
	}
	write := func(day, text string) string {
		path := filepath.Join(s.history.dir, day+".jsonl")
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	mixed := write("2020-01-02", line("b-t-f")+line("a-f-G")+line("b-t-f-d"))
	plain := write("2020-01-03", line("a-f-G"))
	write("2020-01-04", strings.Repeat("x", 17<<20))
	write("notes", line("b-t-f"))
	if n := s.purgeGeoChat(0); n != 0 {
		t.Errorf("chat retention that is off removed %d lines", n)
	}
	if n := s.purgeGeoChat(5); n != 2 {
		t.Errorf("removed %d lines, want 2", n)
	}
	if n := s.purgeGeoChat(5); n != 0 {
		t.Errorf("a second run removed %d lines", n)
	}
	for _, path := range []string{mixed, plain} {
		if data, _ := os.ReadFile(path); string(data) != line("a-f-G") {
			t.Errorf("%s holds %q", filepath.Base(path), data)
		}
	}
	if _, err := rewriteWithout(filepath.Join(s.history.dir, "none"), nil); err == nil {
		t.Error("a missing file was rewritten")
	}
}

func TestClientLogs(t *testing.T) {
	s, mail := emailServer(t, func(c *EmailConfig) {
		c.LogAlertsEnabled, c.LogAlertsTo, c.LogAlertsExtensions = true, []string{"ops@example.org"}, []string{"txt"}
	})
	admin := adminHeaders(t, s)
	member := addMember(t, s, "mia", "Red")
	zipped, err := buildZip([]zipEntry{{Name: "MANIFEST/manifest.xml", Data: []byte("skip")}, {Name: "logs/crash.txt", Data: []byte("stack trace")}, {Name: "logs/device.bin", Data: []byte("dump")}})
	if err != nil {
		t.Fatal(err)
	}
	status, body := doReq(t, http.DefaultClient, "POST", plainURL(s, "/Marti/ErrorLog?uid=PHONE-1&callsign=Mia&platform=ATAK"), bytes.NewReader(zipped), member)
	if status != http.StatusOK {
		t.Fatalf("upload: %d %s", status, body)
	}
	if msg := mail.last(t); !strings.Contains(msg, "crash.txt") || !strings.Contains(msg, "stack trace") {
		t.Errorf("the alert says %q", msg)
	}
	runCalls(t, s, member, []apiCall{
		{"POST", "/Marti/ErrorLog", "text", 400, "uid is required"},
		{"POST", "/Marti/ErrorLog?uid=PHONE-1", "", 400, "no logs"},
		{"POST", "/Marti/ErrorLog?uid=PHONE-2&callsign=Kai&platform=WinTAK", "cGxhaW4gdGV4dA==", 200, ""},
		{"GET", "/Marti/ErrorLog", "", 403, ""},
	})
	runCalls(t, s, admin, []apiCall{
		{"GET", "/api/client-logs?platform=wintak&callsign=kai&uid=PHONE-2", "", 200, `"uid":"PHONE-2"`},
		{"GET", "/api/client-logs?platform=iTAK", "", 200, "[]"},
		{"GET", "/api/client-logs?callsign=nobody", "", 200, "[]"},
		{"GET", "/api/client-logs?uid=nobody", "", 200, "[]"},
		{"GET", "/api/client-logs/1", "", 200, "stack trace"},
		{"GET", "/api/client-logs/3", "", 200, "plain text"},
		{"GET", "/api/client-logs/99", "", 404, "no such log"},
		{"GET", "/Marti/ErrorLog?id=ALL", "", 200, "_crash.txt"},
		{"DELETE", "/Marti/ErrorLog", "", 400, "id is required"},
		{"DELETE", "/api/client-logs/3", "", 200, `"deleted":1`},
	})
	first, _ := s.clientLogs.Get("1")
	s.clientLogs.blobs.Delete(first.Hash)
	runCalls(t, s, admin, []apiCall{{"GET", "/api/client-logs/1", "", 404, "log content missing"}})
}

func TestClientLogsSentTogetherAreAllKept(t *testing.T) {
	s := newTestServer(t, nil)
	const senders = 20
	var wg sync.WaitGroup
	for i := range senders {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := s.clientLogs.add(&ClientLog{UID: strconv.Itoa(i)}); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if n := s.clientLogs.Len(); n != senders {
		t.Errorf("kept %d of %d logs", n, senders)
	}
}

func TestOldClientLogsMakeRoom(t *testing.T) {
	s := newTestServer(t, nil)
	hash, err := s.clientLogs.blobs.PutBytes([]byte("same"))
	if err != nil {
		t.Fatal(err)
	}
	const extra = 2
	for i := 1; i <= maxClientLogs+extra; i++ {
		if err := s.clientLogs.Put(strconv.Itoa(i), ClientLog{ID: int64(i), Hash: hash}); err != nil {
			t.Fatal(err)
		}
	}
	s.trimClientLogs()
	_, oldest := s.clientLogs.Get("1")
	_, kept := s.clientLogs.Get("3")
	if oldest || !kept || s.clientLogs.Len() != maxClientLogs {
		t.Errorf("oldest kept %v, third kept %v, %d logs", oldest, kept, s.clientLogs.Len())
	}
	if _, err := s.clientLogs.blobs.Read(hash); err != nil {
		t.Errorf("the shared content went with the old logs: %v", err)
	}
}

func TestUserManagementRefusesBadRequests(t *testing.T) {
	s := newTestServer(t, nil)
	admin := adminHeaders(t, s)
	addMember(t, s, "mia", "Red")
	const base = "/Marti/api/user-management/api/"
	tooMany := fmt.Sprintf(`{"usernameExpression":"u[N]","startN":1,"endN":%d}`, maxNewUsers+1)
	runCalls(t, s, admin, []apiCall{
		{"POST", base + "new-user", `[`, 400, "error"},
		{"POST", base + "new-user", `{"username":"mia","password":"long-enough"}`, 400, "error"},
		{"POST", base + "new-user", `{"username":"kai","password":"long-enough"}`, 200, ""},
		{"POST", base + "new-users", `[`, 400, "error"},
		{"POST", base + "new-users", `{"usernameExpression":"team"}`, 400, "must contain [N]"},
		{"POST", base + "new-users", tooMany, 400, "1 to 1000 users"},
		{"POST", base + "new-users", `{"usernameExpression":"u[N]","startN":5,"endN":4}`, 400, "1 to 1000 users"},
		{"POST", base + "new-users", `{"usernameExpression":"bad name [N]","startN":1,"endN":2}`, 400, "no new user was created"},
		{"GET", base + "get-groups-for-user/nobody", "", 404, "user not found"},
		{"PUT", base + "change-user-password", `[`, 400, "error"},
		{"PUT", base + "change-user-password", `{"username":"mia","password":"short"}`, 400, "error"},
		{"PUT", base + "update-groups", `[`, 400, "error"},
		{"PUT", base + "update-groups", `{"username":"mia","groupList":["bad\u0000group"]}`, 400, "error"},
		{"PUT", base + "update-groups", `{"username":"nobody","groupList":["Red"]}`, 400, "error"},
		{"PUT", base + "update-groups", `{"username":"mia","groupListIN":["Blue"],"groupListOUT":["Green"]}`, 200, ""},
		{"GET", base + "users-in-group/Green", "", 200, `"usersInGroupOUT":["mia"]`},
		{"PUT", base + "update-group-users", `{}`, 400, "expected groupname"},
		{"PUT", base + "update-group-users", `{"groupname":"bad\u0000group"}`, 400, "error"},
		{"DELETE", base + "delete-user/boss", "", 400, "your own account"},
		{"DELETE", base + "delete-user/nobody", "", 404, "error"},
		{"GET", base + "nothing", "", 404, ""},
	})
}

func TestFileDetailsChangeOnlyForTheirOwner(t *testing.T) {
	s := newTestServer(t, nil)
	owner := addMember(t, s, "mia", "Red")
	reader := addMember(t, s, "kai", "Red")
	outsider := addMember(t, s, "zoe", "Blue")
	hash := storeTestFile(t, s, "", "plan", "mia", "Red").Hash
	details, one := "/Marti/api/files/"+hash+"/metadata", "/Marti/api/sync/metadata/"+hash+"/"
	runCalls(t, s, reader, []apiCall{
		{"PUT", details, "", 403, ""}, {"PUT", one + "tool", "x", 403, ""},
		{"GET", "/Marti/api/resources/" + hash, "", 200, hash},
	})
	runCalls(t, s, outsider, []apiCall{
		{"PUT", details, "", 404, ""}, {"PUT", one + "tool", "x", 404, ""},
		{"GET", "/Marti/api/resources/" + hash, "", 404, "not found"},
	})
	runCalls(t, s, owner, []apiCall{
		{"PUT", details + "?expiration=soon", "", 400, "expiration must be"},
		{"PUT", details + "?keywords=a,b&expiration=4102444800", "", 200, ""},
		{"PUT", one + "color", "red", 400, "unknown metadata field color"},
		{"PUT", one + "tool", `"gps"`, 200, ""}, {"PUT", one + "name", "route.txt", 200, ""},
		{"PUT", one + "mimetype", "text/csv", 200, ""}, {"PUT", one + "creatoruid", "PHONE-1", 200, ""},
		{"PUT", one + "latitude", "47.5", 200, ""}, {"PUT", one + "longitude", "-122.5", 200, ""}, {"PUT", one + "altitude", "9", 200, ""},
	})
	res, _ := s.visibleFile(&Identity{Admin: true}, hash)
	if res.Name != "route.txt" || res.Tool != "gps" || res.MIMEType != "text/csv" || res.CreatorUID != "PHONE-1" || res.Lat != 47.5 || res.Lon != -122.5 || res.Alt != 9 {
		t.Errorf("the details are %+v", res)
	}
	if strings.Join(res.Keywords, ",") != "a,b" || res.Expiration != 4102444800 {
		t.Errorf("keywords %v, expires %d", res.Keywords, res.Expiration)
	}
	runCalls(t, s, owner, []apiCall{{"PUT", details + "?keywords=", "", 200, ""}, {"PUT", one + "keywords", `["c","d"]`, 200, ""}, {"PUT", one + "submitter", "kai", 200, ""}})
	runCalls(t, s, reader, []apiCall{{"PUT", details + "?user=mia", "", 200, ""}})
	breakStorage(t, s)
	runCalls(t, s, owner, []apiCall{{"PUT", one + "tool", "x", 500, ""}, {"PUT", details + "?user=zoe", "", 500, ""}})
}

func TestTAKServerInformationPages(t *testing.T) {
	s := newTestServer(t, nil)
	admin := adminHeaders(t, s)
	member := addMember(t, s, "mia", "Red")
	outsider := addMember(t, s, "zoe", "Blue")
	c := signedInDevice(t, s, "mia", "PHONE-1", "Mia")
	event := cot.New("PHONE-1", "a-f-G-U-C", "m-g", time.Minute)
	event.Point.Lat = 47.25
	s.hub.Publish(NewMessage(event, c, c.InMask()))
	waitFor(t, "the stored event", 5*time.Second, func() bool { return s.hub.CachedEvent("PHONE-1", anyMessage) != nil })
	runCalls(t, s, member, []apiCall{
		{"GET", "/Marti/api/version/config", "", 200, "ServerConfig"}, {"GET", "/Marti/api/version/info", "", 200, "ServerVersion"},
		{"GET", "/Marti/api/security/isSecure", "", 200, "false"}, {"GET", "/Marti/api/ver", "", 200, ""},
		{"GET", "/Marti/api/util/isLdapAdmin", "", 200, "false"}, {"GET", "/Marti/GetTime", "", 200, "iso"},
		{"GET", "/Marti/api/users/all", "", 200, "PHONE-1"}, {"GET", "/Marti/api/users/PHONE-1", "", 200, "ROLE_USER"},
		{"GET", "/Marti/api/cot?uid=PHONE-1", "", 200, "47.25"}, {"POST", "/Marti/api/cot", `["PHONE-1"]`, 200, "47.25"},
		{"POST", "/Marti/api/cot", `{`, 400, "JSON list"}, {"GET", "/Marti/api/cot", "", 200, "event"},
		{"GET", "/Marti/GetCotData", "", 400, "must be specified"}, {"GET", "/Marti/GetCotData?uid=none", "", 404, "no event"},
		{"GET", "/Marti/GetCotData?uid=PHONE-1", "", 200, `"lat":47.25`}, {"GET", "/Marti/GetCotData?uid=PHONE-1&xml=1", "", 200, "<event"},
	})
	runCalls(t, s, outsider, []apiCall{
		{"GET", "/Marti/api/users/PHONE-1", "", 404, "no such connection"}, {"GET", "/Marti/GetCotData?uid=PHONE-1", "", 404, "no event"},
	})
	if _, body := doReq(t, http.DefaultClient, "GET", plainURL(s, "/Marti/api/users/all"), nil, outsider); strings.Contains(string(body), "PHONE-1") {
		t.Errorf("another group sees the device: %s", body)
	}
	runCalls(t, s, admin, []apiCall{
		{"GET", "/Marti/api/groups/members?groupNameFilter=re", "", 200, `"Red":["mia"]`}, {"GET", "/Marti/api/groups/members", "", 200, `"Blue":["zoe"]`},
	})
}
