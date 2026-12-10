//go:build linux

package server

import (
	"errors"
	"io"
	"strings"
	"testing"
	"testing/iotest"
)

func TestMeminfoReadsAvailableAndRefusesAPartialFile(t *testing.T) {
	full := "MemTotal: 1000 kB\nMemFree: 100 kB\nMemAvailable: 600 kB\n"
	if total, avail := readMeminfo(strings.NewReader(full)); total != 1000*1024 || avail != 600*1024 {
		t.Fatalf("total, avail = %d, %d", total, avail)
	}
	old := "MemTotal: 1000 kB\nMemFree: 100 kB\nBuffers: 50 kB\nCached: 25 kB\n"
	if _, avail := readMeminfo(strings.NewReader(old)); avail != 175*1024 {
		t.Fatalf("avail without MemAvailable = %d, want free plus buffers plus cached", avail)
	}
	broken := io.MultiReader(strings.NewReader("MemTotal: 1000 kB\nMemFree: 100 kB\n"), iotest.ErrReader(errors.New("read failed")))
	if total, avail := readMeminfo(broken); total != 0 || avail != 0 {
		t.Fatalf("a read error still gave figures %d, %d", total, avail)
	}
}
