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
	h, err := s.store.CircleHome(id, s.homeOptions(r))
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

// homeOptions are the view rules of one request: the sub-circle roll-up,
// the Tasks page privacy rule, and hidden chats while locked.
func (s *Server) homeOptions(r *http.Request) db.HomeOptions {
	priv := s.taskPrivacy(r)
	opt := db.HomeOptions{
		Subs:     r.URL.Query().Get("subs") != "0",
		KeepTask: priv.keep,
		HideChat: func(jid string) bool { return !priv.unlocked && priv.forms[jid] },
	}
	if s.client != nil {
		opt.SelfPats = s.client.SelfMentionPatterns()
	}
	return opt
}

// handleCircleCounts returns the circle tree numbers of every circle in one
// call: needs you, open tasks and the next meeting. The rules are the circle
// home's, so a row matches its page (subs=1 by default).
// GET /api/v2/circles/counts -> [{"id", "needs_you", "open_tasks", "next_meeting"}]
func (s *Server) handleCircleCounts(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		methodNotAllowed(w)
		return
	}
	out, err := s.store.CircleCounts(s.homeOptions(r))
	if err != nil {
		jsonError(w, 500, err.Error())
		return
	}
	jsonOK(w, out)
}
