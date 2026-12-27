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
	archive, err := buildZip([]zipEntry{{Name: "monday/atak.log", Data: []byte("first")}, {Name: "tuesday/atak.log", Data: []byte("second")}, {Name: "MANIFEST/manifest.xml", Data: nil}, {Name: "notes", Data: nil}})
	if err != nil {
		t.Fatal(err)
	}
	logs, err := unpackClientLogs(archive, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(logs) != 3 || string(logs["atak.log"]) != "first" || string(logs["atak-2.log"]) != "second" {
		t.Errorf("the unpacked logs are %q", logs)
	}
}
