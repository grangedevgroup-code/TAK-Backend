package server

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/grpcx"
	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/guard"
	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/memory"
	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/takproto"
)

const (
	rolQueue          = 256
	fedHealthInterval = 30 * time.Second
)

const figService = "/com.atakmap.FederatedChannel/"

type fig2Session struct {
	key      string
	name     string
	remote   string
	c        *Client
	allowed  []string
	refs     int
	since    time.Time
	groups   []string
	evCancel context.CancelFunc
	rolOut   *memory.Queue[*memory.Packet]
	done     chan struct{}
	node     string
}

type fig2Server struct {
	s        *Server
	mu       sync.Mutex
	sessions map[string]*fig2Session
}

// announcePackage sends a file share as a mission package announcement when the federate takes those.
// It reports whether the file share needs no plain event as well.
func (s *Server) announcePackage(c *Client, m *Message, rolStream *grpcx.ClientStream) (bool, error) {
	rol, ok, fallback := s.packageAnnounceROL(c, m)
	if ok {
		return true, rolStream.Send(takproto.MarshalROL(rol))
	}
	return !fallback, nil
}

func (s *Server) figIdentity() takproto.Identity {
	cfg := s.Config()
	return takproto.Identity{
		Name:     cfg.Name,
		UID:      cfg.NodeID,
		Type:     takproto.ConnFederationTakServer,
		ServerID: cfg.NodeID,
	}
}

func (s *Server) figVersion() *takproto.ServerVersion {
	return &takproto.ServerVersion{Major: 5, Minor: 4, Patch: 0, Branch: "golangtakserver", Variant: s.Version}
}

func (s *Server) startFederationV2() error {
	cfg := s.Config()
	if !cfg.Federation.Enabled || cfg.Ports.FederationV2 <= 0 {
		return nil
	}
	ln, err := s.listenTCP(cfg.Ports.FederationV2)
	if err != nil {
		return err
	}
	base := &tls.Config{
		MinVersion: tls.VersionTLS12,
		ClientAuth: tls.RequireAndVerifyClientCert,
		NextProtos: []string{"h2"},
		GetCertificate: func(*tls.ClientHelloInfo) (*tls.Certificate, error) {
			return s.pki.ServerCert(), nil
		},
		VerifyConnection: s.verifyFederate,
	}
	base.GetConfigForClient = func(*tls.ClientHelloInfo) (*tls.Config, error) {
		c := base.Clone()
		c.GetConfigForClient = nil
		c.ClientCAs = s.federationTrust()
		return c, nil
	}
	fs := &fig2Server{s: s, sessions: map[string]*fig2Session{}}
	s.fig2 = fs
	hs := &http.Server{
		Handler:           http.HandlerFunc(fs.serve),
		ReadHeaderTimeout: 20 * time.Second,
		MaxHeaderBytes:    maxHTTP2PartBytes,
		HTTP2:             &http.HTTP2Config{MaxReadFrameSize: maxHTTP2PartBytes},
		ErrorLog:          log.New(io.Discard, "", 0),
		BaseContext:       func(net.Listener) context.Context { return s.ctx },
		ConnContext:       withConnection,
	}
	guard.CountHeaders(hs)
	s.lmu.Lock()
	s.https = append(s.https, hs)
	s.lmu.Unlock()
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		hs.Serve(tls.NewListener(ln, base))
	}()
	s.log.Info("federation v2 listening", "port", cfg.Ports.FederationV2)
	return nil
}

func (f *fig2Server) acquire(r *http.Request) (*fig2Session, error) {
	if listenerName(r) == "fedtoken" && bearerOf(r) != "" {
		return f.tokenSession(r)
	}
	if r.TLS == nil || len(r.TLS.PeerCertificates) == 0 {
		return nil, grpcx.Errorf(grpcx.Unauthenticated, "a client certificate is required")
	}
	keepConnection(r)
	cert := r.TLS.PeerCertificates[0]
	sum := sha256.Sum256(cert.Raw)
	key := hex.EncodeToString(sum[:])
	name := cert.Subject.CommonName
	if cert.Issuer.CommonName != "" {
		name += " (" + cert.Issuer.CommonName + ")"
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if ss, ok := f.sessions[key]; ok {
		ss.refs++
		return ss, nil
	}
	pol := f.s.fedPolicyFor(certFingerprint(cert), name, chainCAFingerprint(r.TLS.VerifiedChains), nil)
	if pol.disabled || f.s.hubDenies(pol, name) {
		return nil, grpcx.Errorf(grpcx.PermissionDenied, "this federate is disabled")
	}
	pol.certs = r.TLS.PeerCertificates
	allowed := pol.out
	c := f.s.fedClient(KindFederation, name, r.RemoteAddr, pol)
	f.s.hub.Add(c)
	f.s.noteFederate(pol, r.RemoteAddr, "v2", "inbound", cert, true)
	ss := &fig2Session{
		key:     key,
		name:    name,
		remote:  r.RemoteAddr,
		c:       c,
		allowed: allowed,
		refs:    1,
		since:   time.Now(),
		rolOut:  memory.NewQueue[*memory.Packet](memory.Waiting, rolQueue),
		done:    make(chan struct{}),
	}
	f.sessions[key] = ss
	f.s.fed.add(&fedConn{c: c, name: name, dir: "inbound", since: ss.since, version: "v2"})
	f.s.log.Info(
		"federate connected",
		"federate",
		name,
		"direction",
		"inbound",
		"version",
		"v2",
		"remote",
		r.RemoteAddr,
	)
	return ss, nil
}

func (f *fig2Server) release(ss *fig2Session) {
	f.mu.Lock()
	ss.refs--
	last := ss.refs <= 0
	if last {
		delete(f.sessions, ss.key)
	}
	f.mu.Unlock()
	if last {
		close(ss.done)
		ss.rolOut.Close()
		f.s.noteFederate(ss.c.fedPol(), ss.remote, "v2", "inbound", nil, false)
		f.s.fed.remove(ss.c)
		f.s.hub.Remove(ss.c)
		f.s.log.Info("federate disconnected", "federate", ss.name, "version", "v2")
	}
}

func (f *fig2Server) sessionsList() []*fig2Session {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]*fig2Session, 0, len(f.sessions))
	for _, ss := range f.sessions {
		out = append(out, ss)
	}
	return out
}

func (f *fig2Server) serve(w http.ResponseWriter, r *http.Request) {
	if !grpcx.IsGRPC(r) || r.Method != http.MethodPost || !strings.HasPrefix(r.URL.Path, figService) {
		http.Error(w, "this port only accepts TAK federation v2 (gRPC) connections", http.StatusUnsupportedMediaType)
		return
	}
	stream := grpcx.NewServerStream(w, r, f.s.Config().Limits.MaxMessageBytes)
	stream.Memory = memory.Reading.Hold(false, endRequest(w))
	defer stream.Memory.Close()
	method := strings.TrimPrefix(r.URL.Path, figService)
	switch method {
	case "getIdentity":
		stream.Recv()
		err := stream.Send(takproto.MarshalIdentity(f.s.figIdentity()))
		stream.Finish(err)
		return
	case "Getx509Identity":
		stream.Recv()
		cert := f.s.pki.ServerCert()
		var der []byte
		if cert != nil && len(cert.Certificate) > 0 {
			der = cert.Certificate[0]
		}
		stream.Finish(stream.Send(takproto.MarshalBlob(takproto.Blob{Type: takproto.BlobOther, Data: der})))
		return
	case "GetAuthTokenByX509":
		f.issueTokenByX509(stream, r)
		return
	}
	ss, err := f.acquire(r)
	if err != nil {
		stream.Finish(err)
		return
	}
	defer f.release(ss)
	switch method {
	case "HealthCheck":
		stream.Recv()
		stream.Finish(stream.Send(takproto.MarshalHealth(takproto.HealthServing)))
	case "SendOneEvent":
		msg, err := stream.Recv()
		if err != nil {
			stream.Finish(grpcx.Errorf(grpcx.InvalidArgument, "%v", err))
			return
		}
		f.inbound(ss, msg)
		stream.Finish(stream.Send(nil))
	case "ServerEventStream":
		for {
			msg, err := stream.Recv()
			if err != nil {
				if err == io.EOF {
					stream.Send(
						takproto.MarshalSubscription(
							takproto.Subscription{Identity: f.s.figIdentity(), ServerVersion: f.s.figVersion()},
						),
					)
					stream.Finish(nil)
				} else {
					stream.Finish(grpcx.Errorf(grpcx.Canceled, "%v", err))
				}
				return
			}
			f.inbound(ss, msg)
		}
	case "ClientEventStream":
		f.noteNode(ss, stream)
		stream.Finish(f.streamEvents(stream, ss))
	case "ServerFederateGroupsStream":
		stream.Recv()
		if err := stream.Send(takproto.MarshalFederateGroups(takproto.FederateGroups{Groups: ss.allowed})); err != nil {
			stream.Finish(err)
			return
		}
		<-stream.Context().Done()
		stream.Finish(nil)
	case "ClientFederateGroupsStream":
		for {
			msg, err := stream.Recv()
			if err != nil {
				if err == io.EOF {
					stream.Send(takproto.MarshalSubscription(takproto.Subscription{Identity: f.s.figIdentity()}))
				}
				stream.Finish(nil)
				return
			}
			if g, err := takproto.UnmarshalFederateGroups(msg); err == nil && len(g.Groups) > 0 {
				f.mu.Lock()
				ss.groups = g.Groups
				f.mu.Unlock()
				f.s.noteRemoteGroups(ss.c.fedPol(), g.Groups)
			}
		}
	case "ClientROLStream":
		f.noteNode(ss, stream)
		go f.s.rolSnapshot(stream.Context(), f.target(ss))
		for {
			select {
			case <-stream.Context().Done():
				stream.Finish(nil)
				return
			case <-ss.rolOut.Ready():
				rol, ok := ss.rolOut.Next()
				if !ok {
					continue
				}
				if err := stream.Send(rol.Data); err != nil {
					stream.Finish(err)
					return
				}
			}
		}
	case "ServerROLStream":
		for {
			msg, err := stream.Recv()
			if err != nil {
				if err == io.EOF {
					stream.Send(takproto.MarshalSubscription(takproto.Subscription{Identity: f.s.figIdentity()}))
				}
				stream.Finish(nil)
				return
			}
			if rol, err := takproto.UnmarshalROL(msg); err == nil {
				f.s.handleROL(ss.c, rol, f.nodeOf(ss))
			}
		}
	case "BinaryMessageStream":
		for {
			if _, err := stream.Recv(); err != nil {
				if err == io.EOF {
					stream.Send(nil)
				}
				stream.Finish(nil)
				return
			}
		}
	case "SendOneBlob":
		stream.Recv()
		stream.Finish(stream.Send(nil))
	default:
		stream.Finish(grpcx.Errorf(grpcx.Unimplemented, "unknown method %s", method))
	}
}

func (f *fig2Server) noteNode(ss *fig2Session, st *grpcx.ServerStream) {
	msg, err := st.Recv()
	if err != nil {
		return
	}
	if sub, err := takproto.UnmarshalSubscription(msg); err == nil && sub.Identity.ServerID != "" {
		f.mu.Lock()
		ss.node = sub.Identity.ServerID
		f.mu.Unlock()
	}
}

func (f *fig2Server) nodeOf(ss *fig2Session) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return ss.node
}

func (f *fig2Server) target(ss *fig2Session) rolTarget {
	return rolTarget{c: ss.c, allowed: ss.allowed, out: ss.rolOut, done: ss.done, node: f.nodeOf(ss)}
}

func (f *fig2Server) inbound(ss *fig2Session, msg []byte) {
	ev, err := takproto.UnmarshalFed(msg)
	if err != nil {
		f.s.log.Debug("bad federated message", "federate", ss.name, "err", err)
		return
	}
	ss.c.touch()
	f.s.federatedIn(ss.c, ev)
}

func (f *fig2Server) streamEvents(st *grpcx.ServerStream, ss *fig2Session) error {
	ctx, cancel := context.WithCancel(st.Context())
	defer cancel()
	f.mu.Lock()
	if ss.evCancel != nil {
		ss.evCancel()
	}
	ss.evCancel = cancel
	f.mu.Unlock()
	send := func(ev takproto.FedEvent) error { return st.Send(takproto.MarshalFed(ev)) }
	if err := f.s.fedInitial(ss.c, ss.allowed, send); err != nil {
		return err
	}
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ss.c.closed:
			return grpcx.Errorf(grpcx.Unavailable, "federate closed")
		case <-ss.c.out.Ready():
			m, ok := ss.c.out.Next()
			if !ok {
				continue
			}
			if isFileShare(m.Event) && !m.fedReady {
				if rol, ok, fallback := f.s.packageAnnounceROL(ss.c, m); ok {
					if !ss.rolOut.Offer(memory.NewPacket(takproto.MarshalROL(rol))) {
						f.s.log.Warn("a data package was not federated because the partner reads too slowly", "federate", ss.name)
					}
					continue
				} else if !fallback {
					continue
				}
			}
			ev, ok := f.s.fedOutEvent(ss.c, m)
			if !ok {
				continue
			}
			if err := send(ev); err != nil {
				return err
			}
			ss.c.Sent()
		}
	}
}

type fig2Link struct {
	c       *Client
	allowed []string
	inOnly  bool
	rolOut  *memory.Queue[*memory.Packet]
	done    chan struct{}
	node    string
}

func (s *Server) connectFederationV2(ctx context.Context, l *peerLink, u *url.URL) error {
	host := u.Hostname()
	port := firstNonEmpty(u.Port(), "9001")
	tcfg := &tls.Config{
		MinVersion: tls.VersionTLS12,
		ServerName: host,
		RootCAs:    s.federationTrust(),
		NextProtos: []string{"h2"},
	}
	if l.cfg.CertFile != "" {
		cert, _, err := loadCertFile(l.cfg.CertFile, firstNonEmpty(l.cfg.CertPass, s.Config().Certificates.Password))
		if err != nil {
			return err
		}
		if cert != nil {
			tcfg.Certificates = []tls.Certificate{*cert}
		}
	} else if l.cfg.Token != "" && l.cfg.Token != "auto" {
		tcfg.GetClientCertificate = func(*tls.CertificateRequestInfo) (*tls.Certificate, error) {
			return &tls.Certificate{}, nil
		}
	} else {
		tcfg.GetClientCertificate = func(*tls.CertificateRequestInfo) (*tls.Certificate, error) {
			return s.pki.ServerCert(), nil
		}
	}
	if l.cfg.TrustFile != "" {
		pool, err := loadTrust(l.cfg.TrustFile, firstNonEmpty(l.cfg.CertPass, s.Config().Certificates.Password))
		if err != nil {
			return err
		}
		tcfg.RootCAs = pool
	}
	if l.cfg.Insecure {
		tcfg.InsecureSkipVerify = true // #nosec G402
	}
	var peerState atomic.Pointer[tls.ConnectionState]
	tcfg.VerifyConnection = func(cs tls.ConnectionState) error {
		peerState.Store(&cs)
		return s.revocationErr(cs.VerifiedChains)
	}
	tr := &http.Transport{
		TLSClientConfig:     tcfg,
		ForceAttemptHTTP2:   true,
		DialContext:         (&net.Dialer{Timeout: 15 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		TLSHandshakeTimeout: 20 * time.Second,
		IdleConnTimeout:     90 * time.Second,
	}
	defer tr.CloseIdleConnections()
	httpClient := &http.Client{Transport: tr}
	base := "https://" + net.JoinHostPort(host, port)
	max := s.Config().Limits.MaxMessageBytes

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var hdr http.Header
	if tok := l.cfg.Token; tok != "" {
		if tok == "auto" {
			cert := s.pki.ServerCert()
			if l.cfg.CertFile != "" && len(tcfg.Certificates) > 0 {
				cert = &tcfg.Certificates[0]
			}
			if cert == nil || len(cert.Certificate) == 0 {
				return errors.New("no certificate to request a federation token with")
			}
			tctx, tcancel := context.WithTimeout(ctx, remoteCallTimeout)
			msg, err := grpcx.Unary(
				tctx,
				httpClient,
				base,
				figService+"GetAuthTokenByX509",
				nil,
				takproto.MarshalBlob(takproto.Blob{Type: takproto.BlobOther, Data: cert.Certificate[0]}),
				max,
			)
			tcancel()
			if err != nil {
				return fmt.Errorf("the federation server did not issue a token: %w", err)
			}
			if tok, err = takproto.UnmarshalToken(msg); err != nil || tok == "" {
				return errors.New("the federation server returned an empty token")
			}
		}
		hdr = http.Header{"Authorization": {"Bearer " + tok}}
	}
	hctx, hcancel := context.WithTimeout(ctx, remoteCallTimeout)
	healthMsg, err := grpcx.Unary(
		hctx,
		httpClient,
		base,
		figService+"HealthCheck",
		hdr,
		takproto.MarshalHealth(takproto.HealthServing),
		max,
	)
	hcancel()
	if err != nil {
		return fmt.Errorf("federation v2 handshake failed: %w", err)
	}
	if st, _ := takproto.UnmarshalHealth(healthMsg); st != takproto.HealthServing {
		return fmt.Errorf("the federation server reports it is not serving (status %d)", st)
	}

	remoteNode := ""
	ictx, icancel := context.WithTimeout(ctx, remoteCallTimeout)
	if msg, err := grpcx.Unary(ictx, httpClient, base, figService+"getIdentity", hdr, nil, max); err == nil {
		if id, err := takproto.UnmarshalIdentity(msg); err == nil {
			remoteNode = id.ServerID
		}
	}
	icancel()

	cfg := s.Config()
	var peerCert *x509.Certificate
	caFP := ""
	if v := peerState.Load(); v != nil {
		if len(v.PeerCertificates) > 0 {
			peerCert = v.PeerCertificates[0]
		}
		caFP = chainCAFingerprint(v.VerifiedChains)
	}
	pol := s.fedPolicyFor(certFingerprint(peerCert), l.cfg.Name, caFP, l.cfg.Groups)
	pol.name = l.cfg.Name
	pol.outbound = true
	if pol.disabled {
		return errors.New("this federate is disabled")
	}
	allowed := pol.out
	c := s.fedClient(KindFederation, l.cfg.Name, net.JoinHostPort(host, port), pol)
	s.noteFederate(pol, net.JoinHostPort(host, port), "v2", "outbound", peerCert, true)
	defer s.noteFederate(pol, net.JoinHostPort(host, port), "v2", "outbound", peerCert, false)
	if strings.EqualFold(l.cfg.Direction, "in") {
		c.filter = func(*Message) bool { return false }
	}
	s.applyLinkArea(c, l.cfg.Area)
	s.hub.Add(c)
	link := &fig2Link{
		c:       c,
		allowed: allowed,
		inOnly:  strings.EqualFold(l.cfg.Direction, "in"),
		rolOut:  memory.NewQueue[*memory.Packet](memory.Waiting, rolQueue),
		done:    make(chan struct{}),
		node:    remoteNode,
	}
	s.fig2Out.Store(l, link)
	s.fed.add(&fedConn{c: c, name: l.cfg.Name, dir: "outbound", since: time.Now(), version: "v2"})
	l.mu.Lock()
	l.client = c
	l.mu.Unlock()
	defer func() {
		close(link.done)
		link.rolOut.Close()
		s.fig2Out.Delete(l)
		s.fed.remove(c)
		s.hub.Remove(c)
		l.mu.Lock()
		l.client = nil
		l.mu.Unlock()
	}()
	l.set("connected", "")
	s.log.Info("federation link connected", "federate", l.cfg.Name, "version", "v2", "remote", base)

	sub := takproto.MarshalSubscription(
		takproto.Subscription{
			Identity: takproto.Identity{
				Name:     cfg.Name,
				UID:      cfg.NodeID,
				Type:     takproto.ConnFederationTakClient,
				ServerID: cfg.NodeID,
			},
			ServerVersion: s.figVersion(),
		},
	)
	errc := make(chan error, 8)
	fail := func(err error) {
		select {
		case errc <- err:
		default:
		}
	}
	open := func(method string) (*grpcx.ClientStream, error) {
		cs, err := grpcx.Open(ctx, httpClient, base, figService+method, hdr, max)
		if err == nil {
			cs.Memory = memory.Reading.Hold(false, cs.Close)
		}
		return cs, err
	}
	serverStream := func(method string, handle func([]byte)) error {
		cs, err := open(method)
		if err != nil {
			return err
		}
		if err := cs.Send(sub); err != nil {
			cs.Close()
			return err
		}
		cs.CloseSend()
		go func() {
			defer cs.Close()
			for {
				msg, err := cs.Recv()
				if err != nil {
					if err == io.EOF {
						err = fmt.Errorf("%s ended", method)
					}
					fail(err)
					return
				}
				handle(msg)
			}
		}()
		return nil
	}

	if err := serverStream("ServerFederateGroupsStream", func([]byte) {}); err != nil {
		return err
	}
	groupsOut, err := open("ClientFederateGroupsStream")
	if err != nil {
		return err
	}
	defer groupsOut.Close()
	if err := groupsOut.Send(takproto.MarshalFederateGroups(takproto.FederateGroups{Groups: allowed})); err != nil {
		return err
	}
	if err := serverStream("ClientEventStream", func(msg []byte) {
		ev, err := takproto.UnmarshalFed(msg)
		if err != nil {
			return
		}
		c.touch()
		s.federatedIn(c, ev)
	}); err != nil {
		return err
	}
	if err := serverStream("ClientROLStream", func(msg []byte) {
		if rol, err := takproto.UnmarshalROL(msg); err == nil {
			s.handleROL(c, rol, remoteNode)
		}
	}); err != nil {
		return err
	}
	events, err := open("ServerEventStream")
	if err != nil {
		return err
	}
	defer events.Close()
	rolStream, err := open("ServerROLStream")
	if err != nil {
		return err
	}
	defer rolStream.Close()

	if !link.inOnly {
		go s.rolSnapshot(ctx, rolTarget{c: c, allowed: allowed, out: link.rolOut, done: link.done, node: remoteNode})
	}
	go func() {
		send := func(ev takproto.FedEvent) error { return events.Send(takproto.MarshalFed(ev)) }
		if err := s.fedInitial(c, allowed, send); err != nil {
			fail(err)
			return
		}
		for {
			select {
			case <-ctx.Done():
				return
			case <-c.closed:
				fail(errors.New("federation link closed"))
				return
			case <-c.out.Ready():
				m, ok := c.out.Next()
				if !ok {
					continue
				}
				if isFileShare(m.Event) && !m.fedReady && !link.inOnly {
					handled, err := s.announcePackage(c, m, rolStream)
					if err != nil {
						fail(err)
						return
					}
					if handled {
						continue
					}
				}
				ev, ok := s.fedOutEvent(c, m)
				if !ok {
					continue
				}
				if err := send(ev); err != nil {
					fail(err)
					return
				}
				c.Sent()
			case <-link.rolOut.Ready():
				rol, ok := link.rolOut.Next()
				if !ok {
					continue
				}
				if err := rolStream.Send(rol.Data); err != nil {
					fail(err)
					return
				}
			}
		}
	}()
	go func() {
		t := time.NewTicker(fedHealthInterval)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				hctx, hcancel := context.WithTimeout(ctx, remoteCallTimeout)
				_, err := grpcx.Unary(
					hctx,
					httpClient,
					base,
					figService+"HealthCheck",
					hdr,
					takproto.MarshalHealth(takproto.HealthServing),
					max,
				)
				hcancel()
				if err != nil {
					fail(fmt.Errorf("health check failed: %w", err))
					return
				}
			}
		}
	}()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case err := <-errc:
		return err
	}
}
