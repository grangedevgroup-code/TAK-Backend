package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/server"
	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/update"
)

const (
	updatePassword = "Update-password-1"
	updatePatience = 40 * time.Second
	updatePause    = 200 * time.Millisecond
)

func unusedPort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return ln.Addr().(*net.TCPAddr).Port
}

func buildVersion(t *testing.T, version, key, path string) {
	t.Helper()
	const updatePackage = "github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/update"
	flags := fmt.Sprintf("-X main.version=%s -X %s.releaseKey=%s", version, updatePackage, key)
	args := []string{"build", "-ldflags", flags, "-o", path}
	if os.Getenv("PROGRAM_COVERAGE") != "" {
		args = append(args, "-cover", "-coverpkg=../../...")
	}
	if out, err := exec.Command("go", append(args, ".")...).CombinedOutput(); err != nil {
		t.Fatalf("building %s: %v\n%s", version, err, out)
	}
}

// runningProgram is a real server process that this test started.
type runningProgram struct {
	base string
	done chan error
	log  *os.File
}

func launch(t *testing.T, program, dir string, httpPort int) *runningProgram {
	t.Helper()
	log, err := os.Create(filepath.Join(t.TempDir(), "output"))
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(program, "run", "--data", dir, "--admin-password", updatePassword)
	cmd.Env = append(os.Environ(), "GOCOVERDIR="+os.Getenv("PROGRAM_COVERAGE"))
	cmd.Stdout, cmd.Stderr = log, log
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	p := &runningProgram{base: fmt.Sprintf("http://127.0.0.1:%d", httpPort), done: make(chan error, 1), log: log}
	ended := make(chan struct{})
	go func() {
		p.done <- cmd.Wait()
		close(ended)
	}()
	t.Cleanup(func() {
		if cmd.Process.Signal(os.Interrupt) != nil {
			cmd.Process.Kill()
		}
		select {
		case <-ended:
		case <-time.After(updatePatience / 4):
			cmd.Process.Kill()
			<-ended
		}
		log.Close()
	})
	return p
}

func (p *runningProgram) output() string {
	text, _ := os.ReadFile(p.log.Name())
	return string(text)
}

func (p *runningProgram) signIn(t *testing.T) string {
	t.Helper()
	form := url.Values{"grant_type": {"password"}, "username": {"admin"}, "password": {updatePassword}}
	for deadline := time.Now().Add(updatePatience); time.Now().Before(deadline); time.Sleep(updatePause) {
		resp, err := http.PostForm(p.base+"/oauth/token", form)
		if err != nil {
			continue
		}
		var answer struct {
			Token string `json:"access_token"`
		}
		err = json.NewDecoder(resp.Body).Decode(&answer)
		resp.Body.Close()
		if err == nil && answer.Token != "" {
			return answer.Token
		}
	}
	t.Fatalf("could not sign in\n%s", p.output())
	return ""
}

func (p *runningProgram) call(t *testing.T, token, method, path string) (int, string) {
	t.Helper()
	req, err := http.NewRequest(method, p.base+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, string(body)
}

func TestTheDashboardInstallsASignedUpdate(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil || update.InContainer() || testing.Short() {
		t.Skip("this test builds the program and cannot run in a container")
	}
	public, private, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKIXPublicKey(public)
	if err != nil {
		t.Fatal(err)
	}
	key, folder := base64.StdEncoding.EncodeToString(der), t.TempDir()
	program, next := filepath.Join(folder, "installed.exe"), filepath.Join(folder, "next.exe")
	buildVersion(t, "9.0.0", key, program)
	buildVersion(t, "9.0.1", key, next)
	binary, err := os.ReadFile(next)
	if err != nil {
		t.Fatal(err)
	}
	sums := fmt.Sprintf("%x  %s\n", sha256.Sum256(binary), update.AssetName())
	good := base64.StdEncoding.EncodeToString(ed25519.Sign(private, []byte("golangtakserver 9.0.1\n"+sums)))
	signature := make(chan string, 2)
	signature <- base64.StdEncoding.EncodeToString(ed25519.Sign(private, []byte("golangtakserver 9.0.2\n"+sums)))
	signature <- good
	var releases *httptest.Server
	releases = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/list":
			assets := []map[string]string{}
			for _, name := range []string{update.AssetName(), "SHA256SUMS", "SHA256SUMS.sig"} {
				assets = append(assets, map[string]string{"name": name, "browser_download_url": releases.URL + "/" + name})
			}
			json.NewEncoder(w).Encode([]any{map[string]any{"tag_name": "golangtakserver-v9.0.1", "published_at": time.Now(), "assets": assets}})
		case "/SHA256SUMS":
			io.WriteString(w, sums)
		case "/SHA256SUMS.sig":
			io.WriteString(w, <-signature)
		default:
			w.Write(binary)
		}
	}))
	defer releases.Close()
	t.Setenv("GOLANGTAKSERVER_UPDATE_API", releases.URL+"/list")

	data := t.TempDir()
	cfg := server.DefaultConfig()
	cfg.Address, cfg.Bind = "127.0.0.1", "127.0.0.1"
	cfg.Ports = server.Ports{TCP: unusedPort(t), TLS: unusedPort(t), HTTP: unusedPort(t), HTTPS: unusedPort(t), Enroll: unusedPort(t)}
	cfg.Mesh.Enabled, cfg.Video.Enabled, cfg.Voice.Enabled, cfg.Calls.TURNPort = false, false, false, -1
	if err := server.SaveConfig(data, cfg); err != nil {
		t.Fatal(err)
	}
	old := launch(t, program, data, cfg.Ports.HTTP)
	token := old.signIn(t)
	if status, body := old.call(t, token, "POST", "/api/update/check"); status != 200 || !strings.Contains(body, `"available":true`) {
		t.Fatalf("checking for updates: %d %s", status, body)
	}
	if status, body := old.call(t, token, "POST", "/api/update/install"); status != 409 || !strings.Contains(body, "signature") {
		t.Fatalf("a signature made for another version: %d %s", status, body)
	}
	if now, err := os.ReadFile(program); err != nil || bytes.Equal(now, binary) {
		t.Fatalf("the refused update was installed, %v", err)
	}
	if status, body := old.call(t, token, "POST", "/api/update/install"); status != 200 {
		t.Fatalf("installing the update: %d %s\n%s", status, body, old.output())
	}
	select {
	case err := <-old.done:
		if err == nil {
			t.Error("the old version ended without asking for a restart")
		}
	case <-time.After(updatePatience):
		t.Fatalf("the old version kept running\n%s", old.output())
	}
	if now, err := os.ReadFile(program); err != nil || !bytes.Equal(now, binary) {
		t.Fatalf("the new version is not in place, %v", err)
	}
	updated := launch(t, program, data, cfg.Ports.HTTP)
	token = updated.signIn(t)
	if status, body := updated.call(t, token, "POST", "/api/update/check"); status != 200 || !strings.Contains(body, `"current":"9.0.1"`) || !strings.Contains(body, `"available":false`) {
		t.Errorf("after the update on %s: %d %s", runtime.GOOS, status, body)
	}
	if status, body := updated.call(t, token, "POST", "/api/update/install"); status != 409 || !strings.Contains(body, "already up to date") {
		t.Errorf("installing it again: %d %s", status, body)
	}
}
