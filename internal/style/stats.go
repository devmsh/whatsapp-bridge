// Package style learns how the user writes in one chat and checks a draft
// against it. It is pure Go: no database, no network.
//
// The method is ported from github.com/mrXrobot26/whatsapp-impersonate (MIT):
// scripts/fmt_chat.py stats() and scripts/send.py warnings().
package style

import (
	"fmt"
	"math"
	"regexp"
	"sort"
	"strings"
	"unicode"
)

// EmojiCount is one emoji and how many times the user used it.
type EmojiCount struct {
	Emoji string `json:"emoji"`
	Count int    `json:"count"`
}

// Stats is how the user writes in one chat.
type Stats struct {
	MyCount          int            `json:"my_count"`
	TheirCount       int            `json:"their_count"`
	MedianWords      float64        `json:"median_words"`
	P90Words         int            `json:"p90_words"`
	TheirMedianWords float64        `json:"their_median_words"`
	MultilinePct     int            `json:"multiline_pct"`
	MaxLines         int            `json:"max_lines"`
	EmojiPct         int            `json:"emoji_pct"`
	TopEmojis        []EmojiCount   `json:"top_emojis"`
	LaughPct         int            `json:"laugh_pct"`
	Punctuation      map[string]int `json:"punctuation"`
	FullStopRare     bool           `json:"full_stop_rare"`
	FrequentWords    []string       `json:"frequent_words"`
	Latest           []string       `json:"latest"`
	Longest          []string       `json:"longest"`
	Script           string         `json:"script"` // "arabic", "latin", "mixed" or ""
	Summary          string         `json:"summary"`
}

// The punctuation marks we count (same list as fmt_chat.py).
var punctMarks = []string{".", "،", ",", "؟", "?", "!", "(", "-"}

var (
	urlRe  = regexp.MustCompile(`\S*https?://\S+|www\.\S+`)
	wordRe = regexp.MustCompile(`[\p{L}\p{N}_]+`)
	laughs = []string{"ههه", "😂", "🤣", "haha", "hhh", "lol"}
)

// Common words that say nothing about style. Small on purpose.
var stopwords = map[string]bool{}

func init() {
	for _, w := range strings.Fields(`في من على عن الى إلى مع و او أو ان أن انا انت انتي هو هي احنا هم
		ما لا اللي الي ده دي دا هذا هذه كان بس يا كل ايش شو لما مش لو
		the a an and or to of in on at is it its i you he she we they me my your
		for that this be are was were with so do not but have has just what if no yes`) {
		stopwords[w] = true
	}
}

// IsEmoji reports whether a rune is an emoji (same rule as fmt_chat.py).
// Skin tone marks are not counted.
func IsEmoji(r rune) bool {
	return (r >= 0x1F300 && !(r >= 0x1F3FB && r <= 0x1F3FF)) || (r >= 0x2600 && r <= 0x27BF)
}

func hasEmoji(s string) bool {
	for _, r := range s {
		if IsEmoji(r) {
			return true
		}
	}
	return false
}

// OneLine joins the lines of a text with " ⏎ ".
func OneLine(text string) string {
	var parts []string
	for _, l := range strings.Split(strings.ReplaceAll(text, "\r", ""), "\n") {
		if l = strings.TrimSpace(l); l != "" {
			parts = append(parts, l)
		}
	}
	return strings.Join(parts, " ⏎ ")
}

func cut(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

func median(xs []int) float64 {
	if len(xs) == 0 {
		return 0
	}
	s := append([]int(nil), xs...)
	sort.Ints(s)
	m := len(s) / 2
	if len(s)%2 == 1 {
		return float64(s[m])
	}
	return float64(s[m-1]+s[m]) / 2
}

// letters counts Arabic and Latin letters in a text.
func letters(s string) (arabic, latin int) {
	for _, r := range s {
		switch {
		case unicode.Is(unicode.Arabic, r) && unicode.IsLetter(r):
			arabic++
		case unicode.Is(unicode.Latin, r):
			latin++
		}
	}
	return
}

// scriptOf says which script a text uses: "arabic" or "latin" when more than
// 80% of its letters are in it, "mixed" otherwise, "" when it has no letters.
func scriptOf(arabic, latin int) string {
	total := arabic + latin
	if total == 0 {
		return ""
	}
	switch {
	case float64(arabic) > 0.8*float64(total):
		return "arabic"
	case float64(latin) > 0.8*float64(total):
		return "latin"
	}
	return "mixed"
}

// Compute builds the stats from the user's texts (mine) and the other side's
// texts (theirs) in one chat. Both are oldest first. Empty texts are skipped.
func Compute(mine, theirs []string) Stats {
	st := Stats{
		TopEmojis:     []EmojiCount{},
		Punctuation:   map[string]int{},
		FrequentWords: []string{},
		Latest:        []string{},
		Longest:       []string{},
	}
	mine = nonEmpty(mine)
	theirs = nonEmpty(theirs)
	st.MyCount, st.TheirCount = len(mine), len(theirs)

	var theirWords []int
	for _, t := range theirs {
		theirWords = append(theirWords, len(strings.Fields(t)))
	}
	st.TheirMedianWords = median(theirWords)

	if len(mine) == 0 {
		st.Summary = Summary(st)
		return st
	}

	words := make([]int, len(mine))
	multi, withEmoji, laughing, withStop := 0, 0, 0, 0
	emo := map[string]int{}
	vocab := map[string]int{}
	var ar, la int
	for i, t := range mine {
		words[i] = len(strings.Fields(t))
		lines := strings.Count(strings.TrimSpace(t), "\n") + 1
		if lines > 1 {
			multi++
		}
		if lines > st.MaxLines {
			st.MaxLines = lines
		}
		if hasEmoji(t) {
			withEmoji++
		}
		for _, r := range t {
			if IsEmoji(r) {
				emo[string(r)]++
			}
		}
		low := strings.ToLower(t)
		for _, l := range laughs {
			if strings.Contains(low, l) {
				laughing++
				break
			}
		}
		for _, p := range punctMarks {
			if n := strings.Count(t, p); n > 0 {
				st.Punctuation[p] += n
			}
		}
		noURL := urlRe.ReplaceAllString(low, " ")
		if strings.Contains(strings.ReplaceAll(noURL, "...", ""), ".") {
			withStop++
		}
		for _, w := range wordRe.FindAllString(noURL, -1) {
			if isDigits(w) || stopwords[w] {
				continue
			}
			vocab[w]++
		}
		a, l := letters(noURL)
		ar += a
		la += l
	}

	n := len(mine)
	st.MedianWords = median(words)
	sorted := append([]int(nil), words...)
	sort.Ints(sorted)
	idx := 0
	if n > 1 {
		idx = int(float64(n)*0.9) - 1
		if idx < 0 {
			idx = 0
		}
	}
	st.P90Words = sorted[idx]
	st.MultilinePct = multi * 100 / n
	st.EmojiPct = withEmoji * 100 / n
	st.LaughPct = laughing * 100 / n
	st.FullStopRare = withStop*10 < n // a full stop in fewer than 10% of texts
	st.TopEmojis = topEmojis(emo, 8)
	st.FrequentWords = topWords(vocab, 30)
	st.Script = scriptOf(ar, la)

	from := n - 12
	if from < 0 {
		from = 0
	}
	for _, t := range mine[from:] {
		st.Latest = append(st.Latest, cut(OneLine(t), 280))
	}

	// The longest texts show how the user explains something at length. Only
	// when they are much longer than usual (same rule as fmt_chat.py).
	order := make([]int, n)
	for i := range order {
		order[i] = i
	}
	sort.SliceStable(order, func(a, b int) bool { return words[order[a]] > words[order[b]] })
	if float64(words[order[0]]) > 2*st.MedianWords+15 {
		for _, i := range order[:min(3, n)] {
			st.Longest = append(st.Longest, cut(OneLine(mine[i]), 500))
		}
	}

	st.Summary = Summary(st)
	return st
}

// Summary is one short human line, like "~4 words, 1-2 lines, 😂 often, no full stops".
func Summary(st Stats) string {
	if st.MyCount == 0 {
		return "no texts from you here yet"
	}
	parts := []string{fmt.Sprintf("~%s words", trimFloat(st.MedianWords))}
	switch {
	case st.MultilinePct < 15:
		parts = append(parts, "1 line")
	case st.MultilinePct < 40:
		parts = append(parts, "1-2 lines")
	default:
		parts = append(parts, "often several lines")
	}
	switch {
	case st.EmojiPct < 5:
		parts = append(parts, "almost no emoji")
	case len(st.TopEmojis) > 0 && st.EmojiPct >= 20:
		parts = append(parts, st.TopEmojis[0].Emoji+" often")
	case len(st.TopEmojis) > 0:
		parts = append(parts, st.TopEmojis[0].Emoji+" sometimes")
	}
	if st.FullStopRare {
		parts = append(parts, "no full stops")
	}
	switch st.Script {
	case "latin":
		parts = append(parts, "Latin letters")
	case "mixed":
		parts = append(parts, "mixed Arabic and Latin")
	}
	return strings.Join(parts, ", ")
}

func trimFloat(f float64) string {
	if f == math.Trunc(f) {
		return fmt.Sprintf("%d", int(f))
	}
	return fmt.Sprintf("%.1f", f)
}

func nonEmpty(in []string) []string {
	out := make([]string, 0, len(in))
	for _, t := range in {
		if strings.TrimSpace(t) != "" {
			out = append(out, t)
		}
	}
	return out
}

func isDigits(w string) bool {
	for _, r := range w {
		if !unicode.IsDigit(r) {
			return false
		}
	}
	return true
}

func topEmojis(m map[string]int, n int) []EmojiCount {
	out := make([]EmojiCount, 0, len(m))
	for e, c := range m {
		out = append(out, EmojiCount{Emoji: e, Count: c})
	}
	sort.Slice(out, func(a, b int) bool {
		if out[a].Count != out[b].Count {
			return out[a].Count > out[b].Count
		}
		return out[a].Emoji < out[b].Emoji
	})
	if len(out) > n {
		out = out[:n]
	}
	return out
}

func topWords(m map[string]int, n int) []string {
	type wc struct {
		w string
		c int
	}
	all := make([]wc, 0, len(m))
	for w, c := range m {
		all = append(all, wc{w, c})
	}
	sort.Slice(all, func(a, b int) bool {
		if all[a].c != all[b].c {
			return all[a].c > all[b].c
		}
		return all[a].w < all[b].w
	})
	out := []string{}
	for i := 0; i < len(all) && i < n; i++ {
		out = append(out, all[i].w)
	}
	return out
}
