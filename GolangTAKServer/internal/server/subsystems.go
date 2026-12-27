package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"path/filepath"
	"time"

	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/store"
)

const restartPause = 500 * time.Millisecond

func (s *Server) initSubsystems() error {
	var err error
	if s.tokenKey, err = loadTokenKey(s.DataDir); err != nil {
		return err
	}
	if s.devices, err = OpenDevices(filepath.Join(s.DataDir, "db")); err != nil {
		return err
	}
	if s.res, err = OpenResources(s.DataDir); err != nil {
		return err
	}
	if s.history, err = OpenHistory(filepath.Join(s.DataDir, "history")); err != nil {
		return err
	}
	s.history.names = s.dir.Names
	s.history.log = s.log
	if s.missions, err = OpenMissions(s.DataDir); err != nil {
		return err
	}
	s.res.listed = func(old Resource) bool {
		// Checklist and report files are always read by uid in their newest version.
		newestOnly := old.Tool == exTool || old.Tool == "citrap"
		return !newestOnly && s.missionUsesHash(old.Hash)
	}
	if s.videos, err = OpenVideos(s.DataDir); err != nil {
		return err
	}
	if s.profiles, err = OpenProfiles(s.DataDir); err != nil {
		return err
	}
	if s.devProfiles, err = openDeviceProfiles(s.DataDir); err != nil {
		return err
	}
	if s.clientLogs, err = openClientLogs(s.DataDir); err != nil {
		return err
	}
	if s.oidc, err = openOIDC(s.DataDir); err != nil {
		return err
	}
	if s.predFeeds, err = openPredicateFeeds(s.DataDir); err != nil {
		return err
	}
	if s.archive, err = openMissionArchive(s.DataDir); err != nil {
		return err
	}
	if s.fedSeen, err = openSeenFederates(s.DataDir); err != nil {
		return err
	}
	if s.icons, err = openIconsets(s.DataDir); err != nil {
		return err
	}
	if s.signal, err = openSignal(s.DataDir); err != nil {
		return err
	}
	if s.xmpp, err = openXMPP(s.DataDir); err != nil {
		return err
	}
	if s.props, err = openProps(s.DataDir); err != nil {
		return err
	}
	if s.chats, err = OpenChats(s.DataDir); err != nil {
		return err
	}
	if s.webContacts, err = store.Open[StoredContact](filepath.Join(s.DataDir, "db", "web-contacts.jsonl"), true); err != nil {
		return err
	}
	if s.repeated, err = OpenRepeated(s.DataDir); err != nil {
		return err
	}
	if s.mapLayers, err = OpenMapLayers(s.DataDir); err != nil {
		return err
	}
	if s.injectors, err = OpenInjectors(s.DataDir); err != nil {
		return err
	}
	if s.acct, err = openAccountSecurity(s.DataDir); err != nil {
		return err
	}
	if s.fedFeeds, err = store.Open[dataFeedView](filepath.Join(s.DataDir, "db", "federated-feeds.jsonl"), true); err != nil {
		return err
	}
	if s.reports, err = OpenReports(s.DataDir); err != nil {
		return err
	}
	s.links = map[string]*downloadLink{}
	s.pubCert = &publicCertState{}
	s.feeds = &feedState{status: map[string]*FeedStatus{}}
	s.restart = make(chan struct{}, 1)
	s.upd.exit = make(chan struct{})
	s.calls = newCallHub()
	s.webSockets = newWebSockets()
	s.peers = newPeerManager(s)
	s.fed = newFederation(s)
	s.ensureExCheckTemplates()
	if err := s.openCluster(); err != nil {
		return err
	}
	s.hub.OnIdentify = func(c *Client) {
		s.clusterPresence(c, true)
		s.devices.Seen(c, "Connected")
		s.announceContacts(c)
		s.deliverStored(c)
		s.announceLocalContact(c)
		info := c.Info()
		s.log.Info(
			"device identified",
			"callsign",
			info.Callsign,
			"uid",
			info.UID,
			"platform",
			info.Platform,
			"version",
			info.Version,
			"user",
			c.User(),
			"remote",
			c.Remote,
		)
	}
	s.hub.OnRemove = func(c *Client) {
		s.clusterPresence(c, false)
		if !c.Relay && c.UID() != "" {
			s.devices.Seen(c, "Disconnected")
		}
	}
	s.hub.OnCoT = func(m *Message) {
		s.rememberRemoteContact(m)
		if !m.NoHistory {
			s.saveToHistory(m)
		}
		if m.Feed != "" {
			s.onFeedMessage(m)
		}
		if src := m.Source; src != nil && !src.Relay && m.Event.IsSA() && m.Event.UID == src.UID() {
			s.devices.Seen(src, "Connected")
		}
	}
	s.hub.OnMissions = s.onMissionCoT
	s.hub.Inject = s.applyInjectors
	s.hub.Filter = s.messageFilter
	s.hub.OnOffline = s.storeOffline
	return s.openAlerts()
}

func (s *Server) startSubsystems() error {
	s.registerJobs()
	if err := s.startUDP(); err != nil {
		return err
	}
	if err := s.startMesh(); err != nil {
		s.log.Warn("mesh bridge unavailable", "err", err)
	}
	if err := s.startHTTP(); err != nil {
		return err
	}
	if err := s.startFederation(); err != nil {
		return err
	}
	if err := s.startFederationV2(); err != nil {
		return err
	}
	if err := s.startFederationToken(); err != nil {
		return err
	}
	if err := s.startFederationHTTPS(); err != nil {
		return err
	}
	s.rebuildFeedIndex()
	s.startDataFeeds()
	s.syncInputs()
	if err := s.startLiveVideo(); err != nil {
		return err
	}
	s.startVoice()
	s.startCalls()
	s.startCluster()
	s.startACME()
	s.startFeeds()
	s.startMeshtastic()
	s.startTelegram()
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		s.runCloudWatch(s.ctx)
	}()
	s.histStop = make(chan struct{})
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		s.history.Run(s.histStop)
	}()
	s.peers.Reload(s.Config().Peers)
	s.stoppers = append(s.stoppers, func() {
		s.peers.Stop()
		close(s.histStop)
	})
	return nil
}

func (s *Server) closeSubsystems() {
	if s.cluster != nil {
		s.cluster.versions.Close()
	}
	if s.devices != nil {
		s.devices.Close()
	}
	if s.res != nil {
		s.res.Close()
	}
	if s.missions != nil {
		s.missions.Close()
	}
	if s.videos != nil {
		s.videos.Close()
	}
	if s.devProfiles != nil {
		s.devProfiles.Close()
	}
	if s.clientLogs != nil {
		s.clientLogs.Close()
	}
	if s.oidc != nil {
		s.oidc.Close()
	}
	if s.predFeeds != nil {
		s.predFeeds.Close()
	}
	if s.archive != nil {
		s.archive.db.Close()
	}
	if s.fedSeen != nil {
		s.fedSeen.Close()
	}
	if s.icons != nil {
		s.icons.sets.Close()
	}
	if s.signal != nil {
		s.signal.db.Close()
	}
	if s.xmpp != nil {
		s.xmpp.db.Close()
	}
	if s.profiles != nil {
		s.profiles.Close()
	}
	if s.alerts != nil {
		s.alerts.Close()
	}
	if s.webContacts != nil {
		s.webContacts.Close()
	}
	if s.chats != nil {
		s.chats.Close()
		if s.props != nil {
			s.props.Close()
		}
	}
	if s.repeated != nil {
		s.repeated.Close()
	}
	if s.mapLayers != nil {
		s.mapLayers.Close()
	}
	if s.injectors != nil {
		s.injectors.Close()
	}
	if s.acct != nil {
		s.acct.Close()
	}
	if s.fedFeeds != nil {
		s.fedFeeds.Close()
	}
	if s.reports != nil {
		s.reports.Close()
	}
}

func (s *Server) minuteTasks() {
	s.refreshVoiceChannels()
	s.devices.Flush()
	s.missions.cots.Sync()
}

// abandonedAfter is how long nothing was added to an upload that will not be finished any more.
const abandonedAfter = 6 * time.Hour

func (s *Server) removeUnfinishedUploads() {
	places := []*store.Blobs{s.res.blobs}
	if s.icons != nil {
		places = append(places, s.icons.blobs)
	}
	if s.clientLogs != nil {
		places = append(places, s.clientLogs.blobs)
	}
	if s.devProfiles != nil {
		places = append(places, s.devProfiles.blobs)
	}
	for _, blobs := range places {
		removed, err := blobs.RemoveUnfinished(abandonedAfter)
		if err != nil {
			s.log.Warn("could not remove unfinished uploads", "err", err)
		}
		if removed > 0 {
			s.log.Info("unfinished uploads removed", "files", removed)
		}
	}
}

func (s *Server) housekeeping() {
	cfg := s.Config()
	s.removeUnfinishedUploads()
	s.expireResources()
	s.expireMissions()
	s.expireChats()
	s.expireRecordings()
	s.history.forgetOldTracks()
	if n := s.history.Cleanup(cfg.Retention.HistoryDays); n > 0 {
		s.log.Info("old history removed", "days", n)
	}
	if n := s.purgeGeoChat(cfg.Retention.GeoChatDays); n > 0 {
		s.log.Info("old chat messages removed from history", "messages", n)
	}
	if cfg.Retention.Archive.Schedule == "" {
		s.runMissionArchive()
	}
	s.devices.Prune(180 * 24 * time.Hour)
	s.devices.Flush()
}

func (s *Server) RestartRequested() <-chan struct{} { return s.restart }

func (s *Server) apiRestart(w http.ResponseWriter, r *http.Request) {
	s.log.Info("restart requested", "by", identityOf(r).Name)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	s.requestRestart()
}

func (s *Server) requestRestart() {
	go func() {
		time.Sleep(restartPause)
		select {
		case s.restart <- struct{}{}:
		default:
		}
	}()
}

func jsonUnmarshalStrict(b []byte, v any) error {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	return dec.Decode(v)
}

func (s *Server) martiFileDeleteByUID(w http.ResponseWriter, r *http.Request) {
	r.SetPathValue("hash", r.PathValue("uid"))
	s.martiFileDelete(w, r)
}

func (s *Server) apiFileDownload(w http.ResponseWriter, r *http.Request) {
	s.serveResource(w, r, r.PathValue("uid"))
}
