//go:build linux

package service

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/testroot"
)

// Each fake keeps its state in a file next to its call log and fails when FAIL names its command.
const (
	failOnRequest = `case " $* " in *" $FAIL "*) echo refused; exit 1;; esac; `
	fakeSystemctl = failOnRequest + `case "$1" in start|restart) touch "$TOOL_LOG.up";; stop) rm -f "$TOOL_LOG.up";; is-active) [ -e "$TOOL_LOG.up" ] && echo active;; esac`
	fakeRCService = failOnRequest + `case "$2" in start) touch "$TOOL_LOG.up";; stop) rm -f "$TOOL_LOG.up";; status) [ -e "$TOOL_LOG.up" ];; esac`
	fakeSV        = failOnRequest + `case "$*" in up*) touch "$TOOL_LOG.up";; *down*) rm -f "$TOOL_LOG.up";; status*) if [ -e "$TOOL_LOG.up" ]; then echo "run: x"; else echo "down: x"; fi;; esac`
	fakeCrontab   = failOnRequest + `if [ "$1" = -l ]; then cat "$TOOL_LOG.tab" 2>/dev/null || { echo "no crontab for root"; exit 1; }; else cp "$1" "$TOOL_LOG.tab"; fi`
	passThrough   = `exec "${0##*/}" "$@"`
)

func rootConfig(t *testing.T) Config {
	t.Helper()
	program := filepath.Join(t.TempDir(), "golang tak server")
	if err := os.WriteFile(program, []byte("#!/bin/sh\nexec /usr/bin/sleep 60\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	c := testConfig()
	c.Executable = program
	return c
}

func makeFolders(t *testing.T, folders ...string) {
	t.Helper()
	for _, folder := range folders {
		if err := os.MkdirAll(folder, 0o755); err != nil {
			t.Fatal(err)
		}
	}
}

// liveThrough takes a service through its whole life and checks the state after every step.
func liveThrough(t *testing.T, c Config, manager string) {
	t.Helper()
	if Manager() != manager || !IsAdmin() || !Interactive() {
		t.Fatalf("manager %s, want %s", Manager(), manager)
	}
	step := func(name string, run func(Config) error, want string) {
		t.Helper()
		if run != nil {
			if err := run(c); err != nil {
				t.Fatalf("%s: %v", name, err)
			}
		}
		if st, err := Status(c); st != want || err != nil {
			t.Fatalf("after %s the service is %s, want %s (%v)", name, st, want, err)
		}
	}
	removed := StatusNotInstalled
	if manager == string(mgrNone) {
		removed = StatusStopped
	}
	step("nothing", nil, removed)
	step("install", Install, StatusStopped)
	step("start", Start, StatusRunning)
	step("a second start", Start, StatusRunning)
	step("restart", Restart, StatusRunning)
	if !WaitFor(c, StatusRunning, time.Second) || WaitFor(c, StatusUnknown, statusPollInterval/2) {
		t.Error("waiting for a state")
	}
	step("stop", Stop, StatusStopped)
	step("a second stop", Stop, StatusStopped)
	step("install again", Install, StatusStopped)
	step("uninstall", Uninstall, removed)
}

func wantFailure(t *testing.T, c Config, command, text string, run func(Config) error) {
	t.Helper()
	t.Setenv("FAIL", command)
	if err := run(c); err == nil || !strings.Contains(err.Error(), text) {
		t.Errorf("%s failed but the error was %v", command, err)
	}
	t.Setenv("FAIL", "nothing")
}

func TestSystemdService(t *testing.T) {
	if !testroot.Enter(t) {
		return
	}
	makeFolders(t, "/run/systemd/system")
	t.Setenv("FAIL", "nothing")
	calls := testroot.Tools(t, map[string]string{"systemctl": fakeSystemctl})
	c := rootConfig(t)
	liveThrough(t, c, "systemd")
	if ran := strings.Join(calls(), "\n"); !strings.Contains(ran, "systemctl enable golangtakserver") || !strings.Contains(ran, "systemctl disable golangtakserver") {
		t.Errorf("calls %s", ran)
	}
	wantFailure(t, c, "daemon-reload", "refused", Install)
	wantFailure(t, c, "enable", "refused", Install)
	wantFailure(t, c, "start", "refused", Start)
	wantFailure(t, c, "stop", "refused", Stop)
	wantFailure(t, c, "restart", "refused", Restart)
	if !strings.HasPrefix(LogHint(c), "journalctl -u golangtakserver") || !Persistent() {
		t.Errorf("log hint %s", LogHint(c))
	}
	blocked := c
	blocked.Name = "missing/../../../../dev/null/x"
	if err := Install(blocked); err == nil {
		t.Error("a unit was written to an impossible place")
	}
}

func TestOpenRCService(t *testing.T) {
	if !testroot.Enter(t) {
		return
	}
	t.Setenv("FAIL", "nothing")
	testroot.Tools(t, map[string]string{"rc-service": fakeRCService, "rc-update": failOnRequest})
	c := rootConfig(t)
	liveThrough(t, c, "openrc")
	wantFailure(t, c, "add", "rc-update", Install)
	if !strings.HasPrefix(LogHint(c), "tail -f /var/log/golangtakserver.log") {
		t.Errorf("log hint %s", LogHint(c))
	}
}

func TestRunitService(t *testing.T) {
	if !testroot.Enter(t) {
		return
	}
	t.Setenv("FAIL", "nothing")
	testroot.Tools(t, map[string]string{"sv": fakeSV})
	os.RemoveAll("/etc/sv")
	os.RemoveAll("/etc/service")
	if Manager() == "runit" || runitDir(testConfig()) != "/etc/sv/golangtakserver" || runitEnabledDir() != "" {
		t.Error("runit was found without its folders")
	}
	makeFolders(t, "/etc/sv", "/var/service")
	c := rootConfig(t)
	supervised := filepath.Join(runitDir(c), "supervise")
	go func() {
		time.Sleep(2 * runitPollInterval)
		os.MkdirAll(supervised, 0o755)
		os.WriteFile(filepath.Join(supervised, "ok"), nil, 0o600)
	}()
	liveThrough(t, c, "runit")
	if err := Stop(c); err != nil {
		t.Errorf("stopping a service nobody watches: %v", err)
	}
	makeFolders(t, "/run/runit")
	if Manager() != "runit" {
		t.Errorf("manager %s", Manager())
	}
}

func TestSysVService(t *testing.T) {
	if !testroot.Enter(t) {
		return
	}
	for _, helper := range []string{"update-rc.d", "chkconfig"} {
		calls := testroot.Tools(t, map[string]string{helper: "", "nohup": passThrough, "cat": passThrough, "rm": passThrough, "sleep": passThrough})
		c := rootConfig(t)
		liveThrough(t, c, "sysv")
		if !strings.Contains(strings.Join(calls(), "\n"), helper) {
			t.Errorf("%s was not used", helper)
		}
	}
	if err := Start(rootConfig(t)); err == nil {
		t.Error("a missing script was started")
	}
}

func TestCronService(t *testing.T) {
	if !testroot.Enter(t) {
		return
	}
	os.RemoveAll("/etc/init.d")
	t.Setenv("FAIL", "nothing")
	testroot.Tools(t, map[string]string{"crontab": fakeCrontab})
	c := rootConfig(t)
	liveThrough(t, c, "cron")
	mine := filepath.Join(t.TempDir(), "tab")
	if err := os.WriteFile(mine, []byte("0 1 * * * backup\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := run(time.Second, "crontab", mine); err != nil {
		t.Fatal(out, err)
	}
	for _, change := range []func(Config) error{Install, Install, Uninstall, Install} {
		if err := change(c); err != nil {
			t.Fatal(err)
		}
	}
	table, _ := run(time.Second, "crontab", "-l")
	if strings.Count(table, "# golangtakserver") != 1 || !strings.Contains(table, "0 1 * * * backup") {
		t.Errorf("table\n%s", table)
	}
	testroot.Tools(t, map[string]string{"crontab": "echo refused; exit 1"})
	if err := Install(c); err == nil || !strings.Contains(err.Error(), "refused") {
		t.Errorf("a refused table: %v", err)
	}
	t.Setenv("TMPDIR", "/missing")
	if err := Install(c); err == nil {
		t.Error("no room for the table")
	}
}

func TestServiceWithoutManager(t *testing.T) {
	if !testroot.Enter(t) {
		return
	}
	testroot.Tools(t, nil)
	c := rootConfig(t)
	liveThrough(t, c, "none")
	if Persistent() || PIDFile(c) != "/var/run/golangtakserver.pid" {
		t.Error("no manager keeps the service after a restart")
	}
	for _, broken := range []string{"no number", "-4", "4194999"} {
		if err := os.WriteFile(PIDFile(c), []byte(broken), 0o600); err != nil {
			t.Fatal(err)
		}
		if supervisorRunning(c) {
			t.Errorf("PID file %q names a running service", broken)
		}
	}
	if err := os.RemoveAll("/var/log"); err != nil {
		t.Fatal(err)
	}
	if err := Start(c); err != nil {
		t.Errorf("a system without a log folder: %v", err)
	}
	Stop(c)
	c.Executable += "-missing"
	if err := Start(c); err == nil {
		t.Error("a missing program was started")
	}
	if ran, err := RunAsService("x", nil); ran || err != nil {
		t.Error("only Windows starts programs as a service")
	}
}

// A supervisor that cron started at boot left no PID file up to 1.6.6, and the server ran on after stop and uninstall.
func TestASupervisorWithoutRecordIsFoundAndStopped(t *testing.T) {
	if !testroot.Enter(t) {
		return
	}
	testroot.Tools(t, map[string]string{"pgrep": `exec /usr/bin/pgrep "$@"`})
	c := rootConfig(t)
	keepsItsName := "#!/bin/bash\nexec -a \"$0 $*\" /usr/bin/sleep 60\n"
	if err := os.WriteFile(c.Executable, []byte(keepsItsName), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := Start(c); err != nil {
		t.Fatal(err)
	}
	forget := func() int {
		t.Helper()
		if err := os.Remove(PIDFile(c)); err != nil {
			t.Fatal(err)
		}
		if !WaitFor(c, StatusRunning, 5*time.Second) {
			t.Fatal("the running supervisor is not found")
		}
		return supervisorPID(c)
	}
	first := forget()
	if err := Restart(c); err != nil {
		t.Fatal(err)
	}
	if second := forget(); second == first {
		t.Error("a restart left the old supervisor running")
	}
	if err := Stop(c); err != nil {
		t.Fatal(err)
	}
	if !WaitFor(c, StatusStopped, 5*time.Second) {
		t.Error("the supervisor runs on after stop")
	}
	if err := RecordSupervisor(c); err != nil || supervisorPID(c) != os.Getpid() {
		t.Errorf("a supervisor that records itself is found as process %d (%v)", supervisorPID(c), err)
	}
}
