package extract

import (
	"strings"

	"whatsapp-bridge-v2/internal/db"
)

// Who the work is for, checked in code.
//
// The user wants only two kinds of work: work ON ME (I promised it, or someone
// asked me) and work ASKED BY ME (I asked someone else). The model is asked for
// a direction too, but it is only a hint. The answer here comes from facts in
// the data: messages.is_from_me, the mentions, and the reply target.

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
	ownerText string, fromMe func(msgID string) bool) string {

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
	if namesMe(text, ownerText, me.Name) {
		return DirOnMe
	}
	return ""
}

// namesMe says the message names the account owner.
//
// The full name is enough. A first name alone is not — "محمد" is in half the
// messages of any group — so it counts only when the model also said the
// owner is me.
func namesMe(text, ownerText, ownName string) bool {
	name := normalise(ownName)
	if name == "" || name == "me" {
		return false
	}
	if strings.Contains(text, name) {
		return true
	}
	if matchRoster(ownerText, []RosterPerson{{Name: ownName}}) == nil {
		return false
	}
	for _, w := range strings.Fields(name) {
		if len([]rune(w)) >= 3 && strings.Contains(text, w) {
			return true
		}
	}
	return false
}

// aimedAtOther says a message mentions somebody who is not me.
func aimedAtOther(l Line, me Self) bool {
	for _, m := range l.Mentions {
		if !me.Is(m) {
			return true
		}
	}
	return false
}
