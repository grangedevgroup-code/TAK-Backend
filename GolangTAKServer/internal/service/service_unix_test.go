//go:build unix

package service

import (
	"strings"
	"testing"
)

func testConfig() Config {
	return Config{
		Name:        "golangtakserver",
		DisplayName: "GolangTAKServer",
		Description: "GolangTAKServer",
		Executable:  "/opt/Golang TAK Server/golangtakserver",
		Args:        []string{"run", "--service", "--data", "/var/lib/golangtakserver"},
	}
}

func TestSystemdUnit(t *testing.T) {
	u := systemdUnit(testConfig())
	for _, want := range []string{"ExecStart='/opt/Golang TAK Server/golangtakserver' run --service --data /var/lib/golangtakserver", "Restart=always", "WantedBy=multi-user.target", "After=network-online.target", "StartLimitIntervalSec=0"} {
		if !strings.Contains(u, want) {
			t.Fatalf("unit lacks %q:\n%s", want, u)
		}
	}
}

func TestOtherServiceFiles(t *testing.T) {
	c := testConfig()
	if p := plist(c); !strings.Contains(p, "<key>RunAtLoad</key><true/>") ||
		!strings.Contains(p, "<key>KeepAlive</key><true/>") ||
		!strings.Contains(p, "<string>/opt/Golang TAK Server/golangtakserver</string>") {
		t.Fatalf("plist:\n%s", p)
	}
	if o := openrcScript(c); !strings.Contains(o, "supervisor=supervise-daemon") ||
		!strings.Contains(o, "respawn_max=0") {
		t.Fatalf("openrc:\n%s", o)
	}
	if s := sysvScript(c); !strings.Contains(s, "'/opt/Golang TAK Server/golangtakserver' supervise run --service") {
		t.Fatalf("sysv:\n%s", s)
	}
	if r := rcdScript(c); !strings.Contains(r, `command="/usr/sbin/daemon"`) ||
		!strings.Contains(r, `command_args="-r -R 3 -P ${pidfile}`) ||
		!strings.Contains(r, "'/opt/Golang TAK Server/golangtakserver' run --service") {
		t.Fatalf("rc.d:\n%s", r)
	}
	if l := cronLine(c); !strings.HasPrefix(l, "@reboot '/opt/Golang TAK Server/golangtakserver' supervise run") ||
		!strings.HasSuffix(l, "# golangtakserver") {
		t.Fatalf("cron: %s", l)
	}
}

func TestShellQuote(t *testing.T) {
	for in, want := range map[string]string{"plain": "plain", "": "''", "a b": "'a b'", "it's": `'it'\''s'`, "$HOME": "'$HOME'"} {
		if got := shellQuote(in); got != want {
			t.Fatalf("%q: got %s want %s", in, got, want)
		}
	}
}

func TestRunitScript(t *testing.T) {
	s := runitScript(testConfig())
	if !strings.HasPrefix(s, "#!/bin/sh\n") || !strings.Contains(s, "exec >>/var/log/golangtakserver.log 2>&1\n") ||
		!strings.Contains(
			s,
			"exec '/opt/Golang TAK Server/golangtakserver' run --service --data /var/lib/golangtakserver\n",
		) {
		t.Fatalf("runit:\n%s", s)
	}
}

func TestStatusWithoutManagerNeedsProgram(t *testing.T) {
	if detect() != mgrNone {
		t.Skip("a service manager is present")
	}
	c := testConfig()
	c.Name = "golangtakserver-test-missing"
	c.Executable = t.TempDir() + "/missing"
	if st, _ := Status(c); st != StatusNotInstalled {
		t.Fatalf("status %q, want %q", st, StatusNotInstalled)
	}
}
