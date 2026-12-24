package server

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/xmltree"
)

func (s *Server) ftsExCheckTable(w http.ResponseWriter, r *http.Request) {
	id := identityOf(r)
	switch r.Method {
	case http.MethodPost:
		s.excheckTemplatePost(w, r)
		return
	case http.MethodDelete:
		b, err := readFTS(r)
		if err != nil {
			writeText(w, http.StatusBadRequest, err.Error())
			return
		}
		ex, _ := b["ExCheck"].(map[string]any)
		eb := ftsBody(ex)
		for _, t := range ftsList(eb, "Templates") {
			uid := t.str("uid")
			res, ok := s.res.Get(uid)
			if !ok || !s.canEdit(id, res) {
				continue
			}
			_, err := s.missionDropContent(exTemplates, uid, "")
			if err != nil && !errors.Is(err, errMissionNotFound) && s.saveFailed(w, "checklist templates", err) {
				return
			}
			err = s.res.Delete(uid)
			if s.saveFailed(w, "checklist file", err) {
				return
			}
		}
		for _, c := range ftsList(eb, "Checklists") {
			m, ok := s.missions.Get(c.str("uid"))
			if !ok || m.Tool != exTool || !s.missionVisible(id, m) {
				continue
			}
			err := s.missions.db.Delete(m.Name)
			if s.saveFailed(w, "checklist", err) {
				return
			}
			s.notifyMissionAll(m, "t-x-m-d", "DELETE", "")
		}
		writeText(w, http.StatusOK, "deleted")
		return
	}
	templates := []map[string]any{}
	if tm, ok := s.missions.Get(exTemplates); ok {
		for _, c := range tm.Contents {
			n, res, ok := s.loadXMLResource(c.UID)
			if !ok || !s.resourceVisible(id, res) {
				continue
			}
			d := n.Child("checklistDetails")
			if d == nil {
				d = &xmltree.Node{}
			}
			templates = append(
				templates,
				map[string]any{
					"uid":         c.UID,
					"name":        childText(d, "name"),
					"description": childText(d, "description"),
					"callsign":    childText(d, "creatorCallsign"),
					"creatorUid":  c.CreatorUID,
					"timestamp":   c.Added,
				},
			)
		}
	}
	checklists := []map[string]any{}
	for _, m := range s.missions.All() {
		if m.Tool != exTool || m.Name == exTemplates || !s.missionVisible(id, m) {
			continue
		}
		checklists = append(
			checklists,
			map[string]any{
				"uid":       m.Name,
				"name":      firstNonEmpty(m.Description, m.Name),
				"template":  m.Parent,
				"callsign":  m.CreatorUID,
				"timestamp": m.Created,
			},
		)
	}
	writeJSON(
		w,
		http.StatusOK,
		map[string]any{"ExCheck": map[string]any{"Templates": templates, "Checklists": checklists}},
	)
}

func peerHostPort(u string) (string, int) {
	p, err := url.Parse(u)
	if err != nil {
		return u, 0
	}
	n, _ := strconv.Atoi(p.Port())
	return p.Hostname(), n
}

func (s *Server) ftsFederationTable(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		cfg := s.Config()
		status := map[string]PeerStatus{}
		for _, st := range s.peerStatus() {
			status[st.Name] = st
		}
		active := []map[string]any{}
		feds := []map[string]any{}
		for _, p := range cfg.Peers {
			host, port := peerHostPort(p.URL)
			st := status[p.Name]
			state := "Disabled"
			if p.Enabled {
				state = "Enabled"
			}
			feds = append(
				feds,
				map[string]any{
					"name":              p.Name,
					"id":                p.Name,
					"address":           host,
					"port":              port,
					"url":               p.URL,
					"fallBack":          false,
					"status":            state,
					"reconnectInterval": 30,
					"maxRetries":        0,
					"lastError":         st.Error,
				},
			)
			if st.State == "connected" {
				active = append(
					active,
					map[string]any{
						"id":             p.Name,
						"address":        host,
						"port":           port,
						"initiator":      "Self",
						"readCount":      st.Rx,
						"processedCount": st.Tx,
					},
				)
			}
		}
		if fs, ok := s.federationStatus()["federates"].([]FederateStatus); ok {
			for _, f := range fs {
				active = append(
					active,
					map[string]any{
						"id":             f.Name,
						"address":        f.Remote,
						"port":           0,
						"initiator":      "Remote",
						"readCount":      f.Rx,
						"processedCount": f.Tx,
					},
				)
			}
		}
		writeJSON(w, http.StatusOK, map[string]any{"activeFederations": active, "federations": feds})
		return
	}
	b, err := readFTS(r)
	if err != nil {
		writeText(w, http.StatusBadRequest, err.Error())
		return
	}
	_, err = s.UpdateConfig(func(c *Config) error {
		switch r.Method {
		case http.MethodPost:
			for _, f := range ftsList(b, "outgoingFederations") {
				name := f.any("name", "id")
				addr := f.str("address")
				port, _ := f.num("port")
				if name == "" || addr == "" {
					return errors.New("name and address are required")
				}
				if port <= 0 {
					port = 9000
				}
				if slices.ContainsFunc(c.Peers, func(p PeerConfig) bool { return p.Name == name }) {
					return fmt.Errorf("a link named %s already exists", name)
				}
				scheme := "fed"
				if f.str("protocol") == "v2" || int(port) == defaultFedV2Port {
					scheme = "fed2"
				}
				c.Peers = append(
					c.Peers,
					PeerConfig{
						Name:      name,
						URL:       scheme + "://" + net.JoinHostPort(addr, strconv.Itoa(int(port))),
						Enabled:   !strings.EqualFold(f.str("status"), "disabled"),
						Direction: "both",
					},
				)
			}
		case http.MethodPut:
			for _, f := range ftsList(b, "federations") {
				id := f.any("id", "name")
				i := slices.IndexFunc(c.Peers, func(p PeerConfig) bool { return p.Name == id })
				if i < 0 {
					return fmt.Errorf("no federation %s", id)
				}
				if st := f.str("status"); st != "" {
					c.Peers[i].Enabled = !strings.EqualFold(st, "disabled")
				}
				if n := f.str("name"); n != "" && n != id {
					c.Peers[i].Name = n
				}
			}
		case http.MethodDelete:
			for _, f := range ftsList(b, "federations") {
				id := f.any("id", "name")
				c.Peers = slices.DeleteFunc(c.Peers, func(p PeerConfig) bool { return p.Name == id })
			}
		}
		return validateConfig(c)
	})
	if err != nil {
		writeText(w, http.StatusBadRequest, err.Error())
		return
	}
	s.reloadPeers()
	writeText(w, http.StatusOK, "federations updated")
}
