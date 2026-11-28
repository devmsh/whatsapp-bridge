// Package circlecls decides which circle a task belongs to.
//
// The rule (decided by the user, 2026-11-28):
//
//  1. A task from a group chat that is a circle member belongs to that
//     circle. Its parents get it by roll-up at read time, never stored.
//  2. A task from the DM of a person who is fully in one circle belongs to
//     that circle (see db/circle_model.go).
//  3. Anything else — a shared person's DM, a chat in no circle — goes to a
//     small AI classifier. Only a sure answer (confidence >= MinConfidence)
//     sets a circle. Otherwise the task stays unclassified.
//
// A manual pin is never touched by any of this.
//
// The classifier is behind the Classifier port; the one adapter is
// claude.go (Claude haiku through the agent sidecar).
package circlecls

import (
	"context"
	"sort"
	"strings"

	"whatsapp-bridge-v2/internal/db"
)

// MinConfidence is the bar an AI answer must reach to set a circle.
const MinConfidence = 0.8

// Candidate is one circle the classifier may choose.
type Candidate struct {
	ID       int64    `json:"id"`
	Name     string   `json:"name"`
	Path     string   `json:"path"` // "OneStudio › ID8 › MoFA"
	Notes    string   `json:"notes,omitempty"`
	Keywords []string `json:"keywords,omitempty"`
}

// Input is what the classifier sees: the task, the chat, and the circles it
// may choose from.
type Input struct {
	TaskTitle string   `json:"task_title"`
	Items     []string `json:"items"`
	ChatName  string   `json:"chat_name"`
	ChatKind  string   `json:"chat_kind"` // group | dm | none
	// Shared is true when the candidates are the circles of a shared person.
	Shared     bool        `json:"shared"`
	Candidates []Candidate `json:"candidates"`
}

// Output is the classifier's answer. CircleID 0 means "none fits".
type Output struct {
	CircleID   int64   `json:"circle_id"`
	Confidence float64 `json:"confidence"`
	Reason     string  `json:"reason"`
}

// Classifier is the port. One adapter: Claude (claude.go).
type Classifier interface {
	Name() string
	Classify(ctx context.Context, in Input) (Output, error)
}

// Rules a decision can end with.
const (
	RuleChat     = "chat"     // the group chat is in a circle
	RulePerson   = "person"   // the DM person is fully in a circle
	RuleAsk      = "ask"      // nothing sure: the classifier must decide
	RuleAI       = "ai"       // the classifier was sure
	RuleAILow    = "ai_low"   // the classifier chose a circle but was not sure
	RuleAINone   = "ai_none"  // the classifier said no circle fits
	RuleExcluded = "excluded" // hidden, archived or deleted chat: no AI
	RuleError    = "error"    // the classifier failed
)

// Decision is what the rule says for one task.
type Decision struct {
	TaskID int64               `json:"task_id"`
	Rule   string              `json:"rule"`
	Links  []db.TaskCircleLink `json:"links"`
	Input  *Input              `json:"input,omitempty"`
	Answer *Output             `json:"answer,omitempty"`
	Err    string              `json:"error,omitempty"`
}

// Decide runs the sure rules (1 and 2) for a task. When they say nothing it
// returns RuleAsk with the classifier input ready, or RuleExcluded when the
// chat must never reach the AI.
func Decide(store *db.Store, m *db.CircleModel, t *db.Task) Decision {
	d := Decision{TaskID: t.ID, Links: []db.TaskCircleLink{}}
	origin := t.OriginChatJID
	kind := "none"
	var person *db.Person
	switch {
	case strings.HasSuffix(origin, "@g.us"):
		kind = "group"
		var ids []int64
		if rows, err := store.DB.Query(`SELECT circle_id FROM circle_members
			WHERE member_type = 'group' AND member_ref = ?`, origin); err == nil {
			for rows.Next() {
				var id int64
				// An archived circle takes no new task.
				if rows.Scan(&id) == nil && !m.Archived(id) {
					ids = append(ids, id)
				}
			}
			rows.Close()
		}
		if ids = m.Collapse(ids); len(ids) > 0 {
			d.Rule = RuleChat
			for _, id := range ids {
				d.Links = append(d.Links, db.TaskCircleLink{CircleID: id, Source: db.LinkChat, Confidence: 1})
			}
			return d
		}
	case origin != "":
		kind = "dm"
		person = m.Person(origin)
		if person != nil && len(person.Home) > 0 {
			d.Rule = RulePerson
			for _, id := range person.Home {
				d.Links = append(d.Links, db.TaskCircleLink{CircleID: id, Source: db.LinkPerson, Confidence: 1})
			}
			return d
		}
	}

	if origin != "" && excluded(store, origin) {
		d.Rule = RuleExcluded
		return d
	}

	in := &Input{TaskTitle: t.Title, Items: t.Items, ChatName: t.ChatName, ChatKind: kind}
	if in.Items == nil {
		in.Items = []string{}
	}
	ids := []int64{}
	if person != nil && len(person.Computed) >= 2 {
		in.Shared = true
		ids = person.Computed
	} else {
		for id := range m.Circles {
			if !m.Archived(id) {
				ids = append(ids, id)
			}
		}
	}
	in.Candidates = candidates(m, ids)
	d.Rule = RuleAsk
	d.Input = in
	return d
}

func excluded(store *db.Store, jid string) bool {
	if store.IsChatExcludedFromAI(jid) {
		return true
	}
	for _, f := range store.ChatTwinForms(jid) {
		if store.IsChatExcludedFromAI(f) {
			return true
		}
	}
	return false
}

func candidates(m *db.CircleModel, ids []int64) []Candidate {
	out := []Candidate{}
	for _, id := range ids {
		c, ok := m.Circles[id]
		if !ok {
			continue
		}
		notes := strings.TrimSpace(c.Notes)
		if r := []rune(notes); len(r) > 300 {
			notes = string(r[:300]) + "…"
		}
		out = append(out, Candidate{ID: id, Name: c.Name, Path: m.PathName(id), Notes: notes, Keywords: c.Keywords})
	}
	// Stable order: by path, so the prompt is the same each run.
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out
}

// Ask asks the classifier for a RuleAsk decision and applies the bar. Any
// other decision is left as it is.
func Ask(ctx context.Context, cls Classifier, d *Decision) {
	if d.Rule != RuleAsk || cls == nil || d.Input == nil {
		return
	}
	out, err := cls.Classify(ctx, *d.Input)
	if err != nil {
		d.Rule = RuleError
		d.Err = err.Error()
		return
	}
	d.Answer = &out
	valid := false
	for _, c := range d.Input.Candidates {
		if c.ID == out.CircleID {
			valid = true
		}
	}
	switch {
	case out.CircleID == 0 || !valid:
		d.Rule = RuleAINone
	case out.Confidence < MinConfidence:
		d.Rule = RuleAILow
	default:
		d.Rule = RuleAI
		d.Links = []db.TaskCircleLink{{CircleID: out.CircleID, Source: db.LinkAI, Confidence: out.Confidence}}
	}
}

// Tag decides a task's circles (asking cls when the sure rules say nothing
// and cls is not nil) and stores them. Manual links are kept. When the
// classifier is not asked or fails, the computed links are still cleared:
// the task is then unclassified.
func Tag(ctx context.Context, store *db.Store, cls Classifier, taskID int64) (Decision, error) {
	t, err := store.GetTask(taskID)
	if err != nil || t == nil {
		return Decision{TaskID: taskID}, err
	}
	m, err := store.LoadCircleModel()
	if err != nil {
		return Decision{TaskID: taskID}, err
	}
	d := Decide(store, m, t)
	Ask(ctx, cls, &d)
	if d.Rule == RuleError {
		// Keep what is there; a failed call is not an answer.
		return d, nil
	}
	return d, db.SetTaskCircleLinks(store.DB, taskID, d.Links)
}
