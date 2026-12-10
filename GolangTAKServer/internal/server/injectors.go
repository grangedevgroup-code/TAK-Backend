package server

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"path/filepath"
	"sort"

	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/store"
	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/xmltree"
)

type Injector struct {
	ID       string `json:"id"`
	UID      string `json:"uid"`
	ToInject string `json:"toInject"`
}

type Injectors struct {
	db *store.Collection[Injector]
}

func OpenInjectors(dataDir string) (*Injectors, error) {
	db, err := store.Open[Injector](filepath.Join(dataDir, "db", "injectors.jsonl"), true)
	if err != nil {
		return nil, err
	}
	return &Injectors{db: db}, nil
}

func (in *Injectors) Close() { in.db.Close() }

func injectorID(uid, x string) string {
	sum := sha256.Sum256([]byte(uid + "\x00" + x))
	return hex.EncodeToString(sum[:shortHashChars])
}

func (s *Server) injectorsFor(uid string) []Injector {
	var out []Injector
	for _, in := range s.injectors.db.All() {
		if uid == "" || in.UID == uid {
			out = append(out, in)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].UID+out[i].ToInject < out[j].UID+out[j].ToInject })
	return out
}

func parseFragment(x string) ([]*xmltree.Node, error) {
	n, err := xmltree.Parse([]byte("<x>" + x + "</x>"))
	if err != nil {
		return nil, err
	}
	return n.Children, nil
}

func (s *Server) applyInjectors(m *Message) {
	if s.injectors == nil || m.Event == nil || m.Event.UID == "" {
		return
	}
	list := s.injectorsFor(m.Event.UID)
	if len(list) == 0 || m.Event.Detail == nil {
		return
	}
	for _, in := range list {
		nodes, err := parseFragment(in.ToInject)
		if err != nil {
			continue
		}
		for _, n := range nodes {
			m.Event.Detail.RemoveAll(n.Name)
			m.Event.Detail.Add(n.Clone())
		}
	}
}

func (s *Server) martiInjectors(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		out := []map[string]string{}
		for _, in := range s.injectorsFor(r.PathValue("uid")) {
			out = append(out, map[string]string{"uid": in.UID, "toInject": in.ToInject})
		}
		writeJSON(w, http.StatusOK, s.envelope("com.bbn.marti.remote.injector.InjectorConfig", out))
	case http.MethodPost, http.MethodPut:
		if !s.requireAdmin(w, r) {
			return
		}
		var in Injector
		if err := readJSON(r, &in); err != nil || in.UID == "" || in.ToInject == "" ||
			len(in.ToInject) > maxValueBytes {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "expected uid and toInject up to 8 KB"})
			return
		}
		if _, err := parseFragment(in.ToInject); err != nil {
			writeJSON(
				w,
				http.StatusBadRequest,
				map[string]string{"error": "toInject must be well-formed XML: " + err.Error()},
			)
			return
		}
		in.ID = injectorID(in.UID, in.ToInject)
		err := s.injectors.db.Put(in.ID, in)
		if s.saveFailed(w, "injector", err) {
			return
		}
		writeJSON(
			w,
			http.StatusOK,
			s.envelope(
				"com.bbn.marti.remote.injector.InjectorConfig",
				[]map[string]string{{"uid": in.UID, "toInject": in.ToInject}},
			),
		)
	case http.MethodDelete:
		if !s.requireAdmin(w, r) {
			return
		}
		q := r.URL.Query()
		uid, x := firstNonEmpty(q.Get("uid"), r.PathValue("uid")), q.Get("toInject")
		removed := 0
		for _, in := range s.injectorsFor(uid) {
			if x == "" || in.ToInject == x {
				err := s.injectors.db.Delete(in.ID)
				if s.saveFailed(w, "injector", err) {
					return
				}
				removed++
			}
		}
		if removed == 0 {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "no injector matched"})
			return
		}
		w.WriteHeader(http.StatusOK)
	default:
		s.martiUnknown(w, r)
	}
}
