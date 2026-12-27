package server

import (
	"bytes"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/cot"
)

func testHistory(t *testing.T) (*History, *bytes.Buffer) {
	t.Helper()
	h, err := OpenHistory(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	logs := &bytes.Buffer{}
	h.log = NewLogger(logs, new(slog.LevelVar))
	t.Cleanup(h.closeFile)
	return h, logs
}

func TestAHistoryFileThatCannotBeOpenedIsReported(t *testing.T) {
	h, logs := testHistory(t)
	h.at("known", "a-f-G", 0, 1)
	const damaged = "2020-01-01.jsonl"
	if err := os.Symlink(damaged, filepath.Join(h.dir, damaged)); err != nil {
		t.Skipf("this system makes no links without more rights: %v", err)
	}
	if got := uidsOf(storedEvents(t, h, historyQuery{})); !slices.Equal(got, []string{"known"}) {
		t.Errorf("the other days gave %v", got)
	}
	if !strings.Contains(logs.String(), "could not be opened") || !strings.Contains(logs.String(), damaged) {
		t.Errorf("nobody learns that a day is missing: %s", logs)
	}
}

// at stores an event that arrived some time ago.
func (h *History) at(uid, typ string, ago time.Duration, lat float64) {
	e := cot.New(uid, typ, "m-g", time.Minute)
	e.Time = time.Now().UTC().Add(-ago)
	e.Point.Lat, e.Point.Lon = lat, 1
	m := NewMessage(e, nil, nil)
	m.Everyone, m.Received = true, e.Time
	h.write(m)
}

// storedEvents searches the history and parses everything that was found.
func storedEvents(t *testing.T, h *History, q historyQuery) []*cot.Event {
	t.Helper()
	found, err := h.Query(q)
	if err != nil {
		t.Fatal(err)
	}
	return slices.Collect(found.All())
}

func uidsOf(events []*cot.Event) []string {
	var out []string
	for _, e := range events {
		out = append(out, e.UID)
	}
	return out
}

func TestHistoryIsSavedAgainAfterAFailedWrite(t *testing.T) {
	h, logs := testHistory(t)
	h.at("before", "a-f-G", 0, 1)
	h.flush()
	h.f.Close()
	h.at("lost", "a-f-G", 0, 1)
	h.flush()
	h.flush()
	if h.Dropped.Load() != 1 || strings.Count(logs.String(), "history could not be saved") != 1 {
		t.Errorf("%d events were counted as lost, and the log says %s", h.Dropped.Load(), logs)
	}
	path := filepath.Join(h.dir, time.Now().UTC().Format("2006-01-02")+".jsonl")
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	f.WriteString(`{"t":"cut o`)
	f.Close()
	h.at("after", "a-f-G", 0, 1)
	if got := uidsOf(storedEvents(t, h, historyQuery{})); !slices.Equal(got, []string{"before", "after"}) {
		t.Errorf("the saved events are %v", got)
	}
	if !strings.Contains(logs.String(), "history is being saved again") {
		t.Errorf("the log does not say that saving works again: %s", logs)
	}
	h.closeFile()
	if err := os.RemoveAll(h.dir); err != nil {
		t.Fatal(err)
	}
	h.at("nowhere", "a-f-G", 0, 1)
	if h.Dropped.Load() != 2 || storedEvents(t, h, historyQuery{}) != nil {
		t.Errorf("%d events were counted as lost without a folder", h.Dropped.Load())
	}
	if bytes, files := h.Usage(); bytes != 0 || files != 0 {
		t.Errorf("a missing folder holds %d bytes in %d files", bytes, files)
	}
}

func TestQueriesReturnTheNewestMatches(t *testing.T) {
	h, _ := testHistory(t)
	const day = 24 * time.Hour
	h.at("old", "a-f-G", 2*day, 1)
	h.at("moving", "a-f-G", day, 1)
	h.at("moving", "a-f-G", 3*time.Second, 2)
	for i := range 5 {
		h.at(fmt.Sprint("point-", i), "b-m-p", time.Second, 3)
	}
	latest := storedEvents(t, h, historyQuery{Latest: true, Type: "a-"})
	if got := uidsOf(latest); !slices.Equal(got, []string{"old", "moving"}) || latest[1].Point.Lat != 2 {
		t.Errorf("the latest events are %v", got)
	}
	if one := storedEvents(t, h, historyQuery{Latest: true, UID: "moving", Limit: 1}); len(one) != 1 || one[0].Point.Lat != 2 {
		t.Errorf("the latest event of one object is %v", one)
	}
	if got := uidsOf(storedEvents(t, h, historyQuery{Limit: 2})); !slices.Equal(got, []string{"point-3", "point-4"}) {
		t.Errorf("the last two events are %v", got)
	}
	wanted := func(e *cot.Event) bool { return e.Point.Lat == 1 }
	if got := uidsOf(storedEvents(t, h, historyQuery{Limit: 1, Want: wanted})); !slices.Equal(got, []string{"moving"}) {
		t.Errorf("a limited search found %v", got)
	}
	now := time.Now()
	if got := uidsOf(storedEvents(t, h, historyQuery{Start: now.Add(-3 * day), End: now.Add(-day / 2)})); !slices.Equal(got, []string{"old", "moving"}) {
		t.Errorf("a search of two days found %v", got)
	}
	if got := uidsOf(storedEvents(t, h, historyQuery{Start: now.Add(-time.Hour), UID: "old"})); got != nil {
		t.Errorf("a search of the last hour found %v", got)
	}
	os.WriteFile(filepath.Join(h.dir, "notes.txt"), nil, 0o600)
	os.WriteFile(filepath.Join(h.dir, "notes.jsonl"), nil, 0o600)
	if n := h.Cleanup(0); n != 0 {
		t.Errorf("%d days were removed though history is kept forever", n)
	}
	if n := h.Cleanup(1); n != 1 || len(h.days(time.Time{}, time.Time{})) != 2 {
		t.Errorf("%d days were removed", n)
	}
	yesterday := now.UTC().AddDate(0, 0, -1).Format(time.DateOnly)
	if isOlderDay(yesterday+".jsonl", 1) || !isOlderDay(now.UTC().AddDate(0, 0, -3).Format(time.DateOnly)+".jsonl", 1) {
		t.Error("days are counted wrong")
	}
}

func TestTracksAreShortenedAndForgotten(t *testing.T) {
	h, _ := testHistory(t)
	for i := range trackLimit + 5 {
		h.at("runner", "a-f-G", time.Duration(trackLimit+5-i)*time.Second, float64(i%2)+1)
	}
	h.at("runner", "a-f-G", 0, 1)
	h.at("runner", "a-f-G", 0, 1)
	_, points := h.Track("runner", time.Time{}, nil)
	if len(points) != trackLimit {
		t.Errorf("the track has %d points, want %d", len(points), trackLimit)
	}
	if name, points := h.Track("runner", time.Time{}, func(historyAudience) bool { return false }); name != "" || points != nil {
		t.Error("a track was shown to someone who may not see it")
	}
	h.at("silent", "a-f-G", 0, 1)
	h.tracks["silent"][0].heard = time.Now().Add(-2 * trackMemory)
	h.forgetOldTracks()
	if len(h.tracks) != 1 || h.tracks["runner"] == nil {
		t.Errorf("%d tracks are kept", len(h.tracks))
	}
	for i := range maxTrackedUIDs + 5 {
		h.tracks[fmt.Sprint("other-", i)] = []*track{{}}
	}
	before := len(h.tracks)
	h.at("one-too-many", "a-f-G", 0, 1)
	if len(h.tracks) != before {
		t.Error("the number of tracks has no limit")
	}
}

func TestEventsBeyondTheQueueAreCounted(t *testing.T) {
	h, _ := testHistory(t)
	m := NewMessage(cot.New("busy", "a-f-G", "m-g", time.Minute), nil, nil)
	for range historyQueue + 3 {
		h.Record(m)
	}
	h.Record(NewMessage(cot.New("ping", "t-x-c-t", "m-g", time.Minute), nil, nil))
	if h.Dropped.Load() != 3 {
		t.Errorf("%d events were counted as dropped", h.Dropped.Load())
	}
	stop := make(chan struct{})
	close(stop)
	h.Run(stop)
	if h.Written.Load() != historyQueue {
		t.Errorf("%d waiting events were saved before the end", h.Written.Load())
	}
}
