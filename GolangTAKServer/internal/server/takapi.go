package server

import (
	"bytes"
	"encoding/json"
	"io"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
)

func (s *Server) martiResource(w http.ResponseWriter, r *http.Request) {
	res, ok := s.visibleFile(identityOf(r), r.PathValue("hash"))
	if !ok {
		writeJSON(w, http.StatusNotFound, s.envelope("error", "resource not found"))
		return
	}
	writeJSON(w, http.StatusOK, s.envelope("Resource", resourceJSON(res)))
}

func (s *Server) martiFilePutMetadata(w http.ResponseWriter, r *http.Request) {
	res, ok := s.visibleFile(identityOf(r), r.PathValue("hash"))
	if !ok {
		writeText(w, http.StatusNotFound, "File not found")
		return
	}
	if res, ok = s.editableFile(identityOf(r), r.PathValue("hash")); !ok {
		writeText(w, http.StatusForbidden, onlySubmitterMessage)
		return
	}
	q := r.URL.Query()
	var exp *int64
	if v := q.Get("expiration"); v != "" {
		n, err := parseInt64(v)
		if err != nil {
			writeText(w, http.StatusBadRequest, "expiration must be seconds since 1970 or -1")
			return
		}
		exp = &n
	}
	var keywords []string
	for _, v := range q["keywords"] {
		keywords = append(keywords, splitList(v)...)
	}
	_, err := s.res.Update(res.UID, func(x *Resource) {
		if u := q.Get("user"); u != "" {
			x.Submitter = u
		}
		if exp != nil {
			x.Expiration = *exp
		}
		if q.Has("keywords") {
			x.Keywords = keywords
			if x.Keywords == nil {
				x.Keywords = []string{}
			}
		}
	})
	if s.saveFailed(w, "file details", err) {
		return
	}
	w.WriteHeader(http.StatusOK)
}

// readNumber stores a number from a request, or returns what is wrong with it.
func readNumber(text, name string, target *float64) string {
	n, err := strconv.ParseFloat(text, 64)
	if err != nil || math.IsNaN(n) || math.IsInf(n, 0) {
		return name + " must be a number"
	}
	*target = n
	return ""
}

func (s *Server) martiSetMetadata(w http.ResponseWriter, r *http.Request) {
	res, ok := s.visibleFile(identityOf(r), r.PathValue("hash"))
	if !ok {
		writeText(w, http.StatusNotFound, "File not found")
		return
	}
	if res, ok = s.editableFile(identityOf(r), r.PathValue("hash")); !ok {
		writeText(w, http.StatusForbidden, onlySubmitterMessage)
		return
	}
	body, _ := io.ReadAll(io.LimitReader(r.Body, 64<<10))
	value := strings.TrimSpace(strings.Trim(strings.TrimSpace(string(body)), `"`))
	field := strings.ToLower(r.PathValue("metadata"))
	var fail string
	_, err := s.res.Update(res.UID, func(x *Resource) {
		switch field {
		case "tool":
			x.Tool = firstNonEmpty(value, "public")
		case "name", "filename", "downloadpath":
			if value != "" {
				x.Name = safeFileName(value)
			}
		case "mimetype":
			x.MIMEType = value
		case "creatoruid":
			x.CreatorUID = value
		case "submissionuser", "submitter":
			x.Submitter = value
		case "keywords":
			x.Keywords = splitList(value)
		case "expiration":
			if n, err := parseInt64(value); err == nil {
				x.Expiration = n
			} else {
				fail = "expiration must be a number"
			}
		case "latitude":
			fail = readNumber(value, field, &x.Lat)
		case "longitude":
			fail = readNumber(value, field, &x.Lon)
		case "altitude":
			fail = readNumber(value, field, &x.Alt)
		default:
			fail = "unknown metadata field " + r.PathValue("metadata")
		}
	})
	if s.saveFailed(w, "file details", err) {
		return
	}
	if fail != "" {
		writeText(w, http.StatusBadRequest, fail)
		return
	}
	w.WriteHeader(http.StatusOK)
}

func (s *Server) takUserJSON(c *Client) map[string]any {
	groups := []map[string]any{}
	in, out := c.InMask(), c.OutMask()
	for _, name := range s.dir.Names(in.Union(out)) {
		g, ok := s.dir.Group(name)
		if !ok {
			continue
		}
		if in.Has(g.Bit) {
			groups = append(groups, s.groupJSON(g, DirIn, true))
		}
		if out.Has(g.Bit) {
			groups = append(groups, s.groupJSON(g, DirOut, true))
		}
	}
	user := c.User()
	authorities := []string{"ROLE_ANONYMOUS"}
	if id := c.Identity(); id != nil && !id.Anon {
		authorities = []string{"ROLE_USER"}
		if id.Admin {
			authorities = []string{"ROLE_ADMIN"}
		}
	}
	connType := "CORE"
	switch c.Kind {
	case KindFederation:
		connType = "FEDERATE"
	case KindWebSocket:
		connType = "WEBSOCKET"
	}
	return map[string]any{
		"id": strconv.FormatUint(
			c.ID,
			10,
		), "connectionId": strconv.FormatUint(c.ID, 10), "name": firstNonEmpty(user, "anonymous"),
		"connectionType": connType, "address": remoteIP(c.Remote), "created": isoTime(c.Connected), "authorities": authorities,
		"uid": c.UID(), "callsign": c.Callsign(), "groups": groups,
	}
}

func (s *Server) martiUsersAll(w http.ResponseWriter, r *http.Request) {
	id := identityOf(r)
	out := []map[string]any{}
	for _, c := range s.hub.Clients() {
		if c.Relay && c.Kind != KindFederation {
			continue
		}
		if !s.visibleTo(id, c.InMask().Union(c.OutMask())) {
			continue
		}
		out = append(out, s.takUserJSON(c))
	}
	writeJSON(w, http.StatusOK, s.envelope("com.bbn.marti.remote.groups.User", out))
}

func (s *Server) martiUserByConnection(w http.ResponseWriter, r *http.Request) {
	c := s.clientByUID(r.PathValue("id"))
	if c == nil || !s.visibleTo(identityOf(r), c.InMask().Union(c.OutMask())) {
		writeJSON(w, http.StatusNotFound, s.envelope("error", "no such connection"))
		return
	}
	writeJSON(w, http.StatusOK, s.envelope("com.bbn.marti.remote.groups.User", s.takUserJSON(c)))
}

func (s *Server) martiHome(w http.ResponseWriter, r *http.Request) {
	http.Redirect(w, r, "/", http.StatusFound)
}

func (s *Server) martiVer(w http.ResponseWriter, r *http.Request) {
	writeText(w, http.StatusOK, s.Version)
}

func (s *Server) martiIsLdapAdmin(w http.ResponseWriter, r *http.Request) {
	id := identityOf(r)
	writeJSON(w, http.StatusOK, id != nil && id.Admin && s.Config().LDAP.Enabled)
}

func (s *Server) martiGroupMembers(w http.ResponseWriter, r *http.Request) {
	filters := r.URL.Query()["groupNameFilter"]
	var want []string
	for _, f := range filters {
		want = append(want, splitList(f)...)
	}
	out := map[string][]string{}
	for _, u := range s.dir.Users() {
		for _, g := range append(append([]string{}, u.In...), u.Out...) {
			if len(want) > 0 &&
				!slices.ContainsFunc(
					want,
					func(f string) bool { return strings.Contains(strings.ToLower(g), strings.ToLower(f)) },
				) {
				continue
			}
			if !slices.Contains(out[g], u.Name) {
				out[g] = append(out[g], u.Name)
			}
		}
	}
	writeJSON(w, http.StatusOK, s.envelope("java.util.Map", out))
}

func (s *Server) martiCotByUIDs(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(io.LimitReader(r.Body, 4<<20))
	var uids []string
	if t := bytes.TrimSpace(body); len(t) > 0 {
		if err := json.Unmarshal(t, &uids); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "expected a JSON list of UIDs"})
			return
		}
	}
	for _, v := range r.URL.Query()["uid"] {
		uids = append(uids, splitList(v)...)
	}
	if len(uids) == 0 {
		s.martiCotSA(w, r)
		return
	}
	id := identityOf(r)
	var live []*Message
	var others []string
	for _, uid := range uids {
		if m := s.visibleEvent(id, uid); m != nil {
			live = append(live, m)
		} else {
			others = append(others, uid)
		}
	}
	var stored historyHits
	if s.history != nil && len(others) > 0 {
		var err error
		query := historyQuery{UIDs: others, Latest: true, Can: s.historyFilter(id), Memory: requestMemoryOf(r.Context())}
		if stored, err = s.history.Query(query); err != nil {
			apiError(w, http.StatusServiceUnavailable, err)
			return
		}
	}
	writeEvents(w, func(yield func([]byte) bool) {
		for m := range s.visibleMessages(r, live) {
			if !yield(m.XML()) {
				return
			}
		}
		eventTexts(stored.All())(yield)
	})
}

func (s *Server) martiServerTime(w http.ResponseWriter, r *http.Request) {
	now := time.Now().UTC()
	writeJSON(w, http.StatusOK, map[string]any{"time": now.UnixMilli(), "iso": isoTime(now)})
}

func (s *Server) martiGetCotData(w http.ResponseWriter, r *http.Request) {
	r.ParseForm()
	uid := firstNonEmpty(r.Form.Get("uid"), r.Form.Get("cotId"))
	if uid == "" {
		writeText(w, http.StatusBadRequest, "either uid or cotId must be specified as a request parameter")
		return
	}
	id := identityOf(r)
	var xml []byte
	if m := s.visibleEvent(id, uid); m != nil {
		xml = m.XML()
	} else if e, err := s.newestStored(r, uid); err != nil {
		apiError(w, http.StatusServiceUnavailable, err)
		return
	} else if e != nil {
		xml = e.XML()
	}
	if xml == nil {
		writeText(w, http.StatusNotFound, "no event for uid "+uid)
		return
	}
	if r.Form.Get("xml") != "" || strings.Contains(r.Header.Get("Accept"), "xml") {
		writeXML(w, http.StatusOK, string(xml))
		return
	}
	m := s.visibleEvent(id, uid)
	if m == nil {
		writeXML(w, http.StatusOK, string(xml))
		return
	}
	e := m.Event
	remarks := ""
	if n := e.D("remarks"); n != nil {
		remarks = n.Text
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"uid": e.UID, "type": e.Type, "how": e.How, "lat": e.Point.Lat, "lon": e.Point.Lon, "hae": e.Point.Hae,
		"ce": e.Point.Ce, "le": e.Point.Le, "remarks": remarks, "detail": e.Detail.String(),
	})
}
