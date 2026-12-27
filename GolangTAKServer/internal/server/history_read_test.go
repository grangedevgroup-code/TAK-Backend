package server

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestHistoryReportsAFileItCannotReadToTheEnd(t *testing.T) {
	h, err := OpenHistory(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	var logs bytes.Buffer
	h.log = NewLogger(&logs, new(slog.LevelVar))
	event := `<event version="2.0" uid="u1" type="a-f-G" how="m-g" time="2026-12-10T00:00:00Z" ` +
		`start="2026-12-10T00:00:00Z" stale="2026-12-10T01:00:00Z"><point lat="1" lon="2" hae="0" ce="9" le="9"/></event>`
	good, _ := json.Marshal(historyLine{T: "2026-12-10T00:00:00Z", U: "u1", Y: "a-f-G", A: true, X: event})
	tooLong := strings.Repeat("x", maxHistoryLineBytes+1)
	day := string(good) + "\n" + tooLong + "\n" + string(good) + "\n"
	if err := os.WriteFile(filepath.Join(h.dir, "2026-12-10.jsonl"), []byte(day), 0o600); err != nil {
		t.Fatal(err)
	}
	events, err := h.Query(historyQuery{})
	if err != nil || events.Len() != 2 {
		t.Fatalf("got %d events, want the ones before and after the oversized line, error %v", events.Len(), err)
	}
	if !strings.Contains(logs.String(), "left out because it is too large") || !strings.Contains(logs.String(), "2026-12-10.jsonl") {
		t.Fatalf("the cut-short read was not logged: %q", logs.String())
	}
}
