package db

import (
	"math/rand"
	"strings"
	"time"
)

// A chat can be stored under two JIDs: the phone form "<phone>@s.whatsapp.net"
// and the LID form "<lid>@lid" (contacts.lid holds the bare LID). A chat
// hidden under one form must also be left alone under the other. These SQL
// sets add the twin forms.
const hiddenWithTwinsSQL = `
	WITH base(j) AS (SELECT chat_jid FROM hidden_chats)
	SELECT j FROM base
	UNION SELECT c.lid || '@lid' FROM contacts c JOIN base ON base.j = c.jid WHERE c.lid != ''
	UNION SELECT c.jid FROM contacts c JOIN base
	      ON base.j LIKE '%@lid' AND c.lid = REPLACE(base.j, '@lid', '') WHERE c.lid != ''`

const aiExcludedWithTwinsSQL = `
	WITH base(j) AS (
		SELECT chat_jid FROM hidden_chats
		UNION SELECT jid FROM chats WHERE is_archived = 1 OR deleted_at > 0)
	SELECT j FROM base
	UNION SELECT c.lid || '@lid' FROM contacts c JOIN base ON base.j = c.jid WHERE c.lid != ''
	UNION SELECT c.jid FROM contacts c JOIN base
	      ON base.j LIKE '%@lid' AND c.lid = REPLACE(base.j, '@lid', '') WHERE c.lid != ''`

// AIExcludedJIDsWithTwins is AIExcludedJIDsList plus the LID/phone twin of
// every chat in it. The embedding filter uses it everywhere.
func (s *Store) AIExcludedJIDsWithTwins() []string {
	return s.jidSet(aiExcludedWithTwinsSQL)
}

// HiddenJIDsWithTwins is every hidden chat, in both JID forms.
func (s *Store) HiddenJIDsWithTwins() []string {
	return s.jidSet(hiddenWithTwinsSQL)
}

func (s *Store) jidSet(query string) []string {
	out := []string{}
	rows, err := s.DB.Query(query)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var j string
		if rows.Scan(&j) == nil && j != "" {
			out = append(out, j)
		}
	}
	return out
}

// ChatTwinForms returns the chat JID and its LID/phone twin, when known.
func (s *Store) ChatTwinForms(jid string) []string {
	forms := []string{}
	for _, f := range s.identityForms(jid) {
		// identityForms also returns the bare LID; chats never use it.
		if f == jid || strings.Contains(f, "@") {
			forms = append(forms, f)
		}
	}
	return forms
}

// message_embeddings holds one vector per message (see internal/embed). The
// vectors feed a small classifier that helps the meeting scanner find
// meeting talk that the keyword rule misses.

// embedTextSQL is the text a message is embedded from: content, else the
// caption, else the media understanding text (voice-note transcript or image
// description) when it is ready.
//
// A document whose text was read (doc_text) uses its "[document:<name>]"
// content plus that text, so the vector carries what the file says.
const embedTextSQL = `COALESCE(
	CASE WHEN m.media_type = 'document' THEN (SELECT TRIM(COALESCE(m.content, '') || ' ' || mu.content)
	  FROM media_understanding mu
	  WHERE mu.chat_jid = m.chat_jid AND mu.message_id = m.id AND mu.kind = 'doc_text'
	    AND mu.status = 'ok' AND TRIM(mu.content) != '') END,
	NULLIF(TRIM(m.content), ''), NULLIF(TRIM(m.media_caption), ''),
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
	// Check the excluded chats again, inside the transaction, right before
	// saving: a chat may have been hidden while the model was running.
	excluded := map[string]bool{}
	erows, err := tx.Query(aiExcludedWithTwinsSQL)
	if err != nil {
		stmt.Close()
		tx.Rollback()
		return err
	}
	for erows.Next() {
		var j string
		if erows.Scan(&j) == nil {
			excluded[j] = true
		}
	}
	erows.Close()
	now := time.Now().Unix()
	for _, r := range rows {
		if excluded[r.ChatJID] {
			continue
		}
		if _, err := stmt.Exec(r.MessageID, r.ChatJID, model, r.Vec, now); err != nil {
			stmt.Close()
			tx.Rollback()
			return err
		}
	}
	stmt.Close()
	return tx.Commit()
}

// DeleteHiddenEmbeddings removes vectors of hidden chats, under both JID
// forms. The AI must not keep anything it learned from a private chat.
func (s *Store) DeleteHiddenEmbeddings() (int64, error) {
	r, err := s.DB.Exec(`DELETE FROM message_embeddings
		WHERE chat_jid IN (` + hiddenWithTwinsSQL + `)`)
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

// TrainingSet is what MeetingTrainingSet returns.
type TrainingSet struct {
	Examples       []TrainingExample
	NegativesTotal int // negatives before sampling
}

// MeetingTrainingSet returns the vectors used to train the meeting
// classifier: embedded messages in chats that have at least one meeting.
// A message is a positive when a meeting was found from it
// (meetings.origin_message_id). Every positive is kept. Negatives are
// sampled down to maxNeg (0 = no cap) with a fixed seed, so memory and
// training time stay bounded. Chats in exclude are left out.
func (s *Store) MeetingTrainingSet(model string, exclude []string, maxNeg int) (TrainingSet, error) {
	out := TrainingSet{Examples: []TrainingExample{}}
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
		  `+notIn+`
		ORDER BY e.chat_jid, e.message_id`, args...)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	// Reservoir sampling: a fair sample of negatives in one pass.
	r := rand.New(rand.NewSource(42))
	var negs []TrainingExample
	for rows.Next() {
		var ex TrainingExample
		var pos int
		if rows.Scan(&ex.Vec, &pos) != nil {
			continue
		}
		if pos == 1 {
			ex.Meeting = true
			out.Examples = append(out.Examples, ex)
			continue
		}
		out.NegativesTotal++
		if maxNeg <= 0 || len(negs) < maxNeg {
			negs = append(negs, ex)
		} else if k := r.Intn(out.NegativesTotal); k < maxNeg {
			negs[k] = ex
		}
	}
	out.Examples = append(out.Examples, negs...)
	return out, rows.Err()
}

// OldestUnembeddedSince returns the time of the oldest message in the chat,
// after since, that has text but no vector for this model yet. 0 = none.
func (s *Store) OldestUnembeddedSince(chatJID, model string, since int64) int64 {
	var ts int64
	s.DB.QueryRow(`
		SELECT COALESCE(MIN(m.timestamp), 0) FROM messages m
		WHERE m.chat_jid = ? AND m.timestamp > ? AND m.is_deleted = 0
		  AND NOT EXISTS (SELECT 1 FROM message_embeddings e
		                  WHERE e.message_id = m.id AND e.chat_jid = m.chat_jid AND e.model = ?)
		  AND `+embedTextSQL+` != ''`, chatJID, since, model).Scan(&ts)
	return ts
}
