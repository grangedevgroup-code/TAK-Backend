package server

import (
	"archive/zip"
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// packedNames returns the files in a backup.
func packedNames(t *testing.T, s *Server, withFiles bool) string {
	t.Helper()
	var packed bytes.Buffer
	if err := s.writeBackup(&packed, withFiles); err != nil {
		t.Fatal(err)
	}
	archive, err := zip.NewReader(bytes.NewReader(packed.Bytes()), int64(packed.Len()))
	if err != nil {
		t.Fatal(err)
	}
	names := make([]string, 0, len(archive.File))
	for _, file := range archive.File {
		names = append(names, file.Name)
	}
	return "\n" + strings.Join(names, "\n") + "\n"
}

func TestPrivateFilesOfABackupStayPrivate(t *testing.T) {
	s := newTestServer(t, nil)
	var packed bytes.Buffer
	if err := s.writeBackup(&packed, false); err != nil {
		t.Fatal(err)
	}
	archive, err := zip.NewReader(bytes.NewReader(packed.Bytes()), int64(packed.Len()))
	if err != nil {
		t.Fatal(err)
	}
	keys := 0
	for _, file := range archive.File {
		saved, err := os.Stat(filepath.Join(s.DataDir, filepath.FromSlash(file.Name)))
		if err != nil {
			t.Fatal(err)
		}
		if file.Mode() != saved.Mode() {
			t.Errorf("%s is packed as %v instead of %v", file.Name, file.Mode(), saved.Mode())
		}
		if strings.HasSuffix(file.Name, ".key") {
			keys++
		}
	}
	if keys == 0 {
		t.Error("the backup holds no private key")
	}
}

func TestABackupHoldsWhatIsBehindLinks(t *testing.T) {
	s := newTestServer(t, nil)
	otherDisk := t.TempDir()
	if err := os.WriteFile(filepath.Join(otherDisk, "map.zip"), []byte("map"), 0o600); err != nil {
		t.Fatal(err)
	}
	links := map[string]string{"moved": otherDisk, filepath.Join("moved", "again"): otherDisk, "nowhere": filepath.Join(otherDisk, "missing")}
	for _, name := range []string{"moved", filepath.Join("moved", "again"), "nowhere"} {
		if err := os.Symlink(links[name], filepath.Join(s.DataDir, name)); err != nil {
			t.Skip("this computer does not allow links:", err)
		}
	}
	names := packedNames(t, s, false)
	if !strings.Contains(names, "\nmoved/map.zip\n") || !strings.Contains(names, "\nconfig.json\n") {
		t.Errorf("the backup misses files: %s", names)
	}
	if strings.Contains(names, "again/") || strings.Contains(names, "nowhere") || strings.Contains(names, "\nfiles/") {
		t.Errorf("the backup holds too much: %s", names)
	}
}

func TestABackupThatCannotBeCompleteFails(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("this account can read every file")
	}
	s := newTestServer(t, nil)
	if err := os.WriteFile(filepath.Join(s.DataDir, "locked.json"), []byte("{}"), 0o000); err != nil {
		t.Fatal(err)
	}
	if err := s.writeBackup(new(bytes.Buffer), false); err == nil {
		t.Error("a backup without one of the files counts as complete")
	}
}
