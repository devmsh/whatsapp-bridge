package api

import (
	"net/http"

	"whatsapp-bridge-v2/internal/db"
)

// handleCircleHome returns everything the circle home page shows: the
// circle, its breadcrumb, sub-circle cards with counts, the counts, the
// ranked "needs you" list, open tasks, meetings, chats and people.
//
// subs=1 (the default) rolls sub-circles up; subs=0 is the circle alone.
// Hidden chats never show while locked. Tasks follow the Tasks page rule.
// GET /api/v2/circles/{id}/home?subs=1
func (s *Server) handleCircleHome(w http.ResponseWriter, r *http.Request, id int64) {
	if r.Method != http.MethodGet {
		methodNotAllowed(w)
		return
	}
	priv := s.taskPrivacy(r)
	opt := db.HomeOptions{
		Subs:     r.URL.Query().Get("subs") != "0",
		KeepTask: priv.keep,
		HideChat: func(jid string) bool { return !priv.unlocked && priv.forms[jid] },
	}
	if s.client != nil {
		opt.SelfPats = s.client.SelfMentionPatterns()
	}
	h, err := s.store.CircleHome(id, opt)
	if err != nil {
		jsonError(w, 500, err.Error())
		return
	}
	if h == nil {
		jsonError(w, 404, "circle not found")
		return
	}
	jsonOK(w, h)
}
