package server

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/cot"
	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/guard"
	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/memory"
	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/pki"
	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/safe"
	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/slowlink"
	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/takproto"
	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/xmltree"
)

type FederateStatus struct {
	Name      string    `json:"name"`
	Remote    string    `json:"remote"`
	Direction string    `json:"direction"`
	Since     time.Time `json:"since"`
	Contacts  int       `json:"contacts"`
	Rx        uint64    `json:"rx"`
	Tx        uint64    `json:"tx"`
	Version   string    `json:"version"`
}

type fedConn struct {
	c       *Client
	name    string
	dir     string
	since   time.Time
	version string
}

type Federation struct {
	s     *Server
	mu    sync.Mutex
	conns map[*Client]*fedConn
}

func newFederation(s *Server) *Federation {
	return &Federation{s: s, conns: map[*Client]*fedConn{}}
}

func (f *Federation) add(fc *fedConn) {
	f.mu.Lock()
	f.conns[fc.c] = fc
	f.mu.Unlock()
}

func (f *Federation) remove(c *Client) {
	f.mu.Lock()
	delete(f.conns, c)
	f.mu.Unlock()
}

func (f *Federation) clients() []*fedConn {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]*fedConn, 0, len(f.conns))
	for _, fc := range f.conns {
		out = append(out, fc)
	}
	return out
}

func (s *Server) federationStatus() map[string]any {
	cfg := s.Config()
	list := []FederateStatus{}
	if s.fed != nil {
		for _, fc := range s.fed.clients() {
			fc.c.mu.Lock()
			n := len(fc.c.remote)
			fc.c.mu.Unlock()
			list = append(
				list,
				FederateStatus{
					Name:      fc.name,
					Remote:    fc.c.Remote,
					Direction: fc.dir,
					Since:     fc.since,
					Contacts:  n,
					Rx:        fc.c.rx.Load(),
					Tx:        fc.c.tx.Load(),
					Version:   fc.version,
				},
			)
		}
	}
	return map[string]any{
		"enabled":   cfg.Federation.Enabled,
		"port":      cfg.Ports.Federation,
		"portV2":    cfg.Ports.FederationV2,
		"groups":    cfg.Federation.Groups,
		"trusted":   len(cfg.Federation.TrustPEM),
		"federates": list,
	}
}

// verifyFederate checks the certificate of a server that connects to a federation port.
func (s *Server) verifyFederate(cs tls.ConnectionState) error {
	if len(cs.PeerCertificates) == 0 {
		return errors.New("a federate needs a certificate")
	}
	if err := s.mayFederate(cs.PeerCertificates[0]); err != nil {
		return err
	}
	return s.revocationErr(cs.VerifiedChains)
}

func (s *Server) federationTrust() *x509.CertPool {
	pool := s.pki.ClientPool()
	for _, entry := range s.Config().Federation.TrustPEM {
		data := []byte(entry)
		if !strings.Contains(entry, "-----BEGIN") {
			b, err := os.ReadFile(strings.TrimSpace(entry))
			if err != nil {
				s.log.Warn("federation trust file unreadable", "file", entry, "err", err)
				continue
			}
			data = b
		}
		if certs, err := pki.ParseCertPEM(data); err == nil {
			for _, c := range certs {
				pool.AddCert(c)
			}
		} else if p, err := pki.DecodePKCS12(data, s.Config().Certificates.Password); err == nil {
			for _, c := range p.Certs {
				pool.AddCert(c)
			}
		}
	}
	return pool
}

func (s *Server) startFederation() error {
	cfg := s.Config()
	if !cfg.Federation.Enabled || cfg.Ports.Federation <= 0 {
		return nil
	}
	ln, err := s.listenStream(cfg.Ports.Federation)
	if err != nil {
		return err
	}
	tcfg := &tls.Config{
		MinVersion: tls.VersionTLS12,
		ClientAuth: tls.RequireAndVerifyClientCert,
		GetCertificate: func(*tls.ClientHelloInfo) (*tls.Certificate, error) {
			return s.pki.ServerCert(), nil
		},
		VerifyConnection: s.verifyFederate,
	}
	tcfg.ClientCAs = s.federationTrust()
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		for {
			conn, err := ln.Accept()
			if err != nil {
				if s.stopping(err) {
					return
				}
				time.Sleep(acceptRetryPause)
				continue
			}
			go func() {
				defer safe.Recover(s.log, "federation connection", conn)
				fresh := tcfg.Clone()
				fresh.ClientCAs = s.federationTrust()
				tc := tls.Server(conn, fresh)
				tc.SetDeadline(time.Now().Add(tlsHandshakeTimeout))
				if err := tc.Handshake(); err != nil {
					if errors.Is(err, io.EOF) {
						s.log.Debug("federate handshake failed", "remote", conn.RemoteAddr(), "err", err)
					} else {
						s.log.Warn("federate handshake failed", "remote", conn.RemoteAddr(), "err", err)
					}
					conn.Close()
					return
				}
				tc.SetDeadline(time.Time{})
				guard.SignedIn(conn)
				name := conn.RemoteAddr().String()
				st := tc.ConnectionState()
				var cert *x509.Certificate
				if pc := st.PeerCertificates; len(pc) > 0 {
					cert = pc[0]
					name = pc[0].Subject.CommonName
					if len(pc[0].Issuer.CommonName) > 0 {
						name += " (" + pc[0].Issuer.CommonName + ")"
					}
				}
				err := s.serveFederate(s.ctx, tc, name, "inbound", nil, cert, chainCAFingerprint(st.VerifiedChains))
				s.log.Info("federate disconnected", "federate", name, "err", errString(err))
			}()
		}
	}()
	s.log.Info("federation listening", "port", cfg.Ports.Federation)
	return nil
}

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func (s *Server) connectFederation(ctx context.Context, l *peerLink, u *url.URL) error {
	host := u.Hostname()
	port := firstNonEmpty(u.Port(), "9000")
	cfg := &tls.Config{MinVersion: tls.VersionTLS12, ServerName: host, RootCAs: s.federationTrust(),
		VerifyConnection: func(cs tls.ConnectionState) error { return s.revocationErr(cs.VerifiedChains) }}
	if l.cfg.CertFile != "" {
		cert, _, err := loadCertFile(l.cfg.CertFile, firstNonEmpty(l.cfg.CertPass, s.Config().Certificates.Password))
		if err != nil {
			return err
		}
		if cert != nil {
			cfg.Certificates = []tls.Certificate{*cert}
		}
	} else {
		cfg.GetClientCertificate = func(*tls.CertificateRequestInfo) (*tls.Certificate, error) {
			return s.pki.ServerCert(), nil
		}
	}
	if l.cfg.TrustFile != "" {
		pool, err := loadTrust(l.cfg.TrustFile, firstNonEmpty(l.cfg.CertPass, s.Config().Certificates.Password))
		if err != nil {
			return err
		}
		cfg.RootCAs = pool
	}
	if l.cfg.Insecure {
		cfg.InsecureSkipVerify = true // #nosec G402
	}
	d := &tls.Dialer{NetDialer: &net.Dialer{Timeout: 15 * time.Second, KeepAlive: 30 * time.Second}, Config: cfg}
	conn, err := d.DialContext(ctx, "tcp", net.JoinHostPort(host, port))
	if err != nil {
		return err
	}
	l.set("connected", "")
	s.log.Info("federation link connected", "federate", l.cfg.Name, "remote", conn.RemoteAddr())
	st := conn.(*tls.Conn).ConnectionState()
	var cert *x509.Certificate
	if len(st.PeerCertificates) > 0 {
		cert = st.PeerCertificates[0]
	}
	return s.serveFederate(ctx, conn, l.cfg.Name, "outbound", l, cert, chainCAFingerprint(st.VerifiedChains))
}

func (s *Server) fedGroups(m *Message, allowed []string) []string {
	if m.Everyone {
		return allowed
	}
	var out []string
	for _, g := range s.dir.Names(m.Groups) {
		if slices.Contains(allowed, g) {
			out = append(out, g)
		}
	}
	return out
}

func (s *Server) serveFederate(
	ctx context.Context,
	conn net.Conn,
	name, dir string,
	l *peerLink,
	cert *x509.Certificate,
	caFP string,
) error {
	defer conn.Close()
	cfg := s.Config()
	var linkGroups []string
	if l != nil {
		linkGroups = l.cfg.Groups
	}
	pol := s.fedPolicyFor(certFingerprint(cert), name, caFP, linkGroups)
	if l != nil {
		pol.name = l.cfg.Name
	}
	pol.outbound = dir == "outbound"
	if tc, ok := conn.(*tls.Conn); ok {
		pol.certs = tc.ConnectionState().PeerCertificates
	}
	if pol.disabled || (!pol.outbound && s.hubDenies(pol, name)) {
		return errors.New("this federate is disabled")
	}
	allowed := pol.out
	c := s.fedClient(KindFederation, name, conn.RemoteAddr().String(), pol)
	s.noteFederate(pol, conn.RemoteAddr().String(), "v1", dir, cert, true)
	defer s.noteFederate(pol, conn.RemoteAddr().String(), "v1", dir, cert, false)
	c.onClose = func() { conn.Close() }
	if l != nil && strings.EqualFold(l.cfg.Direction, "in") {
		c.filter = func(*Message) bool { return false }
	}
	if l != nil {
		s.applyLinkArea(c, l.cfg.Area)
	}
	s.hub.Add(c)
	fc := &fedConn{c: c, name: name, dir: dir, since: time.Now(), version: "v1"}
	s.fed.add(fc)
	if l != nil {
		l.mu.Lock()
		l.client = c
		l.mu.Unlock()
	}
	defer func() {
		s.fed.remove(c)
		s.hub.Remove(c)
		if l != nil {
			l.mu.Lock()
			l.client = nil
			l.mu.Unlock()
		}
	}()
	s.log.Info("federate connected", "federate", name, "direction", dir, "remote", conn.RemoteAddr())
	bw := bufio.NewWriterSize(slowlink.Writer{Conn: conn, Silence: streamWriteTimeout}, linkBufferBytes)
	var wmu sync.Mutex
	send := func(f takproto.FedEvent) error {
		b := takproto.FedFrame(takproto.MarshalFed(f))
		wmu.Lock()
		defer wmu.Unlock()
		if _, err := bw.Write(b); err != nil {
			return err
		}
		return bw.Flush()
	}
	if err := s.fedInitial(c, allowed, send); err != nil {
		return err
	}
	errc := make(chan error, 2)
	go func() {
		for {
			select {
			case <-ctx.Done():
				errc <- ctx.Err()
				return
			case <-c.closed:
				errc <- errors.New("federate closed")
				return
			case <-c.out.Ready():
				m, ok := c.out.Next()
				if !ok {
					continue
				}
				if isFileShare(m.Event) && !m.fedReady {
					go s.pushV1Package(c, remoteIP(conn.RemoteAddr().String()), m)
					continue
				}
				f, ok := s.fedOutEvent(c, m)
				if !ok {
					continue
				}
				if err := send(f); err != nil {
					errc <- err
					return
				}
				c.Sent()
			}
		}
	}()
	go func() {
		br := bufio.NewReaderSize(conn, linkBufferBytes)
		max := uint32(cfg.Limits.MaxMessageBytes)
		hdr := make([]byte, 4)
		c.reading = memory.Reading.Hold(false, c.Close)
		defer c.reading.Close()
		for {
			conn.SetReadDeadline(time.Now().Add(10 * time.Minute))
			if _, err := io.ReadFull(br, hdr); err != nil {
				errc <- err
				return
			}
			n := binary.BigEndian.Uint32(hdr)
			if n > max {
				errc <- fmt.Errorf("federated message of %d bytes exceeds the limit", n)
				return
			}
			buf, err := c.reading.Read(br, int(n), 0)
			if err == nil {
				err = c.reading.HoldDocument(buf, xmltree.ParsedBytes(buf))
			}
			if err != nil {
				errc <- err
				return
			}
			f, err := takproto.UnmarshalFed(buf)
			if err != nil {
				s.log.Debug("bad federated message", "federate", name, "err", err)
				continue
			}
			c.touch()
			s.federatedIn(c, f)
		}
	}()
	err := <-errc
	c.Close()
	if err == io.EOF {
		return errors.New("federate closed the connection")
	}
	return err
}

func (s *Server) fedInitial(c *Client, allowed []string, send func(takproto.FedEvent) error) error {
	for _, lc := range s.hub.Clients() {
		if lc.Relay || !lc.InMask().Intersects(c.OutMask()) {
			continue
		}
		info := lc.Info()
		if info.UID == "" {
			continue
		}
		groups := intersectNames(s.dir.Names(lc.InMask()), allowed)
		contact := &takproto.ContactEntry{Operation: takproto.CRUDCreate, UID: info.UID, Callsign: info.Callsign}
		if err := send(takproto.FedEvent{Contact: contact, Groups: groups}); err != nil {
			return err
		}
	}
	s.hub.Replay(c, "sa", s.Config().Limits.ReplayLimit)
	return nil
}

func (s *Server) fedOutEvent(c *Client, m *Message) (takproto.FedEvent, bool) {
	if m.ForceXML || m.SwitchProto {
		return takproto.FedEvent{}, false
	}
	cfg := s.Config()
	maxHops := int64(cfg.Federation.MaxHops)
	if p := c.fedPol(); p != nil {
		maxHops = int64(p.maxHops)
		if p.noAlerts && m.Event.Is("b-a-") {
			return takproto.FedEvent{}, false
		}
	}
	hops := int64(1)
	if m.Hops > 0 {
		hops = m.Hops + 1
	}
	groups, ok := s.outboundGroups(c, m, hops)
	if !ok {
		return takproto.FedEvent{}, false
	}
	if m.Disconnect {
		links := m.Event.Links()
		if len(links) == 0 {
			return takproto.FedEvent{}, false
		}
		return takproto.FedEvent{
			Contact: &takproto.ContactEntry{Operation: takproto.CRUDDelete, UID: links[0].UID, Callsign: links[0].Type},
			Groups:  groups,
		}, true
	}
	if m.Announce != "" {
		return takproto.FedEvent{
			Contact: &takproto.ContactEntry{Operation: takproto.CRUDCreate, UID: m.Event.UID, Callsign: m.Announce},
			Groups:  groups,
		}, true
	}
	e := m.Event.Clone()
	e.AddFlowTag(s.FlowKey(), time.Now())
	f := takproto.FedEvent{
		Event:       e,
		Groups:      groups,
		Provenance:  []takproto.Provenance{{ServerID: cfg.NodeID, ServerName: cfg.Name}},
		MaxHops:     maxHops,
		CurrentHops: hops,
	}
	if m.Feed != "" && !cfg.Federation.NoDataFeeds {
		for _, df := range cfg.DataFeeds {
			if df.UUID == m.Feed {
				f.FeedUID = m.Feed
			}
		}
	}
	if guids, ok := s.missionsFor(c, e); ok {
		f.MissionGUIDs = guids
	} else {
		return takproto.FedEvent{}, false
	}
	if f.CurrentHops > f.MaxHops {
		return takproto.FedEvent{}, false
	}
	return f, true
}

func intersectNames(a, b []string) []string {
	var out []string
	for _, x := range a {
		if slices.Contains(b, x) {
			out = append(out, x)
		}
	}
	return out
}

// missionsFor takes the missions a federate is kept from off an event's addresses and returns the IDs of the others.
// It reports false when no address is left.
func (s *Server) missionsFor(c *Client, e *cot.Event) ([]string, bool) {
	var guids []string
	var kept []cot.Dest
	dests := e.Dests()
	for _, d := range dests {
		if d.ToMission() {
			m, ok := s.missionAt(d)
			if ok && !c.fedPol().missionAllowed(m.Name) {
				continue
			}
			if ok && m.GUID != "" {
				guids = append(guids, m.GUID)
			}
		}
		kept = append(kept, d)
	}
	if len(kept) == len(dests) {
		return guids, true
	}
	e.SetDests(kept)
	return guids, len(kept) > 0
}

// addressToMissions addresses an event to the missions its sender marked it for, so it does not go to everyone.
func (s *Server) addressToMissions(e *cot.Event, guids []string) {
	dests := e.Dests()
	if len(guids) == 0 || slices.ContainsFunc(dests, cot.Dest.ToMission) {
		return
	}
	for _, guid := range guids {
		to := cot.Dest{MissionGUID: guid}
		if m, ok := s.missions.ByGUID(guid); ok {
			to.Mission = m.Name
		}
		dests = append(dests, to)
	}
	e.SetDests(dests)
}

func (s *Server) federatedIn(c *Client, f *takproto.FedEvent) {
	for _, p := range f.Provenance {
		if p.ServerID == s.Config().NodeID {
			return
		}
	}
	mask, ok := s.inboundMask(c, f.Groups)
	if !ok {
		return
	}
	if ct := f.Contact; ct != nil {
		switch ct.Operation {
		case takproto.CRUDDelete:
			if last, own := s.hub.RemoveRemote(c, ct.UID); own {
				typ := ct.Callsign
				if last != nil {
					typ = last.Event.Type
				}
				e := cot.DeleteFor(ct.UID, typ)
				m := NewMessage(e, c, mask)
				m.NoReplay = true
				s.hub.Publish(m)
			}
		default:
			s.hub.AddRemote(c, ct.UID, ct.Callsign)
		}
	}
	if f.Event != nil {
		e := f.Event
		if e.FlowTag(s.FlowKey()) != "" || e.UID == s.UID() {
			return
		}
		s.addressToMissions(e, f.MissionGUIDs)
		m := NewMessage(e, c, mask)
		m.Hops, m.passed = f.CurrentHops, f.Provenance
		if f.FeedUID != "" {
			if feed, ok := s.dataFeedConfig(f.FeedUID); ok && feed.Federated {
				m.Feed = f.FeedUID
			}
		}
		if c.fedPol() != nil && c.fedPol().noArchive {
			m.NoHistory = true
		}
		s.hub.Identify(c, m)
		s.hub.Publish(m)
	}
}

func (s *Server) announceLocalContact(lc *Client) {
	if s.fed == nil {
		return
	}
	info := lc.Info()
	if info.UID == "" {
		return
	}
	for _, fc := range s.fed.clients() {
		if !lc.InMask().Intersects(fc.c.OutMask()) {
			continue
		}
		e := cot.New(info.UID, "a-f-G-U-C", "h-g-i-g-o", time.Minute)
		m := NewMessage(e, lc, lc.InMask())
		m.Announce = info.Callsign
		m.NoReplay = true
		fc.c.Send(m)
	}
}
