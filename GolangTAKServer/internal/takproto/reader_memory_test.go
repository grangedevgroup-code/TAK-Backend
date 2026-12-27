package takproto

import (
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/memory"
)

const (
	testMaxBytes = 1 << 20
	smallEvent   = `<event uid="small"></event>`
)

func TestAReaderHoldsMemoryOnlyWhileItHasALargeMessage(t *testing.T) {
	large := `<event uid="` + strings.Repeat("x", testMaxBytes/2) + `"></event>`
	r := NewReader(strings.NewReader(smallEvent+large+smallEvent), testMaxBytes)
	r.Memory = memory.Reading.Hold(false, nil)
	defer r.Memory.Close()
	before := memory.Reading.Used()
	next := func() string {
		t.Helper()
		f, err := r.Next()
		if err != nil {
			t.Fatal(err)
		}
		return string(f.Data)
	}
	if next() != smallEvent || memory.Reading.Used() != before {
		t.Errorf("a small message holds %d bytes", memory.Reading.Used()-before)
	}
	if next() != large || memory.Reading.Used()-before < int64(len(large)) {
		t.Errorf("a large message holds %d bytes", memory.Reading.Used()-before)
	}
	if next() != smallEvent || memory.Reading.Used() != before || len(r.buf) > memory.SmallBytes {
		t.Errorf("after a large message %d bytes are held and the buffer has %d", memory.Reading.Used()-before, len(r.buf))
	}
	if _, err := r.Next(); !errors.Is(err, io.EOF) {
		t.Errorf("the end of the stream gave %v", err)
	}
}

func TestAReaderStopsWhenThereIsNoMemory(t *testing.T) {
	total := memory.Total()
	defer memory.Divide(total)
	memory.Divide(testMaxBytes)
	r := NewReader(strings.NewReader(smallEvent+`<event uid="`+strings.Repeat("x", testMaxBytes)), testMaxBytes)
	r.Memory = memory.Reading.Hold(false, nil)
	defer r.Memory.Close()
	if f, err := r.Next(); err != nil || string(f.Data) != smallEvent {
		t.Fatalf("a small message gave %q, %v", f.Data, err)
	}
	if _, err := r.Next(); !errors.Is(err, memory.ErrShort) || len(r.buf) >= testMaxBytes/2 {
		t.Errorf("a message that does not fit gave %v with a buffer of %d bytes", err, len(r.buf))
	}
}
