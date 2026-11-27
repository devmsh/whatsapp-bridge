package extract_test

import (
	"testing"

	"whatsapp-bridge-v2/internal/extract"
)

// TestDirectionInAGroup — in a group, work is on me only when it is aimed at
// me: a mention, a reply to my message, or my full name.
func TestDirectionInAGroup(t *testing.T) {
	st := newStore(t)
	seedPeople(t, st, "team@g.us")
	me := extract.LoadSelf(st)
	if !me.Is(meJID) {
		t.Fatalf("LoadSelf did not read the own JID")
	}

	mine := extract.Line{MessageID: "M0", FromMe: true, Text: "شو وضع الملف"}
	lines := []extract.Line{mine}
	cases := []struct {
		name string
		l    extract.Line
		want string
	}{
		{"mention of me", extract.Line{SenderJID: saraJID, Text: "@Mohammed راجع الملف لو سمحت",
			Mentions: []string{meJID}}, extract.DirOnMe},
		{"reply to me", extract.Line{SenderJID: saraJID, Text: "راجع الملف قبل الاحد", ReplyTo: "M0"},
			extract.DirOnMe},
		{"full name", extract.Line{SenderJID: saraJID, Text: "Mohammed Shurrab يراجع الملف"},
			extract.DirOnMe},
		{"two words of my name, with a comma", extract.Line{SenderJID: saraJID,
			Text: "يا Mohammed Shurrab، جهز العقد"}, extract.DirOnMe},
		// "محمد، جهز العقد" to another Mohammed: a first name is not me.
		{"first name only", extract.Line{SenderJID: saraJID, Text: "Mohammed، جهز العقد لو سمحت"}, ""},
		{"to someone else", extract.Line{SenderJID: saraJID, Text: "@Sami راجع الملف",
			Mentions: []string{samiJID}}, ""},
		{"their own promise", extract.Line{SenderJID: saraJID, Text: "انا هعملها بكرة",
			Mentions: []string{meJID}}, ""},
		{"from me", extract.Line{FromMe: true, Text: "@Sara جهزي العقد", Mentions: []string{saraJID}},
			extract.DirAskedByMe},
		{"my promise", extract.Line{FromMe: true, Text: "انا هعملها بكرة"}, extract.DirOnMe},
	}
	// The model's "on me" cannot turn my request to Sara into my own work.
	toSara := extract.Line{FromMe: true, Text: "@Sara جهزي العقد", Mentions: []string{saraJID}}
	if got := extract.Direction(toSara, lines, me, true, extract.DirOnMe, nil); got != extract.DirAskedByMe {
		t.Errorf("my request to Sara: got %q want asked_by_me", got)
	}
	for _, tc := range cases {
		if got := extract.Direction(tc.l, lines, me, true, "", nil); got != tc.want {
			t.Errorf("%s: got %q want %q", tc.name, got, tc.want)
		}
	}
}

// TestDirectionOneWordName — when my own name is one word, the name rule is
// off: only a mention or a reply to me makes group work mine.
func TestDirectionOneWordName(t *testing.T) {
	st := newStore(t)
	seedPeople(t, st, "team@g.us")
	st.PutSyncState("intro_own_name", "Mohammed")
	me := extract.LoadSelf(st)

	byName := extract.Line{SenderJID: saraJID, Text: "Mohammed جهز العقد قبل الخميس"}
	if got := extract.Direction(byName, nil, me, true, extract.DirOnMe, nil); got != "" {
		t.Errorf("a one-word name must not count, got %q", got)
	}
	byMention := extract.Line{SenderJID: saraJID, Text: "@Mohammed جهز العقد قبل الخميس",
		Mentions: []string{meJID}}
	if got := extract.Direction(byMention, nil, me, true, "", nil); got != extract.DirOnMe {
		t.Errorf("a mention of me still counts, got %q", got)
	}
}
