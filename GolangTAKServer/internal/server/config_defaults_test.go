package server

import (
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

func TestMissingSettingsGetTheirDefaults(t *testing.T) {
	var got Config
	got.DataFeeds = []DataFeedConfig{{}}
	got.Retention.HistoryDays = maxSettingDays + 1
	got.Limits.ReplayLimit = -1
	got.fill()
	want := DefaultConfig()
	want.fill()
	for name, pair := range map[string][2]any{
		"rate limits":  {got.RateLimits, want.RateLimits},
		"name":         {got.Name, want.Name},
		"public group": {got.AnonymousGroup, want.AnonymousGroup},
		"replay":       {got.Replay, want.Replay},
		"organization": {got.Certificates.Organization, want.Certificates.Organization},
		"unit":         {got.Certificates.Unit, want.Certificates.Unit},
		"password":     {got.Certificates.Password, want.Certificates.Password},
		"key size":     {got.Certificates.KeyBits, want.Certificates.KeyBits},
		"client days":  {got.Certificates.ClientDays, want.Certificates.ClientDays},
		"server days":  {got.Certificates.ServerDays, want.Certificates.ServerDays},
		"clients":      {got.Limits.MaxClients, want.Limits.MaxClients},
		"per address":  {got.Limits.MaxPerIP, want.Limits.MaxPerIP},
		"message size": {got.Limits.MaxMessageBytes, want.Limits.MaxMessageBytes},
		"upload size":  {got.Limits.MaxUploadMB, want.Limits.MaxUploadMB},
		"queue":        {got.Limits.QueueLength, want.Limits.QueueLength},
		"idle time":    {got.Limits.IdleTimeoutSec, want.Limits.IdleTimeoutSec},
		"replay limit": {got.Limits.ReplayLimit, 0},
		"cache":        {got.Limits.CacheLimit, want.Limits.CacheLimit},
		"repeater":     {got.Repeater.IntervalSec, want.Repeater.IntervalSec},
		"multicast":    {got.Mesh.TTL, 1},
		"hops":         {got.Federation.MaxHops, want.Federation.MaxHops},
		"fed groups":   {got.Federation.Groups, []string{got.AnonymousGroup}},
		"log level":    {got.LogLevel, want.LogLevel},
		"mesh root":    {got.Meshtastic.Root, want.Meshtastic.Root},
		"channels":     {got.Meshtastic.Channels, want.Meshtastic.Channels},
		"mesh time":    {got.Meshtastic.IntervalSec, want.Meshtastic.IntervalSec},
		"aircraft":     {got.Feeds.ADSB, want.Feeds.ADSB},
		"ships":        {got.Feeds.AIS, want.Feeds.AIS},
		"history days": {got.Retention.HistoryDays, maxSettingDays},
		"feed name":    {got.DataFeeds[0].Name, "Data feed 1"},
		"feed format":  {got.DataFeeds[0].Protocol, "tcp"},
	} {
		if !reflect.DeepEqual(pair[0], pair[1]) {
			t.Errorf("%s is %+v, want %+v", name, pair[0], pair[1])
		}
	}
	if got.NodeID == "" || got.NodeID == want.NodeID || got.Meshtastic.NodeNum == 0 || got.DataFeeds[0].UUID == "" {
		t.Errorf("no identifiers were made: %q %d %q", got.NodeID, got.Meshtastic.NodeNum, got.DataFeeds[0].UUID)
	}
}

func TestSettingsFilesAreReadOrRefused(t *testing.T) {
	dir := t.TempDir()
	if cfg, err := LoadConfig(dir); err != nil || cfg.Name == "" {
		t.Errorf("a new server got %q, %v", cfg.Name, err)
	}
	for text, want := range map[string]string{"\ufeff{\"name\":\"Ops\"}": "", "{\"name\":": "not valid JSON"} {
		if err := os.WriteFile(ConfigPath(dir), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		cfg, err := LoadConfig(dir)
		if want == "" && (err != nil || cfg.Name != "Ops") || want != "" && (err == nil || !strings.Contains(err.Error(), want)) {
			t.Errorf("%q gave %q, %v", text, cfg.Name, err)
		}
	}
	if err := os.Remove(ConfigPath(dir)); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(ConfigPath(dir), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadConfig(dir); err == nil {
		t.Error("a settings file that cannot be read was ignored")
	}
}

func TestTheDataFolderIsFound(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	if got := userDataDir(); got != filepath.Join(home, ".golangtakserver") {
		t.Errorf("a user's folder is %s", got)
	}
	t.Setenv("HOME", "")
	t.Setenv("USERPROFILE", "")
	if got := userDataDir(); got != "golangtakserver-data" {
		t.Errorf("without a home folder it is %s", got)
	}
	t.Setenv("GOLANGTAKSERVER_DATA", home)
	if got := DefaultDataDir(); got != home {
		t.Errorf("the named folder gave %s", got)
	}
	t.Setenv("GOLANGTAKSERVER_DATA", "")
	t.Setenv(legacyDataEnv, "")
	if got := DefaultDataDir(); got != SystemDataDir() && got != userDataDir() {
		t.Errorf("the usual folder is %s", got)
	}
	if runtime.GOOS == "windows" {
		t.Setenv("ProgramData", "")
		if got := SystemDataDir(); got != `C:\ProgramData\GolangTAKServer` {
			t.Errorf("without ProgramData it is %s", got)
		}
	}
}
