// Command extract-eval measures the theme extractor against tasks a person
// labelled by hand. It reports themes kept, and how many labelled tasks the
// kept items cover — over all labels, and over the ones that are mine.
//
// Why it exists: "the local model looks good enough" is not a decision anybody
// can defend six months later, and a model upgrade that quietly loses recall
// is invisible without numbers. This prints the same numbers for every engine
// and model, over the same conversations, so switching is a measured choice.
//
// Nothing here writes. The pipeline runs in dry mode, so a bad model cannot
// fill the task list with the mistakes it is being measured for.
//
//	go run ./cmd/extract-eval                      score every case
//	go run ./cmd/extract-eval -engines a,b         compare engines
//	go run ./cmd/extract-eval -label "Group name" -from 2026-07-26 -to 2026-07-29
//	                                               print messages to label
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"whatsapp-bridge-v2/internal/db"
	"whatsapp-bridge-v2/internal/extract"
	"whatsapp-bridge-v2/internal/extract/adapters"
)

// expectedTask is one task a person says is really in the conversation.
type expectedTask struct {
	Title    string `json:"title"`
	OwnerJID string `json:"owner_jid"`
	// EvidenceID names the message that proves the task. EvidenceIDs is for
	// work asked for more than once — "change the map" said on Monday and
	// again in Tuesday's list of four items. Either message is a right answer,
	// and pinning the label to one of them measured the golden set, not the
	// model.
	EvidenceID  string   `json:"evidence_id"`
	EvidenceIDs []string `json:"evidence_ids,omitempty"`
}

func (e expectedTask) ids() []string {
	out := e.EvidenceIDs
	if e.EvidenceID != "" {
		out = append([]string{e.EvidenceID}, out...)
	}
	for i, id := range out {
		out[i] = strings.TrimPrefix(id, "#")
	}
	return out
}

// evalCase is one labelled slice of one chat.
type evalCase struct {
	Name     string         `json:"name"`
	ChatJID  string         `json:"chat_jid"`
	Since    flexTime       `json:"since"`
	Until    flexTime       `json:"until"`
	Expected []expectedTask `json:"expected"`

	file string
}

// flexTime accepts either a unix second or a "2026-07-26" date, because these
// files are written by hand and a date is much easier to check by eye.
type flexTime int64

func (f *flexTime) UnmarshalJSON(b []byte) error {
	s := strings.Trim(string(b), `"`)
	if s == "" || s == "null" {
		*f = 0
		return nil
	}
	if n, err := strconv.ParseInt(s, 10, 64); err == nil {
		*f = flexTime(n)
		return nil
	}
	for _, layout := range []string{"2006-01-02", "2006-01-02 15:04", time.RFC3339} {
		if t, err := time.ParseInLocation(layout, s, riyadh()); err == nil {
			*f = flexTime(t.Unix())
			return nil
		}
	}
	return fmt.Errorf("cannot read %q as a date", s)
}

func riyadh() *time.Location {
	if loc, err := time.LoadLocation("Asia/Riyadh"); err == nil {
		return loc
	}
	return time.UTC
}

func main() {
	var (
		dbPath  = flag.String("db", "store/messages.db", "message database")
		dir     = flag.String("dir", "store/eval", "folder of labelled cases")
		engines = flag.String("engines", "ollama:qwen2.5:14b", "comma separated engine:model")
		verbose = flag.Bool("v", false, "show every proposal and why it was dropped")
		label   = flag.String("label", "", "print one chat's messages so it can be labelled")
		from    = flag.String("from", "", "start date for -label, e.g. 2026-07-26")
		to      = flag.String("to", "", "end date for -label")
	)
	flag.Parse()

	store, err := db.NewStore(*dbPath)
	if err != nil {
		die("cannot open %s: %v", *dbPath, err)
	}

	if *label != "" {
		if err := printForLabelling(store, *label, *from, *to, *dir); err != nil {
			die("%v", err)
		}
		return
	}

	cases, err := loadCases(*dir)
	if err != nil {
		die("%v", err)
	}
	if len(cases) == 0 {
		fmt.Printf("No labelled cases in %s/.\n\n", *dir)
		fmt.Println("Make one like this:")
		fmt.Printf("  go run ./cmd/extract-eval -label \"The 3 committee\" -from 2026-07-26 -to 2026-07-29\n")
		fmt.Println("Then fill in the 'expected' list in the file it writes.")
		return
	}

	rows := []scoreRow{}
	for _, spec := range strings.Split(*engines, ",") {
		spec = strings.TrimSpace(spec)
		if spec == "" {
			continue
		}
		ex, err := buildExtractor(spec)
		if err != nil {
			fmt.Fprintf(os.Stderr, "skipping %s: %v\n", spec, err)
			continue
		}
		rows = append(rows, score(store, ex, cases, *verbose))
	}
	printTable(rows)
}

// ---------------------------------------------------------------- scoring

// The golden set was labelled as atomic tasks: every piece of work, for
// anybody. The extractor now returns a few THEMES, and only work on me or
// asked by me. So precision against the labels means nothing any more. What
// is measured instead:
//
//   - themes kept per slice (fewer is the goal)
//   - recall: labelled tasks whose evidence message is behind any kept item
//   - recall mine: the same, over labelled tasks that are mine or asked by
//     me (the evidence message is from me, or the owner is me)

type sliceScore struct {
	Name     string
	Themes   int // distinct themes kept (new and attached)
	Items    int // kept items
	Gold     int
	Covered  int
	GoldMine int
	MineHit  int
	Chunks   int
	Failed   int
	res      extract.Result
}

type scoreRow struct {
	Engine       string
	Slices       []sliceScore
	FailedChunks int
	LastError    string
	Unverifiable int
	MS           []int64
	Reasons      map[extract.RejectReason]int
}

func (r scoreRow) p50() int64 {
	if len(r.MS) == 0 {
		return 0
	}
	s := append([]int64{}, r.MS...)
	sort.Slice(s, func(i, j int) bool { return s[i] < s[j] })
	return s[len(s)/2]
}

func score(store *db.Store, ex extract.Extractor, cases []evalCase, verbose bool) scoreRow {
	row := scoreRow{Engine: ex.Name(), Reasons: map[extract.RejectReason]int{}}
	deps := extract.Deps{Store: store, Extractor: ex, Loc: riyadh(), DryRun: true}
	me, _, _ := store.GetSyncState(db.OwnJIDKey)

	for _, c := range cases {
		fmt.Fprintf(os.Stderr, "  %s · %s\n", ex.Name(), c.Name)
		sl := sliceScore{Name: c.Name, Gold: len(c.Expected)}
		res, err := extract.Run(context.Background(), deps,
			extract.RunSpec{ChatJID: c.ChatJID, Since: int64(c.Since),
				Until: int64(c.Until), RunID: "eval"}, nil)
		if err != nil {
			fmt.Fprintf(os.Stderr, "    could not read: %v\n", err)
			sl.Failed++
			row.Slices = append(row.Slices, sl)
			continue
		}
		sl.res = res
		sl.Chunks = res.Chunks
		row.FailedChunks += res.FailedChunks
		if res.LastError != "" {
			row.LastError = res.LastError
		}
		row.MS = append(row.MS, res.ChunkMS...)
		for k, v := range res.Rejections {
			row.Reasons[k] += v
		}

		kept := map[string]bool{}
		themes := map[int64]bool{}
		for _, o := range res.Outcomes {
			if !o.Kept {
				continue
			}
			sl.Items++
			themes[o.ThemeID] = true
			kept[o.EvidenceID] = true
			if !quoteIsReal(store, c.ChatJID, o.EvidenceID, o.Evidence) {
				row.Unverifiable++
				fmt.Fprintf(os.Stderr, "    !! quote not in message %s: %q\n", o.EvidenceID, o.Evidence)
			}
		}
		sl.Themes = len(themes)

		for _, e := range c.Expected {
			hit := false
			for _, id := range e.ids() {
				if kept[id] {
					hit = true
				}
			}
			mine := (me != "" && e.OwnerJID != "" && sameJID(e.OwnerJID, me)) ||
				evidenceFromMe(store, c.ChatJID, e.ids())
			if hit {
				sl.Covered++
			}
			if mine {
				sl.GoldMine++
				if hit {
					sl.MineHit++
				}
			}
			if verbose && !hit {
				tag := ""
				if mine {
					tag = " (mine)"
				}
				fmt.Fprintf(os.Stderr, "    MISS%s %s\n", tag, e.Title)
			}
		}
		if verbose {
			printThemes(res)
		}
		row.Slices = append(row.Slices, sl)
	}
	return row
}

// evidenceFromMe says any of the labelled evidence messages was written by
// the account owner, read straight from messages.is_from_me.
func evidenceFromMe(store *db.Store, chatJID string, ids []string) bool {
	for _, id := range ids {
		var v int
		store.DB.QueryRow(`SELECT COALESCE(is_from_me,0) FROM messages
			WHERE id = ? AND chat_jid = ?`, id, chatJID).Scan(&v)
		if v == 1 {
			return true
		}
	}
	return false
}

// printThemes shows every kept theme with its items, and every dropped item
// with its reason.
func printThemes(res extract.Result) {
	order := []int64{}
	byID := map[int64][]extract.Outcome{}
	for _, o := range res.Outcomes {
		if !o.Kept {
			fmt.Fprintf(os.Stderr, "    drop [%s] %s / %s\n", o.Reason, o.Title, o.ItemText)
			continue
		}
		if _, ok := byID[o.ThemeID]; !ok {
			order = append(order, o.ThemeID)
		}
		byID[o.ThemeID] = append(byID[o.ThemeID], o)
	}
	for _, id := range order {
		os_ := byID[id]
		fmt.Fprintf(os.Stderr, "    THEME [%s] %s (owner %s)\n", os_[0].Direction, os_[0].Title, os_[0].OwnerJID)
		for _, o := range os_ {
			fmt.Fprintf(os.Stderr, "      - %s  (#%s)\n", o.ItemText, o.EvidenceID)
		}
	}
}

func ratio(a, b int) string {
	if b == 0 {
		return "  -  "
	}
	return fmt.Sprintf("%.2f", float64(a)/float64(b))
}

func printTable(rows []scoreRow) {
	for _, r := range rows {
		fmt.Printf("\nengine %s\n", r.Engine)
		fmt.Printf("%-36s %6s %6s %6s %8s %7s %9s %11s\n",
			"slice", "themes", "items", "gold", "covered", "recall", "gold_mine", "recall_mine")
		var t sliceScore
		for _, s := range r.Slices {
			name := s.Name
			if s.Failed > 0 {
				name += " (FAILED)"
			}
			fmt.Printf("%-36s %6d %6d %6d %8d %7s %9d %11s\n", name, s.Themes, s.Items,
				s.Gold, s.Covered, ratio(s.Covered, s.Gold), s.GoldMine, ratio(s.MineHit, s.GoldMine))
			t.Themes += s.Themes
			t.Items += s.Items
			t.Gold += s.Gold
			t.Covered += s.Covered
			t.GoldMine += s.GoldMine
			t.MineHit += s.MineHit
			t.Chunks += s.Chunks
		}
		fmt.Printf("%-36s %6d %6d %6d %8d %7s %9d %11s\n", "TOTAL", t.Themes, t.Items,
			t.Gold, t.Covered, ratio(t.Covered, t.Gold), t.GoldMine, ratio(t.MineHit, t.GoldMine))
		fmt.Printf("\nchunks %d, p50 %d ms, unverifiable quotes %d\n", t.Chunks, r.p50(), r.Unverifiable)
		keys := make([]string, 0, len(r.Reasons))
		for k := range r.Reasons {
			keys = append(keys, string(k))
		}
		sort.Strings(keys)
		parts := []string{}
		for _, k := range keys {
			parts = append(parts, fmt.Sprintf("%s=%d", k, r.Reasons[extract.RejectReason(k)]))
		}
		fmt.Printf("dropped items by reason: %s\n", strings.Join(parts, ", "))
		if r.FailedChunks > 0 {
			fmt.Printf("note: %d chunk(s) failed — last error: %s\n", r.FailedChunks, r.LastError)
		}
	}
}

// quoteIsReal re-checks the evidence against the stored message, without going
// through the verifier. Checking the verifier with the verifier would prove
// nothing; this reads the database row directly.
func quoteIsReal(store *db.Store, chatJID, msgID, quote string) bool {
	if quote == "" {
		return false
	}
	var content, caption string
	err := store.DB.QueryRow(`SELECT COALESCE(content,''), COALESCE(media_caption,'')
		FROM messages WHERE id = ? AND chat_jid = ?`, msgID, chatJID).Scan(&content, &caption)
	if err != nil {
		return false
	}
	// A voice note has no text of its own; its words live in the transcript.
	parts := []string{content, caption}
	if rows, err := store.DB.Query(`SELECT content FROM media_understanding
		WHERE chat_jid = ? AND message_id = ? AND status = 'ok'`, chatJID, msgID); err == nil {
		for rows.Next() {
			var c string
			if rows.Scan(&c) == nil {
				parts = append(parts, c)
			}
		}
		rows.Close()
	}
	hay := strings.Join(parts, " ")
	// The same rule the verifier uses for a quote: most of its words must be
	// there. Written again here on purpose, so the two can disagree.
	var words []string
	for _, w := range strings.Fields(quote) {
		// An @mention is a name in the rendered line and a number in the
		// stored message. It is put there by the renderer, so checking it
		// would only measure the renderer.
		if strings.HasPrefix(w, "@") {
			continue
		}
		words = append(words, w)
	}
	if len(words) == 0 {
		return false
	}
	hit := 0
	for _, w := range words {
		if strings.Contains(hay, strings.Trim(w, ".,!?:;،؟…")) {
			hit++
		}
	}
	return float64(hit)/float64(len(words)) >= 0.8
}

// sameJID compares identities by their digits, so a LID and a phone form of
// the same person do not read as two people.
func sameJID(a, b string) bool {
	if a == b {
		return true
	}
	return digits(a) != "" && digits(a) == digits(b)
}

func digits(jid string) string {
	if i := strings.IndexAny(jid, "@:"); i >= 0 {
		jid = jid[:i]
	}
	var b strings.Builder
	for _, r := range jid {
		if r >= '0' && r <= '9' {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// ---------------------------------------------------------------- engines

func buildExtractor(spec string) (extract.Extractor, error) {
	engine, model, _ := strings.Cut(spec, ":")
	switch engine {
	case "ollama":
		if model == "" {
			return nil, fmt.Errorf("ollama needs a model name")
		}
		return adapters.NewOllama(os.Getenv("OLLAMA_URL"), model), nil
	case "claude":
		return adapters.NewClaude(runSidecar, model), nil
	default:
		return nil, fmt.Errorf("unknown engine %q", engine)
	}
}

func loadCases(dir string) ([]evalCase, error) {
	paths, err := filepath.Glob(filepath.Join(dir, "*.json"))
	if err != nil {
		return nil, err
	}
	sort.Strings(paths)
	var out []evalCase
	for _, p := range paths {
		raw, err := os.ReadFile(p)
		if err != nil {
			return nil, err
		}
		var c evalCase
		if err := json.Unmarshal(raw, &c); err != nil {
			return nil, fmt.Errorf("%s: %w", filepath.Base(p), err)
		}
		if c.ChatJID == "" {
			return nil, fmt.Errorf("%s: chat_jid is missing", filepath.Base(p))
		}
		c.file = p
		if c.Name == "" {
			c.Name = strings.TrimSuffix(filepath.Base(p), ".json")
		}
		out = append(out, c)
	}
	return out, nil
}

func die(format string, args ...any) {
	fmt.Fprintf(os.Stderr, format+"\n", args...)
	os.Exit(1)
}
