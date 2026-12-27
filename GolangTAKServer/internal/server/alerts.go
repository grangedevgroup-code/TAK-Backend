package server

import (
	"path/filepath"
	"time"

	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/cot"
	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/store"
)

const (
	// alertKeptAfterSenderLeft is how long an alert nobody cancelled goes on after it expired and its sender left.
	alertKeptAfterSenderLeft = 24 * time.Hour
	// alertSavedEvery keeps a device that sends its alert again every few seconds from making the server write each time.
	alertSavedEvery = 30 * time.Second
)

// StoredAlert is an active alert as it is kept for the next start of the server.
type StoredAlert struct {
	XML      string    `json:"xml"`
	Groups   []string  `json:"groups,omitempty"`
	Everyone bool      `json:"everyone,omitempty"`
	Direct   bool      `json:"direct,omitempty"`
	Readers  []string  `json:"readers,omitempty"`
	User     string    `json:"user,omitempty"`
	Received time.Time `json:"received"`
	Saved    time.Time `json:"saved"`
}

// sender returns the account a message came from, or nothing for an anonymous device or the server itself.
func (m *Message) sender() string {
	id := m.Author
	if id == nil && m.Source != nil {
		id = m.Source.Identity()
	}
	if id == nil || id.Anon {
		return ""
	}
	return id.Name
}

// mayEndAlert reports whether a message comes from the sender of an alert or reaches a group that receives it.
func mayEndAlert(m, alert *Message) bool {
	return mayClear(m, alert) || (alert != nil && m.sender() != "" && m.sender() == alert.sender())
}

// raiseAlert keeps an alert until somebody cancels it, unless another group already has one with this uid.
func (h *Hub) raiseAlert(m *Message) {
	uid := m.Event.UID
	h.emu.Lock()
	defer h.emu.Unlock()
	current := h.emergency[uid]
	if current != nil && !mayEndAlert(m, current) {
		return
	}
	if current == nil && len(h.emergency) >= h.cacheLimit {
		h.endOldestAlertLocked()
	}
	h.emergency[uid] = m
	if h.OnAlert != nil {
		h.OnAlert(m)
	}
}

func (h *Hub) endOldestAlertLocked() {
	oldest := ""
	for uid, m := range h.emergency {
		if oldest == "" || m.Received.Before(h.emergency[oldest].Received) {
			oldest = uid
		}
	}
	h.endAlertLocked(oldest)
}

func (h *Hub) endAlertLocked(uid string) {
	if _, active := h.emergency[uid]; !active {
		return
	}
	delete(h.emergency, uid)
	if h.OnAlertEnd != nil {
		h.OnAlertEnd(uid)
	}
}

// clearAlert ends an alert and takes it off the map when the message may do that.
func (h *Hub) clearAlert(m *Message, uid string) {
	h.endAlert(uid, func(alert *Message) bool { return mayEndAlert(m, alert) })
}

func (h *Hub) cancelEmergency(uid string) {
	h.endAlert(uid, func(*Message) bool { return true })
}

func (h *Hub) endAlert(uid string, may func(alert *Message) bool) {
	h.emu.Lock()
	if alert := h.emergency[uid]; alert != nil && may(alert) {
		h.endAlertLocked(uid)
	}
	h.emu.Unlock()
	h.cmu.Lock()
	// The uid may be that of the sender, whose position stays on the map.
	if shown := h.cache[uid]; shown != nil && shown.Event.Is("b-a-") && may(shown) {
		delete(h.cache, uid)
	}
	h.cmu.Unlock()
}

func (h *Hub) isActiveAlert(uid string) bool {
	h.emu.Lock()
	defer h.emu.Unlock()
	return h.emergency[uid] != nil
}

// endAbandonedAlerts ends the alerts that expired a day ago and whose sender is gone.
func (h *Hub) endAbandonedAlerts(now time.Time) {
	h.emu.Lock()
	defer h.emu.Unlock()
	for uid, m := range h.emergency {
		isSenderGone := m.Source == nil || m.Source.IsClosed()
		if isSenderGone && isAbandoned(m.Event, m.Received, now) {
			h.endAlertLocked(uid)
		}
	}
}

func isAbandoned(alert *cot.Event, received, now time.Time) bool {
	expired := alert.Stale
	if expired.IsZero() {
		expired = received
	}
	return now.After(expired.Add(alertKeptAfterSenderLeft))
}

// openAlerts goes on with the alerts nobody cancelled before the server stopped.
func (s *Server) openAlerts() error {
	alerts, err := store.Open[StoredAlert](filepath.Join(s.DataDir, "db", "alerts.jsonl"), true)
	if err != nil {
		return err
	}
	s.alerts = alerts
	now := time.Now()
	for _, uid := range alerts.Keys() {
		saved, _ := alerts.Get(uid)
		e, err := cot.Parse([]byte(saved.XML))
		if err != nil || isAbandoned(e, saved.Received, now) {
			if err := alerts.Delete(uid); err != nil {
				s.log.Warn("could not delete an old alert", "uid", uid, "err", err)
			}
			continue
		}
		m := NewMessage(e, nil, s.dir.Mask(saved.Groups))
		m.Everyone, m.direct, m.readers, m.Received = saved.Everyone, saved.Direct, saved.Readers, saved.Received
		if saved.User != "" {
			m.Author = &Identity{Name: saved.User}
		}
		s.hub.emergency[uid] = m
	}
	s.hub.OnAlert = s.saveAlert
	s.hub.OnAlertEnd = s.forgetAlert
	return nil
}

func (s *Server) saveAlert(m *Message) {
	uid := m.Event.UID
	now := time.Now()
	if saved, ok := s.alerts.Get(uid); ok && now.Sub(saved.Saved) < alertSavedEvery {
		return
	}
	alert := StoredAlert{
		XML:      string(m.XML()),
		Groups:   s.dir.Names(m.Groups),
		Everyone: m.Everyone,
		Direct:   m.direct,
		Readers:  m.readers,
		User:     m.sender(),
		Received: m.Received,
		Saved:    now,
	}
	if err := s.alerts.Put(uid, alert); err != nil {
		s.log.Error("could not save an active alert, so it would end if the server restarted", "uid", uid, "err", err)
	}
}

func (s *Server) forgetAlert(uid string) {
	if err := s.alerts.Delete(uid); err != nil {
		s.log.Error("could not delete an ended alert, so it would come back if the server restarted", "uid", uid, "err", err)
	}
}

// mapEvents returns the latest events and every active alert, which stays on the map after its own message expired.
func (s *Server) mapEvents() []*Message {
	events := s.hub.Cached()
	shown := make(map[string]bool, len(events))
	for _, m := range events {
		shown[m.Event.UID] = true
	}
	for _, alert := range s.hub.Emergencies() {
		if !shown[alert.Event.UID] {
			events = append(events, alert)
		}
	}
	return events
}

// mapViewOf describes an event for the map, where an active alert is never out of date.
func (s *Server) mapViewOf(m *Message, withXML bool) eventView {
	v := viewOf(m, withXML)
	v.Active = m.Event.IsEmergency() && s.hub.isActiveAlert(m.Event.UID)
	return v
}
