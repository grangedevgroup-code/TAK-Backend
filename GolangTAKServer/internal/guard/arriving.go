package guard

import (
	"crypto/tls"
	"net"
	"net/http"
	"sync/atomic"
	"time"

	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/memory"
)

const protocolHTTP2 = "h2"

// arriving counts the memory for what a client sends while a library reads it, which is before this program sees a finished handshake or request.
type arriving struct {
	held      *memory.Holding
	isCounted atomic.Bool
	bytes     atomic.Int64
}

func (a *arriving) add(bytes int) error {
	if !a.isCounted.Load() {
		return nil
	}
	return a.held.HoldOne(a.bytes.Add(int64(bytes)))
}

func (a *arriving) start() {
	a.bytes.Store(0)
	a.isCounted.Store(true)
}

// keep counts nothing more and holds the memory so far, because the message is still in use.
func (a *arriving) keep() { a.isCounted.Store(false) }

func (a *arriving) end() {
	a.isCounted.Store(false)
	a.held.Empty()
}

// Handshake finishes a TLS handshake within this time and counts the memory for the certificates that the client sends.
func Handshake(conn *tls.Conn, within time.Duration) error {
	if counted := find(conn); counted != nil {
		counted.arriving.start()
		defer counted.arriving.end()
	}
	if err := conn.SetDeadline(time.Now().Add(within)); err != nil {
		return err
	}
	if err := conn.Handshake(); err != nil {
		return err
	}
	return conn.SetDeadline(time.Time{})
}

// CountHeaders makes a web server count the memory for handshakes and headers, which it reads before any handler runs.
func CountHeaders(web *http.Server) {
	web.ConnState = func(of net.Conn, state http.ConnState) {
		counted := find(of)
		if counted == nil {
			return
		}
		switch state {
		case http.StateNew:
			counted.arriving.start()
		case http.StateActive:
			counted.arriving.keep()
		case http.StateIdle:
			counted.arriving.end()
			// Requests of HTTP/2 overlap, so their headers have a low limit instead.
			if !isHTTP2(of) {
				counted.arriving.start()
			}
		case http.StateHijacked:
			counted.arriving.end()
		}
	}
}

func isHTTP2(conn net.Conn) bool {
	encrypted, ok := conn.(*tls.Conn)
	return ok && encrypted.ConnectionState().NegotiatedProtocol == protocolHTTP2
}
