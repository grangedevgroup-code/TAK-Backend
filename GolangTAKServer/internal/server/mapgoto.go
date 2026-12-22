package server

import (
	"net/http"

	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/coords"
)

// apiGoTo reads a typed position, as MGRS or latitude and longitude, for the map's go to box.
func (s *Server) apiGoTo(w http.ResponseWriter, r *http.Request) {
	lat, lon, err := coords.Parse(r.URL.Query().Get("q"))
	if err != nil {
		apiError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"lat": lat, "lon": lon, "mgrs": coords.MGRS(lat, lon)})
}
