package update

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestNewerComparesVersions(t *testing.T) {
	cases := []struct {
		a, b string
		want bool
	}{
		{"1.6.0", "1.5.0", true}, {"1.5.1", "1.5.0", true}, {"2.0.0", "1.19.19", true},
		{"1.5.0", "1.5.0", false}, {"1.4.9", "1.5.0", false}, {"1.10.0", "1.9.0", true},
		{"1.6.0", "dev", false}, {"x", "1.0.0", false},
	}
	for _, c := range cases {
		if got := Newer(c.a, c.b); got != c.want {
			t.Errorf("Newer(%q, %q) = %v", c.a, c.b, got)
		}
	}
}

// signRelease trusts a new test key and signs a checksum list with it.
func signRelease(t *testing.T, version, sums string) string {
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	old := trustedKey
	trustedKey = pub
	t.Cleanup(func() { trustedKey = old })
	return base64.StdEncoding.EncodeToString(ed25519.Sign(priv, signedText(version, []byte(sums))))
}

func fakeReleases(t *testing.T, binary []byte, badSum bool) *httptest.Server {
	asset := AssetName()
	sum := sha256.Sum256(binary)
	sumHex := hex.EncodeToString(sum[:])
	if badSum {
		sumHex = hex.EncodeToString(make([]byte, 32))
	}
	sums := fmt.Sprintf("%s  golangtakserver-other\n%s  %s\n", hex.EncodeToString(make([]byte, 32)), sumHex, asset)
	signature := signRelease(t, "1.6.0", sums)
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/releases":
			list := []map[string]any{
				{"tag_name": "rusttak-v9.0.0", "assets": []any{}},
				{"tag_name": "golangtakserver-v1.7.0", "prerelease": true, "assets": []any{}},
				{
					"tag_name": "golangtakserver-v1.6.0",
					"html_url": "https://example.org/1.6.0",
					"assets": []map[string]string{
						{"name": asset, "browser_download_url": srv.URL + "/bin"},
						{"name": "SHA256SUMS", "browser_download_url": srv.URL + "/sums"},
						{"name": "SHA256SUMS.sig", "browser_download_url": srv.URL + "/signature"},
					},
				},
				{"tag_name": "golangtakserver-v1.5.0", "assets": []any{}},
			}
			json.NewEncoder(w).Encode(list)
		case "/bin":
			w.Write(binary)
		case "/sums":
			fmt.Fprint(w, sums)
		case "/signature":
			fmt.Fprint(w, signature)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	t.Setenv("GOLANGTAKSERVER_UPDATE_API", srv.URL+"/releases")
	return srv
}

func TestLatestAndInstall(t *testing.T) {
	binary := []byte("new program build")
	fakeReleases(t, binary, false)
	rel, err := Latest(context.Background(), http.DefaultClient)
	if err != nil {
		t.Fatal(err)
	}
	if rel.Version != "1.6.0" || rel.URL != "https://example.org/1.6.0" {
		t.Fatalf("picked %+v", rel)
	}
	target := filepath.Join(t.TempDir(), "golangtakserver")
	os.WriteFile(target, []byte("old program"), 0o755)
	if err := rel.Install(context.Background(), http.DefaultClient, target); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(target)
	if string(got) != string(binary) {
		t.Fatalf("installed %q", got)
	}
}

func TestInstallRejectsBadChecksum(t *testing.T) {
	fakeReleases(t, []byte("tampered"), true)
	rel, err := Latest(context.Background(), http.DefaultClient)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	target := filepath.Join(dir, "golangtakserver")
	os.WriteFile(target, []byte("old program"), 0o755)
	if err := rel.Install(context.Background(), http.DefaultClient, target); err == nil {
		t.Fatal("tampered download installed")
	}
	got, _ := os.ReadFile(target)
	if string(got) != "old program" {
		t.Fatal("old program was replaced")
	}
	left, _ := filepath.Glob(filepath.Join(dir, ".update-*"))
	if len(left) != 0 {
		t.Fatalf("temporary files left: %v", left)
	}
}
