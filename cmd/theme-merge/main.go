// Command theme-merge joins open themes that are the same piece of work.
//
// Before fix/theme-split, an item whose direction differed from the open
// theme the model named made a second theme with the same title. This tool
// finds open themes of one chat with the same title (extract.TitleKey: case,
// spaces, marks and Arabic letter forms set aside). In a group the assignee
// must match too, the same rule the pipeline uses.
//
// For each set it keeps the oldest theme (the first kind wins) and moves into
// it, from every other theme: the item lines, the message links (an origin
// becomes an evidence link), the circles, sub-tasks and meeting items. A
// "yes" from review is kept: if a merged theme was accepted, the kept one is
// accepted too. Then the merged theme is deleted.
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
	"log"
	"sort"
	"strings"
	"time"

	_ "github.com/mattn/go-sqlite3"

	"whatsapp-bridge-v2/internal/extract"
)

type theme struct {
	ID       int64
	Title    string
	Desc     string
	Chat     string
	Assignee string
	Kind     string
	Review   string
	Created  int64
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

	sets, err := findSets(conn)
	if err != nil {
		log.Fatalf("read themes: %v", err)
	}
	if len(sets) == 0 {
		fmt.Println("no duplicate open themes")
		return
	}
	moved := 0
	for _, set := range sets {
		keep := set[0]
		fmt.Printf("chat %s  %q\n", keep.Chat, keep.Title)
		fmt.Printf("  keep  #%d kind=%s review=%s assignee=%s\n", keep.ID, keep.Kind, keep.Review, keep.Assignee)
		for _, d := range set[1:] {
			fmt.Printf("  merge #%d kind=%s review=%s assignee=%s\n", d.ID, d.Kind, d.Review, d.Assignee)
		}
		if *apply {
			if err := merge(conn, keep, set[1:]); err != nil {
				log.Fatalf("merge into #%d: %v", keep.ID, err)
			}
			moved += len(set) - 1
		}
	}
	if *apply {
		fmt.Printf("merged %d theme(s) into %d\n", moved, len(sets))
	} else {
		fmt.Printf("%d set(s) found; dry run, nothing changed (add -apply)\n", len(sets))
	}
}

// findSets groups the open top-level themes by chat and title key (and by
// assignee in a group). Each set is sorted oldest first.
func findSets(conn *sql.DB) ([][]theme, error) {
	rows, err := conn.Query(`SELECT id, title, description, origin_chat_jid, assignee_jid,
		kind, review_status, created_at FROM tasks
		WHERE status IN ('open','in_progress') AND review_status != 'rejected'
		  AND parent_id IS NULL AND origin_chat_jid != ''`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	groups := map[string][]theme{}
	for rows.Next() {
		var t theme
		if err := rows.Scan(&t.ID, &t.Title, &t.Desc, &t.Chat, &t.Assignee, &t.Kind, &t.Review, &t.Created); err != nil {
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
		if len(g) < 2 {
			continue
		}
		sort.Slice(g, func(i, j int) bool { return g[i].ID < g[j].ID })
		out = append(out, g)
	}
	sort.Slice(out, func(i, j int) bool { return out[i][0].ID < out[j][0].ID })
	return out, nil
}

// merge moves everything of dups into keep, in one transaction.
func merge(conn *sql.DB, keep theme, dups []theme) error {
	tx, err := conn.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	desc := keep.Desc
	have := map[string]bool{}
	for _, l := range extract.ItemLines(desc) {
		have[l] = true
	}
	accepted := keep.Review == "accepted"
	for _, d := range dups {
		var add []string
		for _, l := range extract.ItemLines(d.Desc) {
			if !have[l] {
				have[l] = true
				add = append(add, l)
			}
		}
		desc = extract.AppendItemLines(desc, add)
		if d.Review == "accepted" {
			accepted = true
		}
		stmts := []string{
			// An origin of the merged theme is one item of the kept one.
			`INSERT OR IGNORE INTO task_messages (task_id, chat_jid, message_id, role, added_at)
			 SELECT ?1, chat_jid, message_id,
			        CASE role WHEN 'origin' THEN '` + extract.RoleEvidence + `' ELSE role END, added_at
			 FROM task_messages WHERE task_id = ?2`,
			`INSERT OR IGNORE INTO task_circles (task_id, circle_id, added_at)
			 SELECT ?1, circle_id, added_at FROM task_circles WHERE task_id = ?2`,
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
	review := keep.Review
	if accepted {
		review = "accepted"
	}
	if _, err := tx.Exec(`UPDATE tasks SET description = ?, review_status = ?, updated_at = ? WHERE id = ?`,
		desc, review, time.Now().Unix(), keep.ID); err != nil {
		return err
	}
	return tx.Commit()
}
