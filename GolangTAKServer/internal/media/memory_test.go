package media

import (
	"encoding/binary"
	"testing"

	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/memory"
)

const megabyte = 1 << 20

// haveMemory pretends that the server may use only this much memory until the end of a test.
func haveMemory(t *testing.T, bytes int64) {
	t.Helper()
	before := memory.Total()
	memory.Divide(bytes)
	t.Cleanup(func() { memory.Divide(before) })
}

func TestVideoThatTakesTooMuchMemoryStartsAgainAtAKeyFrame(t *testing.T) {
	haveMemory(t, 100*megabyte)
	before := memory.LiveVideo.Used()
	l := &Live{}
	picture := func(isKey bool) { l.keep(memory.NewPacket(make([]byte, megabyte)), isKey, 1) }
	picture(false)
	if l.kept != 0 {
		t.Error("video before the first key frame was kept")
	}
	picture(true)
	if len(l.gop) != 1 || len(l.cur) != megabyte {
		t.Fatalf("%d parts and %d bytes are kept of a key frame", len(l.gop), len(l.cur))
	}
	for range 20 {
		picture(false)
		if used := memory.LiveVideo.Used() - before; used != l.kept || used > 7*megabyte/2 {
			t.Fatalf("%d bytes are used and %d are counted for the stream", used, l.kept)
		}
	}
	if len(l.gop) != 0 || len(l.cur) != 0 || l.kept != 0 {
		t.Errorf("%d parts and %d bytes are left of video that no longer fits", len(l.gop), len(l.cur))
	}
	picture(true)
	if len(l.gop) != 1 || len(l.cur) != megabyte {
		t.Error("the next key frame did not start the video again")
	}
	l.dropGop()
	l.giveBack(int64(len(l.cur)))
	if memory.LiveVideo.Used() != before {
		t.Errorf("%d bytes are still counted at the end", memory.LiveVideo.Used()-before)
	}
}

func TestAPublisherCannotStartMessagesWithoutEnd(t *testing.T) {
	haveMemory(t, 10*megabyte)
	_, _, addr := startRTMP(t, nil)
	p := dialRTMP(t, addr)
	const messageBytes = 60000
	p.send(rtmpSetChunkSize, 0, binary.BigEndian.AppendUint32(nil, messageBytes-1))
	for stream := byte(5); stream < 60; stream++ {
		part := append([]byte{stream, 0, 0, 0, messageBytes >> 16, messageBytes >> 8 & 0xff, messageBytes & 0xff, rtmpCommandAMF0, 1, 0, 0, 0}, make([]byte, messageBytes-1)...)
		if _, err := p.conn.Write(part); err != nil {
			break
		}
	}
	if !p.ended() {
		t.Error("a client without a sign-in has 55 unfinished messages open")
	}
}
