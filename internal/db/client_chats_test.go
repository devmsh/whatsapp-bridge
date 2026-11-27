package db

import (
	"path/filepath"
	"testing"
)

// TestClientChatsSeed — the first three client chats are marked on the first
// start, a second start adds nothing, and a chat the user unmarks stays
// unmarked after a restart.
func TestClientChatsSeed(t *testing.T) {
	path := filepath.Join(t.TempDir(), "test.db")
	st, err := NewStore(path)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	got := st.ClientChatJIDs()
	if len(got) != 3 {
		t.Fatalf("want 3 client chats after the first start, got %v", got)
	}
	for _, j := range firstClientChats {
		if !st.IsClientChat(j) {
			t.Errorf("%s should be a client chat", j)
		}
	}
	if st.IsClientChat("team@g.us") {
		t.Errorf("an unmarked chat must not be a client chat")
	}

	// Running the seed again changes nothing.
	if err := seedClientChats(st.DB); err != nil {
		t.Fatalf("seed again: %v", err)
	}
	if n := len(st.ClientChatJIDs()); n != 3 {
		t.Fatalf("seed again: want 3, got %d", n)
	}

	// The user unmarks one and marks another. A restart keeps both choices.
	if err := st.SetClientChat(firstClientChats[0], false); err != nil {
		t.Fatal(err)
	}
	if err := st.SetClientChat("team@g.us", true); err != nil {
		t.Fatal(err)
	}
	st.Close()

	st, err = NewStore(path)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer st.Close()
	if st.IsClientChat(firstClientChats[0]) {
		t.Errorf("an unmarked chat came back after a restart")
	}
	if !st.IsClientChat("team@g.us") {
		t.Errorf("a marked chat was lost after a restart")
	}
	if n := len(st.ClientChatJIDs()); n != 3 {
		t.Errorf("want 3 client chats after the restart, got %d", n)
	}
}
