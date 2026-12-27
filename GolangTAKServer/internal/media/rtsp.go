package media

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/memory"
)

const (
	maxRTSPHeaderBytes = 64 << 10
	// Each header line takes far more memory than its few bytes, and cameras send fewer than 20.
	maxRTSPHeaderLines = 128
	maxRTSPBodyBytes   = 256 << 10
)

type Request struct {
	Method string
	URL    string
	Header map[string]string
	Body   []byte
}

func (r *Request) Get(k string) string { return r.Header[strings.ToLower(k)] }

type Response struct {
	Status int
	Reason string
	Header map[string]string
	Body   []byte
}

func (r *Response) Get(k string) string { return r.Header[strings.ToLower(k)] }

// rtspHead is the first line and the headers of a message, and how many bytes they had.
type rtspHead struct {
	first  string
	fields map[string]string
	size   int
}

// readHead reads up to the empty line after the headers and holds memory for them, unless there is no holding.
func readHead(br *bufio.Reader, held *memory.Holding) (rtspHead, error) {
	head := rtspHead{fields: map[string]string{}}
	for lines := 0; ; lines++ {
		part, err := br.ReadSlice('\n')
		line := string(part)
		head.size += len(line)
		if head.size > maxRTSPHeaderBytes || lines > maxRTSPHeaderLines || errors.Is(err, bufio.ErrBufferFull) {
			return head, errors.New("rtsp header too large")
		}
		if err != nil {
			return head, err
		}
		if err := held.HoldOne(int64(head.size)); err != nil {
			return head, err
		}
		line = strings.TrimRight(line, "\r\n")
		if head.first == "" {
			head.first = line
			continue
		}
		if line == "" {
			return head, nil
		}
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		key := strings.ToLower(strings.TrimSpace(k))
		if old, dup := head.fields[key]; dup && key == "www-authenticate" {
			head.fields[key] = old + "\n" + strings.TrimSpace(v)
			continue
		}
		head.fields[key] = strings.TrimSpace(v)
	}
}

func readBody(br *bufio.Reader, head rtspHead, held *memory.Holding) ([]byte, error) {
	cl := head.fields["content-length"]
	if cl == "" {
		return nil, nil
	}
	n, err := strconv.Atoi(cl)
	if err != nil || n < 0 || n > maxRTSPBodyBytes {
		return nil, errors.New("bad rtsp content length")
	}
	return held.Read(br, n, head.size)
}

// ReadRequest reads a request and holds memory for it, unless there is no holding.
func ReadRequest(br *bufio.Reader, held *memory.Holding) (*Request, error) {
	head, err := readHead(br, held)
	if err != nil {
		return nil, err
	}
	f := strings.Fields(head.first)
	if len(f) != 3 || !strings.HasPrefix(f[2], "RTSP/") {
		return nil, fmt.Errorf("bad rtsp request line %q", head.first)
	}
	body, err := readBody(br, head, held)
	if err != nil {
		return nil, err
	}
	return &Request{Method: strings.ToUpper(f[0]), URL: f[1], Header: head.fields, Body: body}, nil
}

func ReadResponse(br *bufio.Reader) (*Response, error) {
	head, err := readHead(br, nil)
	if err != nil {
		return nil, err
	}
	f := strings.SplitN(head.first, " ", 3)
	if len(f) < 2 || !strings.HasPrefix(f[0], "RTSP/") {
		return nil, fmt.Errorf("bad rtsp status line %q", head.first)
	}
	code, err := strconv.Atoi(f[1])
	if err != nil {
		return nil, fmt.Errorf("bad rtsp status line %q", head.first)
	}
	resp := &Response{Status: code, Header: head.fields}
	if len(f) == 3 {
		resp.Reason = f[2]
	}
	resp.Body, err = readBody(br, head, nil)
	return resp, err
}

// RTSP status codes, which follow HTTP's and add a few for sessions and transports.
const (
	statusOK                   = 200
	statusBadRequest           = 400
	statusUnauthorized         = 401
	statusForbidden            = 403
	statusNotFound             = 404
	statusMethodNotAllowed     = 405
	statusNotAcceptable        = 406
	statusNotEnoughBandwidth   = 453
	statusSessionNotFound      = 454
	statusNotValidInState      = 455
	statusAggregateNotAllowed  = 459
	statusUnsupportedTransport = 461
	statusServerError          = 500
	statusUnavailable          = 503
)

var reasons = map[int]string{
	statusOK:                   "OK",
	statusBadRequest:           "Bad Request",
	statusUnauthorized:         "Unauthorized",
	statusForbidden:            "Forbidden",
	statusNotFound:             "Not Found",
	statusMethodNotAllowed:     "Method Not Allowed",
	statusNotAcceptable:        "Not Acceptable",
	statusNotEnoughBandwidth:   "Not Enough Bandwidth",
	statusSessionNotFound:      "Session Not Found",
	statusNotValidInState:      "Method Not Valid in This State",
	statusAggregateNotAllowed:  "Aggregate Operation Not Allowed",
	statusUnsupportedTransport: "Unsupported Transport",
	statusServerError:          "Internal Server Error",
	statusUnavailable:          "Service Unavailable",
}

func writeResponse(w io.Writer, cseq string, status int, h map[string]string, body []byte) error {
	var b bytes.Buffer
	fmt.Fprintf(
		&b,
		"RTSP/1.0 %d %s\r\nCSeq: %s\r\nServer: GolangTAKServer\r\nDate: %s\r\n",
		status,
		reasons[status],
		cseq,
		time.Now().UTC().Format(time.RFC1123),
	)
	for k, v := range h {
		for _, line := range strings.Split(v, "\n") {
			fmt.Fprintf(&b, "%s: %s\r\n", k, line)
		}
	}
	if len(body) > 0 {
		fmt.Fprintf(&b, "Content-Length: %d\r\n", len(body))
	}
	b.WriteString("\r\n")
	b.Write(body)
	_, err := w.Write(b.Bytes())
	return err
}

func interleavedFrame(ch byte, data []byte) []byte {
	out := make([]byte, 4+len(data))
	out[0] = '$'
	out[1] = ch
	binary.BigEndian.PutUint16(out[2:], uint16(len(data)))
	copy(out[4:], data)
	return out
}

func newID(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return hex.EncodeToString(b)
}

type transport struct {
	tcp        bool
	channels   [2]int
	clientPort [2]int
	record     bool
}

func parseTransport(v string) (transport, error) {
	var t transport
	t.channels = [2]int{-1, -1}
	for _, opt := range strings.Split(v, ",") {
		parts := strings.Split(strings.TrimSpace(opt), ";")
		proto := strings.ToUpper(parts[0])
		if !strings.HasPrefix(proto, "RTP/AVP") {
			continue
		}
		t = transport{channels: [2]int{-1, -1}, tcp: strings.HasSuffix(proto, "/TCP")}
		multicast := false
		for _, p := range parts[1:] {
			k, val, _ := strings.Cut(p, "=")
			switch strings.ToLower(k) {
			case "interleaved":
				a, b := parseRange(val)
				t.channels = [2]int{a, b}
			case "client_port":
				a, b := parseRange(val)
				t.clientPort = [2]int{a, b}
			case "mode":
				t.record = strings.Contains(strings.ToLower(val), "record")
			case "multicast":
				multicast = true
			}
		}
		if multicast {
			continue
		}
		return t, nil
	}
	return t, errors.New("no supported transport")
}

func parseRange(v string) (int, int) {
	a, b, ok := strings.Cut(v, "-")
	x, err := strconv.Atoi(strings.TrimSpace(a))
	if err != nil {
		return -1, -1
	}
	if !ok {
		return x, x + 1
	}
	y, err := strconv.Atoi(strings.TrimSpace(b))
	if err != nil {
		return x, x + 1
	}
	return x, y
}

func basicAuth(h string) (user, pass string, ok bool) {
	if !strings.HasPrefix(strings.ToLower(h), "basic ") {
		return "", "", false
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(h[6:]))
	if err != nil {
		return "", "", false
	}
	user, pass, ok = strings.Cut(string(raw), ":")
	return user, pass, ok
}

func urlPath(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return "", err
	}
	p := u.Path
	if p == "" {
		p = u.Opaque
	}
	return strings.Trim(p, "/"), nil
}

func splitControl(p string) (path, control string) {
	if i := strings.LastIndex(p, "/"); i >= 0 {
		last := p[i+1:]
		if strings.HasPrefix(last, "trackID=") || strings.HasPrefix(last, "streamid=") ||
			strings.HasPrefix(last, "track") ||
			strings.HasPrefix(last, "stream=") {
			return p[:i], last
		}
	}
	return p, ""
}

func hostOnly(addr net.Addr) string {
	h, _, err := net.SplitHostPort(addr.String())
	if err != nil {
		return addr.String()
	}
	return h
}
