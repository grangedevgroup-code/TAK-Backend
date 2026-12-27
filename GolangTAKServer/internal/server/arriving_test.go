package server

import (
	"context"
	"crypto/tls"
	"encoding/binary"
	"io"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/memory"
)

const (
	unfinishedBytes = 50000
	countWait       = 3 * time.Second
	lookPause       = 5 * time.Millisecond
)

// unfinishedHello is most of the first message of a TLS handshake that claims to be longer.
func unfinishedHello() []byte {
	const (
		handshakeRecord, clientHello = 22, 1
		recordHeaderBytes            = 5
		recordBytes                  = 16000
	)
	message := make([]byte, unfinishedBytes)
	binary.BigEndian.PutUint32(message, clientHello<<24|(unfinishedBytes+1000))
	var out []byte
	for part := message; len(part) > 0; {
		n := min(recordBytes, len(part))
		out = append(out, handshakeRecord, 3, 1, 0, 0)
		binary.BigEndian.PutUint16(out[len(out)-2:], uint16(n))
		out, part = append(out, part[:n]...), part[n:]
	}
	return out
}

// unfinishedMessages are what the plain ports of the server understand, each without its end.
func unfinishedMessages() map[string][]byte {
	filling := strings.Repeat("x", unfinishedBytes)
	const (
		handshakeBytes            = 1 + 2*1536
		setChunkSize, commandAMF0 = 1, 20
		chunkSizeText             = "\x00\x01\x00\x00"
		lengthText                = "\x00\xf0\x00"
	)
	rtmp := append([]byte{3}, make([]byte, handshakeBytes-1)...)
	rtmp = append(rtmp, 2, 0, 0, 0, 0, 0, byte(len(chunkSizeText)), setChunkSize, 0, 0, 0, 0)
	rtmp = append(rtmp, chunkSizeText...)
	rtmp = append(rtmp, 3, 0, 0, 0, lengthText[0], lengthText[1], lengthText[2], commandAMF0, 0, 0, 0, 0)
	return map[string][]byte{
		"web":   []byte("GET / HTTP/1.1\r\nHost: a\r\nX: " + filling),
		"event": []byte("<event version='2.0' uid='" + filling),
		"rtsp":  []byte("ANNOUNCE rtsp://a/b RTSP/1.0\r\nContent-Length: 200000\r\n\r\n" + filling),
		"rtmp":  append(rtmp, filling...),
		"mqtt":  append([]byte{0x10, 0xa0, 0xef, 0x0f}, filling...),
	}
}

// isCounted sends each start of a message on a connection of its own and reports whether the server counts the memory for one of them.
func isCounted(t *testing.T, address string, starts ...[]byte) bool {
	t.Helper()
	before := memory.Reading.Used()
	for _, start := range starts {
		conn := connectTo(t, address)
		defer conn.Close()
		go conn.Write(start)
	}
	return isUsedSoon(before + unfinishedBytes)
}

func isUsedSoon(bytes int64) bool {
	for until := time.Now().Add(countWait); time.Now().Before(until); time.Sleep(lookPause) {
		if memory.Reading.Used() >= bytes {
			return true
		}
	}
	return false
}

// waitUntilFree waits until the server has given back what an earlier connection used.
func waitUntilFree(t *testing.T, used int64) {
	t.Helper()
	for until := time.Now().Add(countWait); memory.Reading.Used() > used; time.Sleep(lookPause) {
		if time.Now().After(until) {
			t.Fatalf("%d bytes are still counted after the client left", memory.Reading.Used()-used)
		}
	}
}

func connectTo(t *testing.T, address string) net.Conn {
	t.Helper()
	conn, err := net.Dial("tcp", address)
	if err != nil {
		t.Fatal(err)
	}
	return conn
}

func TestEveryPortCountsWhatStrangersSend(t *testing.T) {
	s := newTestServerIn(t, t.TempDir(), func(c *Config) { everyServicePort(t, c) })
	free := memory.Reading.Used()
	s.lmu.Lock()
	var addresses []string
	for _, one := range s.closers {
		if ln, ok := one.(net.Listener); ok {
			addresses = append(addresses, ln.Addr().String())
		}
	}
	s.lmu.Unlock()
	encrypted, plain := 0, 0
	for _, address := range addresses {
		if isEncrypted(address) {
			encrypted++
			if !isCounted(t, address, unfinishedHello()) {
				t.Errorf("%s does not count the memory for a handshake", address)
			}
			waitUntilFree(t, free)
			continue
		}
		plain++
		var starts [][]byte
		for _, start := range unfinishedMessages() {
			starts = append(starts, start)
		}
		if !isCounted(t, address, starts...) {
			t.Errorf("%s does not count the memory for any kind of message", address)
		}
		waitUntilFree(t, free)
	}
	if encrypted < 3 || plain < 3 {
		t.Errorf("only %d encrypted and %d plain ports were looked at", encrypted, plain)
	}
}

// isEncrypted reports whether a port answers the start of a TLS connection.
func isEncrypted(address string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	raw, err := (&net.Dialer{}).DialContext(ctx, "tcp", address)
	if err != nil {
		return false
	}
	defer raw.Close()
	isAnswered := false
	config := &tls.Config{InsecureSkipVerify: true, VerifyConnection: func(tls.ConnectionState) error {
		isAnswered = true
		return io.EOF
	}}
	tls.Client(raw, config).HandshakeContext(ctx)
	return isAnswered
}

func TestHeadersOfEncryptedRequestsAreCounted(t *testing.T) {
	s := newTestServerIn(t, t.TempDir(), func(c *Config) { everyServicePort(t, c) })
	free := memory.Reading.Used()
	raw := connectTo(t, s.addr(s.Config().Ports.Enroll))
	conn := tls.Client(raw, &tls.Config{InsecureSkipVerify: true})
	defer conn.Close()
	if err := conn.Handshake(); err != nil {
		t.Fatal(err)
	}
	waitUntilFree(t, free)
	go conn.Write(unfinishedMessages()["web"])
	if !isUsedSoon(free + unfinishedBytes) {
		t.Fatal("the headers of an encrypted request are not counted")
	}
	conn.Write([]byte("\r\n\r\n"))
	if _, err := conn.Read(make([]byte, 1)); err != nil {
		t.Fatalf("a request with large headers got no answer: %v", err)
	}
	waitUntilFree(t, free)
}
