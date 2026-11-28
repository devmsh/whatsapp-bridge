package api

import (
	"database/sql"
	"errors"
	"net/http"
)

// handleCircleArchive archives or restores a circle. Nothing is deleted.
// Archiving moves the circle's sub-circles up to its parents (or to the top
// level), so no other circle is hidden. See db.ArchiveCircle.
//
// POST /api/v2/circles/{id}/archive   -> {"archived_at": 1764..., "moved_up": [ids]}
// POST /api/v2/circles/{id}/unarchive -> {"archived_at": 0}
func (s *Server) handleCircleArchive(w http.ResponseWriter, r *http.Request, id int64, archive bool) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w)
		return
	}
	if !archive {
		if err := s.store.UnarchiveCircle(id); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				jsonError(w, 404, "circle not found")
				return
			}
			jsonError(w, 500, err.Error())
			return
		}
		jsonOK(w, map[string]any{"archived_at": 0})
		return
	}
	res, err := s.store.ArchiveCircle(id)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			jsonError(w, 404, "circle not found")
			return
		}
		jsonError(w, 500, err.Error())
		return
	}
	jsonOK(w, res)
}
