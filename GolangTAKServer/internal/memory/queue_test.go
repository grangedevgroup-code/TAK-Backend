package memory

import (
	"math"
	"runtime/debug"
	"testing"
	"time"
)

const testPoolBytes = 1 << 20

func testPool() *Pool {
	p := &Pool{}
	p.most.Store(testPoolBytes)
	return p
}

func fill(q *Queue[*Packet], bytes int) (accepted int) {
	for q.Offer(NewPacket(make([]byte, bytes))) {
		accepted++
	}
	return accepted
}

func TestReceiversThatStoppedReadingLeaveRoomForOthers(t *testing.T) {
	pool := testPool()
	var queues []*Queue[*Packet]
	for range 100 {
		q := NewQueue[*Packet](pool, math.MaxInt)
		if fill(q, 10<<10) == 0 {
			t.Fatalf("receiver %d gets nothing at all", len(queues))
		}
		queues = append(queues, q)
	}
	if first, last := queues[0].Len(), queues[99].Len(); first <= last {
		t.Errorf("the first receiver has %d messages waiting and the last one %d", first, last)
	}
	if most := int64(testPoolBytes + 100*alwaysBytes); pool.Used() > most {
		t.Errorf("%d bytes wait, more than %d", pool.Used(), most)
	}
	for _, q := range queues {
		q.Close()
		q.Close()
		if q.Offer(NewPacket(nil)) || q.OfferWithin(NewPacket(nil), time.Minute) {
			t.Error("a closed queue took a message")
		}
	}
	if pool.Used() != 0 {
		t.Errorf("%d bytes are still counted after everybody left", pool.Used())
	}
}

func TestSmallMessagesFitBehindALargeOneWhenMemoryIsShort(t *testing.T) {
	const smallBytes = 1 << 10
	pool := testPool()
	q := NewQueue[*Packet](pool, math.MaxInt)
	if !q.Offer(NewPacket(make([]byte, testPoolBytes))) {
		t.Fatal("a receiver with nothing waiting did not get a large message")
	}
	if got := fill(q, smallBytes); got != alwaysBytes/smallBytes {
		t.Errorf("%d small messages fit behind a large one, want %d", got, alwaysBytes/smallBytes)
	}
	for range 2 {
		q.Next()
	}
	if got := fill(q, smallBytes); got == 0 {
		t.Error("nothing fits after the large message was written")
	}
	for _, isLeft := q.Next(); isLeft; _, isLeft = q.Next() {
	}
	if q.own != 0 || q.ownSmall != 0 || pool.Used() != 0 {
		t.Errorf("%d bytes, %d of small ones, are counted for an empty queue", q.own, q.ownSmall)
	}
}

func TestLargeMessagesTakeNoRoomFromSmallOnes(t *testing.T) {
	const smallBytes = 1 << 10
	q := NewQueue[*Packet](testPool(), math.MaxInt)
	if !q.Offer(NewPacket(make([]byte, testPoolBytes/shareForLarge))) {
		t.Fatal("a large message was refused while all memory was free")
	}
	if got := fill(q, smallBytes); got <= alwaysBytes/smallBytes {
		t.Errorf("only %d small messages fit behind a large one while two thirds of the memory were free", got)
	}
}

func TestAMessageForManyCountsOnce(t *testing.T) {
	pool := testPool()
	shared := NewPacket(make([]byte, testPoolBytes/2))
	var queues []*Queue[*Packet]
	for range 50 {
		q := NewQueue[*Packet](pool, 1)
		if !q.Offer(shared) {
			t.Fatal("a receiver with nothing waiting did not get a large message")
		}
		if q.Offer(NewPacket(nil)) {
			t.Error("a full queue took another message")
		}
		queues = append(queues, q)
	}
	if pool.Used() != testPoolBytes/2 {
		t.Errorf("%d bytes are counted for one message", pool.Used())
	}
	for _, q := range queues {
		<-q.Ready()
		if got, ok := q.Next(); !ok || got != shared || pool.Used() == 0 {
			t.Error("the message was let go before it was written")
		}
		if _, ok := q.Next(); ok {
			t.Error("a message came twice")
		}
	}
	if pool.Used() != 0 {
		t.Errorf("%d bytes are counted after everybody got it", pool.Used())
	}
}

func TestASenderCanWaitForRoom(t *testing.T) {
	q := NewQueue[*Packet](testPool(), 1)
	q.Offer(NewPacket([]byte("first")))
	if q.OfferWithin(NewPacket(nil), time.Millisecond) {
		t.Error("a full queue took a message")
	}
	time.AfterFunc(50*time.Millisecond, func() { q.Next() })
	if !q.OfferWithin(NewPacket([]byte("second")), time.Minute) {
		t.Error("the message was not taken when there was room")
	}
}

func TestLiveVideoLeavesRoomForOtherStreams(t *testing.T) {
	pool := testPool()
	if !pool.Take(0, testPoolBytes/2) || pool.Take(testPoolBytes/2, 1) {
		t.Error("one stream did not get exactly half")
	}
	if !pool.Take(0, testPoolBytes/4) || pool.Take(0, testPoolBytes/4) {
		t.Error("a second stream did not get half of the rest")
	}
	pool.Give(testPoolBytes / 4 * 3)
	if pool.Used() != 0 {
		t.Errorf("%d bytes are counted after everything was given back", pool.Used())
	}
}

func TestTheLimitOfAnOperatorIsKept(t *testing.T) {
	before := debug.SetMemoryLimit(-1)
	defer debug.SetMemoryLimit(before)
	defer Divide(total.Load())
	debug.SetMemoryLimit(math.MaxInt64)
	SetTotal(0)
	if debug.SetMemoryLimit(-1) != math.MaxInt64 {
		t.Error("an unknown size set a limit")
	}
	SetTotal(4 << 30)
	if got := debug.SetMemoryLimit(-1); got != collectAt(4<<30) {
		t.Errorf("the memory is collected at %d bytes", got)
	}
	SetTotal(2 << 30)
	if got := debug.SetMemoryLimit(-1); got != collectAt(2<<30) || MostConnections() != 7340 {
		t.Errorf("another size gives a limit of %d bytes and %d connections", got, MostConnections())
	}
	const operators = 100 << 20
	debug.SetMemoryLimit(operators)
	SetTotal(4 << 30)
	if debug.SetMemoryLimit(-1) != operators || total.Load() != operators {
		t.Errorf("the limit of the operator became %d, and %d bytes are used", debug.SetMemoryLimit(-1), total.Load())
	}
	if NewestEventsBytes() != 12<<20 || SearchBytes() != 5<<20 || AlertsBytes() != 2<<20 || OfflineChatBytes() != 3<<20 {
		t.Error("the shares do not follow the total")
	}
}
