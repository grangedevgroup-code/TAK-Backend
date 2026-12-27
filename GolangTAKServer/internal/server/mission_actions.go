package server

import (
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/cot"
)

// missionArchive lists what the package of a mission holds, where objects it kept no copy of come from what this person's groups may see.
func (s *Server) missionArchive(r *http.Request, m Mission) ([]zipEntry, error) {
	var entries []zipEntry
	var names []string
	for _, c := range m.Contents {
		res, ok := s.missionFile(c)
		if !ok {
			continue
		}
		name := res.Hash[:16] + "/" + safeFileName(res.Name)
		if entry, ok := storedEntry(name, s.res.blobs, res.Hash); ok {
			entries = append(entries, entry)
			names = append(names, name)
		}
	}
	kept := map[string][]byte{}
	var missing []string
	for _, it := range m.Items {
		if x, ok := s.missions.CoT(m.Name, it.UID); ok {
			kept[it.UID] = []byte(x)
		} else {
			missing = append(missing, it.UID)
		}
	}
	copies, err := s.missionCopies(r, missing)
	if err != nil {
		return nil, err
	}
	maps.Copy(kept, copies)
	for _, it := range m.Items {
		if x := kept[it.UID]; x != nil {
			name := "cot/" + safeFileName(it.UID) + ".cot"
			entries = append(entries, zipEntry{Name: name, Data: x})
			names = append(names, name)
		}
	}
	manifest := manifestXML(m.GUID, m.Name, false, names)
	return append([]zipEntry{{Name: "MANIFEST/manifest.xml", Data: []byte(manifest)}}, entries...), nil
}

func (s *Server) missionSend(w http.ResponseWriter, r *http.Request) {
	m, ok := s.loadMission(w, r)
	if !ok || !s.requirePermission(w, r, m, "MISSION_READ") {
		return
	}
	contacts := r.URL.Query()["contacts"]
	if len(contacts) == 1 && strings.Contains(contacts[0], ",") {
		contacts = splitList(contacts[0])
	}
	if len(contacts) == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "empty contacts array"})
		return
	}
	entries, err := s.missionArchive(r, m)
	if err != nil {
		apiError(w, http.StatusServiceUnavailable, err)
		return
	}
	id := identityOf(r)
	name := safeFileName(m.Name) + ".zip"
	mine := func(old Resource) bool { return s.canEdit(id, old) }
	res, err := s.res.Add(zipReader(r.Context(), entries), s.uploadLimit(), mine, func(hash string, _ int64) (Resource, error) {
		return Resource{
			UID:        hash,
			Name:       name,
			MIMEType:   "application/zip",
			Keywords:   []string{"missionpackage"},
			Tool:       "public",
			CreatorUID: s.callerUID(r),
			Submitter:  id.Name,
			Submitted:  time.Now().UTC(),
			Groups:     m.Groups,
			Expiration: -1,
			Package:    true,
		}, nil
	})
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	hash := res.Hash
	url := s.offeredFileURL(r, res.UID)
	e := cot.New(hash, "b-f-t-r", "h-e", 10*time.Minute)
	e.Point.Hae = 0
	e.Detail.AddNew(
		"fileshare",
		"filename",
		name,
		"senderUrl",
		url,
		"sizeInBytes",
		strconv.FormatInt(res.Size, 10),
		"sha256",
		hash,
		"senderUid",
		firstNonEmpty(s.callerUID(r), s.UID()),
		"senderCallsign",
		firstNonEmpty(id.Name, s.Config().Name),
		"name",
		m.Name,
	)
	e.Detail.AddNew("ackrequest", "uid", cot.NewUID(), "ackrequested", "true", "tag", name)
	dests := make([]cot.Dest, 0, len(contacts))
	for _, c := range contacts {
		dests = append(dests, cot.Dest{UID: c})
	}
	e.SetDests(dests)
	msg := NewMessage(e, nil, id.In)
	msg.Author = id
	msg.Everyone = id.Admin
	msg.NoReplay = true
	s.hub.Publish(msg)
	writeJSON(w, http.StatusOK, s.envelope("Mission", []any{s.missionJSON(m, missionOpts{})}))
}

func (s *Server) missionCopy(w http.ResponseWriter, r *http.Request) {
	src, ok := s.loadMission(w, r)
	if !ok || !s.requirePermission(w, r, src, "MISSION_READ") {
		return
	}
	q := r.URL.Query()
	copyName := strings.TrimSpace(q.Get("copyName"))
	if copyName == "" || len(copyName) > maxNameChars || strings.ContainsAny(copyName, "\x00\r\n") {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "copyName is required"})
		return
	}
	id := identityOf(r)
	if !id.Admin && !s.mayCreateMission(id, s.Config().MissionPolicy) {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "you are not in a group allowed to create missions"})
		return
	}
	creator := s.callerUID(r)
	m, err := s.missions.db.Update(s.missions.key(copyName), func(old Mission, exists bool) (Mission, bool, error) {
		if exists {
			return old, false, errors.New("a mission with that name already exists")
		}
		c := src
		c.Name = copyName
		c.GUID = cot.NewUID()
		c.Created = time.Now().UTC()
		c.CreatorUID = creator
		c.CreatorUser = ""
		if !id.Anon {
			c.CreatorUser = id.Name
		}
		c.Origin = ""
		c.Parent = ""
		c.Subs = nil
		c.Invites = nil
		c.Logs = nil
		c.Changes = nil
		c.NextSeq = 0
		c.AccessVersion = 0
		c.Keywords = slices.Clone(src.Keywords)
		c.Contents = slices.Clone(src.Contents)
		c.Items = slices.Clone(src.Items)
		c.Feeds = slices.Clone(src.Feeds)
		c.MapLayers = slices.Clone(src.MapLayers)
		c.Layers = slices.Clone(src.Layers)
		c.ExternalData = slices.Clone(src.ExternalData)
		c.Properties = nil
		c.PasswordHash = ""
		if q.Has("copyPath") {
			c.Path = q.Get("copyPath")
		}
		if role := normalizeRole(q.Get("defaultRole")); q.Has("defaultRole") && role != "" {
			c.DefaultRole = role
		}
		if pw := q.Get("password"); pw != "" {
			c.PasswordHash = HashPassword(pw)
		}
		if creator != "" {
			c.Subs = []MissionSub{
				{ClientUID: creator, Username: c.CreatorUser, Role: RoleOwner, Created: time.Now().UTC()},
			}
		}
		c.addChange(MissionChange{Type: "CREATE_MISSION", CreatorUID: creator})
		return c, true, nil
	})
	if err != nil {
		writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
		return
	}
	for _, it := range src.Items {
		if x, ok := s.missions.CoT(src.Name, it.UID); ok {
			s.keepMissionCopy(m.Name, it.UID, []byte(x))
		}
	}
	s.log.Info("mission copied", "from", src.Name, "to", m.Name, "by", id.Name)
	s.notifyMissionAll(m, "t-x-m-n", "CREATE", creator)
	out := s.missionJSON(m, missionOpts{})
	if creator != "" {
		out["token"] = s.tokenFor(m, m.Subs[0])
		out["ownerRole"] = roleJSON(RoleOwner)
	}
	writeJSON(w, http.StatusOK, s.envelope("Mission", []any{out}))
}

func (s *Server) missionAccessToken(w http.ResponseWriter, r *http.Request) {
	m, ok := s.loadListedMission(w, r)
	if !ok {
		return
	}
	if !s.mayReadMission(r, m) {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": missionProtectedMessage})
		return
	}
	token := s.entryToken(m, cot.NewUID())
	writeJSON(w, http.StatusCreated, s.envelope("java.lang.String", token))
}

func readKeywordList(r *http.Request) ([]string, error) {
	var kws []string
	if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&kws); err != nil {
		return nil, errors.New("expected a JSON list of keywords")
	}
	return uniqueSorted(kws), nil
}

func (s *Server) missionItemKeywords(w http.ResponseWriter, r *http.Request, kind, key string) {
	m, ok := s.loadMission(w, r)
	if !ok || !s.requirePermission(w, r, m, "MISSION_WRITE") {
		return
	}
	var kws []string
	if r.Method == http.MethodPut {
		var err error
		if kws, err = readKeywordList(r); err != nil || len(kws) == 0 {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "empty keywords array"})
			return
		}
	}
	found := false
	creator := s.callerUID(r)
	m, err := s.missions.Update(m.Name, func(x *Mission) error {
		switch kind {
		case "content":
			for i := range x.Contents {
				if x.Contents[i].Hash == key || x.Contents[i].UID == key {
					x.Contents[i].Keywords = kws
					found = true
				}
			}
		case "uid":
			for i := range x.Items {
				if x.Items[i].UID == key {
					x.Items[i].Keywords = kws
					found = true
				}
			}
		}
		if !found {
			return errors.New("not in this mission")
		}
		x.addChange(MissionChange{Type: "CHANGE", CreatorUID: creator, ContentUID: key})
		return nil
	})
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": err.Error()})
		return
	}
	s.sendToSubscribers(m, s.missionEvent(m, "t-x-m-c", "CHANGE", creator), "")
	w.WriteHeader(http.StatusOK)
}

func (s *Server) missionContentsList(w http.ResponseWriter, r *http.Request) {
	m, ok := s.loadMission(w, r)
	if !ok {
		return
	}
	out := []map[string]any{}
	for _, c := range m.Contents {
		out = append(out, s.contentJSON(c))
	}
	writeJSON(w, http.StatusOK, s.envelope("MissionContent", out))
}
