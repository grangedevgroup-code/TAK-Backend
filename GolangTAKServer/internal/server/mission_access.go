package server

import (
	"net/http"
	"slices"
	"strings"
)

const (
	missionProtectedMessage = "this mission needs its password or an invitation"

	// anonymousSubscriber stands for a device without an account in mission tokens.
	anonymousSubscriber = "(anonymous)"
)

func subscriberName(username string) string { return firstNonEmpty(username, anonymousSubscriber) }

// opens reports whether the token still gives access to this mission.
func (c missionClaims) opens(m Mission) bool {
	return c.GUID != "" && c.GUID == m.GUID && c.Version == m.AccessVersion
}

// endTokens makes every token issued for the mission so far useless.
func (m *Mission) endTokens() { m.AccessVersion++ }

// tokenFor signs a mission token for a subscribed device and its user.
func (s *Server) tokenFor(m Mission, sub MissionSub) string {
	return s.signMissionToken(missionClaims{
		Sub: sub.ClientUID, User: subscriberName(sub.Username), Mission: m.Name, GUID: m.GUID, Version: m.AccessVersion,
	})
}

// entryToken signs a mission token that lets a device in without proving who uses it.
func (s *Server) entryToken(m Mission, uid string) string {
	return s.signMissionToken(missionClaims{Sub: uid, Mission: m.Name, GUID: m.GUID, Version: m.AccessVersion})
}

func (s *Server) hasTokenFor(r *http.Request, m Mission) bool {
	c, ok := s.missionToken(r)
	return ok && c.opens(m)
}

// subBelongsTo reports whether the caller made this subscription.
func (s *Server) subBelongsTo(r *http.Request, m Mission, sub *MissionSub) bool {
	if c, ok := s.missionToken(r); ok && c.opens(m) && c.Sub == sub.ClientUID &&
		strings.EqualFold(c.User, subscriberName(sub.Username)) {
		return true
	}
	id := identityOf(r)
	return id != nil && !id.Anon && sub.Username != "" && strings.EqualFold(id.Name, sub.Username)
}

// ownSub returns the caller's own subscription for this device, or nil.
func (s *Server) ownSub(r *http.Request, m Mission, uid string) *MissionSub {
	for i := range m.Subs {
		if m.Subs[i].ClientUID == uid && s.subBelongsTo(r, m, &m.Subs[i]) {
			return &m.Subs[i]
		}
	}
	return nil
}

// callerSub is ownSub, except that callers without an account share the subscriptions without one.
func (s *Server) callerSub(r *http.Request, m Mission, uid string) *MissionSub {
	if own := s.ownSub(r, m, uid); own != nil {
		return own
	}
	return m.userSub(uid, identityOf(r))
}

// userSub returns the subscription this user holds for the device, or nil.
func (m *Mission) userSub(uid string, id *Identity) *MissionSub {
	if id == nil {
		return nil
	}
	for i := range m.Subs {
		if m.Subs[i].ClientUID == uid && strings.EqualFold(m.Subs[i].Username, id.Name) {
			return &m.Subs[i]
		}
	}
	return nil
}

// takeUnclaimedSub removes the subscription nobody has claimed for this device and returns its role.
func (m *Mission) takeUnclaimedSub(uid string) string {
	i := slices.IndexFunc(m.Subs, func(sub MissionSub) bool { return sub.ClientUID == uid && sub.Username == "" })
	if i < 0 {
		return ""
	}
	role := m.Subs[i].Role
	m.Subs = slices.Delete(m.Subs, i, i+1)
	return normalizeRole(role)
}

func (m Mission) protected() bool { return m.InviteOnly || m.PasswordHash != "" }

// missionRefusal says why a newcomer may not enter a protected mission, or returns zero when the caller may.
func (s *Server) missionRefusal(r *http.Request, m Mission, uid string) (int, string) {
	if m.PasswordHash != "" {
		password := r.URL.Query().Get("password")
		if password == "" || !checkHash(m.PasswordHash, password) {
			return http.StatusUnauthorized, "invalid mission password"
		}
	}
	if m.InviteOnly && !s.isInvited(m, uid, identityOf(r)) {
		return http.StatusForbidden, "this mission is invite only"
	}
	return 0, ""
}

// hasJoined reports whether the caller already belongs to the mission.
func (s *Server) hasJoined(r *http.Request, m Mission) bool {
	if s.hasTokenFor(r, m) || s.callerRole(r, m) != "" {
		return true
	}
	return slices.ContainsFunc(m.Subs, func(sub MissionSub) bool { return s.subBelongsTo(r, m, &sub) })
}

// mayReadMission reports whether the caller may read what is inside a mission its groups can see.
func (s *Server) mayReadMission(r *http.Request, m Mission) bool {
	if !m.protected() || s.hasJoined(r, m) {
		return true
	}
	status, _ := s.missionRefusal(r, m, s.callerUID(r))
	return status == 0
}

// missionReadable reports whether the caller's groups see the mission and the caller may read it.
func (s *Server) missionReadable(r *http.Request, m Mission) bool {
	return s.missionVisible(identityOf(r), m) && s.mayReadMission(r, m)
}

// listedMission is the mission as a list shows it, without its content when the caller may not read it.
func (s *Server) listedMission(r *http.Request, m Mission) map[string]any {
	if !s.mayReadMission(r, m) {
		m.Contents, m.Items, m.Feeds, m.MapLayers, m.ExternalData = nil, nil, nil, nil, nil
	}
	return s.missionJSON(m, missionOpts{})
}

// loadMission returns the requested mission when the caller may read it and answers the request otherwise.
func (s *Server) loadMission(w http.ResponseWriter, r *http.Request) (Mission, bool) {
	m, ok := s.loadListedMission(w, r)
	if !ok {
		return m, false
	}
	if !s.mayReadMission(r, m) {
		status := http.StatusForbidden
		if m.PasswordHash != "" {
			status = http.StatusUnauthorized
		}
		writeJSON(w, status, map[string]string{"error": missionProtectedMessage})
		return m, false
	}
	return m, true
}

// loadListedMission returns the requested mission when the caller's groups can see that it exists.
func (s *Server) loadListedMission(w http.ResponseWriter, r *http.Request) (Mission, bool) {
	var m Mission
	var ok bool
	if guid := r.PathValue("guid"); guid != "" {
		m, ok = s.missions.ByGUID(guid)
	} else {
		m, ok = s.missions.Get(r.PathValue("name"))
	}
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "mission not found"})
		return m, false
	}
	if !s.missionVisible(identityOf(r), m) {
		writeJSON(
			w,
			http.StatusForbidden,
			map[string]string{"error": "you are not in a group that can see this mission"},
		)
		return m, false
	}
	return m, true
}

// mayGrantRole reports whether the caller may hand out this role with an invitation.
func (s *Server) mayGrantRole(r *http.Request, m Mission, role string) bool {
	own := rolePermissions[s.callerRole(r, m)]
	if role == "" || slices.Contains(own, "MISSION_SET_ROLE") {
		return true
	}
	return !slices.ContainsFunc(rolePermissions[role], func(p string) bool { return !slices.Contains(own, p) })
}

// deviceUser is the signed-in user of a connected device, or empty when it is offline or anonymous.
func (s *Server) deviceUser(uid string) string {
	c := s.hub.ByUID(uid)
	if c == nil {
		return ""
	}
	return c.User()
}

func (inv MissionInvite) shared() bool {
	return strings.EqualFold(inv.Type, "group") || strings.EqualFold(inv.Type, "team")
}

// builtInMission reports whether the server itself needs this mission.
func builtInMission(name string) bool {
	return strings.EqualFold(name, exTemplates) || strings.EqualFold(name, "citrap")
}
