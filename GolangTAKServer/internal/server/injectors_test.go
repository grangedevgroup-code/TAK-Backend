package server

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/cot"
)

func TestCotInjectors(t *testing.T) {
	s := newTestServer(t, nil)
	a := adminToken(t, s)
	base := plainURL(s, "/Marti/api/injectors/cot/uid")
	if st, _ := doReq(t, http.DefaultClient, "POST", base, strings.NewReader(`{"uid":"ANDROID-cam","toInject":"<__video url=\"rtsp://cam/1\"/>"}`), nil); st != http.StatusForbidden &&
		st != http.StatusUnauthorized {
		t.Fatalf("anonymous injector create: %d", st)
	}
	if st, _ := doReq(t, http.DefaultClient, "POST", base, strings.NewReader(`{"uid":"x","toInject":"<broken"}`), a); st != http.StatusBadRequest {
		t.Fatal("malformed XML accepted")
	}
	if st, body := doReq(t, http.DefaultClient, "POST", base, strings.NewReader(`{"uid":"ANDROID-cam","toInject":"<__video url=\"rtsp://cam/1\"/>"}`), a); st != 200 {
		t.Fatalf("create: %d %s", st, body)
	}
	recv := dialTCP(t, s)
	recv.send(saXML("ANDROID-recv", "RECV", 1, 1))
	time.Sleep(200 * time.Millisecond)
	cam := dialTCP(t, s)
	cam.send(saXML("ANDROID-cam", "CAM", 2, 2))
	got := recv.expect(func(e *cot.Event) bool { return e.UID == "ANDROID-cam" }, "camera position")
	if v := got.D("__video"); v == nil || v.Attr("url") != "rtsp://cam/1" {
		t.Fatalf("injected detail missing: %s", got.String())
	}
	_, body := doReq(t, http.DefaultClient, "GET", base+"/ANDROID-cam", nil, a)
	if !strings.Contains(string(body), "rtsp://cam/1") {
		t.Fatalf("get: %s", body)
	}
	q := url.Values{"uid": {"ANDROID-cam"}, "toInject": {`<__video url="rtsp://cam/1"/>`}}
	if st, _ := doReq(t, http.DefaultClient, "DELETE", base+"?"+q.Encode(), nil, a); st != 200 {
		t.Fatal("delete failed")
	}
	if len(s.injectorsFor("")) != 0 {
		t.Fatal("injector still stored")
	}
}
