// Command theme-unmerge undoes theme-merge for pairs that were not the same
// work: the same title, but items more than 14 days apart.
//
// theme-merge (first run, 2026-11-28) joined 14 pairs by title only. The
// model gives the same title to other work weeks later (Alaa: a scope of
// work on 29 Sep, a scope reference for Selim on 25 Oct). This tool reads a
// backup taken right before that merge. For each pair (kept id, removed id)
// it measures the gap between the two themes' items (origin and evidence
// links, message times). When the gap is more than extract.TitleWindow:
//   - the removed theme comes back with its original id, fields, message
//     links and circles; its sub-tasks and meeting items point to it again;
//   - the kept theme loses the item lines, message links and circles that
//     came from the removed one, and gets back its own description, kind,
//     assignee, creator, due date, priority and confidence. Its status and
//     review stay as they are now (a done or a rejection is kept). Links,
//     circles and item lines added after the backup stay.
//
// Only the pairs given are touched. The whole run is one transaction.
//
//	go run ./cmd/theme-unmerge -db store/messages.db -backup before.db          # dry run
//	go run ./cmd/theme-unmerge -db store/messages.db -backup before.db -apply   # does it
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
	"strconv"
	"strings"
	"time"

	_ "github.com/mattn/go-sqlite3"

	"whatsapp-bridge-v2/internal/extract"
)

// livePairs are the 14 pairs the first theme-merge run joined: kept, removed.
const livePairs = "343/344,345/346,347/348,358/359,361/362,370/371,380/381,385/391," +
	"399/411,416/417,492/493,497/498,514/515,528/529"

type pair struct{ Keep, Gone int64 }

type link struct {
	Chat, Msg, Role string
	AddedAt         int64
}

// circle is one task_circles row. Source and Confidence are 'legacy' / 0
// when the backup is older than those columns.
type circle struct {
	ID, AddedAt int64
	Source      string
	Confidence  float64
}

// snap is one theme as the backup has it.
type snap struct {
	Cols     []string
	Vals     []any
	Desc     string
	Links    []link
	Circles  []circle
	Children []int64
	Meetings []int64
	First    int64
	Last     int64
}

func main() {
	dbPath := flag.String("db", "store/messages.db", "path to messages.db")
	backup := flag.String("backup", "", "backup of messages.db from right before theme-merge")
	pairsArg := flag.String("pairs", livePairs, "kept/removed id pairs, comma separated")
	apply := flag.Bool("apply", false, "unmerge for real; without it only the plan is printed")
	flag.Parse()
	if *backup == "" {
		log.Fatal("give -backup")
	}
	pairs, err := parsePairs(*pairsArg)
	if err != nil {
		log.Fatalf("pairs: %v", err)
	}
	dsn := "file:" + *dbPath + "?_busy_timeout=5000&_foreign_keys=on"
	if !*apply {
		dsn = "file:" + *dbPath + "?mode=ro&_busy_timeout=5000"
	}
	conn, err := sql.Open("sqlite3", dsn)
	if err != nil {
		log.Fatalf("open db: %v", err)
	}
	defer conn.Close()
	bk, err := sql.Open("sqlite3", "file:"+*backup+"?mode=ro&_busy_timeout=5000")
	if err != nil {
		log.Fatalf("open backup: %v", err)
	}
	defer bk.Close()
	if _, err := Run(conn, bk, pairs, *apply, os.Stdout); err != nil {
		log.Fatalf("theme-unmerge: %v", err)
	}
}

func parsePairs(s string) ([]pair, error) {
	var out []pair
	for _, p := range strings.Split(s, ",") {
		a, b, ok := strings.Cut(strings.TrimSpace(p), "/")
		if !ok {
			return nil, fmt.Errorf("%q is not kept/removed", p)
		}
		k, err1 := strconv.ParseInt(a, 10, 64)
		g, err2 := strconv.ParseInt(b, 10, 64)
		if err1 != nil || err2 != nil {
			return nil, fmt.Errorf("%q is not two ids", p)
		}
		out = append(out, pair{k, g})
	}
	return out, nil
}

// Gap is the time between two themes' items: 0 when they overlap.
func Gap(a, b snap) int64 {
	if a.First == 0 || b.First == 0 {
		return 0
	}
	if a.First > b.First {
		a, b = b, a
	}
	if g := b.First - a.Last; g > 0 {
		return g
	}
	return 0
}

// Run prints the plan and, with apply, splits every far-apart pair in one
// transaction. It returns how many pairs it splits (or would split).
func Run(conn, bk *sql.DB, pairs []pair, apply bool, out io.Writer) (int, error) {
	cutoff, err := backupTime(bk)
	if err != nil {
		return 0, fmt.Errorf("backup time: %w", err)
	}
	type plan struct {
		p          pair
		keep, gone snap
	}
	var todo []plan
	for _, p := range pairs {
		keep, err := load(bk, p.Keep)
		if err != nil {
			return 0, fmt.Errorf("backup #%d: %w", p.Keep, err)
		}
		gone, err := load(bk, p.Gone)
		if err != nil {
			return 0, fmt.Errorf("backup #%d: %w", p.Gone, err)
		}
		gap := Gap(keep, gone)
		days := float64(gap) / 86400
		if gap <= extract.TitleWindow {
			fmt.Fprintf(out, "#%d/#%d gap %.1f days: same work, stays merged\n", p.Keep, p.Gone, days)
			continue
		}
		var n int
		if err := conn.QueryRow(`SELECT COUNT(*) FROM tasks WHERE id = ?`, p.Gone).Scan(&n); err != nil {
			return 0, fmt.Errorf("check #%d: %w", p.Gone, err)
		}
		if n > 0 {
			fmt.Fprintf(out, "#%d/#%d gap %.1f days: #%d is already there, skip\n", p.Keep, p.Gone, days, p.Gone)
			continue
		}
		if err := conn.QueryRow(`SELECT COUNT(*) FROM tasks WHERE id = ?`, p.Keep).Scan(&n); err != nil {
			return 0, fmt.Errorf("check #%d: %w", p.Keep, err)
		}
		if n == 0 {
			fmt.Fprintf(out, "#%d/#%d gap %.1f days: kept #%d is gone, skip\n", p.Keep, p.Gone, days, p.Keep)
			continue
		}
		fmt.Fprintf(out, "#%d/#%d gap %.1f days: SPLIT, bring back #%d (%d links, %d circles), restore #%d\n",
			p.Keep, p.Gone, days, p.Gone, len(gone.Links), len(gone.Circles), p.Keep)
		todo = append(todo, plan{p, keep, gone})
	}
	if !apply {
		fmt.Fprintf(out, "%d pair(s) to split; dry run, nothing changed (add -apply)\n", len(todo))
		return len(todo), nil
	}
	tx, err := conn.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	for _, t := range todo {
		if err := split(tx, t.keep, t.gone, t.p, cutoff); err != nil {
			return 0, fmt.Errorf("#%d/#%d: %w", t.p.Keep, t.p.Gone, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	fmt.Fprintf(out, "split %d pair(s)\n", len(todo))
	return len(todo), nil
}

// backupTime is the newest write the backup holds. A link or circle with a
// later added_at was made after the merge, and stays.
func backupTime(bk *sql.DB) (int64, error) {
	var a, b int64
	if err := bk.QueryRow(`SELECT COALESCE(MAX(updated_at),0) FROM tasks`).Scan(&a); err != nil {
		return 0, err
	}
	if err := bk.QueryRow(`SELECT COALESCE(MAX(added_at),0) FROM task_messages`).Scan(&b); err != nil {
		return 0, err
	}
	return max(a, b), nil
}

func load(bk *sql.DB, id int64) (snap, error) {
	var s snap
	rows, err := bk.Query(`SELECT * FROM tasks WHERE id = ?`, id)
	if err != nil {
		return s, err
	}
	s.Cols, _ = rows.Columns()
	found := false
	for rows.Next() {
		s.Vals = make([]any, len(s.Cols))
		ptrs := make([]any, len(s.Cols))
		for i := range ptrs {
			ptrs[i] = &s.Vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			rows.Close()
			return s, err
		}
		for i, v := range s.Vals {
			if b, ok := v.([]byte); ok {
				s.Vals[i] = string(b) // TEXT stays TEXT
			}
		}
		found = true
	}
	rows.Close()
	if !found {
		return s, fmt.Errorf("not in the backup")
	}
	if err := bk.QueryRow(`SELECT description FROM tasks WHERE id = ?`, id).Scan(&s.Desc); err != nil {
		return s, err
	}
	lr, err := bk.Query(`SELECT chat_jid, message_id, role, added_at FROM task_messages WHERE task_id = ?`, id)
	if err != nil {
		return s, err
	}
	for lr.Next() {
		var l link
		if err := lr.Scan(&l.Chat, &l.Msg, &l.Role, &l.AddedAt); err != nil {
			lr.Close()
			return s, err
		}
		s.Links = append(s.Links, l)
	}
	lr.Close()
	cq := `SELECT circle_id, added_at, 'legacy', 0 FROM task_circles WHERE task_id = ?`
	if hasColumn(bk, "task_circles", "source") {
		cq = `SELECT circle_id, added_at, source, confidence FROM task_circles WHERE task_id = ?`
	}
	cr, err := bk.Query(cq, id)
	if err != nil {
		return s, err
	}
	for cr.Next() {
		var c circle
		if err := cr.Scan(&c.ID, &c.AddedAt, &c.Source, &c.Confidence); err != nil {
			cr.Close()
			return s, err
		}
		s.Circles = append(s.Circles, c)
	}
	cr.Close()
	if s.Children, err = ids(bk, `SELECT id FROM tasks WHERE parent_id = ?`, id); err != nil {
		return s, err
	}
	if s.Meetings, err = ids(bk, `SELECT id FROM meeting_items WHERE task_id = ?`, id); err != nil {
		return s, err
	}
	err = bk.QueryRow(`SELECT COALESCE(MIN(m.timestamp),0), COALESCE(MAX(m.timestamp),0)
		FROM task_messages tm JOIN messages m ON m.id = tm.message_id AND m.chat_jid = tm.chat_jid
		WHERE tm.task_id = ? AND tm.role IN ('origin', ?)`, id, extract.RoleEvidence).Scan(&s.First, &s.Last)
	return s, err
}

func ids(q *sql.DB, query string, arg int64) ([]int64, error) {
	rows, err := q.Query(query, arg)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

func (s snap) val(col string) any {
	for i, c := range s.Cols {
		if c == col {
			return s.Vals[i]
		}
	}
	return nil
}

func split(tx *sql.Tx, keep, gone snap, p pair, cutoff int64) error {
	// 1. The removed theme comes back as it was, with the columns both
	// schemas have.
	live := map[string]bool{}
	rows, err := tx.Query(`SELECT name FROM pragma_table_info('tasks')`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var n string
		rows.Scan(&n)
		live[n] = true
	}
	rows.Close()
	var cols []string
	var vals []any
	for i, c := range gone.Cols {
		if live[c] {
			cols = append(cols, c)
			vals = append(vals, gone.Vals[i])
		}
	}
	q := `INSERT INTO tasks (` + strings.Join(cols, ", ") + `) VALUES (?` +
		strings.Repeat(", ?", len(cols)-1) + `)`
	if _, err := tx.Exec(q, vals...); err != nil {
		return fmt.Errorf("re-create #%d: %w", p.Gone, err)
	}
	for _, l := range gone.Links {
		if _, err := tx.Exec(`INSERT OR IGNORE INTO task_messages (task_id, chat_jid, message_id, role, added_at)
			VALUES (?, ?, ?, ?, ?)`, p.Gone, l.Chat, l.Msg, l.Role, l.AddedAt); err != nil {
			return err
		}
	}
	var hasSource int
	tx.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('task_circles') WHERE name = 'source'`).Scan(&hasSource)
	for _, c := range gone.Circles {
		q, args := `INSERT OR IGNORE INTO task_circles (task_id, circle_id, added_at)
			SELECT ?, id, ? FROM circles WHERE id = ?`, []any{p.Gone, c.AddedAt, c.ID}
		if hasSource > 0 {
			q, args = `INSERT OR IGNORE INTO task_circles (task_id, circle_id, added_at, source, confidence)
			SELECT ?, id, ?, ?, ? FROM circles WHERE id = ?`, []any{p.Gone, c.AddedAt, c.Source, c.Confidence, c.ID}
		}
		if _, err := tx.Exec(q, args...); err != nil {
			return err
		}
	}
	for _, id := range gone.Children {
		if _, err := tx.Exec(`UPDATE tasks SET parent_id = ? WHERE id = ? AND parent_id = ?`, p.Gone, id, p.Keep); err != nil {
			return err
		}
	}
	for _, id := range gone.Meetings {
		if _, err := tx.Exec(`UPDATE meeting_items SET task_id = ? WHERE id = ? AND task_id = ?`, p.Gone, id, p.Keep); err != nil {
			return err
		}
	}

	// 2. The kept theme drops what came from the removed one: a link to a
	// message of the removed theme that the kept theme did not have, and
	// that is not newer than the backup.
	keepHas := map[[3]string]bool{}
	for _, l := range keep.Links {
		keepHas[[3]string{l.Chat, l.Msg, l.Role}] = true
	}
	for _, l := range gone.Links {
		for _, role := range []string{l.Role, extract.RoleEvidence} {
			if keepHas[[3]string{l.Chat, l.Msg, role}] {
				continue
			}
			if _, err := tx.Exec(`DELETE FROM task_messages WHERE task_id = ? AND chat_jid = ?
				AND message_id = ? AND role = ? AND added_at <= ?`,
				p.Keep, l.Chat, l.Msg, role, cutoff); err != nil {
				return err
			}
		}
	}
	keepCircle := map[int64]bool{}
	for _, c := range keep.Circles {
		keepCircle[c.ID] = true
	}
	for _, c := range gone.Circles {
		if keepCircle[c.ID] {
			continue
		}
		if _, err := tx.Exec(`DELETE FROM task_circles WHERE task_id = ? AND circle_id = ? AND added_at <= ?`,
			p.Keep, c.ID, cutoff); err != nil {
			return err
		}
	}

	// 3. The kept theme's own fields come back. Item lines added since the
	// backup (in neither theme then) stay.
	var nowDesc string
	if err := tx.QueryRow(`SELECT description FROM tasks WHERE id = ?`, p.Keep).Scan(&nowDesc); err != nil {
		return err
	}
	old := map[string]bool{}
	for _, l := range extract.ItemLines(keep.Desc) {
		old[l] = true
	}
	for _, l := range extract.ItemLines(gone.Desc) {
		old[l] = true
	}
	var added []string
	for _, l := range extract.ItemLines(nowDesc) {
		if !old[l] {
			old[l] = true
			added = append(added, l)
		}
	}
	desc := extract.AppendItemLines(keep.Desc, added)
	_, err = tx.Exec(`UPDATE tasks SET description = ?, kind = ?, assignee_jid = ?, creator_jid = ?,
		due_at = ?, priority = ?, confidence = ?, updated_at = ? WHERE id = ?`,
		desc, keep.val("kind"), keep.val("assignee_jid"), keep.val("creator_jid"),
		keep.val("due_at"), keep.val("priority"), keep.val("confidence"), time.Now().Unix(), p.Keep)
	return err
}

// hasColumn reports whether table has column (false on any error).
func hasColumn(d *sql.DB, table, column string) bool {
	var n int
	d.QueryRow(`SELECT COUNT(*) FROM pragma_table_info(?) WHERE name = ?`, table, column).Scan(&n)
	return n > 0
}
