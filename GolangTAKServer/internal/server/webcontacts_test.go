package server

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/cot"
)

// writeFromThePage sends a chat message the way the Chat page does.
func writeFromThePage(t *testing.T, s *Server, who map[string]string, text, to string) {
	t.Helper()
	body, err := json.Marshal(map[string]string{"message": text, "to": to})
	if err != nil {
		t.Fatal(err)
	}
	if status, answer := doReq(t, http.DefaultClient, "POST", plainURL(s, "/api/chat"), strings.NewReader(string(body)), who); status != http.StatusOK {
		t.Fatalf("chat: %d %s", status, answer)
	}
}

// received returns what a device was sent until nothing more arrives for a moment.
func received(c *Client) []*cot.Event {
	const quiet = 200 * time.Millisecond
	var events []*cot.Event
	for {
		select {
		case <-c.out.Ready():
			m, ok := c.out.Next()
			if !ok {
				continue
			}
			events = append(events, m.Event)
		case <-time.After(quiet):
			return events
		}
	}
}

// webContactIn returns where a device was told how to answer somebody on the web page, or -1.
func webContactIn(events []*cot.Event, callsign string) int {
	return slices.IndexFunc(events, func(e *cot.Event) bool {
		contact := e.D("contact")
		return e.Type == "a-f-G-U-C" && contact != nil && contact.Attr("callsign") == callsign && contact.Attr("endpoint") == "*:-1:stcp"
	})
}

func chatIn(events []*cot.Event, text string) int {
	return slices.IndexFunc(events, func(e *cot.Event) bool { return e.IsChat() && e.Remarks() == text })
}

// answer sends a chat message the way ATAK answers a contact: by callsign, with the contact's uid inside the chat.
func answer(s *Server, from *Client, contact *cot.Event, text string) {
	callsign := contact.Callsign()
	s.hub.Publish(NewMessage(cot.Chat(from.UID(), from.Callsign(), callsign, contact.UID, text, []cot.Dest{{Callsign: callsign}}), from, from.InMask()))
}

func chatHistory(t *testing.T, s *Server, who map[string]string) string {
	t.Helper()
	status, body := doReq(t, http.DefaultClient, "GET", plainURL(s, "/api/cot/history?type=b-t-f"), nil, who)
	if status != http.StatusOK {
		t.Fatalf("history: %d %s", status, body)
	}
	return string(body)
}

func TestADeviceCanAnswerSomebodyOnTheWebPage(t *testing.T) {
	s := newTestServer(t, nil)
	alice := addMember(t, s, "alice", "Blue")
	carol := addMember(t, s, "carol", "Blue")
	addMember(t, s, "bob", "Blue")
	addMember(t, s, "mallory", "Blue")
	bob := signedInDevice(t, s, "bob", "B", "Bravo")
	namesake := signedInDevice(t, s, "mallory", "MAL", "alice")
	received(bob)

	writeFromThePage(t, s, alice, "where are you", "Bravo")
	events := received(bob)
	contact, chat := webContactIn(events, "alice"), chatIn(events, "where are you")
	if contact < 0 || chat < 0 || contact > chat {
		t.Fatalf("the device was told about alice at %d and got the message at %d of %d", contact, chat, len(events))
	}
	received(namesake)
	answer(s, bob, events[contact], "at the bridge")
	if chatIn(received(namesake), "at the bridge") >= 0 {
		t.Error("the answer went to a device that calls itself alice")
	}
	waitFor(t, "the answer on alice's page", 5*time.Second, func() bool {
		return strings.Contains(chatHistory(t, s, alice), "at the bridge")
	})
	if strings.Contains(chatHistory(t, s, carol), "at the bridge") {
		t.Error("somebody else can read the answer")
	}
	if waiting := s.chats.db.Len(); waiting != 0 {
		t.Errorf("%d answers wait for a device that calls itself alice", waiting)
	}
}

func TestReturningDevicesHearAgainWhoWroteToThem(t *testing.T) {
	dir := t.TempDir()
	s := newTestServerIn(t, dir, nil)
	alice, dora := addMember(t, s, "alice", "Blue"), addMember(t, s, "dora", "Blue")
	for name, group := range map[string]string{"bob": "Blue", "carol": "Blue", "rita": "Red"} {
		addMember(t, s, name, group)
	}
	signedInDevice(t, s, "bob", "B", "Bravo")
	writeFromThePage(t, s, alice, "to bob", "Bravo")
	writeFromThePage(t, s, dora, "to all", allChatRooms)
	s.Stop()

	s = newTestServerIn(t, dir, nil)
	for _, device := range []struct {
		user, uid, callsign string
		knows               []bool
	}{
		{"bob", "B", "Bravo", []bool{true, true}},
		{"carol", "C", "Charlie", []bool{false, true}},
		{"rita", "R", "Romeo", []bool{false, false}},
	} {
		events := received(signedInDevice(t, s, device.user, device.uid, device.callsign))
		if knows := []bool{webContactIn(events, "alice") >= 0, webContactIn(events, "dora") >= 0}; !slices.Equal(knows, device.knows) {
			t.Errorf("%s was told about alice and dora: %v", device.callsign, knows)
		}
	}
}

func TestAMessageThatWaitedArrivesAfterItsSenderIsKnown(t *testing.T) {
	s := newTestServer(t, nil)
	alice := addMember(t, s, "alice", "Blue")
	addMember(t, s, "bob", "Blue")
	bob := signedInDevice(t, s, "bob", "B", "Bravo")
	s.hub.Remove(bob)
	waitFor(t, "the device to leave", 5*time.Second, func() bool { return s.hub.ByUID("B") == nil })
	writeFromThePage(t, s, alice, "call me back", "Bravo")
	events := received(signedInDevice(t, s, "bob", "B", "Bravo"))
	contact, chat := webContactIn(events, "alice"), chatIn(events, "call me back")
	if contact < 0 || chat < 0 || contact > chat {
		t.Errorf("the device was told about alice at %d and got the message at %d of %d", contact, chat, len(events))
	}
}

func TestDevicesCannotPretendToBeSomebodyOnTheWebPage(t *testing.T) {
	s := newTestServer(t, nil)
	addMember(t, s, "mallory", "Blue")
	addMember(t, s, "bob", "Blue")
	mallory := signedInDevice(t, s, "mallory", "MAL", "Mike")
	pretended := webContact((&Identity{Name: "alice"}).WebUID(), "alice", nil)
	s.hub.Publish(NewMessage(pretended, mallory, mallory.InMask()))
	if webContactIn(received(signedInDevice(t, s, "bob", "B", "Bravo")), "alice") >= 0 {
		t.Error("the server announced a contact that a device made up")
	}
}

func TestOldWebContactsAreForgotten(t *testing.T) {
	s := newTestServer(t, nil)
	alice := addMember(t, s, "alice", "Blue")
	addMember(t, s, "bob", "Blue")
	writeFromThePage(t, s, alice, "to all", allChatRooms)
	for _, key := range s.webContacts.Keys() {
		contact, _ := s.webContacts.Get(key)
		contact.Expires = time.Now().Add(-time.Second)
		if err := s.webContacts.Put(key, contact); err != nil {
			t.Fatal(err)
		}
	}
	if webContactIn(received(signedInDevice(t, s, "bob", "B", "Bravo")), "alice") >= 0 {
		t.Error("an expired contact was announced")
	}
	if left := s.webContacts.Len(); left != 0 {
		t.Errorf("%d expired contacts were kept", left)
	}
}
