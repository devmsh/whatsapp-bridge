package db

import (
	"time"
)

// message_embeddings holds one vector per message (see internal/embed). The
// vectors feed a small classifier that helps the meeting scanner find
// meeting talk that the keyword rule misses.

// embedTextSQL is the text a message is embedded from: content, else the
// caption, else the media understanding text (voice-note transcript or image
// description) when it is ready.
const embedTextSQL = `COALESCE(NULLIF(TRIM(m.content), ''), NULLIF(TRIM(m.media_caption), ''),
	(SELECT mu.content FROM media_understanding mu
	  WHERE mu.chat_jid = m.chat_jid AND mu.message_id = m.id
	    AND mu.status = 'ok' AND TRIM(mu.content) != ''
	  ORDER BY mu.kind DESC LIMIT 1), '')`

// EmbedCandidate is one message waiting for a vector.
type EmbedCandidate struct {
	MessageID string
	ChatJID   string
	Text      string
}

// MessageEmbedding is one stored vector.
type MessageEmbedding struct {
	MessageID string
	ChatJID   string
	Vec       []byte // float32 little-endian
}

// MessagesToEmbed returns up to limit messages that have text but no vector
// for this model yet, newest first. Chats in exclude are never returned.
func (s *Store) MessagesToEmbed(model string, exclude []string, limit int) ([]EmbedCandidate, error) {
	if limit <= 0 {
		limit = 100
	}
	args := []any{model}
	notIn := ""
	if len(exclude) > 0 {
		notIn = `AND m.chat_jid NOT IN (` + SQLPlaceholders(len(exclude)) + `)`
		for _, j := range exclude {
			args = append(args, j)
		}
	}
	args = append(args, limit)
	rows, err := s.DB.Query(`
		SELECT id, chat_jid, txt FROM (
			SELECT m.id, m.chat_jid, m.timestamp, `+embedTextSQL+` AS txt
			FROM messages m
			WHERE m.is_deleted = 0
			  AND NOT EXISTS (SELECT 1 FROM message_embeddings e
			                  WHERE e.message_id = m.id AND e.chat_jid = m.chat_jid AND e.model = ?)
			  `+notIn+`
			ORDER BY m.timestamp DESC
		) WHERE txt != '' LIMIT ?`, args...)
	if err != nil {
		return []EmbedCandidate{}, err
	}
	defer rows.Close()
	out := []EmbedCandidate{}
	for rows.Next() {
		var c EmbedCandidate
		if rows.Scan(&c.MessageID, &c.ChatJID, &c.Text) == nil {
			out = append(out, c)
		}
	}
	return out, rows.Err()
}

// SaveEmbeddings stores vectors, replacing any old vector of the same message.
func (s *Store) SaveEmbeddings(model string, rows []MessageEmbedding) error {
	if len(rows) == 0 {
		return nil
	}
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	stmt, err := tx.Prepare(`INSERT OR REPLACE INTO message_embeddings
		(message_id, chat_jid, model, vec, created_at) VALUES (?,?,?,?,?)`)
	if err != nil {
		tx.Rollback()
		return err
	}
	now := time.Now().Unix()
	for _, r := range rows {
		if _, err := stmt.Exec(r.MessageID, r.ChatJID, model, r.Vec, now); err != nil {
			stmt.Close()
			tx.Rollback()
			return err
		}
	}
	stmt.Close()
	return tx.Commit()
}

// DeleteHiddenEmbeddings removes vectors of hidden chats. The AI must not
// keep anything it learned from a private chat.
func (s *Store) DeleteHiddenEmbeddings() (int64, error) {
	r, err := s.DB.Exec(`DELETE FROM message_embeddings
		WHERE chat_jid IN (SELECT chat_jid FROM hidden_chats)`)
	if err != nil {
		return 0, err
	}
	return r.RowsAffected()
}

// EmbeddingCounts returns how many messages have a vector for this model, and
// how many with text still wait for one (excluded chats not counted).
func (s *Store) EmbeddingCounts(model string, exclude []string) (embedded, waiting int) {
	s.DB.QueryRow(`SELECT COUNT(*) FROM message_embeddings WHERE model = ?`, model).Scan(&embedded)
	args := []any{model}
	notIn := ""
	if len(exclude) > 0 {
		notIn = `AND m.chat_jid NOT IN (` + SQLPlaceholders(len(exclude)) + `)`
		for _, j := range exclude {
			args = append(args, j)
		}
	}
	s.DB.QueryRow(`
		SELECT COUNT(*) FROM messages m
		WHERE m.is_deleted = 0
		  AND NOT EXISTS (SELECT 1 FROM message_embeddings e
		                  WHERE e.message_id = m.id AND e.chat_jid = m.chat_jid AND e.model = ?)
		  `+notIn+`
		  AND `+embedTextSQL+` != ''`, args...).Scan(&waiting)
	return embedded, waiting
}

// TrainingExample is one labelled vector for the meeting classifier.
type TrainingExample struct {
	Vec     []byte
	Meeting bool
}

// MeetingTrainingSet returns the vectors used to train the meeting
// classifier: every embedded message in a chat that has at least one meeting.
// A message is a positive when a meeting was found from it
// (meetings.origin_message_id). Chats in exclude are left out.
func (s *Store) MeetingTrainingSet(model string, exclude []string) ([]TrainingExample, error) {
	args := []any{model}
	notIn := ""
	if len(exclude) > 0 {
		notIn = `AND e.chat_jid NOT IN (` + SQLPlaceholders(len(exclude)) + `)`
		for _, j := range exclude {
			args = append(args, j)
		}
	}
	rows, err := s.DB.Query(`
		SELECT e.vec,
		       EXISTS (SELECT 1 FROM meetings mt WHERE mt.origin_message_id = e.message_id)
		FROM message_embeddings e
		WHERE e.model = ?
		  AND (e.chat_jid IN (SELECT origin_chat_jid FROM meetings WHERE origin_chat_jid != '')
		       OR e.message_id IN (SELECT origin_message_id FROM meetings WHERE origin_message_id != ''))
		  `+notIn, args...)
	if err != nil {
		return []TrainingExample{}, err
	}
	defer rows.Close()
	out := []TrainingExample{}
	for rows.Next() {
		var ex TrainingExample
		var pos int
		if rows.Scan(&ex.Vec, &pos) == nil {
			ex.Meeting = pos == 1
			out = append(out, ex)
		}
	}
	return out, rows.Err()
}
