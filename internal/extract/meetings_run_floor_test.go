package extract

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"whatsapp-bridge-v2/internal/db"
)

// noCallFinder fails the test if the model is asked anything.
type noCallFinder struct{ t *testing.T }

func (f noCallFinder) Name() string { return "no-call" }
func (f noCallFinder) FindMeetings(ctx context.Context, in MeetingInput) (MeetingOutput, error) {
	f.t.Fatal("the model must not be called when nothing is left to read")
	return MeetingOutput{}, nil
}

// TestRunMeetingsReportsFloorAsRead: a chat whose only messages are older
// than the first-look floor must still move its watermark, or the scanner
// picks it again on every tick and reads nothing each time.
func TestRunMeetingsReportsFloorAsRead(t *testing.T) {
	st, err := db.NewStore(filepath.Join(t.TempDir(), "floor.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })

	chat := "111@s.whatsapp.net"
	now := time.Now().Unix()
	old := now - 30*24*3600
	if err := st.StoreMessage(&db.Message{ID: "old1", ChatJID: chat, Content: "نجتمع الخميس", Timestamp: old}); err != nil {
		t.Fatal(err)
	}
	st.AdvanceMeetingScan(chat, old-100, "", 0)

	res, err := RunMeetings(context.Background(),
		MeetingDeps{Store: st, Finder: noCallFinder{t}, Loc: time.UTC},
		RunSpec{ChatJID: chat}, nil)
	if err != nil {
		t.Fatalf("RunMeetings: %v", err)
	}
	floor := now - FirstLook
	if res.LastMsgTS < floor-5 || res.LastMsgTS > floor+5 {
		t.Fatalf("LastMsgTS = %d, want the floor %d", res.LastMsgTS, floor)
	}
}
