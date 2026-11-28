package extract_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"whatsapp-bridge-v2/internal/db"
	"whatsapp-bridge-v2/internal/extract"
)

// "Maybe done": a completion the model is not sure of (0.5 to 0.8) does not
// close the task. It leaves a mark with the proof, for one click.

// screenshotAt answers like screenshotDone, with the confidence given.
func screenshotAt(conf float64) func(extract.CompletionInput) []extract.ProposedCompletion {
	return func(in extract.CompletionInput) []extract.ProposedCompletion {
		out := screenshotDone(in)
		for i := range out {
			out[i].Confidence = conf
		}
		return out
	}
}

func recheck(t *testing.T, st *db.Store, model extract.Extractor, dry bool) extract.RecheckResult {
	t.Helper()
	d := extract.Deps{Store: st, Extractor: model, Loc: riyadh(t), DryRun: dry}
	res, err := extract.RecheckCompletions(context.Background(), d, aliDM, 0)
	if err != nil {
		t.Fatalf("RecheckCompletions: %v", err)
	}
	return res
}

func TestUnsureCompletionMarksMaybeDone(t *testing.T) {
	for _, path := range []string{"recheck", "run"} {
		t.Run(path, func(t *testing.T) {
			st := newStore(t)
			seedAli(t, st)
			seedScopeDM(t, st, aliDM)
			tk := openScopeTask(t, st)
			model := &fakeModel{complete: screenshotAt(0.6)}
			if path == "recheck" {
				res := recheck(t, st, model, false)
				if len(res.Completions) != 0 || len(res.MaybeDone) != 1 {
					t.Fatalf("want 0 done and 1 maybe, got %d and %d", len(res.Completions), len(res.MaybeDone))
				}
			} else {
				res := run(t, st, model, aliDM, time.Now().Unix()-5*86400, false)
				if res.MaybeDone != 1 {
					t.Fatalf("want 1 maybe, got %d", res.MaybeDone)
				}
			}
			got, _ := st.GetTask(tk.ID)
			if got.Status == db.TaskDone {
				t.Fatal("a 0.6 completion closed the task")
			}
			if got.MaybeDone == nil || got.MaybeDone.MessageID != "IMG" || got.MaybeDone.ChatJID != aliDM {
				t.Fatalf("want a maybe-done on IMG, got %+v", got.MaybeDone)
			}
			if got.MaybeDone.TS == 0 || got.MaybeDone.Confidence != 0.6 ||
				!strings.Contains(got.MaybeDone.Evidence, "image") {
				t.Errorf("maybe-done lacks its details: %+v", got.MaybeDone)
			}
		})
	}
}

func TestSureCompletionStillCloses(t *testing.T) {
	st := newStore(t)
	seedAli(t, st)
	seedScopeDM(t, st, aliDM)
	tk := openScopeTask(t, st)
	res := recheck(t, st, &fakeModel{complete: screenshotAt(0.85)}, false)
	if len(res.Completions) != 1 || len(res.MaybeDone) != 0 {
		t.Fatalf("want 1 done and 0 maybe, got %d and %d", len(res.Completions), len(res.MaybeDone))
	}
	got, _ := st.GetTask(tk.ID)
	if got.Status != db.TaskDone || got.MaybeDone != nil {
		t.Errorf("0.85 must close with no mark: status %q, mark %+v", got.Status, got.MaybeDone)
	}
}

func TestLowCompletionIsDropped(t *testing.T) {
	st := newStore(t)
	seedAli(t, st)
	seedScopeDM(t, st, aliDM)
	tk := openScopeTask(t, st)
	res := recheck(t, st, &fakeModel{complete: screenshotAt(0.4)}, false)
	if len(res.Completions)+len(res.MaybeDone) != 0 {
		t.Fatalf("0.4 must be dropped, got %+v %+v", res.Completions, res.MaybeDone)
	}
	if got, _ := st.GetTask(tk.ID); got.MaybeDone != nil {
		t.Errorf("0.4 left a mark: %+v", got.MaybeDone)
	}
}

func TestDryRecheckWritesNoMark(t *testing.T) {
	st := newStore(t)
	seedAli(t, st)
	seedScopeDM(t, st, aliDM)
	tk := openScopeTask(t, st)
	res := recheck(t, st, &fakeModel{complete: screenshotAt(0.6)}, true)
	if len(res.MaybeDone) != 1 {
		t.Fatalf("a dry run still reports the maybe, got %d", len(res.MaybeDone))
	}
	if got, _ := st.GetTask(tk.ID); got.MaybeDone != nil {
		t.Errorf("a dry run wrote a mark: %+v", got.MaybeDone)
	}
}

func TestDismissedNeverSuggestedAgain(t *testing.T) {
	st := newStore(t)
	seedAli(t, st)
	seedScopeDM(t, st, aliDM)
	tk := openScopeTask(t, st)
	recheck(t, st, &fakeModel{complete: screenshotAt(0.6)}, false)
	if err := st.DismissMaybeDone(tk.ID); err != nil {
		t.Fatalf("DismissMaybeDone: %v", err)
	}
	if got, _ := st.GetTask(tk.ID); got.MaybeDone != nil {
		t.Fatalf("the mark stayed after No: %+v", got.MaybeDone)
	}
	// The same message, asked again in a recheck and in a run.
	res := recheck(t, st, &fakeModel{complete: screenshotAt(0.7)}, false)
	if len(res.MaybeDone) != 0 {
		t.Errorf("a dismissed message came back in a recheck: %+v", res.MaybeDone)
	}
	r := run(t, st, &fakeModel{complete: screenshotAt(0.7)}, aliDM, time.Now().Unix()-5*86400, false)
	if r.MaybeDone != 0 {
		t.Errorf("a dismissed message came back in a run: %d", r.MaybeDone)
	}
	if got, _ := st.GetTask(tk.ID); got.MaybeDone != nil || got.Status == db.TaskDone {
		t.Errorf("after No: status %q, mark %+v", got.Status, got.MaybeDone)
	}
}

func TestConfirmClosesWithCompletionLink(t *testing.T) {
	st := newStore(t)
	seedAli(t, st)
	seedScopeDM(t, st, aliDM)
	tk := openScopeTask(t, st)
	recheck(t, st, &fakeModel{complete: screenshotAt(0.6)}, false)
	if err := st.ConfirmMaybeDone(tk.ID); err != nil {
		t.Fatalf("ConfirmMaybeDone: %v", err)
	}
	got, _ := st.GetTask(tk.ID)
	if got.Status != db.TaskDone || got.MaybeDone != nil {
		t.Fatalf("after Yes: status %q, mark %+v", got.Status, got.MaybeDone)
	}
	links, _ := st.GetTaskMessages(tk.ID)
	found := false
	for _, l := range links {
		if l.Role == db.RoleCompletion && l.MessageID == "IMG" && l.ChatJID == aliDM {
			found = true
		}
	}
	if !found {
		t.Errorf("Yes must link IMG as the completion: %+v", links)
	}
	if err := st.ConfirmMaybeDone(tk.ID); err == nil {
		t.Error("a second Yes must fail: nothing is pending")
	}
}

// TestMaybeDonePointsAtTheFile: the model names the words after the
// screenshot ("بس قعدت اخلص عقدك"). The mark points at the screenshot, the
// proof the user must look at.
func TestMaybeDonePointsAtTheFile(t *testing.T) {
	st := newStore(t)
	seedAli(t, st)
	seedScopeDM(t, st, aliDM)
	tk := openScopeTask(t, st)
	words := func(in extract.CompletionInput) []extract.ProposedCompletion {
		for _, l := range in.Chunk.Lines {
			if l.MessageID == "SAY" {
				return []extract.ProposedCompletion{{TaskID: tk.ID, EvidenceID: "#SAY",
					Evidence: "بس قعدت اخلص عقدك", Confidence: 0.6}}
			}
		}
		return nil
	}
	recheck(t, st, &fakeModel{complete: words}, false)
	got, _ := st.GetTask(tk.ID)
	if got.MaybeDone == nil || got.MaybeDone.MessageID != "IMG" {
		t.Fatalf("want the mark on IMG, got %+v", got.MaybeDone)
	}
	if got.MaybeDone.Evidence != "بس قعدت اخلص عقدك" {
		t.Errorf("the words must stay the model's: %q", got.MaybeDone.Evidence)
	}
}

// TestDismissedNeverClosesLater: after No, the same proof at 0.9 does not
// close the task, in a recheck or a run.
func TestDismissedNeverClosesLater(t *testing.T) {
	st := newStore(t)
	seedAli(t, st)
	seedScopeDM(t, st, aliDM)
	tk := openScopeTask(t, st)
	recheck(t, st, &fakeModel{complete: screenshotAt(0.6)}, false)
	if err := st.DismissMaybeDone(tk.ID); err != nil {
		t.Fatal(err)
	}
	if res := recheck(t, st, &fakeModel{complete: screenshotAt(0.9)}, false); len(res.Completions) != 0 {
		t.Errorf("a dismissed message closed the task in a recheck: %+v", res.Completions)
	}
	run(t, st, &fakeModel{complete: screenshotAt(0.9)}, aliDM, time.Now().Unix()-5*86400, false)
	if got, _ := st.GetTask(tk.ID); got.Status == db.TaskDone {
		t.Error("a dismissed message closed the task in a run")
	}
}

// TestCloseRetiresOldMark: a task closed at 0.8+ after a mark, then
// reopened, shows no old mark.
func TestCloseRetiresOldMark(t *testing.T) {
	st := newStore(t)
	seedAli(t, st)
	seedScopeDM(t, st, aliDM)
	tk := openScopeTask(t, st)
	st.AddMaybeDone(tk.ID, aliDM, "SAY", 0.6, "بس قعدت اخلص عقدك")
	recheck(t, st, &fakeModel{complete: screenshotAt(0.9)}, false)
	got, _ := st.GetTask(tk.ID)
	if got.Status != db.TaskDone {
		t.Fatalf("status %q, want done", got.Status)
	}
	got.Status = db.TaskOpen
	st.UpdateTask(got)
	if again, _ := st.GetTask(tk.ID); again.MaybeDone != nil {
		t.Errorf("a reopened task shows an old mark: %+v", again.MaybeDone)
	}
}
