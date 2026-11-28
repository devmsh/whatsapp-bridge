package circlecls_test

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"whatsapp-bridge-v2/internal/circlecls"
	"whatsapp-bridge-v2/internal/db"
)

type fakeCls struct {
	out   circlecls.Output
	calls []circlecls.Input
}

func (f *fakeCls) Name() string { return "fake" }
func (f *fakeCls) Classify(_ context.Context, in circlecls.Input) (circlecls.Output, error) {
	f.calls = append(f.calls, in)
	return f.out, nil
}

const (
	me     = "966500000001@s.whatsapp.net"
	solo   = "966511111111@s.whatsapp.net" // in groups of A only
	shared = "966522222222@s.whatsapp.net" // in groups of A and B
	stray  = "966533333333@s.whatsapp.net" // in no circle
)

type fx struct {
	st   *db.Store
	a, b *db.Circle
}

func setup(t *testing.T) fx {
	t.Helper()
	st, err := db.NewStore(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	st.PutSyncState(db.OwnJIDKey, me)
	a, _ := st.CreateCircle("Alpha", "", "")
	b, _ := st.CreateCircle("Beta", "", "")
	add := func(c *db.Circle, g string, people ...string) {
		st.DB.Exec(`INSERT INTO groups (jid, name) VALUES (?, ?)`, g, "Group "+g)
		st.AddCircleMember(c.ID, db.MemberGroup, g)
		for _, p := range people {
			ph := strings.TrimSuffix(p, "@s.whatsapp.net")
			st.DB.Exec(`INSERT INTO group_participants (group_jid, jid, phone) VALUES (?,?,?)`, g, "1"+ph+"@lid", ph)
		}
	}
	add(a, "ga@g.us", solo, shared)
	add(b, "gb@g.us", shared)
	for _, j := range []string{solo, shared, stray, "ga@g.us", "nowhere@g.us"} {
		st.StoreChat(&db.Chat{JID: j, LastMessageAt: 1})
	}
	return fx{st: st, a: a, b: b}
}

func task(t *testing.T, st *db.Store, chat string) int64 {
	t.Helper()
	tk, err := st.CreateTask(&db.Task{Title: "send the report", Description: "- send the Beta report", OriginChatJID: chat})
	if err != nil {
		t.Fatal(err)
	}
	return tk.ID
}

func links(st *db.Store, id int64) map[int64]string {
	out := map[int64]string{}
	for _, l := range st.TaskCircleLinks(id) {
		out[l.CircleID] = l.Source
	}
	return out
}

func TestTaskFromGroupChat(t *testing.T) {
	f := setup(t)
	cls := &fakeCls{}
	id := task(t, f.st, "ga@g.us")
	d, err := circlecls.Tag(context.Background(), f.st, cls, id)
	if err != nil {
		t.Fatal(err)
	}
	if d.Rule != circlecls.RuleChat || links(f.st, id)[f.a.ID] != db.LinkChat || len(cls.calls) != 0 {
		t.Fatalf("rule %s links %v calls %d", d.Rule, links(f.st, id), len(cls.calls))
	}
}

func TestTaskFromFullyInDM(t *testing.T) {
	f := setup(t)
	cls := &fakeCls{}
	id := task(t, f.st, solo)
	d, _ := circlecls.Tag(context.Background(), f.st, cls, id)
	if d.Rule != circlecls.RulePerson || links(f.st, id)[f.a.ID] != db.LinkPerson || len(cls.calls) != 0 {
		t.Fatalf("rule %s links %v calls %d", d.Rule, links(f.st, id), len(cls.calls))
	}
}

func TestSharedDMGoesToClassifier(t *testing.T) {
	f := setup(t)
	cls := &fakeCls{out: circlecls.Output{CircleID: f.b.ID, Confidence: 0.9, Reason: "names Beta"}}
	id := task(t, f.st, shared)
	d, _ := circlecls.Tag(context.Background(), f.st, cls, id)
	if len(cls.calls) != 1 {
		t.Fatalf("classifier calls %d", len(cls.calls))
	}
	in := cls.calls[0]
	if !in.Shared || len(in.Candidates) != 2 || in.TaskTitle != "send the report" || len(in.Items) != 1 {
		t.Fatalf("input %+v", in)
	}
	if d.Rule != circlecls.RuleAI {
		t.Fatalf("rule %s", d.Rule)
	}
	got := f.st.TaskCircleLinks(id)
	if len(got) != 1 || got[0].CircleID != f.b.ID || got[0].Source != db.LinkAI || got[0].Confidence != 0.9 {
		t.Fatalf("links %+v", got)
	}
}

func TestLowConfidenceLeavesUnclassified(t *testing.T) {
	f := setup(t)
	cls := &fakeCls{out: circlecls.Output{CircleID: f.b.ID, Confidence: 0.6}}
	id := task(t, f.st, shared)
	f.st.DB.Exec(`INSERT INTO task_circles (task_id, circle_id, source) VALUES (?, ?, 'legacy')`, id, f.a.ID)
	d, _ := circlecls.Tag(context.Background(), f.st, cls, id)
	if d.Rule != circlecls.RuleAILow || len(links(f.st, id)) != 0 {
		t.Fatalf("rule %s links %v", d.Rule, links(f.st, id))
	}
	// An answer outside the candidates is no answer.
	cls.out = circlecls.Output{CircleID: 999, Confidence: 1}
	d, _ = circlecls.Tag(context.Background(), f.st, cls, id)
	if d.Rule != circlecls.RuleAINone || len(links(f.st, id)) != 0 {
		t.Fatalf("rule %s links %v", d.Rule, links(f.st, id))
	}
}

func TestChatInNoCircleUsesAllCircles(t *testing.T) {
	f := setup(t)
	cls := &fakeCls{out: circlecls.Output{CircleID: 0, Confidence: 0.2}}
	for _, chat := range []string{stray, "nowhere@g.us"} {
		id := task(t, f.st, chat)
		circlecls.Tag(context.Background(), f.st, cls, id)
	}
	if len(cls.calls) != 2 {
		t.Fatalf("calls %d", len(cls.calls))
	}
	for _, in := range cls.calls {
		if in.Shared || len(in.Candidates) != 2 {
			t.Fatalf("input %+v", in)
		}
	}
}

func TestManualPinKept(t *testing.T) {
	f := setup(t)
	cls := &fakeCls{out: circlecls.Output{CircleID: 0}}
	id := task(t, f.st, shared)
	f.st.AddTaskCircle(id, f.a.ID)
	circlecls.Tag(context.Background(), f.st, cls, id)
	if links(f.st, id)[f.a.ID] != db.LinkManual {
		t.Fatalf("manual pin lost: %v", links(f.st, id))
	}
}

func TestHiddenChatNeverAsksAI(t *testing.T) {
	f := setup(t)
	cls := &fakeCls{out: circlecls.Output{CircleID: f.a.ID, Confidence: 1}}
	f.st.HideChat(stray)
	id := task(t, f.st, stray)
	d, _ := circlecls.Tag(context.Background(), f.st, cls, id)
	if d.Rule != circlecls.RuleExcluded || len(cls.calls) != 0 {
		t.Fatalf("rule %s calls %d", d.Rule, len(cls.calls))
	}
}

func TestPromptNamesCandidates(t *testing.T) {
	p := circlecls.UserPrompt(circlecls.Input{TaskTitle: "x", ChatKind: "dm", ChatName: "Sami", Shared: true,
		Candidates: []circlecls.Candidate{{ID: 7, Path: "One › MoFA", Keywords: []string{"mofa"}}}})
	for _, w := range []string{"id 7: One › MoFA", "keywords: mofa", "direct chat with: Sami", "works in each"} {
		if !strings.Contains(p, w) {
			t.Fatalf("prompt misses %q:\n%s", w, p)
		}
	}
}

// An archived circle takes no new task: not by the group rule, not by the
// person rule, and it is not a classifier candidate.
func TestArchivedCircleTakesNoTask(t *testing.T) {
	f := setup(t)
	if _, err := f.st.ArchiveCircle(f.a.ID); err != nil {
		t.Fatal(err)
	}
	cls := &fakeCls{}
	id := task(t, f.st, "ga@g.us")
	d, _ := circlecls.Tag(context.Background(), f.st, cls, id)
	if d.Rule == circlecls.RuleChat || links(f.st, id)[f.a.ID] != "" {
		t.Fatalf("group rule used an archived circle: rule %s links %v", d.Rule, links(f.st, id))
	}
	if len(cls.calls) != 1 {
		t.Fatalf("classifier calls %d", len(cls.calls))
	}
	for _, c := range cls.calls[0].Candidates {
		if c.ID == f.a.ID {
			t.Fatal("archived circle offered to the classifier")
		}
	}
	// solo was fully in Alpha only: now in no circle.
	id2 := task(t, f.st, solo)
	d2, _ := circlecls.Tag(context.Background(), f.st, &fakeCls{}, id2)
	if d2.Rule == circlecls.RulePerson {
		t.Fatalf("person rule used an archived circle: %+v", d2)
	}
}
