package server

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"sync"

	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/memory"
	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/store"
	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/xmltree"
)

const (
	// largeAnswerBytes is the size from which an answer counts while its receiver reads it.
	largeAnswerBytes = 64 << 10
	// retryAfterSeconds is when a client may try again after the server was short of memory.
	retryAfterSeconds = "10"
	// jsonObjectBytes and jsonValueBytes are about what an object and any other value of a JSON text take once they are parsed.
	jsonObjectBytes = 512
	jsonValueBytes  = 64
	// binaryCopies is how often a file that arrives is in memory while its buffer grows.
	binaryCopies = 2
)

// requestMemory is what one web request takes in memory.
type requestMemory struct {
	held *memory.Holding
	mu   sync.Mutex
	// body and parts are the request itself and what it takes more once it is parsed.
	body, parts int64
	// found is what the request looked up for its answer.
	found   int64
	answer  int64
	isShort bool
	// isCut means that a part of the answer could not be read.
	isCut bool
	// isPassedOn means that the body goes straight to a file or a plugin, and isBinary that it is not parsed.
	isPassedOn, isBinary bool
	// isJSON is known once isStarted tells that more than blanks arrived.
	isJSON, isStarted bool
}

// addParsed counts the next part of a body that is going to be parsed, which is JSON when it starts like it.
func (m *requestMemory) addParsed(part []byte) {
	if start := bytes.TrimSpace(part); !m.isStarted && len(start) > 0 {
		m.isStarted, m.isJSON = true, start[0] == '{' || start[0] == '['
	}
	m.body += int64(len(part))
	if m.isJSON {
		m.parts += int64(bytes.Count(part, []byte{'{'}))*jsonObjectBytes + int64(bytes.Count(part, []byte{','})+bytes.Count(part, []byte{'['}))*jsonValueBytes
		return
	}
	m.parts += xmltree.ParsedBytes(part)
}

// requestMemoryOf returns the memory of a request, which is nil outside of the web server.
func requestMemoryOf(ctx context.Context) *requestMemory {
	if info, ok := ctx.Value(keyReqInfo).(*reqInfo); ok {
		return info.memory
	}
	return nil
}

func (m *requestMemory) change(change func()) error {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	change()
	err := m.held.HoldParts(m.body, m.parts+m.found+m.answer)
	m.isShort = m.isShort || errors.Is(err, memory.ErrShort)
	return err
}

// find holds memory for this many bytes that were looked up for the answer.
func (m *requestMemory) find(bytes int64) error { return m.change(func() { m.found = bytes }) }

// findMore holds memory for this many bytes beside those that were looked up before.
func (m *requestMemory) findMore(bytes int64) error { return m.change(func() { m.found += bytes }) }

// parse reads a stored XML document, for which the memory is held as long as for everything else that was looked up, and returns how much that is.
func (m *requestMemory) parse(blobs *store.Blobs, hash string) (*xmltree.Node, int64, error) {
	size := blobs.Size(hash) * lineCopies
	if err := m.findMore(size); err != nil {
		return nil, size, err
	}
	data, err := blobs.Read(hash)
	if err != nil {
		return nil, size, err
	}
	parts := xmltree.ParsedBytes(data)
	if err := m.findMore(parts); err != nil {
		return nil, size + parts, err
	}
	n, err := xmltree.Parse(data)
	return n, size + parts, err
}

// binaryBody tells that the body of a request is a file that is kept in memory as it is.
func binaryBody(r *http.Request) {
	if m := requestMemoryOf(r.Context()); m != nil {
		m.mu.Lock()
		m.isBinary = true
		m.mu.Unlock()
	}
}

// passOn tells that the body of a request goes straight to a file or a plugin, so it takes no memory.
func passOn(r *http.Request) {
	if m := requestMemoryOf(r.Context()); m != nil {
		m.mu.Lock()
		m.isPassedOn = true
		m.mu.Unlock()
	}
}

// cut tells that the rest of the answer is missing.
func (m *requestMemory) cut() {
	if m != nil {
		m.mu.Lock()
		m.isCut = true
		m.mu.Unlock()
	}
}

// isIncomplete reports whether a client got only a part of an answer that began as a success.
func (m *requestMemory) isIncomplete(status int) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.isCut || (m.isShort && status < http.StatusBadRequest)
}

func (m *requestMemory) wasShort() bool {
	if m == nil {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.isShort
}

// measuredBody holds memory for a request while it arrives.
type measuredBody struct {
	io.ReadCloser
	memory *requestMemory
}

func (b *measuredBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	short := b.memory.change(func() {
		switch {
		case b.memory.isPassedOn:
		case b.memory.isBinary:
			b.memory.parts += int64(n) * binaryCopies
		default:
			b.memory.addParsed(p[:n])
		}
	})
	if short != nil {
		return 0, short
	}
	return n, err
}
