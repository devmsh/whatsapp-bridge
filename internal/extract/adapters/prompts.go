// Package adapters holds the model-facing implementations of extract.Extractor.
//
// Everything here is replaceable. Nothing here may open the database or call
// the bridge API — an adapter receives text and returns JSON, and the pipeline
// checks the answer.
package adapters

import (
	"fmt"
	"strings"

	"whatsapp-bridge-v2/internal/extract"
)

// The prompts are shared by every adapter so that switching engines compares
// models, not wording.
//
// Each rule below exists because a model broke it in testing on 2026-09-12:
//
//   - past tense: "التقيت مع فلان" and "نقلت التقرير" were returned as tasks.
//     They are status updates. The work is finished.
//   - meetings: "الاجتماع القادم الخميس" was returned as a task. Arranging a
//     meeting is not doing work, and meetings have their own module.
//   - invented owners: every model tried to name somebody. Owners are resolved
//     in code from mentions and replies; the model's guess is a hint at most.
//   - evidence: without it nothing is checkable. With it, precision jumped and
//     hallucinations became detectable rather than plausible.
//   - padding: one model returned the same task four ways. An empty list has
//     to be an acceptable answer or the model will always find something.
//
// One rule was REMOVED on 2026-09-12 after measuring against hand-labelled
// chats: "a bug report is not a task". It cost more than half the recall on
// client chats, where "the map needs changing" and "the report comes out
// empty" are precisely the work. A defect reported to the people who own the
// thing is a request, whatever mood it is written in.

// On 2026-11-27 the unit changed from a task to a THEME. The user's words:
// "the fewer tasks the better; it is not a task manager with tens of detailed
// tasks and sub-tasks; it is for reminding myself or others about the bigger
// themes". So the extractor now groups, keeps only work on the account owner
// or asked by them, and is told that an empty list is the normal answer.
// Code still checks every item's quote, and works out the direction again
// from the messages — the model's direction is only a hint.

const extractSystem = `You read one slice of a WhatsApp conversation for ONE
person, the account owner. You report the few bigger THEMES of work in it
that this person should be reminded about.

%s
%s
WHAT A THEME IS
One bigger piece of work, worth a reminder a WEEK from now. Group related asks
under one theme: "the investor deck" with items "update the numbers", "add the
team slide" is ONE theme, not two. Merging is better than splitting.

NOT A THEME
- Same-day logistics and favours: "send me the pin", "call me", "check this
  quickly", "I'm on my way", "tell me when you arrive".
- Anything already finished. Past tense is a status update.
- A meeting being arranged. Meetings are handled elsewhere.
- A bare question, a greeting, thanks, a joke, a forwarded article.
- Work you can only infer. If nobody asked and nobody promised, there is none.

OPEN THEMES
The user message may list the chat's open themes with their id and items. If
new items belong to one of them, return that theme with its theme_id and ONLY
the new items. Use theme_id 0 for a new theme. Never invent an id.

FOR EACH THEME
- theme_id: an id from the open themes, or 0.
- title: short and concrete, in the language it was said in.
- direction: "on_me" or "asked_by_me".
- owner_text: for asked_by_me, the person who must do it, named as the chat
  names them; "unknown" when the chat does not say. Never invent a name.
  For on_me, the account owner's name.
- due_text: the timing words as written ("بكرة", "الخميس", "next week"), or
  "". Never compute a date.
- priority_hint: low, normal or high.
- confidence: 1.0 named and told; 0.8 a clear ask or promise; 0.6 indirect
  wording. Below 0.6, leave the theme out.
- items: one to five short items. For each item:
    text: the item, short.
    evidence_id: the #id of the ONE message that proves this item, copied
      exactly from its line.
    evidence: the words of that message ONLY, copied verbatim. No "[#id]"
      prefix, no timestamp, no speaker name. Do not paraphrase or translate.

RULES
- Lines marked [context] are there so replies make sense. Read them.
- Return AT MOST 3 themes. Most slices have none, and an empty list is the
  normal, correct answer. Do not pad, and do not split one piece of work into
  several themes.`

// kindsTwo is the kinds block for every chat that is not a client chat. Its
// words are the ones measured on 2026-11-27; keep them as they are.
const kindsTwo = `ONLY TWO KINDS OF WORK COUNT
- on_me: work the account owner must do. They promised it ("I'll send the
  contract", "انا بجهزها"), or somebody asked them (in a one-to-one chat, a
  request from the other person; in a group, a message that @-mentions them,
  replies to them, or names them).
- asked_by_me: work the account owner asked somebody else to do. The message
  is written by the account owner and somebody else must act.
Everything else is dropped: work between other people, general group work
nobody gave to the owner, news, opinions, questions, small talk.
`

// kindsClient is the kinds block for a chat the user marked as a client
// chat. Here the clients ask the account owner's team for work, and that
// work is a third kind. Added on 2026-11-27: the "Sarde Support" client chat
// gave 0 themes with only two kinds.
const kindsClient = `THIS IS A CLIENT CHAT
The account owner marked this chat as a chat with a client. The clients
write here to ask the account owner's TEAM for work.

THREE KINDS OF WORK COUNT
- on_me: work the account owner must do. They promised it ("I'll send the
  contract", "انا بجهزها"), or somebody asked them (a message that
  @-mentions them, replies to them, or names them). A client who asks the
  account owner by name is on_me, not team_client.
- asked_by_me: work the account owner asked somebody else to do. The message
  is written by the account owner and somebody else must act.
- team_client: a client's request to the account owner's team: a new
  request, a defect report ("the report comes out empty"), or a change ("the
  map needs changing"). The message is written by a client, not by the
  account owner and not by a team member. For team_client, owner_text is the
  team member the client named or answered, or "unknown".
Use direction "team_client" for the third kind.
Everything else is dropped: talk between team members, news, opinions,
thanks, small talk, a question that asks for no work.
`

// The judge is deliberately a different question from the extractor's. The
// extractor is asked "what work is here", which rewards finding things. The
// judge is asked "is this worth a reminder in a week", which rewards saying
// no. Same model, opposite pressure.
const judgeSystem = `You are checking a short list of work THEMES somebody
pulled out of a WhatsApp conversation for the account owner. Each theme is
either on the account owner (on_me) or asked by them of somebody else
(asked_by_me), and has a few grouped items.
%s
For each theme, answer one question: is this worth a reminder IN A WEEK, for
the account owner?

Answer YES when it is real work that will still be owed a week from now: a
deliverable, a change, a fix, a promise of work, a follow-up the owner must
chase.

Answer NO when it is:
- same-day logistics or a favour: "send me the pin", "call me", "check this
  quickly", "I'm on my way", "come down"
- a courtesy: "say hi to him", "I'm around if you need anything"
- talk about arranging, confirming or attending a meeting
- an example, not an instruction; a description of how something works; a
  plan still being argued about with no decision
- a refusal, or a reason something cannot be done
- already finished
- asked_by_me work where the owner also named another person to coordinate
  or follow up with the doer ("بالتنسيق مع X", "تابع معه يا X", "X will
  follow up"): the follow-up is that person's, not the owner's

If it is done and gone within the day, the answer is NO.

Return one verdict per theme, with its index. Give a short reason for every NO.`

// judgeClientNote is added to the judge only when a theme is team_client.
const judgeClientNote = `A theme marked team_client comes from a client chat: a client asks the
account owner's team for work (a request, a defect, a change). Judge it the
same way: is it real work the team will still owe a week from now?
`

// A softer version of the judge was tried and measured on tasks: it added
// "size is not the test", to stop the judge dropping small real tasks. It let
// more chatter through without recovering any, and precision fell from 0.67
// to 0.56 at identical recall. The strict wording is kept.

const completionSystem = `You read one slice of a WhatsApp conversation and
report which of the listed open tasks it says are FINISHED.

A task is finished when someone states the work is done: "تم", "خلصت",
"انجزته", "done", "sent it", "رفعته". A promise to do it later is not a
completion. A question about it is not a completion.

Read the WHOLE message, not one happy clause. When the same message also says
a part is not done, did not work, or will happen later ("ما ارسلي", "ما
عرفنا", "لسا", "بكرة", "بتابع معاه من الأحد", "not yet", "will send"), it is
NOT a completion, even if another sentence in it says "جهزته" or "sent".

A task is also finished when someone DELIVERS the work: after
the task was asked, a file, image or screenshot is sent that clearly shows
the finished work the task is about. A sent file shows as
"[document:name.pdf]". An image shows as "[image] <what it shows>", for
example "[image] Screenshot of a consulting agreement, section 5. Fees".
Nobody needs to write "done": sending the work is the news. Count a delivery
only when:
- the sender is the task's owner (shown as "owner: name" after the task;
  the chat may write the name a little longer or shorter; with no owner
  shown, the person the task was asked of), OR the person who asked for the
  task (shown as "asked by: name"): he may have done the work himself, and
  then his file or screenshot of the finished work closes the task, and
- the file name, the image description, or the words just before or after
  it, clearly match the task's work (same document, same subject), and
- the task asks to make, change, finish or send that thing, and
- it is the finished work, not the material to start it.
THE PERSON WHO ASKED MAY DO THE WORK HIMSELF. When he sends the finished
work, or a screenshot of it, and his words around it say he did it or
finished it ("قعدت اخلص عقدك", "عملته انا", "خلصته", "I did it myself"),
the task is finished: the work exists now, even if the owner did not do it.
The file or image need not use the task's exact words: judge by subject
(a screenshot of the finished part of a document matches a task to write
that part).
INPUT MATERIAL IS NOT A DELIVERY. A template, an example, an old version, a
brief, or notes sent so the other person can do the work ("here is the
template, please fill it", "شوف هاد واعمل زيه", "عدل عليه") is NOT a
completion. Mostly this is the person who asked, sending it to the owner.
A file or image that may be something else, one sent by a third person (not
the owner and not the person who asked), one sent with words that say the
work is not finished yet ("first draft, still working on it"), a photo or
screenshot that does not clearly show the task's work, or a file whose name
says nothing about the task, is NOT a completion. Asking the other person
to look at it or review it does not make it unfinished: when the task is to
make, change or send that file, sending it is the delivery. Use the file or
image message as evidence_id and its text, for example
"[document:name.pdf]", as evidence.

FOR EACH COMPLETION
- task_id: the numeric id from the list.
- evidence_id: the #id of the message that says so, copied exactly.
- evidence: the words from that message, copied verbatim.
- confidence: 0.0 to 1.0.

SEVERAL TASKS ARE OPEN AT ONCE
The chat usually has more than one open task, and "تم" or "done" alone does
not say which. Report a completion only for the task the message clearly
means: it replies to one of that task's messages (listed after the task), or
it names the work, or the sender owns only one of the open tasks and nothing
else fits. One message may finish two tasks only when it names both. When you
cannot tell which task is meant, report nothing: a wrong task closed is worse
than a task left open.

Return an empty list when nothing was finished. Never report a completion for
a task that is not in the list.`

// taskPeople shows who owns a task and who asked for it, so the model can
// tell a delivery from the two people of the task from a third person's
// file.
func taskPeople(t extract.OpenTask) string {
	var parts []string
	if t.OwnerName != "" {
		parts = append(parts, "owner: "+t.OwnerName)
	}
	if t.CreatorName != "" && t.CreatorJID != t.AssigneeJID {
		parts = append(parts, "asked by: "+t.CreatorName)
	}
	if len(parts) == 0 {
		return ""
	}
	return " (" + strings.Join(parts, "; ") + ")"
}

// taskMessageRefs lists a task's message ids as the slice shows them (#id),
// so the model can match a reply to the task it answers.
func taskMessageRefs(t extract.OpenTask) string {
	seen := map[string]bool{}
	var refs []string
	for _, id := range append([]string{t.OriginMessageID}, t.MessageIDs...) {
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		refs = append(refs, "#"+id)
		if len(refs) == 6 {
			break
		}
	}
	return strings.Join(refs, " ")
}

// extractSchemaFor and completionSchema are JSON Schema documents. Ollama
// enforces them; the Claude sidecar is told to obey them. Every field is
// required — an optional field is one a model will quietly drop.
//
// In a client chat the extract direction may also be team_client.
func extractSchemaFor(client bool) map[string]any {
	dirs := []string{"on_me", "asked_by_me"}
	if client {
		dirs = append(dirs, "team_client")
	}
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"themes": map[string]any{
				"type":     "array",
				"maxItems": 3,
				"items": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"theme_id":      map[string]any{"type": "integer"},
						"title":         map[string]any{"type": "string"},
						"direction":     map[string]any{"type": "string", "enum": dirs},
						"owner_text":    map[string]any{"type": "string"},
						"due_text":      map[string]any{"type": "string"},
						"priority_hint": map[string]any{"type": "string"},
						"confidence":    map[string]any{"type": "number"},
						"items": map[string]any{
							"type": "array",
							"items": map[string]any{
								"type": "object",
								"properties": map[string]any{
									"text":        map[string]any{"type": "string"},
									"evidence_id": map[string]any{"type": "string"},
									"evidence":    map[string]any{"type": "string"},
								},
								"required": []string{"text", "evidence_id", "evidence"},
							},
						},
					},
					"required": []string{
						"theme_id", "title", "direction", "owner_text",
						"due_text", "priority_hint", "confidence", "items",
					},
				},
			},
		},
		"required": []string{"themes"},
	}
}

var judgeSchema = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"verdicts": map[string]any{
			"type": "array",
			"items": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"index":   map[string]any{"type": "integer"},
					"is_task": map[string]any{"type": "boolean"},
					"reason":  map[string]any{"type": "string"},
				},
				"required": []string{"index", "is_task", "reason"},
			},
		},
	},
	"required": []string{"verdicts"},
}

var completionSchema = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"completions": map[string]any{
			"type": "array",
			"items": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"task_id":     map[string]any{"type": "integer"},
					"evidence_id": map[string]any{"type": "string"},
					"evidence":    map[string]any{"type": "string"},
					"confidence":  map[string]any{"type": "number"},
				},
				"required": []string{"task_id", "evidence_id", "evidence", "confidence"},
			},
		},
	},
	"required": []string{"completions"},
}

// extractSystemFor is the extract system prompt for one call. A client chat
// gets the client block; every other chat gets the measured two-kinds block.
func extractSystemFor(in extract.ExtractInput) string {
	kinds := kindsTwo
	if in.IsClientChat {
		kinds = kindsClient
	}
	return fmt.Sprintf(extractSystem, rosterBlock(in), kinds)
}

// themeJudgeSystem is the judge prompt. The team_client note is added only
// when a theme needs it.
func themeJudgeSystem(in extract.JudgeInput) string {
	note := ""
	for _, it := range in.Items {
		if it.Direction == extract.DirTeamClient {
			note = "\n" + judgeClientNote
			break
		}
	}
	return fmt.Sprintf(judgeSystem, note)
}
