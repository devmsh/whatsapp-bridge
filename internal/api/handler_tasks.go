package api

import (
	"net/http"
	"strconv"
	"strings"

	"whatsapp-bridge-v2/internal/circlecls"
	"whatsapp-bridge-v2/internal/db"
)

// handleTasks: GET list (filters), POST create.
// GET /api/v2/tasks?status=&assignee=&kind=&chat=&circle=&subs=&review=
//
// With no status, archived tasks are left out. status=archived lists only
// them.
//
// chat keeps tasks made in the chat or with a linked message in it (both DM
// forms). kind is on_me | asked_by_me | team_client.
func (s *Server) handleTasks(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		q := r.URL.Query()
		priv := s.taskPrivacy(r)
		if priv.chatBlocked(q.Get("chat")) {
			jsonOK(w, []db.Task{})
			return
		}
		var tasks []db.Task
		var err error
		switch {
		case q.Get("circle") != "":
			// One rule with the circle home: the task's circle links, and
			// with subs (on unless subs=0) the links to its sub-circles.
			if id, e := strconv.ParseInt(q.Get("circle"), 10, 64); e == nil {
				tasks, err = s.store.TasksInCircle(id, q.Get("subs") != "0")
			}
			// The circle list has no SQL filters: apply kind here.
			if k := q.Get("kind"); k != "" && err == nil {
				kept := tasks[:0]
				for _, t := range tasks {
					if t.Kind == k {
						kept = append(kept, t)
					}
				}
				tasks = kept
			}
		default:
			tasks, err = s.store.ListTasksFiltered(db.TaskFilter{
				Status:   q.Get("status"),
				Assignee: q.Get("assignee"),
				Kind:     q.Get("kind"),
				Chat:     q.Get("chat"),
			})
		}
		if err != nil {
			jsonError(w, 500, err.Error())
			return
		}
		if tasks == nil {
			tasks = []db.Task{}
		}
		// Optional review_status filter (applies on top of any prior filter).
		if rev := q.Get("review"); rev != "" {
			filtered := tasks[:0]
			for _, t := range tasks {
				if t.ReviewStatus == rev {
					filtered = append(filtered, t)
				}
			}
			tasks = filtered
		}
		out := tasks[:0]
		for _, t := range tasks {
			if priv.keep(t.ID, t.OriginChatJID) {
				priv.stripMaybeDone(&t)
				out = append(out, t)
			}
		}
		tasks = out
		jsonOK(w, tasks)
	case http.MethodPost:
		var req struct {
			Title           string `json:"title"`
			Description     string `json:"description"`
			Status          string `json:"status"`
			Priority        string `json:"priority"`
			AssigneeJID     string `json:"assignee_jid"`
			DueAt           int64  `json:"due_at"`
			OriginChatJID   string `json:"origin_chat_jid"`
			OriginMessageID string `json:"origin_message_id"`
			ReviewStatus    string `json:"review_status"` // pending_review for AI-created
			CircleID        int64  `json:"circle_id"`
		}
		if err := decodeJSON(r, &req); err != nil || strings.TrimSpace(req.Title) == "" {
			jsonError(w, 400, "title required")
			return
		}
		// A manual task is made by me. It is on me when it is mine (or
		// nobody's), else I asked somebody.
		me := s.store.LoadMe()
		t, err := s.store.CreateTask(&db.Task{
			CreatorJID:      me.JID,
			Kind:            db.ManualTaskKind(me, req.AssigneeJID),
			Title:           strings.TrimSpace(req.Title),
			Description:     req.Description,
			Status:          req.Status,
			Priority:        req.Priority,
			AssigneeJID:     req.AssigneeJID,
			DueAt:           req.DueAt,
			OriginChatJID:   req.OriginChatJID,
			OriginMessageID: req.OriginMessageID,
			ReviewStatus:    req.ReviewStatus,
		})
		if err != nil {
			jsonError(w, 500, err.Error())
			return
		}
		if req.CircleID != 0 {
			s.store.AddTaskCircle(t.ID, req.CircleID) // a manual pin
		} else if t.OriginChatJID != "" {
			// The sure circle rules only (group chat, fully-in DM); a
			// manual task never waits for a model call.
			circlecls.Tag(r.Context(), s.store, nil, t.ID)
		}
		full, _ := s.store.GetTask(t.ID)
		jsonCreated(w, full)
	default:
		methodNotAllowed(w)
	}
}

// taskPrivacy is the private-mode rule for task lists and counts (see
// handler_chats.go). Every form of a hidden chat counts as hidden.
//   - Locked: a hidden chat shows nothing, and a task made in a hidden chat
//     or with a linked message in one is left out.
//   - Unlocked: only tasks made in a hidden chat show. (Hiding wipes a chat's
//     tasks, so this is usually empty; kept for symmetry.)
type taskPrivacy struct {
	unlocked bool
	forms    map[string]bool // every form of every hidden chat
	touched  map[int64]bool  // tasks that touch a hidden chat
	twins    func(string) []string
}

func (s *Server) taskPrivacy(r *http.Request) taskPrivacy {
	p := taskPrivacy{unlocked: s.isUnlocked(r), forms: s.store.HiddenChatForms(),
		twins: s.store.ChatTwinForms}
	if !p.unlocked {
		p.touched = s.store.TasksTouchingChats(p.forms)
	}
	return p
}

// chatBlocked says a locked request asks for a hidden chat (any form).
func (p taskPrivacy) chatBlocked(chat string) bool {
	if p.unlocked || chat == "" {
		return false
	}
	if p.forms[chat] {
		return true
	}
	for _, f := range p.twins(chat) {
		if p.forms[f] {
			return true
		}
	}
	return false
}

// hiddenChat says a chat must not show in a locked request.
func (p taskPrivacy) hiddenChat(chat string) bool {
	return !p.unlocked && p.forms[chat]
}

// stripMaybeDone drops a "maybe done" whose proof is in a hidden chat.
func (p taskPrivacy) stripMaybeDone(t *db.Task) {
	if t.MaybeDone != nil && p.hiddenChat(t.MaybeDone.ChatJID) {
		t.MaybeDone = nil
	}
}

func (p taskPrivacy) keep(id int64, origin string) bool {
	if p.unlocked {
		return p.forms[origin]
	}
	return !p.touched[id]
}

// handleTaskCounts gives the numbers for the Tasks sidebar.
// GET /api/v2/tasks/counts[?chat=<jid>]
func (s *Server) handleTaskCounts(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		methodNotAllowed(w)
		return
	}
	// Same private-mode rule as the list.
	priv := s.taskPrivacy(r)
	chat := r.URL.Query().Get("chat")
	if priv.chatBlocked(chat) {
		jsonOK(w, db.TaskCounts{})
		return
	}
	c, err := s.store.CountTasks(chat, priv.keep)
	if err != nil {
		jsonError(w, 500, err.Error())
		return
	}
	c.MaybeDone = s.store.CountMaybeDone(chat, priv.keep, priv.hiddenChat)
	jsonOK(w, c)
}

// handleMe tells the web who the account owner is, in both forms, so it does
// not compare with the device JID.
// GET /api/v2/me → {"own_jid","own_lid"}
func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		methodNotAllowed(w)
		return
	}
	me := s.store.LoadMe()
	jsonOK(w, map[string]string{"own_jid": me.JID, "own_lid": me.LID})
}

// handleTaskByID routes /api/v2/tasks/{id} and sub-paths {id}/messages, {id}/circles.
func (s *Server) handleTaskByID(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimPrefix(r.URL.Path, "/api/v2/tasks/")
	parts := strings.SplitN(path, "/", 2)
	id, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil {
		jsonError(w, 400, "invalid task id")
		return
	}
	sub := ""
	if len(parts) > 1 {
		sub = parts[1]
	}
	switch sub {
	case "messages":
		s.handleTaskMessages(w, r, id)
	case "circles":
		s.handleTaskCircles(w, r, id)
	case "review":
		s.handleTaskReview(w, r, id)
	case "maybe-done":
		s.handleTaskMaybeDone(w, r, id)
	case "bring-back":
		s.handleTaskBringBack(w, r, id)
	default:
		s.handleTaskEntity(w, r, id)
	}
}

// handleTaskReview moves a task to accepted/rejected/pending_review.
// POST /api/v2/tasks/{id}/review  {"review_status"}
func (s *Server) handleTaskReview(w http.ResponseWriter, r *http.Request, id int64) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w)
		return
	}
	var req struct {
		ReviewStatus string `json:"review_status"`
	}
	if err := decodeJSON(r, &req); err != nil || req.ReviewStatus == "" {
		jsonError(w, 400, "review_status required")
		return
	}
	if err := s.store.SetTaskReview(id, req.ReviewStatus); err != nil {
		jsonError(w, 400, err.Error())
		return
	}
	t, _ := s.store.GetTask(id)
	jsonOK(w, t)
}

// handleTaskMaybeDone settles a "maybe done" with one click. confirm closes
// the task with the proof linked as its completion; dismiss removes the mark,
// and the same message never suggests it again.
// POST /api/v2/tasks/{id}/maybe-done  {"action":"confirm"|"dismiss"}
func (s *Server) handleTaskMaybeDone(w http.ResponseWriter, r *http.Request, id int64) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w)
		return
	}
	var req struct {
		Action string `json:"action"`
	}
	if err := decodeJSON(r, &req); err != nil {
		jsonError(w, 400, "invalid JSON")
		return
	}
	t, err := s.store.GetTask(id)
	if err != nil || t == nil {
		jsonError(w, 404, "task not found")
		return
	}
	priv := s.taskPrivacy(r)
	if !priv.keep(t.ID, t.OriginChatJID) {
		jsonError(w, 404, "task not found")
		return
	}
	switch req.Action {
	case "confirm":
		err = s.store.ConfirmMaybeDone(id)
	case "dismiss":
		err = s.store.DismissMaybeDone(id)
	default:
		jsonError(w, 400, "action must be confirm or dismiss")
		return
	}
	if err != nil {
		jsonError(w, 409, err.Error())
		return
	}
	full, _ := s.store.GetTask(id)
	priv.stripMaybeDone(full)
	jsonOK(w, full)
}

// handleTaskBringBack moves an archived task back to open. The task gets 90
// new days from now, so the next sweep does not archive it again.
// POST /api/v2/tasks/{id}/bring-back
func (s *Server) handleTaskBringBack(w http.ResponseWriter, r *http.Request, id int64) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w)
		return
	}
	t, err := s.store.GetTask(id)
	if err != nil || t == nil {
		jsonError(w, 404, "task not found")
		return
	}
	priv := s.taskPrivacy(r)
	if !priv.keep(t.ID, t.OriginChatJID) {
		jsonError(w, 404, "task not found")
		return
	}
	ok, err := s.store.BringBackTask(id)
	if err != nil {
		jsonError(w, 500, err.Error())
		return
	}
	if !ok {
		jsonError(w, 409, "task is not archived")
		return
	}
	full, _ := s.store.GetTask(id)
	priv.stripMaybeDone(full)
	jsonOK(w, full)
}

// handleTaskEntity: GET detail (+messages), PUT update, DELETE.
func (s *Server) handleTaskEntity(w http.ResponseWriter, r *http.Request, id int64) {
	switch r.Method {
	case http.MethodGet:
		t, err := s.store.GetTask(id)
		if err != nil {
			jsonError(w, 500, err.Error())
			return
		}
		if t == nil {
			jsonError(w, 404, "task not found")
			return
		}
		msgs, _ := s.store.GetTaskMessages(id)
		if msgs == nil {
			msgs = []db.TaskMessageLink{}
		}
		s.taskPrivacy(r).stripMaybeDone(t)
		jsonOK(w, map[string]interface{}{"task": t, "messages": msgs})
	case http.MethodPut:
		t, err := s.store.GetTask(id)
		if err != nil || t == nil {
			jsonError(w, 404, "task not found")
			return
		}
		var req struct {
			Title       *string `json:"title"`
			Description *string `json:"description"`
			Status      *string `json:"status"`
			Priority    *string `json:"priority"`
			AssigneeJID *string `json:"assignee_jid"`
			DueAt       *int64  `json:"due_at"`
		}
		if err := decodeJSON(r, &req); err != nil {
			jsonError(w, 400, "invalid JSON")
			return
		}
		if req.Title != nil {
			t.Title = strings.TrimSpace(*req.Title)
		}
		if req.Description != nil {
			t.Description = *req.Description
		}
		if req.Status != nil {
			t.Status = *req.Status
		}
		if req.Priority != nil {
			t.Priority = *req.Priority
		}
		if req.AssigneeJID != nil && *req.AssigneeJID != t.AssigneeJID {
			t.AssigneeJID = *req.AssigneeJID
			// A new owner can change who must act. A client's request to the
			// team stays team work.
			if t.Kind != db.KindTeamClient {
				t.Kind = db.ManualTaskKind(s.store.LoadMe(), t.AssigneeJID)
			}
		}
		if req.DueAt != nil {
			t.DueAt = *req.DueAt
		}
		if t.Title == "" {
			jsonError(w, 400, "title required")
			return
		}
		if err := s.store.UpdateTask(t); err != nil {
			jsonError(w, 500, err.Error())
			return
		}
		full, _ := s.store.GetTask(id)
		jsonOK(w, full)
	case http.MethodDelete:
		if err := s.store.DeleteTask(id); err != nil {
			jsonError(w, 500, err.Error())
			return
		}
		jsonOK(w, map[string]bool{"success": true})
	default:
		methodNotAllowed(w)
	}
}

// handleTaskMessages: GET list, POST link, DELETE unlink.
// body: {"chat_jid","message_id","role"}
func (s *Server) handleTaskMessages(w http.ResponseWriter, r *http.Request, id int64) {
	switch r.Method {
	case http.MethodGet:
		msgs, err := s.store.GetTaskMessages(id)
		if err != nil {
			jsonError(w, 500, err.Error())
			return
		}
		if msgs == nil {
			msgs = []db.TaskMessageLink{}
		}
		jsonOK(w, msgs)
	case http.MethodPost, http.MethodDelete:
		var req struct {
			ChatJID   string `json:"chat_jid"`
			MessageID string `json:"message_id"`
			Role      string `json:"role"`
		}
		if err := decodeJSON(r, &req); err != nil || req.ChatJID == "" {
			jsonError(w, 400, "chat_jid required")
			return
		}
		if r.Method == http.MethodPost {
			if err := s.store.LinkTaskMessage(id, req.ChatJID, req.MessageID, req.Role); err != nil {
				jsonError(w, 500, err.Error())
				return
			}
		} else {
			if err := s.store.UnlinkTaskMessage(id, req.ChatJID, req.MessageID, req.Role); err != nil {
				jsonError(w, 500, err.Error())
				return
			}
		}
		jsonOK(w, map[string]bool{"success": true})
	default:
		methodNotAllowed(w)
	}
}

// handleTaskCircles: POST pins a task to a circle by hand (source 'manual',
// never removed by a recompute), DELETE removes a link. body: {"circle_id"}
func (s *Server) handleTaskCircles(w http.ResponseWriter, r *http.Request, id int64) {
	var req struct {
		CircleID int64 `json:"circle_id"`
	}
	if err := decodeJSON(r, &req); err != nil || req.CircleID == 0 {
		jsonError(w, 400, "circle_id required")
		return
	}
	switch r.Method {
	case http.MethodPost:
		if err := s.store.AddTaskCircle(id, req.CircleID); err != nil {
			jsonError(w, 500, err.Error())
			return
		}
	case http.MethodDelete:
		if err := s.store.RemoveTaskCircle(id, req.CircleID); err != nil {
			jsonError(w, 500, err.Error())
			return
		}
	default:
		methodNotAllowed(w)
		return
	}
	jsonOK(w, map[string]bool{"success": true})
}
