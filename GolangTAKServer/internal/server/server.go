package server

import (
	"context"
	"crypto/fips140"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/cot"
	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/flock"
	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/guard"
	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/mumble"
	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/pki"
	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/revocation"
	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/store"
)

var ErrRunning = errors.New("GolangTAKServer is already running with this data directory")

type Options struct {
	Console io.Writer
	Version string
}

type Server struct {
	DataDir     string
	Version     string
	Started     time.Time
	cfgMu       sync.RWMutex
	cfg         Config
	level       *slog.LevelVar
	logs        *LogBuffer
	log         *slog.Logger
	dir         *Directory
	pki         *PKI
	revoc       *revocation.Checker
	revocMu     sync.Mutex
	revocSig    string
	apiRoutes   atomic.Pointer[[]routeDoc]
	cw          atomic.Pointer[cloudWatch]
	hub         *Hub
	connections *guard.Connections
	ctx         context.Context
	cancel      context.CancelFunc
	wg          sync.WaitGroup
	lmu         sync.Mutex
	closers     []io.Closer
	https       []*http.Server
	stopOnce    sync.Once
	stoppers    []func()
	tokenKey    []byte
	devices     *Devices
	res         *Resources
	history     *History
	missions    *Missions
	videos      *Videos
	profiles    *Profiles
	devProfiles *deviceProfileStore
	clientLogs  *clientLogStore
	oidc        *oidcState
	feedRunMu   sync.Mutex
	feedRuns    map[string]feedRun
	predFeeds   *store.Collection[PredicateFeed]
	inputMu     sync.Mutex
	inputRuns   map[string]*inputRun
	archive     *missionArchive
	chatPurgeMu sync.Mutex
	chatPurged  map[string]bool
	fedSeen     *store.Collection[seenFederate]
	icons       *iconStore
	signal      *signalStore
	xmpp        *xmppStore
	cotSearch   cotSearches
	drops       dropCounter
	intercept   interceptorSet
	weblogs     *webLogs
	chats       *Chats
	alerts      *store.Collection[StoredAlert]
	webContacts *store.Collection[StoredContact]
	repeated    *Repeated
	linkMu      sync.Mutex
	links       map[string]*downloadLink
	apiMu       sync.Mutex
	apiSrc      *Client
	peers       *PeerManager
	fed         *Federation
	reports     *Reports
	feeds       *feedState
	mesh        *meshBridge
	telegram    *telegramBridge
	jobs        jobRegistry
	feedKick    map[string]chan struct{}
	perf        *perfSampler
	plugins     *pluginManager
	fig2        *fig2Server
	fig2Out     sync.Map
	dfeeds      *dataFeeds
	uasSeen     sync.Map
	upd         updateState
	props       *store.Collection[uidProps]
	propsMu     sync.Mutex
	seq         sequences
	calls       *callHub
	webSockets  *webSockets
	cluster     *clusterState
	live        *liveVideo
	voice       *mumble.Server
	injectors   *Injectors
	acct        *accountSecurity
	acme        *acmeState
	pubCert     *publicCertState
	mapLayers   *MapLayers
	fedFeeds    *store.Collection[dataFeedView]
	control     string
	lock        *flock.Lock
	localMux    http.Handler
	localMu     sync.Mutex
	restart     chan struct{}
	histStop    chan struct{}
}

func New(dataDir string, opts Options) (*Server, error) {
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return nil, fmt.Errorf("cannot create data directory %s: %w", dataDir, err)
	}
	lock, err := flock.Acquire(LockPath(dataDir))
	if errors.Is(err, flock.ErrLocked) {
		return nil, fmt.Errorf("%w (%s)", ErrRunning, dataDir)
	}
	if err != nil {
		return nil, fmt.Errorf("cannot lock data directory %s: %w", dataDir, err)
	}
	s, err := newServer(dataDir, opts)
	if err != nil {
		lock.Release()
		return nil, err
	}
	s.lock = lock
	return s, nil
}

func LockPath(dataDir string) string { return filepath.Join(dataDir, "golangtakserver.lock") }

func newServer(dataDir string, opts Options) (*Server, error) {
	cfg, err := LoadConfig(dataDir)
	if err != nil {
		return nil, err
	}
	_, statErr := os.Stat(ConfigPath(dataDir))
	if cfg.Address == "" {
		cfg.Address = PrimaryIP()
	}
	if statErr != nil || cfg.Address == "" {
		if err := SaveConfig(dataDir, cfg); err != nil {
			return nil, err
		}
	}
	if raw, err := os.ReadFile(ConfigPath(dataDir)); err == nil && !strings.Contains(string(raw), cfg.NodeID) {
		SaveConfig(dataDir, cfg)
	}
	s := &Server{DataDir: dataDir, Version: opts.Version, cfg: cfg, level: new(slog.LevelVar), dfeeds: newDataFeeds()}
	if s.Version == "" {
		s.Version = "dev"
	}
	s.level.Set(ParseLevel(cfg.LogLevel))
	s.logs = NewLogBuffer(filepath.Join(dataDir, "logs", "golangtakserver.log"), opts.Console)
	s.log = NewLogger(s.logs, s.level)
	store.OnWriteError(func(path, key string, err error) {
		s.log.Error("a change could not be saved to disk and will be lost on restart; check free space and permissions",
			"file", path, "key", key, "err", err)
	})
	jsonLogs.Store(cfg.Web.JSONLogs)
	s.openWebLogs()
	if s.dir, err = OpenDirectory(filepath.Join(dataDir, "db"), cfg.AnonymousGroup); err != nil {
		s.logs.Close()
		return nil, err
	}
	if s.pki, err = OpenPKI(dataDir, cfg); err != nil {
		s.dir.Close()
		s.logs.Close()
		return nil, err
	}
	s.pki.SetExternal(cfg.Certificates.External)
	s.initRevocation()
	s.useMemoryOf(dataDir)
	s.connections = guard.New(s.log)
	s.hub = NewHub(s, s.log, cfg.Limits.QueueLength, cfg.Limits.MaxClients, cfg.Limits.CacheLimit)
	s.hub.SetRateLimits(cfg.RateLimits)
	s.hub.SetQoS(cfg.QoS)
	s.hub.vbm.Store(&cfg.VBM)
	s.hub.fedHub.Store(&cfg.FederationHub)
	s.perf = &perfSampler{}
	s.dir.OnChange = s.refreshUser
	s.dir.External = s.ldapAuth
	if err := s.initSubsystems(); err != nil {
		s.closeSubsystems()
		s.dir.Close()
		s.logs.Close()
		return nil, err
	}
	return s, nil
}

func (s *Server) Config() Config {
	s.cfgMu.RLock()
	defer s.cfgMu.RUnlock()
	return s.cfg
}

func (s *Server) UpdateConfig(fn func(c *Config) error) (Config, error) {
	s.cfgMu.Lock()
	next, err := cloneConfig(s.cfg)
	if err != nil {
		s.cfgMu.Unlock()
		return s.cfg, err
	}
	if err := fn(&next); err != nil {
		s.cfgMu.Unlock()
		return s.cfg, err
	}
	next.fill()
	if err := SaveConfig(s.DataDir, next); err != nil {
		s.cfgMu.Unlock()
		s.log.Error("the settings file could not be saved, so the change was not applied", "err", err)
		return s.cfg, err
	}
	s.cfg = next
	s.cfgMu.Unlock()
	s.hub.SetRateLimits(next.RateLimits)
	s.hub.SetQoS(next.QoS)
	s.hub.vbm.Store(&next.VBM)
	s.hub.fedHub.Store(&next.FederationHub)
	if s.pki != nil {
		s.pki.SetExternal(next.Certificates.External)
	}
	s.applyRevocation(next.Certificates.Revocation)
	s.level.Set(ParseLevel(next.LogLevel))
	jsonLogs.Store(next.Web.JSONLogs)
	s.refreshFedPolicies()
	return next, nil
}

func (s *Server) Log() *slog.Logger { return s.log }

func (s *Server) Logs() *LogBuffer { return s.logs }

func (s *Server) Directory() *Directory { return s.dir }

func (s *Server) PKI() *PKI { return s.pki }

func (s *Server) Hub() *Hub { return s.hub }

func (s *Server) UID() string { return "GolangTAKServer-" + s.Config().NodeID }

func (s *Server) refreshUser(name string) {
	s.refreshVoiceUser(name)
	s.refreshSockets(name)
	s.refreshVideo(name)
	s.refreshRadios()
	for _, c := range s.hub.Clients() {
		if c.User() == name {
			s.refreshClient(c)
		}
	}
}

// refreshClient gives a connection the rights its user has now, or closes it when the sign-in no longer counts.
func (s *Server) refreshClient(c *Client) {
	c.rightsMu.Lock()
	defer c.rightsMu.Unlock()
	id := c.Identity()
	if !id.hasAccount() {
		return
	}
	next, err := s.refreshed(id)
	if err != nil {
		c.Close()
		return
	}
	c.SetIdentity(next)
}

// admit lists a connection and reports whether there was room, then checks its sign-in again because the account may have changed in between.
func (s *Server) admit(c *Client) bool {
	if !s.hub.Add(c) {
		return false
	}
	s.refreshClient(c)
	return true
}

// signIn gives a listed connection its user, or closes it when the account changed since the password was checked.
func (s *Server) signIn(c *Client, id *Identity) error {
	c.rightsMu.Lock()
	c.SetIdentity(id)
	c.rightsMu.Unlock()
	s.refreshClient(c)
	if c.IsClosed() {
		return errAccountChanged
	}
	return nil
}

// signInHolds returns a check whether a sign-in still counts, for connections that are not clients of the hub.
func (s *Server) signInHolds(id *Identity) func() bool {
	return func() bool {
		_, err := s.refreshed(id)
		return err == nil
	}
}

var (
	errPasswordChanged = errors.New("the password changed, sign in again")
	errAccountChanged  = errors.New("the account changed during the sign-in, connect again")
	errTokenDeleted    = errors.New("the API token was deleted; create a new one on the API tokens page")
)

// refreshed is a signed-in user's identity after a change to the account, or an error when the sign-in no longer counts.
func (s *Server) refreshed(id *Identity) (*Identity, error) {
	next, err := s.dir.Identity(id.Name, id.Via)
	if err != nil {
		return nil, err
	}
	next.Cert, next.TokenID = id.Cert, id.TokenID
	if id.Cert != nil && s.dir.IsRevoked(pki.SerialHex(id.Cert)) {
		return nil, errCertRevoked
	}
	if id.TokenID != "" && !s.dir.tokens.Has(id.TokenID) {
		return nil, errTokenDeleted
	}
	usedPassword := id.Cert == nil && id.TokenID == ""
	if usedPassword && next.passwordStamp != id.passwordStamp {
		return nil, errPasswordChanged
	}
	if id.Cert != nil && s.certSkippedSecondStep(id.Name, id.Cert) {
		next.requireSecondStep()
	}
	return next, nil
}

func portError(network, addr string, err error) error {
	msg := strings.ToLower(err.Error())
	if errors.Is(err, errAddrInUse) || strings.Contains(msg, "in use") || strings.Contains(msg, "only one usage") {
		return fmt.Errorf(
			"port %s/%s is already in use by another program; stop that program or change the port in config.json",
			strings.TrimPrefix(addr, ":"),
			network,
		)
	}
	if strings.Contains(msg, "permission") || strings.Contains(msg, "access") {
		return fmt.Errorf(
			"port %s/%s needs administrator rights on this system; run the server as a service or choose a port above 1024 in config.json: %w",
			strings.TrimPrefix(addr, ":"),
			network,
			err,
		)
	}
	return fmt.Errorf("cannot listen on %s/%s: %w", addr, network, err)
}

func (s *Server) addr(port int) string {
	return net.JoinHostPort(s.Config().Bind, strconv.Itoa(port))
}

func (s *Server) track(c io.Closer) {
	s.lmu.Lock()
	s.closers = append(s.closers, c)
	s.lmu.Unlock()
}

// listenTCP opens a port for web pages and files.
func (s *Server) listenTCP(port int) (net.Listener, error) {
	ln, err := s.openPort(port)
	if err != nil {
		return nil, err
	}
	return s.connections.Listener(ln), nil
}

// listenStream opens a port for clients that send messages, video or voice.
func (s *Server) listenStream(port int) (net.Listener, error) {
	ln, err := s.openPort(port)
	if err != nil {
		return nil, err
	}
	return s.connections.StreamListener(ln), nil
}

func (s *Server) openPort(port int) (*net.TCPListener, error) {
	lc := net.ListenConfig{KeepAlive: 30 * time.Second}
	addr := s.addr(port)
	ln, err := lc.Listen(s.ctx, "tcp", addr)
	if err != nil {
		return nil, portError("tcp", addr, err)
	}
	s.track(ln)
	return ln.(*net.TCPListener), nil
}

func (s *Server) startStream(port int, kind string, tlsCfg *tls.Config) error {
	if port <= 0 {
		return nil
	}
	ln, err := s.listenStream(port)
	if err != nil {
		return err
	}
	s.wg.Add(1)
	go s.acceptLoop(ln, kind, tlsCfg)
	return nil
}

func (s *Server) Start(ctx context.Context) error {
	s.ctx, s.cancel = context.WithCancel(ctx)
	s.Started = time.Now()
	cfg := s.Config()
	type starter struct {
		name string
		fn   func() error
	}
	starters := []starter{
		{"tcp", func() error { return s.startStream(cfg.Ports.TCP, KindTCP, nil) }},
		{"tcp", func() error {
			if cfg.Ports.TCPAlt == cfg.Ports.TCP {
				return nil
			}
			return s.startStream(cfg.Ports.TCPAlt, KindTCP, nil)
		}},
		{"tls", func() error { return s.startStream(cfg.Ports.TLS, KindTLS, s.streamTLSConfig(false)) }},
	}
	for _, st := range starters {
		if err := st.fn(); err != nil {
			return s.startFailed(err)
		}
	}
	if err := s.startSubsystems(); err != nil {
		return s.startFailed(err)
	}
	s.writeControlToken()
	if _, err := s.pki.SelfTestCert(); err != nil {
		s.log.Warn("could not create the self-test certificate", "err", err)
	}
	s.wg.Add(2)
	go s.maintenance()
	go s.perfLoop()
	s.startPlugins()
	s.log.Info(
		"GolangTAKServer started",
		"version",
		s.Version,
		"address",
		cfg.Address,
		"data",
		s.DataDir,
		"tcp",
		cfg.Ports.TCP,
		"tls",
		cfg.Ports.TLS,
		"http",
		cfg.Ports.HTTP,
		"https",
		cfg.Ports.HTTPS,
		"enroll",
		cfg.Ports.Enroll,
		"fips",
		fips140.Enabled(),
	)
	return nil
}

// startFailed logs why the server cannot start before the stop closes the log.
func (s *Server) startFailed(err error) error {
	s.log.Error("could not start", "err", err)
	s.Stop()
	return err
}

func (s *Server) maintenance() {
	defer s.wg.Done()
	repeat := time.NewTimer(s.repeatInterval())
	minute := time.NewTicker(time.Minute)
	hourly := time.NewTicker(time.Hour)
	defer repeat.Stop()
	defer minute.Stop()
	defer hourly.Stop()
	lastIPs := strings.Join(LocalIPs(), ",")
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-repeat.C:
			s.runJob("emergencies")
			repeat.Reset(s.repeatInterval())
		case now := <-minute.C:
			s.everyMinute(now)
			lastIPs = s.followAddresses(lastIPs, strings.Join(LocalIPs(), ","))
		case <-hourly.C:
			s.everyHour()
		}
	}
}

func (s *Server) repeatInterval() time.Duration {
	return time.Duration(s.Config().Repeater.IntervalSec) * time.Second
}

func (s *Server) everyMinute(now time.Time) {
	retention := s.Config().Retention
	if scheduleDue(retention.Schedule, now) {
		s.runJob("cleanup")
	}
	if scheduleDue(retention.Archive.Schedule, now) {
		s.runJob("missionarchive")
	}
	s.hub.Prune()
	s.runJob("sync")
	s.runJob("repeated")
}

func (s *Server) everyHour() {
	s.runJobFn("certificate", false, s.renewServerCert)
	if s.Config().Retention.Schedule == "" {
		s.runJob("cleanup")
	}
	s.runJob("cluster-files")
	s.runJob("updates")
}

// followAddresses renews the server certificate when the addresses of this computer changed, and returns the new ones.
func (s *Server) followAddresses(before, now string) string {
	if now != before && s.renewServerCert() == nil {
		s.log.Info("network addresses changed; server certificate updated")
	}
	return now
}

func (s *Server) renewServerCert() error {
	err := s.pki.EnsureServer(s.Config())
	if err != nil {
		s.log.Error("server certificate renewal failed", "err", err)
	}
	return err
}

func (s *Server) Publish(e *cot.Event) {
	m := NewMessage(e, nil, nil)
	m.Everyone = true
	s.hub.Publish(m)
}

func (s *Server) PublishTo(e *cot.Event, groups []string) {
	m := NewMessage(e, nil, s.dir.Mask(groups))
	s.hub.Publish(m)
}

// stopWebServers lets requests finish for a moment and then ends those that are left.
func stopWebServers(servers []*http.Server) {
	const timeToFinish = 2 * time.Second
	ctx, cancel := context.WithTimeout(context.Background(), timeToFinish)
	defer cancel()
	var stopping sync.WaitGroup
	stopping.Add(len(servers))
	for _, one := range servers {
		go func() {
			defer stopping.Done()
			if one.Shutdown(ctx) != nil {
				one.Close()
			}
		}()
	}
	stopping.Wait()
}

func (s *Server) Stop() {
	s.stopOnce.Do(func() {
		if s.cancel != nil {
			s.cancel()
		}
		s.lmu.Lock()
		for _, c := range s.closers {
			c.Close()
		}
		s.closers = nil
		hs := s.https
		s.https = nil
		s.lmu.Unlock()
		stopWebServers(hs)
		for _, c := range s.hub.Clients() {
			c.Close()
		}
		for _, fn := range s.stoppers {
			fn()
		}
		done := make(chan struct{})
		go func() {
			s.wg.Wait()
			close(done)
		}()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			s.log.Warn("some background tasks did not stop in time")
		}
		s.closeSubsystems()
		s.removeControlToken()
		s.dir.Close()
		if s.cancel != nil {
			s.log.Info("GolangTAKServer stopped")
		}
		s.logs.Close()
		s.closeWebLogs()
		s.lock.Release()
	})
}
