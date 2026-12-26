//go:build unix

package server

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
	"time"

	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/flock"
)

// How often a plugin that was told to stop is checked.
const pluginStopCheck = 50 * time.Millisecond

func pluginSysProcAttr(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

func pluginTerminate(p *os.Process) {
	if err := syscall.Kill(-p.Pid, syscall.SIGTERM); err != nil {
		p.Signal(syscall.SIGTERM)
	}
}

func pluginKill(p *os.Process) {
	if err := syscall.Kill(-p.Pid, syscall.SIGKILL); err != nil {
		p.Kill()
	}
}

// pluginMark is a plugin's run file. The plugin inherits the lock on it, so the file stays locked while the plugin runs,
// even when the server is gone, and a process number that was given to another program is never taken for the plugin.
type pluginMark struct {
	lock *flock.Lock
	path string
}

func newPluginMark(cmd *exec.Cmd, path string) (*pluginMark, error) {
	// A program that an earlier run left behind on purpose may still hold the old file.
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	lock, err := flock.Acquire(path)
	if err != nil {
		return nil, err
	}
	m := &pluginMark{lock, path}
	if err := m.set(0); err != nil {
		m.remove()
		return nil, err
	}
	cmd.ExtraFiles = append(cmd.ExtraFiles, lock.File())
	return m, nil
}

func (m *pluginMark) set(pid int) error { return m.lock.SetOwner(pid) }

func (m *pluginMark) remove() {
	m.lock.Release()
	os.Remove(m.path)
}

func pluginStillRuns(path string) bool {
	lock, err := flock.Acquire(path)
	lock.Release()
	return errors.Is(err, flock.ErrLocked)
}

func endLeftoverPlugin(path string) bool {
	pid := flock.Owner(path)
	if pid <= 1 || !pluginStillRuns(path) || syscall.Kill(-pid, syscall.SIGTERM) != nil {
		return false
	}
	for end := time.Now().Add(pluginStopWait); pluginStillRuns(path); time.Sleep(pluginStopCheck) {
		if time.Now().After(end) {
			syscall.Kill(-pid, syscall.SIGKILL)
			break
		}
	}
	return true
}
