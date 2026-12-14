package db

import (
	"database/sql"
	"encoding/json"
	"strings"
	"time"
)

// Memory for "reply in my style": facts per chat, style corrections, the
// global "about me" text and the auto reply log.

// Keys in sync_state for the global style settings.
const (
	StyleAboutKey       = "style:about"
	StyleAutoEnabledKey = "style:auto_enabled" // "1" or "0"; default off
)

// StylePerson is what the user told us about the other side of one chat.
type StylePerson struct {
	ChatJID      string `json:"chat_jid"`
	Gender       string `json:"gender"` // "", "male" or "female"
	Nickname     string `json:"nickname"`
	Relation     string `json:"relation"`
	Private      bool   `json:"private"`
	AutoReply    bool   `json:"auto_reply"`
	AIQuestionAt int64  `json:"ai_question_at"`
	UpdatedAt    int64  `json:"updated_at"`
}

// StylePersonPatch changes only the fields that are not nil.
type StylePersonPatch struct {
	Gender    *string `json:"gender"`
	Nickname  *string `json:"nickname"`
	Relation  *string `json:"relation"`
	Private   *bool   `json:"private"`
	AutoReply *bool   `json:"auto_reply"`
}

// GetChatStyle returns the facts for one chat. A chat with no row gives an
// empty StylePerson (with ChatJID set), not an error.
func (s *Store) GetChatStyle(jid string) (StylePerson, error) {
	p := StylePerson{ChatJID: jid}
	var priv, auto int
	err := s.DB.QueryRow(`SELECT gender, nickname, relation, private, auto_reply, ai_question_at, updated_at
		FROM chat_style WHERE chat_jid = ?`, jid).
		Scan(&p.Gender, &p.Nickname, &p.Relation, &priv, &auto, &p.AIQuestionAt, &p.UpdatedAt)
	if err == sql.ErrNoRows {
		return p, nil
	}
	p.Private, p.AutoReply = priv == 1, auto == 1
	return p, err
}

// UpdateChatStyle applies a patch and returns the new facts.
func (s *Store) UpdateChatStyle(jid string, patch StylePersonPatch) (StylePerson, error) {
	p, err := s.GetChatStyle(jid)
	if err != nil {
		return p, err
	}
	if patch.Gender != nil {
		p.Gender = strings.TrimSpace(*patch.Gender)
	}
	if patch.Nickname != nil {
		p.Nickname = strings.TrimSpace(*patch.Nickname)
	}
	if patch.Relation != nil {
		p.Relation = strings.TrimSpace(*patch.Relation)
	}
	if patch.Private != nil {
		p.Private = *patch.Private
	}
	if patch.AutoReply != nil {
		p.AutoReply = *patch.AutoReply
	}
	p.UpdatedAt = time.Now().Unix()
	_, err = s.DB.Exec(`INSERT INTO chat_style (chat_jid, gender, nickname, relation, private, auto_reply, ai_question_at, updated_at)
		VALUES (?,?,?,?,?,?,?,?)
		ON CONFLICT(chat_jid) DO UPDATE SET gender=excluded.gender, nickname=excluded.nickname,
			relation=excluded.relation, private=excluded.private, auto_reply=excluded.auto_reply,
			updated_at=excluded.updated_at`,
		jid, p.Gender, p.Nickname, p.Relation, b2i(p.Private), b2i(p.AutoReply), p.AIQuestionAt, p.UpdatedAt)
	return p, err
}

// SetAIQuestionAt records when someone in this chat asked if the replies are AI.
// Auto reply stops in that chat from then on.
func (s *Store) SetAIQuestionAt(jid string, ts int64) error {
	_, err := s.DB.Exec(`INSERT INTO chat_style (chat_jid, ai_question_at, updated_at) VALUES (?,?,?)
		ON CONFLICT(chat_jid) DO UPDATE SET ai_question_at=excluded.ai_question_at, updated_at=excluded.updated_at`,
		jid, ts, time.Now().Unix())
	return err
}

// AutoReplyChatJIDs lists the chats whose own auto reply switch is on.
func (s *Store) AutoReplyChatJIDs() ([]string, error) {
	rows, err := s.DB.Query(`SELECT chat_jid FROM chat_style WHERE auto_reply = 1 ORDER BY chat_jid`)
	if err != nil {
		return []string{}, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var j string
		if rows.Scan(&j) == nil {
			out = append(out, j)
		}
	}
	return out, rows.Err()
}

// Correction is one dated note on how the user writes.
type Correction struct {
	ID        int64  `json:"id"`
	ChatJID   string `json:"chat_jid"` // "" = for every chat
	ChatName  string `json:"chat_name"`
	Text      string `json:"text"`
	CreatedAt int64  `json:"created_at"`
}

// AddStyleCorrection saves a correction. chatJID "" makes it global.
func (s *Store) AddStyleCorrection(chatJID, text string) (Correction, error) {
	c := Correction{ChatJID: chatJID, Text: strings.TrimSpace(text), CreatedAt: time.Now().Unix()}
	res, err := s.DB.Exec(`INSERT INTO style_corrections (chat_jid, text, created_at) VALUES (?,?,?)`,
		c.ChatJID, c.Text, c.CreatedAt)
	if err != nil {
		return c, err
	}
	c.ID, _ = res.LastInsertId()
	c.ChatName = s.ChatName(chatJID)
	return c, nil
}

// DeleteStyleCorrection removes one correction.
func (s *Store) DeleteStyleCorrection(id int64) error {
	_, err := s.DB.Exec(`DELETE FROM style_corrections WHERE id = ?`, id)
	return err
}

// ListStyleCorrections returns every correction, newest first.
func (s *Store) ListStyleCorrections() ([]Correction, error) {
	return s.queryCorrections(`SELECT id, chat_jid, text, created_at FROM style_corrections
		ORDER BY created_at DESC, id DESC`)
}

// ListChatCorrections returns the corrections for one chat only, newest first.
func (s *Store) ListChatCorrections(jid string) ([]Correction, error) {
	return s.queryCorrections(`SELECT id, chat_jid, text, created_at FROM style_corrections
		WHERE chat_jid = ? ORDER BY created_at DESC, id DESC`, jid)
}

// CorrectionsForDraft returns the global corrections and this chat's
// corrections, oldest first, for the draft prompt.
func (s *Store) CorrectionsForDraft(jid string) ([]Correction, error) {
	return s.queryCorrections(`SELECT id, chat_jid, text, created_at FROM style_corrections
		WHERE chat_jid IN ('', ?) ORDER BY created_at, id`, jid)
}

func (s *Store) queryCorrections(q string, args ...any) ([]Correction, error) {
	rows, err := s.DB.Query(q, args...)
	if err != nil {
		return []Correction{}, err
	}
	defer rows.Close()
	out := []Correction{}
	names := map[string]string{}
	for rows.Next() {
		var c Correction
		if rows.Scan(&c.ID, &c.ChatJID, &c.Text, &c.CreatedAt) != nil {
			continue
		}
		if c.ChatJID != "" {
			n, ok := names[c.ChatJID]
			if !ok {
				n = s.ChatName(c.ChatJID)
				names[c.ChatJID] = n
			}
			c.ChatName = n
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// StyleAbout is the global "about me / how I write" text.
func (s *Store) StyleAbout() string {
	v, _, _ := s.GetSyncState(StyleAboutKey)
	return v
}

// SetStyleAbout saves the global "about me" text.
func (s *Store) SetStyleAbout(text string) error {
	return s.PutSyncState(StyleAboutKey, strings.TrimSpace(text))
}

// AutoReplyEnabled is the global auto reply switch. Off by default.
func (s *Store) AutoReplyEnabled() bool {
	v, _, _ := s.GetSyncState(StyleAutoEnabledKey)
	return v == "1"
}

// SetAutoReplyEnabled turns the global auto reply switch on or off.
func (s *Store) SetAutoReplyEnabled(on bool) error {
	v := "0"
	if on {
		v = "1"
	}
	return s.PutSyncState(StyleAutoEnabledKey, v)
}

// Auto reply status values.
const (
	AutoReplySent   = "sent"
	AutoReplyLeft   = "left"
	AutoReplyFailed = "failed"
)

// AutoReply is one entry in the auto reply log.
type AutoReply struct {
	ID             int64    `json:"id"`
	ChatJID        string   `json:"chat_jid"`
	ChatName       string   `json:"chat_name"`
	TriggerMsgID   string   `json:"trigger_msg_id"`
	TriggerPreview string   `json:"trigger_preview"`
	Status         string   `json:"status"` // sent, left or failed
	Reason         string   `json:"reason"`
	Text           string   `json:"text"`
	Options        []string `json:"options"`
	SentMsgID      string   `json:"sent_msg_id"`
	CreatedAt      int64    `json:"created_at"`
	Seen           bool     `json:"seen"`
}

// InsertAutoReply logs an auto reply. If this trigger message already has a
// row, nothing changes and inserted is false (so a message is never answered
// twice). CreatedAt 0 means now.
func (s *Store) InsertAutoReply(a AutoReply) (id int64, inserted bool, err error) {
	if a.CreatedAt == 0 {
		a.CreatedAt = time.Now().Unix()
	}
	if a.Options == nil {
		a.Options = []string{}
	}
	opts, _ := json.Marshal(a.Options)
	res, err := s.DB.Exec(`INSERT OR IGNORE INTO auto_replies
		(chat_jid, trigger_msg_id, trigger_preview, status, reason, text, options, sent_msg_id, created_at, seen)
		VALUES (?,?,?,?,?,?,?,?,?,?)`,
		a.ChatJID, a.TriggerMsgID, a.TriggerPreview, a.Status, a.Reason, a.Text, string(opts), a.SentMsgID,
		a.CreatedAt, b2i(a.Seen))
	if err != nil {
		return 0, false, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		s.DB.QueryRow(`SELECT id FROM auto_replies WHERE chat_jid = ? AND trigger_msg_id = ?`,
			a.ChatJID, a.TriggerMsgID).Scan(&id)
		return id, false, nil
	}
	id, _ = res.LastInsertId()
	return id, true, nil
}

// HasAutoReply reports whether this trigger message is already in the log.
func (s *Store) HasAutoReply(chatJID, triggerMsgID string) bool {
	var n int
	s.DB.QueryRow(`SELECT COUNT(*) FROM auto_replies WHERE chat_jid = ? AND trigger_msg_id = ?`,
		chatJID, triggerMsgID).Scan(&n)
	return n > 0
}

// ListAutoReplies returns the log, newest first. unseenOnly keeps only the
// rows the user has not seen. limit <= 0 means 200.
func (s *Store) ListAutoReplies(unseenOnly bool, limit int) ([]AutoReply, error) {
	if limit <= 0 {
		limit = 200
	}
	q := `SELECT id, chat_jid, trigger_msg_id, trigger_preview, status, reason, text, options,
		sent_msg_id, created_at, seen FROM auto_replies`
	if unseenOnly {
		q += ` WHERE seen = 0`
	}
	q += ` ORDER BY created_at DESC, id DESC LIMIT ?`
	rows, err := s.DB.Query(q, limit)
	if err != nil {
		return []AutoReply{}, err
	}
	defer rows.Close()
	out := []AutoReply{}
	names := map[string]string{}
	for rows.Next() {
		var a AutoReply
		var opts string
		var seen int
		if rows.Scan(&a.ID, &a.ChatJID, &a.TriggerMsgID, &a.TriggerPreview, &a.Status, &a.Reason, &a.Text,
			&opts, &a.SentMsgID, &a.CreatedAt, &seen) != nil {
			continue
		}
		a.Seen = seen == 1
		a.Options = []string{}
		json.Unmarshal([]byte(opts), &a.Options)
		if a.Options == nil {
			a.Options = []string{}
		}
		n, ok := names[a.ChatJID]
		if !ok {
			n = s.ChatName(a.ChatJID)
			names[a.ChatJID] = n
		}
		a.ChatName = n
		out = append(out, a)
	}
	return out, rows.Err()
}

// CountUnseenAutoReplies counts the log rows the user has not seen.
func (s *Store) CountUnseenAutoReplies() int {
	var n int
	s.DB.QueryRow(`SELECT COUNT(*) FROM auto_replies WHERE seen = 0`).Scan(&n)
	return n
}

// MarkAutoReplySeen marks one log row as seen.
func (s *Store) MarkAutoReplySeen(id int64) error {
	_, err := s.DB.Exec(`UPDATE auto_replies SET seen = 1 WHERE id = ?`, id)
	return err
}

// MarkAllAutoRepliesSeen marks every log row as seen.
func (s *Store) MarkAllAutoRepliesSeen() error {
	_, err := s.DB.Exec(`UPDATE auto_replies SET seen = 1 WHERE seen = 0`)
	return err
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

// CountAutoRepliesSent counts the auto replies sent since this time. An
// empty chatJID counts every chat. The auto reply worker uses it for its
// rate limits.
func (s *Store) CountAutoRepliesSent(chatJID string, since int64) int {
	var n int
	if chatJID == "" {
		s.DB.QueryRow(`SELECT COUNT(*) FROM auto_replies WHERE status = ? AND created_at >= ?`,
			AutoReplySent, since).Scan(&n)
	} else {
		s.DB.QueryRow(`SELECT COUNT(*) FROM auto_replies WHERE status = ? AND created_at >= ? AND chat_jid = ?`,
			AutoReplySent, since, chatJID).Scan(&n)
	}
	return n
}

// HasMyMessageSince reports whether I sent any message in one of these chats
// at or after this time (for example, I answered from the phone). Pass every
// JID form of the chat.
func (s *Store) HasMyMessageSince(chatJIDs []string, ts int64) bool {
	for _, jid := range chatJIDs {
		if jid == "" {
			continue
		}
		var n int
		s.DB.QueryRow(`SELECT COUNT(*) FROM messages WHERE chat_jid = ? AND is_from_me = 1 AND timestamp >= ?`,
			jid, ts).Scan(&n)
		if n > 0 {
			return true
		}
	}
	return false
}

// LatestIncomingAfter returns the newest message from someone else in one of
// these chats with a time after ts, or nil. Edits and deleted messages do not
// count. Pass every JID form of the chat. The auto reply worker uses it to
// see a new message that came while it was drafting.
func (s *Store) LatestIncomingAfter(chatJIDs []string, ts int64) *Message {
	var best *Message
	for _, jid := range chatJIDs {
		if jid == "" {
			continue
		}
		var m Message
		err := s.DB.QueryRow(`SELECT id, chat_jid, content, timestamp FROM messages
			WHERE chat_jid = ? AND is_from_me = 0 AND is_deleted = 0 AND is_edit = 0 AND timestamp > ?
			ORDER BY timestamp DESC LIMIT 1`, jid, ts).Scan(&m.ID, &m.ChatJID, &m.Content, &m.Timestamp)
		if err == nil && (best == nil || m.Timestamp > best.Timestamp) {
			mm := m
			best = &mm
		}
	}
	return best
}

// AutoReplyChat returns the chat JID of one log row ("" when there is no row).
func (s *Store) AutoReplyChat(id int64) string {
	var jid string
	s.DB.QueryRow(`SELECT chat_jid FROM auto_replies WHERE id = ?`, id).Scan(&jid)
	return jid
}
