// Command theme-merge joins open themes that are the same piece of work.
//
// Before fix/theme-split, an item whose direction differed from the open
// theme the model named made a second theme with the same title. This tool
// finds open themes of one chat with the same title (extract.TitleKey: case,
// spaces, marks and Arabic letter forms set aside). In a group the assignee
// must match too, the same rule the pipeline uses. Time counts too, the
// same rule as the pipeline: themes join only when their items are within
// extract.TitleWindow (14 days) of each other. Themes with no known item
// time are not held back.
//
// For each set it keeps the oldest theme id and moves into it, from every
// other theme: the item lines, the message links (an origin becomes an
// evidence link), the circles, sub-tasks and meeting items. Then the merged
// theme is deleted. The kept theme takes:
//   - kind: on_me when ANY theme in the set is on_me (assignee and creator
//     from that theme), else the oldest one's kind;
//   - review: accepted when any theme was accepted (a "yes" is kept);
//   - due date: the earliest one that is set;
//   - priority: the highest; confidence: the highest.
//
// The whole run is one transaction: all sets merge, or none.
//
//	go run ./cmd/theme-merge -db store/messages.db          # dry run: prints the plan
//	go run ./cmd/theme-merge -db store/messages.db -apply   # does it
//
// Without -apply the DB is opened read-only. Stop the bridge before -apply.
package main

import (
	"database/sql"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"sort"
	"strings"
	"time"

	_ "github.com/mattn/go-sqlite3"

	"whatsapp-bridge-v2/internal/extract"
)

type theme struct {
	ID         int64
	Title      string
	Desc       string
	Chat       string
	Assignee   string
	Creator    string
	Kind       string
	Review     string
	Priority   string
	DueAt      int64
	Confidence float64
	// First and Last are the message times of the oldest and newest item
	// (origin and evidence links); 0 when not known.
	First, Last int64
}

func main() {
	dbPath := flag.String("db", "store/messages.db", "path to messages.db")
	apply := flag.Bool("apply", false, "merge for real; without it only the plan is printed")
	flag.Parse()

	dsn := "file:" + *dbPath + "?_busy_timeout=5000&_foreign_keys=on"
	if !*apply {
		dsn = "file:" + *dbPath + "?mode=ro&_busy_timeout=5000"
	}
	conn, err := sql.Open("sqlite3", dsn)
	if err != nil {
		log.Fatalf("open db: %v", err)
	}
	defer conn.Close()
	if _, err := Run(conn, *apply, os.Stdout); err != nil {
		log.Fatalf("theme-merge: %v", err)
	}
}

// Run prints the plan and, with apply, merges every set in one transaction.
// It returns how many sets it found.
func Run(conn *sql.DB, apply bool, out io.Writer) (int, error) {
	sets, err := findSets(conn)
	if err != nil {
		return 0, fmt.Errorf("read themes: %w", err)
	}
	if len(sets) == 0 {
		fmt.Fprintln(out, "no duplicate open themes")
		return 0, nil
	}
	var tx *sql.Tx
	if apply {
		if tx, err = conn.Begin(); err != nil {
			return 0, err
		}
		defer tx.Rollback()
	}
	moved := 0
	for _, set := range sets {
		res := result(set)
		fmt.Fprintf(out, "chat %s  %q\n", set[0].Chat, set[0].Title)
		for i, t := range set {
			verb := "merge"
			if i == 0 {
				verb = "keep "
			}
			fmt.Fprintf(out, "  %s #%d kind=%s review=%s assignee=%s\n", verb, t.ID, t.Kind, t.Review, t.Assignee)
		}
		fmt.Fprintf(out, "  =>   #%d kind=%s review=%s assignee=%s priority=%s due=%d items=%d\n",
			res.ID, res.Kind, res.Review, res.Assignee, res.Priority, res.DueAt,
			len(extract.ItemLines(res.Desc)))
		if tx != nil {
			if err := merge(tx, res, set[1:]); err != nil {
				return 0, fmt.Errorf("merge into #%d: %w", res.ID, err)
			}
			moved += len(set) - 1
		}
	}
	if tx != nil {
		if err := tx.Commit(); err != nil {
			return 0, err
		}
		fmt.Fprintf(out, "merged %d theme(s) into %d\n", moved, len(sets))
	} else {
		fmt.Fprintf(out, "%d set(s) found; dry run, nothing changed (add -apply)\n", len(sets))
	}
	return len(sets), nil
}

// findSets groups the open top-level themes by chat and title key (and by
// assignee in a group). Each set is sorted oldest first.
func findSets(conn *sql.DB) ([][]theme, error) {
	rows, err := conn.Query(`SELECT t.id, t.title, t.description, t.origin_chat_jid, t.assignee_jid,
		t.creator_jid, t.kind, t.review_status, t.priority, t.due_at, t.confidence,
		COALESCE((SELECT MIN(m.timestamp) FROM task_messages tm JOIN messages m
		          ON m.id = tm.message_id AND m.chat_jid = tm.chat_jid
		          WHERE tm.task_id = t.id AND tm.role IN ('origin', 'evidence')), 0),
		COALESCE((SELECT MAX(m.timestamp) FROM task_messages tm JOIN messages m
		          ON m.id = tm.message_id AND m.chat_jid = tm.chat_jid
		          WHERE tm.task_id = t.id AND tm.role IN ('origin', 'evidence')), 0)
		FROM tasks t
		WHERE t.status IN ('open','in_progress') AND t.review_status != 'rejected'
		  AND t.parent_id IS NULL AND t.origin_chat_jid != ''`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	groups := map[string][]theme{}
	for rows.Next() {
		var t theme
		if err := rows.Scan(&t.ID, &t.Title, &t.Desc, &t.Chat, &t.Assignee, &t.Creator,
			&t.Kind, &t.Review, &t.Priority, &t.DueAt, &t.Confidence, &t.First, &t.Last); err != nil {
			return nil, err
		}
		key := extract.TitleKey(t.Title)
		if key == "" {
			continue
		}
		k := t.Chat + "|" + key
		if strings.HasSuffix(t.Chat, "@g.us") {
			k += "|" + t.Assignee
		}
		groups[k] = append(groups[k], t)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	var out [][]theme
	for _, g := range groups {
		for _, c := range byTime(g) {
			if len(c) < 2 {
				continue
			}
			sort.Slice(c, func(i, j int) bool { return c[i].ID < c[j].ID })
			out = append(out, c)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i][0].ID < out[j][0].ID })
	return out, nil
}

// byTime splits themes with the same title into runs close in time: in
// item time order, a theme joins the run when its oldest item is before
// the run's newest item or within extract.TitleWindow of it. Themes with no known time
// join the first run.
func byTime(g []theme) [][]theme {
	var unknown, known []theme
	for _, t := range g {
		if t.First == 0 {
			unknown = append(unknown, t)
		} else {
			known = append(known, t)
		}
	}
	sort.Slice(known, func(i, j int) bool { return known[i].First < known[j].First })
	var runs [][]theme
	var last int64
	for _, t := range known {
		if len(runs) == 0 || (t.First > last && !extract.WithinTitleWindow(t.First, last)) {
			runs = append(runs, nil)
			last = 0
		}
		runs[len(runs)-1] = append(runs[len(runs)-1], t)
		if t.Last > last {
			last = t.Last
		}
	}
	if len(runs) == 0 {
		runs = append(runs, nil)
	}
	runs[0] = append(runs[0], unknown...)
	return runs
}

var priorityRank = map[string]int{"low": 0, "normal": 1, "high": 2}

// result is the kept theme as it will be after the merge.
func result(set []theme) theme {
	res := set[0]
	have := map[string]bool{}
	for _, l := range extract.ItemLines(res.Desc) {
		have[l] = true
	}
	for _, t := range set[1:] {
		var add []string
		for _, l := range extract.ItemLines(t.Desc) {
			if !have[l] {
				have[l] = true
				add = append(add, l)
			}
		}
		res.Desc = extract.AppendItemLines(res.Desc, add)
	}
	if res.Kind != extract.DirOnMe {
		for _, t := range set[1:] {
			if t.Kind == extract.DirOnMe {
				res.Kind, res.Assignee, res.Creator = t.Kind, t.Assignee, t.Creator
				break
			}
		}
	}
	for _, t := range set[1:] {
		if t.Review == "accepted" {
			res.Review = "accepted"
		}
		if t.DueAt > 0 && (res.DueAt == 0 || t.DueAt < res.DueAt) {
			res.DueAt = t.DueAt
		}
		if priorityRank[t.Priority] > priorityRank[res.Priority] {
			res.Priority = t.Priority
		}
		if t.Confidence > res.Confidence {
			res.Confidence = t.Confidence
		}
	}
	return res
}

// merge moves everything of dups into keep and writes keep's new fields.
func merge(tx *sql.Tx, keep theme, dups []theme) error {
	// Keep how each link was made: a computed link must stay removable by a
	// recompute, and a pin must stay a pin. An old database has no source
	// column yet.
	circles := `INSERT OR IGNORE INTO task_circles (task_id, circle_id, added_at)
			 SELECT ?1, circle_id, added_at FROM task_circles WHERE task_id = ?2`
	var n int
	tx.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('task_circles') WHERE name = 'source'`).Scan(&n)
	if n > 0 {
		circles = `INSERT OR IGNORE INTO task_circles (task_id, circle_id, added_at, source, confidence)
			 SELECT ?1, circle_id, added_at, source, confidence FROM task_circles WHERE task_id = ?2`
	}
	for _, d := range dups {
		stmts := []string{
			// An origin of the merged theme is one item of the kept one.
			`INSERT OR IGNORE INTO task_messages (task_id, chat_jid, message_id, role, added_at)
			 SELECT ?1, chat_jid, message_id,
			        CASE role WHEN 'origin' THEN '` + extract.RoleEvidence + `' ELSE role END, added_at
			 FROM task_messages WHERE task_id = ?2`,
			circles,
			`UPDATE tasks SET parent_id = ?1 WHERE parent_id = ?2`,
			`UPDATE meeting_items SET task_id = ?1 WHERE task_id = ?2`,
			`DELETE FROM tasks WHERE id = ?2`,
		}
		for _, s := range stmts {
			if _, err := tx.Exec(s, keep.ID, d.ID); err != nil {
				return fmt.Errorf("#%d: %w", d.ID, err)
			}
		}
	}
	_, err := tx.Exec(`UPDATE tasks SET description = ?, kind = ?, assignee_jid = ?, creator_jid = ?,
		review_status = ?, due_at = ?, priority = ?, confidence = ?, updated_at = ? WHERE id = ?`,
		keep.Desc, keep.Kind, keep.Assignee, keep.Creator, keep.Review, keep.DueAt,
		keep.Priority, keep.Confidence, time.Now().Unix(), keep.ID)
	return err
}
