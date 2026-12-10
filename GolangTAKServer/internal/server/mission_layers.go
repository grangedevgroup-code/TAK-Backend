package server

import (
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/cot"
)

type MissionLayerRec struct {
	UID        string    `json:"uid"`
	Name       string    `json:"name"`
	Type       string    `json:"type"`
	Parent     string    `json:"parent,omitempty"`
	CreatorUID string    `json:"creatorUid,omitempty"`
	Created    time.Time `json:"created"`
}

var missionLayerTypes = []string{"GROUP", "UID", "CONTENTS", "MAPLAYER", "ITEM"}

func layerJSON(l MissionLayerRec, all []MissionLayerRec) map[string]any {
	out := map[string]any{"uid": l.UID, "name": l.Name, "type": l.Type}
	if l.Parent != "" {
		out["parentUid"] = l.Parent
	}
	var kids []map[string]any
	for _, c := range all {
		if c.Parent == l.UID {
			kids = append(kids, layerJSON(c, all))
		}
	}
	if len(kids) > 0 {
		out["mission_layers"] = kids
	}
	return out
}

func moveLayer(list []MissionLayerRec, l MissionLayerRec, after string) []MissionLayerRec {
	list = slices.DeleteFunc(list, func(x MissionLayerRec) bool { return x.UID == l.UID })
	pos := -1
	if after != "" {
		pos = slices.IndexFunc(list, func(x MissionLayerRec) bool { return x.UID == after })
	}
	if pos < 0 {
		first := slices.IndexFunc(list, func(x MissionLayerRec) bool { return x.Parent == l.Parent })
		if first < 0 {
			return append(list, l)
		}
		return slices.Insert(list, first, l)
	}
	return slices.Insert(list, pos+1, l)
}

func descendants(list []MissionLayerRec, uid string) map[string]bool {
	out := map[string]bool{uid: true}
	for changed := true; changed; {
		changed = false
		for _, l := range list {
			if !out[l.UID] && out[l.Parent] {
				out[l.UID] = true
				changed = true
			}
		}
	}
	return out
}

func (s *Server) missionLayers(w http.ResponseWriter, r *http.Request, seg []string) {
	m, ok := s.loadMission(w, r)
	if !ok {
		return
	}
	query := r.URL.Query()
	write := r.Method != http.MethodGet
	if write && !s.requirePermission(w, r, m, "MISSION_WRITE") {
		return
	}
	creator := s.callerUID(r)
	if !write {
		if len(seg) >= 1 {
			for _, l := range m.Layers {
				if l.UID == seg[0] {
					writeJSON(w, http.StatusOK, s.envelope("MissionLayer", layerJSON(l, m.Layers)))
					return
				}
			}
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "layer not found"})
			return
		}
		out := []map[string]any{}
		for _, l := range m.Layers {
			if l.Parent == "" {
				out = append(out, layerJSON(l, m.Layers))
			}
		}
		writeJSON(w, http.StatusOK, s.envelope("MissionLayer", out))
		return
	}
	var created MissionLayerRec
	m, err := s.missions.Update(m.Name, func(x *Mission) error {
		find := func(uid string) (MissionLayerRec, bool) {
			i := slices.IndexFunc(x.Layers, func(l MissionLayerRec) bool { return l.UID == uid })
			if i < 0 {
				return MissionLayerRec{}, false
			}
			return x.Layers[i], true
		}
		switch {
		case r.Method == http.MethodPut && len(seg) == 0:
			typ := strings.ToUpper(query.Get("type"))
			name := strings.TrimSpace(query.Get("name"))
			if name == "" || !slices.Contains(missionLayerTypes, typ) {
				return errors.New("name and a type of GROUP, UID, CONTENTS, MAPLAYER or ITEM are required")
			}
			uid := firstNonEmpty(query.Get("uid"), cot.NewUID())
			if _, dup := find(uid); dup {
				return errors.New("a layer with that uid already exists")
			}
			parent := query.Get("parentUid")
			if parent != "" {
				if _, ok := find(parent); !ok {
					return errors.New("parent layer not found")
				}
			}
			created = MissionLayerRec{
				UID:        uid,
				Name:       name,
				Type:       typ,
				Parent:     parent,
				CreatorUID: creator,
				Created:    time.Now().UTC(),
			}
			x.Layers = moveLayer(x.Layers, created, query.Get("afterUid"))
		case r.Method == http.MethodPut && len(seg) == 1 && seg[0] == "parent":
			parent := query.Get("parentUid")
			if parent != "" {
				if _, ok := find(parent); !ok {
					return errors.New("parent layer not found")
				}
			}
			after := query.Get("afterUid")
			for _, uid := range query["layerUid"] {
				l, ok := find(uid)
				if !ok {
					return fmt.Errorf("layer %s not found", uid)
				}
				if descendants(x.Layers, uid)[parent] {
					return errors.New("a layer cannot be moved under itself")
				}
				l.Parent = parent
				x.Layers = moveLayer(x.Layers, l, after)
				after = uid
			}
		case r.Method == http.MethodPut && len(seg) == 2 && seg[1] == "name":
			l, ok := find(seg[0])
			name := strings.TrimSpace(query.Get("name"))
			if !ok || name == "" {
				return errors.New("layer not found or empty name")
			}
			l.Name = name
			i := slices.IndexFunc(x.Layers, func(e MissionLayerRec) bool { return e.UID == l.UID })
			x.Layers[i] = l
		case r.Method == http.MethodPut && len(seg) == 2 && seg[1] == "position":
			l, ok := find(seg[0])
			if !ok {
				return errors.New("layer not found")
			}
			x.Layers = moveLayer(x.Layers, l, query.Get("afterUid"))
		case r.Method == http.MethodDelete && len(seg) == 0:
			remove := map[string]bool{}
			for _, uid := range query["uid"] {
				for k := range descendants(x.Layers, uid) {
					remove[k] = true
				}
			}
			x.Layers = slices.DeleteFunc(x.Layers, func(l MissionLayerRec) bool { return remove[l.UID] })
		default:
			return errUnsupported
		}
		x.addChange(MissionChange{Type: "CHANGE", CreatorUID: creator})
		return nil
	})
	if errors.Is(err, errUnsupported) {
		s.martiUnknown(w, r)
		return
	}
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	s.sendToSubscribers(m, s.missionEvent(m, "t-x-m-c", "CHANGE", creator), "")
	if created.UID != "" {
		writeJSON(w, http.StatusOK, s.envelope("MissionLayer", layerJSON(created, m.Layers)))
		return
	}
	w.WriteHeader(http.StatusOK)
}

var errUnsupported = errors.New("unsupported")
