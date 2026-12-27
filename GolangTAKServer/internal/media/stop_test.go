package media

import (
	"errors"
	"net"
	"os"
	"testing"
	"time"
)

const longestStop = 3 * time.Second

// lateListener hands out one more connection while it is closed, as a system does with a client that was already waiting.
type lateListener struct {
	accepted chan net.Conn
	late     net.Conn
}

func (l *lateListener) Accept() (net.Conn, error) {
	if c, isOpen := <-l.accepted; isOpen {
		return c, nil
	}
	return nil, net.ErrClosed
}

func (l *lateListener) Addr() net.Addr { return &net.TCPAddr{} }

func (l *lateListener) Close() error {
	const timeToServeIt = 100 * time.Millisecond
	l.accepted <- l.late
	close(l.accepted)
	time.Sleep(timeToServeIt)
	return nil
}

func TestAClientThatArrivesDuringTheStopIsClosed(t *testing.T) {
	type service interface {
		Serve(net.Listener) error
		Close()
	}
	for name, s := range map[string]service{"RTSP": NewServer(NewRegistry(), nil), "RTMP": NewRTMPServer(NewRegistry())} {
		client, conn := net.Pipe()
		defer client.Close()
		ln := &lateListener{accepted: make(chan net.Conn), late: conn}
		go s.Serve(ln)
		time.Sleep(retryPause)
		stopped := make(chan struct{})
		go func() {
			s.Close()
			close(stopped)
		}()
		select {
		case <-stopped:
		case <-time.After(longestStop):
			t.Errorf("%s: the stop waits for a client that arrived meanwhile", name)
			continue
		}
		client.SetReadDeadline(time.Now().Add(longestStop))
		if _, err := client.Read(make([]byte, 1)); err == nil || errors.Is(err, os.ErrDeadlineExceeded) {
			t.Errorf("%s: the client that arrived meanwhile is still connected", name)
		}
	}
}
