package server

import (
	"bufio"
	"bytes"
	"encoding/json"
	"iter"
	"net/http"
	"slices"

	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/cot"
)

// answerBufferBytes joins the parts of an answer that is written while it is put together.
const answerBufferBytes = 32 << 10

// writeJSONList writes a list one item after another, so that a long one does not have to fit in memory.
func writeJSONList[T any](w http.ResponseWriter, items iter.Seq[T]) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	out := bufio.NewWriterSize(w, answerBufferBytes)
	defer out.Flush()
	out.WriteByte('[')
	var one bytes.Buffer
	enc := json.NewEncoder(&one)
	enc.SetEscapeHTML(false)
	isFirst := true
	for item := range items {
		one.Reset()
		if enc.Encode(item) != nil {
			continue
		}
		if !isFirst {
			out.WriteByte(',')
		}
		isFirst = false
		if _, err := out.Write(bytes.TrimSuffix(one.Bytes(), []byte{'\n'})); err != nil {
			return
		}
	}
	out.WriteString("]\n")
}

// writeEvents writes events as one XML document, one after another.
func writeEvents(w http.ResponseWriter, events iter.Seq[[]byte]) {
	w.Header().Set("Content-Type", "application/xml")
	w.Header().Set("Content-Security-Policy", "sandbox; default-src 'none'")
	w.WriteHeader(http.StatusOK)
	out := bufio.NewWriterSize(w, answerBufferBytes)
	defer out.Flush()
	out.WriteString(`<?xml version="1.0" encoding="UTF-8"?><events>`)
	for event := range events {
		if _, err := out.Write(event); err != nil {
			return
		}
	}
	out.WriteString("</events>")
}

// eventTexts turns events into their XML one after another.
func eventTexts(events iter.Seq[*cot.Event]) iter.Seq[[]byte] {
	return func(yield func([]byte) bool) {
		for e := range events {
			if !yield(e.XML()) {
				return
			}
		}
	}
}

// newestVisible returns the last message of every uid that a user may see, in the same order.
func (s *Server) newestVisible(id *Identity, messages []*Message) []*Message {
	seen := make(map[string]bool, len(messages))
	var visible []*Message
	for _, m := range slices.Backward(messages) {
		if !seen[m.Event.UID] && s.messageVisible(id, m) {
			seen[m.Event.UID] = true
			visible = append(visible, m)
		}
	}
	slices.Reverse(visible)
	return visible
}

// visibleMessages goes through the newest messages that a user may see and holds memory for the one that is being written.
func (s *Server) visibleMessages(r *http.Request, messages []*Message) iter.Seq[*Message] {
	id, used := identityOf(r), requestMemoryOf(r.Context())
	return func(yield func(*Message) bool) {
		for _, m := range s.newestVisible(id, messages) {
			if used.find(m.MemorySize().Bytes) != nil || !yield(m) {
				return
			}
		}
	}
}

// newestStored returns the newest event of an object from history that a user may see, or nil without one.
func (s *Server) newestStored(r *http.Request, uid string) (*cot.Event, error) {
	if s.history == nil {
		return nil, nil
	}
	hits, err := s.history.Query(historyQuery{
		UID: uid, Limit: 1, Latest: true, Can: s.historyFilter(identityOf(r)), Memory: requestMemoryOf(r.Context()),
	})
	return hits.Last(), err
}
