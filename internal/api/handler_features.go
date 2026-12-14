package api

import (
	"net/http"

	"whatsapp-bridge-v2/internal/db"
)

// handleFeatures lists the feature flags, or turns one on or off.
// GET  /api/v2/features                 -> {"meetings": false, ...}
// POST /api/v2/features  {"name": "meetings", "on": true}
func (s *Server) handleFeatures(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		jsonOK(w, s.store.Features())
	case http.MethodPost:
		var req struct {
			Name string `json:"name"`
			On   bool   `json:"on"`
		}
		if err := decodeJSON(r, &req); err != nil || !db.KnownFeature(req.Name) {
			jsonError(w, 400, "unknown feature")
			return
		}
		if err := s.store.SetFeature(req.Name, req.On); err != nil {
			jsonError(w, 500, err.Error())
			return
		}
		jsonOK(w, s.store.Features())
	default:
		methodNotAllowed(w)
	}
}

// requireFeature wraps a handler: when the feature is off, it answers 404
// and the handler does not run.
func (s *Server) requireFeature(name string, h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.store.FeatureOn(name) {
			jsonError(w, 404, "the "+name+" feature is off")
			return
		}
		h(w, r)
	}
}
