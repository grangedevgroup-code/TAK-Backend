package plugin

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/websocket"
)

const testToken = "plugin-token"

func loadFrom(t *testing.T, url string) *Plugin {
	t.Helper()
	for name, value := range map[string]string{
		"PLUGIN": "weather radar", "SERVER_NAME": "Test TAK", "URL": url + "/", "TOKEN": testToken, "PLUGIN_DATA": t.TempDir(),
		"STREAM_URL": "ws" + strings.TrimPrefix(url, "http") + "/api/stream", "PLUGIN_SETTINGS": `{"city":"Olympia","minutes":" 15 ","alerts":"on","quiet":"no"}`,
	} {
		t.Setenv("GOLANGTAKSERVER_"+name, value)
	}
	p, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	p.Log = log.New(io.Discard, "", 0)
	return p
}

func TestLoadReadsTheServerDetails(t *testing.T) {
	if _, err := Load(); !errors.Is(err, ErrNotPlugin) {
		t.Errorf("without the server details Load gave %v", err)
	}
	t.Setenv("GOLANGTAK_URL", "http://old-name")
	t.Setenv("GOLANGTAK_TOKEN", "old")
	if p, err := Load(); err != nil || p.URL != "http://old-name" {
		t.Errorf("the older variable names gave %v", err)
	}
	ca := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(ca, []byte("no certificate"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GOLANGTAKSERVER_CA", ca)
	p := loadFrom(t, "http://127.0.0.1:1")
	if p.tls.RootCAs == nil {
		t.Error("the server's certificate authority was not loaded")
	}
	if p.Setting("city", "") != "Olympia" || p.Setting("none", "fallback") != "fallback" || p.SettingInt("minutes", 0) != 15 || p.SettingInt("city", 7) != 7 {
		t.Errorf("the settings are %v", p.Settings)
	}
	if !p.SettingBool("alerts", false) || p.SettingBool("quiet", true) || !p.SettingBool("none", true) {
		t.Error("the checkbox settings are wrong")
	}
	if got := p.PagePath("/map"); got != "/plugins/weather%20radar/map" {
		t.Errorf("the page path is %s", got)
	}
	t.Setenv("GOLANGTAKSERVER_PLUGIN_SETTINGS", "[")
	if _, err := Load(); err == nil {
		t.Error("unreadable settings were accepted")
	}
}

func TestCallsToTheServer(t *testing.T) {
	type call struct{ method, path, kind, body string }
	var last call
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		last = call{r.Method, r.URL.Path, r.Header.Get("Content-Type"), string(body)}
		switch {
		case r.Header.Get("Authorization") != "Bearer "+testToken:
			w.WriteHeader(http.StatusUnauthorized)
		case strings.Contains(string(body), "refuse"):
			http.Error(w, "not allowed", http.StatusForbidden)
		default:
			io.WriteString(w, `{"uid":"MARK-1"}`)
		}
	}))
	defer srv.Close()
	p, ctx := loadFrom(t, srv.URL), t.Context()
	if err := p.Chat(ctx, "Mia", "hello"); err != nil || last.path != "/api/chat" || !strings.Contains(last.body, `"sender":"weather radar"`) || last.kind != "application/json" {
		t.Errorf("chat sent %+v, error %v", last, err)
	}
	p.Name = ""
	if err := p.Chat(ctx, "", "hello"); err != nil || !strings.Contains(last.body, `"sender":"Server"`) {
		t.Errorf("chat without a name sent %+v, error %v", last, err)
	}
	if err := p.SendCoT(ctx, "<event/>"); err != nil || last.path != "/api/cot" || last.body != "<event/>" {
		t.Errorf("sending an event sent %+v, error %v", last, err)
	}
	if uid, err := p.PlaceMarker(ctx, Marker{Callsign: "Gate"}); err != nil || uid != "MARK-1" {
		t.Errorf("the marker is %q, error %v", uid, err)
	}
	var refused *APIError
	if _, err := p.PlaceMarker(ctx, Marker{Callsign: "refuse"}); !errors.As(err, &refused) || refused.Status != http.StatusForbidden || err.Error() != "HTTP 403: not allowed" {
		t.Errorf("a refused marker gave %v", err)
	}
	for _, body := range []any{[]byte("raw"), strings.NewReader("raw")} {
		if err := p.Do(ctx, http.MethodPut, "/x", body, nil); err != nil || last.body != "raw" {
			t.Errorf("a raw body sent %+v, error %v", last, err)
		}
	}
	if err := p.Do(ctx, http.MethodPost, "/x", make(chan int), nil); err == nil {
		t.Error("a body that is not JSON was sent")
	}
	if err := p.Do(ctx, "bad method", "/x", nil, nil); err == nil {
		t.Error("a bad method was sent")
	}
	srv.Close()
	if err := p.Do(ctx, http.MethodGet, "/x", nil, nil); err == nil {
		t.Error("a stopped server answered")
	}
}

func socketServer(t *testing.T, serve func(r *http.Request, conn *websocket.Conn)) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			t.Error(err)
			return
		}
		defer conn.CloseNow()
		serve(r, conn)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestTheRetryDelayStartsOverAfterALongConnection(t *testing.T) {
	var retry retryDelay
	const failed = 0
	for _, step := range []struct{ connected, want time.Duration }{
		{failed, time.Second}, {failed, 2 * time.Second}, {failed, 4 * time.Second}, {failed, 8 * time.Second}, {failed, 16 * time.Second},
		{failed, maxRetryDelay}, {failed, maxRetryDelay}, {time.Hour, time.Second}, {failed, 2 * time.Second},
	} {
		if got := retry.next(step.connected); got != step.want {
			t.Errorf("after a connection of %s the wait is %s, want %s", step.connected, got, step.want)
		}
	}
}

func TestEventsReconnect(t *testing.T) {
	srv := socketServer(t, func(r *http.Request, conn *websocket.Conn) {
		if r.URL.Query().Get("format") != "full" || r.Header.Get("Authorization") != "Bearer "+testToken {
			t.Errorf("the stream was opened as %s", r.URL)
		}
		conn.WriteText("not an event")
		conn.WriteText(`{"uid":"PHONE-1","type":"a-f-G-U-C"}`)
		conn.WriteText(`{"uid":"CHAT-1","type":"b-t-f"}`)
	})
	p := loadFrom(t, srv.URL)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	devices, chats := 0, 0
	err := p.Events(ctx, true, func(e Event) {
		if e.IsDevice() {
			devices++
		}
		if e.IsChat() {
			chats++
		}
		if chats == 2 {
			cancel()
		}
	})
	if !errors.Is(err, context.Canceled) || devices != 2 || chats != 2 {
		t.Errorf("received %d devices and %d chats, error %v", devices, chats, err)
	}
	srv.Close()
	soon, stop := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer stop()
	if err := p.Events(soon, false, nil); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("a stopped server gave %v", err)
	}
	p.StreamURL = ""
	if err := p.Events(ctx, false, nil); err == nil {
		t.Error("events without a stream address started")
	}
}

func TestInterceptAnswersEveryMessage(t *testing.T) {
	answers := make(chan string, 3)
	srv := socketServer(t, func(r *http.Request, conn *websocket.Conn) {
		if q := r.URL.Query(); r.URL.Path != "/api/plugins/intercept" || q.Get("types") != "a-f,b-t" || q.Get("timeoutMs") != "500" {
			t.Errorf("the interceptor was opened as %s", r.URL)
		}
		conn.WriteText("not a message")
		for _, uid := range []string{"keep", "drop", "change"} {
			conn.WriteText(`{"id":1,"uid":"` + uid + `","xml":"<a/>"}`)
			_, data, err := conn.ReadMessage()
			if err != nil {
				return
			}
			answers <- string(data)
		}
	})
	p := loadFrom(t, srv.URL)
	ctx, cancel := context.WithTimeout(t.Context(), 1500*time.Millisecond)
	defer cancel()
	seen := 0
	err := p.Intercept(ctx, []string{"a-f", "b-t"}, 500*time.Millisecond, func(m Intercepted) Verdict {
		if seen++; seen > 3 {
			cancel()
		}
		return Verdict{Drop: m.UID == "drop", XML: map[string]string{"change": "<b/>"}[m.UID]}
	})
	if !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("the interceptor ended with %v", err)
	}
	for _, want := range []string{"pass", "drop", "replace"} {
		var got struct{ Action, XML string }
		if err := json.Unmarshal([]byte(<-answers), &got); err != nil || got.Action != want || (want == "replace") != (got.XML == "<b/>") {
			t.Errorf("the answer is %+v, want %s", got, want)
		}
	}
	srv.Close()
	soon, stop := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer stop()
	if err := p.Intercept(soon, nil, 0, nil); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("a stopped server gave %v", err)
	}
	p.StreamURL = ""
	if err := p.Intercept(ctx, nil, 0, nil); err == nil {
		t.Error("an interceptor without a stream address started")
	}
}

func TestPluginPages(t *testing.T) {
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	if _, ok := UserOf(r); ok {
		t.Error("a request without the server's headers has a user")
	}
	r.Header.Set("X-GolangTAKServer-User", "mia")
	r.Header.Set("X-GolangTAKServer-Admin", "true")
	r.Header.Set("X-GolangTAKServer-Groups", "Red, Blue,")
	if u, ok := UserOf(r); !ok || u.Name != "mia" || !u.Admin || strings.Join(u.Groups, "|") != "Red|Blue" {
		t.Errorf("the user is %+v", u)
	}
	p := &Plugin{}
	if err := p.Serve(t.Context(), nil); err == nil {
		t.Error("pages without an address were served")
	}
	p.HTTPAddr = "0.0.0.0:80"
	if err := p.Serve(t.Context(), nil); err == nil {
		t.Error("pages were served to the whole network")
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	p.HTTPAddr = ln.Addr().String()
	if err := p.Serve(t.Context(), nil); err == nil {
		t.Error("a taken address was served")
	}
	ln.Close()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() {
		done <- p.Serve(ctx, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, "radar") }))
	}()
	for deadline := time.Now().Add(5 * time.Second); ; {
		resp, err := http.Get("http://" + p.HTTPAddr)
		if err == nil {
			body, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			if string(body) != "radar" {
				t.Errorf("the page says %q", body)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal(err)
		}
	}
	cancel()
	if err := <-done; err != nil {
		t.Errorf("stopping the pages gave %v", err)
	}
}
