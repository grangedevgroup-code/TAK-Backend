package media

import (
	"bytes"
	"context"
	"strings"
	"sync"
	"testing"
	"time"
)

// accounts signs in everybody who gives a name, until that name is refused.
type accounts struct {
	mu      sync.Mutex
	refused map[string]bool
}

func (a *accounts) refuse(name string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.refused[name] = true
}

func (a *accounts) holds(name string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return !a.refused[name]
}

func (a *accounts) signIn(user, pass string, publish bool, path, remote string) (Access, error) {
	if user == "" {
		return Access{}, ErrUnauthorized
	}
	return Access{User: user, Holds: func() bool { return a.holds(user) }}, nil
}

// watchUntilItEnds plays a stream and returns a channel that closes when the server ends it.
func watchUntilItEnds(t *testing.T, address string) <-chan struct{} {
	t.Helper()
	c, err := Dial(context.Background(), address, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	desc, err := c.Describe()
	if err != nil {
		t.Fatal(err)
	}
	if err := c.SetupPlay(desc); err != nil {
		t.Fatal(err)
	}
	playing, ended := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(ended)
		var once sync.Once
		c.ReadPackets(10*time.Second, func(Packet) { once.Do(func() { close(playing) }) })
	}()
	select {
	case <-playing:
	case <-time.After(5 * time.Second):
		t.Fatalf("%s did not play", address)
	}
	return ended
}

func isOver(ended <-chan struct{}, wait time.Duration) bool {
	select {
	case <-ended:
		return true
	case <-time.After(wait):
		return false
	}
}

func TestVideoEndsForThoseWhoLoseAccess(t *testing.T) {
	people := &accounts{refused: map[string]bool{}}
	srv, reg, addr := startServer(t, people.signIn, 0)
	publish(t, "rtsp://pilot:x@"+addr+"/uas", 0, 5*time.Millisecond)
	stream := waitStream(t, reg, "uas")
	ann, bob := watchUntilItEnds(t, "rtsp://ann:x@"+addr+"/uas"), watchUntilItEnds(t, "rtsp://bob:x@"+addr+"/uas")

	srv.EndRefused()
	people.refuse("ann")
	srv.EndRefused()
	if !isOver(ann, 5*time.Second) {
		t.Error("ann went on watching")
	}
	if isOver(bob, 300*time.Millisecond) {
		t.Error("bob lost the video too")
	}
	people.refuse("pilot")
	srv.EndRefused()
	if !isOver(stream.Done(), 5*time.Second) {
		t.Error("the pilot went on sending")
	}
}

func TestNobodyStartsWithASignInThatJustEnded(t *testing.T) {
	people := &accounts{refused: map[string]bool{}}
	_, reg, addr := startServer(t, people.signIn, 0)
	publish(t, "rtsp://pilot:x@"+addr+"/uas", 0, 5*time.Millisecond)
	waitStream(t, reg, "uas")
	people.refuse("ann")
	c, err := Dial(context.Background(), "rtsp://ann:x@"+addr+"/uas", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	desc, err := c.Describe()
	if err != nil {
		t.Fatal(err)
	}
	if err := c.SetupPlay(desc); err == nil || !strings.Contains(err.Error(), "403") {
		t.Errorf("starting to watch answered %v", err)
	}
}

func TestACameraThatLosesAccessStopsSending(t *testing.T) {
	people := &accounts{refused: map[string]bool{}}
	srv, reg, addr := startRTMP(t, func(s *RTMPServer) { s.Auth = people.signIn })
	pilot := dialRTMP(t, addr)
	pilot.command(1, 1)
	if code := pilot.publish("live", "drone?user=pilot&pass=x"); code != "NetStream.Publish.Start" {
		t.Fatalf("publish answered %s", code)
	}
	pilot.send(rtmpAudio, 0, []byte{0xaf, 0, 0x11, 0x90})
	pilot.send(rtmpVideo, 0, avcSetup())
	pilot.send(rtmpVideo, 40, avcFrame(append([]byte{nalIDR | 0x60}, bytes.Repeat([]byte{7}, 400)...), true))
	stream := waitStream(t, reg, "live/drone")
	srv.EndRefused()
	if isOver(stream.Done(), 200*time.Millisecond) {
		t.Fatal("the camera was cut off before it lost access")
	}
	people.refuse("pilot")
	srv.EndRefused()
	if !isOver(stream.Done(), 5*time.Second) {
		t.Error("the camera went on sending")
	}
}
