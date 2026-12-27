package media

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/memory"
)

const (
	liveTimescale = 90000
	hlsTarget     = 2 * liveTimescale
	hlsKeep       = 7
	gopLimit      = 600
	liveIdle      = time.Minute
	liveQueue     = 4096
	viewerSpare   = 256
)

var ErrNoVideo = errors.New("the stream has no H.264 video")

type hlsSegment struct {
	n    int
	data []byte
	dur  float64
}

// LiveViewer gets every part of the video from a key frame on, which Next takes out.
type LiveViewer struct {
	*memory.Queue[*memory.Packet]
	Done    chan struct{}
	once    sync.Once
	waitKey bool
}

func newLiveViewer() *LiveViewer {
	return &LiveViewer{Queue: memory.NewQueue[*memory.Packet](memory.Waiting, gopLimit+viewerSpare), Done: make(chan struct{})}
}

func (v *LiveViewer) close() {
	v.once.Do(func() {
		close(v.Done)
		v.Close()
	})
}

type Live struct {
	st    *Stream
	track int
	sub   *Subscriber
	dep   *H264Depacketizer

	mu      sync.Mutex
	ready   chan struct{}
	readyOK bool
	init    []byte
	info    SPSInfo
	sps     []byte
	pps     []byte
	codec   string
	viewers map[*LiveViewer]struct{}
	seq     uint32
	base    uint64
	pending *AccessUnit
	started bool
	// gop is the video since the last key frame, which a new viewer starts with.
	gop []*memory.Packet
	// kept is how many bytes gop, segs and cur take.
	kept     int64
	segs     []hlsSegment
	cur      []byte
	curDur   uint64
	nextSeg  int
	lastUsed time.Time
	stopped  bool
}

func h264Track(d *Description) int {
	for i, t := range d.Tracks {
		if t.Media == "video" && t.Codec == "H264" {
			return i
		}
	}
	return -1
}

func LiveFor(st *Stream) (*Live, error) {
	track := h264Track(st.Desc)
	if track < 0 {
		return nil, ErrNoVideo
	}
	for {
		v, loaded := st.LoadOrStoreMeta(
			"live",
			&Live{
				st:       st,
				track:    track,
				ready:    make(chan struct{}),
				viewers:  map[*LiveViewer]struct{}{},
				lastUsed: time.Now(),
			},
		)
		l := v.(*Live)
		if loaded {
			l.mu.Lock()
			stopped := l.stopped
			l.lastUsed = time.Now()
			l.mu.Unlock()
			if stopped {
				st.meta.CompareAndDelete("live", l)
				continue
			}
			return l, nil
		}
		if err := l.start(); err != nil {
			st.meta.CompareAndDelete("live", l)
			return nil, err
		}
		return l, nil
	}
}

func (l *Live) start() error {
	sub, err := l.st.Subscribe(liveQueue)
	if err != nil {
		return err
	}
	l.sub = sub
	t := l.st.Desc.Tracks[l.track]
	l.dep = &H264Depacketizer{OnAU: l.onAU}
	l.dep.SPS, l.dep.PPS = t.H264Params()
	go l.run()
	return nil
}

func (l *Live) run() {
	tick := time.NewTicker(5 * time.Second)
	defer tick.Stop()
	defer l.stop()
	for {
		select {
		case <-l.sub.Done:
			return
		case <-tick.C:
			l.mu.Lock()
			idle := len(l.viewers) == 0 && time.Since(l.lastUsed) > liveIdle
			l.mu.Unlock()
			if idle {
				return
			}
		case <-l.sub.Ready():
			p, ok := l.sub.Next()
			if !ok {
				continue
			}
			if p.RTCP || p.Track != l.track {
				continue
			}
			h, payload, err := ParseRTP(p.Data)
			if err != nil {
				continue
			}
			l.dep.Push(h, payload)
		}
	}
}

func (l *Live) stop() {
	l.st.Unsubscribe(l.sub)
	l.mu.Lock()
	l.stopped = true
	for v := range l.viewers {
		v.close()
	}
	l.viewers = map[*LiveViewer]struct{}{}
	l.giveBack(l.kept)
	l.gop, l.segs, l.cur = nil, nil, nil
	if !l.readyOK {
		l.readyOK = true
		close(l.ready)
	}
	l.mu.Unlock()
	l.st.meta.CompareAndDelete("live", l)
}

func (l *Live) onAU(au AccessUnit) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.init == nil {
		if !au.Key || l.dep.SPS == nil || l.dep.PPS == nil {
			return
		}
		info, err := ParseSPS(l.dep.SPS)
		if err != nil {
			return
		}
		l.init = InitSegment(l.dep.SPS, l.dep.PPS, info, liveTimescale)
		l.info, l.sps, l.pps = info, l.dep.SPS, l.dep.PPS
		l.codec = info.Codec()
		l.readyOK = true
		close(l.ready)
	}
	if !l.started {
		if !au.Key {
			return
		}
		l.started = true
	}
	if l.pending != nil {
		dur := au.Timestamp - l.pending.Timestamp
		if dur == 0 || dur > 5*liveTimescale {
			dur = 3000
		}
		l.emit(*l.pending, dur)
	}
	if au.Key && l.dep.SPS != nil && l.dep.PPS != nil && !hasType(au.NALUs, nalSPS) {
		au.NALUs = append([][]byte{l.dep.SPS, l.dep.PPS}, au.NALUs...)
	}
	l.pending = &au
}

func hasType(nalus [][]byte, t byte) bool {
	for _, n := range nalus {
		if n[0]&0x1f == t {
			return true
		}
	}
	return false
}

func (l *Live) emit(au AccessUnit, dur uint32) {
	frag := memory.NewPacket(Fragment(l.seq, l.base, []Sample{{Data: AVCCSample(au.NALUs), Duration: dur, Key: au.Key}}))
	l.seq++
	l.base += uint64(dur)
	if au.Key {
		l.dropGop()
		if l.curDur >= hlsTarget && len(l.cur) > 0 {
			l.segs = append(l.segs, hlsSegment{n: l.nextSeg, data: l.cur, dur: float64(l.curDur) / liveTimescale})
			l.nextSeg++
			for len(l.segs) > hlsKeep {
				l.giveBack(int64(len(l.segs[0].data)))
				l.segs = slices.Delete(l.segs, 0, 1)
			}
			l.cur, l.curDur = nil, 0
		}
	}
	l.keep(frag, au.Key, dur)
	for v := range l.viewers {
		if v.waitKey {
			if !au.Key {
				continue
			}
			v.waitKey = false
		}
		if !v.Offer(frag) {
			v.close()
			delete(l.viewers, v)
		}
	}
}

// keep adds a part to the video that new viewers and players start with, which begins again at the next key frame when it takes too much memory.
func (l *Live) keep(frag *memory.Packet, isKey bool, duration uint32) {
	size := int64(len(frag.Data))
	if len(l.cur) > 0 || isKey {
		if memory.LiveVideo.Take(l.kept, size) {
			l.kept += size
			l.cur = append(l.cur, frag.Data...)
			l.curDur += uint64(duration)
		} else {
			l.giveBack(int64(len(l.cur)))
			l.cur, l.curDur = nil, 0
		}
	}
	if len(l.gop) == gopLimit || (len(l.gop) == 0 && !isKey) {
		return
	}
	if memory.LiveVideo.Take(l.kept, size) {
		l.kept += size
		l.gop = append(l.gop, frag)
	} else {
		l.dropGop()
	}
}

func (l *Live) dropGop() {
	for _, frag := range l.gop {
		l.giveBack(int64(len(frag.Data)))
	}
	l.gop = nil
}

func (l *Live) giveBack(bytes int64) {
	memory.LiveVideo.Give(bytes)
	l.kept -= bytes
}

func (l *Live) Wait(timeout time.Duration) error {
	select {
	case <-l.ready:
	case <-time.After(timeout):
		return errors.New("no video arrived from the stream yet")
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.init == nil {
		return errors.New("the stream ended")
	}
	return nil
}

func (l *Live) Codec() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.codec
}

func (l *Live) Init() []byte {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.init
}

func (l *Live) Watch() *LiveViewer {
	l.mu.Lock()
	defer l.mu.Unlock()
	v := newLiveViewer()
	if l.stopped {
		v.close()
		return v
	}
	v.waitKey = len(l.gop) == 0
	for _, frag := range l.gop {
		if !v.Offer(frag) {
			// Without room for everything since the last key frame, the picture begins with the next one.
			v.close()
			v = newLiveViewer()
			v.waitKey = true
			break
		}
	}
	l.viewers[v] = struct{}{}
	l.lastUsed = time.Now()
	return v
}

func (l *Live) Unwatch(v *LiveViewer) {
	l.mu.Lock()
	delete(l.viewers, v)
	l.lastUsed = time.Now()
	l.mu.Unlock()
	v.close()
}

func (l *Live) touch() {
	l.mu.Lock()
	l.lastUsed = time.Now()
	l.mu.Unlock()
}

func (l *Live) Playlist() (string, bool) {
	l.touch()
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.segs) == 0 {
		return "", false
	}
	target := 1.0
	for _, s := range l.segs {
		target = math.Max(target, math.Ceil(s.dur))
	}
	var b strings.Builder
	fmt.Fprintf(
		&b,
		"#EXTM3U\n#EXT-X-VERSION:7\n#EXT-X-TARGETDURATION:%d\n#EXT-X-MEDIA-SEQUENCE:%d\n#EXT-X-INDEPENDENT-SEGMENTS\n#EXT-X-MAP:URI=\"init.mp4\"\n",
		int(target),
		l.segs[0].n,
	)
	for _, s := range l.segs {
		fmt.Fprintf(&b, "#EXTINF:%.3f,\nseg%d.m4s\n", s.dur, s.n)
	}
	return b.String(), true
}

func (l *Live) Segment(n int) ([]byte, bool) {
	l.touch()
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, s := range l.segs {
		if s.n == n {
			return s.data, true
		}
	}
	return nil, false
}
