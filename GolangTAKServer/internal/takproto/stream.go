package takproto

import (
	"bytes"
	"errors"
	"io"

	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/memory"
)

var ErrTooLarge = errors.New("takproto: message exceeds size limit")

const DefaultMaxBytes = 8 << 20

type Frame struct {
	Proto bool
	Data  []byte
}

func AppendStreamFrame(dst, payload []byte) []byte {
	dst = append(dst, Magic)
	dst = AppendVarint(dst, uint64(len(payload)))
	return append(dst, payload...)
}

func MeshFrame(payload []byte) []byte {
	b := make([]byte, 0, len(payload)+3)
	b = append(b, Magic, Version, Magic)
	return append(b, payload...)
}

func ParseMesh(b []byte) ([]byte, bool) {
	if len(b) < 3 || b[0] != Magic {
		return nil, false
	}
	v, n, err := ReadVarint(b[1:])
	if err != nil || v == 0 || 1+n >= len(b) || b[1+n] != Magic {
		return nil, false
	}
	return b[2+n:], true
}

type scanState struct {
	pos   int
	depth int
	// searched and quote let an unfinished tag or comment continue where the last read ended.
	searched int
	quote    byte
}

// find returns where term next appears at or after from, or -1 until more input arrives.
func (st *scanState) find(b []byte, from int, term string) int {
	start := max(from, st.searched-len(term)+1)
	j := bytes.Index(b[start:], []byte(term))
	if j < 0 {
		st.searched = len(b)
		return -1
	}
	st.searched = 0
	return start + j
}

// tagEnd returns where the tag that starts at pos closes, or -1 until more input arrives.
func (st *scanState) tagEnd(b []byte) int {
	for k := max(st.pos+1, st.searched); k < len(b); k++ {
		c := b[k]
		switch {
		case st.quote != 0:
			if c == st.quote {
				st.quote = 0
			}
		case c == '"' || c == '\'':
			st.quote = c
		case c == '>':
			st.searched = 0
			return k
		}
	}
	st.searched = len(b)
	return -1
}

// largestMessageBytes is the highest message limit a reader accepts.
const largestMessageBytes = 512 << 20

// A reader starts with a buffer of this size, or one the size of its largest message when that is smaller.
const (
	firstBufferBytes = 4 << 10
	readAheadBytes   = 64
)

// Reader takes messages out of a stream.
type Reader struct {
	// Memory is what a large message has to be held in, or nil when the data is in memory already.
	Memory *memory.Holding
	r      io.Reader
	buf    []byte
	start  int
	end    int
	max    int
	// largestBuffer has room for a message of the largest size and its header.
	largestBuffer int
	scan          scanState
	err           error
}

func NewReader(r io.Reader, max int) *Reader {
	if max <= 0 {
		max = DefaultMaxBytes
	}
	if max > largestMessageBytes {
		max = largestMessageBytes
	}
	return &Reader{r: r, buf: make([]byte, min(max, firstBufferBytes)), max: max, largestBuffer: max + readAheadBytes}
}

func (r *Reader) fill() error {
	if r.err != nil {
		return r.err
	}
	isFull := r.end == len(r.buf)
	if r.start > 0 && (isFull || r.start == r.end || r.start > len(r.buf)/2) {
		r.end = copy(r.buf, r.buf[r.start:r.end])
		r.start = 0
	}
	if r.end == len(r.buf) {
		if len(r.buf) >= r.largestBuffer {
			return ErrTooLarge
		}
		size := min(len(r.buf)*2, r.largestBuffer)
		if err := r.Memory.HoldOne(int64(size)); err != nil {
			return err
		}
		larger := make([]byte, size)
		copy(larger, r.buf)
		r.buf = larger
	}
	n, err := r.r.Read(r.buf[r.end:])
	r.end += n
	if err != nil {
		if te, ok := err.(interface{ Timeout() bool }); !ok || !te.Timeout() {
			r.err = err
		}
		if n > 0 {
			return nil
		}
		return err
	}
	return nil
}

var markers = []string{"<!--", "<![CDATA[", "<?", "<!", "</"}

func ambiguous(rest []byte) bool {
	for _, m := range markers {
		if len(rest) < len(m) && bytes.HasPrefix([]byte(m), rest) {
			return true
		}
	}
	return false
}

// skip moves past the markup that starts at pos, and reports whether its end has arrived.
func (st *scanState) skip(b []byte, open, term string) bool {
	end := st.find(b, st.pos+len(open), term)
	if end < 0 {
		return false
	}
	st.pos = end + len(term)
	return true
}

func scanElement(b []byte, st *scanState) (int, bool) {
	for st.pos < len(b) {
		if b[st.pos] != '<' {
			j := bytes.IndexByte(b[st.pos:], '<')
			if j < 0 {
				st.pos = len(b)
				return 0, false
			}
			st.pos += j
			continue
		}
		rest := b[st.pos:]
		if ambiguous(rest) {
			return 0, false
		}
		switch {
		case bytes.HasPrefix(rest, []byte("<!--")):
			if !st.skip(b, "<!--", "-->") {
				return 0, false
			}
		case bytes.HasPrefix(rest, []byte("<![CDATA[")):
			if !st.skip(b, "<![CDATA[", "]]>") {
				return 0, false
			}
		case bytes.HasPrefix(rest, []byte("<?")):
			if !st.skip(b, "<?", "?>") {
				return 0, false
			}
		case bytes.HasPrefix(rest, []byte("<!")):
			if !st.skip(b, "<!", ">") {
				return 0, false
			}
		case bytes.HasPrefix(rest, []byte("</")):
			if !st.skip(b, "</", ">") {
				return 0, false
			}
			st.depth--
			if st.depth <= 0 {
				return st.pos, true
			}
		default:
			end := st.tagEnd(b)
			if end < 0 {
				return 0, false
			}
			self := b[end-1] == '/'
			st.pos = end + 1
			if !self {
				st.depth++
			} else if st.depth == 0 {
				return st.pos, true
			}
		}
	}
	return 0, false
}

// shrink gives the memory of the last message back, except for what the messages after it have in the buffer already.
func (r *Reader) shrink() error {
	if err := r.Memory.HoldOne(0); err != nil {
		return err
	}
	left := r.end - r.start
	if len(r.buf) > memory.SmallBytes && left <= memory.SmallBytes/2 {
		smaller := make([]byte, memory.SmallBytes)
		copy(smaller, r.buf[r.start:r.end])
		r.buf, r.start, r.end = smaller, 0, left
	}
	return r.Memory.HoldOne(int64(len(r.buf)))
}

// Next returns the next message, for which memory is held until the message after it is asked for.
func (r *Reader) Next() (Frame, error) {
	if err := r.shrink(); err != nil {
		return Frame{}, err
	}
	for {
		for r.start < r.end {
			c := r.buf[r.start]
			if c == Magic {
				f, ok, err := r.protoFrame()
				if err != nil {
					return Frame{}, err
				}
				if ok {
					return f, nil
				}
				break
			}
			if c != '<' {
				j := r.start + 1
				for j < r.end && r.buf[j] != '<' && r.buf[j] != Magic {
					j++
				}
				r.start = j
				continue
			}
			rest := r.buf[r.start:r.end]
			if len(rest) < 2 {
				break
			}
			if rest[1] == '?' || rest[1] == '!' {
				if ambiguous(rest) {
					break
				}
				var term string
				switch {
				case bytes.HasPrefix(rest, []byte("<?")):
					term = "?>"
				case bytes.HasPrefix(rest, []byte("<!--")):
					term = "-->"
				default:
					term = ">"
				}
				j := r.scan.find(rest, len("<?"), term)
				if j < 0 {
					if len(rest) > r.max {
						return Frame{}, ErrTooLarge
					}
					break
				}
				r.start += j + len(term)
				continue
			}
			if rest[1] == '/' {
				j := r.scan.find(rest, 0, ">")
				if j < 0 {
					break
				}
				r.start += j + 1
				continue
			}
			end, ok := scanElement(rest, &r.scan)
			if !ok {
				if r.scan.pos > r.max || len(rest) > r.max {
					return Frame{}, ErrTooLarge
				}
				break
			}
			if end > r.max {
				return Frame{}, ErrTooLarge
			}
			data := make([]byte, end)
			copy(data, rest[:end])
			r.start += end
			r.scan = scanState{}
			return Frame{Data: data}, nil
		}
		if err := r.fill(); err != nil {
			return Frame{}, err
		}
	}
}

func (r *Reader) protoFrame() (Frame, bool, error) {
	b := r.buf[r.start+1 : r.end]
	l, n, err := ReadVarint(b)
	if err == ErrTruncated {
		return Frame{}, false, nil
	}
	if err != nil {
		return Frame{}, false, err
	}
	if l > uint64(r.max) {
		return Frame{}, false, ErrTooLarge
	}
	if uint64(len(b)-n) < l {
		return Frame{}, false, nil
	}
	data := make([]byte, l)
	copy(data, b[n:n+int(l)])
	r.start += 1 + n + int(l)
	return Frame{Proto: true, Data: data}, true, nil
}
