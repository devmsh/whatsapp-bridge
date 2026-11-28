package extract

import (
	"strconv"
	"strings"
	"time"
	"unicode"
)

// Turning the model's hints into facts.
//
// Owners and dates are the two things every model tested got wrong, and both
// have a right answer sitting in the data. A message that says "@Sara ابعتلي
// الملف" names its owner exactly; a message sent on a Monday that says "الأحد"
// means the coming Sunday and nothing else. Neither is a matter of opinion, so
// neither is left to the model.

// OwnerSource records how an owner was found, which is worth keeping: it is
// the difference between a resolution to trust and one to review.
type OwnerSource string

const (
	OwnerFromMention OwnerSource = "mention"
	OwnerFromReply   OwnerSource = "reply"
	OwnerFromName    OwnerSource = "name"
	OwnerFromKunya   OwnerSource = "kunya"
	OwnerFromSelf    OwnerSource = "self"
	OwnerFromAnswer  OwnerSource = "answer"
	OwnerUnknown     OwnerSource = "none"
)

// ResolveOwner decides who has to do the work.
//
// The order is by reliability, not by convenience. A mention is a fact. A
// name typed by the model is a guess that happens to be checkable. Anything
// unresolved stays empty and goes to review with no owner, which is honest —
// an invented owner is worse than a missing one, because nobody double-checks
// a field that looks filled in.
func ResolveOwner(v Verified, roster []RosterPerson) (jid string, src OwnerSource) {
	line := v.Line
	text := normalise(line.Text)

	// A person named after "مع" / "with" is the one to work WITH, not the one
	// who must do the work: in "خلصي RevXai بالتنسيق مع @Alaa" the owner is
	// the person spoken to, not Alaa. Partners never become the owner.
	partners := PartnerMentions(line)
	isPartner := func(j string) bool { return inParty(partners, j) }
	doers := make([]string, 0, len(line.Mentions))
	for _, m := range line.Mentions {
		if !isPartner(m) {
			doers = append(doers, m)
		}
	}

	// 1. Somebody was @-mentioned in the very message that asks for the work.
	if len(doers) == 1 {
		return doers[0], OwnerFromMention
	}
	if len(doers) > 1 {
		// Several people mentioned: only useful if the model named one of them.
		if p := matchRoster(v.Task.OwnerText, roster); p != nil {
			for _, m := range doers {
				if m == p.JID {
					return p.JID, OwnerFromMention
				}
			}
		}
	}

	// 2. A request written as a reply is aimed at whoever it answers — unless
	// it answers YOUR OWN message. People reply to themselves constantly, to
	// add a thought to what they just said, and reading that as "you own this"
	// made the person asking for the work the person who must do it.
	if line.ReplyTo != "" && looksLikeRequest(text) {
		if jid := replyTargetJID(v, line.ReplyTo); jid != "" && !sameParty(jid, line.SenderJID) && !isPartner(jid) {
			return jid, OwnerFromReply
		}
	}

	// 2b. Somebody replied to the request with a yes ("ان شاء الله",
	// "تمام"). That person took the work.
	if jid := repliedYes(v, isPartner); jid != "" {
		return jid, OwnerFromAnswer
	}

	// 3 & 4. The model named somebody. Believe it only if the roster agrees,
	// and never when it named the partner.
	if p := matchRoster(v.Task.OwnerText, roster); p != nil && !isPartner(p.JID) {
		if strings.EqualFold(strings.TrimSpace(v.Task.OwnerText), p.Kunya) {
			return p.JID, OwnerFromKunya
		}
		return p.JID, OwnerFromName
	}

	// 4b. No reply, but the first line by someone else just after the request
	// is a short yes. Weaker than the model's named owner, so it comes after.
	if jid := quickYes(v, isPartner); jid != "" {
		return jid, OwnerFromAnswer
	}

	// 5. Somebody volunteering owns it themselves.
	if looksLikeCommitment(text) && line.SenderJID != "" {
		return line.SenderJID, OwnerFromSelf
	}

	return "", OwnerUnknown
}

// acceptWords are short yeses that take on the work just asked. Matched as
// whole words. "will do" is not here: "will" is a not-done word.
var acceptWords = []string{
	"ان شاء الله", "إن شاء الله", "انشالله", "انشاء الله", "تمام", "حاضر", "ابشر",
	"أبشر", "من عيوني", "اوكي", "اوك", "طيب", "اكيد", "أكيد", "ok", "okay", "sure",
	"on it", "noted",
}

// inParty says jid is one of the people in list, in any id form.
func inParty(list []string, jid string) bool {
	for _, p := range list {
		if sameParty(p, jid) {
			return true
		}
	}
	return false
}

// answerFrom says line l is by somebody other than the person who asked.
func answerFrom(req, l Line) bool {
	return l.SenderJID != "" && !sameParty(l.SenderJID, req.SenderJID) && !(l.FromMe && req.FromMe)
}

// repliedYes finds a reply to the request, from someone else, that is a
// short yes. A partner is skipped.
func repliedYes(v Verified, isPartner func(string) bool) string {
	req := v.Line
	if req.MessageID == "" {
		return ""
	}
	for _, l := range v.chunkLines {
		if l.ReplyTo == req.MessageID && answerFrom(req, l) && !isPartner(l.SenderJID) && isShortYes(l.Text) {
			return l.SenderJID
		}
	}
	return ""
}

// quickYes finds a short yes with no reply: only the FIRST line by someone
// else after the request, within three minutes. A partner is skipped.
func quickYes(v Verified, isPartner func(string) bool) string {
	req := v.Line
	if req.MessageID == "" {
		return ""
	}
	after := false
	for _, l := range v.chunkLines {
		if l.MessageID == req.MessageID {
			after = true
			continue
		}
		if !after || !answerFrom(req, l) {
			continue
		}
		if l.ReplyTo == "" && l.TS-req.TS <= 180 && !isPartner(l.SenderJID) && isShortYes(l.Text) {
			return l.SenderJID
		}
		return ""
	}
	return ""
}

// isShortYes says a line is only a yes, in at most four words, with no
// negation ("مش تمام", "not sure").
func isShortYes(raw string) bool {
	t := normalise(raw)
	if t == "" || strings.ContainsAny(t, "?؟") {
		return false
	}
	words := strings.FieldsFunc(t, func(r rune) bool {
		return !(unicode.IsLetter(r) || unicode.IsDigit(r) || r == '\'')
	})
	if len(words) == 0 || len(words) > 4 {
		return false
	}
	for _, w := range words {
		for _, n := range notDoneWords {
			if w == n {
				return false
			}
		}
	}
	joined := " " + strings.Join(words, " ") + " "
	for _, w := range acceptWords {
		if strings.Contains(joined, " "+normalise(w)+" ") {
			return true
		}
	}
	return false
}

// partnerWords, just before a mention, make that person a partner: the one
// to work with, not the one who must do it. "بالتنسيق مع @X", "تواصل مع
// @X", "together with @X", "cc @X".
var partnerWords = map[string]bool{
	"مع": true, "ومع": true, "with": true, "cc": true,
}

// MentionIsPartner says the mention token ("@<digits>" or "@<name>") sits
// right after a partner word in the text.
func MentionIsPartner(text, token string) bool {
	if token == "" || token == "@" {
		return false
	}
	from := 0
	for {
		i := strings.Index(text[from:], token)
		if i < 0 {
			return false
		}
		i += from
		end := i + len(token)
		// "@1574" must not match inside "@15741".
		if end < len(text) && text[end] >= '0' && text[end] <= '9' {
			from = end
			continue
		}
		words := strings.FieldsFunc(text[:i], func(r rune) bool {
			return unicode.IsSpace(r) || unicode.IsPunct(r) && r != '@'
		})
		if len(words) > 0 && partnerWords[normalise(words[len(words)-1])] {
			return true
		}
		from = end
	}
}

// PartnerMentions gives the mentioned people who are partners. FetchLines
// fills l.Partners from the raw text; for a line built another way, the
// text is read here, by "@<digits>".
func PartnerMentions(l Line) []string {
	if l.Partners != nil {
		return l.Partners
	}
	out := []string{}
	var missing []string
	for _, m := range l.Mentions {
		tok := "@" + partyDigits(m)
		switch {
		case !strings.Contains(l.Text, tok):
			missing = append(missing, m)
		case MentionIsPartner(l.Text, tok):
			out = append(out, m)
		}
	}
	// A mention stored in phone form while the text holds its LID digits:
	// with one such mention and one "@<digits>" token the text does not
	// explain, they are the same person.
	if len(missing) == 1 {
		var extra []string
		for _, f := range strings.Fields(l.Text) {
			tok := strings.TrimRightFunc(f, func(r rune) bool { return r < '0' || r > '9' })
			if len(tok) < 6 || tok[0] != '@' {
				continue
			}
			known := false
			for _, m := range l.Mentions {
				if tok == "@"+partyDigits(m) {
					known = true
				}
			}
			if !known {
				extra = append(extra, tok)
			}
		}
		if len(extra) == 1 && MentionIsPartner(l.Text, extra[0]) {
			out = append(out, missing[0])
		}
	}
	return out
}

// Hand-off phrases, matched at the start of a word on normalised text.
//
// coordPhrases name a person to work with. They count only in a clause that
// asks for work: "عملت التحديثات بالتنسيق مع المحاسب" is a report of my own
// work, not a hand-off. followPhrases say someone else will follow up, and
// count in any clause.
var coordPhrases = []string{
	"بالتنسيق مع ", "بالتعاون مع ", "والتنسيق مع ", "تنسق مع ", "تنسقي مع ", "تنسقوا مع ",
	"نسق مع ", "نسقي مع ", "نسقوا مع ", "in coordination with ", "coordinate with ",
}
var followPhrases = []string{
	"تابع معه يا", "تابع معاه يا", "تابع معها يا", "تابعي معه يا", "تابعي معاه يا",
	"هيتابع معك", "رح يتابع معك", "راح يتابع معك", "بيتابع معك", "حيتابع معك", "سيتابع معك",
	"will follow up with you", "will follow up with him", "will follow up with her",
}

// typedPerson says the first one or two words of rest name a person of the
// roster who is not me.
func typedPerson(rest string, me Self, roster []RosterPerson) bool {
	words := strings.FieldsFunc(rest, func(r rune) bool {
		return !(unicode.IsLetter(r) || unicode.IsDigit(r))
	})
	for n := 2; n >= 1; n-- {
		if len(words) < n {
			continue
		}
		if p := matchRoster(strings.Join(words[:n], " "), roster); p != nil && !me.Is(p.JID) {
			return true
		}
	}
	return false
}

// HandedOff says my request also names someone else to coordinate or follow
// up with the doer. Then the follow-up is theirs, not mine, and the request
// is not kept as asked_by_me. "بالتنسيق معي" (with me) does not match: the
// phrases need a space after "مع". "بالتنسيق مع @me" does not count either.
func HandedOff(l Line, me Self, roster []RosterPerson) bool {
	clauses := strings.FieldsFunc(normalise(l.Text), func(r rune) bool {
		return strings.ContainsRune(".،,؛;!?؟\n", r)
	})
	for _, c := range clauses {
		padded := " " + strings.TrimSpace(c) + " "
		for _, p := range followPhrases {
			if strings.Contains(padded, " "+p) {
				return true
			}
		}
		if !looksLikeRequest(c) {
			continue
		}
		for _, p := range coordPhrases {
			i := strings.Index(padded, " "+p)
			if i < 0 {
				continue
			}
			rest := strings.TrimSpace(padded[i+1+len(p):])
			if !strings.HasPrefix(rest, "@") {
				// A typed word counts only when it is a person in the chat:
				// "بالتنسيق مع العميل / المحاسب / الفريق" names no one.
				if typedPerson(rest, me, roster) {
					return true
				}
				continue
			}
			// "بالتنسيق مع @someone": that someone must not be me.
			for _, m := range PartnerMentions(l) {
				if !me.Is(m) {
					return true
				}
			}
		}
	}
	return false
}

func replyTargetJID(v Verified, replyTo string) string {
	// The chunk carries the replied-to line whenever it exists, because
	// chunking guarantees it.
	for _, l := range v.chunkLines {
		if l.MessageID == replyTo {
			return l.SenderJID
		}
	}
	return ""
}

// matchRoster finds the person the model meant. Exact name first, then kunya,
// then a shared distinctive word — "Sara" should match "Sara Haddad", but two
// letters must never match anything.
func matchRoster(ownerText string, roster []RosterPerson) *RosterPerson {
	want := normalise(ownerText)
	if want == "" || want == "unknown" {
		return nil
	}
	for i := range roster {
		if normalise(roster[i].Name) == want || normalise(roster[i].Kunya) == want {
			return &roster[i]
		}
	}
	for i := range roster {
		for _, part := range strings.Fields(normalise(roster[i].Name) + " " + normalise(roster[i].Kunya)) {
			if len([]rune(part)) < 3 {
				continue
			}
			for _, w := range strings.Fields(want) {
				if w == part {
					return &roster[i]
				}
			}
		}
	}
	return nil
}

// Volunteering, in the forms people actually use.
//
// "علي" was in this list and had to come out: it is three letters that sit
// inside "عليه", "عليك" and the name Ali, so a message saying "نشتغل عليه"
// was read as somebody taking the job. A commitment phrase has to be long
// enough to mean only one thing.
var commitmentWords = []string{
	"انا هعملها", "انا بعملها", "بعملها", "هعملها", "هعمله", "بجهزها", "بجهزه",
	"هبعتلك", "بعتلك", "برسلها", "هرسلها", "انا عليها", "i'll", "i will",
	"on it", "will do",
}

func looksLikeRequest(text string) bool {
	for _, w := range requestWords {
		if strings.Contains(text, w) {
			return true
		}
	}
	return false
}

func looksLikeCommitment(text string) bool {
	for _, w := range commitmentWords {
		if strings.Contains(text, w) {
			return true
		}
	}
	return false
}

// ResolveDue turns the words people actually use into a timestamp.
//
// This is code and not the model because the model gets it wrong in a way
// nobody notices: asked on Monday 7 September what date "الأحد" is, it
// answered Monday the 14th. The message's own timestamp settles it.
//
// Returns 0 when the phrase means nothing certain. An absent due date is fine;
// a confidently wrong one is not.
func ResolveDue(dueText string, sentAt int64, loc *time.Location) int64 {
	t := normalise(dueText)
	if t == "" || sentAt == 0 {
		return 0
	}
	if loc == nil {
		loc = time.UTC
	}
	sent := time.Unix(sentAt, 0).In(loc)
	day := func(d time.Time) int64 {
		// End of the working day, rather than midnight, which reads as the day
		// before in every list.
		return time.Date(d.Year(), d.Month(), d.Day(), 18, 0, 0, 0, loc).Unix()
	}

	switch {
	case containsAny(t, "اليوم", "today", "النهاردة"):
		return day(sent)
	case containsAny(t, "بكرة", "بكره", "غدا", "غدآ", "tomorrow"):
		return day(sent.AddDate(0, 0, 1))
	case containsAny(t, "بعد بكرة", "بعد بكره", "day after tomorrow"):
		return day(sent.AddDate(0, 0, 2))
	}

	// "in 3 days" / "خلال 3 ايام"
	if n, ok := numberBefore(t, "days", "ايام", "أيام", "يوم"); ok {
		return day(sent.AddDate(0, 0, n))
	}
	if n, ok := numberBefore(t, "weeks", "اسابيع", "أسابيع", "اسبوع"); ok {
		return day(sent.AddDate(0, 0, 7*n))
	}

	if wd, ok := weekday(t); ok {
		// The next occurrence, never today: "الخميس" said on a Thursday means
		// the Thursday coming, not the one that is nearly over.
		diff := (int(wd) - int(sent.Weekday()) + 7) % 7
		if diff == 0 {
			diff = 7
		}
		return day(sent.AddDate(0, 0, diff))
	}

	switch {
	case containsAny(t, "نهاية الاسبوع", "نهاية الأسبوع", "end of week", "end of the week"):
		// The working week here ends on Thursday.
		diff := (int(time.Thursday) - int(sent.Weekday()) + 7) % 7
		return day(sent.AddDate(0, 0, diff))
	case containsAny(t, "نهاية الشهر", "end of month", "end of the month"):
		first := time.Date(sent.Year(), sent.Month(), 1, 0, 0, 0, 0, loc)
		return day(first.AddDate(0, 1, -1))
	case containsAny(t, "الاسبوع الجاي", "الأسبوع الجاي", "الاسبوع القادم", "next week"):
		return day(sent.AddDate(0, 0, 7))
	}

	// Anything else — "قريب", "بعد السفر", "soon" — is a real phrase but not a
	// date. The words are kept on the task; the field stays empty.
	return 0
}

func containsAny(hay string, needles ...string) bool {
	for _, n := range needles {
		if strings.Contains(hay, n) {
			return true
		}
	}
	return false
}

var weekdayWords = map[string]time.Weekday{
	"الأحد": time.Sunday, "الاحد": time.Sunday, "sunday": time.Sunday,
	"الاثنين": time.Monday, "الإثنين": time.Monday, "monday": time.Monday,
	"الثلاثاء": time.Tuesday, "tuesday": time.Tuesday,
	"الأربعاء": time.Wednesday, "الاربعاء": time.Wednesday, "wednesday": time.Wednesday,
	"الخميس": time.Thursday, "thursday": time.Thursday,
	"الجمعة": time.Friday, "friday": time.Friday,
	"السبت": time.Saturday, "saturday": time.Saturday,
}

func weekday(t string) (time.Weekday, bool) {
	for word, wd := range weekdayWords {
		if strings.Contains(t, normalise(word)) {
			return wd, true
		}
	}
	return 0, false
}

// numberBefore finds "3 days" or "خلال ٣ ايام", including Arabic-Indic digits.
func numberBefore(t string, units ...string) (int, bool) {
	for _, u := range units {
		i := strings.Index(t, u)
		if i < 0 {
			continue
		}
		fields := strings.Fields(t[:i])
		for j := len(fields) - 1; j >= 0 && j >= len(fields)-2; j-- {
			if n, err := strconv.Atoi(westernDigits(fields[j])); err == nil && n > 0 && n < 365 {
				return n, true
			}
		}
	}
	return 0, false
}

func westernDigits(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= '٠' && r <= '٩': // Arabic-Indic
			b.WriteRune('0' + (r - '٠'))
		case r >= '۰' && r <= '۹': // Extended Arabic-Indic
			b.WriteRune('0' + (r - '۰'))
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// sameParty compares two identities by their digits, so a LID and a phone
// number for one person do not read as two people.
func sameParty(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	if a == b {
		return true
	}
	return partyDigits(a) == partyDigits(b)
}

func partyDigits(jid string) string {
	if i := strings.IndexAny(jid, "@:"); i >= 0 {
		jid = jid[:i]
	}
	return jid
}
