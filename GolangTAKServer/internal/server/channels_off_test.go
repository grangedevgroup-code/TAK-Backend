package server

import (
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestNothingFromAUserWithChannelsOffIsPublic(t *testing.T) {
	s := newTestServer(t, nil)
	blue, other := addMember(t, s, "blue", "Blue"), addMember(t, s, "other", "Blue")
	const both = `[{"name":"Blue","direction":"IN","active":false},{"name":"Blue","direction":"OUT","active":false}]`
	marker := string(testEvent(t, "OFF-POSTED", "PRIVPOST").XML())
	runCalls(t, s, blue, []apiCall{
		{"PUT", "/Marti/api/groups/active?clientUid=B-1", both, 200, ""},
		{"POST", "/api/cot", marker, 200, "OFF-POSTED"},
		{"POST", "/api/markers", `{"uid":"OFF-MARKER","name":"PRIVMARK","lat":1,"lon":1}`, 200, "OFF-MARKER"},
		{"POST", "/api/chat", `{"message":"PRIVCHAT"}`, 200, "ok"},
	})
	waitFor(t, "the events to be stored", 5*time.Second, func() bool {
		return len(storedEvents(t, s.history, historyQuery{UID: "OFF-POSTED", Limit: 1})) > 0 && len(storedEvents(t, s.history, historyQuery{UID: "OFF-MARKER", Limit: 1})) > 0
	})
	for name, headers := range map[string]map[string]string{"a guest": nil, "a member of the group": other} {
		for _, path := range []string{
			"/Marti/api/cot/xml/OFF-POSTED", "/Marti/api/cot/xml/OFF-MARKER", "/api/map", "/api/cot/latest", "/api/cot/history", "/api/kml", "/api/chat",
		} {
			status, body := doReq(t, http.DefaultClient, "GET", plainURL(s, path), nil, headers)
			if status == 200 && (strings.Contains(string(body), "PRIV") || strings.Contains(string(body), "OFF-")) {
				t.Errorf("%s sees it at %s: %.200s", name, path, body)
			}
		}
	}
}
