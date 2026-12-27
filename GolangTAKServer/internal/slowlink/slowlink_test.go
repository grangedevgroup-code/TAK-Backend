package slowlink

import (
	"bytes"
	"errors"
	"io"
	"net"
	"os"
	"testing"
	"time"
)

// connect returns the server's and the client's end of a connection that has small buffers.
func connect(t *testing.T) (server, client net.Conn) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	client, err = net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	server, err = ln.Accept()
	if err != nil {
		t.Fatal(err)
	}
	const small = 64 << 10
	for _, err := range []error{server.(*net.TCPConn).SetWriteBuffer(small), client.(*net.TCPConn).SetReadBuffer(small)} {
		if err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		server.Close()
		client.Close()
	})
	return server, client
}

func TestASlowClientGetsALargeMessage(t *testing.T) {
	const silence = 500 * time.Millisecond
	server, client := connect(t)
	message := bytes.Repeat([]byte("0123456789"), 300_000)
	got := make(chan []byte)
	go func() {
		var all []byte
		part := make([]byte, 40<<10)
		for len(all) < len(message) {
			n, err := client.Read(part)
			if err != nil {
				break
			}
			all = append(all, part[:n]...)
			time.Sleep(silence / 25)
		}
		got <- all
	}()
	began := time.Now()
	if n, err := (Writer{server, silence}).Write(message); n != len(message) || err != nil {
		t.Fatalf("wrote %d of %d bytes: %v", n, len(message), err)
	}
	if took := time.Since(began); took < silence {
		t.Fatalf("the client was not slow enough for this test: %v", took)
	}
	if !bytes.Equal(<-got, message) {
		t.Error("the client got something else")
	}
}

func TestAClientThatStopsReadingIsGivenUp(t *testing.T) {
	server, _ := connect(t)
	n, err := Writer{server, 100 * time.Millisecond}.Write(make([]byte, 8<<20))
	if !errors.Is(err, os.ErrDeadlineExceeded) || n == 0 || n == 8<<20 {
		t.Errorf("wrote %d bytes to a client that reads nothing: %v", n, err)
	}
}

func TestAnEmptyMessageIsWritten(t *testing.T) {
	server, client := connect(t)
	if n, err := (Writer{server, time.Second}).Write(nil); n != 0 || err != nil {
		t.Errorf("wrote %d bytes: %v", n, err)
	}
	server.Close()
	if rest, err := io.ReadAll(client); len(rest) != 0 || err != nil {
		t.Errorf("the client got %d bytes: %v", len(rest), err)
	}
}
