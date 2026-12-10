package server

import (
	"net/http"
)

func (s *Server) filesConfig(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"uploadSizeLimit": s.Config().Limits.MaxUploadMB})
}

func (s *Server) filesCount(w http.ResponseWriter, r *http.Request) {
	id := identityOf(r)
	n := 0
	for _, res := range s.res.All() {
		if s.resourceVisible(id, res) {
			n++
		}
	}
	writeJSON(w, http.StatusOK, s.envelope("java.lang.Integer", n))
}
