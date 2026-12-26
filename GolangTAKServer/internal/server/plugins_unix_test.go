//go:build unix

package server

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestAPluginMayLiveInItsOwnFolder(t *testing.T) {
	s := newTestServer(t, nil)
	folder := filepath.Join(s.pluginDir("local"), "app")
	if err := os.MkdirAll(folder, 0o750); err != nil {
		t.Fatal(err)
	}
	script := "#!/bin/sh\ntrap '' TERM\necho \"in $(basename \"$PWD\")\"\ni=0\nwhile [ $i -lt 400 ]; do echo \"line $i\"; i=$((i+1)); done\nwhile :; do sleep 1; done\n"
	if err := os.WriteFile(filepath.Join(folder, "run.sh"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	body := `{"name":"local","command":"./run.sh","dir":"app","enabled":true}`
	if st, b, _ := s.LocalRequest("PUT", "/api/server-plugins/local", []byte(body)); st != http.StatusOK {
		t.Fatalf("adding the plugin gave %d %s", st, b)
	}
	waitFor(t, "every line of output", 20*time.Second, func() bool { return strings.Contains(pluginLogText(s, "local"), "line 399") })
	if lines, _ := s.plugins.logs("local"); len(lines) != pluginLogLines || strings.Contains(strings.Join(lines, "\n"), "line 1\n") {
		t.Errorf("%d lines are kept", len(lines))
	}
	pid := pluginState(s, "local").PID
	if st, b, _ := s.LocalRequest("DELETE", "/api/server-plugins/local", nil); st >= 300 {
		t.Fatalf("removing the plugin gave %d %s", st, b)
	}
	if err := syscall.Kill(pid, 0); err == nil {
		t.Errorf("process %d still runs after its plugin was removed", pid)
	}
}
