package server

import (
	"net/http"
	"strings"
)

func (s *Server) dbAdmin(w http.ResponseWriter, r *http.Request) {
	r.ParseForm()
	switch strings.ToLower(firstNonEmpty(r.Form.Get("action"), r.Form.Get("op"), r.Form.Get("operation"))) {
	case "vacuum", "reindex":
		s.runJob("cleanup")
		writeText(w, http.StatusOK, "Success")
	default:
		writeText(w, http.StatusBadRequest, "Unknown action; use action=vacuum or action=reindex")
	}
}

func (s *Server) legacyServletRoutes(m, a func(string, http.HandlerFunc)) {
	m("DELETE /Marti/vcm", s.vcmDelete)
	m("POST /Marti/vcu", s.vcuPost)
	m("POST /Marti/vcs", s.vcsPost)
	m("GET /Marti/LatestKML", s.latestKML)
	m("POST /Marti/LatestKML", s.latestKML)
	m("GET /Marti/KmlMasterSA", s.kmlMasterSA)
	m("POST /Marti/KmlMasterSA", s.kmlMasterSA)
	a("GET /Marti/CotQueryServlet", s.cotQueryServlet)
	a("POST /Marti/CotQueryServlet", s.cotQueryServlet)
	a("GET /Marti/api/cot/search", s.cotSearchList)
	a("GET /Marti/api", s.cotSearchList)
	a("GET /Marti/api/cot/search/date", s.cotSearchDate)
	a("GET /Marti/api/cot/search/{id}", s.cotSearchGet)
	a("POST /Marti/DBAdmin", s.dbAdmin)
}
