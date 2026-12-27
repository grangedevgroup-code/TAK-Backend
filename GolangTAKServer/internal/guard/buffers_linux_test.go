package guard

import (
	"errors"
	"log/slog"
	"net"
	"os"
	"testing"
	"time"
)

func TestTheSystemKeepsLittleForAClientThatDoesNotRead(t *testing.T) {
	const (
		written  = 8 << 20
		mostKept = 1 << 20
	)
	for _, name := range []string{"files", "messages"} {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		all := New(slog.New(slog.DiscardHandler))
		limited := all.Listener(ln.(*net.TCPListener))
		if name == "messages" {
			limited = all.StreamListener(ln.(*net.TCPListener))
		}
		client, err := net.Dial("tcp", ln.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		accepted, err := limited.Accept()
		if err != nil {
			t.Fatal(err)
		}
		accepted.SetWriteDeadline(time.Now().Add(time.Second))
		kept, err := accepted.Write(make([]byte, written))
		if !errors.Is(err, os.ErrDeadlineExceeded) || kept > mostKept {
			t.Errorf("%s: the system took %d bytes for a client that reads nothing: %v", name, kept, err)
		}
		accepted.Close()
		client.Close()
		limited.Close()
	}
}
