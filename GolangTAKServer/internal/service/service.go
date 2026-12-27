package service

import (
	"context"
	"errors"
	"os/exec"
	"strings"
	"time"
)

const (
	statusPollInterval = 300 * time.Millisecond
	openOutputWait     = 2 * time.Second
	restartStopWait    = 30 * time.Second
)

const (
	StatusRunning      = "running"
	StatusStopped      = "stopped"
	StatusNotInstalled = "not installed"
	StatusUnknown      = "unknown"
)

var ErrNotInstalled = errors.New("service is not installed")

type Config struct {
	Name        string
	DisplayName string
	Description string
	Executable  string
	Args        []string
	DataDir     string
}

func run(timeout time.Duration, name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	command := exec.CommandContext(ctx, name, args...) // #nosec G702 -- fixed system tools, arguments built by the server
	// A server that the command starts can keep its output open for as long as it runs.
	command.WaitDelay = openOutputWait
	out, err := command.CombinedOutput()
	if errors.Is(err, exec.ErrWaitDelay) {
		err = nil
	}
	return strings.TrimSpace(string(out)), err
}

func WaitFor(c Config, want string, timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if st, _ := Status(c); st == want {
			return true
		}
		time.Sleep(statusPollInterval)
	}
	return false
}
