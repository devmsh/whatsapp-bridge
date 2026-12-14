package style

import (
	"strings"
	"testing"
)

func codes(ws []Warning) map[string]bool {
	m := map[string]bool{}
	for _, w := range ws {
		m[w.Code] = true
	}
	return m
}

// TestStyleStats: the numbers match the fmt_chat.py rules on a small chat.
func TestStyleStats(t *testing.T) {
	mine := []string{
		"تمام يسطا 😂",
		"اه والله",
		"شوفته جامد جدا\nبس تقيل شويه",
		"ماشي",
		"😂😂😂 ده احنا بالظبط",
		"https://example.com/x.y شوف ده",
		"",
	}
	theirs := []string{"ايه رايك في التصميم الجديد", "طيب"}
	st := Compute(mine, theirs)

	if st.MyCount != 6 || st.TheirCount != 2 {
		t.Fatalf("counts: %d %d", st.MyCount, st.TheirCount)
	}
	// words: 3,2,6,1,4,3 -> sorted 1,2,3,3,4,6 -> median 3
	if st.MedianWords != 3 {
		t.Errorf("median = %v, want 3", st.MedianWords)
	}
	// int(6*0.9)-1 = 4 -> 4
	if st.P90Words != 4 {
		t.Errorf("p90 = %d, want 4", st.P90Words)
	}
	if st.TheirMedianWords != 3 { // 5 and 1
		t.Errorf("their median = %v", st.TheirMedianWords)
	}
	if st.MultilinePct != 16 || st.MaxLines != 2 {
		t.Errorf("lines: %d%% max %d", st.MultilinePct, st.MaxLines)
	}
	if st.EmojiPct != 33 || len(st.TopEmojis) == 0 || st.TopEmojis[0].Emoji != "😂" || st.TopEmojis[0].Count != 4 {
		t.Errorf("emoji: %d%% %v", st.EmojiPct, st.TopEmojis)
	}
	if st.LaughPct != 33 {
		t.Errorf("laugh = %d", st.LaughPct)
	}
	if !st.FullStopRare {
		t.Errorf("a dot inside a URL is not a full stop")
	}
	if st.Script != "arabic" {
		t.Errorf("script = %q", st.Script)
	}
	for _, w := range st.FrequentWords {
		if w == "ده" || w == "https" || w == "example" || isDigits(w) {
			t.Errorf("frequent words must drop stopwords and URLs: %v", st.FrequentWords)
		}
	}
	if len(st.Latest) != 6 || !strings.Contains(st.Latest[2], " ⏎ ") {
		t.Errorf("latest: %v", st.Latest)
	}
	if len(st.Longest) != 0 {
		t.Errorf("no long texts here: %v", st.Longest)
	}
	if !strings.HasPrefix(st.Summary, "~3 words") || !strings.Contains(st.Summary, "😂 often") || !strings.Contains(st.Summary, "no full stops") {
		t.Errorf("summary = %q", st.Summary)
	}
}

// TestStyleStatsEmpty: no texts gives empty lists, never nil.
func TestStyleStatsEmpty(t *testing.T) {
	st := Compute(nil, nil)
	if st.TopEmojis == nil || st.FrequentWords == nil || st.Latest == nil || st.Longest == nil || st.Punctuation == nil {
		t.Fatal("nil slice or map")
	}
	if st.Summary == "" {
		t.Fatal("summary must say there is nothing yet")
	}
}

// TestStyleStatsLongest: very long texts show up as the howto model.
func TestStyleStatsLongest(t *testing.T) {
	mine := []string{"ok", "sure", "yes man", strings.Repeat("word ", 40)}
	st := Compute(mine, nil)
	if len(st.Longest) != 3 || !strings.HasPrefix(st.Longest[0], "word") {
		t.Fatalf("longest: %v", st.Longest)
	}
	if st.Script != "latin" {
		t.Errorf("script = %q", st.Script)
	}
}

// TestStyleCheck: each warning fires on its own case, and a clean draft has none.
func TestStyleCheck(t *testing.T) {
	st := Stats{MyCount: 50, MedianWords: 4, EmojiPct: 30, Script: "arabic"}
	cases := []struct {
		text string
		o    Opts
		code string
	}{
		{strings.Repeat("كلمه ", 17), Opts{}, WarnTooLong},
		{"اول حاجه\n- تاني حاجه", Opts{}, WarnList},
		{"اول حاجه\n2) تاني حاجه", Opts{}, WarnList},
		{"تمام (بكره)", Opts{}, WarnBrackets},
		{"تمام. ماشي.", Opts{}, WarnFullStops},
		{"تمام — ماشي", Opts{}, WarnDash},
		{"تمام؛ ماشي", Opts{}, WarnDash},
		{"شُكرا", Opts{}, WarnTashkeel},
		{"بالتأكيد يا صحبي", Opts{}, WarnFormal},
		{"ok certainly bro", Opts{}, WarnFormal},
		{"تسلم ❤️", Opts{Gender: "female"}, WarnHeartToWoman},
		{"تسلمي ❤️", Opts{}, WarnHeartToWoman},
		{"ok bro see you", Opts{}, WarnWrongScript},
	}
	for _, c := range cases {
		if !codes(Check(c.text, st, c.o))[c.code] {
			t.Errorf("%q: want %s, got %v", c.text, c.code, Check(c.text, st, c.o))
		}
	}
	if w := Check("تمام يسطا 😂", st, Opts{}); len(w) != 0 {
		t.Errorf("clean draft: %v", w)
	}
	// Normal words for this user: never "formal".
	for _, txt := range []string{"شكراً يا غالي", "من فضلك ابعتها", "مرحباً"} {
		if codes(Check(txt, st, Opts{}))[WarnFormal] {
			t.Errorf("%q must not be formal", txt)
		}
	}
	if w := Check("تسلم ❤️", st, Opts{Gender: "male"}); codes(w)[WarnHeartToWoman] {
		t.Errorf("heart to a man is fine: %v", w)
	}
	// emoji_rare only when the user almost never uses emoji here.
	rare := Stats{MyCount: 50, MedianWords: 4, EmojiPct: 2}
	if !codes(Check("تمام 😂", rare, Opts{}))[WarnEmojiRare] {
		t.Error("want emoji_rare")
	}
	if codes(Check("تمام 😂", Stats{MyCount: 2}, Opts{}))[WarnEmojiRare] {
		t.Error("too few texts to judge emoji")
	}
	// Latin chat, Arabic draft.
	if !codes(Check("تمام يسطا", Stats{Script: "latin"}, Opts{}))[WarnWrongScript] {
		t.Error("want wrong_script for an Arabic draft in a Latin chat")
	}
	if codes(Check("تمام ok", Stats{Script: "mixed"}, Opts{}))[WarnWrongScript] {
		t.Error("mixed chat: no script warning")
	}
}

// TestStyleCheckHowto: a howto skips length, list, brackets and full stops,
// but keeps the others.
func TestStyleCheckHowto(t *testing.T) {
	st := Stats{MyCount: 50, MedianWords: 3, EmojiPct: 30}
	text := "1) افتح Products (المنتج).\n2) اقفل Visible.\n" + strings.Repeat("كلمه ", 30) + " — بالتأكيد"
	got := codes(Check(text, st, Opts{Howto: true}))
	for _, c := range []string{WarnTooLong, WarnList, WarnBrackets, WarnFullStops} {
		if got[c] {
			t.Errorf("howto must skip %s", c)
		}
	}
	if !got[WarnDash] || !got[WarnFormal] {
		t.Errorf("howto keeps dash and formal: %v", got)
	}
	if Check("", Stats{}, Opts{}) == nil {
		t.Error("Check must never return nil")
	}
}
