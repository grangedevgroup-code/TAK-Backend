package server

import (
	"net/http"
	"strings"
	"testing"
)

func TestAnInvitationStaysWithTheDevicesUserWhileItIsOffline(t *testing.T) {
	s := newTestServer(t, nil)
	users := map[string]map[string]string{"bea": addMember(t, s, "bea", "Blue"), "bob": addMember(t, s, "bob", "Blue")}
	testMission(t, s, "alpha", "public", "Blue")
	bea := signedInDevice(t, s, "bea", "D-1", "BEA")
	s.devices.Seen(bea, "connected")
	s.hub.Remove(bea)
	for _, invitee := range []MissionInvite{{Type: "clientUid", Invitee: "D-1"}, {Type: "callsign", Invitee: "BEA"}} {
		if _, err := s.missions.Update("alpha", func(m *Mission) error { m.Invites = []MissionInvite{invitee}; return nil }); err != nil {
			t.Fatal(err)
		}
		for user, invited := range map[string]bool{"bea": true, "bob": false} {
			status, body := doReq(t, http.DefaultClient, http.MethodGet, plainURL(s, "/Marti/api/missions/all/invitations?clientUid=D-1"), nil, users[user])
			if got := strings.Contains(string(body), `"alpha"`); got != invited || status != http.StatusOK {
				t.Errorf("%s sees the %s invitation %v, want %v", user, invitee.Type, got, invited)
			}
		}
	}
}
