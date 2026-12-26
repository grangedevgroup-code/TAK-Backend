package main

import (
	"net"
	"net/http"
	"testing"

	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/server"
)

func TestACommandSurvivesTheServerGoingDown(t *testing.T) {
	dir := t.TempDir()
	if err := server.SaveConfig(dir, server.DefaultConfig()); err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ln.Close()
	c := &client{dataDir: dir, base: "http://" + ln.Addr().String(), hc: &http.Client{}}
	defer c.close()
	if st, body, _, err := c.do(http.MethodGet, "/api/me", nil); err != nil || st != http.StatusOK {
		t.Errorf("the command gave %d %s %v", st, body, err)
	}
	if c.online() {
		t.Error("the command still counts the server as running")
	}
}
