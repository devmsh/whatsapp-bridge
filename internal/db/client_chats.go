package db

import (
	"database/sql"
	"time"
)

// Client chats.
//
// A client chat is a chat with a client, where the client asks the user's
// team for work. The task extractor keeps a client's request to the team
// there (kind team_client). In every other chat it does not.

// clientChatsSeedKey marks that the first client chats were added. With the
// mark, a chat the user unmarks later is not added again on the next start.
const clientChatsSeedKey = "client_chats_seeded_v1"

// firstClientChats are the chats the user marked on 2026-11-27.
var firstClientChats = []string{
	"120363410508524298@g.us", // Sarde Support
	"120363433471052110@g.us", // Soft Landing Client
	"120363411604362860@g.us", // Tech/Ops Support
}

// seedClientChats adds the first client chats once. It is safe to run again:
// it only inserts a row that is missing, and only before the mark is set.
func seedClientChats(db *sql.DB) error {
	var done string
	err := db.QueryRow(`SELECT value FROM sync_state WHERE key = ?`, clientChatsSeedKey).Scan(&done)
	if err == nil && done == "1" {
		return nil
	}
	if err != nil && err != sql.ErrNoRows {
		return err
	}
	now := time.Now().Unix()
	for _, jid := range firstClientChats {
		if _, err := db.Exec(`INSERT OR IGNORE INTO client_chats (chat_jid, added_at)
			VALUES (?, ?)`, jid, now); err != nil {
			return err
		}
	}
	_, err = db.Exec(`INSERT OR REPLACE INTO sync_state (key, value, updated_at)
		VALUES (?, '1', ?)`, clientChatsSeedKey, now)
	return err
}

// IsClientChat says whether the chat is marked as a client chat. The LID and
// phone forms of a chat count as the same chat.
func (s *Store) IsClientChat(jid string) bool {
	if jid == "" {
		return false
	}
	forms := s.ChatTwinForms(jid)
	if len(forms) == 0 {
		forms = []string{jid}
	}
	for _, f := range forms {
		var n int
		s.DB.QueryRow(`SELECT 1 FROM client_chats WHERE chat_jid = ?`, f).Scan(&n)
		if n == 1 {
			return true
		}
	}
	return false
}

// SetClientChat marks or unmarks a chat as a client chat.
func (s *Store) SetClientChat(jid string, on bool) error {
	if on {
		_, err := s.DB.Exec(`INSERT OR IGNORE INTO client_chats (chat_jid, added_at)
			VALUES (?, ?)`, jid, time.Now().Unix())
		return err
	}
	forms := s.ChatTwinForms(jid)
	if len(forms) == 0 {
		forms = []string{jid}
	}
	for _, f := range forms {
		if _, err := s.DB.Exec(`DELETE FROM client_chats WHERE chat_jid = ?`, f); err != nil {
			return err
		}
	}
	return nil
}

// ClientChatJIDs lists every chat marked as a client chat.
func (s *Store) ClientChatJIDs() []string {
	out := []string{}
	rows, err := s.DB.Query(`SELECT chat_jid FROM client_chats ORDER BY chat_jid`)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var j string
		if rows.Scan(&j) == nil {
			out = append(out, j)
		}
	}
	return out
}
