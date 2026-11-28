package db

import (
	"os"
	"strings"
)

// PurgeResult reports what PurgeChatsContent removed.
type PurgeResult struct {
	Chats        int   `json:"chats"`
	Messages     int   `json:"messages"`
	OtherRows    int   `json:"other_rows"` // reactions, receipts, polls, links, AI rows ...
	FilesDeleted int   `json:"files_deleted"`
	BytesFreed   int64 `json:"bytes_freed"`
}

// purgeTables lists every table that keeps content of a chat, with the column
// that holds the chat JID. Only the chats and groups rows are kept, on
// purpose: the Locked Chats list needs the chat's name, and they hold no
// message content.
var purgeTables = []struct{ table, col string }{
	{"reactions", "chat_jid"},
	{"receipts", "chat_jid"},
	{"polls", "chat_jid"},
	{"poll_votes", "poll_chat_jid"},
	{"media_understanding", "chat_jid"},
	{"message_embeddings", "chat_jid"},
	{"starred_messages", "chat_jid"},
	{"dismissed_mentions", "chat_jid"},
	{"meeting_messages", "chat_jid"},
	{"task_messages", "chat_jid"},
	{"task_suggestions", "chat_jid"},
	{"chat_extraction_state", "chat_jid"},
	{"meeting_scan_state", "chat_jid"},
	{"extraction_calls", "chat_jid"},
	{"extraction_rejections", "chat_jid"},
	{"llm_calls", "chat_jid"}, // the prompts hold message text
	{"meeting_changes", "chat_jid"},
	{"events_log", "jid"},
	{"group_participants", "group_jid"},
	// Meetings and tasks found in the chat. Their items, members and links
	// go with them (ON DELETE CASCADE).
	{"meetings", "origin_chat_jid"},
	{"tasks", "origin_chat_jid"},
}

// PurgeChatsContent deletes every saved message of the given chats, the rows
// linked to them, and their media and thumbnail files on disk. It is used when
// "don't save hidden chats" is on. Pass every JID form of a chat (phone and
// LID): rows may be stored under either one.
func (s *Store) PurgeChatsContent(jids []string) (PurgeResult, error) {
	res := PurgeResult{}
	if len(jids) == 0 {
		return res, nil
	}
	in := SQLPlaceholders(len(jids))
	args := make([]any, len(jids))
	for i, j := range jids {
		args[i] = j
	}

	// Collect the files first: the rows that point to them are deleted below.
	var files []string
	rows, err := s.DB.Query(`SELECT media_path, thumbnail_path FROM messages
		WHERE chat_jid IN (`+in+`) AND (media_path != '' OR thumbnail_path != '')`, args...)
	if err != nil {
		return res, err
	}
	for rows.Next() {
		var m, t string
		if rows.Scan(&m, &t) == nil {
			for _, p := range []string{m, t} {
				if p != "" {
					files = append(files, p)
				}
			}
		}
	}
	rows.Close()

	var chats int
	s.DB.QueryRow(`SELECT COUNT(DISTINCT chat_jid) FROM messages WHERE chat_jid IN (`+in+`)`, args...).Scan(&chats)
	res.Chats = chats

	tx, err := s.DB.Begin()
	if err != nil {
		return res, err
	}
	commit := false
	defer func() {
		if !commit {
			tx.Rollback()
		}
	}()

	for _, t := range purgeTables {
		r, e := tx.Exec(`DELETE FROM `+t.table+` WHERE `+t.col+` IN (`+in+`)`, args...)
		if e != nil {
			// A table this database does not have yet: nothing to delete there.
			if strings.Contains(e.Error(), "no such table") {
				continue
			}
			return res, e
		}
		n, _ := r.RowsAffected()
		res.OtherRows += int(n)
	}
	r, err := tx.Exec(`DELETE FROM messages WHERE chat_jid IN (`+in+`)`, args...)
	if err != nil {
		return res, err
	}
	n, _ := r.RowsAffected()
	res.Messages = int(n)

	if err := tx.Commit(); err != nil {
		return res, err
	}
	commit = true

	// Remove the files, but never one that another message still points to.
	for _, p := range files {
		var used int
		s.DB.QueryRow(`SELECT 1 FROM messages WHERE media_path = ? OR thumbnail_path = ? LIMIT 1`, p, p).Scan(&used)
		if used == 1 {
			continue
		}
		fi, err := os.Stat(p)
		if err != nil {
			continue
		}
		if os.Remove(p) == nil {
			res.FilesDeleted++
			res.BytesFreed += fi.Size()
		}
	}
	return res, nil
}
