package server

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"image/png"
	"net/http"
	"testing"
)

func TestIconsetsListKeepsAtakIconTypes(t *testing.T) {
	s := newTestServer(t, nil)
	headers := adminToken(t, s)
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	f, _ := zw.Create("iconset.xml")
	f.Write([]byte(`<iconset version="1" name="Google" uid="f7f71666-8b28-4b57-9fbb-e38e61d33b79">` +
		`<icon name="airports.png" type2525b="a-u-A"/></iconset>`))
	for _, name := range []string{"Google/airports.png", "Google/red-pushpin.png"} {
		f, _ = zw.Create(name)
		png.Encode(f, renderTypeIcon("a-u-G", "", "", false))
	}
	zw.Close()
	upload := map[string]string{"Authorization": headers["Authorization"], "Content-Type": "application/zip"}
	if status, body := doReq(t, http.DefaultClient, "POST", plainURL(s, "/Marti/api/iconset"), &buf, upload); status != 200 {
		t.Fatalf("upload: %d %s", status, body)
	}
	status, body := doReq(t, http.DefaultClient, "GET", plainURL(s, "/api/iconsets"), nil, headers)
	var sets []iconsetSummary
	if status != http.StatusOK || json.Unmarshal(body, &sets) != nil || len(sets) != 1 {
		t.Fatalf("list: %d %s", status, body)
	}
	types := map[string]string{}
	for _, ic := range sets[0].Icons {
		types[ic.Name] = ic.Type
	}
	if sets[0].Name != "Google" || types["airports.png"] != "a-u-A" || types["red-pushpin.png"] != "" {
		t.Fatalf("icons lost their types: %+v", sets[0])
	}
}
