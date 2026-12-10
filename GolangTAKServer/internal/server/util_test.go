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
