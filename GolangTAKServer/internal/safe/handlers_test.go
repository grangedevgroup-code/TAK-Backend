package safe

import (
	"errors"
	"net"
	"os"
	"testing"
	"time"
)

const handlerWait = 5 * time.Second

func isDone(done <-chan struct{}) bool {
	select {
	case <-done:
		return true
	case <-time.After(handlerWait):
		return false
	}
}

func isClosed(client net.Conn) bool {
	client.SetReadDeadline(time.Now().Add(handlerWait))
	_, err := client.Read(make([]byte, 1))
	return err != nil && !errors.Is(err, os.ErrDeadlineExceeded)
}

func TestStopEndsEveryHandlerAndWaitsForIt(t *testing.T) {
	var h Handlers
	ended := make(chan struct{}, 2)
	for range 2 {
		client, conn := net.Pipe()
		defer client.Close()
		h.Go(nil, "test connection", conn, func() {
			conn.Read(make([]byte, 1))
			ended <- struct{}{}
		})
	}
	if h.Count() != 2 {
		t.Errorf("%d connections are counted, want 2", h.Count())
	}
	stopped := make(chan struct{})
	go func() {
		h.Stop()
		close(stopped)
	}()
	if !isDone(stopped) {
		t.Fatal("Stop waits for handlers whose connections it did not close")
	}
	if len(ended) != 2 || h.Count() != 0 {
		t.Errorf("%d of 2 handlers had ended and %d connections were counted when Stop returned", len(ended), h.Count())
	}
}

func TestAConnectionThatArrivesDuringTheStopIsClosed(t *testing.T) {
	var h Handlers
	h.Stop()
	client, conn := net.Pipe()
	h.Go(nil, "test connection", conn, func() { t.Error("the connection was served after the stop") })
	if !isClosed(client) {
		t.Error("the connection is still open")
	}
}

func TestAHandlerThatPanicsClosesItsConnection(t *testing.T) {
	var h Handlers
	client, conn := net.Pipe()
	h.Go(nil, "test connection", conn, func() { panic("boom") })
	if !isClosed(client) {
		t.Error("the connection is still open")
	}
	h.Stop()
}
