//go:build linux

package main

import (
	"os"
	"path/filepath"
	"syscall"
)

const atomicInstallDir = "/var/opt/golangtakserver/bin"

// readOnlyMount reports whether path, or its closest existing parent, sits on a read-only mount.
func readOnlyMount(path string) bool {
	for p := path; ; p = filepath.Dir(p) {
		var st syscall.Statfs_t
		if err := syscall.Statfs(p, &st); err == nil {
			return st.Flags&0x1 != 0
		}
		if p == "/" || p == "." {
			return false
		}
	}
}

func unixInstallDir() string {
	if _, err := os.Stat(filepath.Join(atomicInstallDir, "golangtakserver")); err == nil {
		return atomicInstallDir
	}
	if readOnlyMount("/usr/local/bin") {
		return atomicInstallDir
	}
	return "/usr/local/bin"
}

// addAtomicPath puts the atomic install folder on PATH for login shells.
func addAtomicPath(dir string) {
	if dir != atomicInstallDir {
		return
	}
	os.WriteFile("/etc/profile.d/golangtakserver.sh", []byte("case \":$PATH:\" in *:"+dir+":*) ;; *) PATH=\"$PATH:"+dir+"\" ;; esac\n"), 0o644) // #nosec G306 -- login shells of every user read this file
}

// removeAtomicPath deletes the PATH entry and the empty atomic install folders.
func removeAtomicPath() {
	os.Remove("/etc/profile.d/golangtakserver.sh")
	os.Remove(atomicInstallDir)
	os.Remove(filepath.Dir(atomicInstallDir))
}
