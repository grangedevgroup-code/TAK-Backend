package server

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/guard"
	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/memory"
)

// everyServicePort turns on each service with a port of its own.
func everyServicePort(t *testing.T, c *Config) {
	c.Video = VideoServerConfig{Enabled: true, RTSPPort: freePort(t), RTSPSPort: freePort(t), RTMPPort: freePort(t)}
	c.Voice.Enabled, c.Voice.Port = true, freePort(t)
	c.Federation.Enabled, c.Federation.HTTPSPort, c.Ports.Federation = true, freePort(t), freePort(t)
	c.Federation.Token, c.Ports.FederationV2 = FedTokenConfig{Enabled: true, Port: freePort(t)}, freePort(t)
	c.Meshtastic = MeshtasticConfig{Enabled: true, BrokerPort: freePort(t), Root: "msh/US", Channels: []MeshtasticChannel{{Name: "LongFast", Key: "AQ=="}}}
}

// openPorts finds every port of this test run that somebody listens on, also those that the server would forget to list.
func openPorts(t *testing.T) (addresses []string) {
	t.Helper()
	first := portBlock.Addr().(*net.TCPAddr).Port + 1
	for port := first; port < first+portsPerRun-1; port++ {
		address := "127.0.0.1:" + strconv.Itoa(port)
		if ln, err := net.Listen("tcp", address); err == nil {
			ln.Close()
		} else {
			addresses = append(addresses, address)
		}
	}
	const servicePorts = 16
	if len(addresses) < servicePorts {
		t.Fatalf("only %d ports are open: %v", len(addresses), addresses)
	}
	return addresses
}

func TestStoppingDoesNotWaitForStrangers(t *testing.T) {
	const (
		arrival     = 300 * time.Millisecond
		longestStop = 4 * time.Second
	)
	s := newTestServer(t, func(c *Config) { everyServicePort(t, c) })
	cfg := s.Config()
	voice := "127.0.0.1:" + strconv.Itoa(cfg.Voice.Port)
	signedOut, err := tls.Dial("tcp", voice, &tls.Config{RootCAs: s.pki.ClientPool(), ServerName: "127.0.0.1"})
	if err != nil {
		t.Fatal(err)
	}
	defer signedOut.Close()
	for port, start := range map[int]string{
		cfg.Video.RTSPPort:        "ANNOUNCE rtsp://a/b RTSP/1.0\r\nCSeq: 1\r\nContent-Length: 500\r\n\r\nx",
		cfg.Video.RTMPPort:        "\x03",
		cfg.Voice.Port:            "\x16",
		cfg.Meshtastic.BrokerPort: "\x10",
		cfg.Ports.HTTP:            "POST /oauth/token HTTP/1.1\r\nHost: a\r\nContent-Length: 500\r\n\r\nx",
		cfg.Ports.API:             "GET / HTTP/1.1\r\nHost: a",
		cfg.Ports.HTTPS:           "\x16",
		cfg.Ports.Enroll:          "\x16",
		cfg.Ports.WebSocket:       "\x16",
		cfg.Federation.HTTPSPort:  "\x16",
	} {
		c, err := net.Dial("tcp", "127.0.0.1:"+strconv.Itoa(port))
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		if _, err := c.Write([]byte(start)); err != nil {
			t.Fatal(err)
		}
	}
	time.Sleep(arrival)
	began := time.Now()
	s.Stop()
	if took := time.Since(began); took > longestStop {
		t.Errorf("the server took %.1f s to stop because of clients that did not finish their sign-in", took.Seconds())
	}
}

func TestEveryPortLimitsItsConnections(t *testing.T) {
	const (
		roomForOneStranger = 600 << 10
		answerWait         = 2 * time.Second
	)
	dir := t.TempDir()
	newTestServerIn(t, dir, func(c *Config) { everyServicePort(t, c) }).Stop()
	s, err := New(dir, Options{Version: "test"})
	if err != nil {
		t.Fatal(err)
	}
	before := memory.Total()
	memory.Divide(roomForOneStranger)
	s.connections = guard.New(s.log)
	memory.Divide(before)
	if err := s.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	defer s.Stop()
	addresses := openPorts(t)
	talking, err := net.Dial("tcp", "127.0.0.1:"+strconv.Itoa(s.Config().Ports.TCP))
	if err != nil {
		t.Fatal(err)
	}
	defer talking.Close()
	talking.Write([]byte("<event version='2.0' uid='"))
	for _, address := range addresses {
		talking.Write([]byte("x"))
		c, err := net.Dial("tcp", address)
		if err != nil {
			t.Fatal(err)
		}
		c.SetReadDeadline(time.Now().Add(answerWait))
		if _, err := c.Read(make([]byte, 1)); err == nil || errors.Is(err, os.ErrDeadlineExceeded) {
			t.Errorf("%s took a connection although the server was full", address)
		}
		c.Close()
	}
}
