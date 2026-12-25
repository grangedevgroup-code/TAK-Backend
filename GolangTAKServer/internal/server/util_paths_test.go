package server

import (
	"strings"
	"testing"
)

func TestLinkNamesCannotLeaveTheirFolder(t *testing.T) {
	for name, want := range map[string]string{
		"../../etc/passwd": "etc-passwd",
		`..\..\windows`:    "windows",
		"/absolute":        "absolute",
		"..":               "",
		"HQ North\n":       "hq-north",
		"a\x00b":           "a-b",
		"hq..north":        "hq-north",
	} {
		if got := linkSlug(name); got != want || strings.ContainsAny(got, `/\`) {
			t.Errorf("%q became %q, want %q", name, got, want)
		}
	}
}

func TestLogsWithTheSameNameAreAllKept(t *testing.T) {
	archive, err := buildZip([]zipEntry{{"monday/atak.log", []byte("first")}, {"tuesday/atak.log", []byte("second")}, {"MANIFEST/manifest.xml", nil}, {"notes", nil}})
	if err != nil {
		t.Fatal(err)
	}
	logs := unpackClientLogs(archive)
	if len(logs) != 3 || string(logs["atak.log"]) != "first" || string(logs["atak-2.log"]) != "second" {
		t.Errorf("the unpacked logs are %q", logs)
	}
}
