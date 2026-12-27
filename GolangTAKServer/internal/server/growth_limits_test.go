package server

import (
	"fmt"
	"slices"
	"strconv"
	"testing"
	"time"
)

func TestDevicePropertiesBelongToTheirPeople(t *testing.T) {
	s := newTestServer(t, nil)
	alice, ben, remy := addMember(t, s, "alice", "Blue"), addMember(t, s, "ben", "Blue"), addMember(t, s, "remy", "Red")
	admin := adminHeaders(t, s)
	s.devices.set(Device{UID: "ALICE-1", User: "alice"})
	const own, shared, uids = "/Marti/api/properties/ALICE-1", "/Marti/api/properties/truck", "/Marti/api/properties/uids"
	runCalls(t, s, alice, []apiCall{
		{"PUT", own, `{"key":"color","value":"blue"}`, 200, `"color":"blue"`},
		{"PUT", shared, `{"key":"load","value":"water"}`, 200, `"load":"water"`},
	})
	runCalls(t, s, remy, []apiCall{
		{"GET", uids, "", 200, `"data":[]`},
		{"GET", own + "/all", "", 200, `"data":{}`},
		{"GET", own + "/color", "", 200, `"data":[]`},
		{"PUT", own, `{"key":"color","value":"red"}`, 403, "belongs to someone else"},
		{"PUT", own, `{"key":"new","value":"red"}`, 403, "belongs to someone else"},
		{"PUT", shared, `{"key":"load","value":"sand"}`, 403, "belongs to someone else"},
		{"DELETE", own + "/all", "", 403, "belongs to someone else"},
		{"DELETE", shared + "/all", "", 200, ""},
	})
	runCalls(t, s, ben, []apiCall{
		{"GET", uids, "", 200, `"data":["ALICE-1","truck"]`},
		{"GET", own + "/color", "", 200, `"data":["blue"]`},
		{"PUT", own, `{"key":"color","value":"red"}`, 403, "belongs to someone else"},
		{"PUT", shared, `{"key":"load","value":"sand"}`, 200, ""},
		{"GET", shared + "/load", "", 200, `"data":["water","sand"]`},
	})
	runCalls(t, s, admin, []apiCall{
		{"DELETE", own + "/color", "", 200, ""},
		{"GET", uids, "", 200, `"data":["truck"]`},
	})
}

func TestPropertiesOfOlderVersionsAreForPeopleWhoSeeTheDevice(t *testing.T) {
	s := newTestServer(t, nil)
	alice, remy := addMember(t, s, "alice", "Blue"), addMember(t, s, "remy", "Red")
	s.devices.set(Device{UID: "ALICE-1", User: "alice"})
	if err := s.props.Put("ALICE-1", uidProps{UID: "ALICE-1", Props: map[string][]string{"color": {"blue"}}}); err != nil {
		t.Fatal(err)
	}
	const color = "/Marti/api/properties/ALICE-1/color"
	runCalls(t, s, alice, []apiCall{{"GET", color, "", 200, `"data":["blue"]`}})
	runCalls(t, s, remy, []apiCall{{"GET", color, "", 200, `"data":[]`}})
}

func TestStoredPropertiesHaveALimit(t *testing.T) {
	s := newTestServer(t, nil)
	alice := addMember(t, s, "alice", "Blue")
	full := uidProps{UID: "full"}
	for i := range maxPropertiesPerUser {
		full.add(strconv.Itoa(i), "x", propertyOwner{User: "alice"})
	}
	if err := s.props.Put(full.UID, full); err != nil {
		t.Fatal(err)
	}
	runCalls(t, s, alice, []apiCall{
		{"PUT", "/Marti/api/properties/other", `{"key":"one","value":"x"}`, 409, "delete some first"},
		{"DELETE", "/Marti/api/properties/full/0", "", 200, ""},
		{"PUT", "/Marti/api/properties/other", `{"key":"one","value":"x"}`, 200, ""},
	})
	var p uidProps
	for i := range maxValueBytes {
		p.add("long", fmt.Sprintf("%04d", i), propertyOwner{})
	}
	if values := p.Props["long"]; len(values) != maxValueBytes/len("0000") || values[len(values)-1] != fmt.Sprintf("%04d", maxValueBytes-1) {
		t.Errorf("%d values are left, the last one is %s", len(values), values[len(values)-1])
	}
}

func TestSequencesHaveALimitForEachUser(t *testing.T) {
	var q sequences
	for i := range maxSequencesPerUser {
		if n, err := q.next("sequence "+strconv.Itoa(i), "alice"); n != 1 || err != nil {
			t.Fatalf("sequence %d starts at %d: %v", i, n, err)
		}
	}
	if _, err := q.next("one more", "alice"); err == nil {
		t.Error("alice started more sequences than allowed")
	}
	if n, err := q.next("sequence 0", "alice"); n != 2 || err != nil {
		t.Errorf("a full user cannot go on with a sequence: %d %v", n, err)
	}
	if n, err := q.next("one more", "ben"); n != 1 || err != nil {
		t.Errorf("another user is held back: %d %v", n, err)
	}
}

func TestDevicesBehindALinkAreForgotten(t *testing.T) {
	s := newTestServer(t, nil)
	link := s.relayClient(KindUDP, "aircraft", "test", nil)
	s.hub.Add(link)
	name := func(i int) string { return "PLANE-" + strconv.Itoa(i) }
	for i := range maxRemoteContacts + 1 {
		s.hub.AddRemote(link, name(i), name(i))
	}
	left := len(link.remote)
	if left > maxRemoteContacts || left < maxRemoteContacts/2 {
		t.Errorf("%d devices are left", left)
	}
	if s.hub.ByUID(name(0)) != nil || s.hub.ByUID(name(maxRemoteContacts)) != link {
		t.Error("the devices heard longest ago should go first")
	}
	s.hub.dropQuietRemotes(time.Now().Add(quietContactLife / 2))
	if len(link.remote) != left {
		t.Error("devices heard today were forgotten")
	}
	s.hub.dropQuietRemotes(time.Now().Add(quietContactLife + time.Minute))
	if len(link.remote) != 0 || len(s.hub.byUID) != 0 || len(s.hub.byCallsign) != 0 {
		t.Errorf("after a day of silence %d devices, %d UIDs and %d callsigns are left", len(link.remote), len(s.hub.byUID), len(s.hub.byCallsign))
	}
}

func TestAUserLosesOnlyOwnOldDevices(t *testing.T) {
	s := newTestServer(t, nil)
	start := time.Now().Add(-time.Hour)
	s.devices.set(Device{UID: "BEN-1", User: "ben", LastSeen: start.Add(-time.Hour)})
	for i := range maxDevicesPerUser + 1 {
		s.devices.set(Device{UID: "GUEST-" + strconv.Itoa(i), LastSeen: start.Add(time.Duration(i) * time.Millisecond)})
	}
	s.devices.set(Device{UID: "GUEST-0", LastStatus: "Connected"})
	gone := s.devices.dropOldest("")
	if len(gone) != maxDevicesPerUser/shareFreed || slices.Contains(gone, "GUEST-0") || !slices.Contains(gone, "GUEST-1") {
		t.Errorf("%d devices are gone, starting with %v", len(gone), gone[:min(len(gone), 3)])
	}
	if _, ok := s.devices.Get("BEN-1"); !ok || s.devices.perUser["ben"] != 1 {
		t.Error("another user's device is gone")
	}
	if again := s.devices.dropOldest(""); len(again) != 0 {
		t.Errorf("%d more devices are gone", len(again))
	}
}

func TestLinksAndSessionsHaveALimitForEachUser(t *testing.T) {
	s := newTestServer(t, nil)
	addMember(t, s, "alice", "Blue")
	alice, _ := s.dir.User("alice")
	first := s.dir.NewSession(alice, time.Hour)
	other := s.dir.NewSession(User{Name: "ben"}, time.Minute)
	for range maxSessionsPerUser {
		s.dir.NewSession(alice, 2*time.Hour)
	}
	if _, ok := s.dir.sessions[first.ID]; ok || len(s.dir.sessions) != maxSessionsPerUser+1 || s.dir.sessions[other.ID] == nil {
		t.Errorf("%d sessions are left", len(s.dir.sessions))
	}
	s.packageLink("cert", "ben", "", 1, false)
	for range maxLinksPerUser + 1 {
		s.packageLink("cert", "alice", "", 30, false)
	}
	if len(s.links) != maxLinksPerUser+1 {
		t.Errorf("%d links are left", len(s.links))
	}
}
