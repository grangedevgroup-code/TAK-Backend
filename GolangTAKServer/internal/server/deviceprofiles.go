package server

import (
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/cot"
	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/store"
)

const maxProfileNameChars = 128

const (
	profileTypeConnection = "Connection"
	profileTypeEnrollment = "Enrollment"
	profileTypeTool       = "Tool"
)

type DeviceProfile struct {
	ID                int64     `json:"id"`
	Name              string    `json:"name"`
	Active            bool      `json:"active"`
	ApplyOnEnrollment bool      `json:"applyOnEnrollment"`
	ApplyOnConnect    bool      `json:"applyOnConnect"`
	Type              string    `json:"type"`
	Updated           time.Time `json:"updated"`
	Tool              string    `json:"tool,omitempty"`
	Groups            []string  `json:"groupNames"`
	Directories       []string  `json:"directories,omitempty"`
}

type DeviceProfileFile struct {
	ID        int64     `json:"id"`
	ProfileID int64     `json:"profileId"`
	Name      string    `json:"name"`
	Hash      string    `json:"hash"`
	Size      int64     `json:"size"`
	Updated   time.Time `json:"updated"`
}

type deviceProfileStore struct {
	profiles *store.Collection[DeviceProfile]
	files    *store.Collection[DeviceProfileFile]
	blobs    *store.Blobs
}

func openDeviceProfiles(dataDir string) (*deviceProfileStore, error) {
	p, err := store.Open[DeviceProfile](filepath.Join(dataDir, "db", "device-profiles.jsonl"), true)
	if err != nil {
		return nil, err
	}
	f, err := store.Open[DeviceProfileFile](filepath.Join(dataDir, "db", "device-profile-files.jsonl"), true)
	if err != nil {
		p.Close()
		return nil, err
	}
	b, err := store.OpenBlobs(filepath.Join(dataDir, "profile-files"))
	if err != nil {
		p.Close()
		f.Close()
		return nil, err
	}
	return &deviceProfileStore{profiles: p, files: f, blobs: b}, nil
}

func (d *deviceProfileStore) Close() {
	d.profiles.Close()
	d.files.Close()
}

// numbering is held from choosing a record's number until the record is stored.
var numbering sync.Mutex

func nextID[T any](c *store.Collection[T]) int64 {
	var max int64
	for _, k := range c.Keys() {
		if n, err := strconv.ParseInt(k, 10, 64); err == nil && n > max {
			max = n
		}
	}
	return max + 1
}

func (d *deviceProfileStore) deleteFile(f DeviceProfileFile) error {
	if err := d.files.Delete(strconv.FormatInt(f.ID, 10)); err != nil {
		return err
	}
	d.deleteUnusedContent(f.Hash)
	return nil
}

// deleteUnusedContent removes stored content that no profile file refers to any more.
func (d *deviceProfileStore) deleteUnusedContent(hash string) {
	if hash == "" || slices.ContainsFunc(d.files.All(), func(f DeviceProfileFile) bool { return f.Hash == hash }) {
		return
	}
	d.blobs.Delete(hash)
}

func (d *deviceProfileStore) byName(name string) (DeviceProfile, bool) {
	for _, p := range d.profiles.All() {
		if strings.EqualFold(p.Name, name) {
			return p, true
		}
	}
	return DeviceProfile{}, false
}

func (d *deviceProfileStore) filesOf(id int64) []DeviceProfileFile {
	var out []DeviceProfileFile
	for _, f := range d.files.All() {
		if f.ProfileID == id {
			out = append(out, f)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

func (s *Server) profileDirRoot() string { return filepath.Join(s.DataDir, "profiles") }

func (s *Server) validProfileDirectories() []string {
	root := s.profileDirRoot()
	os.MkdirAll(root, 0o700)
	var out []string
	filepath.WalkDir(root, func(p string, de fs.DirEntry, err error) error {
		if err != nil || !de.IsDir() || p == root {
			return nil
		}
		if rel, err := filepath.Rel(root, p); err == nil {
			out = append(out, filepath.ToSlash(rel))
		}
		return nil
	})
	sort.Strings(out)
	return out
}

func cleanRelPath(p string) (string, bool) {
	p = path.Clean("/" + strings.ReplaceAll(p, "\\", "/"))
	p = strings.TrimPrefix(p, "/")
	if p == "" || p == "." || strings.HasPrefix(p, "..") {
		return "", false
	}
	return p, true
}

type profileDirFile struct {
	rel     string
	full    string
	modTime time.Time
}

func (s *Server) profileDirectoryFiles(dirs []string) []profileDirFile {
	root := s.profileDirRoot()
	var out []profileDirFile
	for _, d := range dirs {
		rel, ok := cleanRelPath(d)
		if !ok {
			continue
		}
		base := filepath.Join(root, filepath.FromSlash(rel))
		filepath.WalkDir(base, func(p string, de fs.DirEntry, err error) error {
			if err != nil || de.IsDir() {
				return nil
			}
			info, err := de.Info()
			if err != nil {
				return nil
			}
			r, err := filepath.Rel(root, p)
			if err != nil {
				return nil
			}
			if err := checkReadable(p); err != nil {
				s.log.Warn("devices do not get a file of a profile folder; change its permissions or remove it", "file", p, "err", err)
				return nil
			}
			out = append(out, profileDirFile{rel: filepath.ToSlash(r), full: p, modTime: info.ModTime()})
			return nil
		})
	}
	return out
}

// checkReadable tells why a file cannot go into an archive, which would otherwise break off in the middle.
func checkReadable(path string) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return errors.New("this is not a file")
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	return f.Close()
}

func (s *Server) profileApplies(p DeviceProfile, groups []string) bool {
	if !p.Active {
		return false
	}
	if len(p.Groups) == 0 {
		return true
	}
	for _, g := range p.Groups {
		if containsFold(groups, g) {
			return true
		}
	}
	return false
}

func (s *Server) namedProfileFiles(enrollment bool, tool string, groups []string, cut time.Time) []zipEntry {
	if s.devProfiles == nil {
		return nil
	}
	var out []zipEntry
	for _, p := range s.devProfiles.profiles.All() {
		if !s.profileApplies(p, groups) {
			continue
		}
		switch {
		case tool != "":
			if p.Type != profileTypeTool || !strings.EqualFold(p.Tool, tool) {
				continue
			}
		case p.Type == profileTypeTool:
			continue
		case enrollment && !p.ApplyOnEnrollment:
			continue
		case !enrollment && !p.ApplyOnConnect:
			continue
		}
		for _, f := range s.devProfiles.filesOf(p.ID) {
			if !cut.IsZero() && f.Updated.Before(cut) && p.Updated.Before(cut) {
				continue
			}
			if entry, ok := storedEntry(safeFileName(f.Name), s.devProfiles.blobs, f.Hash); ok {
				out = append(out, entry)
			}
		}
		for _, df := range s.profileDirectoryFiles(p.Directories) {
			if !cut.IsZero() && df.modTime.Before(cut) {
				continue
			}
			out = append(out, zipEntry{Name: df.rel, Path: df.full})
		}
	}
	return out
}

func (s *Server) profileJSON(p DeviceProfile) map[string]any {
	groups := p.Groups
	if groups == nil {
		groups = []string{}
	}
	return map[string]any{
		"id": p.ID, "name": p.Name, "active": p.Active, "applyOnEnrollment": p.ApplyOnEnrollment, "applyOnConnect": p.ApplyOnConnect,
		"type": p.Type, "updated": isoTime(p.Updated), "tool": p.Tool, "groupNames": groups, "groupVector": s.groupVector(groups),
	}
}

func (s *Server) groupVector(groups []string) string {
	mask := s.dir.Mask(groups)
	var b strings.Builder
	for i := 0; i < len(mask)*64; i++ {
		if mask.Has(i) {
			b.WriteByte('1')
		} else {
			b.WriteByte('0')
		}
	}
	return strings.TrimRight(b.String(), "0")
}

func (s *Server) profileFileJSON(f DeviceProfileFile) map[string]any {
	return map[string]any{"id": f.ID, "profileId": f.ProfileID, "name": f.Name, "size": f.Size}
}

func (s *Server) loadDeviceProfile(w http.ResponseWriter, r *http.Request) (DeviceProfile, bool) {
	p, ok := s.devProfiles.byName(r.PathValue("name"))
	if !ok {
		writeJSON(w, http.StatusNotFound, s.envelope("error", "no profile named "+r.PathValue("name")))
	}
	return p, ok
}

func (s *Server) saveDeviceProfile(p DeviceProfile) error {
	p.Updated = time.Now().UTC()
	return s.devProfiles.profiles.Put(strconv.FormatInt(p.ID, 10), p)
}

func (s *Server) devProfileList(w http.ResponseWriter, r *http.Request) {
	list := s.devProfiles.profiles.All()
	sort.Slice(list, func(i, j int) bool { return list[i].ID < list[j].ID })
	out := []map[string]any{}
	for _, p := range list {
		out = append(out, s.profileJSON(p))
	}
	writeJSON(w, http.StatusOK, s.envelope("com.bbn.marti.device.profile.model.Profile", out))
}

func (s *Server) devProfileGet(w http.ResponseWriter, r *http.Request) {
	if p, ok := s.loadDeviceProfile(w, r); ok {
		writeJSON(w, http.StatusOK, s.envelope("com.bbn.marti.device.profile.model.Profile", s.profileJSON(p)))
	}
}

func (s *Server) devProfileCreate(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimSpace(r.PathValue("name"))
	if name == "" || len(name) > maxProfileNameChars {
		writeJSON(w, http.StatusBadRequest, s.envelope("error", "invalid profile name"))
		return
	}
	numbering.Lock()
	defer numbering.Unlock()
	if _, exists := s.devProfiles.byName(name); exists {
		writeJSON(w, http.StatusConflict, s.envelope("error", "a profile with that name already exists"))
		return
	}
	q := r.URL.Query()
	var groups []string
	for _, g := range q["group"] {
		groups = append(groups, splitList(g)...)
	}
	p := DeviceProfile{
		ID:     nextID(s.devProfiles.profiles),
		Name:   name,
		Active: true,
		Type:   firstNonEmpty(q.Get("type"), profileTypeConnection),
		Groups: groups,
		Tool:   q.Get("tool"),
	}
	if p.Type == profileTypeEnrollment {
		p.ApplyOnEnrollment = true
	} else if p.Type == profileTypeConnection {
		p.ApplyOnConnect = true
	}
	if err := s.saveDeviceProfile(p); err != nil {
		writeJSON(w, http.StatusInternalServerError, s.envelope("error", err.Error()))
		return
	}
	p, _ = s.devProfiles.byName(name)
	writeJSON(w, http.StatusOK, s.envelope("com.bbn.marti.device.profile.model.Profile", s.profileJSON(p)))
}

func (s *Server) devProfileUpdate(w http.ResponseWriter, r *http.Request) {
	p, ok := s.loadDeviceProfile(w, r)
	if !ok {
		return
	}
	var body struct {
		Name              *string   `json:"name"`
		Active            *bool     `json:"active"`
		ApplyOnEnrollment *bool     `json:"applyOnEnrollment"`
		ApplyOnConnect    *bool     `json:"applyOnConnect"`
		Type              *string   `json:"type"`
		Tool              *string   `json:"tool"`
		Groups            *[]string `json:"groupNames"`
		GroupsAlt         *[]string `json:"groups"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, s.envelope("error", "expected a JSON profile"))
		return
	}
	if body.Name != nil && strings.TrimSpace(*body.Name) != "" {
		if other, exists := s.devProfiles.byName(*body.Name); exists && other.ID != p.ID {
			writeJSON(w, http.StatusConflict, s.envelope("error", "a profile with that name already exists"))
			return
		}
		p.Name = strings.TrimSpace(*body.Name)
	}
	if body.Active != nil {
		p.Active = *body.Active
	}
	if body.ApplyOnEnrollment != nil {
		p.ApplyOnEnrollment = *body.ApplyOnEnrollment
	}
	if body.ApplyOnConnect != nil {
		p.ApplyOnConnect = *body.ApplyOnConnect
	}
	if body.Type != nil && *body.Type != "" {
		p.Type = *body.Type
	}
	if body.Tool != nil {
		p.Tool = *body.Tool
	}
	if body.Groups != nil {
		p.Groups = *body.Groups
	} else if body.GroupsAlt != nil {
		p.Groups = *body.GroupsAlt
	}
	if err := s.saveDeviceProfile(p); err != nil {
		writeJSON(w, http.StatusInternalServerError, s.envelope("error", err.Error()))
		return
	}
	writeJSON(w, http.StatusOK, s.envelope("com.bbn.marti.device.profile.model.Profile", s.profileJSON(p)))
}

func (s *Server) devProfileDelete(w http.ResponseWriter, r *http.Request) {
	key := r.PathValue("name")
	p, ok := s.devProfiles.byName(key)
	if !ok {
		if p, ok = s.devProfiles.profiles.Get(key); !ok {
			writeJSON(w, http.StatusNotFound, s.envelope("error", "no such profile"))
			return
		}
	}
	for _, f := range s.devProfiles.filesOf(p.ID) {
		if s.saveFailed(w, "device profile", s.devProfiles.deleteFile(f)) {
			return
		}
	}
	if s.saveFailed(w, "device profile", s.devProfiles.profiles.Delete(strconv.FormatInt(p.ID, 10))) {
		return
	}
	w.WriteHeader(http.StatusOK)
}

func (s *Server) devProfileFiles(w http.ResponseWriter, r *http.Request) {
	p, ok := s.loadDeviceProfile(w, r)
	if !ok {
		return
	}
	out := []map[string]any{}
	for _, f := range s.devProfiles.filesOf(p.ID) {
		out = append(out, s.profileFileJSON(f))
	}
	writeJSON(w, http.StatusOK, s.envelope("com.bbn.marti.device.profile.model.ProfileFile", out))
}

func (s *Server) devProfileAddFile(w http.ResponseWriter, r *http.Request) {
	p, ok := s.loadDeviceProfile(w, r)
	if !ok {
		return
	}
	name := safeFileName(r.URL.Query().Get("filename"))
	if r.URL.Query().Get("filename") == "" {
		writeJSON(w, http.StatusBadRequest, s.envelope("error", "filename is required"))
		return
	}
	passOn(r)
	hash, size, err := s.devProfiles.blobs.Put(r.Body, s.uploadLimit())
	if err != nil {
		writeJSON(w, http.StatusBadRequest, s.envelope("error", err.Error()))
		return
	}
	numbering.Lock()
	defer numbering.Unlock()
	// The profile may have been changed or deleted while its file was uploading.
	if p, ok = s.devProfiles.profiles.Get(strconv.FormatInt(p.ID, 10)); !ok {
		writeJSON(w, http.StatusNotFound, s.envelope("error", "the profile was deleted"))
		return
	}
	replaced := ""
	f := DeviceProfileFile{
		ID:        nextID(s.devProfiles.files),
		ProfileID: p.ID,
		Name:      name,
		Hash:      hash,
		Size:      size,
		Updated:   time.Now().UTC(),
	}
	for _, old := range s.devProfiles.filesOf(p.ID) {
		if old.Name == name {
			f.ID, replaced = old.ID, old.Hash
		}
	}
	if err := s.devProfiles.files.Put(strconv.FormatInt(f.ID, 10), f); err != nil {
		writeJSON(w, http.StatusInternalServerError, s.envelope("error", err.Error()))
		return
	}
	s.devProfiles.deleteUnusedContent(replaced)
	if s.saveFailed(w, "device profile", s.saveDeviceProfile(p)) {
		return
	}
	writeJSON(w, http.StatusOK, s.envelope("com.bbn.marti.device.profile.model.ProfileFile", s.profileFileJSON(f)))
}

func (s *Server) loadProfileFile(w http.ResponseWriter, r *http.Request) (DeviceProfile, DeviceProfileFile, bool) {
	p, ok := s.loadDeviceProfile(w, r)
	if !ok {
		return p, DeviceProfileFile{}, false
	}
	f, ok := s.devProfiles.files.Get(r.PathValue("id"))
	if !ok || f.ProfileID != p.ID {
		writeJSON(w, http.StatusNotFound, s.envelope("error", "no such file in this profile"))
		return p, f, false
	}
	return p, f, true
}

func (s *Server) devProfileGetFile(w http.ResponseWriter, r *http.Request) {
	_, f, ok := s.loadProfileFile(w, r)
	if !ok {
		return
	}
	fh, err := s.devProfiles.blobs.Open(f.Hash)
	if err != nil {
		writeJSON(w, http.StatusNotFound, s.envelope("error", "file data missing"))
		return
	}
	defer fh.Close()
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", `attachment; filename="`+safeFileName(f.Name)+`"`)
	http.ServeContent(w, r, f.Name, f.Updated, fh)
}

func (s *Server) devProfileDeleteFile(w http.ResponseWriter, r *http.Request) {
	p, f, ok := s.loadProfileFile(w, r)
	if !ok {
		return
	}
	if s.saveFailed(w, "device profile", s.devProfiles.deleteFile(f)) {
		return
	}
	if s.saveFailed(w, "device profile", s.saveDeviceProfile(p)) {
		return
	}
	w.WriteHeader(http.StatusOK)
}

func (s *Server) devProfileValidDirectories(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.envelope("java.lang.String", s.validProfileDirectories()))
}

func (s *Server) devProfileDirectories(w http.ResponseWriter, r *http.Request) {
	p, ok := s.loadDeviceProfile(w, r)
	if !ok {
		return
	}
	switch r.Method {
	case http.MethodDelete:
		p.Directories = nil
		if s.saveFailed(w, "device profile", s.saveDeviceProfile(p)) {
			return
		}
		w.WriteHeader(http.StatusOK)
		return
	case http.MethodPut:
		valid := s.validProfileDirectories()
		var dirs []string
		for _, d := range splitList(r.PathValue("dirs")) {
			rel, ok := cleanRelPath(d)
			if !ok || !slices.Contains(valid, rel) {
				writeJSON(w, http.StatusBadRequest, s.envelope("error", "not a profile directory: "+d))
				return
			}
			dirs = append(dirs, rel)
		}
		p.Directories = dirs
		if s.saveFailed(w, "device profile", s.saveDeviceProfile(p)) {
			return
		}
	}
	dirs := p.Directories
	if dirs == nil {
		dirs = []string{}
	}
	writeJSON(w, http.StatusOK, s.envelope("java.lang.String", dirs))
}

// profilePackage lists what the package of a device profile holds.
func (s *Server) profilePackage(p DeviceProfile) ([]zipEntry, error) {
	files := s.devProfiles.filesOf(p.ID)
	var entries []zipEntry
	for _, f := range files {
		if entry, ok := storedEntry(safeFileName(f.Name), s.devProfiles.blobs, f.Hash); ok {
			entries = append(entries, entry)
		}
	}
	for _, df := range s.profileDirectoryFiles(p.Directories) {
		entries = append(entries, zipEntry{Name: df.rel, Path: df.full})
	}
	if len(entries) == 0 {
		return nil, errors.New("the profile has no files")
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name)
	}
	manifest := zipEntry{Name: "MANIFEST/manifest.xml", Data: []byte(manifestXML(cot.NewUID(), p.Name, true, names))}
	return append([]zipEntry{manifest}, entries...), nil
}

func (s *Server) devProfileMissionPackage(w http.ResponseWriter, r *http.Request) {
	p, ok := s.loadDeviceProfile(w, r)
	if !ok {
		return
	}
	if id := identityOf(r); !id.Admin && !s.profileApplies(p, s.identityGroups(id)) {
		writeJSON(w, http.StatusForbidden, s.envelope("error", "your groups do not use this profile"))
		return
	}
	entries, err := s.profilePackage(p)
	if err != nil {
		writeJSON(w, http.StatusNotFound, s.envelope("error", err.Error()))
		return
	}
	if r.Method == http.MethodHead {
		w.Header().Set("Content-Type", "application/zip")
		return
	}
	s.answerZip(w, r, safeFileName(p.Name)+".zip", entries)
}

func (s *Server) devProfileSend(w http.ResponseWriter, r *http.Request) {
	p, ok := s.loadDeviceProfile(w, r)
	if !ok {
		return
	}
	var to []string
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&to); err != nil || len(to) == 0 {
		writeJSON(w, http.StatusBadRequest, s.envelope("error", "expected a JSON list of client UIDs"))
		return
	}
	entries, err := s.profilePackage(p)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, s.envelope("error", err.Error()))
		return
	}
	if _, err := s.pushPackage(r, safeFileName(p.Name)+".zip", p.Name, entries, p.Groups, to); err != nil {
		writeJSON(w, http.StatusInternalServerError, s.envelope("error", err.Error()))
		return
	}
	w.WriteHeader(http.StatusOK)
}

func (s *Server) pushPackage(
	r *http.Request,
	fileName, label string,
	entries []zipEntry,
	groups, to []string,
) (Resource, error) {
	id := identityOf(r)
	submitter := s.Config().Name
	if id != nil && id.Name != "" {
		submitter = id.Name
	}
	mine := func(old Resource) bool { return s.canEdit(id, old) && slices.Equal(old.Groups, groups) }
	res, err := s.res.Add(zipReader(r.Context(), entries), s.uploadLimit(), mine, func(hash string, _ int64) (Resource, error) {
		return Resource{
			UID:        hash,
			Name:       fileName,
			MIMEType:   "application/zip",
			Keywords:   []string{"missionpackage"},
			Tool:       "public",
			CreatorUID: s.UID(),
			Submitter:  submitter,
			Submitted:  time.Now().UTC(),
			Groups:     groups,
			Expiration: -1,
			Package:    true,
		}, nil
	})
	if err != nil {
		return res, err
	}
	hash := res.Hash
	url := s.offeredFileURL(r, res.UID)
	e := cot.New(cot.NewUID(), "b-f-t-r", "h-e", 10*time.Minute)
	e.Point.Hae = 0
	e.Detail.AddNew(
		"fileshare",
		"filename",
		fileName,
		"senderUrl",
		url,
		"sizeInBytes",
		strconv.FormatInt(res.Size, 10),
		"sha256",
		hash,
		"senderUid",
		s.UID(),
		"senderCallsign",
		s.Config().Name,
		"name",
		label,
	)
	e.Detail.AddNew("ackrequest", "uid", cot.NewUID(), "ackrequested", "true", "tag", fileName)
	dests := make([]cot.Dest, 0, len(to))
	for _, t := range to {
		if t = strings.TrimSpace(t); t == "" {
			continue
		}
		if s.hub.ByUID(t) == nil && s.hub.ByCallsign(t) != nil {
			dests = append(dests, cot.Dest{Callsign: t})
		} else {
			dests = append(dests, cot.Dest{UID: t})
		}
	}
	e.SetDests(dests)
	msg := NewMessage(e, nil, nil)
	msg.Everyone = true
	msg.NoReplay = true
	s.hub.Publish(msg)
	return res, nil
}

func (s *Server) martiToolProfileFile(w http.ResponseWriter, r *http.Request) {
	tool := strings.TrimSpace(r.PathValue("tool"))
	q := r.URL.Query()
	var cut time.Time
	if n, err := parseInt64(q.Get("syncSecago")); err == nil && n > 0 {
		cut = time.Now().Add(-time.Duration(n) * time.Second)
	}
	groups := s.clientGroups(r, q.Get("clientUid"))
	want := map[string]bool{}
	for _, v := range q["relativePath"] {
		for _, p := range splitList(v) {
			if rel, ok := cleanRelPath(p); ok {
				want[rel] = true
			}
		}
	}
	var entries []zipEntry
	if s.devProfiles != nil {
		for _, p := range s.devProfiles.profiles.All() {
			if p.Type != profileTypeTool || !strings.EqualFold(p.Tool, tool) || !s.profileApplies(p, groups) {
				continue
			}
			for _, df := range s.profileDirectoryFiles(p.Directories) {
				if (len(want) > 0 && !want[df.rel]) || (!cut.IsZero() && df.modTime.Before(cut)) {
					continue
				}
				entries = append(entries, zipEntry{Name: df.rel, Path: df.full})
			}
			for _, f := range s.devProfiles.filesOf(p.ID) {
				if (len(want) > 0 && !want[f.Name]) || (!cut.IsZero() && f.Updated.Before(cut)) {
					continue
				}
				if entry, ok := storedEntry(safeFileName(f.Name), s.devProfiles.blobs, f.Hash); ok {
					entries = append(entries, entry)
				}
			}
		}
	}
	if len(entries) == 0 {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name)
	}
	manifest := zipEntry{Name: "MANIFEST/manifest.xml", Data: []byte(manifestXML(cot.NewUID(), s.Config().Name+" "+tool+" files", true, names))}
	s.answerZip(w, r, "profile.zip", append([]zipEntry{manifest}, entries...))
}

// isOwnDevice reports whether a connected device belongs to this caller.
func (s *Server) isOwnDevice(id *Identity, c *Client) bool {
	owner := c.Identity()
	if owner == nil || owner.Anon || owner.Name == "" {
		return id.Anon
	}
	return signedInAs(id, owner.Name)
}

// clientGroups lists the groups whose profiles a device gets.
func (s *Server) clientGroups(r *http.Request, clientUID string) []string {
	id := identityOf(r)
	if id == nil {
		return nil
	}
	if c := s.hub.ByUID(clientUID); c != nil && s.isOwnDevice(id, c) {
		return s.dir.Names(c.OutMask())
	}
	return s.identityGroups(id)
}

func (s *Server) deviceProfileRouter(w http.ResponseWriter, r *http.Request) {
	seg := pathSegments(r, "/Marti/api/device/profile")
	method := r.Method
	admin := func(h http.HandlerFunc) {
		if id := identityOf(r); id == nil || !id.Admin {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "administrator access required"})
			return
		}
		h(w, r)
	}
	get := method == http.MethodGet || method == http.MethodHead
	switch {
	case len(seg) == 0 && get:
		admin(s.devProfileList)
	case len(seg) == 1 && seg[0] == "connection" && get:
		s.martiConnectionProfile(w, r)
	case len(seg) == 1 && seg[0] == "directories" && get:
		admin(s.devProfileValidDirectories)
	case len(seg) == 2 && seg[0] == "tool" && get:
		r.SetPathValue("tool", seg[1])
		s.martiToolProfile(w, r)
	case len(seg) == 3 && seg[0] == "tool" && seg[2] == "file" && get:
		r.SetPathValue("tool", seg[1])
		s.martiToolProfileFile(w, r)
	case len(seg) == 1:
		r.SetPathValue("name", seg[0])
		switch method {
		case http.MethodGet:
			admin(s.devProfileGet)
		case http.MethodPost:
			admin(s.devProfileCreate)
		case http.MethodPut:
			admin(s.devProfileUpdate)
		case http.MethodDelete:
			admin(s.devProfileDelete)
		default:
			s.martiUnknown(w, r)
		}
	case len(seg) >= 2:
		r.SetPathValue("name", seg[0])
		switch {
		case seg[1] == "files" && len(seg) == 2 && get:
			admin(s.devProfileFiles)
		case seg[1] == "file" && len(seg) == 2 && method == http.MethodPut:
			admin(s.devProfileAddFile)
		case seg[1] == "file" && len(seg) == 3 && get:
			r.SetPathValue("id", seg[2])
			admin(s.devProfileGetFile)
		case seg[1] == "file" && len(seg) == 3 && method == http.MethodDelete:
			r.SetPathValue("id", seg[2])
			admin(s.devProfileDeleteFile)
		case seg[1] == "directories" && len(seg) == 2 && (get || method == http.MethodDelete):
			admin(s.devProfileDirectories)
		case seg[1] == "directories" && len(seg) == 3 && method == http.MethodPut:
			r.SetPathValue("dirs", seg[2])
			admin(s.devProfileDirectories)
		case seg[1] == "send" && len(seg) == 2 && method == http.MethodPost:
			admin(s.devProfileSend)
		case seg[1] == "missionpackage" && len(seg) == 2 && get:
			s.devProfileMissionPackage(w, r)
		default:
			s.martiUnknown(w, r)
		}
	default:
		s.martiUnknown(w, r)
	}
}
