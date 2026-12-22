package server

import (
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestStoredCotXMLIsServedUnderASandboxPolicy(t *testing.T) {
	s := newTestServer(t, nil)
	admin := adminToken(t, s)
	device := dialTCP(t, s)
	script := `<x:script xmlns:x="http://www.w3.org/1999/xhtml">window.name="ran"</x:script>`
	device.send(strings.Replace(saXML("ANDROID-script", "SCRIPT", 1, 1), "</detail>", script+"</detail>", 1))

	req, _ := http.NewRequest("GET", plainURL(s, "/Marti/api/cot/xml/ANDROID-script"), nil)
	for k, v := range admin {
		req.Header.Set(k, v)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode == http.StatusOK {
			if policy := resp.Header.Get("Content-Security-Policy"); !strings.HasPrefix(policy, "sandbox") {
				t.Fatalf("stored CoT XML is served without a sandbox policy: %q", policy)
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("stored event never appeared: %d", resp.StatusCode)
		}
		time.Sleep(50 * time.Millisecond)
	}
}
