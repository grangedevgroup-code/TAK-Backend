package server

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/cot"
)

const sharedUID = "RED-1"

// report publishes the position of an object to a group, as the web page does.
func report(s *Server, uid, callsign, group string, lat float64) {
	e := cot.New(uid, "a-f-G", "m-g", time.Hour)
	e.Point.Lat, e.Point.Lon = lat, 1
	e.Detail.AddNew("contact", "callsign", callsign)
	s.hub.Publish(NewMessage(e, nil, s.dir.Mask([]string{group})))
}

// trackSeen returns the latitudes in the track of the shared uid that a person may see.
func trackSeen(t *testing.T, s *Server, name string) (string, []float64) {
	t.Helper()
	id, err := s.dir.Identity(name, "test")
	if err != nil {
		t.Fatal(err)
	}
	callsign, points := s.history.Track(sharedUID, time.Now().Add(-time.Hour), s.historyFilter(id))
	var out []float64
	for _, p := range points {
		out = append(out, p.Lat)
	}
	return callsign, out
}

func TestAnotherGroupsEventsWithTheSameUIDStayApart(t *testing.T) {
	s := newTestServer(t, nil)
	rita, bob := addMember(t, s, "rita", "Red"), addMember(t, s, "bob", "Blue")
	report(s, sharedUID, "Romeo", "Red", 10)
	waitFor(t, "the first position", linkWait, func() bool { _, seen := trackSeen(t, s, "rita"); return len(seen) == 1 })
	report(s, sharedUID, "Fake", "Blue", 20)
	waitFor(t, "the second position", linkWait, func() bool { _, seen := trackSeen(t, s, "bob"); return len(seen) > 0 })

	for name, want := range map[string]struct {
		signIn   map[string]string
		callsign string
		lat      float64
	}{"rita": {rita, "Romeo", 10}, "bob": {bob, "Fake", 20}} {
		if callsign, seen := trackSeen(t, s, name); callsign != want.callsign || len(seen) != 1 || seen[0] != want.lat {
			t.Errorf("%s is given the track %v of %q, want only %v of %q", name, seen, callsign, want.lat, want.callsign)
		}
		if event := latestEvents(t, s, want.signIn)[sharedUID]; event == nil || event["callsign"] != want.callsign {
			t.Errorf("the map of %s shows %v, want %q", name, event, want.callsign)
		}
		runCalls(t, s, want.signIn, []apiCall{{"GET", "/Marti/api/cot/xml/" + sharedUID, "", http.StatusOK, `callsign="` + want.callsign + `"`}})
	}

	gone := cot.New(cot.NewUID(), "t-x-d-d", "m-g", time.Minute)
	gone.Detail.AddNew("link", "uid", sharedUID)
	s.hub.Publish(NewMessage(gone, nil, s.dir.Mask([]string{"Blue"})))
	if latestEvents(t, s, rita)[sharedUID] == nil || latestEvents(t, s, bob)[sharedUID] != nil {
		t.Error("deleting an object did not remove it for the group that deleted it alone")
	}
}

func TestSomebodyInBothGroupsSeesOneEventForEachUID(t *testing.T) {
	s := newTestServer(t, nil)
	signIn := addMember(t, s, "both", "Red")
	if err := s.dir.SetGroups("both", []string{"Red", "Blue"}, []string{"Red", "Blue"}); err != nil {
		t.Fatal(err)
	}
	report(s, sharedUID, "Romeo", "Red", 10)
	time.Sleep(time.Millisecond)
	report(s, sharedUID, "Newer", "Blue", 20)
	_, body := doReq(t, http.DefaultClient, "GET", plainURL(s, "/api/cot/latest"), nil, signIn)
	if n := strings.Count(string(body), `"uid":"`+sharedUID+`"`); n != 1 || !strings.Contains(string(body), "Newer") {
		t.Errorf("the map is given %d events for one uid: %s", n, body)
	}
}

func TestATrackIsKeptForAFewSetsOfGroups(t *testing.T) {
	h, _ := testHistory(t)
	for i := range maxAudiences + 1 {
		e := cot.New(sharedUID, "a-f-G", "m-g", time.Hour)
		e.Point.Lat, e.Point.Lon = 1, 1
		h.addPoint(e, []string{string(rune('a' + i))}, false)
	}
	if n := len(h.tracks[sharedUID]); n != maxAudiences || h.tracks[sharedUID][0].groups[0] != "b" {
		t.Errorf("%d tracks are kept for one uid and the oldest is that of %v", n, h.tracks[sharedUID][0].groups)
	}
}
