//go:build linux

package firewall

import (
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/testroot"
)

var testRules = []Rule{{Port: 8089, Proto: "TCP"}, {Port: 8089, Proto: "tcp"}, {Port: 50000, End: 50100, Proto: "udp"}, {Port: 0, Proto: "tcp"}, {Port: 1, Proto: "icmp"}}

const (
	blockingTable = `{"nftables":[{"chain":{"family":"inet","table":"filter","name":"input","hook":"input","policy":"drop"}},` +
		`{"rule":{"family":"inet","table":"filter","chain":"input","handle":9,"comment":"GolangTAKServer","expr":[]}}]}`
	missingRule = `case "$1" in -C) exit 1;; esac`
)

func wantCalls(t *testing.T, calls []string, want ...string) {
	t.Helper()
	for _, call := range want {
		if !slices.Contains(calls, call) {
			t.Errorf("%q was not run, only\n%s", call, strings.Join(calls, "\n"))
		}
	}
}

func TestRulesAreCleanedUp(t *testing.T) {
	clean := Normalize(append([]Rule{{Port: 9000, End: 70000, Proto: "tcp"}, {Port: 53, End: 53, Proto: "udp"}}, testRules...))
	var text []string
	for _, r := range clean {
		text = append(text, r.String())
	}
	if got := strings.Join(text, " "); got != "8089/tcp 53/udp 50000-50100/udp" {
		t.Errorf("rules %s", got)
	}
}

func TestUfw(t *testing.T) {
	calls := testroot.Tools(t, map[string]string{"ufw": `[ "$1" = status ] && echo "Status: active"; [ "${REFUSE:-none}" != "$2" ]`})
	if method, err := Open(testRules); err != nil || method != "ufw" {
		t.Fatalf("%s %v", method, err)
	}
	wantCalls(t, calls(), "ufw allow 8089/tcp comment "+comment, "ufw allow 50000:50100/udp comment "+comment)
	Reapply(testRules)
	if got := calls(); len(got) != 1 {
		t.Errorf("ufw keeps its own rules, but these ran: %v", got)
	}
	Close(testRules)
	wantCalls(t, calls(), "ufw delete allow 8089/tcp", "ufw delete allow 50000:50100/udp")
	t.Setenv("REFUSE", "8089/tcp")
	if _, err := Open(testRules); err == nil || !strings.Contains(err.Error(), "8089/tcp") {
		t.Errorf("a refused rule: %v", err)
	}
}

func TestFirewalld(t *testing.T) {
	calls := testroot.Tools(t, map[string]string{"firewall-cmd": `[ "$1" = --state ] && echo running; [ "${REFUSE:-none}" != "$2" ]`})
	if method, err := Open(testRules); err != nil || method != "firewalld" {
		t.Fatalf("%s %v", method, err)
	}
	wantCalls(t, calls(), "firewall-cmd --permanent --add-port=8089/tcp", "firewall-cmd --permanent --add-port=50000-50100/udp", "firewall-cmd --reload")
	Close(testRules)
	wantCalls(t, calls(), "firewall-cmd --permanent --remove-port=8089/tcp", "firewall-cmd --reload")
	t.Setenv("REFUSE", "--add-port=8089/tcp")
	if _, err := Open(testRules); err == nil || !strings.Contains(err.Error(), "firewalld could not open 8089/tcp") {
		t.Errorf("a refused rule: %v", err)
	}
}

func TestIptables(t *testing.T) {
	tagged := " -p tcp -m tcp --dport 8089 -m comment --comment " + comment + " -j ACCEPT"
	listing := func(rules string) string {
		return `case "$1" in -S) printf '%b\n' '` + rules + `'; exit 0;; -C) exit 1;; -D) [ ! -e "$TOOL_LOG.$3$5" ] && touch "$TOOL_LOG.$3$5"; exit;; esac`
	}
	calls := testroot.Tools(t, map[string]string{
		"iptables":             listing(`-P INPUT DROP`),
		"ip6tables":            listing(`-P INPUT ACCEPT\n-A INPUT -p tcp --dport 22 -j DROP`),
		"netfilter-persistent": "",
	})
	method, err := Open(testRules)
	if err != nil || method != "iptables (saved with netfilter-persistent)" {
		t.Fatalf("%s %v", method, err)
	}
	ran := calls()
	wantCalls(t, ran, "iptables -I INPUT 1"+tagged, "netfilter-persistent save")
	if strings.Contains(strings.Join(ran, "\n"), "ip6tables -I") {
		t.Error("an open firewall was changed")
	}
	Reapply(testRules)
	wantCalls(t, calls(), "iptables -I INPUT 1"+tagged)
	Close(testRules)
	wantCalls(t, calls(), "iptables -D INPUT"+tagged, "netfilter-persistent save")
	CloseLegacy(testRules)
	wantCalls(t, calls(), "iptables -D INPUT -p tcp -m tcp --dport 8089 -m comment --comment "+legacyComment+" -j ACCEPT")
}

func TestIptablesVariants(t *testing.T) {
	open := func(iptables string) (string, error) {
		testroot.Tools(t, map[string]string{"iptables": iptables})
		return Open(testRules)
	}
	const rejects = `[ "$1" = -S ] && { echo "-P INPUT ACCEPT"; echo "-A INPUT -m conntrack --ctstate INVALID -j DROP"; echo "-A INPUT -j REJECT --reject-with icmp-port-unreachable"; exit 0; }; `
	if method, err := open(rejects + missingRule); err != nil || !strings.HasPrefix(method, "iptables (active until reboot") {
		t.Errorf("not saved anywhere: %s %v", method, err)
	}
	if method, err := open(rejects + `[ "$1" = -C ]`); err != nil || !strings.HasPrefix(method, "iptables") {
		t.Errorf("already open: %s %v", method, err)
	}
	if _, err := open(rejects + `case "$*" in *--comment*|*-C*) exit 1;; esac`); err != nil {
		t.Errorf("a system without comments: %v", err)
	}
	if _, err := open(rejects + `echo "no permission"; exit 1`); err == nil || !strings.Contains(err.Error(), "iptables could not open 8089/tcp: no permission") {
		t.Errorf("a refused rule: %v", err)
	}
	if method, err := open(`exit 1`); err != nil || method != "" {
		t.Errorf("unreadable rules: %s %v", method, err)
	}
	if method, err := Open(nil); err != nil || method != "no ports to open" {
		t.Errorf("no rules: %s %v", method, err)
	}
}

func TestNftables(t *testing.T) {
	calls := testroot.Tools(t, map[string]string{
		"nft":      `[ "$1" = -j ] && echo '` + strings.ReplaceAll(blockingTable, "GolangTAKServer", comment) + `'; [ "$REFUSE" != "$1" ]`,
		"iptables": `[ "$1" = -S ] && echo "-P INPUT DROP"; [ "$1" != -C ]`,
	})
	const inserted = `nft insert rule inet filter input tcp dport 8089 accept comment "` + comment + `"`
	method, err := Open(testRules)
	if err != nil || !strings.HasPrefix(method, "iptables (") || !strings.Contains(method, ", nftables (") {
		t.Fatalf("%s %v", method, err)
	}
	wantCalls(t, calls(), "nft delete rule inet filter input handle 9", inserted)
	Close(testRules)
	wantCalls(t, calls(), "nft delete rule inet filter input handle 9")
	t.Setenv("REFUSE", "insert")
	if _, err := Open(testRules); err == nil || !strings.Contains(err.Error(), "nftables could not open 8089/tcp in inet filter input") {
		t.Errorf("a refused rule: %v", err)
	}
	t.Setenv("REFUSE", "-j")
	if found, err := nftOpen(testRules); found || err != nil {
		t.Errorf("an unreadable ruleset: %v %v", found, err)
	}
	testroot.Tools(t, map[string]string{"nft": `echo '{"nftables":[]}'`})
	if found, err := nftOpen(testRules); found || err != nil {
		t.Errorf("an open firewall: %v %v", found, err)
	}
}

func TestIptablesRulesAreSavedToTheSystemFile(t *testing.T) {
	if !testroot.Enter(t) {
		return
	}
	const file = "/etc/iptables/rules.v4"
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	testroot.Tools(t, map[string]string{
		"iptables":             `[ "$1" = -S ] && echo "-P INPUT DROP"; [ "$1" != -C ]`,
		"iptables-save":        "echo saved rules",
		"netfilter-persistent": "exit 1",
	})
	if method, err := Open(testRules); err != nil || method != "iptables (saved to "+file+")" {
		t.Errorf("%s %v", method, err)
	}
	if text, _ := os.ReadFile(file); string(text) != "saved rules\n" {
		t.Errorf("saved %q", text)
	}
}
