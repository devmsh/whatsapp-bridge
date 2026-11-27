package extract

import (
	"strings"
	"unicode"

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
//
// Signs are matched anywhere. Words are matched as whole words (a phrase as
// whole words in a row): "تم" inside "تمام" ("OK, will do") or "done" inside
// "undone" is not news that the work is finished, and closing a task on it
// is worse than asking the model.
var doneSigns = []string{"✅", "✔", "☑"}

var doneWords = []string{
	"تم", "تمت", "خلصت", "خلصنا", "خلصتها", "انجزت", "أنجزت", "انجزتها", "أنجزتها",
	"جاهز", "جاهزة", "رفعته", "رفعتها", "بعتها", "بعتته", "بعثتها",
	"done", "finished", "completed", "sent it", "ready",
}

// notDoneWords turn a done word into its opposite: "مش جاهز", "لسا ما خلصت",
// "not done yet". A reply with one of these is left to the model.
var notDoneWords = []string{
	"مش", "مو", "ما", "لا", "لم", "لسا", "لسه", "لسى", "بعدين", "رح", "راح", "بكرا", "بكرة",
	"بانتظار", "ننتظر", "محتاجين", "محتاج",
	"not", "no", "isn't", "isnt", "wasn't", "yet", "almost", "will", "soon", "tomorrow", "waiting", "need",
}

// maxDoneReplyWords is the longest reply the code rule decides on its own.
const maxDoneReplyWords = 6

// countWords counts the words a person typed, leaving out links.
func countWords(words []string) int {
	n := 0
	for _, w := range words {
		if strings.HasPrefix(w, "http") || strings.HasPrefix(w, "www") {
			continue
		}
		n++
	}
	return n
}

// replyIsDone says a reply reports the work finished, with no doubt left.
func replyIsDone(raw string) bool {
	text := normalise(raw)
	if strings.ContainsAny(text, "?؟") {
		return false // a question about the work is not the work done
	}
	words := strings.FieldsFunc(text, func(r rune) bool {
		return !(unicode.IsLetter(r) || unicode.IsDigit(r) || r == '\'')
	})
	// Only a short reply is decided here: "تم ✅", "خلصت، بعتها". A longer one
	// ("تم تحديث الملف، بانتظار الاستراتيجية، محتاجين اجتماع") reports progress
	// in passing, and "تم" there means "has been", not "the work is done".
	// The model reads those.
	if countWords(words) > maxDoneReplyWords {
		return false
	}
	for _, w := range words {
		for _, n := range notDoneWords {
			if w == n {
				return false
			}
		}
	}
	for _, s := range doneSigns {
		if strings.Contains(text, s) {
			return true
		}
	}
	joined := " " + strings.Join(words, " ") + " "
	for _, m := range doneWords {
		if strings.Contains(joined, " "+m+" ") {
			return true
		}
	}
	return false
}

// DoneReplies finds completions without asking the model anything.
//
// A reply to a task's own origin message saying "تم" is unambiguous, and
// spending a model call on it would be a waste — worse, it would introduce
// doubt where there is none.
func DoneReplies(lines []Line, open []OpenTask) []ProposedCompletion {
	// Which task each known message belongs to. A chat often has several
	// tasks open at once, so the rule is strict: the reply must point at a
	// message of exactly one task.
	owners := map[string]map[int64]bool{}
	add := func(msgID string, taskID int64) {
		if msgID == "" {
			return
		}
		if owners[msgID] == nil {
			owners[msgID] = map[int64]bool{}
		}
		owners[msgID][taskID] = true
	}
	for _, t := range open {
		add(t.OriginMessageID, t.ID)
		for _, m := range t.MessageIDs {
			add(m, t.ID)
		}
	}
	if len(owners) == 0 {
		return nil
	}

	var out []ProposedCompletion
	done := map[int64]bool{}
	for _, l := range lines {
		if l.Context || l.ReplyTo == "" {
			continue
		}
		tasks := owners[l.ReplyTo]
		if len(tasks) != 1 {
			continue // not a task message, or shared by two tasks: the model decides
		}
		var id int64
		for k := range tasks {
			id = k
		}
		if done[id] || !replyIsDone(l.Text) {
			continue
		}
		done[id] = true
		out = append(out, ProposedCompletion{
			TaskID: id, EvidenceID: l.MessageID,
			Evidence: l.Text, Confidence: 1.0,
		})
	}
	return out
}
