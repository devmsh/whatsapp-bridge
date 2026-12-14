package style

import (
	"fmt"
	"math"
	"regexp"
	"strings"
)

// Warning is one problem found in a draft.
type Warning struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// Warning codes.
const (
	WarnTooLong      = "too_long"
	WarnList         = "list"
	WarnBrackets     = "brackets"
	WarnFullStops    = "full_stops"
	WarnDash         = "dash"
	WarnTashkeel     = "tashkeel"
	WarnFormal       = "formal"
	WarnHeartToWoman = "heart_to_woman"
	WarnEmojiRare    = "emoji_rare"
	WarnWrongScript  = "wrong_script"
)

// Opts changes how a draft is checked.
type Opts struct {
	// Gender of the other person: "", "male" or "female".
	Gender string
	// Howto marks step by step help the user asked for. It is long and
	// structured on purpose, so the length, list, bracket and full stop
	// checks are off.
	Howto bool
}

// Formal holds phrases that sound like a template, not like the user.
// The Arabic ones come from send.py; the English ones are ours.
var Formal = []string{
	"بالتأكيد", "يسعدني", "بكل سرور", "أتمنى لك", "اتمنى لك التوفيق", "لا تتردد", "لمشاركتك",
	// Not here: «شكراً», «من فضلك», «مرحباً». The user writes them every day.
	"عزيزي", "في الختام", "بالإضافة إلى", "علاوة على",
	"Certainly", "I hope this message", "Feel free to", "Kind regards", "I'd be happy to",
}

// Hearts are the heart emojis (from send.py).
const Hearts = "❤♥😍💕🩵💙💜🤍😘🥰💖💗💓💞💘🧡💛💚🖤"

// Feminine holds words that show the reply goes to a woman (from send.py).
var Feminine = []string{"فيكي", "تسلمي", "ليكي", "عليكي", "عندك يا استاذه", "يا انسه", "يا استاذه", "حبيبتي"}

var (
	listRe     = regexp.MustCompile(`(?m)^\s*([-•*]|\d+[.)])\s`)
	bracketRe  = regexp.MustCompile(`[()\[\]]`)
	tashkeelRe = regexp.MustCompile(`[\x{064B}-\x{0652}]`)
)

// Check returns the warnings for one draft. It never returns nil.
func Check(draft string, st Stats, o Opts) []Warning {
	t := draft
	w := []Warning{}
	add := func(code, msg string) { w = append(w, Warning{Code: code, Message: msg}) }

	if !o.Howto {
		n := float64(len(strings.Fields(t)))
		med := st.MedianWords
		if med > 0 && n > math.Max(3*med, med+12) {
			add(WarnTooLong, fmt.Sprintf("%d words; you usually write ~%s here", int(n), trimFloat(med)))
		}
		if listRe.MatchString(t) {
			add(WarnList, "looks like a list")
		}
		if bracketRe.MatchString(t) {
			add(WarnBrackets, "has brackets")
		}
		if strings.Count(t, ".") >= 2 {
			add(WarnFullStops, "has full stops")
		}
	}
	if strings.ContainsAny(t, "—–;؛") {
		add(WarnDash, "has a dash or a semicolon")
	}
	if tashkeelRe.MatchString(t) {
		add(WarnTashkeel, "has tashkeel (vowel marks)")
	}
	low := strings.ToLower(t)
	var formal []string
	for _, f := range Formal {
		if strings.Contains(low, strings.ToLower(f)) {
			formal = append(formal, "«"+f+"»")
		}
	}
	if len(formal) > 0 {
		add(WarnFormal, "formal phrase "+strings.Join(formal, ", "))
	}
	if strings.ContainsAny(t, Hearts) && (o.Gender == "female" || containsAny(t, Feminine)) {
		add(WarnHeartToWoman, "heart in a reply to a woman")
	}
	// Only when we have enough of the user's texts to know.
	if st.MyCount >= 5 && st.EmojiPct < 5 && hasEmoji(t) {
		add(WarnEmojiRare, "you almost never use emoji here")
	}
	if st.Script == "arabic" || st.Script == "latin" {
		a, l := letters(urlRe.ReplaceAllString(t, " "))
		if (st.Script == "arabic" && l > a) || (st.Script == "latin" && a > l) {
			add(WarnWrongScript, fmt.Sprintf("you write in %s letters here", map[string]string{"arabic": "Arabic", "latin": "Latin"}[st.Script]))
		}
	}
	return w
}

func containsAny(t string, words []string) bool {
	for _, f := range words {
		if strings.Contains(t, f) {
			return true
		}
	}
	return false
}
