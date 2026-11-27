package api

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"whatsapp-bridge-v2/internal/db"
	"whatsapp-bridge-v2/internal/embed"
)

// fakeEmbedder gives a fixed 2-number vector: [1,0] when the text holds
// "MEET", else [0,1]. No model is loaded.
type fakeEmbedder struct{ seen []string }

func (f *fakeEmbedder) Name() string { return "fake-model" }
func (f *fakeEmbedder) Dim() int     { return 2 }
func (f *fakeEmbedder) Close() error { return nil }
func (f *fakeEmbedder) Embed(_ context.Context, texts []string) ([][]float32, error) {
	out := make([][]float32, len(texts))
	for i, t := range texts {
		f.seen = append(f.seen, t)
		if strings.Contains(t, "MEET") {
			out[i] = []float32{1, 0}
		} else {
			out[i] = []float32{0, 1}
		}
	}
	return out, nil
}

func newEmbedTestServer(t *testing.T) (*Server, *db.Store, *fakeEmbedder) {
	t.Helper()
	st, err := db.NewStore(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	t.Cleanup(func() { st.Close() })
	s := &Server{store: st, runs: newRunManager(st), meetingModel: &meetingModelSlot{}}
	s.meetingScan = newMeetingScanner(s)
	s.embedder = newEmbedWorker(s, true, t.TempDir())
	fake := &fakeEmbedder{}
	s.embedder.emb = fake
	return s, st, fake
}

func mustStore(t *testing.T, st *db.Store, m *db.Message) {
	t.Helper()
	if err := st.StoreMessage(m); err != nil {
		t.Fatalf("StoreMessage(%s): %v", m.ID, err)
	}
}

func TestEmbedPassSkipsExcludedChatsAndEmptyText(t *testing.T) {
	s, st, fake := newEmbedTestServer(t)
	live := "111@s.whatsapp.net"
	hidden := "222@s.whatsapp.net"
	archived := "333@g.us"

	mustStore(t, st, &db.Message{ID: "a1", ChatJID: live, Sender: live, Content: "hello", Timestamp: 10})
	mustStore(t, st, &db.Message{ID: "a2", ChatJID: live, Sender: live, Content: "   ", Timestamp: 11})
	mustStore(t, st, &db.Message{ID: "a3", ChatJID: live, Sender: live, MediaCaption: "photo of the plan", Timestamp: 12})
	mustStore(t, st, &db.Message{ID: "a4", ChatJID: live, Sender: live, MediaType: "audio", Timestamp: 13})
	mustStore(t, st, &db.Message{ID: "h1", ChatJID: hidden, Sender: hidden, Content: "secret", Timestamp: 14})
	mustStore(t, st, &db.Message{ID: "r1", ChatJID: archived, Sender: live, Content: "old group", Timestamp: 15})

	// a4 is a voice note: its transcript is the text to embed.
	if err := st.UpsertMU(&db.MediaUnderstanding{ChatJID: live, MessageID: "a4", Kind: db.MUTranscript,
		Content: "voice transcript", Status: "ok"}); err != nil {
		t.Fatal(err)
	}
	st.DB.Exec(`INSERT INTO hidden_chats (chat_jid, added_at) VALUES (?, 1)`, hidden)
	st.DB.Exec(`INSERT OR REPLACE INTO chats (jid, is_archived) VALUES (?, 1)`, archived)

	n, err := s.embedder.pass(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if n != 3 {
		t.Fatalf("embedded %d messages, want 3 (a1, a3, a4); texts: %q", n, fake.seen)
	}
	for _, txt := range fake.seen {
		if txt == "secret" || txt == "old group" || strings.TrimSpace(txt) == "" {
			t.Fatalf("embedded text %q that must be skipped", txt)
		}
	}
	joined := strings.Join(fake.seen, "|")
	if !strings.Contains(joined, "voice transcript") || !strings.Contains(joined, "photo of the plan") {
		t.Fatalf("caption or transcript not used: %q", fake.seen)
	}

	// A second pass has nothing left to do.
	if n, _ := s.embedder.pass(context.Background()); n != 0 {
		t.Fatalf("second pass embedded %d, want 0", n)
	}
	embedded, waiting := st.EmbeddingCounts("fake-model", st.AIExcludedJIDsList())
	if embedded != 3 || waiting != 0 {
		t.Fatalf("counts = %d embedded, %d waiting; want 3, 0", embedded, waiting)
	}

	// Hiding a chat later removes its vectors on the next pass.
	st.DB.Exec(`INSERT INTO hidden_chats (chat_jid, added_at) VALUES (?, 2)`, live)
	s.embedder.pass(context.Background())
	if embedded, _ := st.EmbeddingCounts("fake-model", nil); embedded != 0 {
		t.Fatalf("%d vectors left for a hidden chat", embedded)
	}
}

func TestCountMeetingTalkUsesClassifier(t *testing.T) {
	s, st, _ := newEmbedTestServer(t)
	chat := "444@g.us"
	// No keyword here, but the vector says "meeting".
	mustStore(t, st, &db.Message{ID: "m1", ChatJID: chat, Sender: chat, Content: "MEET plain words", Timestamp: 100})
	mustStore(t, st, &db.Message{ID: "m2", ChatJID: chat, Sender: chat, Content: "nothing here", Timestamp: 101})
	if _, err := s.embedder.pass(context.Background()); err != nil {
		t.Fatal(err)
	}

	// Without a classifier: keyword rule only, so no hit.
	if hits, _ := s.meetingScan.countMeetingTalk(chat, 0); hits != 0 {
		t.Fatalf("hits without classifier = %d, want 0", hits)
	}

	// A classifier that likes the first number.
	s.embedder.clf = &embed.Classifier{Model: "fake-model", Weights: []float64{8, -8}, Threshold: 0.5, Positives: 60}
	hits, last := s.meetingScan.countMeetingTalk(chat, 0)
	if hits != 1 || last != 100 {
		t.Fatalf("hits = %d, last = %d; want 1, 100", hits, last)
	}
	if got := s.meetingScan.status().EmbedOnlyHits; got != 1 {
		t.Fatalf("embed_only_hits = %d, want 1", got)
	}

	// A classifier for another model never reads these vectors.
	s.embedder.clf = &embed.Classifier{Model: "other-model", Weights: []float64{8, -8}, Threshold: 0.5}
	if hits, _ := s.meetingScan.countMeetingTalk(chat, 0); hits != 0 {
		t.Fatalf("hits with other model = %d, want 0", hits)
	}

	// The off switch wins over a saved classifier.
	s.embedder.enabled = false
	s.embedder.clf = &embed.Classifier{Model: "fake-model", Weights: []float64{8, -8}, Threshold: 0.5}
	if hits, _ := s.meetingScan.countMeetingTalk(chat, 0); hits != 0 {
		t.Fatalf("hits when switched off = %d, want 0", hits)
	}
}

func TestEmbedTrainNeedsEnoughMeetings(t *testing.T) {
	s, st, _ := newEmbedTestServer(t)
	chat := "555@g.us"
	addMeetings := func(from, to int) {
		for i := from; i < to; i++ {
			id := fmt.Sprintf("p%d", i)
			mustStore(t, st, &db.Message{ID: id, ChatJID: chat, Sender: chat, Content: "MEET " + id, Timestamp: int64(1000 + i)})
			st.DB.Exec(`INSERT INTO meetings (title, origin_chat_jid, origin_message_id) VALUES (?,?,?)`, id, chat, id)
		}
	}
	for i := 0; i < 300; i++ {
		id := fmt.Sprintf("n%d", i)
		mustStore(t, st, &db.Message{ID: id, ChatJID: chat, Sender: chat, Content: "chat " + id, Timestamp: int64(i)})
	}
	// Noise in a chat with no meeting: not part of training.
	mustStore(t, st, &db.Message{ID: "x1", ChatJID: "666@g.us", Sender: chat, Content: "MEET elsewhere", Timestamp: 5})

	addMeetings(0, 10)
	for {
		n, err := s.embedder.pass(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if n == 0 {
			break
		}
	}
	s.embedder.train()
	if s.embedder.Classifier() != nil {
		t.Fatal("trained with only 10 meetings; want no classifier")
	}
	if note := s.embedder.status().Classifier.Note; !strings.Contains(note, "only 10") {
		t.Fatalf("note = %q", note)
	}

	addMeetings(10, 60)
	s.embedder.pass(context.Background())
	s.embedder.train()
	c := s.embedder.Classifier()
	if c == nil {
		t.Fatal("no classifier after 60 meetings")
	}
	if c.Positives != 60 || c.Negatives != 300 {
		t.Fatalf("positives %d, negatives %d; want 60, 300", c.Positives, c.Negatives)
	}
	if c.AUCTrain < 0.99 || c.Model != "fake-model" {
		t.Fatalf("classifier = %+v", c)
	}

	// It is saved and comes back on the next start.
	s.embedder.clf = nil
	s.embedder.loadSavedClassifier()
	if got := s.embedder.Classifier(); got == nil || got.Positives != 60 {
		t.Fatalf("saved classifier not loaded: %+v", got)
	}
}

func TestWatermarkWaitsForVectors(t *testing.T) {
	s, st, _ := newEmbedTestServer(t)
	chat := "777@g.us"
	now := time.Now().Unix()
	st.DB.Exec(`INSERT OR IGNORE INTO chats (jid) VALUES (?)`, chat)
	mustStore(t, st, &db.Message{ID: "w1", ChatJID: chat, Sender: chat, Content: "plain one", Timestamp: now - 600})
	if _, err := s.embedder.pass(context.Background()); err != nil {
		t.Fatal(err)
	}
	// w2 arrives after the pass, so it has no vector yet.
	mustStore(t, st, &db.Message{ID: "w2", ChatJID: chat, Sender: chat, Content: "MEET no keyword", Timestamp: now - 60})
	s.embedder.clf = &embed.Classifier{Model: "fake-model", Weights: []float64{8, -8}, Threshold: 0.5, Positives: 60}

	s.meetingScan.scanForMeetingTalk()
	if got := st.GetMeetingScanState(chat).LastMsgTS; got != now-61 {
		t.Fatalf("watermark = %d, want %d (just before the message with no vector)", got, now-61)
	}

	// Once w2 has a vector, the next tick scores it and flags the chat.
	s.embedder.pass(context.Background())
	if _, flagged := s.meetingScan.scanForMeetingTalk(); flagged != 1 {
		t.Fatalf("flagged %d chats, want 1", flagged)
	}
	if got := st.GetMeetingScanState(chat).Hits; got != 1 {
		t.Fatalf("hits = %d, want 1", got)
	}
}

func TestWatermarkWithoutClassifierMovesToEnd(t *testing.T) {
	s, st, _ := newEmbedTestServer(t)
	chat := "778@g.us"
	now := time.Now().Unix()
	st.DB.Exec(`INSERT OR IGNORE INTO chats (jid) VALUES (?)`, chat)
	mustStore(t, st, &db.Message{ID: "v1", ChatJID: chat, Sender: chat, Content: "plain", Timestamp: now - 60})
	s.meetingScan.scanForMeetingTalk()
	if got := st.GetMeetingScanState(chat).LastMsgTS; got != now-60 {
		t.Fatalf("watermark = %d, want %d", got, now-60)
	}
}

func TestEmbedSkipsHiddenTwinForm(t *testing.T) {
	s, st, _ := newEmbedTestServer(t)
	phone, lidChat := "966500000001@s.whatsapp.net", "123456789@lid"
	st.DB.Exec(`INSERT INTO contacts (jid, lid) VALUES (?, ?)`, phone, "123456789")
	// Hidden under the phone form, messages stored under the LID form.
	st.DB.Exec(`INSERT INTO hidden_chats (chat_jid, added_at) VALUES (?, 1)`, phone)
	mustStore(t, st, &db.Message{ID: "t1", ChatJID: lidChat, Sender: lidChat, Content: "private text", Timestamp: 10})

	if n, err := s.embedder.pass(context.Background()); err != nil || n != 0 {
		t.Fatalf("pass embedded %d (err %v), want 0", n, err)
	}
	// Even a direct save is refused for the twin form.
	vec := embed.EncodeVec([]float32{1, 0})
	st.SaveEmbeddings("fake-model", []db.MessageEmbedding{{MessageID: "t1", ChatJID: lidChat, Vec: vec}})
	if e, _ := st.EmbeddingCounts("fake-model", nil); e != 0 {
		t.Fatalf("%d vectors saved for a hidden twin", e)
	}

	// A vector made before the chat was hidden is removed on the next pass.
	st.DB.Exec(`INSERT INTO message_embeddings (message_id, chat_jid, model, vec) VALUES ('t1', ?, 'fake-model', ?)`, lidChat, vec)
	s.embedder.pass(context.Background())
	if e, _ := st.EmbeddingCounts("fake-model", nil); e != 0 {
		t.Fatalf("%d vectors left for a hidden twin", e)
	}

	// Hiding through HideChatAndClear removes vectors under both forms.
	other := "966500000002@s.whatsapp.net"
	st.DB.Exec(`INSERT INTO contacts (jid, lid) VALUES (?, ?)`, other, "222")
	st.DB.Exec(`INSERT INTO message_embeddings (message_id, chat_jid, model, vec) VALUES ('o1', '222@lid', 'fake-model', ?)`, vec)
	if _, err := st.HideChatAndClear(other); err != nil {
		t.Fatal(err)
	}
	if e, _ := st.EmbeddingCounts("fake-model", nil); e != 0 {
		t.Fatalf("HideChatAndClear left %d twin vectors", e)
	}
}
