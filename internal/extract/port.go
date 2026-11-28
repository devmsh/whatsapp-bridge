// Package extract turns a WhatsApp conversation into reviewed tasks.
//
// The split it is built on: if a step has a right answer, code does it; if a
// step needs judgement, the model does it, and code checks the answer
// afterwards. So this package owns the database, the dates, the owners and the
// duplicates, and the model is asked exactly one thing — "what work does this
// chunk of chat contain, and which message says so".
//
// The model never touches the database. It receives text and returns JSON.
// Everything with a side effect happens here.
package extract

import "context"

// RosterPerson is somebody in the conversation, as the model should see them.
//
// Kunya and HowWeMet are the user's own notes. They are the difference between
// "a number" and "أبو يمان, who Abdullah introduced about the QRT file" — and
// the model has no other way to learn either.
type RosterPerson struct {
	JID      string
	Name     string
	Kunya    string
	HowWeMet string
	IsAdmin  bool
}

// Line is one message, already enriched: voice notes carry their transcript,
// images their description, mentions their resolved names.
type Line struct {
	MessageID string
	TS        int64
	Sender    string
	SenderJID string
	// Text is what the model reads — the typed text, or the transcript, or
	// the image description, merged the same way the MCP read tools do it.
	Text string
	// FromMe is messages.is_from_me: the account owner wrote this line. It is
	// the one fact the "on me / asked by me" check is built on, so it comes
	// from the database flag, never from a name match.
	FromMe bool
	// Mentions holds the JIDs the message @-mentioned, in phone form where a
	// mapping exists. This is how an owner gets resolved without guessing.
	Mentions []string
	// Partners are the mentions written after "مع" / "with": people to
	// work with, never the owner. nil means not worked out yet.
	Partners  []string
	ReplyTo   string
	Forwarded bool
	// Context marks a line carried in only so a reply or a thread makes sense.
	// The model may read it; it may not draw a task from it.
	Context bool
	// MediaType is kept so verification can be lenient about transcripts,
	// which a model sometimes tidies up while quoting.
	MediaType string
}

// Chunk is what one model call sees.
type Chunk struct {
	ChatJID  string
	Index    int
	Lines    []Line
	Rendered string
}

// Directions. A theme is kept only when code can confirm one of these from
// the evidence messages themselves. Work between other people is dropped,
// except a client's request to the team in a client chat.
const (
	// DirOnMe is work the account owner must do: they promised it, or someone
	// asked them.
	DirOnMe = "on_me"
	// DirAskedByMe is work the account owner asked somebody else to do.
	DirAskedByMe = "asked_by_me"
	// DirTeamClient is, in a chat marked as a client chat, a client's request
	// to the account owner's team. It is never kept in any other chat.
	DirTeamClient = "team_client"
)

// ProposedTheme is the model's answer: one bigger piece of work, with a short
// list of the items it groups. One theme becomes ONE task.
//
// Every field is a claim to be checked. ThemeID must be one of the open themes
// the model was shown, Direction is only a hint (code works it out again from
// the messages), and every item's evidence must be in the named message.
type ProposedTheme struct {
	// ThemeID is an open theme to add the items to, or 0 for a new theme.
	ThemeID      int64          `json:"theme_id"`
	Title        string         `json:"title"`
	Direction    string         `json:"direction"`
	OwnerText    string         `json:"owner_text"`
	DueText      string         `json:"due_text"`
	PriorityHint string         `json:"priority_hint"`
	Confidence   float64        `json:"confidence"`
	Items        []ProposedItem `json:"items"`
}

// ProposedItem is one grouped item of a theme, with the message that proves it.
type ProposedItem struct {
	Text       string `json:"text"`
	EvidenceID string `json:"evidence_id"`
	Evidence   string `json:"evidence"`
}

// ProposedTask is ONE claim to check: a single item, with the theme's owner,
// timing and confidence copied in. Verify works on this shape, so the quote
// rules are the same for an item as they were for a task.
type ProposedTask struct {
	Title        string  `json:"title"`
	OwnerText    string  `json:"owner_text"`
	EvidenceID   string  `json:"evidence_id"`
	Evidence     string  `json:"evidence"`
	DueText      string  `json:"due_text"`
	PriorityHint string  `json:"priority_hint"`
	Confidence   float64 `json:"confidence"`
}

// OpenTheme is an open task the model may add items to, instead of making a
// second theme about the same work.
type OpenTheme struct {
	ID    int64
	Title string
	Items []string
	// ChatJID, Direction and AssigneeJID let code attach by title only to a
	// theme of the same chat, the same direction and the same owner.
	ChatJID     string
	Direction   string
	AssigneeJID string
	// LastTS is the message time of the theme's newest item (0 when not
	// known). The same title joins a theme only close to it in time.
	LastTS int64
}

// OpenTask is an existing task the model is asked to watch for completions of.
type OpenTask struct {
	ID        int64
	Title     string
	OwnerName string
	// OriginChatJID and OriginMessageID let code spot a done-reply without
	// asking the model at all.
	OriginChatJID   string
	OriginMessageID string
	// MessageIDs are the task's messages in the chat being read: where it was
	// asked, and the updates linked to it since. A reply to any of them is
	// about this task. When one message belongs to two tasks, a reply to it
	// is not enough to tell which one is done.
	MessageIDs []string
	// AssigneeJID is who must do the work; OwnerIsMe says that is me.
	// AskedAt is when the task was asked (0 when not known). Code uses them
	// to refuse a sent file that came before the ask, or from someone else.
	AssigneeJID string
	OwnerIsMe   bool
	AskedAt     int64
	// CreatorJID is who asked for the work; CreatorIsMe says that is me.
	// The person who asked may do the work himself and send it (a
	// screenshot of the finished document), so a file or image from him can
	// also be proof. CreatorName is shown to the model.
	CreatorJID  string
	CreatorName string
	CreatorIsMe bool
	// OwnerForms and CreatorForms are the bare digits of every id form of
	// the two people (phone and LID twin), so a sender in either form
	// matches. Empty means only the JID's own digits are known.
	OwnerForms   []string
	CreatorForms []string
}

// ProposedCompletion is the model saying "this message reports that task done".
type ProposedCompletion struct {
	TaskID     int64   `json:"task_id"`
	EvidenceID string  `json:"evidence_id"`
	Evidence   string  `json:"evidence"`
	Confidence float64 `json:"confidence"`
}

type ExtractInput struct {
	Chunk    Chunk
	Roster   []RosterPerson
	OwnName  string
	ChatName string
	IsGroup  bool
	// IsClientChat says the chat is marked as a client chat. Only then may
	// the model answer team_client.
	IsClientChat bool
	// OpenThemes are the chat's open themes. The model may put new items
	// under one of these ids. Code checks the id was really given.
	OpenThemes []OpenTheme
}

type ExtractOutput struct {
	Themes []ProposedTheme `json:"themes"`
}

// JudgeItem is a proposal that survived every code check, put back to the
// model for a second opinion.
//
// Why a second pass at all: five rounds of code rules moved precision from
// 0.46 to 0.51, and four different models all landed between 0.32 and 0.42.
// What they get wrong is not a pattern — it is the judgement call of whether
// "send me the pin" or "I'm around if you need anything" is work. Confidence
// does not separate it either: at a floor of 1.0 precision only reaches 0.71
// and recall falls to 0.27. Asking plainly, once, about a short list is the
// remaining lever.
//
// Since themes, one item is one theme: its title, its grouped items, and the
// direction code confirmed.
type JudgeItem struct {
	Title      string   `json:"title"`
	Evidence   string   `json:"evidence"`
	EvidenceID string   `json:"evidence_id"`
	Items      []string `json:"items"`
	Direction  string   `json:"direction"`
}

type JudgeInput struct {
	Chunk Chunk
	Items []JudgeItem
}

// JudgeVerdict answers about Items[Index]. Index rather than id, because two
// proposals can share an evidence message.
type JudgeVerdict struct {
	Index  int    `json:"index"`
	IsTask bool   `json:"is_task"`
	Reason string `json:"reason"`
}

type JudgeOutput struct {
	Verdicts []JudgeVerdict `json:"verdicts"`
}

type CompletionInput struct {
	Chunk Chunk
	Open  []OpenTask
}

type CompletionOutput struct {
	Completions []ProposedCompletion `json:"completions"`
}

// Extractor is the one volatile layer: the model itself.
//
// Plain data in, plain data out. An implementation may not open the database
// or call the bridge API — that is what keeps a model swap to one file, and
// what lets the pipeline be tested with a fake that returns fixed answers.
type Extractor interface {
	// Name identifies the engine and model for the record, e.g.
	// "ollama:qwen2.5:14b".
	Name() string
	Extract(ctx context.Context, in ExtractInput) (ExtractOutput, error)
	// Judge is the second opinion on what Extract proposed, after code has
	// checked everything code can check. One call for the whole chunk.
	Judge(ctx context.Context, in JudgeInput) (JudgeOutput, error)
	CheckCompletion(ctx context.Context, in CompletionInput) (CompletionOutput, error)
}
