package server

import (
	"errors"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/cot"
	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/memory"
)

const megabyte = 1 << 20

// haveMemory pretends that the server may use only this much memory until the end of a test.
func haveMemory(t *testing.T, bytes int64) {
	t.Helper()
	before := memory.Total()
	memory.Divide(bytes)
	t.Cleanup(func() { memory.Divide(before) })
}

func largeEvent(uid string, bytes int) *Message {
	e := cot.New(uid, "a-f-G", "m-g", time.Hour)
	e.Point.Lat, e.Point.Lon = 1, 1
	e.Detail.AddNew("remarks").Text = strings.Repeat("x", bytes)
	m := NewMessage(e, nil, nil)
	m.Everyone = true
	return m
}

func TestDevicesThatStopReadingDoNotFillTheMemory(t *testing.T) {
	s := newTestServer(t, nil)
	haveMemory(t, 100*megabyte)
	missionCaller(t, s, "alice")
	var stuck []*Client
	for i := range 20 {
		stuck = append(stuck, signedInDevice(t, s, "alice", "STUCK-"+strconv.Itoa(i), "Stuck "+strconv.Itoa(i)))
	}
	for i := range 60 {
		s.hub.Publish(largeEvent("LARGE-"+strconv.Itoa(i), megabyte))
	}
	const waitingShare = 12 * megabyte
	if used := memory.Waiting.Used(); used == 0 || used > waitingShare+megabyte {
		t.Errorf("%d bytes wait for devices that do not read", used)
	}
	if kept := len(s.hub.Cached()); kept == 0 || kept > 12 {
		t.Errorf("%d large events are kept for devices that connect later", kept)
	}
	for _, c := range stuck {
		s.hub.Remove(c)
		c.Close()
	}
	waitFor(t, "the memory to be free again", 5*time.Second, func() bool { return memory.Waiting.Used() == 0 })
}

func TestTheGreatestSenderLosesItsOldestEvents(t *testing.T) {
	const most = 10 * megabyte
	great, small := &Client{ID: 1}, &Client{ID: 2}
	kept := newNewestEvents(1000, func() int64 { return most })
	has := func(events *newestEvents, uid string) bool { return events.newest(uid, anyMessage) != nil }
	put := func(from *Client, uid string, bytes int) []*Message {
		m := largeEvent(uid, bytes)
		m.Source = from
		return kept.put(m)
	}
	put(small, "small", 1000)
	var dropped []*Message
	for i := range 40 {
		dropped = append(dropped, put(great, "great-"+strconv.Itoa(i), megabyte/2)...)
	}
	if kept.bytes > most || !has(kept, "small") || !has(kept, "great-39") || has(kept, "great-0") {
		t.Errorf("%d bytes are kept, and the small sender's event is kept: %v", kept.bytes, has(kept, "small"))
	}
	if len(dropped)+kept.len() != 41 {
		t.Errorf("%d events went and %d are left of 41", len(dropped), kept.len())
	}
	put(small, "small", 2000)
	if n := len(kept.all()); n != kept.len() || kept.all()[n-1].Event.UID != "small" {
		t.Error("an event that was replaced is not the newest one")
	}
	for _, m := range kept.all() {
		kept.removeOne(m)
	}
	if kept.bytes != 0 || kept.isFull() {
		t.Errorf("%d bytes are counted without events", kept.bytes)
	}
	few := newNewestEvents(10, func() int64 { return most })
	for i := range 25 {
		few.put(largeEvent("n-"+strconv.Itoa(i), 1))
	}
	if few.len() > 10 || !has(few, "n-24") {
		t.Errorf("%d events are kept of at most 10", few.len())
	}
}

func TestLongSearchesKeepTheNewestEvents(t *testing.T) {
	h, logs := testHistory(t)
	const day = 24 * time.Hour
	write := func(uid string, ago time.Duration, bytes int) {
		m := largeEvent(uid, bytes)
		m.Event.Time = time.Now().UTC().Add(-ago)
		m.Received = m.Event.Time
		h.write(m)
	}
	for i := range 8 {
		write("old-"+strconv.Itoa(i), 2*day, megabyte)
	}
	write("moving", day, 1)
	for i := range 3 {
		write("new-"+strconv.Itoa(i), time.Second, megabyte)
	}
	write("moving", 0, 2)
	if got := uidsOf(storedEvents(t, h, historyQuery{})); len(got) != 13 || logs.Len() != 0 {
		t.Fatalf("with enough memory %d events were found: %s", len(got), logs)
	}
	haveMemory(t, 100*megabyte)
	want := []string{"old-7", "moving", "new-0", "new-1", "new-2", "moving"}
	if got := uidsOf(storedEvents(t, h, historyQuery{})); !slices.Equal(got, want) || !strings.Contains(logs.String(), "left out older events") {
		t.Errorf("a search with little memory found %v: %s", got, logs)
	}
	want = []string{"old-7", "new-0", "new-1", "new-2", "moving"}
	if got := uidsOf(storedEvents(t, h, historyQuery{Latest: true})); !slices.Equal(got, want) {
		t.Errorf("the newest event of every object is %v", got)
	}
	count := 0
	if err := h.Each(historyQuery{}, func(*cot.Event) { count++ }); err != nil || count != 13 {
		t.Errorf("going through all events passed %d of 13: %v", count, err)
	}
	haveMemory(t, megabyte)
	used := &requestMemory{held: memory.Reading.Hold(false, nil)}
	defer used.held.Close()
	if found, err := h.Query(historyQuery{Memory: used}); !errors.Is(err, memory.ErrShort) || found.Len() != 0 {
		t.Errorf("a search without memory found %d events: %v", found.Len(), err)
	}
	if err := h.Each(historyQuery{Memory: used}, func(*cot.Event) {}); !errors.Is(err, memory.ErrShort) {
		t.Errorf("going through all events without memory gave %v", err)
	}
}

func TestRequestsWaitTheirTurnWhenMemoryIsShort(t *testing.T) {
	s := newTestServer(t, nil)
	missionCaller(t, s, "alice")
	auth := basicAuth("alice", "alice-password")
	s.hub.Publish(largeEvent("SMALL", 1))
	s.hub.Publish(largeEvent("LARGE", 2*megabyte))
	haveMemory(t, 10*megabyte)
	large := `{"name":"` + strings.Repeat("x", megabyte) + `"}`
	req, err := http.NewRequest("POST", plainURL(s, "/api/missions"), strings.NewReader(large))
	if err != nil {
		t.Fatal(err)
	}
	for name, value := range auth {
		req.Header.Set(name, value)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusServiceUnavailable || resp.Header.Get("Retry-After") != retryAfterSeconds {
		t.Errorf("a request that does not fit in memory gave %d", resp.StatusCode)
	}
	req, err = http.NewRequest("GET", plainURL(s, "/api/cot/latest"), nil)
	if err != nil {
		t.Fatal(err)
	}
	for name, value := range auth {
		req.Header.Set(name, value)
	}
	resp, err = http.DefaultClient.Do(req)
	if err == nil {
		_, err = io.ReadAll(resp.Body)
		resp.Body.Close()
	}
	if err == nil {
		t.Error("a client cannot tell that a part of the answer is missing")
	}
	waitFor(t, "the memory of the requests to be free again", 5*time.Second, func() bool { return memory.Reading.Used() == 0 })
}

func TestWhoeverSendsTheMostChatsToAbsentPeopleLosesTheOldest(t *testing.T) {
	s := newTestServer(t, nil)
	haveMemory(t, 100*megabyte)
	text := strings.Repeat("x", megabyte/4)
	put := func(from string, number int) {
		t.Helper()
		sc := StoredChat{ID: from + "-" + strconv.Itoa(number), From: from, XML: text, Created: time.Unix(int64(number), 0)}
		if _, err := s.chats.add(sc); err != nil {
			t.Fatal(err)
		}
	}
	put("quiet", 0)
	for i := range 30 {
		put("flood", i)
	}
	if _, kept := s.chats.db.Get("quiet-0"); !kept {
		t.Error("somebody else lost a message")
	}
	_, hasNewest := s.chats.db.Get("flood-29")
	_, hasOldest := s.chats.db.Get("flood-0")
	if waiting := s.chats.db.Len(); !hasNewest || hasOldest || waiting < 5 || waiting > 12 {
		t.Errorf("%d messages wait, the newest one: %v, the oldest one: %v", waiting, hasNewest, hasOldest)
	}
	if _, err := s.chats.add(StoredChat{ID: "huge", XML: strings.Repeat("x", 4*megabyte)}); err == nil {
		t.Error("a message larger than all of the room was stored")
	}
}

func TestMissionsKeepNoOutdatedCopiesWhenThereIsNoRoom(t *testing.T) {
	s := newTestServer(t, nil)
	haveMemory(t, 20*megabyte)
	small, large := []byte("<event/>"), []byte(strings.Repeat("x", 2*megabyte))
	s.keepMissionCopy("Patrol", "one", small)
	s.keepMissionCopy("Patrol", "one", large)
	if xml, kept := s.missions.CoT("Patrol", "one"); kept || !s.missions.isFull.Load() {
		t.Errorf("an outdated copy of %d bytes was kept", len(xml))
	}
	s.keepMissionCopy("Patrol", "one", small)
	if _, kept := s.missions.CoT("Patrol", "one"); !kept || s.missions.isFull.Load() {
		t.Error("an object that fits got no copy")
	}
}

func TestStoredFilesAreReadOnlyWhenThereIsMemory(t *testing.T) {
	s := newTestServer(t, nil)
	missionCaller(t, s, "alice")
	auth := basicAuth("alice", "alice-password")
	template := `<checklist><checklistDetails><uid>LARGE</uid></checklistDetails><checklistTasks>` + strings.Repeat("<checklistTask/>", 1000) + strings.Repeat(" ", megabyte) +
		`</checklistTasks></checklist>`
	page := plainURL(s, "/Marti/api/excheck/template")
	if status, body := doReq(t, http.DefaultClient, "POST", page+"?clientUid=A&name=large", strings.NewReader(template), auth); status != http.StatusOK {
		t.Fatalf("the template was refused: %d %s", status, body)
	}
	if status, _ := doReq(t, http.DefaultClient, "GET", page+"/LARGE", nil, auth); status != http.StatusOK {
		t.Errorf("with enough memory the template gave %d", status)
	}
	haveMemory(t, megabyte)
	if status, _ := doReq(t, http.DefaultClient, "GET", page+"/LARGE", nil, auth); status != http.StatusServiceUnavailable {
		t.Errorf("without memory the template gave %d", status)
	}
}

func TestUploadsThatAreReadAsAWholeNeedMemory(t *testing.T) {
	s := newTestServer(t, nil)
	admin := adminHeaders(t, s)
	haveMemory(t, megabyte)
	for _, path := range []string{"/Marti/api/iconset", "/Marti/ErrorLog?uid=PHONE&callsign=PHONE&platform=ATAK&majorVersion=5&minorVersion=6&filename=log.zip"} {
		if status, _ := doReq(t, http.DefaultClient, "POST", plainURL(s, path), strings.NewReader(strings.Repeat("x", 2*megabyte)), admin); status != http.StatusServiceUnavailable {
			t.Errorf("%s gave %d without memory", path, status)
		}
	}
}

func TestMissionChangesForAPartnerThatStopsReadingStayWithinTheMemory(t *testing.T) {
	haveMemory(t, 100*megabyte)
	out := memory.NewQueue[*memory.Packet](memory.Waiting, rolQueue)
	defer out.Close()
	taken := 0
	for range 100 {
		if out.Offer(memory.NewPacket(make([]byte, megabyte))) {
			taken++
		}
	}
	if taken < 1 || taken > 12 {
		t.Errorf("%d changes of a megabyte wait for a partner that reads nothing", taken)
	}
	for range taken {
		if _, isThere := out.Next(); !isThere {
			t.Error("a change that was taken is gone")
		}
	}
	out.Next()
	if !out.Offer(memory.NewPacket(make([]byte, megabyte))) {
		t.Error("the partner reads again but gets nothing new")
	}
}
