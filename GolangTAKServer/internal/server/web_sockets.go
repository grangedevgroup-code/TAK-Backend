package server

import (
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/memory"
	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/websocket"
)

// webSocket is an open web connection and the user who opened it.
type webSocket struct {
	id   *Identity
	conn *websocket.Conn
}

// webSockets are the open web connections of signed-in users, and how long one that is pinged may stay silent.
type webSockets struct {
	mu      sync.Mutex
	open    map[*webSocket]bool
	silence time.Duration
}

func newWebSockets() *webSockets {
	return &webSockets{open: map[*webSocket]bool{}, silence: wsSilenceLimit}
}

// closeWhere ends the connections whose user matches.
func (ws *webSockets) closeWhere(matches func(*Identity) bool) {
	ws.mu.Lock()
	defer ws.mu.Unlock()
	for socket := range ws.open {
		if matches(socket.id) {
			delete(ws.open, socket)
			go socket.conn.Close(websocket.ClosePolicyViolation, "the account changed, connect again")
		}
	}
}

// acceptUserSocket opens a web connection that ends when its user's rights, password or token change.
func (s *Server) acceptUserSocket(w http.ResponseWriter, r *http.Request, writeTimeout time.Duration) (*websocket.Conn, func(), error) {
	conn, err := websocket.Accept(w, r, nil)
	if err != nil {
		return nil, nil, err
	}
	conn.WriteTimeout = writeTimeout
	conn.Memory = memory.Reading.Hold(false, func() { conn.CloseNow() })
	socket := &webSocket{id: identityOf(r), conn: conn}
	s.webSockets.mu.Lock()
	s.webSockets.open[socket] = true
	s.webSockets.mu.Unlock()
	// The account may have changed after the sign-in and before this connection was listed.
	if socket.id.hasAccount() {
		s.refreshSockets(socket.id.Name)
	}
	return conn, func() {
		s.webSockets.mu.Lock()
		delete(s.webSockets.open, socket)
		s.webSockets.mu.Unlock()
		conn.CloseNow()
		conn.Memory.Close()
	}, nil
}

// refreshSockets ends a user's web connections that were opened with other rights than the user has now.
func (s *Server) refreshSockets(name string) {
	s.webSockets.closeWhere(func(id *Identity) bool {
		if !id.hasAccount() || id.Name != name {
			return false
		}
		next, err := s.refreshed(id)
		return err != nil || next.Admin != id.Admin ||
			!slices.Equal(s.dir.Names(next.In), s.dir.Names(id.In)) || !slices.Equal(s.dir.Names(next.Out), s.dir.Names(id.Out))
	})
}

// endTokenConnections ends every connection that signed in with a deleted API token.
func (s *Server) endTokenConnections(token string) {
	usesToken := func(id *Identity) bool { return id != nil && id.TokenID == token }
	s.webSockets.closeWhere(usesToken)
	for _, c := range s.hub.Clients() {
		if usesToken(c.Identity()) {
			c.Close()
		}
	}
}
