package api

import (
	"encoding/json"
	"net/http"
)

// recentCirclesKey is the sync_state key for the circles the user opened
// last. It lives on the server, so the mac app and the web app show the
// same "Recent" list.
const recentCirclesKey = "recent_circles"

// maxRecentCircles is how many recent circles we keep.
const maxRecentCircles = 5

func (s *Server) loadRecentCircles() []int64 {
	ids := []int64{}
	if v, _, _ := s.store.GetSyncState(recentCirclesKey); v != "" {
		_ = json.Unmarshal([]byte(v), &ids)
	}
	if ids == nil {
		ids = []int64{}
	}
	return ids
}

// pushRecent puts id first, drops an older copy of it, and keeps at most max.
func pushRecent(ids []int64, id int64, max int) []int64 {
	out := []int64{id}
	for _, x := range ids {
		if x != id && len(out) < max {
			out = append(out, x)
		}
	}
	return out
}

// handleCircleRecent reads or writes the recent circles list.
// GET  /api/v2/circles/recent           -> {"ids": [3, 9, 1]} (deleted circles left out)
// POST /api/v2/circles/recent {"id": 3}  -> puts 3 first, keeps 5
func (s *Server) handleCircleRecent(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		ids := s.loadRecentCircles()
		live := []int64{}
		for _, id := range ids {
			if c, err := s.store.GetCircle(id); err == nil && c != nil {
				live = append(live, id)
			}
		}
		jsonOK(w, map[string]any{"ids": live})
	case http.MethodPost:
		var req struct {
			ID int64 `json:"id"`
		}
		if err := decodeJSON(r, &req); err != nil || req.ID <= 0 {
			jsonError(w, 400, "id required")
			return
		}
		if c, err := s.store.GetCircle(req.ID); err != nil || c == nil {
			jsonError(w, 404, "circle not found")
			return
		}
		ids := pushRecent(s.loadRecentCircles(), req.ID, maxRecentCircles)
		b, _ := json.Marshal(ids)
		if err := s.store.PutSyncState(recentCirclesKey, string(b)); err != nil {
			jsonError(w, 500, err.Error())
			return
		}
		jsonOK(w, map[string]any{"ids": ids})
	default:
		methodNotAllowed(w)
	}
}
