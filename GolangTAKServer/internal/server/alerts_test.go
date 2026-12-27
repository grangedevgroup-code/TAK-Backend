package server

import (
	"maps"
	"net/http"
	"testing"
	"time"

	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/cot"
)

// raiseAlert publishes a 911 alert that expired this long ago, as ATAK's do ten seconds after they were sent.
func raiseAlert(s *Server, from *Client, uid string, expired time.Duration, address ...string) {
	e := cot.New(uid, "b-a-o-tbl", "h-e", time.Minute)
	e.Stale = time.Now().Add(-expired)
	e.Detail.AddNew("link", "uid", from.UID(), "type", "a-f-G-U-C", "relation", "p-p")
	e.Detail.AddNew("emergency", "type", "911 Alert").Text = from.Callsign()
	if len(address) > 0 {
		e.Detail.AddNew("marti").AddNew("dest", address...)
	}
	s.hub.Publish(NewMessage(e, from, from.InMask()))
}

func cancelAlert(s *Server, from *Client, uid string) {
	e := cot.New(uid, "b-a-o-can", "h-e", time.Minute)
	e.Detail.AddNew("link", "uid", from.UID(), "type", "a-f-G-U-C", "relation", "p-p")
	e.Detail.AddNew("emergency", "cancel", "true").Text = from.Callsign()
	s.hub.Publish(NewMessage(e, from, from.InMask()))
}

func activeAlerts(s *Server) map[string]*Message {
	out := map[string]*Message{}
	for _, m := range s.hub.Emergencies() {
		out[m.Event.UID] = m
	}
	return out
}

// latestEvents returns what the map page is given, by uid.
func latestEvents(t *testing.T, s *Server, who map[string]string) map[string]map[string]any {
	t.Helper()
	status, body := doReq(t, http.DefaultClient, "GET", plainURL(s, "/api/cot/latest"), nil, who)
	if status != http.StatusOK {
		t.Fatalf("latest events: %d %s", status, body)
	}
	out := map[string]map[string]any{}
	for _, v := range jsonMap(t, append(append([]byte(`{"events":`), body...), '}'))["events"].([]any) {
		event := v.(map[string]any)
		out[event["uid"].(string)] = event
	}
	return out
}

func TestAnAlertGoesOnAfterItsSenderIsGone(t *testing.T) {
	s := newTestServer(t, nil)
	who := addMember(t, s, "medic", "Blue")
	addMember(t, s, "bob", "Blue")
	medic := signedInDevice(t, s, "medic", "M", "Medic")
	bob := signedInDevice(t, s, "bob", "B", "Bravo")
	raiseAlert(s, medic, "M-9-1-1", time.Second)
	s.hub.Remove(medic)
	s.hub.Prune()
	drain(bob, 100*time.Millisecond)

	s.hub.RepeatEmergencies()
	if got := drain(bob, 200*time.Millisecond); !got["M-9-1-1"] {
		t.Error("the alert was not repeated after its sender was gone")
	}
	s.hub.Prune()
	if activeAlerts(s)["M-9-1-1"] == nil {
		t.Error("the alert ended before anyone cancelled it")
	}
	if event := latestEvents(t, s, who)["M-9-1-1"]; event == nil || event["active"] != true {
		t.Errorf("the map page is given %v for the active alert", event)
	}
}

func TestAnAbandonedAlertEndsAfterADay(t *testing.T) {
	s := newTestServer(t, nil)
	addMember(t, s, "medic", "Blue")
	medic := signedInDevice(t, s, "medic", "M", "Medic")
	raiseAlert(s, medic, "M-9-1-1", 25*time.Hour)
	s.hub.Prune()
	if activeAlerts(s)["M-9-1-1"] == nil {
		t.Error("an alert whose sender is still there ended")
	}
	s.hub.Remove(medic)
	s.hub.Prune()
	if activeAlerts(s)["M-9-1-1"] != nil {
		t.Error("an alert nobody has cancelled for a day goes on")
	}
}

func TestOnlyAlertsNobodyCancelledGoOnAfterARestart(t *testing.T) {
	dir := t.TempDir()
	s := newTestServerIn(t, dir, nil)
	addMember(t, s, "medic", "Blue")
	bobSignIn := addMember(t, s, "bob", "Blue")
	carolSignIn := addMember(t, s, "carol", "Blue")
	redSignIn := addMember(t, s, "rita", "Red")
	medic := signedInDevice(t, s, "medic", "M", "Medic")
	signedInDevice(t, s, "bob", "B", "Bravo")
	raiseAlert(s, medic, "goes-on", time.Second)
	raiseAlert(s, medic, "for-bob", time.Second, "callsign", "Bravo")
	raiseAlert(s, medic, "cancelled", time.Second)
	cancelAlert(s, medic, "cancelled")
	s.Stop()

	s = newTestServerIn(t, dir, nil)
	alerts := activeAlerts(s)
	if len(alerts) != 2 || alerts["goes-on"] == nil || alerts["for-bob"] == nil {
		t.Fatalf("%d alerts are active after the restart: %v", len(alerts), alerts)
	}
	for name, who := range map[string]struct {
		signIn map[string]string
		sees   map[string]bool
	}{
		"bob":   {bobSignIn, map[string]bool{"goes-on": true, "for-bob": true}},
		"carol": {carolSignIn, map[string]bool{"goes-on": true, "for-bob": false}},
		"rita":  {redSignIn, map[string]bool{"goes-on": false, "for-bob": false}},
	} {
		events := latestEvents(t, s, who.signIn)
		for uid, sees := range who.sees {
			if (events[uid] != nil) != sees {
				t.Errorf("%s sees %s: %v", name, uid, events[uid] != nil)
			}
		}
	}
	medic = signedInDevice(t, s, "medic", "M", "Medic")
	cancelAlert(s, medic, "goes-on")
	if activeAlerts(s)["goes-on"] != nil {
		t.Error("the sender could not end the alert after the restart")
	}
	s.Stop()
	if s = newTestServerIn(t, dir, nil); activeAlerts(s)["goes-on"] != nil {
		t.Error("an alert that was cancelled after a restart came back")
	}
}

func TestACancelledAlertLeavesTheMapAndItsSenderStays(t *testing.T) {
	s := newTestServer(t, nil)
	who := addMember(t, s, "medic", "Blue")
	medic := signedInDevice(t, s, "medic", "M", "Medic")
	position, err := cot.Parse([]byte(saXML("M", "Medic", 1, 1)))
	if err != nil {
		t.Fatal(err)
	}
	s.hub.Publish(NewMessage(position, medic, medic.InMask()))
	raiseAlert(s, medic, "M-9-1-1", -time.Hour)

	status, body := doReq(t, http.DefaultClient, "GET", plainURL(s, "/Marti/api/repeater/remove/M-9-1-1"), nil, who)
	if status != http.StatusOK {
		t.Fatalf("cancel: %d %s", status, body)
	}
	events := latestEvents(t, s, who)
	if events["M-9-1-1"] != nil {
		t.Error("the cancelled alert is still on the map")
	}
	if events["M"] == nil {
		t.Error("cancelling the alert took its sender off the map")
	}
}

func TestAnotherGroupCannotReplaceAnAlert(t *testing.T) {
	dir := t.TempDir()
	s := newTestServerIn(t, dir, nil)
	addMember(t, s, "medic", "Blue")
	addMember(t, s, "rita", "Red")
	medic := signedInDevice(t, s, "medic", "M", "Medic")
	rita := signedInDevice(t, s, "rita", "R", "Romeo")
	groupsOf := func(s *Server) map[string]int {
		active := map[string]int{}
		for _, alert := range s.hub.Emergencies() {
			for _, group := range s.dir.Names(alert.Groups) {
				active[alert.Event.UID+" "+group]++
			}
		}
		return active
	}
	both := map[string]int{"M-9-1-1 Blue": 1, "M-9-1-1 Red": 1}
	for _, from := range []*Client{medic, rita, medic, rita} {
		raiseAlert(s, from, "M-9-1-1", -time.Minute)
	}
	if got := groupsOf(s); !maps.Equal(got, both) {
		t.Errorf("the active alerts are %v, want one for each group", got)
	}
	s.Stop()

	s = newTestServerIn(t, dir, nil)
	if got := groupsOf(s); !maps.Equal(got, both) {
		t.Errorf("the active alerts are %v after a restart, want one for each group", got)
	}
	cancelAlert(s, signedInDevice(t, s, "rita", "R", "Romeo"), "M-9-1-1")
	s.Stop()
	s = newTestServerIn(t, dir, nil)
	if got := groupsOf(s); !maps.Equal(got, map[string]int{"M-9-1-1 Blue": 1}) {
		t.Errorf("the active alerts are %v after one group cancelled its own", got)
	}
}
