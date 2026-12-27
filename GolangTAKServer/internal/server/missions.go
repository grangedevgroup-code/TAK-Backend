package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/cot"
	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/memory"
	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/store"
	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/xmltree"
)

const (
	RoleOwner      = "MISSION_OWNER"
	RoleSubscriber = "MISSION_SUBSCRIBER"
	RoleReadOnly   = "MISSION_READONLY_SUBSCRIBER"
)

var rolePermissions = map[string][]string{
	RoleOwner: {
		"MISSION_MANAGE_FEEDS",
		"MISSION_SET_PASSWORD",
		"MISSION_WRITE",
		"MISSION_MANAGE_LAYERS",
		"MISSION_UPDATE_GROUPS",
		"MISSION_DELETE",
		"MISSION_SET_ROLE",
		"MISSION_READ",
	},
	RoleSubscriber: {"MISSION_READ", "MISSION_WRITE"},
	RoleReadOnly:   {"MISSION_READ"},
}

func normalizeRole(r string) string {
	switch strings.ToUpper(strings.TrimSpace(r)) {
	case RoleOwner, "OWNER":
		return RoleOwner
	case RoleReadOnly, "MISSION_READ_ONLY", "READ_ONLY", "READONLY", "READONLY_SUBSCRIBER":
		return RoleReadOnly
	case RoleSubscriber, "SUBSCRIBER", "":
		return RoleSubscriber
	}
	return ""
}

func roleJSON(r string) map[string]any {
	r = normalizeRole(r)
	if r == "" {
		r = RoleSubscriber
	}
	return map[string]any{"type": r, "permissions": rolePermissions[r]}
}

type MissionContent struct {
	UID        string    `json:"uid"`
	Hash       string    `json:"hash"`
	CreatorUID string    `json:"creatorUid"`
	Added      time.Time `json:"added"`
	Keywords   []string  `json:"keywords,omitempty"`
}

type MissionItem struct {
	UID         string    `json:"uid"`
	CreatorUID  string    `json:"creatorUid"`
	Added       time.Time `json:"added"`
	Type        string    `json:"type"`
	Callsign    string    `json:"callsign"`
	IconsetPath string    `json:"iconsetPath"`
	Color       string    `json:"color"`
	Lat         float64   `json:"lat"`
	Lon         float64   `json:"lon"`
	Keywords    []string  `json:"keywords,omitempty"`
}

type MissionSub struct {
	ClientUID string    `json:"clientUid"`
	Username  string    `json:"username"`
	Role      string    `json:"role"`
	Created   time.Time `json:"created"`
}

type MissionInvite struct {
	Type       string    `json:"type"`
	Invitee    string    `json:"invitee"`
	Role       string    `json:"role"`
	Username   string    `json:"username,omitempty"`
	CreatorUID string    `json:"creatorUid"`
	Created    time.Time `json:"created"`
}

type MissionLog struct {
	ID            string    `json:"id"`
	Content       string    `json:"content"`
	CreatorUID    string    `json:"creatorUid"`
	ServerTime    time.Time `json:"servertime"`
	DTG           time.Time `json:"dtg"`
	Created       time.Time `json:"created"`
	ContentHashes []string  `json:"contentHashes"`
	Keywords      []string  `json:"keywords"`
}

type MissionChange struct {
	Seq        int64        `json:"seq"`
	Type       string       `json:"type"`
	Time       time.Time    `json:"timestamp"`
	CreatorUID string       `json:"creatorUid"`
	ContentUID string       `json:"contentUid,omitempty"`
	Resource   *Resource    `json:"resource,omitempty"`
	Item       *MissionItem `json:"item,omitempty"`
	Feed       *MissionFeed `json:"feed,omitempty"`
	MapLayer   *MapLayer    `json:"mapLayer,omitempty"`
}

// isListed reports whether clients are told of a change, which has to be of a kind they know and within the times asked for.
func (c MissionChange) isListed(since, until time.Time) bool {
	switch c.Type {
	case "CREATE_MISSION", "DELETE_MISSION", "ADD_CONTENT", "REMOVE_CONTENT", "CREATE_DATA_FEED", "DELETE_DATA_FEED":
		return (since.IsZero() || !c.Time.Before(since)) && (until.IsZero() || !c.Time.After(until))
	}
	return false
}

type Mission struct {
	Name           string            `json:"name"`
	GUID           string            `json:"guid"`
	Description    string            `json:"description"`
	ChatRoom       string            `json:"chatRoom"`
	BaseLayer      string            `json:"baseLayer"`
	BBox           string            `json:"bbox"`
	Path           string            `json:"path"`
	Classification string            `json:"classification"`
	Tool           string            `json:"tool"`
	Keywords       []string          `json:"keywords"`
	CreatorUID     string            `json:"creatorUid"`
	CreatorUser    string            `json:"creatorUser"`
	Restored       time.Time         `json:"restored,omitzero"`
	Created        time.Time         `json:"created"`
	Groups         []string          `json:"groups"`
	DefaultRole    string            `json:"defaultRole"`
	InviteOnly     bool              `json:"inviteOnly"`
	Expiration     int64             `json:"expiration"`
	PasswordHash   string            `json:"passwordHash,omitempty"`
	Contents       []MissionContent  `json:"contents"`
	Items          []MissionItem     `json:"items"`
	Subs           []MissionSub      `json:"subs"`
	Invites        []MissionInvite   `json:"invites"`
	Logs           []MissionLog      `json:"logs"`
	Changes        []MissionChange   `json:"changes"`
	ExternalData   []map[string]any  `json:"externalData"`
	Parent         string            `json:"parent,omitempty"`
	Origin         string            `json:"federatedFrom,omitempty"`
	ReceivedFrom   *federatePeer     `json:"receivedFrom,omitempty"`
	Feeds          []MissionFeed     `json:"feeds,omitempty"`
	MapLayers      []MapLayer        `json:"mapLayers,omitempty"`
	Layers         []MissionLayerRec `json:"layers,omitempty"`
	Properties     map[string]string `json:"properties,omitempty"`
	NextSeq        int64             `json:"nextSeq"`
	AccessVersion  int64             `json:"accessVersion,omitempty"`
}

const maxMissionChanges = 5000

func (m *Mission) addChange(c MissionChange) {
	m.NextSeq++
	c.Seq = m.NextSeq
	if c.Time.IsZero() {
		c.Time = time.Now().UTC()
	}
	m.Changes = append(m.Changes, c)
	if len(m.Changes) > maxMissionChanges {
		m.Changes = append([]MissionChange(nil), m.Changes[len(m.Changes)-maxMissionChanges:]...)
	}
}

func (m *Mission) item(uid string) *MissionItem {
	for i := range m.Items {
		if m.Items[i].UID == uid {
			return &m.Items[i]
		}
	}
	return nil
}

type Missions struct {
	db   *store.Collection[Mission]
	cots *store.Collection[string]
	// isFull means that the last object got no copy because there are too many.
	isFull atomic.Bool
}

func OpenMissions(dataDir string) (*Missions, error) {
	db, err := store.Open[Mission](filepath.Join(dataDir, "db", "missions.jsonl"), true)
	if err != nil {
		return nil, err
	}
	cots, err := store.Open[string](filepath.Join(dataDir, "db", "mission-cot.jsonl"), false)
	if err != nil {
		return nil, err
	}
	cots.Limit(memory.MissionCopiesBytes)
	return &Missions{db: db, cots: cots}, nil
}

func (ms *Missions) Close() {
	ms.db.Close()
	ms.cots.Close()
}

func (ms *Missions) key(name string) string {
	if ms.db.Has(name) {
		return name
	}
	for _, k := range ms.db.Keys() {
		if strings.EqualFold(k, name) {
			return k
		}
	}
	return name
}

func (ms *Missions) Get(name string) (Mission, bool) {
	return ms.db.Get(ms.key(name))
}

func (ms *Missions) ByGUID(guid string) (Mission, bool) {
	for _, m := range ms.db.All() {
		if m.GUID == guid {
			return m, true
		}
	}
	return Mission{}, false
}

func (ms *Missions) All() []Mission { return ms.db.All() }

func (ms *Missions) Update(name string, fn func(m *Mission) error) (Mission, error) {
	return ms.db.Update(ms.key(name), func(m Mission, ok bool) (Mission, bool, error) {
		if !ok {
			return m, false, errMissionNotFound
		}
		if err := fn(&m); err != nil {
			return m, true, err
		}
		return m, true, nil
	})
}

var errMissionNotFound = errors.New("mission not found")

func cotKey(mission, uid string) string { return mission + "\x00" + uid }

// SetCoT keeps a copy of an object in a mission, or none when there is no room, so that nobody gets an outdated one.
func (ms *Missions) SetCoT(mission, uid string, xml []byte) error {
	err := ms.cots.Put(cotKey(mission, uid), string(xml))
	if errors.Is(err, store.ErrFull) {
		return errors.Join(err, ms.cots.Delete(cotKey(mission, uid)))
	}
	return err
}

// keepMissionCopy saves the newest event of an object for people who open the mission later.
func (s *Server) keepMissionCopy(mission, uid string, xml []byte) {
	err := s.missions.SetCoT(mission, uid, xml)
	isFull := errors.Is(err, store.ErrFull)
	wasFull := s.missions.isFull.Swap(isFull)
	switch {
	case isFull && !wasFull:
		s.log.Warn("missions keep no more copies of objects, so those come from history; delete old missions or give the server more memory", "mission", mission, "uid", uid)
	case err != nil && !isFull:
		s.log.Error("could not save a mission's copy of an object", "mission", mission, "uid", uid, "err", err)
	}
}

func (ms *Missions) CoT(mission, uid string) (string, bool) { return ms.cots.Get(cotKey(mission, uid)) }

func (ms *Missions) DeleteCoT(mission, uid string) { ms.cots.Delete(cotKey(mission, uid)) }

func (ms *Missions) DeleteAllCoT(mission string) {
	prefix := mission + "\x00"
	for _, k := range ms.cots.Keys() {
		if strings.HasPrefix(k, prefix) {
			ms.cots.Delete(k)
		}
	}
}

func (s *Server) missionUsesHash(hash string) bool {
	if s.missions == nil {
		return false
	}
	for _, m := range s.missions.All() {
		for _, c := range m.Contents {
			if c.Hash == hash {
				return true
			}
		}
	}
	return false
}

func (s *Server) missionVisible(id *Identity, m Mission) bool {
	if id == nil {
		return false
	}
	if id.Admin || len(m.Groups) == 0 {
		return true
	}
	return s.visibleTo(id, s.dir.Mask(m.Groups))
}

func itemJSON(it MissionItem) map[string]any {
	kw := it.Keywords
	if kw == nil {
		kw = []string{}
	}
	return map[string]any{
		"keywords":   kw,
		"data":       it.UID,
		"timestamp":  isoTime(it.Added),
		"creatorUid": it.CreatorUID,
		"details": map[string]any{
			"type":        it.Type,
			"callsign":    it.Callsign,
			"iconsetPath": it.IconsetPath,
			"color":       it.Color,
			"location":    map[string]any{"lat": it.Lat, "lon": it.Lon},
		},
	}
}

// missionFile finds the file a mission lists, in the version that was added to it.
func (s *Server) missionFile(c MissionContent) (Resource, bool) {
	added := func(r Resource) bool { return r.Hash == c.Hash }
	if res, ok := s.res.Find(c.UID, added); ok {
		return res, true
	}
	return s.res.Find(c.Hash, added)
}

func (s *Server) contentJSON(c MissionContent) map[string]any {
	res, ok := s.missionFile(c)
	if !ok {
		res = Resource{UID: c.UID, Hash: c.Hash}
	}
	out := map[string]any{"data": resourceJSON(res), "timestamp": isoTime(c.Added), "creatorUid": c.CreatorUID}
	if len(c.Keywords) > 0 {
		out["keywords"] = c.Keywords
	}
	return out
}

func (s *Server) changeJSON(m Mission, c MissionChange) map[string]any {
	out := map[string]any{
		"isFederatedChange": false,
		"type":              c.Type,
		"missionName":       m.Name,
		"missionGuid":       m.GUID,
		"timestamp":         isoTime(c.Time),
		"creatorUid":        c.CreatorUID,
		"serverTime":        isoTime(c.Time),
	}
	if c.Resource != nil {
		out["contentResource"] = resourceJSON(*c.Resource)
		out["contentHash"] = c.Resource.Hash
	}
	if c.Item != nil {
		out["details"] = itemJSON(*c.Item)["details"]
	}
	if c.Feed != nil {
		out["missionFeed"] = s.missionFeedJSON(*c.Feed)
	}
	if c.MapLayer != nil {
		out["mapLayer"] = c.MapLayer
	}
	if c.ContentUID != "" && c.Resource == nil && c.Feed == nil && c.MapLayer == nil {
		out["contentUid"] = c.ContentUID
	}
	return out
}

func (s *Server) logJSON(m Mission, l MissionLog) map[string]any {
	hashes := l.ContentHashes
	if hashes == nil {
		hashes = []string{}
	}
	kw := l.Keywords
	if kw == nil {
		kw = []string{}
	}
	return map[string]any{
		"id": l.ID, "content": l.Content, "creatorUid": l.CreatorUID, "entryUid": l.ID,
		"missionNames": []string{m.Name}, "servertime": isoTime(l.ServerTime), "dtg": isoTime(l.DTG),
		"created": isoTime(l.Created), "contentHashes": hashes, "keywords": kw,
	}
}

type missionOpts struct {
	changes bool
	logs    bool
	since   time.Time
	until   time.Time
}

func (s *Server) missionJSON(m Mission, o missionOpts) map[string]any {
	kw := m.Keywords
	if kw == nil {
		kw = []string{}
	}
	groups := m.Groups
	if groups == nil {
		groups = []string{}
	}
	uids := make([]map[string]any, 0, len(m.Items))
	for _, it := range m.Items {
		uids = append(uids, itemJSON(it))
	}
	contents := make([]map[string]any, 0, len(m.Contents))
	for _, c := range m.Contents {
		contents = append(contents, s.contentJSON(c))
	}
	feeds := []map[string]any{}
	for _, f := range m.Feeds {
		feeds = append(feeds, s.missionFeedJSON(f))
	}
	layers := m.MapLayers
	if layers == nil {
		layers = []MapLayer{}
	}
	ext := m.ExternalData
	if ext == nil {
		ext = []map[string]any{}
	}
	out := map[string]any{
		"name": m.Name, "description": m.Description, "chatRoom": m.ChatRoom, "baseLayer": m.BaseLayer,
		"bbox": m.BBox, "path": m.Path, "classification": m.Classification, "tool": firstNonEmpty(m.Tool, "public"),
		"keywords": kw, "creatorUid": m.CreatorUID, "createTime": isoTime(m.Created),
		"externalData": ext, "feeds": feeds, "mapLayers": layers,
		"defaultRole": roleJSON(m.DefaultRole), "inviteOnly": m.InviteOnly, "expiration": m.Expiration,
		"guid": m.GUID, "uids": uids, "contents": contents, "passwordProtected": m.PasswordHash != "",
		"groups": groups,
	}
	if m.Parent != "" {
		out["parentMission"] = m.Parent
	}
	if o.changes {
		ch := []map[string]any{}
		for _, c := range m.Changes {
			if c.isListed(o.since, o.until) {
				ch = append(ch, s.changeJSON(m, c))
			}
		}
		out["missionChanges"] = ch
	}
	if o.logs {
		logs := make([]map[string]any, 0, len(m.Logs))
		for _, l := range m.Logs {
			logs = append(logs, s.logJSON(m, l))
		}
		out["logs"] = logs
	}
	return out
}

func timeWindow(r *http.Request) (time.Time, time.Time) {
	q := r.URL.Query()
	var since, until time.Time
	if v := q.Get("secago"); v != "" {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil && n > 0 {
			since = time.Now().Add(-time.Duration(n) * time.Second)
		}
	}
	if v := q.Get("start"); v != "" {
		since, _ = cot.ParseTime(v)
	}
	if v := q.Get("end"); v != "" {
		until, _ = cot.ParseTime(v)
	}
	return since, until
}

func (s *Server) missionToken(r *http.Request) (missionClaims, bool) {
	h := r.Header.Get("Authorization")
	if scheme, cred, ok := strings.Cut(h, " "); ok && strings.EqualFold(scheme, "bearer") {
		if c, err := s.parseMissionToken(strings.TrimSpace(cred)); err == nil {
			return c, true
		}
	}
	return missionClaims{}, false
}

func (s *Server) callerUID(r *http.Request) string {
	if c, ok := s.missionToken(r); ok && c.Sub != "" {
		return c.Sub
	}
	q := r.URL.Query()
	return firstNonEmpty(q.Get("creatorUid"), q.Get("CreatorUid"), q.Get("clientUid"), q.Get("uid"))
}

func (s *Server) callerRole(r *http.Request, m Mission) string {
	id := identityOf(r)
	if id != nil && id.Admin {
		return RoleOwner
	}
	if sub := s.ownSub(r, m, s.callerUID(r)); sub != nil {
		return normalizeRole(sub.Role)
	}
	if id != nil && !id.Anon {
		for _, sub := range m.Subs {
			if sub.Username == id.Name && sub.Role == RoleOwner {
				return RoleOwner
			}
		}
		if m.CreatorUser != "" && m.CreatorUser == id.Name {
			return RoleOwner
		}
	}
	if s.hasTokenFor(r, m) {
		return normalizeRole(m.DefaultRole)
	}
	if m.protected() {
		return ""
	}
	return normalizeRole(m.DefaultRole)
}

// callerMay reports whether the caller's role in a mission allows something.
func (s *Server) callerMay(r *http.Request, m Mission, perm string) bool {
	return slices.Contains(rolePermissions[s.callerRole(r, m)], perm)
}

func (s *Server) canWriteMission(r *http.Request, m Mission) bool {
	return s.callerMay(r, m, "MISSION_WRITE")
}

func (s *Server) requirePermission(w http.ResponseWriter, r *http.Request, m Mission, perm string) bool {
	if s.callerMay(r, m, perm) {
		return true
	}
	writeJSON(w, http.StatusForbidden, map[string]string{"error": "your mission role does not allow " + perm})
	return false
}

func (s *Server) missionList(w http.ResponseWriter, r *http.Request) {
	id := identityOf(r)
	q := r.URL.Query()
	includePw := boolParam(r, "passwordProtected")
	tool := q.Get("tool")
	data := []map[string]any{}
	for _, m := range s.missions.All() {
		if !s.missionVisible(id, m) {
			continue
		}
		if m.PasswordHash != "" && !includePw {
			continue
		}
		if !missionHasTool(m.Tool, tool) {
			continue
		}
		data = append(data, s.listedMission(r, m))
	}
	writeJSON(w, http.StatusOK, s.envelope("Mission", data))
}

// errMissionNotOwner refuses a change to a mission by someone who did not create it and does not own it.
var errMissionNotOwner = errors.New("only the mission owner, its creator or an administrator can change this mission")

func validMissionName(name string) bool {
	return strings.TrimSpace(name) != "" && len(name) <= maxNameChars && !strings.ContainsAny(name, "\x00\r\n")
}

func (s *Server) missionCreate(w http.ResponseWriter, r *http.Request) {
	id := identityOf(r)
	name := strings.TrimSpace(r.PathValue("name"))
	if !validMissionName(name) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid mission name"})
		return
	}
	query := r.URL.Query()
	creator := firstNonEmpty(query.Get("creatorUid"), query.Get("uid"), query.Get("clientUid"))
	groups := splitList(query.Get("group"))
	groups = append(groups, query["groups"]...)
	if len(groups) == 0 {
		groups = s.identityGroups(id)
	}
	for _, g := range groups {
		if _, ok := s.dir.Group(g); !ok {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "group not found: " + g})
			return
		}
		if !id.Admin && !slices.Contains(s.identityGroups(id), g) {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "you are not a member of group " + g})
			return
		}
	}
	created := false
	pol := s.Config().MissionPolicy
	if _, exists := s.missions.Get(name); !exists && !id.Admin && !s.mayCreateMission(id, pol) {
		writeJSON(
			w,
			http.StatusForbidden,
			map[string]string{"error": "you are not in a group allowed to create missions"},
		)
		return
	}
	m, err := s.missions.db.Update(s.missions.key(name), func(m Mission, exists bool) (Mission, bool, error) {
		if exists {
			if !s.missionVisible(id, m) {
				return m, true, errMissionNotOwner
			}
			role := ""
			if sub := s.ownSub(r, m, creator); sub != nil {
				role = sub.Role
			}
			if !id.Admin && role != RoleOwner && !(m.CreatorUser == id.Name && !id.Anon) {
				return m, true, errMissionNotOwner
			}
			if pol.AllowGroupChange && (query.Has("group") || query.Has("groups")) {
				m.Groups = groups
			}
		} else {
			created = true
			m = Mission{
				Name:       name,
				GUID:       cot.NewUID(),
				Created:    time.Now().UTC(),
				CreatorUID: creator,
				Groups:     groups,
				Expiration: -1,
				Keywords:   []string{},
			}
			if !id.Anon {
				m.CreatorUser = id.Name
			}
			m.DefaultRole = RoleSubscriber
		}
		set := func(param string, dst *string) {
			if query.Has(param) {
				*dst = query.Get(param)
			}
		}
		set("description", &m.Description)
		set("chatRoom", &m.ChatRoom)
		set("baseLayer", &m.BaseLayer)
		set("bbox", &m.BBox)
		set("path", &m.Path)
		set("classification", &m.Classification)
		set("tool", &m.Tool)
		if m.Tool == "" {
			m.Tool = "public"
		}
		if query.Has("defaultRole") {
			if role := normalizeRole(query.Get("defaultRole")); role != "" {
				m.DefaultRole = role
			}
		}
		if query.Has("inviteOnly") {
			m.InviteOnly = boolParam(r, "inviteOnly")
		}
		if query.Has("expiration") {
			if v, err := parseInt64(query.Get("expiration")); err == nil {
				m.Expiration = v
			}
		}
		if kws := query["keywords"]; len(kws) > 0 {
			m.Keywords = splitList(strings.Join(kws, ","))
		}
		if pw := query.Get("password"); pw != "" && created {
			m.PasswordHash = HashPassword(pw)
		}
		if created {
			if creator != "" {
				m.Subs = append(
					m.Subs,
					MissionSub{ClientUID: creator, Username: id.Name, Role: RoleOwner, Created: time.Now().UTC()},
				)
			}
			m.addChange(MissionChange{Type: "CREATE_MISSION", CreatorUID: creator})
		}
		return m, true, nil
	})
	if errors.Is(err, errMissionNotOwner) {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": errMissionNotOwner.Error()})
		return
	}
	if s.saveFailed(w, "mission", err) {
		return
	}
	out := s.missionJSON(m, missionOpts{})
	if creator != "" {
		out["token"] = s.entryToken(m, creator)
		if sub := s.callerSub(r, m, creator); sub != nil {
			out["token"] = s.tokenFor(m, *sub)
		}
	}
	status := http.StatusOK
	if created {
		out["ownerRole"] = roleJSON(RoleOwner)
		status = http.StatusCreated
		s.log.Info("mission created", "name", m.Name, "by", id.Name, "client", creator)
		s.notifyMissionAll(m, "t-x-m-n", "CREATE", creator)
	}
	writeJSON(w, status, s.envelope("Mission", []any{out}))
}

func (s *Server) missionGet(w http.ResponseWriter, r *http.Request) {
	m, ok := s.loadMission(w, r)
	if !ok {
		return
	}
	since, until := timeWindow(r)
	o := missionOpts{changes: boolParam(r, "changes"), logs: boolParam(r, "logs"), since: since, until: until}
	writeJSON(w, http.StatusOK, s.envelope("Mission", []any{s.missionJSON(m, o)}))
}

func (s *Server) missionDelete(w http.ResponseWriter, r *http.Request) {
	m, ok := s.loadMission(w, r)
	if !ok {
		return
	}
	if !s.requirePermission(w, r, m, "MISSION_DELETE") {
		return
	}
	if s.Config().MissionPolicy.DeleteRequiresOwner && s.callerRole(r, m) != RoleOwner {
		writeJSON(
			w,
			http.StatusForbidden,
			map[string]string{"error": "only the mission owner can delete this mission"},
		)
		return
	}
	if err := s.missions.db.Delete(m.Name); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	s.missions.DeleteAllCoT(m.Name)
	s.log.Info("mission deleted", "name", m.Name, "by", identityOf(r).Name)
	s.notifyMissionAll(m, "t-x-m-d", "DELETE", s.callerUID(r))
	if boolParam(r, "deepDelete") {
		for _, c := range m.Contents {
			if s.missionUsesHash(c.Hash) {
				continue
			}
			if res, ok := s.res.Get(c.UID); ok && s.canEdit(identityOf(r), res) {
				err := s.res.Delete(c.UID)
				if s.saveFailed(w, "mission file", err) {
					return
				}
			}
		}
	}
	writeJSON(w, http.StatusOK, s.envelope("Mission", []any{s.missionJSON(m, missionOpts{})}))
}

func (s *Server) missionSubscribe(w http.ResponseWriter, r *http.Request) {
	id := identityOf(r)
	name := r.PathValue("name")
	if _, ok := s.missions.Get(name); !ok && strings.EqualFold(name, "citrap") && r.PathValue("guid") == "" {
		s.ensureSystemMission("citrap", "Reports", id)
	}
	m, ok := s.loadListedMission(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	uid := firstNonEmpty(q.Get("uid"), q.Get("clientUid"), s.callerUID(r))
	if uid == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "uid is required"})
		return
	}
	if s.callerSub(r, m, uid) == nil && !id.Admin && !s.hasTokenFor(r, m) {
		if status, reason := s.missionRefusal(r, m, uid); status != 0 {
			writeJSON(w, status, map[string]string{"error": reason})
			return
		}
	}
	m, err := s.missions.Update(m.Name, func(x *Mission) error {
		if s.callerSub(r, *x, uid) == nil {
			role := normalizeRole(x.DefaultRole)
			for _, inv := range x.Invites {
				if s.inviteMatches(inv, uid, id) && inv.Role != "" {
					role = normalizeRole(inv.Role)
				}
			}
			role = firstNonEmpty(x.takeUnclaimedSub(uid), role)
			x.Subs = append(
				x.Subs,
				MissionSub{ClientUID: uid, Username: id.Name, Role: role, Created: time.Now().UTC()},
			)
		}
		x.Invites = slices.DeleteFunc(x.Invites, func(inv MissionInvite) bool {
			return !inv.shared() && s.inviteMatches(inv, uid, id)
		})
		return nil
	})
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	sub := s.callerSub(r, m, uid)
	if sub == nil {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "the subscription was removed, subscribe again"})
		return
	}
	since, until := timeWindow(r)
	data := map[string]any{
		"token":      s.tokenFor(m, *sub),
		"clientUid":  uid,
		"username":   sub.Username,
		"createTime": isoTime(sub.Created),
		"role":       roleJSON(sub.Role),
		"mission":    s.missionJSON(m, missionOpts{changes: !since.IsZero(), since: since, until: until}),
	}
	s.log.Info("mission subscription", "mission", m.Name, "client", uid, "user", id.Name, "role", sub.Role)
	writeJSON(w, http.StatusCreated, s.envelope("com.bbn.marti.sync.model.MissionSubscription", data))
}

func (s *Server) missionSubscription(w http.ResponseWriter, r *http.Request) {
	m, ok := s.loadListedMission(w, r)
	if !ok {
		return
	}
	uid := firstNonEmpty(r.URL.Query().Get("uid"), s.callerUID(r))
	sub := s.callerSub(r, m, uid)
	if sub == nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "not subscribed"})
		return
	}
	token := ""
	if s.mayReadMission(r, m) {
		token = s.tokenFor(m, *sub)
	}
	writeJSON(w, http.StatusOK, s.envelope("com.bbn.marti.sync.model.MissionSubscription", map[string]any{
		"token": token, "clientUid": uid,
		"username": sub.Username, "createTime": isoTime(sub.Created), "role": roleJSON(sub.Role),
	}))
}

func (s *Server) missionUnsubscribe(w http.ResponseWriter, r *http.Request) {
	m, ok := s.loadListedMission(w, r)
	if !ok {
		return
	}
	uid := firstNonEmpty(r.URL.Query().Get("uid"), s.callerUID(r))
	sub := s.callerSub(r, m, uid)
	if sub == nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "not subscribed"})
		return
	}
	if boolParam(r, "disconnectOnly") {
		w.WriteHeader(http.StatusOK)
		return
	}
	user := sub.Username
	byOther := user != identityOf(r).Name
	_, err := s.missions.Update(m.Name, func(x *Mission) error {
		x.Subs = slices.DeleteFunc(x.Subs, func(sub MissionSub) bool {
			return sub.ClientUID == uid && sub.Username == user
		})
		if byOther {
			x.endTokens()
		}
		return nil
	})
	if s.saveFailed(w, "mission", err) {
		return
	}
	w.WriteHeader(http.StatusOK)
}

func (s *Server) missionSubscriptions(w http.ResponseWriter, r *http.Request) {
	m, ok := s.loadMission(w, r)
	if !ok {
		return
	}
	uids := []string{}
	for _, sub := range m.Subs {
		if !slices.Contains(uids, sub.ClientUID) {
			uids = append(uids, sub.ClientUID)
		}
	}
	writeJSON(w, http.StatusOK, s.envelope("MissionSubscription", uids))
}

func (s *Server) missionRoles(w http.ResponseWriter, r *http.Request) {
	m, ok := s.loadMission(w, r)
	if !ok {
		return
	}
	data := []map[string]any{}
	for _, sub := range m.Subs {
		data = append(
			data,
			map[string]any{
				"clientUid":  sub.ClientUID,
				"username":   sub.Username,
				"createTime": isoTime(sub.Created),
				"role":       roleJSON(sub.Role),
			},
		)
	}
	writeJSON(w, http.StatusOK, s.envelope("MissionSubscription", data))
}

func (s *Server) missionMyRole(w http.ResponseWriter, r *http.Request) {
	m, ok := s.loadListedMission(w, r)
	if !ok {
		return
	}
	role := s.callerRole(r, m)
	if role == "" {
		role = RoleReadOnly
	}
	writeJSON(w, http.StatusOK, s.envelope("com.bbn.marti.sync.model.MissionRole", roleJSON(role)))
}

func (s *Server) missionSetRole(w http.ResponseWriter, r *http.Request) {
	m, ok := s.loadMission(w, r)
	if !ok {
		return
	}
	if !s.requirePermission(w, r, m, "MISSION_SET_ROLE") {
		return
	}
	q := r.URL.Query()
	target := q.Get("clientUid")
	if target == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "clientUid is required"})
		return
	}
	role := ""
	if q.Get("role") != "" {
		role = normalizeRole(q.Get("role"))
	}
	if q.Get("role") != "" && role == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid role"})
		return
	}
	deviceUser := s.deviceUser(target)
	creator := s.callerUID(r)
	m, err := s.missions.Update(m.Name, func(x *Mission) error {
		x.Invites = slices.DeleteFunc(x.Invites, func(inv MissionInvite) bool {
			return strings.EqualFold(inv.Type, "clientuid") && inv.Invitee == target
		})
		if role == "" {
			before := len(x.Subs)
			x.Subs = slices.DeleteFunc(x.Subs, func(sub MissionSub) bool { return sub.ClientUID == target })
			if len(x.Subs) != before {
				x.endTokens()
			}
			return nil
		}
		found := false
		for i := range x.Subs {
			if x.Subs[i].ClientUID == target {
				x.Subs[i].Role = role
				found = true
			}
		}
		if !found {
			x.Invites = append(x.Invites, MissionInvite{
				Type: "clientUid", Invitee: target, Role: role, Username: deviceUser, CreatorUID: creator, Created: time.Now().UTC(),
			})
		}
		return nil
	})
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	e := s.missionEvent(m, "t-x-m-r", "INVITE", s.callerUID(r))
	if role != "" {
		addRoleXML(e.Detail.Child("mission"), role)
	}
	s.sendToUID(target, e)
	w.WriteHeader(http.StatusOK)
}

func addRoleXML(mission *xmltree.Node, role string) {
	rn := mission.AddNew("role", "type", role)
	perms := rn.AddNew("permissions")
	for _, p := range rolePermissions[role] {
		perms.AddNew("permission", "type", p)
	}
}

func (s *Server) missionContentsAdd(w http.ResponseWriter, r *http.Request) {
	m, ok := s.loadMission(w, r)
	if !ok {
		return
	}
	if !s.requirePermission(w, r, m, "MISSION_WRITE") {
		return
	}
	var body struct {
		Hashes []string `json:"hashes"`
		UIDs   []string `json:"uids"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4<<20)).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "expected JSON with hashes and/or uids"})
		return
	}
	creator := s.callerUID(r)
	var newRes []Resource
	var newItems []MissionItem
	copies, err := s.missionCopies(r, body.UIDs)
	if err != nil {
		apiError(w, http.StatusServiceUnavailable, err)
		return
	}
	for _, h := range body.Hashes {
		if _, ok := s.visibleFile(identityOf(r), h); !ok {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "no file with hash " + h})
			return
		}
	}
	m, err = s.missions.Update(m.Name, func(x *Mission) error {
		for _, h := range body.Hashes {
			res, _ := s.visibleFile(identityOf(r), h)
			if slices.ContainsFunc(x.Contents, func(c MissionContent) bool { return c.Hash == res.Hash }) {
				continue
			}
			x.Contents = append(
				x.Contents,
				MissionContent{UID: res.UID, Hash: res.Hash, CreatorUID: creator, Added: time.Now().UTC()},
			)
			rc := res
			x.addChange(MissionChange{Type: "ADD_CONTENT", CreatorUID: creator, ContentUID: res.UID, Resource: &rc})
			newRes = append(newRes, res)
		}
		for _, uid := range body.UIDs {
			if x.item(uid) != nil {
				continue
			}
			it := newMissionItem(uid, creator, copies[uid])
			x.Items = append(x.Items, it)
			ic := it
			x.addChange(MissionChange{Type: "ADD_CONTENT", CreatorUID: creator, ContentUID: uid, Item: &ic})
			newItems = append(newItems, it)
		}
		return nil
	})
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	for _, it := range newItems {
		if xml := copies[it.UID]; xml != nil {
			s.keepMissionCopy(m.Name, it.UID, xml)
		}
	}
	for _, res := range newRes {
		s.notifyMissionChange(m, "ADD_CONTENT", creator, &res, nil)
	}
	for _, it := range newItems {
		s.notifyMissionChange(m, "ADD_CONTENT", creator, nil, &it)
	}
	writeJSON(w, http.StatusOK, s.envelope("Mission", []any{s.missionJSON(m, missionOpts{})}))
}

// newMissionItem describes an object for a mission, with details from its newest event when there is one.
func newMissionItem(uid, creator string, xml []byte) MissionItem {
	it := MissionItem{UID: uid, CreatorUID: creator, Added: time.Now().UTC()}
	if e, err := cot.Parse(xml); err == nil {
		fillItem(&it, e)
	}
	return it
}

// missionCopies returns the newest events of objects from live traffic or else history, without those sent to named people because a mission shows its objects to all its members.
func (s *Server) missionCopies(r *http.Request, uids []string) (map[string][]byte, error) {
	id := identityOf(r)
	out := map[string][]byte{}
	var stored []string
	for _, uid := range uids {
		if live := s.visibleEvent(id, uid); live != nil && !live.direct {
			out[uid] = live.XML()
		} else {
			stored = append(stored, uid)
		}
	}
	if len(stored) == 0 {
		return out, nil
	}
	mayRead := s.historyFilter(id)
	forEverybodyInAGroup := func(a historyAudience) bool { return !a.direct && (mayRead == nil || mayRead(a)) }
	found, err := s.history.Query(historyQuery{UIDs: stored, Latest: true, Can: forEverybodyInAGroup, Memory: requestMemoryOf(r.Context())})
	for _, hit := range found.hits {
		out[hit.uid] = []byte(hit.xml)
	}
	return out, err
}

func fillItem(it *MissionItem, e *cot.Event) {
	it.Type = e.Type
	it.Callsign = firstNonEmpty(e.Callsign(), it.Callsign)
	it.Lat, it.Lon = e.Point.Lat, e.Point.Lon
	if ic := e.D("usericon"); ic != nil {
		it.IconsetPath = firstNonEmpty(ic.Attr("iconsetpath"), ic.Attr("iconsetPath"))
	}
	if c := e.D("color"); c != nil {
		it.Color = firstNonEmpty(c.Attr("argb"), c.Attr("value"))
	}
}

func (s *Server) missionContentsRemove(w http.ResponseWriter, r *http.Request) {
	m, ok := s.loadMission(w, r)
	if !ok {
		return
	}
	if !s.requirePermission(w, r, m, "MISSION_WRITE") {
		return
	}
	q := r.URL.Query()
	hash, uid := q.Get("hash"), q.Get("uid")
	creator := s.callerUID(r)
	var removedRes *Resource
	var removedItem *MissionItem
	m, err := s.missions.Update(m.Name, func(x *Mission) error {
		if hash != "" {
			idx := slices.IndexFunc(
				x.Contents,
				func(c MissionContent) bool { return c.Hash == strings.ToLower(hash) || c.UID == hash },
			)
			if idx < 0 {
				return errMissionNotFound
			}
			res, _ := s.missionFile(x.Contents[idx])
			if res.UID == "" {
				res = Resource{UID: x.Contents[idx].UID, Hash: x.Contents[idx].Hash}
			}
			x.Contents = slices.Delete(x.Contents, idx, idx+1)
			removedRes = &res
			x.addChange(
				MissionChange{Type: "REMOVE_CONTENT", CreatorUID: creator, ContentUID: res.UID, Resource: &res},
			)
		}
		if uid != "" {
			it := x.item(uid)
			if it == nil {
				return errMissionNotFound
			}
			cp := *it
			x.Items = slices.DeleteFunc(x.Items, func(i MissionItem) bool { return i.UID == uid })
			removedItem = &cp
			x.addChange(MissionChange{Type: "REMOVE_CONTENT", CreatorUID: creator, ContentUID: uid, Item: &cp})
		}
		return nil
	})
	if errors.Is(err, errMissionNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "content not found in mission"})
		return
	}
	if s.saveFailed(w, "mission", err) {
		return
	}
	if removedItem != nil {
		s.missions.DeleteCoT(m.Name, removedItem.UID)
		s.notifyMissionChange(m, "REMOVE_CONTENT", creator, nil, removedItem)
	}
	if removedRes != nil {
		s.notifyMissionChange(m, "REMOVE_CONTENT", creator, removedRes, nil)
	}
	writeJSON(w, http.StatusOK, s.envelope("Mission", []any{s.missionJSON(m, missionOpts{})}))
}

func (s *Server) missionContentsPackage(w http.ResponseWriter, r *http.Request) {
	m, ok := s.loadMission(w, r)
	if !ok {
		return
	}
	if !s.requirePermission(w, r, m, "MISSION_WRITE") {
		return
	}
	id := identityOf(r)
	creator := s.callerUID(r)
	res, code, err := s.storeUpload(
		w,
		r,
		Resource{
			Name:       m.Name + ".zip",
			MIMEType:   "application/zip",
			Keywords:   []string{"missionpackage"},
			Tool:       "public",
			Submitter:  id.Name,
			CreatorUID: creator,
			Groups:     m.Groups,
			UID:        cot.NewUID(),
			Package:    true,
		},
	)
	if err != nil {
		writeJSON(w, code, map[string]string{"error": err.Error()})
		return
	}
	saved, err := s.missions.Update(m.Name, func(x *Mission) error {
		x.Contents = append(
			x.Contents,
			MissionContent{UID: res.UID, Hash: res.Hash, CreatorUID: creator, Added: time.Now().UTC()},
		)
		rc := res
		x.addChange(MissionChange{Type: "ADD_CONTENT", CreatorUID: creator, ContentUID: res.UID, Resource: &rc})
		return nil
	})
	if s.saveFailed(w, "mission", err) {
		return
	}
	m = saved
	s.notifyMissionChange(m, "ADD_CONTENT", creator, &res, nil)
	writeJSON(w, http.StatusOK, s.envelope("Mission", []any{s.missionJSON(m, missionOpts{})}))
}

// missionChanges lists the newest change first, with only the latest one of each item unless every step is asked for.
func (s *Server) missionChanges(w http.ResponseWriter, r *http.Request) {
	m, ok := s.loadMission(w, r)
	if !ok {
		return
	}
	since, until := timeWindow(r)
	showsEveryStep := strings.EqualFold(r.URL.Query().Get("squashed"), "false")
	seen := map[string]bool{}
	data := []map[string]any{}
	for _, c := range slices.Backward(m.Changes) {
		if !c.isListed(since, until) || (!showsEveryStep && seen[c.ContentUID]) {
			continue
		}
		seen[c.ContentUID] = c.ContentUID != ""
		data = append(data, s.changeJSON(m, c))
	}
	writeJSON(w, http.StatusOK, s.envelope("MissionChange", data))
}

func (s *Server) missionCoT(w http.ResponseWriter, r *http.Request) {
	m, ok := s.loadMission(w, r)
	if !ok {
		return
	}
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?><events>`)
	for _, it := range m.Items {
		if x, ok := s.missions.CoT(m.Name, it.UID); ok {
			b.WriteString(x)
		} else if c := s.visibleEvent(identityOf(r), it.UID); c != nil {
			b.Write(c.XML())
		}
	}
	b.WriteString("</events>")
	writeXML(w, http.StatusOK, b.String())
}

func (s *Server) missionKML(w http.ResponseWriter, r *http.Request) {
	m, ok := s.loadMission(w, r)
	if !ok {
		return
	}
	var b strings.Builder
	b.WriteString(
		`<?xml version="1.0" encoding="UTF-8"?><kml xmlns="http://www.opengis.net/kml/2.2"><Document><name>` + kmlEscape(
			m.Name,
		) + `</name>`,
	)
	for _, it := range m.Items {
		b.WriteString(
			`<Placemark><name>` + kmlEscape(
				firstNonEmpty(it.Callsign, it.UID),
			) + `</name><description>` + kmlEscape(
				it.Type,
			) + `</description><Point><coordinates>` +
				cot.FormatFloat(
					it.Lon,
				) + "," + cot.FormatFloat(
				it.Lat,
			) + `,0</coordinates></Point></Placemark>`,
		)
	}
	b.WriteString(`</Document></kml>`)
	w.Header().Set("Content-Type", "application/vnd.google-earth.kml+xml")
	w.Header().Set("Content-Disposition", `attachment; filename="`+safeFileName(m.Name)+`.kml"`)
	w.Write([]byte(b.String()))
}

func (s *Server) missionLogs(w http.ResponseWriter, r *http.Request) {
	m, ok := s.loadMission(w, r)
	if !ok {
		return
	}
	data := make([]map[string]any, 0, len(m.Logs))
	for _, l := range m.Logs {
		data = append(data, s.logJSON(m, l))
	}
	writeJSON(w, http.StatusOK, s.envelope("com.bbn.marti.sync.model.LogEntry", data))
}

type logBody struct {
	ID            string   `json:"id"`
	Content       string   `json:"content"`
	CreatorUID    string   `json:"creatorUid"`
	MissionNames  []string `json:"missionNames"`
	DTG           string   `json:"dtg"`
	ContentHashes []string `json:"contentHashes"`
	Keywords      []string `json:"keywords"`
}

func (s *Server) missionLogCreate(w http.ResponseWriter, r *http.Request) {
	var body logBody
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&body); err != nil || len(body.MissionNames) == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "expected a log entry with missionNames"})
		return
	}
	entry := MissionLog{
		ID:            firstNonEmpty(body.ID, cot.NewUID()),
		Content:       body.Content,
		CreatorUID:    body.CreatorUID,
		ServerTime:    time.Now().UTC(),
		Created:       time.Now().UTC(),
		ContentHashes: body.ContentHashes,
		Keywords:      body.Keywords,
	}
	entry.DTG, _ = cot.ParseTime(body.DTG)
	if entry.DTG.IsZero() {
		entry.DTG = entry.ServerTime
	}
	update := r.Method == http.MethodPut && body.ID != ""
	for _, name := range body.MissionNames {
		m, ok := s.missions.Get(name)
		if !ok || !s.missionReadable(r, m) {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "mission not found: " + name})
			return
		}
		if !s.canWriteMission(r, m) {
			writeJSON(
				w,
				http.StatusForbidden,
				map[string]string{"error": "your mission role does not allow MISSION_WRITE in " + name},
			)
			return
		}
		if update && !slices.ContainsFunc(m.Logs, func(l MissionLog) bool { return l.ID == body.ID }) {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "log entry not found in " + name})
			return
		}
	}
	var out []map[string]any
	for _, name := range body.MissionNames {
		var m Mission
		if update {
			saved, err := s.missions.Update(name, func(x *Mission) error {
				for i := range x.Logs {
					if x.Logs[i].ID == body.ID {
						x.Logs[i].Content = body.Content
						x.Logs[i].Keywords = body.Keywords
						x.Logs[i].ContentHashes = body.ContentHashes
						if body.DTG != "" {
							x.Logs[i].DTG = entry.DTG
						}
						entry = x.Logs[i]
					}
				}
				return nil
			})
			if s.saveFailed(w, "mission log", err) {
				return
			}
			m = saved
		} else {
			saved, err := s.missions.Update(name, func(x *Mission) error {
				x.Logs = append(x.Logs, entry)
				x.addChange(MissionChange{Type: "CHANGE", CreatorUID: body.CreatorUID})
				return nil
			})
			if s.saveFailed(w, "mission log", err) {
				return
			}
			m = saved
		}
		out = append(out, s.logJSON(m, entry))
		s.rolMissionLog(m, entry, false)
		e := s.missionEvent(m, "t-x-m-c-l", "CHANGE", body.CreatorUID)
		s.sendToSubscribers(m, e, "")
	}
	status := http.StatusCreated
	if r.Method == http.MethodPut {
		status = http.StatusOK
	}
	writeJSON(w, status, s.envelope("com.bbn.marti.sync.model.LogEntry", out))
}

func (s *Server) missionLogDelete(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	found, refused := false, false
	for _, m := range s.missions.All() {
		if !s.missionReadable(r, m) {
			continue
		}
		if slices.ContainsFunc(m.Logs, func(l MissionLog) bool { return l.ID == id }) {
			if !s.canWriteMission(r, m) {
				refused = true
				continue
			}
			_, err := s.missions.Update(m.Name, func(x *Mission) error {
				x.Logs = slices.DeleteFunc(x.Logs, func(l MissionLog) bool { return l.ID == id })
				return nil
			})
			if s.saveFailed(w, "mission log", err) {
				return
			}
			s.rolMissionLog(m, MissionLog{ID: id}, true)
			found = true
		}
	}
	if !found && refused {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "your mission role does not allow MISSION_WRITE"})
		return
	}
	if !found {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "log entry not found"})
		return
	}
	w.WriteHeader(http.StatusOK)
}

func (s *Server) missionLogGet(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	for _, m := range s.missions.All() {
		if !s.missionReadable(r, m) {
			continue
		}
		for _, l := range m.Logs {
			if l.ID == id {
				writeJSON(w, http.StatusOK, s.envelope("com.bbn.marti.sync.model.LogEntry", []any{s.logJSON(m, l)}))
				return
			}
		}
	}
	writeJSON(w, http.StatusNotFound, map[string]string{"error": "log entry not found"})
}

func (s *Server) missionAllLogs(w http.ResponseWriter, r *http.Request) {
	data := []map[string]any{}
	for _, m := range s.missions.All() {
		if !s.missionReadable(r, m) {
			continue
		}
		for _, l := range m.Logs {
			data = append(data, s.logJSON(m, l))
		}
	}
	writeJSON(w, http.StatusOK, s.envelope("com.bbn.marti.sync.model.LogEntry", data))
}

func (s *Server) missionKeywordList(w http.ResponseWriter, r *http.Request) {
	m, ok := s.loadMission(w, r)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, s.envelope("Keyword", append([]string{}, m.Keywords...)))
}

func (s *Server) missionKeywords(w http.ResponseWriter, r *http.Request) {
	m, ok := s.loadMission(w, r)
	if !ok {
		return
	}
	if !s.requirePermission(w, r, m, "MISSION_WRITE") {
		return
	}
	var kws []string
	if r.Method == http.MethodPut {
		if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&kws); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "expected a JSON list of keywords"})
			return
		}
	}
	single := r.PathValue("keyword")
	saved, err := s.missions.Update(m.Name, func(x *Mission) error {
		switch {
		case r.Method == http.MethodPut:
			x.Keywords = uniqueSorted(append(x.Keywords, kws...))
		case single != "":
			x.Keywords = slices.DeleteFunc(x.Keywords, func(k string) bool { return k == single })
		default:
			x.Keywords = []string{}
		}
		x.addChange(MissionChange{Type: "CHANGE", CreatorUID: s.callerUID(r)})
		return nil
	})
	if s.saveFailed(w, "mission keywords", err) {
		return
	}
	m = saved
	s.sendToSubscribers(m, s.missionEvent(m, "t-x-m-c-k", "CHANGE", s.callerUID(r)), "")
	writeJSON(w, http.StatusOK, s.envelope("Mission", []any{s.missionJSON(m, missionOpts{})}))
}

func (s *Server) missionPassword(w http.ResponseWriter, r *http.Request) {
	m, ok := s.loadMission(w, r)
	if !ok {
		return
	}
	if !s.requirePermission(w, r, m, "MISSION_SET_PASSWORD") {
		return
	}
	pw := r.URL.Query().Get("password")
	if r.Method == http.MethodPut && pw == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "password is required"})
		return
	}
	_, err := s.missions.Update(m.Name, func(x *Mission) error {
		if r.Method == http.MethodDelete {
			x.PasswordHash = ""
		} else {
			x.PasswordHash = HashPassword(pw)
		}
		x.endTokens()
		return nil
	})
	if s.saveFailed(w, "mission password", err) {
		return
	}
	w.WriteHeader(http.StatusOK)
}

func (s *Server) missionExpiration(w http.ResponseWriter, r *http.Request) {
	m, ok := s.loadMission(w, r)
	if !ok {
		return
	}
	if !s.requirePermission(w, r, m, "MISSION_SET_PASSWORD") {
		return
	}
	exp, err := parseInt64(r.URL.Query().Get("expiration"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "expiration must be seconds since 1970 or -1"})
		return
	}
	saved, err := s.missions.Update(m.Name, func(x *Mission) error {
		x.Expiration = exp
		return nil
	})
	if s.saveFailed(w, "mission", err) {
		return
	}
	s.rolMissionExpiration(saved)
	w.WriteHeader(http.StatusOK)
}

func (s *Server) inviteMatches(inv MissionInvite, uid string, id *Identity) bool {
	if owner := s.deviceUser(uid); owner != "" && id != nil && id.Name != owner {
		return false
	}
	switch strings.ToLower(inv.Type) {
	case "clientuid":
		return inv.Invitee == uid && (inv.Username == "" || id != nil && id.Name == inv.Username)
	case "callsign":
		if dev, ok := s.devices.Get(uid); ok {
			return strings.EqualFold(dev.Callsign, inv.Invitee)
		}
	case "username":
		return id != nil && !id.Anon && id.Name == s.dir.savedName(inv.Invitee)
	case "group":
		return id != nil && slices.Contains(s.identityGroups(id), inv.Invitee)
	case "team":
		if dev, ok := s.devices.Get(uid); ok {
			return strings.EqualFold(dev.Team, inv.Invitee)
		}
	}
	return false
}

func (s *Server) isInvited(m Mission, uid string, id *Identity) bool {
	for _, inv := range m.Invites {
		if s.inviteMatches(inv, uid, id) {
			return true
		}
	}
	return false
}

func (s *Server) missionInvite(w http.ResponseWriter, r *http.Request) {
	m, ok := s.loadMission(w, r)
	if !ok {
		return
	}
	if !s.requirePermission(w, r, m, "MISSION_WRITE") {
		return
	}
	creator := s.callerUID(r)
	var invites []MissionInvite
	if r.Method == http.MethodPost {
		var body []struct {
			Type    string `json:"type"`
			Invitee string `json:"invitee"`
			Role    struct {
				Type string `json:"type"`
			} `json:"role"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "expected a JSON list of invitations"})
			return
		}
		for _, b := range body {
			invites = append(
				invites,
				MissionInvite{
					Type:       b.Type,
					Invitee:    b.Invitee,
					Role:       normalizeRole(b.Role.Type),
					CreatorUID: creator,
					Created:    time.Now().UTC(),
				},
			)
		}
	} else {
		invites = append(invites, MissionInvite{
			Type:       r.PathValue("type"),
			Invitee:    r.PathValue("invitee"),
			Role:       normalizeRole(r.URL.Query().Get("role")),
			CreatorUID: creator,
			Created:    time.Now().UTC(),
		})
	}
	for _, inv := range invites {
		switch strings.ToLower(inv.Type) {
		case "clientuid", "callsign", "username", "group", "team":
		default:
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid invitation type " + inv.Type})
			return
		}
		if !s.mayGrantRole(r, m, inv.Role) {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "your mission role does not allow inviting someone as " + inv.Role})
			return
		}
	}
	saved, err := s.missions.Update(m.Name, func(x *Mission) error {
		for _, inv := range invites {
			x.Invites = slices.DeleteFunc(x.Invites, func(old MissionInvite) bool {
				return strings.EqualFold(old.Type, inv.Type) && old.Invitee == inv.Invitee
			})
			x.Invites = append(x.Invites, inv)
		}
		return nil
	})
	if s.saveFailed(w, "mission invitation", err) {
		return
	}
	m = saved
	for _, inv := range invites {
		s.deliverInvite(m, inv)
	}
	w.WriteHeader(http.StatusOK)
}

func (s *Server) deliverInvite(m Mission, inv MissionInvite) {
	role := firstNonEmpty(inv.Role, normalizeRole(m.DefaultRole))
	build := func(uid string) *cot.Event {
		e := s.missionEvent(m, "t-x-m-i", "INVITE", inv.CreatorUID)
		mn := e.Detail.Child("mission")
		mn.SetAttr("token", s.entryToken(m, uid))
		addRoleXML(mn, role)
		return e
	}
	for _, c := range s.hub.Clients() {
		if c.Relay {
			continue
		}
		uid := c.UID()
		if uid == "" {
			continue
		}
		info := c.Info()
		match := false
		switch strings.ToLower(inv.Type) {
		case "clientuid":
			match = uid == inv.Invitee
		case "callsign":
			match = strings.EqualFold(info.Callsign, inv.Invitee)
		case "username":
			match = c.User() == s.dir.savedName(inv.Invitee)
		case "group":
			match = slices.Contains(s.dir.Names(c.OutMask()), inv.Invitee)
		case "team":
			match = strings.EqualFold(info.Team, inv.Invitee)
		}
		if match {
			c.Send(NewMessage(build(uid), nil, nil))
		}
	}
}

func (s *Server) missionUninvite(w http.ResponseWriter, r *http.Request) {
	m, ok := s.loadMission(w, r)
	if !ok {
		return
	}
	if !s.requirePermission(w, r, m, "MISSION_WRITE") {
		return
	}
	typ, invitee := r.PathValue("type"), r.PathValue("invitee")
	_, err := s.missions.Update(m.Name, func(x *Mission) error {
		x.Invites = slices.DeleteFunc(x.Invites, func(inv MissionInvite) bool {
			return strings.EqualFold(inv.Type, typ) && inv.Invitee == invitee
		})
		return nil
	})
	if s.saveFailed(w, "mission invitation", err) {
		return
	}
	w.WriteHeader(http.StatusOK)
}

func (s *Server) missionInvitations(w http.ResponseWriter, r *http.Request) {
	id := identityOf(r)
	uid := r.URL.Query().Get("clientUid")
	only := r.PathValue("name")
	data := []map[string]any{}
	for _, m := range s.missions.All() {
		if only != "" && !strings.EqualFold(m.Name, only) {
			continue
		}
		if guid := r.PathValue("guid"); guid != "" && m.GUID != guid {
			continue
		}
		if uid == "" && !s.missionVisible(id, m) {
			continue
		}
		listsOthers := uid == "" && s.mayReadMission(r, m)
		for _, inv := range m.Invites {
			invited := s.inviteMatches(inv, uid, id)
			if !invited && !listsOthers {
				continue
			}
			token := ""
			if invited {
				token = s.entryToken(m, uid)
			}
			data = append(data, map[string]any{
				"missionName": m.Name, "missionGuid": m.GUID, "invitee": inv.Invitee, "type": inv.Type,
				"role": roleJSON(firstNonEmpty(inv.Role, m.DefaultRole)), "creatorUid": inv.CreatorUID,
				"createTime": isoTime(inv.Created), "token": token,
			})
		}
	}
	writeJSON(w, http.StatusOK, s.envelope("MissionInvitation", data))
}

func (s *Server) missionAllSubscriptions(w http.ResponseWriter, r *http.Request) {
	data := []map[string]any{}
	for _, m := range s.missions.All() {
		if !s.missionReadable(r, m) {
			continue
		}
		for _, sub := range m.Subs {
			data = append(
				data,
				map[string]any{
					"missionName": m.Name,
					"missionGuid": m.GUID,
					"clientUid":   sub.ClientUID,
					"username":    sub.Username,
					"createTime":  isoTime(sub.Created),
					"role":        roleJSON(sub.Role),
				},
			)
		}
	}
	writeJSON(w, http.StatusOK, s.envelope("MissionSubscription", data))
}

func (s *Server) missionContacts(w http.ResponseWriter, r *http.Request) {
	m, ok := s.loadMission(w, r)
	if !ok {
		return
	}
	data := []map[string]any{}
	for _, sub := range m.Subs {
		dev, _ := s.devices.Get(sub.ClientUID)
		data = append(
			data,
			map[string]any{
				"uid":           sub.ClientUID,
				"callsign":      dev.Callsign,
				"username":      sub.Username,
				"team":          dev.Team,
				"role":          dev.Role,
				"lastEventTime": isoTime(dev.LastSeen),
				"lastStatus":    firstNonEmpty(dev.LastStatus, "Disconnected"),
			},
		)
	}
	writeJSON(w, http.StatusOK, data)
}

// isUnder reports whether a mission is the named one or has it as a parent at any level.
func (ms *Missions) isUnder(m Mission, name string) bool {
	seen := map[string]bool{}
	for !seen[m.Name] {
		if strings.EqualFold(m.Name, name) {
			return true
		}
		seen[m.Name] = true
		parent, ok := ms.Get(m.Parent)
		if m.Parent == "" || !ok {
			return false
		}
		m = parent
	}
	return false
}

func (s *Server) missionSetParent(w http.ResponseWriter, r *http.Request) {
	m, ok := s.loadMission(w, r)
	if !ok {
		return
	}
	if !s.requirePermission(w, r, m, "MISSION_WRITE") {
		return
	}
	parent := r.PathValue("parent")
	if r.Method == http.MethodPut {
		p, ok := s.missions.Get(parent)
		if !ok || !s.missionReadable(r, p) {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "parent mission not found"})
			return
		}
		if s.missions.isUnder(p, m.Name) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "a mission cannot be its own parent"})
			return
		}
		parent = p.Name
	} else {
		parent = ""
	}
	saved, err := s.missions.Update(m.Name, func(x *Mission) error {
		x.Parent = parent
		return nil
	})
	if s.saveFailed(w, "mission", err) {
		return
	}
	s.rolMissionParent(saved)
	w.WriteHeader(http.StatusOK)
}

func (s *Server) missionParent(w http.ResponseWriter, r *http.Request) {
	m, ok := s.loadMission(w, r)
	if !ok {
		return
	}
	if m.Parent == "" {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "no parent mission"})
		return
	}
	p, ok := s.missions.Get(m.Parent)
	if !ok || !s.missionVisible(identityOf(r), p) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "no parent mission"})
		return
	}
	writeJSON(w, http.StatusOK, s.envelope("Mission", s.listedMission(r, p)))
}

func (s *Server) missionChildren(w http.ResponseWriter, r *http.Request) {
	m, ok := s.loadMission(w, r)
	if !ok {
		return
	}
	data := []map[string]any{}
	for _, c := range s.missions.All() {
		if strings.EqualFold(c.Parent, m.Name) && s.missionVisible(identityOf(r), c) {
			data = append(data, s.listedMission(r, c))
		}
	}
	writeJSON(w, http.StatusOK, s.envelope("Mission", data))
}

func (s *Server) missionExternalData(w http.ResponseWriter, r *http.Request) {
	m, ok := s.loadMission(w, r)
	if !ok {
		return
	}
	if !s.requirePermission(w, r, m, "MISSION_WRITE") {
		return
	}
	idParam := r.PathValue("id")
	var body map[string]any
	if r.Method == http.MethodPost {
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "expected JSON"})
			return
		}
		if body == nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "expected a JSON object"})
			return
		}
		if _, ok := body["id"]; !ok {
			body["id"] = cot.NewUID()
		}
		idParam = fmt.Sprint(body["id"])
	}
	sameID := func(d map[string]any) bool { return fmt.Sprint(d["id"]) == idParam }
	saved, err := s.missions.Update(m.Name, func(x *Mission) error {
		if r.Method == http.MethodDelete {
			x.ExternalData = slices.DeleteFunc(x.ExternalData, sameID)
		} else if i := slices.IndexFunc(x.ExternalData, sameID); i >= 0 {
			x.ExternalData[i] = body
		} else {
			x.ExternalData = append(x.ExternalData, body)
		}
		x.addChange(MissionChange{Type: "CHANGE", CreatorUID: s.callerUID(r)})
		return nil
	})
	if s.saveFailed(w, "mission", err) {
		return
	}
	m = saved
	s.sendToSubscribers(m, s.missionEvent(m, "t-x-m-c-e", "CHANGE", s.callerUID(r)), "")
	writeJSON(w, http.StatusOK, s.envelope("Mission", []any{s.missionJSON(m, missionOpts{})}))
}

func (s *Server) missionArchiveGet(w http.ResponseWriter, r *http.Request) {
	m, ok := s.loadMission(w, r)
	if !ok {
		return
	}
	entries, err := s.missionArchive(r, m)
	if err != nil {
		apiError(w, http.StatusServiceUnavailable, err)
		return
	}
	s.answerZip(w, r, safeFileName(m.Name)+".zip", entries)
}

func (s *Server) missionEvent(m Mission, cotType, msgType, author string) *cot.Event {
	e := cot.New(cot.NewUID(), cotType, "h-g-i-g-o", cot.ControlStale)
	e.Access = "Undefined"
	e.Point.Hae = 0
	mn := e.Detail.AddNew(
		"mission",
		"type",
		msgType,
		"tool",
		firstNonEmpty(m.Tool, "public"),
		"name",
		m.Name,
		"guid",
		m.GUID,
	)
	if author != "" {
		mn.SetAttr("authorUid", author)
	}
	return e
}

func (s *Server) changeXML(m Mission, typ, author string, res *Resource, it *MissionItem) *xmltree.Node {
	mc := xmltree.New("MissionChange")
	text := func(name, v string) { mc.AddNew(name).Text = v }
	if res != nil {
		cr := mc.AddNew("contentResource")
		add := func(name, v string) { cr.AddNew(name).Text = v }
		add("creatorUid", res.CreatorUID)
		add("expiration", strconv.FormatInt(res.Expiration, 10))
		add("groupVector", "0")
		add("hash", res.Hash)
		for _, k := range res.Keywords {
			add("keywords", k)
		}
		add("mimeType", res.MIMEType)
		add("name", res.Name)
		add("size", strconv.FormatInt(res.Size, 10))
		add("submissionTime", isoTime(res.Submitted))
		add("submitter", res.Submitter)
		add("tool", firstNonEmpty(res.Tool, "public"))
		add("uid", res.UID)
		text("contentUid", res.UID)
	}
	if it != nil {
		d := mc.AddNew("details", "type", it.Type)
		if it.Callsign != "" {
			d.SetAttr("callsign", it.Callsign)
		}
		if it.Color != "" {
			d.SetAttr("color", it.Color)
		}
		if it.IconsetPath != "" {
			d.SetAttr("iconsetPath", it.IconsetPath)
		}
		d.AddNew("location", "lat", cot.FormatFloat(it.Lat), "lon", cot.FormatFloat(it.Lon))
		text("contentUid", it.UID)
	}
	text("creatorUid", author)
	text("isFederatedChange", "false")
	text("missionGuid", m.GUID)
	text("missionName", m.Name)
	text("timestamp", cot.FormatTime(time.Now()))
	text("type", typ)
	return mc
}

func (s *Server) notifyMissionChange(m Mission, typ, author string, res *Resource, it *MissionItem) {
	s.notifyMissionChangeLocal(m, typ, author, res, it)
	s.rolMissionChanged(m, typ, author, res, it)
}

func (s *Server) notifyMissionChangeLocal(m Mission, typ, author string, res *Resource, it *MissionItem) {
	e := s.missionEvent(m, "t-x-m-c", "CHANGE", author)
	e.Detail.Child("mission").AddNew("MissionChanges").Add(s.changeXML(m, typ, author, res, it))
	s.sendToSubscribers(m, e, "")
}

func (s *Server) notifyMissionAll(m Mission, cotType, msgType, author string) {
	s.notifyMissionAllLocal(m, cotType, msgType, author)
	switch msgType {
	case "CREATE":
		s.rolMissionCreated(m)
	case "DELETE":
		s.rolMissionDeleted(m, author)
	}
}

func (s *Server) notifyMissionAllLocal(m Mission, cotType, msgType, author string) {
	e := s.missionEvent(m, cotType, msgType, author)
	msg := NewMessage(e, nil, s.dir.Mask(m.Groups))
	msg.NoReplay = true
	if len(m.Groups) == 0 {
		msg.Everyone = true
	}
	s.hub.broadcast(msg)
}

func (s *Server) sendToUID(uid string, e *cot.Event) bool {
	c := s.hub.ByUID(uid)
	if c == nil {
		return false
	}
	return c.Send(NewMessage(e, nil, nil))
}

func (s *Server) sendToSubscribers(m Mission, e *cot.Event, exceptUID string) {
	msg := NewMessage(e, nil, nil)
	msg.NoReplay = true
	s.deliverToSubscribers(m, msg, exceptUID)
}

func (s *Server) deliverToSubscribers(m Mission, msg *Message, exceptUID string) {
	s.clusterMissionDeliver(m, msg, exceptUID)
	sent := map[*Client]bool{}
	for _, sub := range m.Subs {
		if sub.ClientUID == exceptUID {
			continue
		}
		if c := s.hub.ByUID(sub.ClientUID); c != nil && c != msg.Source && !sent[c] {
			sent[c] = true
			c.Send(msg)
		}
	}
}

// relayMayWrite reports whether an event that came through a link, input or federate may change the mission.
func (s *Server) relayMayWrite(m Mission, msg *Message) bool {
	switch msg.Source.Kind {
	case KindFederation:
		return msg.Source.fedPol().missionAllowed(m.Name) && s.acceptsFederated(m, s.dir.Names(msg.Groups))
	case KindPeer:
		return s.groupsOverlap(m.Groups, s.dir.Names(msg.Groups))
	}
	return !m.protected() && s.groupsOverlap(m.Groups, s.dir.Names(msg.Groups))
}

// missionAt finds the mission an event is addressed to, by name first and then by its ID.
func (s *Server) missionAt(to cot.Dest) (Mission, bool) {
	if to.Mission != "" {
		return s.missions.Get(to.Mission)
	}
	return s.missions.ByGUID(to.MissionGUID)
}

func (s *Server) onMissionCoT(msg *Message, missions []cot.Dest) {
	if fromCluster(msg) {
		return
	}
	e := msg.Event
	sender := ""
	if msg.Source != nil {
		sender = msg.Source.UID()
	}
	for _, to := range missions {
		m, ok := s.missionAt(to)
		if !ok {
			continue
		}
		if msg.Source != nil && !msg.Source.Relay {
			id := msg.Source.Identity()
			role := ""
			if sub := m.userSub(sender, id); sub != nil {
				role = sub.Role
			} else if s.missionVisible(id, m) && !m.protected() &&
				!s.Config().MissionPolicy.StrictUIDMembership {
				role = normalizeRole(m.DefaultRole)
			}
			if id != nil && id.Admin {
				role = RoleOwner
			}
			if !slices.Contains(rolePermissions[role], "MISSION_WRITE") {
				continue
			}
		}
		if msg.Source != nil && msg.Source.Relay && !s.relayMayWrite(m, msg) {
			continue
		}
		if e.IsChat() || (e.IsControl() && !e.IsDelete()) {
			s.deliverToSubscribers(m, msg, "")
			continue
		}
		if e.IsDelete() {
			for _, l := range e.Links() {
				var removed *MissionItem
				saved, err := s.missions.Update(m.Name, func(x *Mission) error {
					if it := x.item(l.UID); it != nil {
						cp := *it
						removed = &cp
						x.Items = slices.DeleteFunc(x.Items, func(i MissionItem) bool { return i.UID == l.UID })
						x.addChange(
							MissionChange{Type: "REMOVE_CONTENT", CreatorUID: sender, ContentUID: l.UID, Item: &cp},
						)
					}
					return nil
				})
				if errors.Is(err, errMissionNotFound) {
					break
				}
				if err != nil {
					s.log.Error("could not save a removal in a mission", "mission", m.Name, "uid", l.UID, "err", err)
				}
				m = saved
				if removed != nil {
					s.missions.DeleteCoT(m.Name, l.UID)
					s.notifyMissionChange(m, "REMOVE_CONTENT", sender, nil, removed)
				}
			}
			s.deliverToSubscribers(m, msg, "")
			continue
		}
		var added *MissionItem
		m, err := s.missions.Update(m.Name, func(x *Mission) error {
			if it := x.item(e.UID); it != nil {
				fillItem(it, e)
				return nil
			}
			it := MissionItem{UID: e.UID, CreatorUID: sender, Added: time.Now().UTC()}
			fillItem(&it, e)
			x.Items = append(x.Items, it)
			cp := it
			added = &cp
			x.addChange(MissionChange{Type: "ADD_CONTENT", CreatorUID: sender, ContentUID: e.UID, Item: &cp})
			return nil
		})
		if errors.Is(err, errMissionNotFound) {
			continue
		}
		if err != nil {
			s.log.Error("could not save an object in a mission", "mission", m.Name, "uid", e.UID, "err", err)
		}
		s.keepMissionCopy(m.Name, e.UID, msg.XML())
		s.deliverToSubscribers(m, msg, "")
		if added != nil {
			s.notifyMissionChange(m, "ADD_CONTENT", sender, nil, added)
		}
	}
}

func (s *Server) ensureSystemMission(name, desc string, id *Identity) {
	s.missions.db.Update(name, func(m Mission, exists bool) (Mission, bool, error) {
		if exists {
			return m, true, nil
		}
		m = Mission{
			Name:        name,
			GUID:        cot.NewUID(),
			Description: desc,
			Tool:        "public",
			Created:     time.Now().UTC(),
			DefaultRole: RoleSubscriber,
			Expiration:  -1,
			Keywords:    []string{},
		}
		if id != nil && !id.Anon {
			m.Groups = s.identityGroups(id)
		}
		return m, true, nil
	})
}

func (s *Server) expireMissions() {
	now := time.Now().Unix()
	days := s.Config().Retention.MissionDays
	for _, m := range s.missions.All() {
		expired := m.Expiration > 0 && m.Expiration < now
		if !expired && days > 0 && !builtInMission(m.Name) {
			last := m.Created
			if n := len(m.Changes); n > 0 {
				last = m.Changes[n-1].Time
			}
			expired = time.Since(last) > time.Duration(days)*24*time.Hour
		}
		if expired {
			s.missions.db.Delete(m.Name)
			s.missions.DeleteAllCoT(m.Name)
			s.log.Info("mission expired", "name", m.Name)
		}
	}
}
