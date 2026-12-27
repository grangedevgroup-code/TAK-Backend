package main

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/server"
	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/service"
)

func TestParseArgs(t *testing.T) {
	a, err := parseArgs(
		[]string{"add", "bob", "--admin", "--groups", "Red,Blue", "--password=s3cret-pass", "--data", "/tmp/x", "-5"},
		[]string{"groups", "password"},
		[]string{"admin"},
	)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(a.pos, []string{"add", "bob", "-5"}) {
		t.Fatalf("positionals %v", a.pos)
	}
	if !a.on("admin") || a.val("groups") != "Red,Blue" || a.val("password") != "s3cret-pass" ||
		a.val("data") != "/tmp/x" {
		t.Fatalf("flags %+v %+v", a.vals, a.flags)
	}
	if _, err := parseArgs([]string{"--nope"}, nil, nil); err == nil {
		t.Fatal("unknown option accepted")
	}
	if _, err := parseArgs([]string{"--groups"}, []string{"groups"}, nil); err == nil {
		t.Fatal("missing value accepted")
	}
	if a, err := parseArgs([]string{"--admin=false", "--", "--literal"}, nil, []string{"admin"}); err != nil ||
		a.on("admin") ||
		a.arg(0) != "--literal" {
		t.Fatalf("%v %+v", err, a)
	}
}

func TestCommandAliases(t *testing.T) {
	for alias, want := range map[string]string{"users": "user", "setup": "install", "serve": "run", "log": "logs", "certs": "cert", "settings": "config"} {
		c := findCommand(alias)
		if c == nil || c.name != want {
			t.Fatalf("%s -> %v", alias, c)
		}
	}
	if findCommand("bogus") != nil {
		t.Fatal("unknown command resolved")
	}
}

func TestConfigPatch(t *testing.T) {
	var cfg map[string]any
	b, _ := json.Marshal(server.DefaultConfig())
	json.Unmarshal(b, &cfg)
	cases := []struct {
		key, raw, want string
	}{
		{"ports.tls", "9443", `{"ports":{"tls":9443}}`},
		{"Ports.WebSocket", "0", `{"ports":{"websocket":0}}`},
		{"name", "1234", `{"name":"1234"}`},
		{"allowAnonymous", "false", `{"allowAnonymous":false}`},
		{"extraNames", "tak.example.org, 10.0.0.5", `{"extraNames":["tak.example.org","10.0.0.5"]}`},
		{"mesh.groups", `["239.2.3.1:6969"]`, `{"mesh":{"groups":["239.2.3.1:6969"]}}`},
	}
	for _, c := range cases {
		p, err := patchFor(cfg, c.key, c.raw)
		if err != nil {
			t.Fatalf("%s: %v", c.key, err)
		}
		got, _ := json.Marshal(p)
		if string(got) != c.want {
			t.Fatalf("%s: got %s want %s", c.key, got, c.want)
		}
	}
	if _, err := patchFor(cfg, "ports.nope", "1"); err == nil {
		t.Fatal("unknown key accepted")
	}
	if _, err := patchFor(cfg, "ports.tls", "abc"); err == nil {
		t.Fatal("non-number accepted for a port")
	}
	if _, err := patchFor(cfg, "protobuf", "maybe"); err == nil {
		t.Fatal("non-boolean accepted")
	}
	merged := map[string]any{}
	for _, kv := range [][2]string{{"ports.tls", "1"}, {"ports.tcp", "2"}} {
		p, _ := patchFor(cfg, kv[0], kv[1])
		merge(merged, p)
	}
	got, _ := json.Marshal(merged)
	if string(got) != `{"ports":{"tcp":2,"tls":1}}` {
		t.Fatalf("merge: %s", got)
	}
}

func TestFirewallRules(t *testing.T) {
	cfg := server.DefaultConfig()
	got := strings.Join(ruleStrings(firewallRules(cfg)), " ")
	for _, want := range []string{"8087/tcp", "8088/tcp", "8089/tcp", "8080/tcp", "8443/tcp", "8446/tcp", "8090/tcp", "19023/tcp", "8087/udp", "6969/udp", "17012/udp"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %s in %s", want, got)
		}
	}
	if strings.Contains(got, "9000/tcp") {
		t.Fatal("federation port opened while federation is off")
	}
	if strings.Contains(got, "1883/tcp") {
		t.Fatal("MQTT port opened while Meshtastic is off")
	}
	cfg.Meshtastic.Enabled = true
	if !strings.Contains(strings.Join(ruleStrings(firewallRules(cfg)), " "), "1883/tcp") {
		t.Fatal("MQTT port not opened for Meshtastic")
	}
	cfg.Federation.Enabled = true
	cfg.Ports.Federation = 9000
	if !strings.Contains(strings.Join(ruleStrings(firewallRules(cfg)), " "), "9000/tcp") {
		t.Fatal("federation port not opened")
	}
	cfg.Federation.Token.Enabled = true
	cfg.Inputs = []server.InputConfig{
		{Name: "quic", Protocol: "quic", Port: 8091},
		{Name: "extra", Protocol: "tls", Port: 8092},
		{Name: "off", Protocol: "tcp", Port: 8093, Disabled: true},
	}
	got = strings.Join(ruleStrings(firewallRules(cfg)), " ")
	for _, want := range []string{"8444/tcp", "9002/tcp", "8091/udp", "8092/tcp"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %s in %s", want, got)
		}
	}
	if strings.Contains(got, "8093/") {
		t.Fatal("port of a disabled input opened")
	}
	if r := parseRules(ruleStrings(firewallRules(cfg))); len(r) != len(firewallRules(cfg)) {
		t.Fatal("rules do not round trip")
	}
}

func TestFirewallRulesFollowTheSettings(t *testing.T) {
	cfg := server.DefaultConfig()
	cfg.Video.Enabled, cfg.Video.RTPPort = true, 8000
	cfg.Video.Sources = []server.VideoSource{{Enabled: true, URL: "udp://0.0.0.0:5600"}, {URL: "udp://0.0.0.0:5601"}, {Enabled: true, URL: "rtsp://192.0.2.1:554/x"}}
	cfg.ACME.Enabled = true
	cfg.Voice.Enabled, cfg.Voice.Port = true, 64738
	cfg.Inputs = []server.InputConfig{{Name: "u", Protocol: "UDP", Port: 7001}}
	cfg.DataFeeds = []server.DataFeedConfig{
		{Enabled: true, Protocol: "ais"}, {Enabled: true, Protocol: "ais", Address: "192.0.2.1", Port: 7002}, {Enabled: true, Protocol: "osmand"},
		{Enabled: true, Protocol: "tcp", Port: 7003}, {Protocol: "tcp", Port: 7004}, {Enabled: true, Protocol: "sbs", Port: 7005},
	}
	cfg.Mesh.Enabled, cfg.Mesh.Groups = true, []string{"239.2.3.1:7006", "broken"}
	open := " " + strings.Join(ruleStrings(firewallRules(cfg)), " ") + " "
	for _, want := range []string{"8000/udp", "8001/udp", "5600/udp", "80/tcp", "64738/tcp", "64738/udp", "3478/udp", "7001/udp", "10110/udp", "5055/tcp", "7003/tcp", "7006/udp"} {
		if !strings.Contains(open, " "+want+" ") {
			t.Errorf("%s is closed in%s", want, open)
		}
	}
	for _, closed := range []string{"5601/", "554/", "7002/", "7004/", "7005/"} {
		if strings.Contains(open, " "+closed) {
			t.Errorf("%s is open for nothing", closed)
		}
	}
}

func TestSplitEnv(t *testing.T) {
	got := splitEnv("WELCOME_MESSAGE=Welcome, %s. Radio check,A=1, B_2=x")
	want := []string{"WELCOME_MESSAGE=Welcome, %s. Radio check", "A=1", "B_2=x"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("splitEnv = %q", got)
	}
	if len(splitEnv("")) != 0 {
		t.Fatal("empty input produced values")
	}
}

func TestAServerThatRunsIsCalledRunningWithoutRights(t *testing.T) {
	if got := stateWithoutRights(service.StatusRunning); !strings.HasPrefix(got, "running;") {
		t.Errorf("a running service is shown as %q", got)
	}
	if got := stateWithoutRights(service.StatusStopped); !strings.HasPrefix(got, "unknown,") {
		t.Errorf("a stopped service is shown as %q", got)
	}
}

// A 32-bit program that used the folder Windows names to it would leave a second copy beside the 64-bit one.
func TestTheProgramHasOneFolderOnWindows(t *testing.T) {
	t.Setenv("ProgramFiles", `C:\Program Files (x86)`)
	t.Setenv("ProgramW6432", `C:\Program Files`)
	if got := programFiles(); got != `C:\Program Files` {
		t.Errorf("a 32-bit program installs into %s", got)
	}
	t.Setenv("ProgramW6432", "")
	if got := programFiles(); got != `C:\Program Files (x86)` {
		t.Errorf("32-bit Windows gives %s", got)
	}
	t.Setenv("ProgramFiles", "")
	if got := programFiles(); got != `C:\Program Files` {
		t.Errorf("without a setting it is %s", got)
	}
}
