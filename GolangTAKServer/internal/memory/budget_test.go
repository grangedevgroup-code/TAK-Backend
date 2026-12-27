package memory

import (
	"errors"
	"io"
	"strings"
	"testing"
	"time"
)

const (
	testMost = 10 * heldStepBytes
	testWait = 100 * time.Millisecond
)

func testBudget() *Budget {
	b := newBudget()
	b.setMost(testMost)
	b.longestWait = testWait
	return b
}

func hold(t *testing.T, h *Holding, bytes int64) {
	t.Helper()
	if err := h.Resize(bytes); err != nil {
		t.Fatalf("%d bytes: %v", bytes, err)
	}
}

func TestSmallMessagesNeedNoMemoryOfTheirOwn(t *testing.T) {
	b := testBudget()
	b.setMost(0)
	if err := b.Hold(true, nil).HoldOne(SmallBytes); err != nil || b.Used() != 0 {
		t.Errorf("a small message holds %d bytes: %v", b.Used(), err)
	}
	if err := b.Hold(true, nil).HoldOne(SmallBytes + 1); !errors.Is(err, ErrShort) {
		t.Errorf("a larger message got %v from an empty budget", err)
	}
	var none *Holding
	none.SignedIn()
	none.Close()
	if err := none.HoldParts(testMost, testMost); err != nil {
		t.Errorf("memory that nobody counts gave %v", err)
	}
}

func TestClientsWithoutASignInGetHalfOfTheMemory(t *testing.T) {
	b := testBudget()
	first, second, member := b.Hold(true, nil), b.Hold(true, nil), b.Hold(false, nil)
	hold(t, first, testMost/2)
	if err := second.Resize(heldStepBytes); !errors.Is(err, ErrShort) {
		t.Errorf("strangers got more than half: %v", err)
	}
	hold(t, member, testMost/2)
	member.Close()
	second.SignedIn()
	hold(t, second, testMost/2)
	first.Close()
	second.Close()
	if b.Used() != 0 || b.usedByStrangers != 0 || b.holders.Len() != 0 {
		t.Errorf("%d bytes are held at the end, %d of them by strangers", b.Used(), b.usedByStrangers)
	}
	alone := b.Hold(true, nil)
	hold(t, alone, testMost)
	if err := alone.Resize(testMost + 1); !errors.Is(err, ErrShort) {
		t.Errorf("more than there is gave %v", err)
	}
}

func TestWaitingEndsWhenOthersGiveMemoryBack(t *testing.T) {
	b := testBudget()
	b.longestWait = time.Minute
	first, second := b.Hold(false, nil), b.Hold(false, nil)
	hold(t, first, testMost)
	got := make(chan error, 1)
	go func() { got <- second.Resize(testMost) }()
	select {
	case err := <-got:
		t.Fatalf("got memory that somebody else holds: %v", err)
	case <-time.After(testWait):
	}
	first.Close()
	if err := <-got; err != nil || b.Used() != testMost {
		t.Errorf("%d bytes are held after the wait: %v", b.Used(), err)
	}
	if err := first.Resize(1); !errors.Is(err, errClosed) {
		t.Errorf("a closed holding got memory: %v", err)
	}
}

func TestWhoeverHoldsMemoryTooLongIsCutOffWhenOthersWait(t *testing.T) {
	b := testBudget()
	b.longestWait = time.Minute
	var stranger, member *Holding
	cut := make(chan string, 2)
	stranger = b.Hold(true, func() { cut <- "stranger"; stranger.Close() })
	member = b.Hold(false, func() { cut <- "member"; member.Close() })
	hold(t, member, testMost/2)
	hold(t, stranger, testMost/2)
	recent := b.Hold(false, nil)
	b.longestWait = testWait
	if err := recent.Resize(heldStepBytes); !errors.Is(err, ErrShort) || len(cut) != 0 {
		t.Fatalf("somebody was cut off without delay: %v", err)
	}
	b.alwaysAllowed, b.longestWait = 0, time.Minute
	hold(t, recent, testMost/2)
	if got := <-cut; got != "stranger" {
		t.Errorf("the %s was cut off first", got)
	}
	recent.Close()
	other := b.Hold(true, nil)
	b.longestWait = testWait
	if err := other.Resize(testMost); !errors.Is(err, ErrShort) || len(cut) != 0 {
		t.Errorf("a stranger pushed out a client that signed in: %v", err)
	}
	b.longestWait = time.Minute
	hold(t, recentAgain(b), testMost)
	if got := <-cut; got != "member" {
		t.Errorf("the %s was cut off second", got)
	}
}

func recentAgain(b *Budget) *Holding { return b.Hold(false, nil) }

func TestReadHoldsMemoryOnlyForWhatHasArrived(t *testing.T) {
	b := testBudget()
	h := b.Hold(false, nil)
	const claimed = 100 << 20
	part, err := h.Read(strings.NewReader("only this"), claimed, 0)
	if !errors.Is(err, io.ErrUnexpectedEOF) || string(part) != "only this" || b.Used() != 0 {
		t.Errorf("a message that never came holds %d bytes: %q, %v", b.Used(), part, err)
	}
	if _, err := h.Read(strings.NewReader(strings.Repeat("x", testMost)), claimed, 0); !errors.Is(err, ErrShort) {
		t.Errorf("a message larger than the memory gave %v", err)
	}
	whole := strings.Repeat("y", 3*SmallBytes)
	if got, err := h.Read(strings.NewReader(whole), len(whole), 0); err != nil || string(got) != whole {
		t.Errorf("read %d of %d bytes: %v", len(got), len(whole), err)
	}
	if want := wholeSteps(int64(len(whole)) * copiesOfOne); b.Used() != want {
		t.Errorf("%d bytes are held, want %d", b.Used(), want)
	}
	if err := h.HoldDocument([]byte("<small/>"), 0); err != nil || b.Used() == 0 {
		t.Errorf("a document let go of the message around it: %v", err)
	}
}

func TestTryingToHoldNeverWaits(t *testing.T) {
	b := testBudget()
	first, second := b.Hold(false, nil), b.Hold(false, nil)
	if !first.TryHold(SmallBytes) || b.Used() != 0 {
		t.Errorf("a small amount holds %d bytes", b.Used())
	}
	if !first.TryHold(testMost-1) || b.Used() != testMost {
		t.Errorf("%d bytes are held", b.Used())
	}
	began := time.Now()
	if second.TryHold(SmallBytes + 1) {
		t.Error("more than there is was given away")
	}
	if time.Since(began) >= testWait {
		t.Error("the second one waited")
	}
	if !first.TryHold(SmallBytes+1) || !second.TryHold(SmallBytes+1) || b.Used() != 2*heldStepBytes {
		t.Errorf("%d bytes are held after one gave most of it back", b.Used())
	}
	first.Close()
	if first.TryHold(testMost) {
		t.Error("a closed one got memory")
	}
	second.Empty()
	if b.Used() != 0 {
		t.Errorf("%d bytes are held at the end", b.Used())
	}
	var none *Holding
	if !none.TryHold(testMost) {
		t.Error("memory that nobody counts was refused")
	}
}
