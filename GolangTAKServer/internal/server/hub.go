package server

import (
	"log/slog"
	"maps"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/cot"
	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/memory"
)

// Subscriber gets every message that its filter lets through, where Next takes them out.
type Subscriber struct {
	*memory.Queue[*Message]
	filter func(*Message) bool
	drops  atomic.Uint64
}

type Hub struct {
	srv         *Server
	log         *slog.Logger
	mu          sync.RWMutex
	clients     map[uint64]*Client
	byUID       map[string]*Client
	byCallsign  map[string]*Client
	nextID      atomic.Uint64
	cmu         sync.Mutex
	cache       *newestEvents
	emu         sync.Mutex
	emergency   *newestEvents
	smu         sync.RWMutex
	subs        map[*Subscriber]struct{}
	Events      atomic.Uint64
	Delivered   atomic.Uint64
	Bytes       atomic.Uint64
	RateDropped atomic.Uint64
	RateRefused atomic.Uint64
	limits      atomic.Pointer[RateLimitConfig]
	vbm         atomic.Pointer[VBMConfig]
	fedHub      atomic.Pointer[FederationHubConfig]
	qos         atomic.Pointer[QoSConfig]
	nonRelay    atomic.Int64
	connects    connLimiter
	queueLen    int
	maxClients  int
	OnIdentify  func(c *Client)
	OnCoT       func(m *Message)
	OnMissions  func(m *Message, missions []cot.Dest)
	Inject      func(m *Message)
	Filter      func(m *Message) bool
	OnOffline   func(dest cot.Dest, m *Message)
	OnRemove    func(c *Client)
	// OnAlert and OnAlertEnd are called in order while the alerts are locked.
	OnAlert    func(m *Message)
	OnAlertEnd func(alert *Message)
}

func NewHub(srv *Server, log *slog.Logger, queueLen, maxClients, cacheLimit int) *Hub {
	return &Hub{
		srv:        srv,
		log:        log,
		clients:    map[uint64]*Client{},
		byUID:      map[string]*Client{},
		byCallsign: map[string]*Client{},
		cache:      newNewestEvents(cacheLimit, memory.NewestEventsBytes),
		emergency:  newNewestEvents(cacheLimit, memory.AlertsBytes),
		subs:       map[*Subscriber]struct{}{},
		queueLen:   queueLen,
		maxClients: maxClients,
	}
}

func (h *Hub) NewClient(kind, remote string, id *Identity) *Client {
	c := &Client{
		ID:        h.nextID.Add(1),
		Kind:      kind,
		Remote:    remote,
		Connected: time.Now(),
		out:       memory.NewQueue[*Message](memory.Waiting, h.queueLen),
		closed:    make(chan struct{}),
		hub:       h,
		remote:    map[string]remoteContact{},
	}
	if id != nil {
		c.SetIdentity(id)
	}
	switch kind {
	case KindPeer, KindFederation, KindMesh, KindUDP, KindAPI, KindMeshtastic:
		c.Relay = true
	}
	return c
}

func (h *Hub) Add(c *Client) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !c.Relay && h.maxClients > 0 && h.countLocked() >= h.maxClients {
		return false
	}
	h.clients[c.ID] = c
	h.nonRelay.Store(int64(h.countLocked()))
	return true
}

func (h *Hub) countLocked() int {
	n := 0
	for _, c := range h.clients {
		if !c.Relay {
			n++
		}
	}
	return n
}

func (h *Hub) Count() int {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.countLocked()
}

func (h *Hub) CountFrom(ip string) int {
	h.mu.RLock()
	defer h.mu.RUnlock()
	n := 0
	for _, c := range h.clients {
		if !c.Relay && remoteIP(c.Remote) == ip {
			n++
		}
	}
	return n
}

// Clients lists the open connections, without those that are closed and removed once their last message is handled.
func (h *Hub) Clients() []*Client {
	h.mu.RLock()
	out := make([]*Client, 0, len(h.clients))
	for _, c := range h.clients {
		if !c.IsClosed() {
			out = append(out, c)
		}
	}
	h.mu.RUnlock()
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

func (h *Hub) Client(id uint64) *Client {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.clients[id]
}

func (h *Hub) ByUID(uid string) *Client {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.byUID[uid]
}

func (h *Hub) ByCallsign(cs string) *Client {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.byCallsign[cs]
}

func (h *Hub) Remove(c *Client) {
	h.mu.Lock()
	if _, ok := h.clients[c.ID]; !ok {
		h.mu.Unlock()
		c.Close()
		return
	}
	delete(h.clients, c.ID)
	h.nonRelay.Store(int64(h.countLocked()))
	var gone []*Message
	c.mu.Lock()
	uid, cs, last := c.info.UID, c.info.Callsign, c.lastSA
	remote := c.remote
	c.remote = map[string]remoteContact{}
	c.mu.Unlock()
	if uid != "" && h.byUID[uid] == c {
		var other *Client
		for _, x := range h.clients {
			if !x.Relay && x.UID() == uid {
				other = x
				break
			}
		}
		if other != nil {
			h.byUID[uid] = other
		} else {
			delete(h.byUID, uid)
			if last != nil {
				gone = append(gone, last)
			}
		}
	}
	if cs != "" && h.byCallsign[cs] == c {
		var other *Client
		for _, x := range h.clients {
			if !x.Relay && x.Callsign() == cs {
				other = x
				break
			}
		}
		if other != nil {
			h.byCallsign[cs] = other
		} else {
			delete(h.byCallsign, cs)
		}
	}
	for ruid, contact := range remote {
		if h.byUID[ruid] == c {
			delete(h.byUID, ruid)
			if m := h.CachedEvent(ruid, c.sent); m != nil {
				gone = append(gone, m)
			}
		}
		if contact.callsign != "" && h.byCallsign[contact.callsign] == c {
			delete(h.byCallsign, contact.callsign)
		}
	}
	h.mu.Unlock()
	c.Close()
	if h.OnRemove != nil {
		h.OnRemove(c)
	}
	for _, m := range gone {
		h.forget(m)
		h.disconnectNotice(m, c)
	}
}

// sent reports whether a message came from this client.
func (c *Client) sent(m *Message) bool { return m.Source == c }

func anyMessage(*Message) bool { return true }

func (h *Hub) disconnectNotice(last *Message, from *Client) {
	e := cot.DeleteFor(last.Event.UID, last.Event.Type)
	m := NewMessage(e, from, last.Groups)
	m.Everyone = last.Everyone
	m.NoReplay = true
	m.Disconnect = true
	h.broadcast(m)
}

func (h *Hub) AddRemote(c *Client, uid, callsign string) {
	if uid == "" {
		return
	}
	h.mu.Lock()
	c.mu.Lock()
	h.noteRemote(c, uid, firstNonEmpty(callsign, c.remote[uid].callsign))
	c.mu.Unlock()
	if existing := h.byUID[uid]; existing == nil || existing.Relay {
		h.byUID[uid] = c
	}
	if callsign != "" {
		if existing := h.byCallsign[callsign]; existing == nil || existing.Relay {
			h.byCallsign[callsign] = c
		}
	}
	h.mu.Unlock()
}

// RemoveRemote forgets a contact of a federate and reports whether the contact was this federate's own.
func (h *Hub) RemoveRemote(c *Client, uid string) (*Message, bool) {
	h.mu.Lock()
	c.mu.Lock()
	ok := h.dropRemote(c, uid)
	c.mu.Unlock()
	h.mu.Unlock()
	last := h.CachedEvent(uid, c.sent)
	if last == nil {
		return nil, ok && h.CachedEvent(uid, anyMessage) == nil
	}
	h.forget(last)
	return last, true
}

func (h *Hub) Subscribe(buffer int, filter func(*Message) bool) *Subscriber {
	s := &Subscriber{Queue: memory.NewQueue[*Message](memory.Waiting, buffer), filter: filter}
	h.smu.Lock()
	h.subs[s] = struct{}{}
	h.smu.Unlock()
	return s
}

func (h *Hub) Unsubscribe(s *Subscriber) {
	h.smu.Lock()
	delete(h.subs, s)
	h.smu.Unlock()
	s.Close()
}

func (h *Hub) notifySubs(m *Message) {
	h.smu.RLock()
	defer h.smu.RUnlock()
	for s := range h.subs {
		if s.filter != nil && !s.filter(m) {
			continue
		}
		if !s.Offer(m) {
			s.drops.Add(1)
		}
	}
}

func (h *Hub) Identify(c *Client, m *Message) {
	e := m.Event
	if !e.IsSA() {
		return
	}
	device, platform, osv, version := e.Takv()
	team, role := e.Team()
	callsign := e.Callsign()
	h.mu.Lock()
	c.mu.Lock()
	if c.Relay {
		known, isKnown := c.remote[e.UID]
		prev := known.callsign
		h.noteRemote(c, e.UID, callsign)
		c.mu.Unlock()
		if !isKnown || prev != callsign || h.byUID[e.UID] != c {
			if prev != "" && prev != callsign && h.byCallsign[prev] == c {
				delete(h.byCallsign, prev)
			}
			if existing := h.byUID[e.UID]; existing == nil || existing.Relay {
				h.byUID[e.UID] = c
			}
			if callsign != "" {
				if existing := h.byCallsign[callsign]; existing == nil || existing.Relay {
					h.byCallsign[callsign] = c
				}
			}
		}
		h.mu.Unlock()
		return
	}
	if c.info.UID != "" && c.info.UID != e.UID {
		c.mu.Unlock()
		h.mu.Unlock()
		return
	}
	if existing := h.byUID[e.UID]; existing != nil && existing != c && !existing.Relay && !mayTakeUID(existing, c) {
		c.mu.Unlock()
		h.mu.Unlock()
		return
	}
	first := c.info.UID == ""
	oldCS := c.info.Callsign
	c.info.UID = e.UID
	c.info.Callsign = callsign
	c.info.Team, c.info.Role = team, role
	if platform != "" {
		c.info.Device, c.info.Platform, c.info.OS, c.info.Version = device, platform, osv, version
	}
	if ct := e.D("contact"); ct != nil && ct.Attr("phone") != "" {
		c.info.Phone = ct.Attr("phone")
	}
	c.info.Type = e.Type
	c.info.Lat, c.info.Lon, c.info.Hae = e.Point.Lat, e.Point.Lon, e.Point.Hae
	if tr := e.D("track"); tr != nil {
		c.info.Speed = cot.Finite(parseF(tr.Attr("speed")), 0)
		c.info.Course = cot.Finite(parseF(tr.Attr("course")), 0)
	}
	if st := e.D("status"); st != nil {
		c.info.Battery = st.Attr("battery")
	}
	c.info.LastSA = time.Now()
	c.lastSA = m
	c.mu.Unlock()
	h.byUID[e.UID] = c
	if oldCS != "" && oldCS != callsign && h.byCallsign[oldCS] == c {
		delete(h.byCallsign, oldCS)
	}
	if callsign != "" {
		owner := h.byCallsign[callsign]
		if owner == nil || owner == c || owner.Relay || mayTakeUID(owner, c) {
			h.byCallsign[callsign] = c
		}
	}
	h.mu.Unlock()
	if first && h.OnIdentify != nil {
		h.OnIdentify(c)
	}
}

func parseF(s string) float64 {
	v, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil {
		return 0
	}
	return v
}

// address limits who may look up a message sent to named people to them and the sender.
func (h *Hub) address(m *Message) {
	add := func(id *Identity) {
		if id != nil && !id.Anon && id.Name != "" {
			m.readers = append(m.readers, id.Name)
		}
	}
	m.direct, m.readers = false, nil
	people, _ := recipients(m.Event)
	for _, d := range people {
		m.direct = true
		if isWebUID(d.UID) {
			m.readers = append(m.readers, webReader(d.UID))
		} else if c := h.ByUID(d.UID); c != nil {
			add(c.Identity())
		} else if c := h.ByCallsign(d.Callsign); c != nil {
			add(c.Identity())
		}
	}
	if m.direct {
		add(m.Author)
		if m.Source != nil {
			add(m.Source.Identity())
		}
	}
}

func toPerson(d cot.Dest) bool { return d.UID != "" || d.Callsign != "" }

func (h *Hub) Publish(m *Message) {
	if h.Filter != nil && !h.Filter(m) {
		return
	}
	if h.Inject != nil {
		h.Inject(m)
	}
	e := m.Event
	h.address(m)
	h.Events.Add(1)
	if h.OnCoT != nil {
		h.OnCoT(m)
	}
	if e.IsDelete() {
		for _, l := range e.Links() {
			if l.UID != "" {
				h.clearStored(m, l.UID)
				h.clearAlert(m, l.UID)
			}
		}
	}
	if e.Is("b-a-") {
		if e.EmergencyCancel() {
			h.clearAlert(m, e.UID)
			for _, l := range e.Links() {
				h.clearAlert(m, l.UID)
			}
		} else if e.IsEmergency() {
			h.raiseAlert(m)
		}
	}
	h.notifySubs(m)
	explicit, missions := recipients(e)
	if len(missions) > 0 && h.OnMissions != nil {
		h.OnMissions(m, missions)
	}
	if len(explicit) > 0 {
		h.deliverExplicit(m, explicit)
		return
	}
	if len(missions) > 0 {
		return
	}
	h.remember(m)
	if h.srv != nil && h.srv.Config().MissionPolicy.DisableBroadcastMapItems && m.Source != nil && !m.Source.Relay &&
		isMapItem(e) {
		return
	}
	h.broadcast(m)
}

// recipients returns the people and the missions an event is addressed to, where an answer to somebody on the web page never means a device of the same name.
func recipients(e *cot.Event) (people, missions []cot.Dest) {
	webUID := webRecipient(e)
	for _, d := range e.Dests() {
		if webUID != "" && d.UID == "" && d.Callsign != "" {
			d = cot.Dest{UID: webUID}
		}
		if d.ToMission() {
			missions = append(missions, d)
		}
		if toPerson(d) {
			people = append(people, d)
		}
	}
	return people, missions
}

// sharesGroups reports whether a message reaches a group that another one reached.
func (m *Message) sharesGroups(other *Message) bool {
	return m.Everyone || other.Everyone || m.Groups.Intersects(other.Groups)
}

func (h *Hub) clearStored(m *Message, uid string) {
	h.cmu.Lock()
	defer h.cmu.Unlock()
	h.cache.remove(uid, m.sharesGroups)
}

func (h *Hub) visible(c *Client, m *Message) bool {
	if m.Everyone {
		return true
	}
	return c.OutMask().Intersects(m.Groups)
}

func (h *Hub) broadcast(m *Message) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	vb := h.vbmBlocks(m)
	for _, c := range h.clients {
		if c == m.Source || !h.visible(c, m) || (vb && !c.Relay) || !h.fedHubAllows(m, c) || !h.allowDelivery(c, m) {
			continue
		}
		if c.Send(m) {
			h.Delivered.Add(1)
		}
	}
}

func (h *Hub) deliverExplicit(m *Message, dests []cot.Dest) {
	strict := h.srv != nil && h.srv.Config().StrictGroups
	seen := map[*Client]bool{}
	var missing []cot.Dest
	h.mu.RLock()
	for _, d := range dests {
		var target *Client
		if d.UID != "" {
			target = h.byUID[d.UID]
		}
		if target == nil && d.Callsign != "" {
			target = h.byCallsign[d.Callsign]
		}
		if target == nil {
			missing = append(missing, d)
			continue
		}
		if target == m.Source || seen[target] || (!target.Relay && h.vbmBlocks(m)) || !h.fedHubAllows(m, target) {
			continue
		}
		seen[target] = true
		if strict && !h.visible(target, m) {
			continue
		}
		if target.Send(m) {
			h.Delivered.Add(1)
		}
	}
	h.mu.RUnlock()
	if len(missing) > 0 && h.OnOffline != nil {
		for _, d := range missing {
			h.OnOffline(d, m)
		}
	}
}

func cacheable(e *cot.Event) bool {
	if e.IsControl() || e.IsChat() || e.Is("y-") || e.Is("b-f-t-") || e.Is("t-") {
		return false
	}
	return true
}

func (h *Hub) remember(m *Message) {
	e := m.Event
	if m.NoReplay || !cacheable(e) || e.IsStale(time.Now()) {
		return
	}
	h.cmu.Lock()
	defer h.cmu.Unlock()
	if h.cache.isFull() {
		h.cache.removeStale(time.Now())
	}
	if dropped := h.cache.put(m); len(dropped) > 0 {
		h.log.Warn("dropped the oldest stored events because there are too many; raise limits.cacheLimit or give the server more memory",
			"dropped", len(dropped), "left", h.cache.len())
	}
}

// forget drops the stored event of a device that left, given the last message it sent.
func (h *Hub) forget(last *Message) {
	h.cmu.Lock()
	h.cache.remove(last.Event.UID, last.Source.sent)
	h.cmu.Unlock()
}

func (h *Hub) Cached() []*Message {
	h.cmu.Lock()
	h.cache.removeStale(time.Now())
	out := h.cache.all()
	h.cmu.Unlock()
	sort.Slice(out, func(i, j int) bool { return out[i].Received.Before(out[j].Received) })
	return out
}

// CachedEvent returns the newest event of a uid that is not out of date and matches, or nil.
func (h *Hub) CachedEvent(uid string, matches func(*Message) bool) *Message {
	now := time.Now()
	h.cmu.Lock()
	defer h.cmu.Unlock()
	return h.cache.newest(uid, func(m *Message) bool { return !m.Event.IsStale(now) && matches(m) })
}

func (h *Hub) Replay(c *Client, mode string, limit int) int {
	if mode == "none" || limit == 0 {
		return 0
	}
	list := h.Cached()
	var sa, rest []*Message
	for _, m := range list {
		if m.Source == c || !h.visible(c, m) {
			continue
		}
		if m.Event.IsSA() {
			sa = append(sa, m)
		} else if mode != "sa" {
			rest = append(rest, m)
		}
	}
	sent := 0
	for _, m := range append(sa, rest...) {
		if limit > 0 && sent >= limit {
			break
		}
		if !h.qosAllowDelivery(c, m) {
			continue
		}
		if c.Send(m) {
			sent++
		}
	}
	return sent
}

func (h *Hub) RepeatEmergencies() {
	for _, m := range h.Emergencies() {
		people, missions := recipients(m.Event)
		if len(people) > 0 {
			h.deliverExplicit(m, people)
		} else if len(missions) == 0 {
			h.broadcast(m)
		}
	}
}

func (h *Hub) Emergencies() []*Message {
	h.emu.Lock()
	defer h.emu.Unlock()
	return h.emergency.all()
}

func (h *Hub) Prune() {
	now := time.Now()
	h.endAbandonedAlerts(now)
	h.cmu.Lock()
	h.cache.removeStale(now)
	h.cmu.Unlock()
	h.dropQuietRemotes(now)
}

func (h *Hub) View(c *Client) ClientView {
	v := ClientView{
		ID:        c.ID,
		Kind:      c.Kind,
		Name:      c.Name,
		Remote:    c.Remote,
		User:      c.User(),
		Connected: c.Connected,
		LastSeen:  c.LastSeen(),
		Rx:        c.rx.Load(),
		Tx:        c.tx.Load(),
		Dropped:   c.drops.Load(),
		Info:      c.Info(),
		Protocol:  "xml",
		Internal:  c.Internal(),
	}
	if c.UseProto() {
		v.Protocol = "protobuf"
	}
	if h.srv != nil && h.srv.dir != nil {
		v.Groups = h.srv.dir.Names(c.OutMask().Union(c.InMask()))
	}
	c.mu.Lock()
	v.Contacts = len(c.remote)
	c.mu.Unlock()
	return v
}

// Contacts lists the devices with a known position that the viewer may see, including those behind other servers.
func (h *Hub) Contacts(visible func(c *Client, last *Message) bool) []ClientInfo {
	var out []ClientInfo
	for _, c := range h.Clients() {
		if c.Relay {
			c.mu.Lock()
			remote := maps.Clone(c.remote)
			c.mu.Unlock()
			for uid, contact := range remote {
				info := ClientInfo{UID: uid, Callsign: contact.callsign}
				m := h.CachedEvent(uid, c.sent)
				if !visible(c, m) {
					continue
				}
				if m != nil {
					info.Type = m.Event.Type
					info.Lat, info.Lon = m.Event.Point.Lat, m.Event.Point.Lon
					info.Team, info.Role = m.Event.Team()
					_, info.Platform, _, info.Version = m.Event.Takv()
					info.LastSA = m.Received
				}
				out = append(out, info)
			}
			continue
		}
		if info := c.Info(); info.UID != "" && visible(c, nil) {
			out = append(out, info)
		}
	}
	return out
}

// mayTakeUID reports whether a connection may receive what is addressed to a uid or callsign another one reported first.
func mayTakeUID(owner, claimant *Client) bool {
	o := owner.Identity()
	if o == nil || o.Anon || o.Name == "" {
		return true
	}
	n := claimant.Identity()
	if n == nil || n.Anon || n.Name == "" {
		return false
	}
	return o.Name == n.Name
}

func isMapItem(e *cot.Event) bool {
	return !e.IsSA() && !e.IsChat() && !e.IsControl() && !e.IsDelete() && !e.Is("b-a-") && !e.Is("b-f-t-")
}
