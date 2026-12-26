//go:build windows

package server

import (
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"syscall"
)

const (
	processQueryLimitedInformation = 0x1000
	processStillActive             = 259
)

func pluginSysProcAttr(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x00000200}
}

func pluginTerminate(p *os.Process) {
	kill := exec.Command("taskkill", "/T", "/F", "/PID", strconv.Itoa(p.Pid))
	kill.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	if kill.Run() != nil {
		p.Kill()
	}
}

func pluginKill(p *os.Process) {
	p.Kill()
}

// pluginMark is a plugin's run file. It holds the process number with the time the process started, because Windows may give
// the number to another program later.
type pluginMark struct{ path string }

func newPluginMark(_ *exec.Cmd, path string) (*pluginMark, error) { return &pluginMark{path}, nil }

func (m *pluginMark) set(pid int) error {
	started, err := processStart(pid)
	if err != nil {
		return err
	}
	return os.WriteFile(m.path, fmt.Appendln(nil, pid, started), 0o600)
}

func (m *pluginMark) remove() { os.Remove(m.path) }

// processStart returns when a running process started, in nanoseconds since 1970.
func processStart(pid int) (int64, error) {
	h, err := syscall.OpenProcess(processQueryLimitedInformation, false, uint32(pid))
	if err != nil {
		return 0, err
	}
	defer syscall.CloseHandle(h)
	var code uint32
	if err := syscall.GetExitCodeProcess(h, &code); err != nil {
		return 0, err
	}
	if code != processStillActive {
		return 0, os.ErrProcessDone
	}
	var created, exited, kernel, user syscall.Filetime
	if err := syscall.GetProcessTimes(h, &created, &exited, &kernel, &user); err != nil {
		return 0, err
	}
	return created.Nanoseconds(), nil
}

func endLeftoverPlugin(path string) bool {
	data, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	var pid int
	var started int64
	if n, _ := fmt.Sscan(string(data), &pid, &started); n != 2 {
		return false
	}
	if now, err := processStart(pid); err != nil || now != started {
		return false
	}
	p, err := os.FindProcess(pid)
	if err != nil {
		return false
	}
	pluginTerminate(p)
	return true
}
