package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/cot"
)

func alertEvent(uid, kind string, isCancel bool) *cot.Event {
	e := cot.New(uid, "b-a-o-tbl", "h-e", time.Minute)
	e.Point = cot.Point{Lat: 1, Lon: 2}
	if isCancel {
		e.Type = "b-a-o-can"
		e.Detail.AddNew("emergency", "cancel", "true").Text = "WOLF"
		return e
	}
	e.Detail.AddNew("emergency", "type", kind).Text = "WOLF"
	return e
}

func TestAnAlertRaisedAgainAfterACancelIsSent(t *testing.T) {
	var got []string
	sent := sentAlerts{}
	for _, e := range []*cot.Event{
		alertEvent("A-1", "911 Alert", false), alertEvent("A-1", "911 Alert", false), alertEvent("A-1", "", true), alertEvent("A-1", "", true),
		alertEvent("A-1", "911 Alert", false), alertEvent("A-1", "In Contact", false), alertEvent("A-2", "911 Alert", false),
	} {
		if !sent.isRepeat(e) {
			got = append(got, e.UID+" "+telegramAlertKind(e))
		}
	}
	want := []string{"A-1 911 Alert", "A-1 Emergency canceled", "A-1 911 Alert", "A-1 In Contact", "A-2 911 Alert"}
	if !slices.Equal(got, want) {
		t.Errorf("sent %q, want %q", got, want)
	}
	cancel := alertEvent("C-1", "", true)
	cancel.Detail.AddNew("link", "uid", "A-2")
	if sent.isRepeat(cancel) || sent.isRepeat(alertEvent("A-2", "911 Alert", false)) {
		t.Error("an alert canceled by an event with another uid was not sent again")
	}
}

func TestOldAlertsAreForgotten(t *testing.T) {
	sent := sentAlerts{}
	for i := range maxRememberedAlerts {
		sent[strconv.Itoa(i)] = sentAlert{kind: "911 alert", at: time.Now().Add(-alertQuietTime)}
	}
	if sent.isRepeat(alertEvent("5", "911 alert", false)) || len(sent) != 1 {
		t.Errorf("%d alerts are remembered, want 1", len(sent))
	}
}

func TestAlertsAreNamedByTheirKind(t *testing.T) {
	for kind, want := range map[string]string{"b-a-o-tbl": "911 alert", "b-a-g": "Geofence breach", "b-a-o-can": "Emergency canceled", "b-a-x": "Alert"} {
		e := cot.New("K-1", kind, "h-e", time.Minute)
		e.Point = cot.Point{Lat: 1, Lon: 2}
		if got := telegramAlertText(e); got != want+": K-1 at 1.00000, 2.00000" {
			t.Errorf("%s is sent as %q", kind, got)
		}
	}
}

func TestAnAlertThatCouldNotBeSentIsTriedOnItsNextRepeat(t *testing.T) {
	texts := make(chan string, 10)
	failures := 1
	bot := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/sendMessage") {
			w.Write([]byte(`{"ok":true,"result":[]}`))
			return
		}
		var body struct{ Text string }
		json.NewDecoder(r.Body).Decode(&body)
		texts <- body.Text
		if failures > 0 {
			failures--
			w.WriteHeader(http.StatusTooManyRequests)
			w.Write([]byte(`{"ok":false,"description":"Too Many Requests: TEST-TOKEN"}`))
			return
		}
		w.Write([]byte(`{"ok":true,"result":{}}`))
	}))
	defer bot.Close()
	s := newTestServer(t, func(c *Config) {
		c.Telegram = TelegramConfig{Enabled: true, Token: "TEST-TOKEN", ChatID: "-1001", Alerts: true, APIURL: bot.URL}
	})
	tak := dialTCP(t, s)
	tak.send(saXML("ANDROID-tg", "WOLF", 1, 2))
	for range 2 {
		tak.send(alertEvent("ANDROID-tg-9-1-1", "911 Alert", false).String())
		select {
		case text := <-texts:
			if !strings.HasPrefix(text, "911 Alert") {
				t.Fatalf("sent %q", text)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("the alert was not sent")
		}
		waitFor(t, "the answer to be handled", 5*time.Second, func() bool {
			s.telegram.mu.Lock()
			defer s.telegram.mu.Unlock()
			return s.telegram.sendErr != "" || s.telegram.out.Load() > 0
		})
	}
	waitFor(t, "the repeat to be counted", 5*time.Second, func() bool { return s.telegram.out.Load() == 1 })
	runCalls(t, s, feedAdmin(t, s), []apiCall{{"GET", "/api/telegram", "", 200, `"error":""`}})
}
