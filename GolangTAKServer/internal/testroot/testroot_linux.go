//go:build linux

// Package testroot runs a test as root on a private copy of the system folders and the network.
package testroot

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"unsafe"
)

const (
	insideEnv      = "GOLANGTAKSERVER_TEST_ROOT"
	originalsEnv   = "GOLANGTAKSERVER_TEST_ORIGINALS"
	coverageEnv    = "GOLANGTAKSERVER_TEST_COVERAGE"
	networkSpace   = "/proc/self/ns/net"
	relatimeFlag   = 0x1000
	toolLogEnv     = "TOOL_LOG"
	interfaceBytes = 16
	requestPadding = 22
)

// replaced lists the system folders that become private copies, with the folders inside them a test may write to.
var replaced = map[string][]string{
	"/etc":           {"systemd/system", "profile.d", "iptables", "init.d", "sv", "service"},
	"/usr/bin":       nil,
	"/usr/local/bin": nil,
	"/var":           {"lib", "log", "opt", "tmp"},
	"/run":           nil,
}

// linked lists the private copies that still show the files of the real folder.
var linked = map[string]bool{"/etc": true, "/usr/bin": true}

// Enter restarts the calling test inside the private system, next to other such tests, and reports whether this process is the one inside.
func Enter(t *testing.T) bool {
	t.Helper()
	network, err := os.Readlink(networkSpace)
	if err != nil {
		t.Fatal(err)
	}
	if test, outside, ok := strings.Cut(os.Getenv(insideEnv), " "); ok && test == t.Name() {
		if outside == network {
			t.Fatal("this process does not have its own network, so it must not touch the system folders")
		}
		if err := buildSystem(os.Getenv(originalsEnv)); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { stopLeftovers(outside) })
		return true
	}
	t.Parallel()
	originals, err := os.MkdirTemp("", "testroot-")
	if err != nil {
		t.Fatal(err)
	}
	// The folder only served as a mount point, so a plain remove is enough and can never reach the real files.
	defer os.Remove(originals)
	argv := []string{"-test.run=^" + t.Name() + "$", "-test.v"}
	if dir := os.Getenv(coverageEnv); dir != "" {
		argv = append(argv, "-test.coverprofile="+filepath.Join(dir, t.Name()+".cov"))
	}
	cmd := exec.Command(os.Args[0], argv...)
	cmd.Env = append(os.Environ(), insideEnv+"="+t.Name()+" "+network, originalsEnv+"="+originals)
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Cloneflags:  syscall.CLONE_NEWUSER | syscall.CLONE_NEWNS | syscall.CLONE_NEWNET,
		UidMappings: []syscall.SysProcIDMap{{ContainerID: 0, HostID: os.Getuid(), Size: 1}},
		GidMappings: []syscall.SysProcIDMap{{ContainerID: 0, HostID: os.Getgid(), Size: 1}},
		Pdeathsig:   syscall.SIGKILL,
	}
	out, err := cmd.CombinedOutput()
	if errors.Is(err, syscall.EPERM) || errors.Is(err, syscall.ENOSPC) || errors.Is(err, syscall.EINVAL) {
		t.Skipf("this system does not allow private namespaces: %v", err)
	}
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	t.Logf("%s", out)
	return false
}

func buildSystem(originals string) error {
	if err := syscall.Mount("", "/", "", syscall.MS_REC|syscall.MS_PRIVATE, ""); err != nil {
		return fmt.Errorf("private mounts: %w", err)
	}
	if err := syscall.Mount("tmpfs", originals, "tmpfs", 0, ""); err != nil {
		return fmt.Errorf("scratch space: %w", err)
	}
	for folder, own := range replaced {
		original := filepath.Join(originals, filepath.Base(folder))
		if linked[folder] {
			if err := bindReadOnly(folder, original); err != nil {
				return fmt.Errorf("original %s: %w", folder, err)
			}
		}
		if err := syscall.Mount("tmpfs", folder, "tmpfs", 0, "mode=755"); err != nil {
			return fmt.Errorf("private %s: %w", folder, err)
		}
		for _, name := range own {
			if err := os.MkdirAll(filepath.Join(folder, name), 0o755); err != nil {
				return err
			}
		}
		if linked[folder] {
			if err := linkEntries(original, folder); err != nil {
				return err
			}
		}
	}
	if err := os.Symlink("/run", "/var/run"); err != nil {
		return err
	}
	return loopbackUp()
}

// bindReadOnly shows a real folder at another path where nothing in it can be changed.
func bindReadOnly(folder, target string) error {
	if err := os.Mkdir(target, 0o755); err != nil {
		return err
	}
	if err := syscall.Mount(folder, target, "", syscall.MS_BIND|syscall.MS_REC, ""); err != nil {
		return err
	}
	var st syscall.Statfs_t
	if err := syscall.Statfs(target, &st); err != nil {
		return err
	}
	keep := uintptr(st.Flags) & (syscall.MS_NOSUID | syscall.MS_NODEV | syscall.MS_NOEXEC | syscall.MS_NOATIME | syscall.MS_NODIRATIME)
	if st.Flags&relatimeFlag != 0 {
		keep |= syscall.MS_RELATIME
	}
	return syscall.Mount("", target, "", syscall.MS_BIND|syscall.MS_REMOUNT|syscall.MS_RDONLY|keep, "")
}

func linkEntries(original, folder string) error {
	entries, err := os.ReadDir(original)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		source := filepath.Join(original, entry.Name())
		target := source
		if link, err := os.Readlink(source); err == nil {
			target = link
		}
		if err := os.Symlink(target, filepath.Join(folder, entry.Name())); err != nil && !errors.Is(err, os.ErrExist) {
			return err
		}
	}
	return nil
}

func loopbackUp() error {
	fd, err := syscall.Socket(syscall.AF_INET, syscall.SOCK_DGRAM, 0)
	if err != nil {
		return err
	}
	defer syscall.Close(fd)
	request := struct {
		name  [interfaceBytes]byte
		flags uint16
		_     [requestPadding]byte
	}{flags: syscall.IFF_UP}
	copy(request.name[:], "lo")
	if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, uintptr(fd), syscall.SIOCSIFFLAGS, uintptr(unsafe.Pointer(&request))); errno != 0 {
		return fmt.Errorf("loopback interface: %w", errno)
	}
	return nil
}

// stopLeftovers ends every process the test left in the private network.
func stopLeftovers(outside string) {
	own, err := os.Readlink(networkSpace)
	if err != nil || own == outside {
		return
	}
	folders, _ := filepath.Glob("/proc/[0-9]*")
	for _, folder := range folders {
		pid, _ := strconv.Atoi(filepath.Base(folder))
		if space, err := os.Readlink(folder + "/ns/net"); err == nil && space == own && pid != os.Getpid() {
			syscall.Kill(pid, syscall.SIGKILL)
		}
	}
}

// Tools makes the given shell scripts the only commands on the search path and returns the calls made so far.
func Tools(t *testing.T, scripts map[string]string) func() []string {
	t.Helper()
	dir := t.TempDir()
	log := filepath.Join(dir, "calls.log")
	for name, script := range scripts {
		text := "#!/bin/sh\nPATH=/usr/bin:/bin\necho \"" + name + " $*\" >>\"$" + toolLogEnv + "\"\n" + script + "\n"
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir)
	t.Setenv(toolLogEnv, log)
	return func() []string {
		text, _ := os.ReadFile(log)
		os.Remove(log)
		return strings.FieldsFunc(string(text), func(r rune) bool { return r == '\n' })
	}
}
