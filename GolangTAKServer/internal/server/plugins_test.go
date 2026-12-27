package server

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestPluginHelperProcess(t *testing.T) {
	mode := os.Getenv("GOLANGTAKSERVER_TEST_HELPER")
	if mode == "" {
		t.Skip("helper process for the plugin tests")
	}
	switch mode {
	case "web":
		webHelper()
		return
	case "listen":
		if _, err := net.Listen("tcp", os.Getenv("LISTEN")); err != nil {
			fmt.Println("helper error", err)
			os.Exit(2)
		}
		time.Sleep(time.Hour)
	case "server":
		newTestServerIn(t, os.Getenv("DATA"), func(c *Config) {
			c.Plugins = []PluginConfig{pluginHelper(t, "lonely", "listen", "LISTEN", os.Getenv("LISTEN"))}
		})
		time.Sleep(time.Hour)
	}
	req, _ := http.NewRequest("GET", os.Getenv("GOLANGTAKSERVER_URL")+"/api/me", nil)
	req.Header.Set("Authorization", "Bearer "+os.Getenv("GOLANGTAKSERVER_TOKEN"))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		fmt.Println("helper error", err)
		os.Exit(2)
	}
	var me struct {
		User string `json:"user"`
	}
	json.NewDecoder(resp.Body).Decode(&me)
	resp.Body.Close()
	fmt.Println(
		"helper ok",
		resp.StatusCode,
		me.User,
		os.Getenv("GOLANGTAKSERVER_PLUGIN"),
		os.Getenv("PLUGIN_SETTING"),
	)
	if mode == "crash" {
		os.Exit(3)
	}
	for {
		time.Sleep(time.Hour)
	}
}

// pluginHelper is a plugin that runs this test program in the given mode.
func pluginHelper(t *testing.T, name, mode string, env ...string) PluginConfig {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	vars := map[string]string{"GOLANGTAKSERVER_TEST_HELPER": mode}
	for i := 0; i < len(env); i += 2 {
		vars[env[i]] = env[i+1]
	}
	return PluginConfig{Name: name, Command: exe, Args: []string{"-test.run=^TestPluginHelperProcess$"}, Enabled: true, Env: vars}
}

func TestAPluginOfAKilledServerIsEnded(t *testing.T) {
	dir, address := t.TempDir(), "127.0.0.1:"+strconv.Itoa(freePort(t))
	runs := func() bool {
		c, err := net.DialTimeout("tcp", address, time.Second)
		if err == nil {
			c.Close()
		}
		return err == nil
	}
	helper := pluginHelper(t, "", "server")
	doomed := exec.Command(helper.Command, helper.Args...)
	doomed.Env = append(os.Environ(), "GOLANGTAKSERVER_TEST_HELPER=server", "DATA="+dir, "LISTEN="+address)
	output, err := os.Create(filepath.Join(t.TempDir(), "server.log"))
	if err != nil {
		t.Fatal(err)
	}
	defer output.Close()
	doomed.Stdout, doomed.Stderr = output, output
	if err := doomed.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if said, err := os.ReadFile(output.Name()); t.Failed() && err == nil {
			t.Logf("the first server said: %s", said)
		}
	})
	waitFor(t, "the plugin to start", 30*time.Second, runs)
	mark := filepath.Join(dir, "plugins", "lonely", pluginRunFile)
	waitFor(t, "the plugin's process to be recorded", 5*time.Second, func() bool { b, _ := os.ReadFile(mark); return len(b) > len("0\n") })
	if err := doomed.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	doomed.Wait()
	if !runs() {
		t.Fatal("the plugin ended with the server, so nothing was left to end")
	}
	newTestServerIn(t, dir, nil)
	if runs() {
		t.Error("the plugin of the killed server still runs")
	}
	if _, err := os.Stat(mark); err == nil {
		t.Error("the record of the plugin's process stayed")
	}
}

func TestARecordOfAnotherProgramEndsNothing(t *testing.T) {
	address := "127.0.0.1:" + strconv.Itoa(freePort(t))
	helper := pluginHelper(t, "", "listen")
	other := exec.Command(helper.Command, helper.Args...)
	other.Env = append(os.Environ(), "GOLANGTAKSERVER_TEST_HELPER=listen", "LISTEN="+address)
	pluginSysProcAttr(other)
	if err := other.Start(); err != nil {
		t.Fatal(err)
	}
	ended := make(chan struct{})
	go func() { other.Wait(); close(ended) }()
	defer other.Process.Kill()
	mark := filepath.Join(t.TempDir(), pluginRunFile)
	for _, record := range []string{fmt.Sprintln(other.Process.Pid), fmt.Sprintln(other.Process.Pid, 1), "0\n", "", "damaged"} {
		if err := os.WriteFile(mark, []byte(record), 0o600); err != nil {
			t.Fatal(err)
		}
		if endLeftoverPlugin(mark) {
			t.Errorf("the record %q ended something", record)
		}
	}
	select {
	case <-ended:
		t.Error("a program with a reused process number was ended")
	case <-time.After(300 * time.Millisecond):
	}
}

func waitFor(t *testing.T, what string, timeout time.Duration, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func pluginState(s *Server, name string) PluginStatus {
	for _, p := range s.pluginStatusList() {
		if p.Name == name {
			return p
		}
	}
	return PluginStatus{}
}

func pluginLogText(s *Server, name string) string {
	lines, _ := s.plugins.logs(name)
	return strings.Join(lines, "\n")
}

func TestServerPlugins(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	helper := func(name, mode string) PluginConfig {
		return PluginConfig{
			Name:    name,
			Command: exe,
			Args:    []string{"-test.run=^TestPluginHelperProcess$"},
			Enabled: true,
			Env:     map[string]string{"GOLANGTAKSERVER_TEST_HELPER": mode, "PLUGIN_SETTING": "configured"},
		}
	}
	s := newTestServer(t, func(c *Config) {
		c.Plugins = []PluginConfig{helper("steady", "run"), helper("crashy", "crash")}
	})

	waitFor(t, "the steady plugin to call the API", 20*time.Second, func() bool {
		return strings.Contains(pluginLogText(s, "steady"), "helper ok 200 plugin-steady steady configured")
	})
	if st := pluginState(s, "steady"); st.State != "running" || st.PID == 0 {
		t.Fatalf("steady plugin status %+v", st)
	}
	waitFor(t, "the crashing plugin to be restarted", 20*time.Second, func() bool {
		return pluginState(s, "crashy").Restarts >= 2
	})
	if st := pluginState(s, "crashy"); !strings.Contains(st.LastExit, "status 3") {
		t.Fatalf("crashy last exit %q", st.LastExit)
	}

	s.dir.AddUser("pluginadmin", "plugin-password", true, nil)
	secret, _, err := s.dir.CreateToken("pluginadmin", "api", "test", time.Hour, 0)
	if err != nil {
		t.Fatal(err)
	}
	base := "http://127.0.0.1:" + strconv.Itoa(s.Config().Ports.HTTP)
	auth := map[string]string{"Authorization": "Bearer " + secret, "Content-Type": "application/json"}
	body := `{"name":"evil","command":"/bin/sh","args":["-c","id"],"enabled":true}`
	if st, b := doReq(t, http.DefaultClient, "PUT", base+"/api/server-plugins/evil", strings.NewReader(body), auth); st != http.StatusForbidden {
		t.Fatalf("adding a plugin with an API token returned %d %s", st, b)
	}
	st, b, _ := s.LocalRequest(
		"PUT",
		"/api/server-plugins/third",
		[]byte(
			`{"name":"third","command":`+strconv.Quote(
				exe,
			)+`,"args":["-test.run=^TestPluginHelperProcess$"],"env":{"GOLANGTAKSERVER_TEST_HELPER":"run"},"enabled":true}`,
		),
	)
	if st != http.StatusOK {
		t.Fatalf("adding a plugin from the command line returned %d %s", st, b)
	}
	waitFor(t, "the third plugin to start", 20*time.Second, func() bool {
		return strings.Contains(pluginLogText(s, "third"), "helper ok 200 plugin-third third")
	})

	var settings Config
	if st, b := doReq(t, http.DefaultClient, "GET", base+"/api/settings", nil, auth); st != 200 {
		t.Fatalf("settings %d %s", st, b)
	} else if err := json.Unmarshal(b, &settings); err != nil {
		t.Fatal(err)
	}
	for _, p := range settings.Plugins {
		for _, v := range p.Env {
			if v != "********" {
				t.Fatalf("plugin environment leaked in settings: %v", p.Env)
			}
		}
	}
	tamper := `{"plugins":[{"name":"evil","command":"/bin/sh","enabled":true}]}`
	if st, b := doReq(t, http.DefaultClient, "PUT", base+"/api/settings", strings.NewReader(tamper), auth); st != 200 {
		t.Fatalf("settings update %d %s", st, b)
	}
	for _, p := range s.Config().Plugins {
		if p.Name == "evil" {
			t.Fatal("the settings API changed the plugin list")
		}
	}

	pid := pluginState(s, "steady").PID
	if st, b := doReq(t, http.DefaultClient, "POST", base+"/api/server-plugins/steady/restart", nil, auth); st != 200 {
		t.Fatalf("restart %d %s", st, b)
	}
	waitFor(t, "the steady plugin to restart with a new process", 20*time.Second, func() bool {
		st := pluginState(s, "steady")
		return st.State == "running" && st.PID != 0 && st.PID != pid
	})
	if st, b := doReq(t, http.DefaultClient, "POST", base+"/api/server-plugins/steady/disable", nil, auth); st != 200 {
		t.Fatalf("disable %d %s", st, b)
	}
	if st := pluginState(s, "steady"); st.State != "disabled" || st.PID != 0 {
		t.Fatalf("disabled plugin status %+v", st)
	}
	st, b, _ = s.LocalRequest("DELETE", "/api/server-plugins/third", nil)
	if st != http.StatusOK {
		t.Fatalf("delete %d %s", st, b)
	}
	if _, ok := s.dir.User("plugin-third"); ok {
		t.Fatal("the plugin's account was not removed")
	}
	_, logBody := doReq(t, http.DefaultClient, "GET", base+"/api/server-plugins/crashy/logs", nil, auth)
	var lines []string
	json.Unmarshal(logBody, &lines)
	if len(lines) == 0 {
		t.Fatal("no plugin log lines")
	}
	io.Discard.Write(logBody)
}

func TestLinkCodeConnectsServers(t *testing.T) {
	a := newTestServer(t, nil)
	b := newTestServer(t, nil)
	if _, err := a.CreateLinkInvite("", nil); err == nil {
		t.Fatal("an empty link name was accepted")
	}
	inv, err := a.CreateLinkInvite("Partner Team", nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(inv.Code, linkCodePrefix) || inv.User != "link-partner-team" {
		t.Fatalf("invite %+v", inv)
	}
	if _, err := b.JoinLink("golangtakserver-link:not-a-code", "", nil); err == nil {
		t.Fatal("a damaged code was accepted")
	}
	p, err := b.JoinLink(inv.Code, "hq", nil)
	if err != nil {
		t.Fatal(err)
	}
	if p.Name != "hq" || !strings.HasPrefix(p.URL, "tls://") {
		t.Fatalf("peer %+v", p)
	}
	waitPeer(t, b, "hq")
	checkBothWays(t, a, b, "linkcode")
	waitFor(t, "the link to appear as a server link on the inviting side", 5*time.Second, func() bool {
		for _, c := range a.hub.Clients() {
			if c.Kind == KindPeer && c.Relay && c.Name == "partner-team" {
				return true
			}
		}
		return false
	})
}

func TestPluginsReachAServerThatOnlyHasASecurePort(t *testing.T) {
	s := newTestServer(t, func(c *Config) { c.Ports.HTTP, c.Bind = 0, "127.0.0.1" })
	env := strings.Join(s.pluginEnv(PluginConfig{Name: "x"}, "/data", "secret"), "\n")
	want := "GOLANGTAKSERVER_URL=https://127.0.0.1:" + strconv.Itoa(s.Config().Ports.Enroll)
	if !strings.Contains(env, want) || !strings.Contains(env, "GOLANGTAKSERVER_STREAM_URL=wss://") {
		t.Errorf("the plugin is told\n%s", env)
	}
}
