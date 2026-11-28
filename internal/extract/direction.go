package extract

import (
	"strings"
	"unicode"

	"whatsapp-bridge-v2/internal/db"
)

// Who the work is for, checked in code.
//
// The user wants two kinds of work everywhere: work ON ME (I promised it, or
// someone asked me) and work ASKED BY ME (I asked someone else). In a chat
// marked as a client chat there is a third kind, TEAM_CLIENT: a client's
// request to my team. The model is asked for a direction too, but it is only
// a hint. The answer here comes from facts in the data: messages.is_from_me,
// the mentions, the reply target, and the client chat mark.

// Self is the account owner, in every form their identity takes.
type Self struct {
	// JID is the phone form, the one tasks store as assignee.
	JID string
	// digits holds the user part of every known form: the phone number and
	// the LID twin. A mention or a sender is "me" when its digits are here.
	digits map[string]bool
	// Name is the owner's own display name (intro_own_name).
	Name string
}

// LoadSelf reads the account owner's identity from the store.
func LoadSelf(store *db.Store) Self {
	s := Self{digits: map[string]bool{}}
	s.JID, _, _ = store.GetSyncState(db.OwnJIDKey)
	s.Name, _, _ = store.GetSyncState("intro_own_name")
	if s.JID == "" {
		return s
	}
	s.digits[partyDigits(s.JID)] = true
	// The LID twin lives in the contacts table, as bare digits or "<n>@lid".
	var lid string
	store.DB.QueryRow(`SELECT COALESCE(lid,'') FROM contacts
		WHERE jid = ? OR phone = ? LIMIT 1`, s.JID, partyDigits(s.JID)).Scan(&lid)
	if d := partyDigits(lid); d != "" {
		s.digits[d] = true
	}
	return s
}

// Is says whether a JID (any form) is the account owner.
func (s Self) Is(jid string) bool {
	if jid == "" || len(s.digits) == 0 {
		return false
	}
	return s.digits[partyDigits(jid)]
}

// Direction works out, from one evidence message, whether the work is on me,
// asked by me, or neither ("").
//
// modelDir is the model's hint. It is used only where the facts allow both
// answers: a message I wrote can be my own plan ("I must prepare the deck") or
// a request to someone else, and nothing in the data tells them apart.
//
// fromMe is the reply-target lookup, for a reply whose target is not in the
// chunk. It may be nil.
func Direction(l Line, lines []Line, me Self, isGroup bool, modelDir string,
	fromMe func(msgID string) bool) string {
	return DirectionIn(l, lines, me, isGroup, false, modelDir, fromMe)
}

// DirectionIn is Direction for a chat that may be a client chat.
//
// The rules for on_me and asked_by_me always win: a client who mentions me
// asks ME. Only when neither applies, in a client chat, a message from
// somebody else that the model calls team_client is kept as team_client: a
// client's request, defect or change for my team. A promise by somebody else
// is still their own work, and is dropped.
func DirectionIn(l Line, lines []Line, me Self, isGroup, isClient bool, modelDir string,
	fromMe func(msgID string) bool) string {

	dir := direction(l, lines, me, isGroup, modelDir, fromMe)
	if dir != "" || !isClient || modelDir != DirTeamClient {
		return dir
	}
	if l.FromMe || me.Is(l.SenderJID) || looksLikeCommitment(normalise(l.Text)) {
		return ""
	}
	return DirTeamClient
}

func direction(l Line, lines []Line, me Self, isGroup bool, modelDir string,
	fromMe func(msgID string) bool) string {

	text := normalise(l.Text)

	if l.FromMe || me.Is(l.SenderJID) {
		if looksLikeCommitment(text) {
			return DirOnMe
		}
		// The model's "on me" is believed only when the message is not aimed
		// at somebody else: "@Sara جهزي العقد" is my request to Sara.
		if modelDir == DirOnMe && !aimedAtOther(l, me) {
			return DirOnMe
		}
		return DirAskedByMe
	}

	// Somebody else wrote it. Their own promise is their work, not mine.
	if looksLikeCommitment(text) {
		return ""
	}

	// In a one-to-one chat, a request from the other person is a request to me.
	if !isGroup {
		return DirOnMe
	}

	// In a group it must be aimed at me: a mention, a reply to my message, or
	// my name in the words.
	for _, m := range l.Mentions {
		if me.Is(m) {
			return DirOnMe
		}
	}
	if l.ReplyTo != "" {
		for _, x := range lines {
			if x.MessageID == l.ReplyTo {
				if x.FromMe || me.Is(x.SenderJID) {
					return DirOnMe
				}
				return ""
			}
		}
		if fromMe != nil && fromMe(l.ReplyTo) {
			return DirOnMe
		}
	}
	if namesMe(text, me.Name) {
		return DirOnMe
	}
	return ""
}

// namesMe says the message text itself names the account owner.
//
// A first name alone is never enough — "محمد" is in half the messages of any
// group, and may be another Mohammed. So it needs at least two words of the
// owner's name, side by side, in the text. The model's owner_text is never
// used here: the prompt asks it to put the owner's name there for every
// on_me theme, so it proves nothing. A one-word own name turns this rule off.
func namesMe(text, ownName string) bool {
	words := strings.Fields(normalise(ownName))
	if len(words) < 2 {
		return false
	}
	// Punctuation next to a name ("Mohammed Shurrab،") must not hide it.
	clean := strings.Map(func(r rune) rune {
		if unicode.IsPunct(r) || unicode.IsSymbol(r) {
			return ' '
		}
		return r
	}, text)
	padded := " " + strings.Join(strings.Fields(clean), " ") + " "
	for i := 0; i+1 < len(words); i++ {
		if strings.Contains(padded, " "+words[i]+" "+words[i+1]+" ") {
			return true
		}
	}
	return false
}

// aimedAtOther says a message mentions somebody who is not me. A partner
// ("بتابعها مع @X", I'll do it with X) does not count: the work is not
// given to them.
func aimedAtOther(l Line, me Self) bool {
	partners := PartnerMentions(l)
	for _, m := range l.Mentions {
		if me.Is(m) {
			continue
		}
		partner := false
		for _, p := range partners {
			if sameParty(p, m) {
				partner = true
			}
		}
		if !partner {
			return true
		}
	}
	return false
}
