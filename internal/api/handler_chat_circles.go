package api

import (
	"net/http"
)

// handleChatCirclesInfo returns the circles of one chat and whether a DM is
// shared (its person sits in several circles, so the DM belongs to none).
// GET /api/v2/chats/{jid}/circles-info
//
//	-> {"jid": "...", "kind": "group|dm", "shared": false, "circle_ids": [3]}
func (s *Server) handleChatCirclesInfo(w http.ResponseWriter, r *http.Request, jid string) {
	if r.Method != http.MethodGet {
		methodNotAllowed(w)
		return
	}
	if !s.guardChatAccess(w, r, jid) {
		return
	}
	m, err := s.store.LoadCircleModel()
	if err != nil {
		jsonError(w, 500, err.Error())
		return
	}
	info, err := s.store.ChatCirclesFor(m, jid)
	if err != nil {
		jsonError(w, 500, err.Error())
		return
	}
	jsonOK(w, info)
}

// handleCircleChatMap returns the circles of every chat that has any, for
// the dots and the circle filter in the chat list. Hidden chats are left out.
// GET /api/v2/circles/chat-map -> {"chats": {"jid": {...}}}
func (s *Server) handleCircleChatMap(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		methodNotAllowed(w)
		return
	}
	m, err := s.store.LoadCircleModel()
	if err != nil {
		jsonError(w, 500, err.Error())
		return
	}
	cm, err := s.store.ChatCircleMap(m)
	if err != nil {
		jsonError(w, 500, err.Error())
		return
	}
	jsonOK(w, map[string]interface{}{"chats": cm})
}
