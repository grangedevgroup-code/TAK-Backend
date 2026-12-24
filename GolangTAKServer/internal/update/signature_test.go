package update

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSignatureCoversOneVersionOfOneList(t *testing.T) {
	sums := "abc  golangtakserver-linux-amd64\n"
	foreign := signRelease(t, "1.6.0", sums)
	signature := signRelease(t, "1.6.0", sums)
	if err := verifySums("1.6.0", []byte(sums), signature+"\n"); err != nil {
		t.Fatal(err)
	}
	cases := map[string]struct{ version, sums, signature string }{
		"another version":   {"1.7.0", sums, signature},
		"another list":      {"1.6.0", "def" + sums, signature},
		"an empty one":      {"1.6.0", sums, ""},
		"an unreadable one": {"1.6.0", sums, "not base64!"},
		"another key":       {"1.6.0", sums, foreign},
	}
	for name, c := range cases {
		if verifySums(c.version, []byte(c.sums), c.signature) == nil {
			t.Errorf("accepted a signature for %s", name)
		}
	}
}

func TestInstallRefusesUnsignedAndForeignReleases(t *testing.T) {
	fakeReleases(t, []byte("new program"), false)
	target := filepath.Join(t.TempDir(), "golangtakserver")
	if err := os.WriteFile(target, []byte("old program"), 0o600); err != nil {
		t.Fatal(err)
	}
	refuse := func(rel Release, want string) {
		t.Helper()
		err := rel.Install(context.Background(), http.DefaultClient, target)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("got %v, want an error about %q", err, want)
		}
		if got, _ := os.ReadFile(target); string(got) != "old program" {
			t.Fatal("the old program was replaced")
		}
	}
	rel, err := Latest(context.Background(), http.DefaultClient)
	if err != nil {
		t.Fatal(err)
	}
	trustedKey = mustParseKey(releaseKey)
	refuse(rel, "release key")
	delete(rel.assets, signatureAsset)
	refuse(rel, "not signed")
	delete(rel.assets, sumsAsset)
	refuse(rel, sumsAsset)
}
