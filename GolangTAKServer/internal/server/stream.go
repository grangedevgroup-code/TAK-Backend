package server

import (
	"bufio"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/cot"
	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/guard"
	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/memory"
	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/pki"
	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/quic"
	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/slowlink"
	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/takproto"
	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/xmltree"
)

const (
	authTimeout = 30 * time.Second

	// Accuracy written into protocol negotiation events, which carry no real position.
	noFixAccuracy = 999999
)

type clientState struct {
}

func (s *Server) streamTLSConfig(requireCert bool) *tls.Config {
	auth := tls.VerifyClientCertIfGiven
	if requireCert {
		auth = tls.RequireAndVerifyClientCert
	}
	build := func() *tls.Config {
		return s.tuneTLS(&tls.Config{
			MinVersion: tls.VersionTLS12,
			ClientAuth: auth,
			ClientCAs:  s.pki.ClientPool(),
			GetCertificate: func(*tls.ClientHelloInfo) (*tls.Certificate, error) {
				return s.pki.ServerCert(), nil
			},
			VerifyConnection: func(cs tls.ConnectionState) error {
				if len(cs.PeerCertificates) > 0 && s.dir.IsRevoked(pki.SerialHex(cs.PeerCertificates[0])) {
					return errCertRevoked
				}
				return s.revocationErr(cs.VerifiedChains)
			},
		})
	}
	cfg := build()
	cfg.GetConfigForClient = func(*tls.ClientHelloInfo) (*tls.Config, error) {
		if s.pki.external() == nil {
			return nil, nil
		}
		return build(), nil
	}
	return cfg
}

var errCertRevoked = errors.New("certificate has been revoked")

func (s *Server) identityFromCert(cert *x509.Certificate) (*Identity, error) {
	// The handshake checks this too, but a connection may stay open long after it.
	if s.dir.IsRevoked(pki.SerialHex(cert)) {
		return nil, errCertRevoked
	}
	cn := cert.Subject.CommonName
	if cn == SelfTestUser {
		id := s.dir.Anonymous()
		id.Name, id.Via, id.Anon, id.Cert = SelfTestUser, "cert", false, cert
		return id, nil
	}
	if cn == "" {
		return nil, errors.New("certificate has no common name")
	}
	if !ValidUserName(cn) {
		id := s.dir.Anonymous()
		id.Name, id.Via, id.Anon, id.Cert = cn, "cert", false, cert
		return id, nil
	}
	if _, ok := s.dir.User(cn); !ok {
		if err := s.dir.EnsureExternalUser(cn); err != nil {
			return nil, fmt.Errorf("no account for the certificate's name %q: %w", cn, err)
		}
	}
	id, err := s.dir.Identity(cn, viaCert)
	if err != nil {
		return nil, err
	}
	id.Cert = cert
	if s.certSkippedSecondStep(cn, cert) {
		id.requireSecondStep()
	}
	return id, nil
}

// certStillCounts returns an error once the certificate behind an open connection is revoked or its account is closed.
func (s *Server) certStillCounts(id *Identity) error {
	if s.dir.IsRevoked(pki.SerialHex(id.Cert)) {
		return errCertRevoked
	}
	if id.Name == SelfTestUser || !ValidUserName(id.Name) {
		return nil
	}
	_, err := s.dir.Identity(id.Name, viaCert)
	return err
}

// certSkippedSecondStep reports whether an account with two-step sign-in got this certificate for its password alone.
func (s *Server) certSkippedSecondStep(user string, cert *x509.Certificate) bool {
	u, ok := s.dir.User(user)
	if !ok || u.TwoFactor == "" {
		return false
	}
	serial := pki.SerialHex(cert)
	return slices.ContainsFunc(u.Certs, func(c CertRecord) bool { return c.PasswordOnly && c.Serial == serial })
}

func (s *Server) acceptLoop(ln net.Listener, kind string, tlsCfg *tls.Config) {
	defer s.wg.Done()
	var delay time.Duration
	for {
		conn, err := ln.Accept()
		if err != nil {
			if s.stopping(err) {
				return
			}
			if delay == 0 {
				delay = 5 * time.Millisecond
			} else if delay < time.Second {
				delay *= 2
			}
			time.Sleep(delay)
			continue
		}
		delay = 0
		if tlsCfg != nil {
			conn = tls.Server(conn, tlsCfg)
		}
		go s.serveStream(conn, kind)
	}
}

func (s *Server) serveStream(conn net.Conn, kind string) {
	s.serveStreamInput(conn, kind, nil, nil)
}

func (s *Server) serveStreamInput(conn net.Conn, kind string, in *InputConfig, ist *inputStats) {
	defer func() {
		if r := recover(); r != nil {
			s.log.Error("stream handler panic", "err", r, "stack", string(debug.Stack()))
			conn.Close()
		}
	}()
	cfg := s.Config()
	remote := conn.RemoteAddr().String()
	ip := remoteIP(remote)
	if !s.hub.allowConnect(ip) {
		s.log.Warn("connection refused: too many new connections from address", "remote", remote)
		conn.Close()
		return
	}
	if cfg.Limits.MaxPerIP > 0 && s.hub.CountFrom(ip) >= cfg.Limits.MaxPerIP {
		s.log.Warn("connection refused: too many connections from address", "remote", remote)
		conn.Close()
		return
	}
	var id *Identity
	var peer []*x509.Certificate
	if tc, ok := conn.(*tls.Conn); ok {
		tc.SetDeadline(time.Now().Add(tlsHandshakeTimeout))
		if err := tc.Handshake(); err != nil {
			s.log.Debug("tls handshake failed", "remote", remote, "err", err)
			conn.Close()
			return
		}
		tc.SetDeadline(time.Time{})
		peer = tc.ConnectionState().PeerCertificates
	} else if qs, ok := conn.(*quic.Stream); ok {
		peer = qs.ConnectionState().PeerCertificates
	}
	if len(peer) > 0 {
		var err error
		id, err = s.identityFromCert(peer[0])
		if err != nil {
			s.log.Warn("certificate rejected", "remote", remote, "cn", peer[0].Subject.CommonName, "err", err)
			conn.Close()
			return
		}
	}
	if id != nil && id.Link && id.Cert != nil {
		kind = KindPeer
	}
	if id != nil {
		guard.SignedIn(conn)
	}
	c := s.hub.NewClient(kind, remote, id)
	c.conn = conn
	if in != nil {
		c.input, c.istats = in, ist
		c.Name = in.Name
		s.applyLinkArea(c, in.Area)
		conn = countingConn{Conn: conn, st: ist}
	}
	if kind == KindPeer {
		c.Name = strings.TrimPrefix(id.Name, "link-")
	}
	c.onClose = func() { conn.Close() }
	c.reading = memory.Reading.Hold(id == nil, c.Close)
	defer c.reading.Close()
	st := &clientState{}
	if id != nil {
		c.authed.Store(true)
	} else if in != nil {
		if in.auth() == "anonymous" {
			for _, g := range in.FilterGroups {
				s.dir.EnsureGroup(g, "Input "+in.Name, false)
			}
			c.SetIdentity(s.inputIdentity(in))
			c.authed.Store(true)
		}
	} else if cfg.AllowAnonymous {
		c.SetIdentity(s.dir.Anonymous())
		c.authed.Store(true)
	}
	if !s.admit(c) {
		s.log.Warn("connection refused: client limit reached", "remote", remote)
		conn.Close()
		return
	}
	s.log.Info("client connected", c.LogAttrs()...)
	go s.streamWriter(c, conn)
	if cfg.Protobuf {
		c.Send(s.controlMessage(protocolAnnouncement(s.Version), true, false))
	}
	if c.authed.Load() {
		s.afterAuth(c)
	}
	authDeadline := time.Now().Add(authTimeout)
	idle := time.Duration(cfg.Limits.IdleTimeoutSec) * time.Second
	r := takproto.NewReader(conn, cfg.Limits.MaxMessageBytes)
	r.Memory = c.reading
	var readErr error
	for {
		deadline := time.Now().Add(idle)
		if !c.authed.Load() && authDeadline.Before(deadline) {
			deadline = authDeadline
		}
		conn.SetReadDeadline(deadline)
		f, err := r.Next()
		if err != nil {
			readErr = err
			break
		}
		if err := s.handleFrame(c, st, f); err != nil {
			readErr = err
			break
		}
	}
	s.hub.Remove(c)
	reason := "closed"
	if readErr != nil && readErr != io.EOF && !errors.Is(readErr, net.ErrClosed) {
		reason = readErr.Error()
	}
	if !c.authed.Load() {
		reason = "no authentication received"
	}
	s.log.Info("client disconnected", append(c.LogAttrs(), "reason", reason)...)
}

func (s *Server) afterAuth(c *Client) {
	cfg := s.Config()
	n := s.hub.Replay(c, cfg.Replay, cfg.Limits.ReplayLimit)
	s.sendRepeated(c)
	if n > 0 {
		s.log.Debug("replayed cached events", "remote", c.Remote, "count", n)
	}
}

const (
	deviceWriteTimeout = 60 * time.Second
	// streamBufferBytes joins small messages that are sent one after another.
	streamBufferBytes = 16 << 10
)

// streamBuffers are shared, because most connections have nothing to send at any one time.
var streamBuffers = sync.Pool{New: func() any { return bufio.NewWriterSize(nil, streamBufferBytes) }}

func (s *Server) streamWriter(c *Client, conn net.Conn) {
	for {
		select {
		case <-c.closed:
			return
		case <-c.out.Ready():
			if err := s.writeWaiting(c, conn); err != nil {
				c.Close()
				return
			}
		}
	}
}

// writeWaiting sends everything that waits for a device.
func (s *Server) writeWaiting(c *Client, conn net.Conn) error {
	bw := streamBuffers.Get().(*bufio.Writer)
	bw.Reset(slowlink.Writer{Conn: conn, Silence: deviceWriteTimeout})
	defer func() {
		bw.Reset(nil)
		streamBuffers.Put(bw)
	}()
	for m, ok := c.out.Next(); ok; m, ok = c.out.Next() {
		b := m.XML
		if !m.ForceXML && c.UseProto() {
			b = m.StreamFrame
		}
		n, err := bw.Write(b())
		if err != nil {
			return err
		}
		c.Sent()
		s.hub.Bytes.Add(uint64(n))
		if m.SwitchProto {
			if err := bw.Flush(); err != nil {
				return err
			}
			c.SetProto(true)
		}
	}
	return bw.Flush()
}

func (s *Server) handleFrame(c *Client, st *clientState, f takproto.Frame) error {
	if err := c.reading.HoldDocument(f.Data, xmltree.ParsedBytes(f.Data)); err != nil {
		return err
	}
	var e *cot.Event
	if f.Proto {
		msg, err := takproto.Unmarshal(f.Data)
		if err != nil {
			s.log.Debug("bad protobuf message", "remote", c.Remote, "err", err)
			return nil
		}
		if msg.Event == nil {
			return nil
		}
		e = msg.Event
	} else {
		n, err := xmltree.Parse(f.Data)
		if err != nil {
			s.log.Debug("bad xml message", "remote", c.Remote, "err", err)
			return nil
		}
		if n.Name == "auth" {
			return s.handleAuth(c, n)
		}
		e, err = cot.FromNode(n)
		if err != nil {
			s.log.Debug("bad cot event", "remote", c.Remote, "err", err)
			return nil
		}
	}
	c.touch()
	return s.handleEvent(c, st, e)
}

func (s *Server) handleAuth(c *Client, n *xmltree.Node) error {
	ac := n.Child("cot")
	if ac == nil {
		return nil
	}
	user, pass := ac.Attr("username"), ac.Attr("password")
	if c.authed.Load() {
		if id := c.Identity(); id != nil && !id.Anon {
			return nil
		}
		if user == "" {
			return nil
		}
	}
	var id *Identity
	var err error
	if looksLikeJWT(pass) {
		id, err = s.jwtIdentity(pass)
	}
	if id == nil {
		id, err = s.dir.CheckPassword(remoteIP(c.Remote), user, pass)
	}
	if err != nil {
		s.log.Warn("stream sign-in failed", "remote", c.Remote, "user", user, "err", err)
		time.Sleep(time.Second)
		return errors.New("authentication failed")
	}
	wasAuthed := c.authed.Load()
	if err := s.signIn(c, id); err != nil {
		return err
	}
	c.reading.SignedIn()
	guard.SignedIn(c.conn)
	c.authed.Store(true)
	s.log.Info("client signed in", c.LogAttrs()...)
	if !wasAuthed {
		s.afterAuth(c)
	}
	return nil
}

func (s *Server) controlMessage(e *cot.Event, forceXML, switchProto bool) *Message {
	m := NewMessage(e, nil, nil)
	m.ForceXML = forceXML
	m.SwitchProto = switchProto
	m.NoReplay = true
	return m
}

func protocolAnnouncement(version string) *cot.Event {
	e := cot.New(cot.NewUID(), "t-x-takp-v", "m-g", time.Minute)
	e.Point.Hae, e.Point.Ce, e.Point.Le = 0, noFixAccuracy, noFixAccuracy
	tc := e.Detail.AddNew("TakControl")
	tc.AddNew("TakProtocolSupport", "version", "1")
	tc.AddNew("TakServerVersionInfo", "serverVersion", "GolangTAKServer "+version, "apiVersion", "3")
	return e
}

func protocolResponse(uid string, ok bool) *cot.Event {
	e := cot.New(uid, "t-x-takp-r", "m-g", time.Minute)
	e.Point.Hae, e.Point.Ce, e.Point.Le = 0, noFixAccuracy, noFixAccuracy
	e.Detail.AddNew("TakControl").AddNew("TakResponse", "status", strconv.FormatBool(ok))
	return e
}

func pongEvent() *cot.Event {
	e := cot.New("takPong", "t-x-c-t-r", "h-g-i-g-o", cot.ControlStale)
	e.Point.Hae = 0
	return e
}

var consumedTypes = map[string]bool{
	"t-b": true, "t-b-a": true, "t-b-c": true, "t-b-q": true, "t-x-c-t-r": true, "t-x-takp-v": true, "t-x-takp-r": true,
}

func (s *Server) handleEvent(c *Client, st *clientState, e *cot.Event) error {
	switch e.Type {
	case "t-x-c-t":
		c.Send(NewMessage(pongEvent(), nil, nil))
		return nil
	case "t-x-takp-q":
		version := ""
		if r := e.D("TakControl", "TakRequest"); r != nil {
			version = r.Attr("version")
		}
		ok := s.Config().Protobuf && version == "1"
		c.Send(s.controlMessage(protocolResponse(e.UID, ok), true, ok))
		if ok {
			s.log.Debug("client switched to TAK protocol 1", "remote", c.Remote)
		}
		return nil
	case "t-x-c-f":
		g, err := readGeoFilter(e.D("subscription", "geospatialFilter"))
		if err != nil {
			s.log.Warn("ignored an area filter", "remote", c.Remote, "err", err)
			return nil
		}
		if len(g.boxes) == 0 {
			g = nil
		}
		c.geo.Store(g)
		return nil
	case "t-x-c-m":
		if stats := e.D("stats"); stats != nil {
			m := map[string]string{}
			for _, a := range stats.Attrs {
				m[a.Name] = a.Value
			}
			c.mu.Lock()
			c.metrics = m
			if b := m["battery"]; b != "" {
				c.info.Battery = b
			}
			c.mu.Unlock()
		}
		return nil
	case "t-x-c-i-e":
		c.incognito.Store(true)
		return nil
	case "t-x-c-i-d":
		c.incognito.Store(false)
		return nil
	}
	if consumedTypes[e.Type] {
		return nil
	}
	if !c.authed.Load() {
		return nil
	}
	if e.FlowTag(s.FlowKey()) != "" {
		return nil
	}
	if c.incognito.Load() && !e.IsControl() && len(e.Dests()) == 0 {
		return nil
	}
	m := NewMessage(e, c, c.InMask())
	s.hub.Identify(c, m)
	if !s.hub.allowRead(c, m) {
		return nil
	}
	if c.input != nil {
		if c.istats != nil {
			c.istats.messages.Add(1)
		}
		m.NoHistory = c.input.NoArchive
		if c.input.ArchiveOnly {
			s.archiveOnly(c, m)
			return nil
		}
	}
	s.hub.Publish(m)
	return nil
}

func (s *Server) FlowKey() string { return flowKeyOf(s.Config().NodeID) }

func flowKeyOf(node string) string { return "GolangTAKServer-" + node }
