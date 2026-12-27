package server

import (
	"bytes"
	"encoding/csv"
	"net/http"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/cot"
	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/store"
)

type ProfileItem struct {
	ID         string    `json:"id"`
	Kind       string    `json:"kind"`
	Key        string    `json:"key,omitempty"`
	Class      string    `json:"class,omitempty"`
	Value      string    `json:"value,omitempty"`
	Name       string    `json:"name,omitempty"`
	Hash       string    `json:"hash,omitempty"`
	Enrollment bool      `json:"enrollment"`
	Connection bool      `json:"connection"`
	ClientUID  string    `json:"clientUid,omitempty"`
	Group      string    `json:"group,omitempty"`
	Tool       string    `json:"tool,omitempty"`
	Updated    time.Time `json:"updated"`
}

type Plugin struct {
	ID          string    `json:"id"`
	Platform    string    `json:"platform"`
	Type        string    `json:"type"`
	Package     string    `json:"package"`
	Name        string    `json:"name"`
	Version     string    `json:"version"`
	Revision    string    `json:"revision"`
	File        string    `json:"file"`
	Hash        string    `json:"hash"`
	Size        int64     `json:"size"`
	Icon        string    `json:"icon,omitempty"`
	IconHash    string    `json:"iconHash,omitempty"`
	Description string    `json:"description"`
	OSRequired  string    `json:"osRequired"`
	TAKPrereq   string    `json:"takPrereq"`
	ATAKVersion string    `json:"atakVersion,omitempty"`
	Enrollment  bool      `json:"enrollment"`
	Connection  bool      `json:"connection"`
	Updated     time.Time `json:"updated"`
}

type Profiles struct {
	items   *store.Collection[ProfileItem]
	plugins *store.Collection[Plugin]
}

func OpenProfiles(dataDir string) (*Profiles, error) {
	items, err := store.Open[ProfileItem](filepath.Join(dataDir, "db", "profiles.jsonl"), true)
	if err != nil {
		return nil, err
	}
	plugins, err := store.Open[Plugin](filepath.Join(dataDir, "db", "plugins.jsonl"), true)
	if err != nil {
		return nil, err
	}
	return &Profiles{items: items, plugins: plugins}, nil
}

func (p *Profiles) Close() {
	p.items.Close()
	p.plugins.Close()
}

func (p *Profiles) Items() []ProfileItem { return p.items.All() }

func (p *Profiles) PutItem(it ProfileItem) (ProfileItem, error) {
	if it.ID == "" {
		it.ID = cot.NewUID()
	}
	if it.Kind == "" {
		it.Kind = "pref"
	}
	if it.Class == "" && it.Kind == "pref" {
		it.Class = "String"
	}
	it.Updated = time.Now().UTC()
	return it, p.items.Put(it.ID, it)
}

func (p *Profiles) DeleteItem(id string) error { return p.items.Delete(id) }

func (p *Profiles) Plugins() []Plugin {
	list := p.plugins.All()
	sort.Slice(list, func(i, j int) bool { return list[i].Name < list[j].Name })
	return list
}

func (p *Profiles) PutPlugin(pl Plugin) (Plugin, error) {
	if pl.ID == "" {
		pl.ID = cot.NewUID()
	}
	pl.Updated = time.Now().UTC()
	return pl, p.plugins.Put(pl.ID, pl)
}

func (p *Profiles) DeletePlugin(id string) error { return p.plugins.Delete(id) }

type profileBundle struct {
	prefs []prefEntry
	files []zipEntry
}

func javaClass(c string) string {
	switch strings.ToLower(strings.TrimPrefix(strings.TrimPrefix(c, "class "), "java.lang.")) {
	case "boolean":
		return "class java.lang.Boolean"
	case "integer", "int":
		return "class java.lang.Integer"
	case "long":
		return "class java.lang.Long"
	case "float", "double":
		return "class java.lang.Float"
	}
	return "class java.lang.String"
}

// profileFor is who asks for a profile and from which device.
type profileFor struct {
	id     *Identity
	groups []string
	device string
}

// profileCaller finds who asks for a profile, leaving out a device that belongs to someone else.
func (s *Server) profileCaller(r *http.Request) profileFor {
	id, uid := identityOf(r), r.URL.Query().Get("clientUid")
	owner := s.deviceUser(uid)
	if owner != "" && !signedInAs(id, owner) && (id == nil || !id.Admin) {
		uid = ""
	}
	return profileFor{id: id, groups: s.clientGroups(r, uid), device: uid}
}

func (s *Server) profileEntries(enrollment bool, caller profileFor, secago int64) profileBundle {
	var b profileBundle
	if s.profiles == nil {
		return b
	}
	cut := time.Time{}
	if secago > 0 {
		cut = time.Now().Add(-time.Duration(secago) * time.Second)
	}
	for _, it := range s.profiles.Items() {
		if it.Tool != "" || (enrollment && !it.Enrollment) || (!enrollment && !it.Connection) {
			continue
		}
		if it.ClientUID != "" && it.ClientUID != caller.device {
			continue
		}
		if it.Group != "" && !containsFold(caller.groups, it.Group) {
			continue
		}
		if !cut.IsZero() && it.Updated.Before(cut) {
			continue
		}
		switch it.Kind {
		case "file":
			if entry, ok := storedEntry(safeFileName(it.Name), s.res.blobs, it.Hash); ok {
				b.files = append(b.files, entry)
			}
		default:
			b.prefs = append(b.prefs, prefEntry{Key: it.Key, Class: javaClass(it.Class), Value: it.Value})
		}
	}
	b.files = append(b.files, s.namedProfileFiles(enrollment, "", caller.groups, cut)...)
	for _, pl := range s.profiles.Plugins() {
		if (enrollment && !pl.Enrollment) || (!enrollment && !pl.Connection) {
			continue
		}
		if !cut.IsZero() && pl.Updated.Before(cut) {
			continue
		}
		if entry, ok := storedEntry(safeFileName(pl.File), s.res.blobs, pl.Hash); ok {
			b.files = append(b.files, entry)
		}
	}
	for _, res := range s.res.All() {
		isWanted := (enrollment && res.Enrollment) || (!enrollment && res.Connection)
		if isWanted && s.resourceVisible(caller.id, res) {
			if !cut.IsZero() && res.Submitted.Before(cut) {
				continue
			}
			if entry, ok := storedEntry(safeFileName(res.Name), s.res.blobs, res.Hash); ok {
				b.files = append(b.files, entry)
			}
		}
	}
	return b
}

func containsFold(list []string, v string) bool {
	for _, x := range list {
		if strings.EqualFold(x, v) {
			return true
		}
	}
	return false
}

func (s *Server) productInf(atakVersion string) ([]byte, []Plugin) {
	var buf bytes.Buffer
	cw := csv.NewWriter(&buf)
	var used []Plugin
	for _, pl := range s.profiles.Plugins() {
		if atakVersion != "" && pl.ATAKVersion != "" && pl.ATAKVersion != atakVersion {
			continue
		}
		icon := pl.Icon
		cw.Write([]string{
			firstNonEmpty(pl.Platform, "Android"), firstNonEmpty(pl.Type, "plugin"), pl.Package, pl.Name, pl.Version,
			firstNonEmpty(pl.Revision, "1"), pl.File, icon, pl.Description, pl.Hash, pl.OSRequired, pl.TAKPrereq,
			strconv.FormatInt(pl.Size, 10),
		})
		used = append(used, pl)
	}
	cw.Flush()
	return buf.Bytes(), used
}

func (s *Server) packagesProductInfz(w http.ResponseWriter, r *http.Request) {
	inf, used := s.productInf(r.PathValue("atak"))
	entries := []zipEntry{{Name: "product.inf", Data: inf}}
	for _, pl := range used {
		if entry, ok := storedEntry(safeFileName(pl.Icon), s.res.blobs, pl.IconHash); ok && pl.Icon != "" {
			entries = append(entries, entry)
		}
	}
	if r.Method != http.MethodHead {
		s.answerZip(w, r, "product.infz", entries)
		return
	}
	var size byteCounter
	if err := writeZip(&size, entries); err != nil {
		writeText(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Length", strconv.FormatInt(int64(size), 10))
}

// byteCounter counts what is written to it.
type byteCounter int64

func (c *byteCounter) Write(p []byte) (int, error) {
	*c += byteCounter(len(p))
	return len(p), nil
}

func (s *Server) packagesProductInf(w http.ResponseWriter, r *http.Request) {
	inf, _ := s.productInf(r.PathValue("atak"))
	w.Header().Set("Content-Type", "text/plain")
	w.Write(inf)
}

func (s *Server) packagesRepositories(w http.ResponseWriter, r *http.Request) {
	seen := map[string]bool{}
	var out []string
	for _, pl := range s.profiles.Plugins() {
		if pl.ATAKVersion != "" && !seen[pl.ATAKVersion] {
			seen[pl.ATAKVersion] = true
			out = append(out, pl.ATAKVersion)
		}
	}
	if len(out) == 0 {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	writeText(w, http.StatusOK, strings.Join(out, "\n")+"\n")
}

func (s *Server) packagesFile(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("file")
	for _, pl := range s.profiles.Plugins() {
		if pl.File == name || pl.Icon == name {
			hash := pl.Hash
			ct := "application/vnd.android.package-archive"
			if pl.Icon == name {
				hash, ct = pl.IconHash, "image/png"
			}
			f, err := s.res.blobs.Open(hash)
			if err != nil {
				break
			}
			defer f.Close()
			st, _ := f.Stat()
			w.Header().Set("Content-Type", ct)
			http.ServeContent(w, r, name, st.ModTime(), f)
			return
		}
	}
	http.NotFound(w, r)
}

func (s *Server) packagesList(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.profiles.Plugins())
}
