//go:build linux

package server

import (
	"os"
	"path/filepath"
	"testing"
)

func TestTheMemoryLimitOfAServiceOrContainerIsFound(t *testing.T) {
	groups := t.TempDir()
	write := func(name, text string) string {
		file := filepath.Join(groups, name)
		os.MkdirAll(filepath.Dir(file), 0o700)
		if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		return file
	}
	missing := filepath.Join(groups, "missing")
	if got := limitIn(groups, missing); got != 0 {
		t.Errorf("a computer without limits has a limit of %d", got)
	}
	own := write("own", "12:cpu:/x\n0::/system.slice/tak.service\n")
	write("system.slice/tak.service/memory.max", "max\n")
	if got := limitIn(groups, own); got != 0 {
		t.Errorf("a service without a limit has a limit of %d", got)
	}
	write("system.slice/memory.max", "2000\n")
	if got := limitIn(groups, own); got != 2000 {
		t.Errorf("the limit around the service is read as %d", got)
	}
	write("system.slice/tak.service/memory.max", "1000\n")
	if got := limitIn(groups, own); got != 1000 {
		t.Errorf("the limit of the service is read as %d", got)
	}
	write("memory/memory.limit_in_bytes", "500\n")
	if got, alone := limitIn(groups, own), limitIn(groups, missing); got != 500 || alone != 500 {
		t.Errorf("the older limit is read as %d and %d", got, alone)
	}
	write("memory/memory.limit_in_bytes", "9223372036854771712\n")
	if got := limitIn(groups, missing); got != 0 {
		t.Errorf("the older way to say unlimited is read as %d", got)
	}
}
