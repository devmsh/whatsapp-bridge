package db_test

import (
	"testing"
	"time"
)

// TestListSelfMentionsSince: mentions older than `since` are left out.
func TestListSelfMentionsSince(t *testing.T) {
	st := newTestStore(t)
	now := time.Now().Unix()
	old := now - 20*86400
	for _, m := range []struct {
		id string
		ts int64
	}{{"new", now - 86400}, {"old", old}} {
		if _, err := st.DB.Exec(
			`INSERT INTO messages (chat_jid, id, sender, mentions, timestamp) VALUES ('g@g.us', ?, '5@s.whatsapp.net', '["111@s.whatsapp.net"]', ?)`,
			m.id, m.ts); err != nil {
			t.Fatal(err)
		}
	}
	got, err := st.ListSelfMentions([]string{"111@"}, now-14*86400, 50)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].ID != "new" {
		t.Fatalf("want only the recent mention, got %d", len(got))
	}
	all, _ := st.ListSelfMentions([]string{"111@"}, 0, 50)
	if len(all) != 2 {
		t.Fatalf("since 0 must keep all, got %d", len(all))
	}
}
