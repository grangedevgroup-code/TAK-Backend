package server

import (
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/cot"
	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/store"
)

type Resource struct {
	UID        string    `json:"uid"`
	Hash       string    `json:"hash"`
	Name       string    `json:"name"`
	MIMEType   string    `json:"mimeType"`
	Size       int64     `json:"size"`
	Keywords   []string  `json:"keywords"`
	Tool       string    `json:"tool"`
	CreatorUID string    `json:"creatorUid"`
	Submitter  string    `json:"submitter"`
	Submitted  time.Time `json:"submitted"`
	Groups     []string  `json:"groups"`
	Expiration int64     `json:"expiration"`
	Lat        float64   `json:"lat,omitempty"`
	Lon        float64   `json:"lon,omitempty"`
	Alt        float64   `json:"alt,omitempty"`
	Key        int64     `json:"primaryKey"`
	Package    bool      `json:"package"`
	Enrollment bool      `json:"enrollment,omitempty"`
	Connection bool      `json:"connection,omitempty"`
	// Checklist names the checklist that saved this file.
	Checklist string `json:"checklist,omitempty"`
}

type Resources struct {
	db    *store.Collection[Resource]
	blobs *store.Blobs
	next  atomic.Int64

	// mu keeps a check of the current record and the write that follows it together.
	mu sync.Mutex

	// listed reports whether a mission still lists this version, so replacing the file keeps it.
	listed func(old Resource) bool
}

func OpenResources(dir string) (*Resources, error) {
	db, err := store.Open[Resource](filepath.Join(dir, "db", "resources.jsonl"), true)
	if err != nil {
		return nil, err
	}
	blobs, err := store.OpenBlobs(filepath.Join(dir, "files"))
	if err != nil {
		return nil, err
	}
	r := &Resources{db: db, blobs: blobs, listed: func(Resource) bool { return false }}
	var max int64
	for _, res := range db.All() {
		if res.Key > max {
			max = res.Key
		}
	}
	r.next.Store(max)
	return r, nil
}

func (rs *Resources) Close() { rs.db.Close() }

func (rs *Resources) Blobs() *store.Blobs { return rs.blobs }

func (rs *Resources) Get(key string) (Resource, bool) {
	return rs.Find(key, func(Resource) bool { return true })
}

// Find returns the wanted file with this uid or else the newest wanted file whose content has this hash.
func (rs *Resources) Find(key string, wanted func(Resource) bool) (Resource, bool) {
	if r, ok := rs.db.Get(key); ok && wanted(r) {
		return r, true
	}
	hash := strings.ToLower(key)
	if !store.ValidHash(hash) {
		return Resource{}, false
	}
	var best Resource
	found := false
	for _, r := range rs.db.All() {
		if r.Hash == hash && (!found || r.Submitted.After(best.Submitted)) && wanted(r) {
			best, found = r, true
		}
	}
	return best, found
}

func (rs *Resources) All() []Resource {
	all := rs.db.All()
	sort.Slice(all, func(i, j int) bool { return all[i].Submitted.After(all[j].Submitted) })
	return all
}

// Add saves content and its record, under a new uid when the file that has the uid may not be replaced.
func (rs *Resources) Add(
	src io.Reader,
	limit int64,
	mayReplace func(old Resource) bool,
	describe func(hash string, size int64) (Resource, error),
) (Resource, error) {
	hash, size, err := rs.blobs.PutHeld(src, limit)
	if err != nil {
		return Resource{}, err
	}
	res, err := describe(hash, size)
	if err == nil {
		res.Hash, res.Size = hash, size
		res, err = rs.addRecord(res, mayReplace)
	}
	rs.blobs.Release(hash)
	if err != nil {
		return Resource{}, errors.Join(err, rs.dropUnused(hash))
	}
	return res, nil
}

func (rs *Resources) addRecord(r Resource, mayReplace func(old Resource) bool) (Resource, error) {
	rs.mu.Lock()
	defer rs.mu.Unlock()
	old, taken := rs.db.Get(r.UID)
	if taken && !mayReplace(old) {
		r.UID, taken = cot.NewUID(), false
	}
	r.Key = old.Key
	if !taken {
		r.Key = rs.next.Add(1)
	}
	if err := rs.db.Put(r.UID, r); err != nil {
		return r, err
	}
	if taken && old.Hash != r.Hash {
		return r, rs.retire(old)
	}
	return r, nil
}

// retire deletes replaced content, or keeps it under its hash while a mission lists it.
func (rs *Resources) retire(old Resource) error {
	if !rs.listed(old) {
		return rs.dropUnused(old.Hash)
	}
	if _, ok := rs.Get(old.Hash); ok {
		return nil
	}
	old.UID, old.Key = old.Hash, rs.next.Add(1)
	return rs.db.Put(old.UID, old)
}

func (rs *Resources) dropUnused(hash string) error {
	if _, used := rs.Get(hash); used {
		return nil
	}
	return rs.blobs.Delete(hash)
}

func (rs *Resources) Delete(uid string) error {
	rs.mu.Lock()
	defer rs.mu.Unlock()
	r, ok := rs.db.Get(uid)
	if !ok {
		return store.ErrNotFound
	}
	if err := rs.db.Delete(uid); err != nil {
		return err
	}
	return rs.dropUnused(r.Hash)
}

func (rs *Resources) Update(uid string, fn func(r *Resource)) (Resource, error) {
	return rs.db.Update(uid, func(r Resource, ok bool) (Resource, bool, error) {
		if !ok {
			return r, false, store.ErrNotFound
		}
		fn(&r)
		return r, true, nil
	})
}

func (s *Server) resourceVisible(id *Identity, r Resource) bool {
	if id == nil {
		return false
	}
	if id.Admin || len(r.Groups) == 0 {
		return true
	}
	if !id.Anon && id.Name == r.Submitter {
		return true
	}
	return s.visibleTo(id, s.dir.Mask(r.Groups))
}

// visibleFile finds a file by uid or hash among those the user may see.
func (s *Server) visibleFile(id *Identity, key string) (Resource, bool) {
	return s.res.Find(key, func(r Resource) bool { return s.resourceVisible(id, r) })
}

// editableFile finds a file by uid or hash among those the user may change.
func (s *Server) editableFile(id *Identity, key string) (Resource, bool) {
	return s.res.Find(key, func(r Resource) bool { return s.canEdit(id, r) })
}

// ownGroups keeps the groups the user may share with, or gives the user's own when none are left.
func (s *Server) ownGroups(id *Identity, wanted []string) []string {
	mine := s.identityGroups(id)
	if id != nil && id.Admin && len(wanted) > 0 {
		return wanted
	}
	kept := slices.DeleteFunc(slices.Clone(wanted), func(g string) bool { return !slices.Contains(mine, g) })
	if len(kept) == 0 {
		return mine
	}
	return kept
}

// identityGroups returns the caller's active groups, or the assigned ones when all of them are turned off.
func (s *Server) identityGroups(id *Identity) []string {
	if id == nil {
		return []string{s.dir.AnonGroup()}
	}
	if active := s.dir.Names(id.In); len(active) > 0 {
		return active
	}
	if u, ok := s.dir.User(id.Name); ok && !id.Anon {
		if len(u.In) > 0 {
			return slices.Clone(u.In)
		}
		if len(u.Out) > 0 {
			return slices.Clone(u.Out)
		}
	}
	return []string{s.dir.AnonGroup()}
}

func (s *Server) uploadLimit() int64 {
	return int64(s.Config().Limits.MaxUploadMB) << 20
}

var errNoFile = errors.New("no file found in the upload")

func (s *Server) readUpload(w http.ResponseWriter, r *http.Request) (io.Reader, string, string, func(), error) {
	passOn(r)
	r.Body = http.MaxBytesReader(w, r.Body, s.uploadLimit()+1<<20)
	ct := r.Header.Get("Content-Type")
	mt, _, _ := mime.ParseMediaType(ct)
	if strings.HasPrefix(mt, "multipart/") {
		mr, err := r.MultipartReader()
		if err != nil {
			return nil, "", "", nil, err
		}
		for {
			part, err := mr.NextPart()
			if err != nil {
				break
			}
			if part.FormName() == "assetfile" || part.FormName() == "resource" || part.FileName() != "" {
				return part, path.Base(
						strings.ReplaceAll(part.FileName(), "\\", "/"),
					), part.Header.Get(
						"Content-Type",
					), func() { part.Close() }, nil
			}
			part.Close()
		}
		return nil, "", "", nil, errNoFile
	}
	if mt == "application/x-www-form-urlencoded" {
		return nil, "", "", nil, errNoFile
	}
	return r.Body, "", mt, func() {}, nil
}

// storeUpload saves the uploaded file under the given details once every check accepts its hash.
func (s *Server) storeUpload(
	w http.ResponseWriter,
	r *http.Request,
	defaults Resource,
	checks ...func(hash string) error,
) (Resource, int, error) {
	src, fname, ctype, done, err := s.readUpload(w, r)
	if err != nil {
		return Resource{}, http.StatusBadRequest, err
	}
	defer done()
	id := identityOf(r)
	mayReplace := func(old Resource) bool {
		return s.canEdit(id, old) || (old.Submitter != "" && old.Submitter == defaults.Submitter)
	}
	status := http.StatusBadRequest
	res, err := s.res.Add(src, s.uploadLimit(), mayReplace, func(hash string, _ int64) (Resource, error) {
		for _, check := range checks {
			if err := check(hash); err != nil {
				return Resource{}, err
			}
		}
		status = http.StatusInternalServerError
		return uploadedFile(defaults, hash, fname, ctype), nil
	})
	if err != nil {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) || strings.Contains(err.Error(), "larger than") {
			status = http.StatusRequestEntityTooLarge
		}
		return Resource{}, status, err
	}
	return res, http.StatusOK, nil
}

// uploadedFile fills in what the uploader left out of a file's details.
func uploadedFile(res Resource, hash, fileName, contentType string) Resource {
	res.Name = safeFileName(firstNonEmpty(res.Name, fileName, hash[:shortHashChars]))
	if res.MIMEType == "" {
		res.MIMEType = firstNonEmpty(
			contentType,
			mime.TypeByExtension(strings.ToLower(path.Ext(res.Name))),
			"application/octet-stream",
		)
	}
	// A uid that looks like a hash has to be the hash of this content, or it would hide the real file.
	if res.UID == "" || store.ValidHash(strings.ToLower(res.UID)) {
		res.UID = hash
	}
	if res.Submitted.IsZero() {
		res.Submitted = time.Now().UTC()
	}
	if res.Expiration == 0 {
		res.Expiration = -1
	}
	return res
}

func (s *Server) contentURL(r *http.Request, uid string) string {
	return s.baseURL(r) + "/Marti/sync/content?hash=" + uid
}

func splitList(v string) []string {
	var out []string
	for _, p := range strings.Split(v, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func (s *Server) martiMissionUpload(w http.ResponseWriter, r *http.Request) {
	id := identityOf(r)
	q := r.URL.Query()
	hash := strings.ToLower(strings.TrimSpace(q.Get("hash")))
	def := Resource{
		Name:       q.Get("filename"),
		MIMEType:   firstNonEmpty(q.Get("mimetype"), "application/x-zip-compressed"),
		Keywords:   splitList(firstNonEmpty(q.Get("keyword"), q.Get("keywords"), "missionpackage")),
		Tool:       firstNonEmpty(q.Get("tool"), "public"),
		CreatorUID: firstNonEmpty(q.Get("creatorUid"), q.Get("CreatorUid")),
		Submitter:  id.Name,
		Groups:     s.identityGroups(id),
		Package:    true,
	}
	if g := q["groups"]; len(g) > 0 {
		def.Groups = s.ownGroups(id, g)
	}
	if hash != "" {
		def.UID = hash
	}
	if def.Name != "" && !strings.Contains(def.Name, ".") {
		def.Name += ".zip"
	}
	res, code, err := s.storeUpload(w, r, def)
	if err != nil {
		writeText(w, code, "upload failed: "+err.Error())
		return
	}
	if hash != "" && store.ValidHash(hash) && hash != res.Hash {
		s.log.Warn("uploaded package hash differs from the hash the client sent", "client", hash, "actual", res.Hash)
	}
	s.log.Info("data package uploaded", "name", res.Name, "user", id.Name, "size", res.Size, "uid", res.UID)
	writeText(w, http.StatusOK, s.contentURL(r, res.UID))
}

func (s *Server) martiMissionQuery(w http.ResponseWriter, r *http.Request) {
	key := r.URL.Query().Get("hash")
	res, ok := s.visibleFile(identityOf(r), key)
	if !ok || !s.res.blobs.Exists(res.Hash) {
		writeText(w, http.StatusNotFound, "File not found")
		return
	}
	writeText(w, http.StatusOK, s.contentURL(r, res.UID))
}

func (s *Server) martiSyncUpload(w http.ResponseWriter, r *http.Request) {
	id := identityOf(r)
	q := r.URL.Query()
	def := Resource{
		Name:       q.Get("name"),
		Keywords:   append(splitList(q.Get("keywords")), q["keyword"]...),
		Tool:       firstNonEmpty(q.Get("tool"), "public"),
		CreatorUID: firstNonEmpty(q.Get("creatorUid"), q.Get("CreatorUid")),
		Submitter:  id.Name,
		Groups:     s.identityGroups(id),
		UID:        firstNonEmpty(q.Get("uid"), cot.NewUID()),
	}
	if def.Keywords == nil {
		def.Keywords = []string{}
	}
	def.Lat, _ = strconv.ParseFloat(q.Get("latitude"), 64)
	def.Lon, _ = strconv.ParseFloat(q.Get("longitude"), 64)
	def.Alt, _ = strconv.ParseFloat(q.Get("altitude"), 64)
	res, code, err := s.storeUpload(w, r, def)
	if err != nil {
		writeText(w, code, "upload failed: "+err.Error())
		return
	}
	s.log.Info("file uploaded", "name", res.Name, "user", id.Name, "size", res.Size)
	writeJSON(w, http.StatusOK, legacyMetadata(res))
}

func legacyMetadata(r Resource) map[string]any {
	kw := r.Keywords
	if kw == nil {
		kw = []string{}
	}
	return map[string]any{
		"UID":                r.UID,
		"Name":               r.Name,
		"Hash":               r.Hash,
		"CreatorUid":         r.CreatorUID,
		"SubmissionDateTime": isoTime(r.Submitted),
		"SubmissionUser":     r.Submitter,
		"EXPIRATION":         strconv.FormatInt(r.Expiration, 10),
		"Keywords":           kw,
		"MIMEType":           r.MIMEType,
		"Size":               strconv.FormatInt(r.Size, 10),
		"PrimaryKey":         strconv.FormatInt(r.Key, 10),
		"Tool":               firstNonEmpty(r.Tool, "public"),
		"Latitude":           strconv.FormatFloat(r.Lat, 'f', -1, 64),
		"Longitude":          strconv.FormatFloat(r.Lon, 'f', -1, 64),
		"Altitude":           strconv.FormatFloat(r.Alt, 'f', -1, 64),
		"Groups":             r.Groups,
	}
}

func resourceJSON(r Resource) map[string]any {
	kw := r.Keywords
	if kw == nil {
		kw = []string{}
	}
	groups := r.Groups
	if groups == nil {
		groups = []string{}
	}
	return map[string]any{
		"filename":       r.Name,
		"keywords":       kw,
		"mimeType":       r.MIMEType,
		"name":           r.Name,
		"submissionTime": isoTime(r.Submitted),
		"submitter":      r.Submitter,
		"uid":            r.UID,
		"creatorUid":     r.CreatorUID,
		"hash":           r.Hash,
		"size":           r.Size,
		"tool":           firstNonEmpty(r.Tool, "public"),
		"groups":         groups,
		"expiration":     r.Expiration,
		"latitude":       r.Lat,
		"longitude":      r.Lon,
		"altitude":       r.Alt,
	}
}

func (s *Server) searchResources(r *http.Request) []Resource {
	q := r.URL.Query()
	id := identityOf(r)
	keywords := append(splitList(q.Get("keywords")), q["keyword"]...)
	tool := q.Get("tool")
	name := firstNonEmpty(q.Get("name"), q.Get("filename"))
	uid := q.Get("uid")
	hash := strings.ToLower(q.Get("hash"))
	mimeType := q.Get("mimetype")
	creator := q.Get("creatorUid")
	var out []Resource
	for _, res := range s.res.All() {
		if !s.resourceVisible(id, res) {
			continue
		}
		if tool != "" && !strings.EqualFold(firstNonEmpty(res.Tool, "public"), tool) {
			continue
		}
		if uid != "" && res.UID != uid {
			continue
		}
		if hash != "" && res.Hash != hash {
			continue
		}
		if name != "" && !strings.Contains(strings.ToLower(res.Name), strings.ToLower(name)) {
			continue
		}
		if mimeType != "" && res.MIMEType != mimeType {
			continue
		}
		if creator != "" && res.CreatorUID != creator {
			continue
		}
		if len(keywords) > 0 {
			match := false
			for _, k := range keywords {
				if slices.ContainsFunc(res.Keywords, func(x string) bool { return strings.EqualFold(x, k) }) {
					match = true
				}
			}
			if !match {
				continue
			}
		}
		out = append(out, res)
	}
	return out
}

func (s *Server) martiSyncSearch(w http.ResponseWriter, r *http.Request) {
	list := s.searchResources(r)
	results := make([]map[string]any, 0, len(list))
	for _, res := range list {
		results = append(results, legacyMetadata(res))
	}
	writeJSON(w, http.StatusOK, map[string]any{"resultCount": len(results), "results": results})
}

func (s *Server) martiAPISyncSearch(w http.ResponseWriter, r *http.Request) {
	list := s.searchResources(r)
	data := make([]map[string]any, 0, len(list))
	for _, res := range list {
		data = append(data, resourceJSON(res))
	}
	writeJSON(w, http.StatusOK, s.envelope("Resource", data))
}

func (s *Server) serveResource(w http.ResponseWriter, r *http.Request, key string) {
	res, ok := s.visibleFile(identityOf(r), key)
	if !ok {
		writeText(w, http.StatusNotFound, "File not found")
		return
	}
	f, err := s.res.blobs.Open(res.Hash)
	if err != nil {
		writeText(w, http.StatusNotFound, "File content missing")
		return
	}
	defer f.Close()
	st, _ := f.Stat()
	w.Header().Set("Content-Type", firstNonEmpty(res.MIMEType, "application/octet-stream"))
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": res.Name}))
	w.Header().Set("Content-Security-Policy", "sandbox; default-src 'none'")
	w.Header().Set("ETag", `"`+res.Hash+`"`)
	http.ServeContent(w, r, res.Name, st.ModTime(), f)
}

func (s *Server) martiSyncContent(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	key := firstNonEmpty(q.Get("hash"), q.Get("uid"))
	if key == "" {
		writeText(w, http.StatusBadRequest, "hash or uid is required")
		return
	}
	s.serveResource(w, r, key)
}

func (s *Server) martiSyncContentPut(w http.ResponseWriter, r *http.Request) {
	s.martiSyncUpload(w, r)
}

func (s *Server) canEdit(id *Identity, res Resource) bool {
	return id != nil && (id.Admin || (!id.Anon && id.Name == res.Submitter) || (id.Anon && res.Submitter == ""))
}

const onlySubmitterMessage = "only the submitter or an administrator can change this file"

func (s *Server) martiMetadataTool(w http.ResponseWriter, r *http.Request) {
	key := r.PathValue("hash")
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		s.serveResource(w, r, key)
		return
	}
	res, ok := s.visibleFile(identityOf(r), key)
	if !ok {
		writeText(w, http.StatusNotFound, "File not found")
		return
	}
	body, _ := io.ReadAll(io.LimitReader(r.Body, 1024))
	tool := strings.TrimSpace(strings.Trim(strings.TrimSpace(string(body)), `"`))
	if tool == "" {
		tool = "public"
	}
	if res, ok = s.editableFile(identityOf(r), key); !ok {
		writeText(w, http.StatusForbidden, onlySubmitterMessage)
		return
	}
	_, err := s.res.Update(res.UID, func(x *Resource) { x.Tool = tool })
	if s.saveFailed(w, "file details", err) {
		return
	}
	w.WriteHeader(http.StatusOK)
}

func (s *Server) martiMetadataKeywords(w http.ResponseWriter, r *http.Request) {
	id, key := identityOf(r), r.PathValue("hash")
	if _, ok := s.visibleFile(id, key); !ok {
		writeText(w, http.StatusNotFound, "File not found")
		return
	}
	res, ok := s.editableFile(id, key)
	if !ok {
		writeText(w, http.StatusForbidden, onlySubmitterMessage)
		return
	}
	var kws []string
	if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&kws); err != nil {
		writeText(w, http.StatusBadRequest, "expected a JSON list of keywords")
		return
	}
	_, err := s.res.Update(res.UID, func(x *Resource) {
		for _, k := range kws {
			if !slices.Contains(x.Keywords, k) {
				x.Keywords = append(x.Keywords, k)
			}
		}
	})
	if s.saveFailed(w, "file keywords", err) {
		return
	}
	w.WriteHeader(http.StatusOK)
}

func (s *Server) martiMetadataExpiration(w http.ResponseWriter, r *http.Request) {
	res, ok := s.editableFile(identityOf(r), r.PathValue("hash"))
	if !ok {
		writeText(w, http.StatusNotFound, "File not found")
		return
	}
	exp, err := parseInt64(r.URL.Query().Get("expiration"))
	if err != nil {
		writeText(w, http.StatusBadRequest, "expiration must be seconds since 1970 or -1")
		return
	}
	_, err = s.res.Update(res.UID, func(x *Resource) { x.Expiration = exp })
	if s.saveFailed(w, "file expiration", err) {
		return
	}
	w.WriteHeader(http.StatusOK)
}

func (s *Server) martiFileGet(w http.ResponseWriter, r *http.Request) {
	s.serveResource(w, r, r.PathValue("hash"))
}

func (s *Server) martiFileDelete(w http.ResponseWriter, r *http.Request) {
	key := firstNonEmpty(r.PathValue("hash"), r.URL.Query().Get("hash"), r.URL.Query().Get("uid"))
	res, ok := s.editableFile(identityOf(r), key)
	if !ok {
		if _, exists := s.visibleFile(identityOf(r), key); !exists {
			writeText(w, http.StatusNotFound, "File not found")
			return
		}
		writeText(w, http.StatusForbidden, "only the submitter or an administrator can delete this file")
		return
	}
	if err := s.res.Delete(res.UID); err != nil && !errors.Is(err, store.ErrNotFound) {
		writeText(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.log.Info("file deleted", "name", res.Name, "by", identityOf(r).Name)
	w.WriteHeader(http.StatusOK)
}

func (s *Server) martiFilesMetadata(w http.ResponseWriter, r *http.Request) {
	id := identityOf(r)
	q := r.URL.Query()
	var data []map[string]any
	for _, res := range s.res.All() {
		if !s.resourceVisible(id, res) {
			continue
		}
		if boolParam(r, "missionPackage") && !res.Package {
			continue
		}
		if n := q.Get("name"); n != "" && !strings.Contains(strings.ToLower(res.Name), strings.ToLower(n)) {
			continue
		}
		data = append(data, map[string]any{
			"Name": res.Name, "User": res.Submitter, "Creator": res.CreatorUID, "Size": res.Size,
			"Time": isoTime(res.Submitted), "MimeType": res.MIMEType, "Keywords": res.Keywords,
			"Expiration": res.Expiration, "Hash": res.Hash, "UID": res.UID, "Tool": res.Tool,
		})
	}
	if data == nil {
		data = []map[string]any{}
	}
	writeJSON(w, http.StatusOK, s.envelope("Resource", data))
}

func (s *Server) expireResources() {
	now := time.Now().Unix()
	ret := s.Config().Retention
	var archived map[string]bool
	for _, res := range s.res.All() {
		if res.Expiration > 0 && res.Expiration < now {
			s.res.Delete(res.UID)
			s.log.Info("expired file removed", "name", res.Name)
			continue
		}
		days := ret.FileDays
		if res.Package && ret.PackageDays > 0 {
			days = ret.PackageDays
		}
		expired := days > 0 && time.Since(res.Submitted) > time.Duration(days)*24*time.Hour
		if expired && !res.Enrollment && !res.Connection && !s.missionUsesHash(res.Hash) &&
			!resourceExempt(res, ret.ExemptKeywords) {
			if archived == nil {
				archived = s.archivedHashes()
			}
			if archived[res.Hash] {
				continue
			}
			s.res.Delete(res.UID)
			s.log.Info("old file removed by retention policy", "name", res.Name)
		}
	}
}

func (s *Server) syncMetadata(w http.ResponseWriter, r *http.Request) {
	res, ok := s.visibleFile(identityOf(r), r.PathValue("hash"))
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "no file with that hash"})
		return
	}
	writeJSON(w, http.StatusOK, legacyMetadata(res))
}
