package server

import (
	"archive/zip"
	"bytes"
	"mime/multipart"
	"net/http"
	"strings"
	"testing"

	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/xmltree"
)

const csvTemplate = "options,Step,Owner,Notes,Extra\n" +
	"format,type=LongString|width=200|bgcolor=red|textcolor=white|editable=true|ignored,width=50,,\n" +
	"break=TRUE|bgcolor=blue|ignored,Phase one,,,\n" +
	",Check radios,Ann,bring spares,x\n" +
	"\n" +
	",Check fuel\n"

func TestChecklistTemplateFromCSV(t *testing.T) {
	cl, err := parseCSVTemplate([]byte(strings.ReplaceAll(csvTemplate, "\n", "\r\n")))
	if err != nil {
		t.Fatal(err)
	}
	cols := cl.Child("checklistColumns").All("checklistColumn")
	if len(cols) != 3 {
		t.Fatalf("got %d columns, want Step, Owner and Extra", len(cols))
	}
	for name, want := range map[string]string{
		"columnName": "Step", "columnType": "LongString", "columnWidth": "200",
		"columnBgColor": "red", "columnTextColor": "white", "columnEditable": "true",
	} {
		if got := childText(cols[0], name); got != want {
			t.Errorf("%s: got %q, want %q", name, got, want)
		}
	}
	if got := childText(cols[1], "columnType"); got != "ShortString" {
		t.Errorf("a column without a type got %q", got)
	}
	tasks := cl.Child("checklistTasks").All("checklistTask")
	if len(tasks) != 3 {
		t.Fatalf("got %d tasks, want 3", len(tasks))
	}
	if childText(tasks[0], "lineBreak") != "true" || childText(tasks[0], "bgColor") != "blue" {
		t.Errorf("task options were lost: %s", tasks[0])
	}
	if childText(tasks[1], "notes") != "bring spares" || childText(tasks[1], "status") != "Pending" {
		t.Errorf("notes or status were lost: %s", tasks[1])
	}
	if values := tasks[2].All("value"); len(values) != 3 || values[0].Text != "Check fuel" || values[1].Text != " " {
		t.Errorf("a short row was read as %s", tasks[2])
	}
	if _, err := parseCSVTemplate([]byte("a,b\nc,d\n")); err == nil {
		t.Error("a template without tasks was accepted")
	}
}

func startedUID(t *testing.T, body string) string {
	t.Helper()
	cl, err := xmltree.Parse([]byte(body))
	if err != nil {
		t.Fatalf("%v: %s", err, body)
	}
	return childText(cl.Child("checklistDetails"), "uid")
}

func TestChecklistFromTemplateToFinish(t *testing.T) {
	s := newTestServer(t, nil)
	alice := missionCaller(t, s, "alice")
	st, template := alice("POST", "/Marti/api/excheck/template?clientUid=A&name=Patrol&description=Daily&callsign=ALPHA", csvTemplate, "")
	if st != http.StatusOK {
		t.Fatalf("template: %d %s", st, template)
	}
	if st, b := alice("GET", "/Marti/api/excheck/template/"+template, "", ""); st != http.StatusOK || !strings.Contains(b, "<creatorCallsign>ALPHA</creatorCallsign>") {
		t.Fatalf("read the template: %d %s", st, b)
	}
	st, started := alice("POST", "/Marti/api/excheck/"+template+"/start?clientUid=A&callsign=ALPHA&name=Morning&startTime=2026-12-01T00:00:00Z&defaultRole=MISSION_READONLY_SUBSCRIBER", "", "")
	if st != http.StatusOK || !strings.Contains(started, "<startTime>2026-12-01T00:00:00Z</startTime>") {
		t.Fatalf("start: %d %s", st, started)
	}
	uid := startedUID(t, started)
	if m, _ := s.missions.Get(uid); m.DefaultRole != RoleReadOnly {
		t.Errorf("default role %q", m.DefaultRole)
	}
	if _, b := alice("GET", "/Marti/api/excheck/checklist/active", "", ""); !strings.Contains(b, "<name>Morning</name>") {
		t.Errorf("active checklists: %s", b)
	}
	if _, b := alice("GET", "/Marti/api/excheck/checklist/"+uid+"/status", "", ""); !strings.Contains(b, "Progress : 0/2") {
		t.Errorf("a line break counts as a task: %s", b)
	}

	alice("PUT", "/Marti/api/missions/ops?creatorUid=A", "", "")
	link := "/Marti/api/excheck/checklist/" + uid + "/mission/ops?clientUid=A"
	for range 2 {
		if st, b := alice("PUT", link, "", ""); st != http.StatusOK {
			t.Fatalf("link: %d %s", st, b)
		}
	}
	if ops, _ := s.missions.Get("ops"); len(ops.ExternalData) != 1 {
		t.Fatalf("linking twice gave %d entries", len(ops.ExternalData))
	}

	cl, _ := xmltree.Parse([]byte(started))
	task := cl.Child("checklistTasks").All("checklistTask")[1]
	taskPath := "/Marti/api/excheck/checklist/" + uid + "/task/" + childText(task, "uid") + "?clientUid=A"
	setChildText(task, "status", "Complete")
	if st, b := alice("PUT", taskPath, task.String(), ""); st != http.StatusOK {
		t.Fatalf("complete a task: %d %s", st, b)
	}
	ops, _ := s.missions.Get("ops")
	if notes := ops.ExternalData[0]["notes"]; notes != "A completed Morning; Check radios" {
		t.Errorf("the linked mission says %q", notes)
	}
	if _, b := alice("GET", "/Marti/api/excheck/checklist/"+uid+"/status", "", ""); !strings.Contains(b, "Progress : 1/2") {
		t.Errorf("progress: %s", b)
	}
	if st, b := alice("GET", taskPath, "", ""); st != http.StatusOK || !strings.Contains(b, "Complete") {
		t.Errorf("read a task: %d %s", st, b)
	}
	added := "/Marti/api/excheck/checklist/" + uid + "/task/added?clientUid=A"
	if st, b := alice("PUT", added, "<checklistTask><uid>added</uid></checklistTask>", ""); st != http.StatusCreated {
		t.Errorf("add a task: %d %s", st, b)
	}
	if st, _ := alice("DELETE", added, "", ""); st != http.StatusOK {
		t.Errorf("remove a task: %d", st)
	}
	for _, method := range []string{"GET", "DELETE"} {
		if st, _ := alice(method, added, "", ""); st != http.StatusNotFound {
			t.Errorf("%s of a removed task: %d", method, st)
		}
	}
	if st, _ := alice("DELETE", link, "", ""); st != http.StatusOK {
		t.Errorf("unlink: %d", st)
	}
	if ops, _ := s.missions.Get("ops"); len(ops.ExternalData) != 0 {
		t.Error("unlinking left the checklist in the mission")
	}
	if st, _ := alice("DELETE", "/Marti/api/excheck/checklist/"+uid, "", ""); st != http.StatusOK {
		t.Errorf("stop: %d", st)
	}
	if st, _ := alice("GET", "/Marti/api/excheck/checklist/"+uid, "", ""); st != http.StatusNotFound {
		t.Errorf("a stopped checklist answers %d", st)
	}
}

func TestSavingAChecklistAgainUpdatesIt(t *testing.T) {
	s := newTestServer(t, nil)
	alice := missionCaller(t, s, "alice")
	alice("POST", "/Marti/api/excheck/checklist?clientUid=A", checklistXML("list", "one", "First"), "")
	again := strings.Replace(checklistXML("list", "one", "Second"), "</checklistTasks>", "<checklistTask><value>New</value></checklistTask></checklistTasks>", 1)
	if st, b := alice("POST", "/Marti/api/excheck/checklist?clientUid=A", again, ""); st != http.StatusOK || b != "list" {
		t.Fatalf("save again: %d %s", st, b)
	}
	_, b := alice("GET", "/Marti/api/excheck/checklist/list", "", "")
	if strings.Contains(b, "First") || strings.Count(b, "<checklistTask>") != 2 {
		t.Errorf("the saved checklist is %s", b)
	}
	if st, b := alice("POST", "/Marti/api/excheck/checklist", "<checklist/>", ""); st != http.StatusOK || b == "" {
		t.Errorf("a checklist without details: %d %s", st, b)
	}
	s.missions.db.Put("plain", Mission{Name: "plain"})
	if st, _ := alice("POST", "/Marti/api/excheck/checklist", checklistXML("plain", "x", "X"), ""); st != http.StatusForbidden {
		t.Errorf("a checklist took over a mission: %d", st)
	}
}

func TestTemplateTasksCanBeEdited(t *testing.T) {
	s := newTestServer(t, nil)
	alice, bob := missionCaller(t, s, "alice"), missionCaller(t, s, "bob")
	alice("POST", "/Marti/api/excheck/template?clientUid=A", "<checklist><checklistDetails><uid>tpl</uid></checklistDetails></checklist>", "")
	task := "/Marti/api/excheck/template/tpl/task/one"
	body := "<checklistTask><uid>one</uid><value>%</value></checklistTask>"
	steps := []struct {
		method, body string
		status       int
	}{
		{"GET", "", http.StatusNotFound},
		{"DELETE", "", http.StatusNotFound},
		{"PUT", strings.Replace(body, "%", "first", 1), http.StatusCreated},
		{"PUT", strings.Replace(body, "%", "second", 1), http.StatusOK},
		{"PUT", "<checklistTask><uid>two</uid></checklistTask>", http.StatusBadRequest},
		{"PUT", "not xml", http.StatusBadRequest},
		{"GET", "", http.StatusOK},
	}
	for _, step := range steps {
		if st, b := alice(step.method, task, step.body, ""); st != step.status {
			t.Errorf("%s %s: got %d %s, want %d", step.method, step.body, st, b, step.status)
		}
	}
	if st, _ := bob("DELETE", task, "", ""); st != http.StatusForbidden {
		t.Errorf("another user deleted a task: %d", st)
	}
	if st, _ := bob("DELETE", "/Marti/api/excheck/template/tpl", "", ""); st != http.StatusForbidden {
		t.Errorf("another user deleted the template: %d", st)
	}
	if _, b := alice("GET", task, "", ""); !strings.Contains(b, "second") {
		t.Errorf("the task is %s", b)
	}
	if st, _ := alice("DELETE", task, "", ""); st != http.StatusOK {
		t.Errorf("delete a task: %d", st)
	}
	if st, b := alice("GET", "/Marti/api/missions/exchecktemplates", "", ""); st != http.StatusOK || !strings.Contains(b, "tpl") {
		t.Errorf("the template list: %d %s", st, b)
	}
	for _, want := range []int{http.StatusOK, http.StatusNotFound} {
		if st, _ := alice("DELETE", "/Marti/api/excheck/template/tpl", "", ""); st != want {
			t.Errorf("delete the template: got %d, want %d", st, want)
		}
	}
}

func TestBadChecklistRequestsAreRefused(t *testing.T) {
	s := newTestServer(t, nil)
	alice, bob := missionCaller(t, s, "alice"), missionCaller(t, s, "bob")
	alice("POST", "/Marti/api/excheck/checklist?clientUid=A&defaultRole=MISSION_READONLY_SUBSCRIBER", checklistXML("list", "one", "First"), "")
	alice("PUT", "/Marti/api/missions/ops?creatorUid=A", "", "")
	alice("PUT", "/Marti/api/missions/hollow?creatorUid=A&tool=ExCheck", "", "")
	cases := []struct {
		call               func(method, path, body, bearer string) (int, string)
		method, path, body string
		status             int
	}{
		{alice, "POST", "template", "<other/>", http.StatusBadRequest},
		{alice, "POST", "template", "one line", http.StatusBadRequest},
		{alice, "GET", "template/none", "", http.StatusNotFound},
		{alice, "DELETE", "template/none", "", http.StatusNotFound},
		{alice, "DELETE", "template/one", "", http.StatusNotFound},
		{alice, "GET", "template/none/task/one", "", http.StatusNotFound},
		{alice, "POST", "none/start", "", http.StatusNotFound},
		{alice, "POST", "none/stop", "", http.StatusNotFound},
		{alice, "POST", "checklist", "<other/>", http.StatusBadRequest},
		{alice, "GET", "checklist/ops", "", http.StatusNotFound},
		{alice, "GET", "checklist/hollow", "", http.StatusNotFound},
		{alice, "GET", "checklist/hollow/status", "", http.StatusNotFound},
		{alice, "PUT", "checklist/hollow/mission/ops", "", http.StatusNotFound},
		{alice, "PUT", "checklist/list/mission/none", "", http.StatusNotFound},
		{alice, "PUT", "checklist/none/mission/ops", "", http.StatusNotFound},
		{alice, "GET", "checklist/none/status", "", http.StatusNotFound},
		{alice, "GET", "checklist/none/task/one", "", http.StatusNotFound},
		{alice, "PUT", "checklist/list/task/one", "<checklistTask/>", http.StatusBadRequest},
		{alice, "PUT", "checklist/list/task/list", "<checklistTask><uid>list</uid></checklistTask>", http.StatusNotFound},
		{alice, "DELETE", "checklist/list/task/list", "", http.StatusNotFound},
		{bob, "PUT", "checklist/list/mission/ops", "", http.StatusForbidden},
		{bob, "PUT", "checklist/list/task/one", "<checklistTask><uid>one</uid></checklistTask>", http.StatusForbidden},
		{bob, "POST", "list/stop", "", http.StatusForbidden},
		{bob, "POST", "checklist", checklistXML("list", "one", "Forged"), http.StatusForbidden},
	}
	for _, c := range cases {
		if st, b := c.call(c.method, "/Marti/api/excheck/"+c.path, c.body, ""); st != c.status {
			t.Errorf("%s %s %s: got %d %s, want %d", c.method, c.path, c.body, st, b, c.status)
		}
	}
}

func TestTemplateUploadedAsAForm(t *testing.T) {
	s := newTestServer(t, nil)
	var form bytes.Buffer
	mw := multipart.NewWriter(&form)
	part, _ := mw.CreateFormFile("assetfile", "patrol.csv")
	part.Write([]byte(csvTemplate))
	mw.Close()
	headers := adminHeaders(t, s)
	headers["Content-Type"] = mw.FormDataContentType()
	if st, b := doReq(t, http.DefaultClient, "POST", plainURL(s, "/Marti/api/excheck/template?name=Form"), &form, headers); st != http.StatusOK {
		t.Fatalf("%d %s", st, b)
	}
	if st, b := doReq(t, http.DefaultClient, "POST", plainURL(s, "/Marti/api/excheck/template"), strings.NewReader("broken"), headers); st != http.StatusBadRequest {
		t.Errorf("a broken form: %d %s", st, b)
	}
}

func reportZip(t *testing.T, name, xml string) string {
	t.Helper()
	var b bytes.Buffer
	zw := zip.NewWriter(&b)
	w, err := zw.Create(name)
	if err != nil {
		t.Fatal(err)
	}
	w.Write([]byte(xml))
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

func TestReportsAreFiledSearchedAndDeleted(t *testing.T) {
	s := newTestServer(t, nil)
	alice, bob := missionCaller(t, s, "alice"), missionCaller(t, s, "bob")
	report := `<report id="%" type="Fire" title="Title %" userCallsign="ALPHA" userDescription="smoke" dateTime="2026-12-0%T00:00:00Z" location="POINT(-122.5 47.%)" tags="north"/>`
	for _, id := range []string{"1", "2"} {
		if st, b := alice("POST", "/Marti/api/citrap?clientUid=A", reportZip(t, "Report.xml", strings.ReplaceAll(report, "%", id)), ""); st != http.StatusCreated {
			t.Fatalf("file a report: %d %s", st, b)
		}
	}
	searches := map[string]string{
		"":                               "21",
		"maxReportCount=1":               "2",
		"keywords=TITLE+1":               "1",
		"type=fire&callsign=alpha":       "21",
		"type=flood":                     "",
		"startTime=2026-12-01T12:00:00Z": "2",
		"endTime=2026-12-01T12:00:00Z":   "1",
		"bbox=-123,47.15,-122,48":        "2",
	}
	for query, want := range searches {
		_, b := alice("GET", "/Marti/api/citrap?"+query, "", "")
		got := ""
		for _, id := range []string{"2", "1"} {
			if strings.Contains(b, `"id":"`+id+`"`) {
				got += id
			}
		}
		if got != want {
			t.Errorf("search %q found %q, want %q", query, got, want)
		}
	}
	changed := reportZip(t, "report.xml", strings.ReplaceAll(strings.Replace(report, "Fire", "Flood", 1), "%", "1"))
	s.missions.db.Put("ops", Mission{Name: "ops"})
	steps := []struct {
		call               func(method, path, body, bearer string) (int, string)
		method, path, body string
		status             int
	}{
		{bob, "PUT", "/1", changed, http.StatusForbidden},
		{alice, "PUT", "/1", changed, http.StatusCreated},
		{alice, "PUT", "/ops", changed, http.StatusConflict},
		{alice, "POST", "", "not a zip", http.StatusBadRequest},
		{alice, "POST", "", reportZip(t, "other.xml", "<report/>"), http.StatusBadRequest},
		{alice, "POST", "", reportZip(t, "report.xml", "<other/>"), http.StatusBadRequest},
		{alice, "GET", "/1", "", http.StatusOK},
		{alice, "GET", "/none", "", http.StatusNotFound},
		{alice, "POST", "/1/attachment?clientUid=A&filename=photo.jpg", "photo", http.StatusOK},
		{alice, "POST", "/none/attachment", "photo", http.StatusNotFound},
		{alice, "POST", "/attachment?filename=photo.jpg", "second photo", http.StatusOK},
		{bob, "DELETE", "/1", "", http.StatusForbidden},
		{alice, "DELETE", "/1", "", http.StatusOK},
		{alice, "DELETE", "/1", "", http.StatusNotFound},
	}
	for _, c := range steps {
		if st, b := c.call(c.method, "/Marti/api/citrap"+c.path, c.body, ""); st != c.status {
			t.Errorf("%s %s: got %d %.200s, want %d", c.method, c.path, st, b, c.status)
		}
	}
	if lat, lon := parseWKTPoint("POINT(5)"); lat != 0 || lon != 0 {
		t.Errorf("half a point was read as %v %v", lat, lon)
	}
}
