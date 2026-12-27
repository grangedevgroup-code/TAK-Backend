//go:build linux

package main

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"io"
	"io/fs"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime/coverage"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/server"
	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/testroot"
	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/update"
)

const slowCommand = 2 * time.Second

const programPath = "/usr/local/bin/golangtakserver"

// TestMain runs the real program when the test binary was copied under the program's name.
func TestMain(m *testing.M) {
	if filepath.Base(os.Args[0]) != filepath.Base(programPath) {
		os.Exit(m.Run())
	}
	code := realMain(os.Args[1:])
	if dir := os.Getenv("PROGRAM_COVERAGE"); dir != "" {
		coverage.WriteMetaDir(dir)
		coverage.WriteCountersDir(dir)
	}
	os.Exit(code)
}

type commandCase struct {
	line string
	code int
	want string
}

// output returns everything the function prints.
func output(t *testing.T, run func()) string {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	text := make(chan string)
	go func() { b, _ := io.ReadAll(r); text <- string(b) }()
	stdout, stderr := os.Stdout, os.Stderr
	os.Stdout, os.Stderr = w, w
	defer func() { os.Stdout, os.Stderr = stdout, stderr }()
	run()
	w.Close()
	return <-text
}

func runCommand(t *testing.T, args ...string) (int, string) {
	t.Helper()
	code := 0
	text := output(t, func() { code = realMain(args) })
	return code, text
}

func runCommands(t *testing.T, cases []commandCase) {
	t.Helper()
	for _, c := range cases {
		began := time.Now()
		code, text := runCommand(t, strings.Fields(c.line)...)
		if took := time.Since(began); took > slowCommand {
			t.Logf("%s took %s", c.line, took.Round(pollInterval/5))
		}
		if code != c.code || !strings.Contains(text, c.want) {
			t.Errorf("%s\n  ended with %d, want %d and %q in\n%s", c.line, code, c.code, c.want, text)
		}
	}
}

// start runs the real program in the background and returns its output so far and a way to stop it.
func start(t *testing.T, args ...string) (func() string, func() error) {
	t.Helper()
	log := filepath.Join(t.TempDir(), "output")
	f, err := os.Create(log)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(programPath, args...)
	cmd.Stdout, cmd.Stderr = f, f
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	f.Close()
	stopped := false
	stop := func() error {
		stopped = true
		cmd.Process.Signal(syscall.SIGTERM)
		return cmd.Wait()
	}
	t.Cleanup(func() {
		if !stopped {
			stop()
		}
	})
	return func() string { b, _ := os.ReadFile(log); return string(b) }, stop
}

func eventually(t *testing.T, what string, done func() bool) {
	t.Helper()
	const patience = 40 * time.Second
	for deadline := time.Now().Add(patience); time.Now().Before(deadline); time.Sleep(pollInterval / 5) {
		if done() {
			return
		}
	}
	t.Fatalf("%s did not happen", what)
}

func zipOf(t *testing.T, files map[string]string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "plugin.zip")
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for name, text := range files {
		h := &zip.FileHeader{Name: name, Method: zip.Deflate}
		h.SetMode(0o755)
		if text == "a link" {
			h.SetMode(0o777 | fs.ModeSymlink)
		}
		w, err := z.CreateHeader(h)
		if err != nil {
			t.Fatal(err)
		}
		io.WriteString(w, text)
	}
	z.Close()
	if err := os.WriteFile(path, b.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func authority(t *testing.T) (*x509.Certificate, *rsa.PrivateKey) {
	t.Helper()
	const keyBits = 2048
	key, err := rsa.GenerateKey(rand.Reader, keyBits)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "Other CA"}, NotAfter: time.Now().Add(time.Hour), IsCA: true,
		BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageCRLSign | x509.KeyUsageDigitalSignature,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, _ := x509.ParseCertificate(der)
	return cert, key
}

func writePEM(t *testing.T, name, kind string, der []byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: kind, Bytes: der}), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// serveDownloads answers for the given web sites inside the private network.
func serveDownloads(t *testing.T, h http.Handler, hosts ...string) {
	t.Helper()
	ca, key := authority(t)
	leaf := &x509.Certificate{SerialNumber: big.NewInt(2), DNSNames: hosts, NotAfter: time.Now().Add(time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, leaf, ca, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("SSL_CERT_FILE", writePEM(t, "ca.pem", "CERTIFICATE", ca.Raw))
	os.Remove("/etc/hosts")
	if err := os.WriteFile("/etc/hosts", []byte("127.0.0.1 localhost "+strings.Join(hosts, " ")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	ln, err := tls.Listen("tcp", "127.0.0.1:443", &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}})
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: h}
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Shutdown(context.Background()) })
}

func prepared(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "data")
	a := &args{vals: map[string]string{"address": "tak.example.org", "name": "Test", "admin-password": "boss-password"}, flags: map[string]bool{}}
	if _, user, pw, created, err := prepareData(a, dir); err != nil || user == "" || pw != "boss-password" || !created {
		t.Fatalf("%s %s %v %v", user, pw, created, err)
	}
	t.Setenv("GOLANGTAKSERVER_DATA", dir)
	return dir
}

// An account without rights cannot see whether the server runs, so status must not call it stopped.
func TestStatusWithoutRightsSaysSo(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root may read every folder")
	}
	dir := prepared(t)
	if err := os.Chmod(dir, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(dir, 0o700) })
	runCommands(t, []commandCase{{"status", 0, "unknown, because only root may read its data"}})
}

const pluginManifest = `{"name":"beacon","version":"1.2","command":"run.sh","settings":[{"key":"rate","label":"Rate"}]}`

var linkCode = regexp.MustCompile(`(?m)^(\S{40,})$`)

// manage runs every management command, which must work the same with the server stopped and running.
func manage(t *testing.T, saved string) {
	t.Helper()
	work := t.TempDir()
	t.Chdir(work)
	folder := filepath.Join(work, "beacon-src")
	for name, text := range map[string]string{"plugin.json": pluginManifest, "run.sh": "#!/bin/sh\necho beacon $PLUGIN\nexec /usr/bin/sleep 60\n", "sub/data.txt": "x", ".git/config": "x"} {
		os.MkdirAll(filepath.Dir(filepath.Join(folder, name)), 0o755)
		if err := os.WriteFile(filepath.Join(folder, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	os.Symlink("/etc/passwd", filepath.Join(folder, "link"))
	packed := zipOf(t, map[string]string{"beacon-2/": "", "beacon-2/plugin.json": strings.Replace(pluginManifest, "1.2", "2.0", 1), "beacon-2/run.sh": "#!/bin/sh\nexec /usr/bin/sleep 60\n"})
	runCommands(t, []commandCase{
		{"user", 2, "usage:"}, {"user add", 2, "usage:"}, {"user del", 2, "usage:"}, {"user passwd", 2, "usage:"}, {"user admin", 2, "usage:"},
		{"user disable", 2, "usage:"}, {"user groups", 2, "usage:"}, {"user revoke", 2, "usage:"}, {"user package", 2, "usage:"}, {"user qr", 2, "usage:"},
		{"user show", 2, "usage:"}, {"user dance", 2, "usage:"},
		{"user add mia --groups Night,Day --callsign Mia --team Red --role Medic", 0, "Password: "},
		{"user add mia", 1, "exists"},
		{"user add otto --password otto-password --admin", 0, "User otto created"},
		{"user passwd mia", 0, "New password for mia"},
		{"user passwd mia mia-password", 0, "Password for mia changed"},
		{"user passwd nobody", 1, "no such user"},
		{"user admin mia maybe", 2, "usage:"}, {"user admin mia", 0, "access: true"}, {"user admin mia off", 0, "access: false"}, {"user admin nobody", 1, "no such user"},
		{"user disable otto", 0, "User otto disabled"}, {"user disable nobody", 1, "no such user"},
		{"user groups mia --groups Night", 0, "receives from: Night"},
		{"user groups mia --in Night,Day --out Day", 0, "mia receives from: "},
		{"user groups nobody --in Night", 1, "no such user"}, {"user groups nobody", 1, "no such user"},
		{"user list", 0, "admin (disabled)"}, {"users ls", 0, "in:"},
		{"user package mia first.zip", 0, "Saved "}, {"user package mia --host 192.0.2.1 --type enroll", 0, "Saved "}, {"user package mia .", 0, "Saved "},
		{"user package mia /missing/x.zip", 1, "no such file"}, {"user package nobody", 1, ""},
		{"user show mia", 0, "valid until"}, {"user show nobody", 1, "no such user"},
		{"user qr mia", 0, "scan with ATAK"}, {"qr mia --host 192.0.2.1", 0, "one-time code"}, {"qr nobody", 1, ""},
		{"user revoke mia", 0, "Certificates of mia revoked"}, {"user show mia", 0, "revoked"}, {"user revoke nobody", 1, "no such user"},
		{"qr", 0, "iTAK quick connect for tak.example.org"}, {"qr --host 192.0.2.1", 0, "192.0.2.1"},
		{"connect", 0, "Truststore pw"}, {"connect --host 192.0.2.1 --user mia", 0, "one-time code"},
		{"group", 2, "usage:"}, {"group add", 2, "usage:"}, {"group del", 2, "usage:"}, {"group dance", 2, "usage:"},
		{"group add Reserve --description Spare", 0, "Group Reserve created"}, {"groups list", 0, "Spare"},
		{"group del Reserve", 0, "Group Reserve deleted"}, {"group del Reserve", 1, ""},
		{"peer", 2, "usage:"}, {"peer invite", 2, "usage:"}, {"peer join", 2, "usage:"}, {"peer add x", 2, "usage:"}, {"peer dance", 2, "usage:"},
		{"peer join nonsense", 1, ""}, {"peer del far", 1, "no peer named"}, {"peer enable far", 1, "no peer named"},
		{"peer add far tcp://192.0.2.9:8087 --user u --password p --trust /missing", 1, "no such file"},
		{"peer add far tcp://192.0.2.9:8087 --user u --password p --cert first.zip --insecure --no-presence --groups Night", 0, "Saved."},
		{"peer add far tcp://192.0.2.9:8087", 1, "already exists"}, {"peers list", 0, "tcp://192.0.2.9:8087"},
		{"peer disable far", 0, "Saved."}, {"peer del far", 0, "Saved."}, {"peer invite north", 0, "Link code for north"},
		{"config", 2, "usage:"}, {"config dance", 2, "usage:"}, {"config path", 0, "config.json"}, {"config show", 0, `"address": "tak.example.org"`},
		{"config get", 2, "usage:"}, {"config get nothing", 1, "unknown setting"}, {"config get address", 0, "tak.example.org"}, {"config get ports.tls", 0, "8089"},
		{"config set name", 2, "usage:"}, {"config set nothing x", 1, "unknown setting"}, {"config set ports.tls abc", 1, "not a number"},
		{"config set name Renamed limits.maxUploadMB 9 limits.replayLimit 10", 0, "Saved"}, {"config set ports.udp 6970", 0, saved},
		{"cert", 2, "usage:"}, {"cert dance", 2, "usage:"}, {"cert info", 0, "tak.example.org"}, {"cert renew", 0, "renewed"},
		{"cert revoke", 2, "usage:"}, {"cert revoke 00", 1, "check the serial"}, {"cert import-ca", 2, "usage:"}, {"cert import-ca /missing /missing", 1, "no such file"},
		{"cert import-ca first.zip /missing", 1, "no such file"}, {"cert import-ca first.zip first.zip", 1, ""},
		{"plugin", 2, "usage:"}, {"plugin dance", 2, "usage:"}, {"plugin list", 0, "No server plugins"}, {"plugin add", 2, "usage:"}, {"plugin install", 2, "usage:"},
		{"plugin settings", 2, "usage:"}, {"plugin del", 2, "usage:"}, {"plugin enable", 2, "usage:"}, {"plugin logs", 2, "usage:"},
		{"plugin add watch ./beacon-src/run.sh a b --dir . --env K=V,W,L=M --disabled", 0, "Plugin watch saved"},
		{"plugin add watch x --env =1", 1, "NAME=VALUE"}, {"plugin add bad/name x", 1, ""},
		{"plugin settings watch", 0, "no settings"}, {"plugin settings nothing", 1, "no server plugin"},
		{"plugin install /missing", 1, "no such file"}, {"plugin install first.zip", 1, "no plugin.json"}, {"plugin install http://192.0.2.1/x.zip", 1, "over https"},
		{"plugin install " + folder, 0, "Installed beacon 1.2"}, {"plugin settings beacon rate=5", 0, "Settings for beacon saved"},
		{"plugin settings beacon rate", 1, "KEY=VALUE"}, {"plugin settings beacon", 0, "5"}, {"plugin settings nothing a=b", 1, ""},
		{"plugin install " + packed, 0, "Upgrading beacon"}, {"plugin settings beacon", 0, "5"}, {"plugin list", 0, "beacon"},
		{"plugin disable beacon", 0, "disable done"}, {"plugin enable nothing", 1, ""}, {"plugin logs beacon", 0, ""}, {"plugin logs nothing", 1, ""},
		{"plugin uninstall beacon", 0, "Plugin beacon removed"}, {"plugin del watch", 0, "removed"}, {"plugin del watch", 1, ""},
		{"cluster", 0, "not in a cluster"}, {"cluster dance", 2, "usage:"}, {"cluster join", 2, "usage:"}, {"cluster join nonsense", 1, ""},
		{"backup saved.zip --files", 0, "Saved "}, {"logs -n x", 2, "usage:"}, {"logs -n 5", 0, ""},
		{"user del otto", 0, "User otto deleted"}, {"user del mia", 0, "User mia deleted"}, {"user del mia", 1, "no such user"},
	})
	if text, err := os.ReadFile("first.zip"); err != nil || !bytes.HasPrefix(text, []byte("PK")) {
		t.Errorf("the connection package: %v", err)
	}
	if _, err := os.Stat(filepath.Join(os.Getenv("GOLANGTAKSERVER_DATA"), "plugin-apps", "beacon")); err == nil {
		t.Error("the files of a removed plugin were kept")
	}
}

// deviceFile unpacks one file of a connection package.
func deviceFile(t *testing.T, pack, prefix string) string {
	t.Helper()
	z, err := zip.OpenReader(pack)
	if err != nil {
		t.Fatal(err)
	}
	defer z.Close()
	names := []string{}
	for _, f := range z.File {
		names = append(names, f.Name)
		if !strings.HasPrefix(f.Name, prefix) {
			continue
		}
		r, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		content, _ := io.ReadAll(r)
		path := filepath.Join(t.TempDir(), filepath.Base(f.Name))
		if err := os.WriteFile(path, content, 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	t.Fatalf("no %s in %v", prefix, names)
	return ""
}

func loadTest(t *testing.T) {
	t.Helper()
	pack := filepath.Join(t.TempDir(), "device.zip")
	runCommands(t, []commandCase{{"user add load", 0, "created"}, {"user package load " + pack, 0, "Saved"}})
	device, trust := deviceFile(t, pack, "certs/load-"), deviceFile(t, pack, "certs/truststore-")
	const quick = " --clients 3 --every 0.1 --duration 1500ms --ramp 0.2"
	runCommands(t, []commandCase{
		{"bench" + quick, 0, "Latency"},
		{"bench --cert " + device + " --insecure" + quick, 0, "Latency"},
		{"bench --cert " + device + " --trust " + trust + " --clients 1 --duration 1", 0, "1 connected of 1"},
		{"bench --cert " + device + " --trust " + os.Getenv("GOLANGTAKSERVER_DATA") + "/certs/ca.pem --clients 1 --duration 1", 0, "1 connected of 1"},
		{"bench --port 1 --clients 1 --duration 1", 1, "refused"},
		{"bench --port x", 1, "not a port number"}, {"bench --clients 0", 1, "between 1"}, {"bench --every 0", 1, "at least 0.01"},
		{"bench --duration x", 1, "at least 1 second"}, {"bench --duration 1 --ramp 5", 1, "shorter than"},
		{"bench --tls", 1, "needs a client certificate"}, {"bench --cert /missing", 1, "no such file"}, {"bench --cert " + pack, 1, "device.zip"},
		{"bench --cert " + device + " --trust /missing", 1, "no such file"}, {"bench --cert " + device + " --trust " + pack, 1, "not a PEM"},
		{"user del load", 0, "deleted"},
	})
}

func TestManagingAStoppedServer(t *testing.T) {
	if !testroot.Enter(t) {
		return
	}
	dir := prepared(t)
	runCommands(t, []commandCase{{"selftest", 1, "check(s) failed"}})
	manage(t, "applies when the server starts")
	ca, key := authority(t)
	certFile := writePEM(t, "ca.pem", "CERTIFICATE", ca.Raw)
	keyFile := writePEM(t, "ca.key", "RSA PRIVATE KEY", x509.MarshalPKCS1PrivateKey(key))
	runCommands(t, []commandCase{
		{"cert import-ca " + certFile + " " + keyFile, 0, "Imported CA Other CA"},
		{"cert info", 0, "Other CA"},
		{"selftest", 1, "self-test certificate"},
		{"status", 0, "not running"},
		{"config set ports.http 0 ports.enroll 0 ports.https 0 --data " + dir, 0, "Saved"},
		{"user list --data /missing", 1, "no GolangTAKServer data"},
		{"logs --data /missing", 1, "no such file"},
		{"cert info --data /missing", 1, "no such file"},
		{"selftest --data /missing", 1, "self-test certificate"},
		{"help", 0, "commands:"}, {"help install", 0, "usage: golangtakserver install"}, {"help dance", 1, "unknown command"},
		{"--help", 0, "commands:"}, {"--version", 0, "GolangTAKServer "}, {"dance", 2, "unknown command"}, {"user --dance", 2, "unknown option"},
		{"group list --help", 0, "usage: golangtakserver group"}, {"supervise", 2, "usage:"},
	})
	if err := os.WriteFile(filepath.Join(dir, "certs", "ca.pem"), []byte("broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	runCommands(t, []commandCase{{"cert info", 1, "not a valid certificate"}})
}

func TestManagingARunningServer(t *testing.T) {
	if !testroot.Enter(t) {
		return
	}
	dir := prepared(t)
	if err := copyBinary(os.Args[0], programPath); err != nil {
		t.Fatal(err)
	}
	shown, stop := start(t, "run")
	eventually(t, "the server start", func() bool { return strings.Contains(shown(), "iTAK quick connect") })
	runCommands(t, []commandCase{{"selftest", 0, "All checks passed."}, {"status", 0, "valid until"}, {"run", 1, "already running"}})
	loadTest(t)
	followed, stopFollowing := start(t, "logs", "-f", "-n", "1")
	manage(t, "The server is restarting")
	eventually(t, "the restarted server", func() bool { code, _ := runCommand(t, "selftest"); return code == 0 })
	eventually(t, "new log lines", func() bool { return strings.Contains(followed(), "restarting") })
	if err := stopFollowing(); err != nil {
		t.Errorf("following the log: %v", err)
	}
	code, invited := runCommand(t, "peer", "invite", "south")
	link := linkCode.FindString(invited)
	if code != 0 || link == "" {
		t.Fatalf("no link code in %s", invited)
	}
	runCommands(t, []commandCase{{"peer join " + link + " --name loop", 1, "made on this server"}, {"cluster invite", 0, "Cluster code"}})
	eventually(t, "the cluster", func() bool { _, text := runCommand(t, "cluster"); return strings.Contains(text, "No other nodes") })
	runCommands(t, []commandCase{{"cluster leave", 0, "left the cluster"}})
	ca, key := authority(t)
	eventually(t, "the server after leaving", func() bool { code, _ := runCommand(t, "selftest"); return code == 0 })
	runCommands(t, []commandCase{{
		"cert import-ca " + writePEM(t, "ca.pem", "CERTIFICATE", ca.Raw) + " " + writePEM(t, "ca.key", "RSA PRIVATE KEY", x509.MarshalPKCS1PrivateKey(key)),
		0, "restarting with the new CA",
	}})
	eventually(t, "the server with the new authority", func() bool {
		code, text := runCommand(t, "selftest")
		return code == 0 && strings.Contains(text, "passed")
	})
	runCommands(t, []commandCase{{"config set ports.http 0", 0, "restarting"}})
	eventually(t, "managing over TLS", func() bool { code, _ := runCommand(t, "group", "list"); return code == 0 })
	if err := stop(); err != nil {
		t.Errorf("the server ended with %v\n%s", err, shown())
	}
	os.WriteFile(server.ConfigPath(dir), []byte("{"), 0o600)
	runCommands(t, []commandCase{{"run", 1, ""}, {"run --service", 1, ""}, {"service", 1, ""}, {"user list", 1, ""}, {"selftest", 1, ""}, {"run --name X", 1, ""}})
	if log, _ := os.ReadFile(filepath.Join(dir, "logs", "golangtakserver.log")); !bytes.Contains(log, []byte("ERROR could not start")) {
		t.Error("a failed start left no trace in the log")
	}
}

func TestSupervisorRestartsTheServer(t *testing.T) {
	if !testroot.Enter(t) {
		return
	}
	if err := copyBinary(os.Args[0], programPath); err != nil {
		t.Fatal(err)
	}
	failing, stop := start(t, "supervise", "help", "dance")
	eventually(t, "a second restart", func() bool { return strings.Contains(failing(), "restarting in 2s") })
	if err := stop(); err != nil {
		t.Error(err)
	}
	dir := prepared(t)
	shown, stop := start(t, "supervise", "run", "--data", dir)
	eventually(t, "the supervised server", func() bool { return strings.Contains(shown(), "is running") })
	if err := stop(); err != nil {
		t.Error(err)
	}
	if _, err := net.DialTimeout("tcp", "127.0.0.1:8089", time.Second); err == nil {
		t.Error("the server outlived its supervisor")
	}
}

const (
	workingSystemctl = `pid="$TOOL_LOG.pid.$2"
alive() { [ -e "$pid" ] && kill -0 "$(cat "$pid")" 2>/dev/null; }
halt() { alive && { kill "$(cat "$pid")"; while alive; do sleep 0.1; done; }; rm -f "$pid"; }
launch() { alive && return; line=$(sed -n s/^ExecStart=//p "/etc/systemd/system/$2.service"); setsid sh -c "exec $line" >>/var/log/service.log 2>&1 & echo $! >"$pid"; }
case "$1" in start) launch "$@";; stop) halt;; restart) halt; launch "$@";; is-active) alive && echo active;; esac`
	fakeUfw       = `[ "$1" = status ] && echo "Status: active"; exit 0`
	fakeZeroTier  = `case "$*" in *info*) echo '{"address":"abcdef0123"}';; *listnetworks*) cat "$TOOL_LOG.networks" 2>/dev/null || echo '[{"nwid":"0123456789abcdef","name":"field","status":"OK","assignedAddresses":["10.9.8.7/24","bad"]}]';; esac`
	fakeTailscale = `case "$1" in status) cat "$TOOL_LOG.tail" 2>/dev/null || echo '{"BackendState":"Running","AuthURL":"https://login.example/x","Self":{"HostName":"box","DNSName":"box.net.ts.","TailscaleIPs":["100.64.0.7"]},"CurrentTailnet":{"Name":"example.org"}}';; esac`
)

func TestInstallUseAndRemove(t *testing.T) {
	if !testroot.Enter(t) {
		return
	}
	if err := os.MkdirAll("/run/systemd/system", 0o755); err != nil {
		t.Fatal(err)
	}
	calls := testroot.Tools(t, map[string]string{"systemctl": workingSystemctl, "ufw": fakeUfw, "zerotier-cli": fakeZeroTier, "tailscale": fakeTailscale})
	oldDir := server.LegacySystemDataDir()
	os.MkdirAll(oldDir, 0o700)
	for path, text := range map[string]string{
		filepath.Join(oldDir, "firewall.json"):   `{"method":"ufw","rules":["8089/tcp"]}`,
		filepath.Join(oldDir, "config.json"):     `{"name":"Old server"}`,
		"/usr/local/bin/golangtak":               "old program",
		"/etc/systemd/system/golangtak.service":  "[Service]\nExecStart=/usr/bin/sleep 60\n",
		"/etc/systemd/system/golangtakserver.no": "",
	} {
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	os.Symlink("/usr/local/bin/golangtak", "/usr/bin/golangtak")
	runCommands(t, []commandCase{
		{"start", 1, "not installed as a service"}, {"stop", 1, "not installed"}, {"restart", 1, "not installed"},
		{"install --address tak.example.org --no-start --no-firewall", 0, "Installed. Start it with"},
	})
	for _, left := range []string{"/usr/local/bin/golangtak", "/usr/bin/golangtak", "/etc/systemd/system/golangtak.service", oldDir} {
		if _, err := os.Lstat(left); err == nil {
			t.Errorf("%s of the old installation was kept", left)
		}
	}
	runCommands(t, []commandCase{
		{"config get name", 0, "Old server"},
		{"install --name Field --admin-password new-password --no-anonymous --zerotier 0123456789ABCDEF --tailscale key-1 --tailscale-hostname box", 0, "is installed and running"},
		{"status", 0, "running"},
		{"config get extraNames", 0, "10.9.8.7"}, {"config get extraNames", 0, "100.64.0.7"}, {"config get extraNames", 0, "box.net.ts"},
		{"selftest", 0, "All checks passed."},
		{"install --zerotier wrong", 0, "is not a ZeroTier network ID"},
		{"stop", 0, "is stopped"}, {"status", 0, "not running"}, {"start", 0, "is running"}, {"restart", 0, "restarted"},
	})
	ran := strings.Join(calls(), "\n")
	for _, want := range []string{"ufw allow 8089/tcp", "zerotier-cli join 0123456789abcdef", "tailscale up --timeout=1m30s --authkey=key-1 --hostname=box"} {
		if !strings.Contains(ran, want) {
			t.Errorf("%s was not run", want)
		}
	}
	if link, _ := os.Readlink("/usr/bin/golangtakserver"); link != programPath {
		t.Errorf("the command points to %q", link)
	}
	runCommands(t, []commandCase{
		{"uninstall", 0, "Keeping data"}, {"status", 0, "not installed"},
		{"install --no-start", 0, "Opened ports in ufw"}, {"uninstall --purge", 0, "Deleting all data"},
	})
	for _, left := range []string{programPath, "/usr/bin/golangtakserver", server.SystemDataDir()} {
		if _, err := os.Lstat(left); err == nil {
			t.Errorf("%s was kept", left)
		}
	}
	if !strings.Contains(strings.Join(calls(), "\n"), "ufw delete allow 8089/tcp") {
		t.Error("the firewall rules were kept")
	}
}

func TestVirtualNetworks(t *testing.T) {
	if !testroot.Enter(t) {
		return
	}
	calls := testroot.Tools(t, map[string]string{"bash": `exec bash "$@"`, "sh": `exec sh "$@"`})
	os.Remove("/usr/bin/tailscale")
	os.Remove("/usr/bin/zerotier-cli")
	tools := os.Getenv("PATH")
	install := func(name, script string) string {
		return "cat >'" + filepath.Join(tools, name) + "' <<'END'\n#!/bin/sh\nPATH=/usr/bin:/bin\necho \"" + name + " $*\" >>\"$TOOL_LOG\"\n" + script + "\nEND\nchmod +x '" + filepath.Join(tools, name) + "'\n"
	}
	refuse := true
	serveDownloads(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case refuse:
			http.Error(w, "later", http.StatusServiceUnavailable)
		case r.Host == "install.zerotier.com":
			io.WriteString(w, install("zerotier-cli", fakeZeroTier))
		case r.Host == "tailscale.com":
			io.WriteString(w, install("tailscale", fakeTailscale))
		default:
			http.ServeFile(w, r, os.Getenv("PLUGIN_FILE"))
		}
	}), "install.zerotier.com", "tailscale.com", "plugins.example.org")
	prepared(t)
	runCommands(t, []commandCase{
		{"zerotier", 0, "not installed"}, {"tailscale", 0, "not installed"}, {"zerotier join", 2, "usage:"}, {"zerotier leave", 2, "usage:"},
		{"zerotier dance", 2, "usage:"}, {"tailscale dance", 2, "usage:"}, {"zerotier leave 0123456789abcdef", 1, "not installed"}, {"tailscale down", 1, "not installed"},
		{"zerotier join 0123456789abcdef", 1, "HTTP 503"}, {"tailscale up", 1, "HTTP 503"}, {"plugin install https://plugins.example.org/p.zip", 1, "HTTP 503"},
	})
	refuse = false
	t.Setenv("PLUGIN_FILE", zipOf(t, map[string]string{"plugin.json": strings.Replace(pluginManifest, "run.sh", "/usr/bin/true", 1)}))
	runCommands(t, []commandCase{
		{"plugin install https://plugins.example.org/p.zip --name tool --disabled", 0, "Installed tool 1.2"},
		{"zerotier join 0123456789abcdef", 0, "can connect to 10.9.8.7"}, {"zerotier status", 0, "field"}, {"zerotier leave 0123456789abcdef", 0, "Left"},
		{"tailscale up", 0, "can connect to 100.64.0.7, box.net.ts"}, {"tailscale status", 0, "Tailnet   example.org"}, {"tailscale down", 0, "Disconnected"},
	})
	if ran := strings.Join(calls(), "\n"); !strings.Contains(ran, "tailscale up --timeout=2m0s\n") {
		t.Errorf("signing in with a link: %s", ran)
	}
	log := os.Getenv("TOOL_LOG")
	os.WriteFile(log+".networks", []byte(`[]`), 0o600)
	os.WriteFile(log+".tail", []byte(`no JSON`), 0o600)
	runCommands(t, []commandCase{{"zerotier", 0, "Not a member"}, {"tailscale", 1, "unexpected tailscale output"}})
	os.WriteFile(log+".networks", []byte(`no JSON`), 0o600)
	runCommands(t, []commandCase{{"zerotier", 1, "unexpected zerotier-cli output"}})
	os.WriteFile(log+".networks", []byte(`[{"nwid":"ffffffffffffffff"},{"nwid":"0123456789abcdef","status":"ACCESS_DENIED"}]`), 0o600)
	os.WriteFile(log+".tail", []byte(`{"BackendState":"NeedsLogin"}`), 0o600)
	text := output(t, func() {
		if ips, err := zerotierJoin("", "0123456789abcdef", 0); ips != nil || err != nil {
			t.Errorf("waiting for approval: %v %v", ips, err)
		}
		if _, err := tailscaleUp("", "key-2", "", 0); err == nil || !strings.Contains(err.Error(), "NeedsLogin") {
			t.Errorf("a refused key: %v", err)
		}
	})
	if !strings.Contains(text, "Authorize node abcdef0123") {
		t.Errorf("the node to approve is not named in %s", text)
	}
	if err := fmt.Sprint(tsShown([]string{"up", "--authkey=secret"})); strings.Contains(err, "secret") {
		t.Error("an error shows the auth key")
	}
}

func TestUpdateCommand(t *testing.T) {
	if !testroot.Enter(t) {
		return
	}
	releases := ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, releases) }))
	defer srv.Close()
	t.Setenv("GOLANGTAKSERVER_UPDATE_API", srv.URL)
	previous := version
	version = "1.0.0"
	defer func() { version = previous }()
	prepared(t)
	runCommands(t, []commandCase{{"update", 1, "release list"}})
	releases = `[{"tag_name":"golangtakserver-v1.0.0","html_url":"https://example.org/1.0.0"}]`
	runCommands(t, []commandCase{{"update", 0, "Already up to date."}, {"update --check --force", 0, "Newest release:    1.0.0"}, {"update --force", 1, "no build for this system"}})
	releases = `[{"tag_name":"golangtakserver-v1.1.0","assets":[{"name":"` + update.AssetName() + `","browser_download_url":"` + srv.URL + `"},{"name":"SHA256SUMS","browser_download_url":"` + srv.URL + `"}]}]`
	runCommands(t, []commandCase{{"update --check", 0, "An update is available"}, {"update", 1, "not signed"}})
	os.MkdirAll("/run/systemd/system", 0o755)
	testroot.Tools(t, map[string]string{"systemctl": workingSystemctl})
	os.WriteFile("/etc/systemd/system/golangtakserver.service", []byte("[Service]\n"), 0o600)
	runCommands(t, []commandCase{{"update", 1, "not signed"}})
}

func TestUnsafePluginsAreRefused(t *testing.T) {
	for name, want := range map[string]string{"../evil": "unsafe path", "/evil": "unsafe path"} {
		if err := extractPlugin(zipOf(t, map[string]string{name: "x"}), t.TempDir()); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if err := extractPlugin(zipOf(t, map[string]string{"passwd": "a link"}), t.TempDir()); err == nil || !strings.Contains(err.Error(), "not allowed") {
		t.Errorf("a link: %v", err)
	}
}
