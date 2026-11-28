package api

import (
	"net/http"
	"strconv"
	"strings"

	"whatsapp-bridge-v2/internal/db"
)

// handleTasks: GET list (filters), POST create.
// GET /api/v2/tasks?status=&assignee=&kind=&chat=&circle=&review=
//
// chat keeps tasks made in the chat or with a linked message in it (both DM
// forms). kind is on_me | asked_by_me | team_client.
func (s *Server) handleTasks(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		q := r.URL.Query()
		var tasks []db.Task
		var err error
		switch {
		case q.Get("circle") != "":
			if id, e := strconv.ParseInt(q.Get("circle"), 10, 64); e == nil {
				tasks, err = s.store.TasksForCircle(id)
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
		// Private mode (see handler_chats.go): unlocked shows ONLY tasks
		// originated in hidden chats, locked shows the normal task list.
		// (In practice hiding wipes a chat's tasks, so this list is usually
		// empty when unlocked — kept for symmetry.)
		hidden := s.store.HiddenChatJIDs()
		unlocked := s.isUnlocked(r)
		out := tasks[:0]
		for _, t := range tasks {
			if hidden[t.OriginChatJID] == unlocked {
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
			s.store.AddTaskCircle(t.ID, req.CircleID)
		}
		full, _ := s.store.GetTask(t.ID)
		jsonCreated(w, full)
	default:
		methodNotAllowed(w)
	}
}

// handleTaskCounts gives the numbers for the Tasks sidebar.
// GET /api/v2/tasks/counts[?chat=<jid>]
func (s *Server) handleTaskCounts(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		methodNotAllowed(w)
		return
	}
	// Same private-mode rule as the list: unlocked counts only hidden chats.
	hidden := s.store.HiddenChatJIDs()
	unlocked := s.isUnlocked(r)
	c, err := s.store.CountTasks(r.URL.Query().Get("chat"), func(origin string) bool {
		return hidden[origin] == unlocked
	})
	if err != nil {
		jsonError(w, 500, err.Error())
		return
	}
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

// handleTaskCircles: POST add, DELETE remove. body: {"circle_id"}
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
