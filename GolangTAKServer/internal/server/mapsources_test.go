package server

import (
	"encoding/xml"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
)

const mapFilesPerDevice = 6

// mapsIn counts the map files of a package that its manifest names too.
func mapsIn(t *testing.T, data []byte) int {
	t.Helper()
	files, _ := packageContents(t, data)
	manifest := string(files["manifest.xml"])
	found := 0
	for name, content := range files {
		if !strings.Contains(string(content), "<customMapSource>") {
			continue
		}
		found++
		if !strings.Contains(manifest, `zipEntry="maps/`+name+`"`) {
			t.Errorf("%s is not in the manifest, so ATAK would not import it", name)
		}
	}
	return found
}

func enrollmentProfile(t *testing.T, s *Server, enrollment bool) []byte {
	t.Helper()
	entries, err := s.buildProfile(httptest.NewRequest("GET", "/Marti/api/tls/profile/enrollment", nil), enrollment, 0)
	if err != nil {
		t.Fatal(err)
	}
	data, err := buildZip(entries)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestDevicesGetMapsWithTheirConnection(t *testing.T) {
	s := newTestServer(t, nil)
	if _, err := s.dir.AddUser("bob", "password-123", false, nil); err != nil {
		t.Fatal(err)
	}
	for _, wanted := range []int{mapFilesPerDevice, 0} {
		if _, err := s.UpdateConfig(func(c *Config) error { c.MapSources = wanted > 0; return nil }); err != nil {
			t.Fatal(err)
		}
		for _, kind := range []PackageKind{PackageCert, PackageEnroll, PackageTCP} {
			data, _, err := s.BuildPackage(kind, "bob", "tak.example.org")
			if err != nil {
				t.Fatalf("%s: %v", kind, err)
			}
			if got := mapsIn(t, data); got != wanted {
				t.Errorf("%s package: %d maps instead of %d", kind, got, wanted)
			}
		}
		if got := mapsIn(t, enrollmentProfile(t, s, true)); got != wanted {
			t.Errorf("enrollment profile: %d maps instead of %d", got, wanted)
		}
	}
}

// A device that connects again already has the maps.
func TestMapsAreNotSentOnEveryConnection(t *testing.T) {
	s := newTestServer(t, nil)
	entries, err := s.buildProfile(httptest.NewRequest("GET", "/Marti/api/device/profile/connection", nil), false, 0)
	if err != nil || entries != nil {
		t.Errorf("a server without profiles sent %d files, %v", len(entries), err)
	}
}

func TestMapFilesAreWhatATAKReads(t *testing.T) {
	names := map[string]bool{}
	for _, m := range deviceMapSources {
		var file struct {
			XMLName  xml.Name `xml:"customMapSource"`
			Name     string   `xml:"name"`
			MinZoom  int      `xml:"minZoom"`
			MaxZoom  int      `xml:"maxZoom"`
			TileType string   `xml:"tileType"`
			URL      string   `xml:"url"`
			Parts    string   `xml:"serverParts"`
		}
		if err := xml.Unmarshal([]byte(m.xml()), &file); err != nil {
			t.Fatalf("%s: %v", m.Name, err)
		}
		if file.Name != m.Name || file.URL != m.URL || file.MaxZoom != m.MaxZoom || file.MinZoom != 0 || names[file.Name] {
			t.Errorf("%s reads as %+v", m.Name, file)
		}
		names[file.Name] = true
		if file.TileType != "jpg" && file.TileType != "png" {
			t.Errorf("%s has pictures of type %q", m.Name, file.TileType)
		}
		if strings.Contains(file.URL, "{$serverpart}") != (file.Parts != "") {
			t.Errorf("%s names server parts %q for %s", m.Name, file.Parts, file.URL)
		}
		tile, err := url.Parse(strings.NewReplacer("{$serverpart}", "1", "{$x}", "20789", "{$y}", "46081", "{$z}", "17").Replace(file.URL))
		if err != nil || tile.Scheme != "https" || strings.ContainsAny(tile.String(), "{}$") {
			t.Errorf("%s asks for %v, %v", m.Name, tile, err)
		}
	}
}

func TestSettingsFromAnOlderVersionSendMaps(t *testing.T) {
	dir := t.TempDir()
	for text, want := range map[string]bool{`{"name":"Ops"}`: true, `{"name":"Ops","mapSources":false}`: false} {
		if err := os.WriteFile(ConfigPath(dir), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		cfg, err := LoadConfig(dir)
		if err != nil || cfg.MapSources != want {
			t.Errorf("%s gives %v, %v", text, cfg.MapSources, err)
		}
	}
}
