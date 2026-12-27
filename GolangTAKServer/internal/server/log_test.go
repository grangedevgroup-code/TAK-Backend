package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestLogValuesCannotStartANewLine(t *testing.T) {
	var out bytes.Buffer
	l := NewLogger(&out, new(slog.LevelVar))
	for _, forged := range []string{"alice\nERROR", "alice\rERROR", "alice ERROR", "alice\x1b[2K"} {
		out.Reset()
		l.Info("probe", "user", forged)
		line := strings.TrimSuffix(out.String(), "\n")
		if strings.ContainsAny(line, "\n\r\x1b") || strings.Contains(line, " ") {
			t.Errorf("value %q was written raw: %q", forged, line)
		}
	}
}

func TestLogFilesAreRotated(t *testing.T) {
	path := filepath.Join(t.TempDir(), "logs", "server.log")
	var console bytes.Buffer
	b := NewLogBuffer(path, &console)
	b.limit = 20
	for i := range 6 {
		if _, err := fmt.Fprintf(b, "line %d is written\n", i); err != nil {
			t.Fatal(err)
		}
	}
	for name, want := range map[string]string{"": "line 5 is written\n", ".1": "line 4 is written\n", ".2": "line 3 is written\n", ".3": "line 2 is written\n"} {
		if got, err := os.ReadFile(path + name); err != nil || string(got) != want {
			t.Errorf("the log%s holds %q, want %q (%v)", name, got, want, err)
		}
	}
	if _, err := os.Stat(path + ".4"); err == nil {
		t.Error("more old logs than expected were kept")
	}
	if strings.Count(console.String(), "\n") != 6 {
		t.Errorf("the console got %q", console.String())
	}
	if err := b.Close(); err != nil {
		t.Error(err)
	}
	if err := b.Close(); err != nil {
		t.Errorf("closing twice: %v", err)
	}
	b.Write([]byte("after the end\n"))
	if got := b.Tail(2); len(got) != 2 || got[1] != "after the end" {
		t.Errorf("the last lines are %q", got)
	}
}

func TestALogThatCannotBeMovedIsStartedAgain(t *testing.T) {
	path := filepath.Join(t.TempDir(), "server.log")
	b := NewLogBuffer(path, nil)
	defer b.Close()
	b.limit = 20
	if err := os.MkdirAll(filepath.Join(path+".1", "in-the-way"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(path+".2", "in-the-way"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(path+".3", "in-the-way"), 0o700); err != nil {
		t.Fatal(err)
	}
	b.Write([]byte("the first line\n"))
	b.Write([]byte("the second line\n"))
	if got, err := os.ReadFile(path); err != nil || string(got) != "the second line\n" {
		t.Errorf("the log holds %q (%v)", got, err)
	}
	if b := NewLogBuffer(filepath.Join(path, "below-a-file"), nil); b.file != nil {
		t.Error("a log was opened below a file")
	}
}

func TestOnlyTheNewestLinesAreRemembered(t *testing.T) {
	b := NewLogBuffer("", nil)
	lines, stop := b.Subscribe()
	defer stop()
	for i := range logBufferLines + logFollowQueue {
		fmt.Fprintf(b, "%d\n", i)
	}
	all := b.Tail(0)
	if len(all) != logBufferLines || all[0] != strconv.Itoa(logFollowQueue) || all[len(all)-1] != strconv.Itoa(logBufferLines+logFollowQueue-1) {
		t.Errorf("%d lines from %q to %q", len(all), all[0], all[len(all)-1])
	}
	if got := <-lines; got != "0" || len(lines) != logFollowQueue-1 {
		t.Errorf("someone following the log got %q and %d more", got, len(lines))
	}
}

func TestLogLinesAsJSON(t *testing.T) {
	jsonLogs.Store(true)
	defer jsonLogs.Store(false)
	var out bytes.Buffer
	level := new(slog.LevelVar)
	level.Set(ParseLevel("debug"))
	l := NewLogger(&out, level).With("part", "test").WithGroup("ignored")
	l.Debug("one")
	l.Info("two", "count", 2)
	l.Warn("three", "err", errors.New("out of space"))
	l.Error("four", "ratio", math.NaN())
	got := strings.Split(strings.TrimSpace(out.String()), "\n")
	want := []string{`"level":"debug","msg":"one","part":"test"`, `"count":2,"level":"info"`, `"err":"out of space","level":"warn"`, `"level":"error","msg":"four"`}
	if len(got) != len(want) {
		t.Fatalf("%d lines were written, %q", len(got), got)
	}
	for i := range want {
		if !strings.Contains(got[i], want[i]) || !json.Valid([]byte(got[i])) {
			t.Errorf("line %d is %s", i, got[i])
		}
	}
}

func TestLogLevels(t *testing.T) {
	for name, want := range map[string]slog.Level{"debug": slog.LevelDebug, "Warning": slog.LevelWarn, "warn": slog.LevelWarn, "ERROR": slog.LevelError, "info": slog.LevelInfo, "": slog.LevelInfo} {
		if got := ParseLevel(name); got != want {
			t.Errorf("%q is %v", name, got)
		}
	}
	var out bytes.Buffer
	level := new(slog.LevelVar)
	l := NewLogger(&out, level)
	l.Debug("hidden")
	level.Set(slog.LevelDebug)
	l.Debug("shown")
	l.Warn("shown")
	l.Error("shown")
	for _, want := range []string{" DEBUG shown", " WARN  shown", " ERROR shown"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("%q is missing from %q", want, out.String())
		}
	}
	if strings.Contains(out.String(), "hidden") {
		t.Error("a line below the level was written")
	}
}

func TestTheLogSaysWhyTheServerCannotStart(t *testing.T) {
	taken, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer taken.Close()
	dir := t.TempDir()
	cfg := DefaultConfig()
	cfg.Bind = "127.0.0.1"
	cfg.Ports.TCP = taken.Addr().(*net.TCPAddr).Port
	cfg.fill()
	if err := SaveConfig(dir, cfg); err != nil {
		t.Fatal(err)
	}
	s, err := New(dir, Options{Version: "test"})
	if err != nil {
		t.Fatal(err)
	}
	reason := s.Start(context.Background())
	if reason == nil {
		s.Stop()
		t.Fatal("the server started on a port that is taken")
	}
	log, err := os.ReadFile(filepath.Join(dir, "logs", "golangtakserver.log"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(log), "could not start") || !strings.Contains(string(log), strconv.Itoa(cfg.Ports.TCP)) {
		t.Errorf("the log does not say %q:\n%s", reason, log)
	}
}
