package api

import (
	"context"
	"fmt"
	"net/http"

	"whatsapp-bridge-v2/internal/db"
	"whatsapp-bridge-v2/internal/wa"
)

// handleSettingsMedia gets or updates the media auto-download policy.
// GET  /api/v2/settings/media -> current policy
// PUT  /api/v2/settings/media -> update + persist (applies to new messages)
func (s *Server) handleSettingsMedia(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		jsonOK(w, s.client.MediaPolicy())
	case http.MethodPut:
		var p wa.MediaPolicy
		if err := decodeJSON(r, &p); err != nil {
			jsonError(w, 400, "invalid JSON")
			return
		}
		if err := s.client.SetMediaPolicy(p); err != nil {
			jsonError(w, 500, fmt.Sprintf("save policy: %v", err))
			return
		}
		jsonOK(w, s.client.MediaPolicy())
	default:
		methodNotAllowed(w)
	}
}

// handleSettingsHistory gets or sets the history sync period.
// GET /api/v2/settings/history -> {period, options}
// PUT /api/v2/settings/history -> set period; takes effect on next link.
//
// If currently logged out, we restart the QR flow so the new period is sent
// with the next pairing.
func (s *Server) handleSettingsHistory(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		jsonOK(w, map[string]interface{}{
			"period":  s.client.HistoryPeriod(),
			"options": []string{wa.History3Months, wa.History1Year, wa.HistoryEverything},
			"note":    "Takes effect at the next link (unlink + scan again).",
		})
	case http.MethodPut:
		var req struct {
			Period string `json:"period"`
		}
		if err := decodeJSON(r, &req); err != nil {
			jsonError(w, 400, "invalid JSON")
			return
		}
		if !wa.ValidHistoryPeriod(req.Period) {
			jsonError(w, 400, "invalid period (use 3months, 1year, or everything)")
			return
		}
		if err := s.client.SetHistoryPeriod(req.Period); err != nil {
			jsonError(w, 500, fmt.Sprintf("save period: %v", err))
			return
		}
		// Not yet linked? Restart the QR flow so the new period applies now.
		applied := false
		if s.client.Auth.Snapshot().State != wa.StateConnected {
			if err := s.client.Auth.StartLogin(context.Background()); err == nil {
				applied = true
			}
		}
		jsonOK(w, map[string]interface{}{
			"period":      s.client.HistoryPeriod(),
			"applied_now": applied,
			"note":        "If already linked, unlink and scan again for this to take effect.",
		})
	default:
		methodNotAllowed(w)
	}
}

// handleSettingsHiddenStorage gets or sets the "don't save hidden chats"
// switch. Turning it on deletes everything already saved for hidden chats
// (database rows and media files). Changing it needs the hidden-chats unlock,
// because it deletes data and shows how many chats are hidden.
// GET /api/v2/settings/hidden-storage -> {no_save, hidden_count}
// PUT /api/v2/settings/hidden-storage {no_save} -> {no_save, hidden_count, purged?}
func (s *Server) handleSettingsHiddenStorage(w http.ResponseWriter, r *http.Request) {
	state := func() map[string]any {
		return map[string]any{
			"no_save":      s.client.HiddenNoSave(),
			"hidden_count": len(s.store.HiddenChatJIDsList()),
		}
	}
	switch r.Method {
	case http.MethodGet:
		jsonOK(w, state())
	case http.MethodPut:
		if !s.isUnlocked(r) {
			jsonError(w, 401, "unlock required to change hidden chat storage")
			return
		}
		var body struct {
			NoSave bool `json:"no_save"`
		}
		if err := decodeJSON(r, &body); err != nil {
			jsonError(w, 400, "invalid JSON")
			return
		}
		// Switch on first, so nothing new is saved while the purge runs.
		if err := s.client.SetHiddenNoSave(body.NoSave); err != nil {
			jsonError(w, 500, fmt.Sprintf("save setting: %v", err))
			return
		}
		out := state()
		if body.NoSave {
			res, err := s.purgeHiddenChats(s.store.HiddenChatJIDsList()...)
			if err != nil {
				jsonError(w, 500, fmt.Sprintf("purge hidden chats: %v", err))
				return
			}
			out["purged"] = res
		}
		jsonOK(w, out)
	default:
		methodNotAllowed(w)
	}
}

// purgeHiddenChats deletes the saved content of these chats under every JID
// form (phone and LID) they may be stored under.
func (s *Server) purgeHiddenChats(jids ...string) (db.PurgeResult, error) {
	seen := map[string]bool{}
	var all []string
	for _, j := range jids {
		for _, f := range s.client.ChatJIDForms(j) {
			if !seen[f] {
				seen[f] = true
				all = append(all, f)
			}
		}
	}
	return s.store.PurgeChatsContent(all)
}
