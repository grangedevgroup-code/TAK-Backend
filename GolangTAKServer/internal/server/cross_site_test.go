package server

import (
	"maps"
	"net/http"
	"testing"
)

func TestOtherWebsitesCannotUseASignedInBrowser(t *testing.T) {
	s := newTestServer(t, func(c *Config) {
		c.Web.CORSOrigins = []string{"*", "https://ops.example"}
	})
	signIns := map[string]map[string]string{"a token": adminHeaders(t, s), "a password": basicAuth("boss", "boss-password")}
	upgrade := map[string]string{"Connection": "Upgrade", "Upgrade": "websocket", "Sec-WebSocket-Version": "13", "Sec-WebSocket-Key": "dGhlIHNhbXBsZSBub25jZQ=="}
	for _, call := range []struct {
		from    map[string]string
		refused bool
	}{
		{map[string]string{}, false},
		{map[string]string{"Origin": plainURL(s, "")}, false},
		{map[string]string{"Origin": "null", "Sec-Fetch-Site": "same-origin"}, false},
		{map[string]string{"Origin": "https://ops.example", "Sec-Fetch-Site": "cross-site"}, false},
		{map[string]string{"Origin": "https://evil.example"}, true},
		{map[string]string{"Origin": "https://evil.example", "Sec-Fetch-Site": "cross-site"}, true},
		{map[string]string{"Origin": "null"}, true},
		{map[string]string{"Sec-Fetch-Site": "same-site"}, true},
	} {
		for way, signIn := range signIns {
			headers := maps.Clone(signIn)
			maps.Copy(headers, call.from)
			want := http.StatusOK
			if call.refused && way == "a password" {
				want = http.StatusForbidden
			}
			if st, body := doReq(t, http.DefaultClient, "POST", plainURL(s, "/api/users/boss/revoke"), nil, headers); st != want {
				t.Errorf("a change from %v signed in with %s: %d %s", call.from, way, st, body)
			}
			if st, body := doReq(t, http.DefaultClient, "GET", plainURL(s, "/api/me"), nil, headers); st != http.StatusOK {
				t.Errorf("a read from %v signed in with %s: %d %s", call.from, way, st, body)
			}
			if want == http.StatusForbidden {
				maps.Copy(headers, upgrade)
				if st, body := doReq(t, http.DefaultClient, "GET", plainURL(s, "/api/stream"), nil, headers); st != want {
					t.Errorf("a live connection from %v: %d %s", call.from, st, body)
				}
			}
		}
	}
}
