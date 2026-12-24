//go:build linux

package testroot

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestThePrivateSystemLeavesTheRealOneAlone(t *testing.T) {
	if os.Getenv(insideEnv) == "" {
		canary, err := os.MkdirTemp("/var/tmp", "testroot-canary-")
		if err != nil {
			t.Fatal(err)
		}
		file := filepath.Join(canary, "kept")
		if err := os.WriteFile(file, []byte("kept"), 0o600); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if text, _ := os.ReadFile(file); string(text) != "kept" {
				t.Error("a real file was changed")
			}
			os.Remove(file)
			os.Remove(canary)
			os.Unsetenv("TESTROOT_CANARY")
		})
		os.Setenv("TESTROOT_CANARY", canary)
	}
	if !Enter(t) {
		return
	}
	if _, err := os.Stat(os.Getenv("TESTROOT_CANARY")); err == nil {
		t.Error("the real /var is visible")
	}
	originals := os.Getenv(originalsEnv)
	for _, folder := range []string{"etc", "bin"} {
		if err := os.WriteFile(filepath.Join(originals, folder, "testroot"), nil, 0o600); err == nil || !strings.Contains(err.Error(), "read-only") {
			t.Errorf("the original %s can be changed: %v", folder, err)
		}
	}
	for _, file := range []string{"/etc/testroot", "/usr/bin/testroot", "/usr/local/bin/testroot", "/var/lib/testroot", "/run/testroot"} {
		if err := os.WriteFile(file, nil, 0o600); err != nil {
			t.Error(err)
		}
	}
	if calls := Tools(t, map[string]string{"hello": "cat /etc/passwd >/dev/null"}); len(calls()) != 0 {
		t.Error("calls before the first one")
	}
}
