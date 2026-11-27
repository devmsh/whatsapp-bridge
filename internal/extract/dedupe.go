package extract

import (
	"strings"

	"whatsapp-bridge-v2/internal/db"
)

// Not creating the same work twice.
//
// Three things cause duplicates, and only one of them is the model's fault.
// A re-run covers messages already read (itemTaken in pipeline.go). A chunk
// carries context from its neighbour (the per-run seen set). And the same
// instruction gets repeated, or forwarded into another group (below). All of
// them are answerable from the data, so none of them is left to the model.

// ForwardedOrigin finds where a forwarded message first appeared.
//
// 877 messages since July are forwards. The same instruction pushed into three
// groups is one piece of work, and without this it becomes three tasks that
// each look real. Matching is on the text itself, because a forward carries no
// pointer back to what it came from.
func ForwardedOrigin(store *db.Store, l Line, chatJID string, window int64) (string, string) {
	if !l.Forwarded || strings.TrimSpace(l.Text) == "" {
		return "", ""
	}
	var oc, om string
	err := store.DB.QueryRow(`
		SELECT m.chat_jid, m.id
		FROM messages m
		LEFT JOIN chats c ON c.jid = m.chat_jid
		WHERE m.content = ?
		  AND m.chat_jid != ?
		  AND m.timestamp BETWEEN ? AND ?
		  AND COALESCE(m.is_deleted, 0) = 0
		  AND COALESCE(c.is_archived, 0) = 0
		  AND COALESCE(c.deleted_at, 0) = 0
		  AND m.chat_jid NOT IN (SELECT chat_jid FROM hidden_chats)
		ORDER BY m.timestamp
		LIMIT 1`,
		l.Text, chatJID, l.TS-window, l.TS+window).Scan(&oc, &om)
	if err != nil {
		return "", ""
	}
	return oc, om
}

// Done markers, for the completion rule code can decide on its own.
var doneMarkers = []string{
	"✅", "✔", "☑", "تم", "خلصت", "خلصنا", "انجزت", "أنجزت", "جاهز", "رفعته",
	"بعتها", "بعتته", "done", "finished", "completed", "sent it", "ready",
}

// DoneReplies finds completions without asking the model anything.
//
// A reply to a task's own origin message saying "تم" is unambiguous, and
// spending a model call on it would be a waste — worse, it would introduce
// doubt where there is none.
func DoneReplies(lines []Line, open []OpenTask) []ProposedCompletion {
	byOrigin := map[string]OpenTask{}
	for _, t := range open {
		if t.OriginMessageID != "" {
			byOrigin[t.OriginMessageID] = t
		}
	}
	if len(byOrigin) == 0 {
		return nil
	}

	var out []ProposedCompletion
	for _, l := range lines {
		if l.Context || l.ReplyTo == "" {
			continue
		}
		task, ok := byOrigin[l.ReplyTo]
		if !ok {
			continue
		}
		text := normalise(l.Text)
		for _, m := range doneMarkers {
			if !strings.Contains(text, m) {
				continue
			}
			out = append(out, ProposedCompletion{
				TaskID: task.ID, EvidenceID: l.MessageID,
				Evidence: l.Text, Confidence: 1.0,
			})
			break
		}
	}
	return out
}
