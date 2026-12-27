package server

import (
	"path/filepath"
	"slices"
	"time"

	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/cot"
	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/store"
)

const (
	// alertKeptAfterSenderLeft is how long an alert nobody cancelled goes on after it expired and its sender left.
	alertKeptAfterSenderLeft = 24 * time.Hour
	// alertSavedEvery keeps a device that sends its alert again every few seconds from making the server write each time.
	alertSavedEvery = 30 * time.Second
	alertKeyBytes   = 8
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

// replaces reports whether a message takes the place of an earlier one with its uid, which people in other groups cannot do.
func (m *Message) replaces(earlier *Message) bool {
	return m.sharesGroups(earlier) || (m.sender() != "" && m.sender() == earlier.sender())
}

// raiseAlert keeps an alert until somebody cancels it.
func (h *Hub) raiseAlert(m *Message) {
	h.emu.Lock()
	defer h.emu.Unlock()
	for _, earlier := range h.emergency.remove(m.Event.UID, m.replaces) {
		if m.savedAs == "" {
			m.savedAs = earlier.savedAs
		} else {
			h.alertEnded(earlier)
		}
	}
	for _, dropped := range h.emergency.put(m) {
		h.log.Warn("ended an old alert because there are too many", "uid", dropped.Event.UID, "sender", dropped.sender())
		h.alertEnded(dropped)
	}
	if h.OnAlert != nil {
		h.OnAlert(m)
	}
}

func (h *Hub) alertEnded(alert *Message) {
	if h.OnAlertEnd != nil {
		h.OnAlertEnd(alert)
	}
}

// clearAlert ends an alert and takes it off the map when the message may do that.
func (h *Hub) clearAlert(m *Message, uid string) {
	h.endAlert(uid, m.replaces)
}

func (h *Hub) endAlert(uid string, may func(alert *Message) bool) {
	h.emu.Lock()
	for _, alert := range h.emergency.remove(uid, may) {
		h.alertEnded(alert)
	}
	h.emu.Unlock()
	h.cmu.Lock()
	// The uid may be that of the sender, whose position stays on the map.
	h.cache.remove(uid, func(shown *Message) bool { return shown.Event.Is("b-a-") && may(shown) })
	h.cmu.Unlock()
}

// isActiveAlert reports whether an event is or belongs to an alert that nobody cancelled.
func (h *Hub) isActiveAlert(m *Message) bool {
	h.emu.Lock()
	defer h.emu.Unlock()
	return h.emergency.newest(m.Event.UID, m.sharesGroups) != nil
}

// endAbandonedAlerts ends the alerts that expired a day ago and whose sender is gone.
func (h *Hub) endAbandonedAlerts(now time.Time) {
	h.emu.Lock()
	defer h.emu.Unlock()
	for _, m := range h.emergency.all() {
		isSenderGone := m.Source == nil || m.Source.IsClosed()
		if isSenderGone && isAbandoned(m.Event, m.Received, now) {
			h.emergency.removeOne(m)
			h.alertEnded(m)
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
	for _, key := range alerts.Keys() {
		saved, _ := alerts.Get(key)
		e, err := cot.Parse([]byte(saved.XML))
		if err != nil || isAbandoned(e, saved.Received, now) {
			if err := alerts.Delete(key); err != nil {
				s.log.Warn("could not delete an old alert", "alert", key, "err", err)
			}
			continue
		}
		m := NewMessage(e, nil, s.dir.Mask(saved.Groups))
		m.Everyone, m.direct, m.readers, m.Received = saved.Everyone, saved.Direct, saved.Readers, saved.Received
		m.savedAs = key
		if saved.User != "" {
			m.Author = &Identity{Name: saved.User}
		}
		for _, dropped := range s.hub.emergency.put(m) {
			s.forgetAlert(dropped)
		}
	}
	s.hub.OnAlert = s.saveAlert
	s.hub.OnAlertEnd = s.forgetAlert
	return nil
}

func (s *Server) saveAlert(m *Message) {
	uid := m.Event.UID
	now := time.Now()
	if m.savedAs == "" {
		m.savedAs = uid
		if s.alerts.Has(uid) {
			// Another group has an alert with the same uid.
			m.savedAs += "\n" + NewSecret(alertKeyBytes)
		}
	} else if saved, ok := s.alerts.Get(m.savedAs); ok && now.Sub(saved.Saved) < alertSavedEvery {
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
	if err := s.alerts.Put(m.savedAs, alert); err != nil {
		s.log.Error("could not save an active alert, so it would end if the server restarted", "uid", uid, "err", err)
	}
}

func (s *Server) forgetAlert(alert *Message) {
	if err := s.alerts.Delete(alert.savedAs); err != nil {
		s.log.Error("could not delete an ended alert, so it would come back if the server restarted", "uid", alert.Event.UID, "err", err)
	}
}

// mapEvents returns the latest events and every active alert, which stays on the map after its own message expired.
func (s *Server) mapEvents() []*Message {
	events := s.hub.Cached()
	shown := make(map[string][]*Message, len(events))
	for _, m := range events {
		shown[m.Event.UID] = append(shown[m.Event.UID], m)
	}
	for _, alert := range s.hub.Emergencies() {
		if !slices.ContainsFunc(shown[alert.Event.UID], alert.sharesGroups) {
			events = append(events, alert)
		}
	}
	return events
}

// mapViewOf describes an event for the map, where an active alert is never out of date.
func (s *Server) mapViewOf(m *Message, withXML bool) eventView {
	v := viewOf(m, withXML)
	v.Active = m.Event.IsEmergency() && s.hub.isActiveAlert(m)
	return v
}
