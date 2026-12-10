package server

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSaveFailedAnswersServerErrorOnlyWhenSavingFailed(t *testing.T) {
	s := &Server{}
	ok := httptest.NewRecorder()
	if s.saveFailed(ok, "mission", nil) {
		t.Fatal("a successful save was reported as failed")
	}
	if ok.Body.Len() != 0 {
		t.Fatal("a successful save wrote a response")
	}
	failed := httptest.NewRecorder()
	if !s.saveFailed(failed, "mission", errors.New("disk full")) {
		t.Fatal("a failed save was not reported")
	}
	if failed.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", failed.Code)
	}
	if !strings.Contains(failed.Body.String(), "could not save the mission: disk full") {
		t.Fatalf("the error does not say what failed: %s", failed.Body.String())
	}
}

func TestPluginOutputIsDrainedAfterAnOverLongLine(t *testing.T) {
	long := strings.Repeat("x", maxPluginLineBytes+1)
	r := strings.NewReader("first\r\n" + long + "\nafter\n")
	var lines []string
	err := readPluginOutput(r, func(l string) { lines = append(lines, l) })
	if err == nil {
		t.Fatal("an over-long line was not reported")
	}
	if len(lines) != 1 || lines[0] != "first" {
		t.Fatalf("lines = %q, want just the first line", lines)
	}
	if r.Len() != 0 {
		t.Fatalf("%d bytes were left unread, which would block the plugin", r.Len())
	}
}
