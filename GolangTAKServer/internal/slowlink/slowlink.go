// Package slowlink sends to clients on slow links, who only have to keep reading instead of taking a large message within a fixed time.
package slowlink

import (
	"net"
	"time"
)

// partBytes is how much a client has to take within the time that it may stay silent.
const partBytes = 32 << 10

// Writer writes to a connection, and fails once the client has taken nothing for this long.
type Writer struct {
	Conn    net.Conn
	Silence time.Duration
}

func (w Writer) Write(data []byte) (int, error) {
	written := 0
	for {
		part := data[written:min(written+partBytes, len(data))]
		if err := w.Conn.SetWriteDeadline(time.Now().Add(w.Silence)); err != nil {
			return written, err
		}
		n, err := w.Conn.Write(part)
		written += n
		if err != nil || written == len(data) {
			return written, err
		}
	}
}
