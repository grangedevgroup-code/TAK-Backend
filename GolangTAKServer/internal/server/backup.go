package server

import (
	"archive/zip"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
)

// Folders of the data directory that a backup leaves out, where files are only left out when they are not asked for.
var (
	neverInBackup = []string{"logs", "history"}
	filesFolder   = "files"
)

// writeBackup writes the data directory as an archive, also what is behind links, and fails when anything in it cannot be read.
func (s *Server) writeBackup(to io.Writer, withFiles bool) error {
	b := &backup{zip: zip.NewWriter(to), withFiles: withFiles}
	if err := b.add(s.DataDir, "", nil); err != nil {
		return err
	}
	return b.zip.Close()
}

type backup struct {
	zip       *zip.Writer
	withFiles bool
}

// add packs a file or folder, where above holds the folders it is in, so that a link back to one of them does not go on forever.
func (b *backup) add(file, name string, above []os.FileInfo) error {
	info, err := os.Stat(file)
	if errors.Is(err, fs.ErrNotExist) {
		// Files come and go while the server runs, and a link that leads nowhere has nothing to save.
		return nil
	}
	if err != nil {
		return err
	}
	switch {
	case b.isLeftOut(name, info):
		return nil
	case info.IsDir():
		return b.addFolder(file, name, info, above)
	case info.Mode().IsRegular():
		return b.addFile(file, name, info)
	}
	return nil
}

func (b *backup) isLeftOut(name string, info os.FileInfo) bool {
	if info.IsDir() {
		return slices.Contains(neverInBackup, name) || (name == filesFolder && !b.withFiles)
	}
	base := path.Base(name)
	return strings.HasPrefix(base, ".tmp") || strings.HasPrefix(base, ".upload") || name == "control.token" || name == "golangtakserver.lock"
}

func (b *backup) addFolder(folder, name string, info os.FileInfo, above []os.FileInfo) error {
	if slices.ContainsFunc(above, func(outer os.FileInfo) bool { return os.SameFile(outer, info) }) {
		return nil
	}
	entries, err := os.ReadDir(folder)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	above = append(slices.Clone(above), info)
	for _, entry := range entries {
		if err := b.add(filepath.Join(folder, entry.Name()), path.Join(name, entry.Name()), above); err != nil {
			return err
		}
	}
	return nil
}

func (b *backup) addFile(file, name string, info os.FileInfo) error {
	f, err := os.Open(file) // #nosec G304 -- a file of the server's own data directory
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer f.Close()
	header := &zip.FileHeader{Name: name, Method: zip.Deflate, Modified: info.ModTime()}
	// Private keys stay private when the backup is unpacked.
	header.SetMode(info.Mode())
	packed, err := b.zip.CreateHeader(header)
	if err != nil {
		return err
	}
	if _, err := io.Copy(packed, f); err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	return nil
}
