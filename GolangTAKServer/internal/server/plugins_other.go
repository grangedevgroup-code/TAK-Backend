//go:build !unix && !windows

package server

import (
	"os"
	"os/exec"
)

func pluginSysProcAttr(cmd *exec.Cmd) {}

func pluginTerminate(p *os.Process) {
	p.Kill()
}

func pluginKill(p *os.Process) {
	p.Kill()
}

// pluginMark records nothing here, because these systems offer no safe way to recognize a plugin again.
type pluginMark struct{}

func newPluginMark(*exec.Cmd, string) (pluginMark, error) { return pluginMark{}, nil }

func (pluginMark) set(int) error { return nil }

func (pluginMark) remove() {}

func endLeftoverPlugin(string) bool { return false }
