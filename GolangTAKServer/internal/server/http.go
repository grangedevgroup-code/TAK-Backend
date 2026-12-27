package server

import (
	"bufio"
	"context"
	"crypto/subtle"
	"crypto/tls"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/guard"
	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/memory"
	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/websocket"
)

type ctxKey int

const (
	keyIdentity ctxKey = iota
	keyListener
	keySession
	keyReqInfo
	keyConnection
)

type reqInfo struct {
	id     *Identity
	memory *requestMemory
}

func (r *statusRecorder) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	h, ok := r.ResponseWriter.(http.Hijacker)
	if !ok {
		return nil, nil, errors.New("hijacking is not supported")
	}
	if r.status == 0 {
		r.status = http.StatusSwitchingProtocols
	}
	return h.Hijack()
}

const sessionCookie = "golangtakserver_session"

// withConnection lets requests find the connection that they came in on.
func withConnection(ctx context.Context, conn net.Conn) context.Context {
	return context.WithValue(ctx, keyConnection, conn)
}

// keepConnection tells that the client of a request has proven who it is.
func keepConnection(r *http.Request) {
	if conn, ok := r.Context().Value(keyConnection).(net.Conn); ok {
		guard.SignedIn(conn)
	}
}

func (s *Server) newHTTPServer(h http.Handler, tlsCfg *tls.Config) *http.Server {
	hs := &http.Server{
		Handler:           h,
		ReadHeaderTimeout: 20 * time.Second,
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    s.maxHeaderBytes(),
		ErrorLog:          log.New(io.Discard, "", 0),
		TLSConfig:         tlsCfg,
		TLSNextProto:      map[string]func(*http.Server, *tls.Conn, http.Handler){},
		BaseContext:       func(net.Listener) context.Context { return s.ctx },
		ConnContext:       withConnection,
	}
	guard.CountHeaders(hs)
	s.lmu.Lock()
	s.https = append(s.https, hs)
	s.lmu.Unlock()
	return hs
}

func (s *Server) serveHTTP(port int, name string, h http.Handler, tlsCfg *tls.Config) error {
	if port <= 0 {
		return nil
	}
	ln, err := s.listenTCP(port)
	if err != nil {
		return err
	}
	tagged := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Go drops every parameter that holds an unescaped semicolon, although web addresses may contain them.
		r.URL.RawQuery = strings.ReplaceAll(r.URL.RawQuery, ";", "%3B")
		h.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), keyListener, name)))
	})
	hs := s.newHTTPServer(s.recoverer(tagged), tlsCfg)
	if tlsCfg != nil {
		tlsCfg.NextProtos = []string{"http/1.1"}
		ln = tls.NewListener(ln, tlsCfg)
	}
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		hs.Serve(ln)
	}()
	return nil
}

func (s *Server) enrollTLSConfig() *tls.Config {
	return s.tuneTLS(&tls.Config{
		MinVersion: tls.VersionTLS12,
		GetCertificate: func(hello *tls.ClientHelloInfo) (*tls.Certificate, error) {
			if c := s.publicCertFor(hello); c != nil {
				return c, nil
			}
			return s.pki.ServerCert(), nil
		},
	})
}

func (s *Server) startHTTP() error {
	cfg := s.Config()
	mux := s.routes()
	if err := s.serveHTTP(cfg.Ports.HTTP, "http", mux, nil); err != nil {
		return err
	}
	if err := s.serveHTTP(cfg.Ports.HTTPS, "https", mux, s.streamTLSConfig(false)); err != nil {
		return err
	}
	if err := s.serveHTTP(cfg.Ports.Enroll, "enroll", mux, s.enrollTLSConfig()); err != nil {
		return err
	}
	if cfg.Ports.API > 0 {
		if err := s.serveHTTP(cfg.Ports.API, "api", s.apiPortRoutes(mux), nil); err != nil {
			return err
		}
	}
	if cfg.Ports.WebSocket > 0 {
		if err := s.serveHTTP(cfg.Ports.WebSocket, "websocket", http.HandlerFunc(s.serveWebSocketPort), nil); err != nil {
			return err
		}
	}
	return nil
}

func (s *Server) recoverer(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				if rec == http.ErrAbortHandler {
					panic(rec)
				}
				s.log.Error("http handler panic", "path", r.URL.Path, "err", rec, "stack", string(debug.Stack()))
				http.Error(w, "internal error", http.StatusInternalServerError)
			}
		}()
		w.Header().Set("X-Content-Type-Options", "nosniff")
		start := time.Now()
		used := &requestMemory{held: memory.Reading.Hold(true, endRequest(w))}
		defer used.held.Close()
		rec := &statusRecorder{ResponseWriter: w, memory: used}
		ri := &reqInfo{memory: used}
		r = r.WithContext(context.WithValue(r.Context(), keyReqInfo, ri))
		if r.Body != nil && r.Body != http.NoBody {
			r.Body = &measuredBody{ReadCloser: r.Body, memory: used}
		}
		if s.webPolicy(rec, r) {
			h.ServeHTTP(rec, r)
		}
		if ri.id != nil {
			r = r.WithContext(context.WithValue(r.Context(), keyIdentity, ri.id))
		}
		s.logAccess(r, rec, start)
		s.audit(r, ri.id, max(rec.status, 200))
		if used.isIncomplete(rec.status) {
			// Ending the connection is the only way to tell the client that the answer is not complete.
			panic(http.ErrAbortHandler)
		}
	})
}

func listenerName(r *http.Request) string {
	if v, ok := r.Context().Value(keyListener).(string); ok {
		return v
	}
	return ""
}

func (s *Server) resolveIdentity(r *http.Request) (*Identity, *Session, error) {
	if r.TLS != nil && len(r.TLS.PeerCertificates) > 0 && len(r.TLS.VerifiedChains) > 0 {
		id, err := s.identityFromCert(r.TLS.PeerCertificates[0])
		return id, nil, err
	}
	ip := requestIP(r)
	if h := r.Header.Get("Authorization"); h != "" {
		scheme, cred, _ := strings.Cut(h, " ")
		cred = strings.TrimSpace(cred)
		switch strings.ToLower(scheme) {
		case "bearer":
			if s.isControlToken(cred, r) {
				return s.controlIdentity(), nil, nil
			}
			if s.isMissionToken(cred) {
				break
			}
			id, err := s.tokenIdentity(ip, cred)
			return id, nil, err
		case "basic":
			if u, p, ok := r.BasicAuth(); ok {
				id, err := s.dir.CheckPassword(ip, u, p)
				return id, nil, err
			}
			return nil, nil, errors.New("malformed basic authorization")
		}
	}
	if t := r.URL.Query().Get("token"); t != "" && strings.HasPrefix(r.URL.Path, "/api/") {
		id, err := s.dir.CheckToken(ip, t)
		return id, nil, err
	}
	if c, err := r.Cookie(sessionCookie); err == nil && c.Value != "" {
		if sess, ok := s.dir.SessionFor(c.Value); ok {
			id, err := s.dir.Identity(sess.User, "session")
			if err != nil {
				return nil, nil, err
			}
			return id, sess, nil
		}
	}
	return nil, nil, nil
}

// tokenIdentity is who a token stands for, which comes from a sign-in here, from the company's sign-in service or from the list of API tokens.
func (s *Server) tokenIdentity(ip, token string) (*Identity, error) {
	if c, err := s.parseOAuthToken(token); err == nil {
		return s.oauthIdentity(c)
	}
	if looksLikeJWT(token) && s.Config().OAuth.usable() {
		return s.oidcIdentity(token)
	}
	return s.dir.CheckToken(ip, token)
}

func identityOf(r *http.Request) *Identity {
	if id, ok := r.Context().Value(keyIdentity).(*Identity); ok {
		return id
	}
	return nil
}

func sessionOf(r *http.Request) *Session {
	if s, ok := r.Context().Value(keySession).(*Session); ok {
		return s
	}
	return nil
}

func deny(w http.ResponseWriter, r *http.Request, msg string) {
	if r.Header.Get("X-Requested-With") != "" {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": msg})
		return
	}
	challenge(w, msg)
}

func challenge(w http.ResponseWriter, msg string) {
	w.Header().Set("WWW-Authenticate", `Basic realm="GolangTAKServer", charset="UTF-8"`)
	writeText(w, http.StatusUnauthorized, msg)
}

const crossSiteMessage = "this request came from another website; add that site to the allowed origins in the web settings if you trust it"

func changesData(r *http.Request) bool {
	return r.Method != http.MethodGet && r.Method != http.MethodHead && r.Method != http.MethodOptions
}

// usesToken reports whether a request signs in with a token, which a browser never adds by itself.
func usesToken(r *http.Request) bool {
	if r.TLS != nil && len(r.TLS.VerifiedChains) > 0 {
		return false
	}
	scheme, _, _ := strings.Cut(r.Header.Get("Authorization"), " ")
	return strings.EqualFold(scheme, "bearer") || (scheme == "" && r.URL.Query().Get("token") != "")
}

// fromAnotherSite reports whether a browser says a website other than this server or an allowed one made the request.
func (s *Server) fromAnotherSite(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	switch r.Header.Get("Sec-Fetch-Site") {
	case "same-origin", "none":
		return false
	case "":
		if origin == "" {
			return false
		}
		if u, err := url.Parse(origin); err == nil && u.Host != "" && strings.EqualFold(u.Host, r.Host) {
			return false
		}
	}
	web := s.Config().Web
	named := slices.DeleteFunc(slices.Clone(web.CORSOrigins), func(allowed string) bool { return allowed == "*" && !web.CORSCredentials })
	return !originAllowed(named, origin)
}

const secondStepMessage = "this account uses two-step sign-in; sign in on the dashboard with the second step"

type access int

const (
	accessAny access = iota
	accessMarti
	accessUser
	accessFull
	accessAdmin
)

func (s *Server) guard(level access, h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, sess, err := s.resolveIdentity(r)
		if err != nil {
			if errors.Is(err, ErrThrottled) {
				writeText(w, http.StatusTooManyRequests, err.Error())
				return
			}
			s.log.Warn("http sign-in failed", "remote", requestIP(r), "path", r.URL.Path, "err", err)
			deny(w, r, "sign in with your user name and password")
			return
		}
		if id == nil && level <= accessMarti && s.Config().AllowAnonymous {
			id = s.dir.Anonymous()
		}
		switch level {
		case accessMarti:
			if id == nil {
				deny(w, r, "sign in with your user name and password")
				return
			}
		case accessUser:
			if id == nil || id.Anon {
				deny(w, r, "sign in with your user name and password")
				return
			}
		case accessFull:
			if id == nil || id.Anon {
				deny(w, r, "sign in with your user name and password")
				return
			}
			if id.PasswordOnly {
				writeJSON(w, http.StatusForbidden, map[string]string{"error": secondStepMessage})
				return
			}
		case accessAdmin:
			if id == nil || id.Anon {
				deny(w, r, "sign in as an administrator")
				return
			}
			if !id.Admin {
				writeJSON(w, http.StatusForbidden, map[string]string{"error": "administrator access required"})
				return
			}
		}
		if id != nil && !id.Anon && !usesToken(r) && (changesData(r) || websocket.IsUpgrade(r)) && s.fromAnotherSite(r) {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": crossSiteMessage})
			return
		}
		if sess != nil && changesData(r) {
			tok := r.Header.Get("X-CSRF-Token")
			if subtle.ConstantTimeCompare([]byte(tok), []byte(sess.CSRF)) != 1 {
				writeJSON(w, http.StatusForbidden, map[string]string{"error": "missing or invalid CSRF token"})
				return
			}
		}
		ctx := r.Context()
		if id != nil {
			ctx = context.WithValue(ctx, keyIdentity, id)
			if ri, ok := ctx.Value(keyReqInfo).(*reqInfo); ok {
				ri.id = id
				if !id.Anon {
					ri.memory.held.SignedIn()
					keepConnection(r)
				}
			}
		}
		if sess != nil {
			ctx = context.WithValue(ctx, keySession, sess)
		}
		h(w, r.WithContext(ctx))
	}
}

func (s *Server) baseURL(r *http.Request) string {
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	host := r.Host
	if host == "" {
		cfg := s.Config()
		port := cfg.Ports.HTTP
		if r.TLS != nil {
			port = cfg.Ports.HTTPS
		}
		host = net.JoinHostPort(cfg.Address, strconv.Itoa(port))
	}
	if listenerName(r) == "enroll" {
		cfg := s.Config()
		if h, _, err := net.SplitHostPort(host); err == nil {
			host = net.JoinHostPort(h, strconv.Itoa(cfg.Ports.HTTPS))
		} else {
			host = net.JoinHostPort(host, strconv.Itoa(cfg.Ports.HTTPS))
		}
	}
	return scheme + "://" + host
}

func (s *Server) hostOf(r *http.Request) string {
	host := r.Host
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.Trim(host, "[]")
	if host == "" {
		host = s.Config().Address
	}
	return host
}

func martiEnvelope(typ string, data any) map[string]any {
	return map[string]any{"version": "3", "type": typ, "data": data, "messages": []string{}, "nodeId": ""}
}

func (s *Server) envelope(typ string, data any) map[string]any {
	e := martiEnvelope(typ, data)
	e["nodeId"] = s.Config().NodeID
	return e
}
