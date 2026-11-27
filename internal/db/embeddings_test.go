package db_test

import (
	"fmt"
	"testing"

	"whatsapp-bridge-v2/internal/db"
)

// TestTrainingSetSamplesNegatives keeps every positive and caps negatives.
func TestTrainingSetSamplesNegatives(t *testing.T) {
	st := newTestStore(t)
	chat := "1@g.us"
	rows := []db.MessageEmbedding{}
	for i := 0; i < 40; i++ {
		rows = append(rows, db.MessageEmbedding{MessageID: fmt.Sprintf("m%d", i), ChatJID: chat, Vec: []byte{0, 0, 128, 63}})
	}
	if err := st.SaveEmbeddings("m", rows); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		st.DB.Exec(`INSERT INTO meetings (title, origin_chat_jid, origin_message_id) VALUES ('x', ?, ?)`, chat, fmt.Sprintf("m%d", i))
	}
	set, err := st.MeetingTrainingSet("m", nil, 10)
	if err != nil {
		t.Fatal(err)
	}
	pos := 0
	for _, ex := range set.Examples {
		if ex.Meeting {
			pos++
		}
	}
	if pos != 3 || len(set.Examples) != 13 || set.NegativesTotal != 37 {
		t.Fatalf("pos %d, examples %d, negatives total %d; want 3, 13, 37", pos, len(set.Examples), set.NegativesTotal)
	}
}
