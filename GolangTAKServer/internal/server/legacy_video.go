package server

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/cot"
)

func (s *Server) vcmDelete(w http.ResponseWriter, r *http.Request) {
	r.ParseForm()
	uid := firstNonEmpty(r.Form.Get("id"), r.Form.Get("uid"), r.Form.Get("feedId"))
	f, ok := s.videos.Get(uid)
	if !ok {
		writeText(w, http.StatusNotFound, "no such video feed")
		return
	}
	id := identityOf(r)
	if !mayEditFeed(id, f) {
		writeText(w, http.StatusForbidden, "only the creator or an administrator can delete this feed")
		return
	}
	if s.saveFailed(w, "video list", s.videos.Delete(uid)) {
		return
	}
	w.WriteHeader(http.StatusOK)
}

func (s *Server) vcuPost(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	r.ParseForm()
	q := r.Form
	id := identityOf(r)
	f := VideoFeed{
		UID:      firstNonEmpty(q.Get("uuid"), q.Get("feedId"), cot.NewUID()),
		Alias:    q.Get("alias"),
		Protocol: q.Get("protocol"),
		Address:  q.Get("address"),
		Path: q.Get(
			"path",
		),
		RoverPort:    q.Get("roverPort"),
		IgnoreKLV:    q.Get("ignoreEmbeddedKLV") == "true",
		PreferredMAC: q.Get("preferredMacAddress"),
		Buffer: q.Get(
			"buffer",
		),
		Timeout:        q.Get("timeout"),
		RTSPReliable:   q.Get("rtspReliable"),
		Thumbnail:      q.Get("thumbnail"),
		Classification: q.Get("classification"),
		Groups:         s.identityGroups(id),
		Creator:        id.Name,
		Active:         q.Get("active") != "false" && q.Get("active") != "0",
	}
	f.Port, _ = strconv.Atoi(q.Get("port"))
	f.Lat, f.Lon = q.Get("latitude"), q.Get("longitude")
	if f.Address == "" && f.Path == "" {
		writeText(w, http.StatusBadRequest, "address is required")
		return
	}
	if err := s.saveFeed(id, f); err != nil {
		writeText(w, feedSaveStatus(err), err.Error())
		return
	}
	s.log.Info("video feed saved", "alias", f.Alias, "by", id.Name)
	writeText(w, http.StatusOK, f.UID)
}

func (s *Server) vcsPost(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	r.ParseForm()
	f, ok := s.videos.Get(r.Form.Get("feedId"))
	if !ok || !s.videoVisible(identityOf(r), f) {
		writeText(w, http.StatusNotFound, "no such video feed")
		return
	}
	var dests []cot.Dest
	for _, c := range strings.FieldsFunc(r.Form.Get("contacts"), func(r rune) bool { return r == '|' || r == ',' }) {
		c = strings.TrimSpace(c)
		if s.hub.ByUID(c) != nil {
			dests = append(dests, cot.Dest{UID: c})
		} else if c != "" {
			dests = append(dests, cot.Dest{Callsign: c})
		}
	}
	if len(dests) == 0 {
		writeText(w, http.StatusBadRequest, "contacts are required")
		return
	}
	e := s.VideoEvent(s.sharedFeed(identityOf(r), f))
	e.SetDests(dests)
	m := NewMessage(e, nil, nil)
	m.Everyone, m.NoReplay = true, true
	s.hub.Publish(m)
	w.WriteHeader(http.StatusOK)
}
