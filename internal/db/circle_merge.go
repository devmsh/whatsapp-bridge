package db

import (
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// MergeResult says what a merge moved (or would move, in a dry run).
type MergeResult struct {
	SourceID      int64    `json:"source_id"`
	SourceName    string   `json:"source_name"`
	TargetID      int64    `json:"target_id"`
	TargetName    string   `json:"target_name"`
	Members       int      `json:"members"`        // members of the source that are new in the target
	SubCircles    int      `json:"sub_circles"`    // sub-circles of the source that now sit under the target
	Parents       int      `json:"parents"`        // other parents of the source that now hold the target
	DroppedLinks  []string `json:"dropped_links"`  // parents that cannot hold the target (it would make a loop)
	Tasks         int      `json:"tasks"`          // tasks newly pinned to the target
	Meetings      int      `json:"meetings"`       // meetings newly linked to the target
	Keywords      int      `json:"keywords"`       // keywords newly added to the target
	WasSubCircle  bool     `json:"was_sub_circle"` // the source was a direct sub-circle of the target
	DryRun        bool     `json:"dry_run"`
	parentsToLink []int64
	keywords      []string
}

// ErrMergeLoop is returned when the target sits inside the source. Merging
// would make the target contain itself.
var ErrMergeLoop = errors.New("that circle is inside this one; merge the other way")

// MergeCircle moves everything from the source circle into the target circle
// and deletes the source. It runs in one transaction.
//
//   - Members (groups, contacts) move with no duplicates.
//   - The source's sub-circles become the target's sub-circles.
//   - The source's other parents now hold the target instead, unless that
//     makes a loop; those links are dropped and listed.
//   - Every "circle" link to the source is removed.
//   - Task pins and meeting links move with no duplicates.
//   - Keywords are joined; the target keeps its name and color.
//
// It refuses when the target is the source or sits inside the source.
// With dryRun nothing is written: the counts come from reads only.
func (s *Store) MergeCircle(sourceID, targetID int64, dryRun bool) (*MergeResult, error) {
	if sourceID == targetID {
		return nil, fmt.Errorf("a circle cannot merge into itself")
	}
	if dryRun {
		return s.planMerge(s.DB.QueryRow, s.DB.Query, sourceID, targetID, true)
	}

	tx, err := s.DB.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	// Take the write lock first, so the plan and the writes see the same data.
	if _, err := tx.Exec(`UPDATE circles SET updated_at = updated_at WHERE id = ?`, targetID); err != nil {
		return nil, err
	}
	res, err := s.planMerge(tx.QueryRow, tx.Query, sourceID, targetID, false)
	if err != nil {
		return nil, err
	}

	now := time.Now().Unix()
	srcRef := strconv.FormatInt(sourceID, 10)
	dstRef := strconv.FormatInt(targetID, 10)
	steps := []struct {
		q    string
		args []any
	}{
		// Members and sub-circles. The loop check means no sub-circle of the
		// source can reach the target, so moving them never makes a loop.
		{`INSERT OR IGNORE INTO circle_members (circle_id, member_type, member_ref, added_at, source)
			SELECT ?, member_type, member_ref, ?, source FROM circle_members
			WHERE circle_id = ? AND NOT (member_type = ? AND member_ref = ?)`,
			[]any{targetID, now, sourceID, MemberCircle, dstRef}},
		// A contact added by hand stays 'manual' in the target, also when
		// the target had it as an automatic one.
		{`UPDATE circle_members SET source = 'manual'
			WHERE circle_id = ? AND member_type = 'contact' AND source != 'manual' AND member_ref IN (
				SELECT member_ref FROM circle_members WHERE circle_id = ? AND member_type = 'contact' AND source = 'manual')`,
			[]any{targetID, sourceID}},
		{`UPDATE task_circles SET source = 'manual'
			WHERE circle_id = ? AND source != 'manual' AND task_id IN (
				SELECT task_id FROM task_circles WHERE circle_id = ? AND source = 'manual')`,
			[]any{targetID, sourceID}},
		{`INSERT OR IGNORE INTO task_circles (task_id, circle_id, added_at, source, confidence)
			SELECT task_id, ?, added_at, source, confidence FROM task_circles WHERE circle_id = ?`, []any{targetID, sourceID}},
		{`INSERT OR IGNORE INTO meeting_circles (meeting_id, circle_id, added_at)
			SELECT meeting_id, ?, added_at FROM meeting_circles WHERE circle_id = ?`, []any{targetID, sourceID}},
		{`UPDATE circles SET keywords = ?, updated_at = ? WHERE id = ?`,
			[]any{encodeKeywords(res.keywords), now, targetID}},
	}
	for _, p := range res.parentsToLink {
		steps = append(steps, struct {
			q    string
			args []any
		}{`INSERT OR IGNORE INTO circle_members (circle_id, member_type, member_ref, added_at)
			VALUES (?, ?, ?, ?)`, []any{p, MemberCircle, dstRef, now}})
	}
	// Remove every link to the source, then the source and its own rows. The
	// foreign keys cascade too, but do it by hand so it works without them.
	// The target's digest is kept: it refreshes by itself after new
	// messages, and deleting it would start a new AI run at once.
	for _, q := range []string{
		`DELETE FROM circle_members WHERE circle_id = ?1 OR (member_type = 'circle' AND member_ref = ?2)`,
		`DELETE FROM task_circles WHERE circle_id = ?1`,
		`DELETE FROM meeting_circles WHERE circle_id = ?1`,
		`DELETE FROM circle_digests WHERE circle_id = ?1`,
		`DELETE FROM entity_profiles WHERE entity_type = 'circle' AND entity_ref = ?2`,
		`DELETE FROM circles WHERE id = ?1`,
	} {
		steps = append(steps, struct {
			q    string
			args []any
		}{q, []any{sourceID, srcRef}})
	}
	for _, st := range steps {
		if _, err := tx.Exec(st.q, st.args...); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return res, nil
}

// planMerge works out a merge with reads only.
func (s *Store) planMerge(
	queryRow func(string, ...any) *sql.Row,
	query func(string, ...any) (*sql.Rows, error),
	sourceID, targetID int64, dryRun bool,
) (*MergeResult, error) {
	load := func(id int64) (*Circle, error) {
		c := &Circle{}
		var kw string
		err := queryRow(`SELECT id, name, keywords FROM circles WHERE id = ?`, id).Scan(&c.ID, &c.Name, &kw)
		if err != nil {
			return nil, fmt.Errorf("circle not found")
		}
		c.Keywords = parseKeywords(kw)
		return c, nil
	}
	src, err := load(sourceID)
	if err != nil {
		return nil, err
	}
	dst, err := load(targetID)
	if err != nil {
		return nil, err
	}

	children := func(id int64) []int64 {
		out := []int64{}
		rows, err := query(`SELECT member_ref FROM circle_members WHERE circle_id = ? AND member_type = ?`, id, MemberCircle)
		if err != nil {
			return out
		}
		defer rows.Close()
		for rows.Next() {
			var ref string
			if rows.Scan(&ref) == nil {
				if c, err := strconv.ParseInt(ref, 10, 64); err == nil {
					out = append(out, c)
				}
			}
		}
		return out
	}
	reaches := func(from, to int64) bool {
		seen := map[int64]bool{}
		stack := []int64{from}
		for len(stack) > 0 {
			cur := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			if cur == to {
				return true
			}
			if seen[cur] {
				continue
			}
			seen[cur] = true
			stack = append(stack, children(cur)...)
		}
		return false
	}
	if reaches(sourceID, targetID) {
		return nil, ErrMergeLoop
	}

	res := &MergeResult{SourceID: src.ID, SourceName: src.Name, TargetID: dst.ID,
		TargetName: dst.Name, DryRun: dryRun, DroppedLinks: []string{}}
	srcRef := strconv.FormatInt(sourceID, 10)
	dstRef := strconv.FormatInt(targetID, 10)
	count := func(q string, args ...any) int {
		var n int
		queryRow(q, args...).Scan(&n)
		return n
	}

	res.Members = count(`SELECT COUNT(*) FROM circle_members s WHERE s.circle_id = ?1 AND s.member_type != 'circle'
		AND NOT EXISTS (SELECT 1 FROM circle_members t WHERE t.circle_id = ?2
		                AND t.member_type = s.member_type AND t.member_ref = s.member_ref)`, sourceID, targetID)
	res.SubCircles = count(`SELECT COUNT(*) FROM circle_members s WHERE s.circle_id = ?1 AND s.member_type = 'circle'
		AND s.member_ref != ?3
		AND NOT EXISTS (SELECT 1 FROM circle_members t WHERE t.circle_id = ?2
		                AND t.member_type = 'circle' AND t.member_ref = s.member_ref)`, sourceID, targetID, dstRef)
	res.Tasks = count(`SELECT COUNT(*) FROM task_circles s WHERE s.circle_id = ?1
		AND NOT EXISTS (SELECT 1 FROM task_circles t WHERE t.circle_id = ?2 AND t.task_id = s.task_id)`, sourceID, targetID)
	res.Meetings = count(`SELECT COUNT(*) FROM meeting_circles s WHERE s.circle_id = ?1
		AND NOT EXISTS (SELECT 1 FROM meeting_circles t WHERE t.circle_id = ?2 AND t.meeting_id = s.meeting_id)`, sourceID, targetID)

	// Parents of the source. The target's own link just goes away. Any other
	// parent now holds the target, unless the target (or what moves into it)
	// already holds that parent: then the link would make a loop.
	rows, err := query(`SELECT m.circle_id, c.name FROM circle_members m JOIN circles c ON c.id = m.circle_id
		WHERE m.member_type = 'circle' AND m.member_ref = ? ORDER BY c.name`, srcRef)
	if err != nil {
		return nil, err
	}
	type parent struct {
		id   int64
		name string
	}
	var parents []parent
	for rows.Next() {
		var p parent
		if rows.Scan(&p.id, &p.name) == nil {
			parents = append(parents, p)
		}
	}
	rows.Close()
	for _, p := range parents {
		if p.id == targetID {
			res.WasSubCircle = true
			continue
		}
		if reaches(targetID, p.id) || reaches(sourceID, p.id) {
			res.DroppedLinks = append(res.DroppedLinks, p.name)
			continue
		}
		res.parentsToLink = append(res.parentsToLink, p.id)
		if count(`SELECT COUNT(*) FROM circle_members WHERE circle_id = ? AND member_type = 'circle' AND member_ref = ?`,
			p.id, dstRef) == 0 {
			res.Parents++
		}
	}

	// Keywords: the target's first, then the source's new ones.
	res.keywords = append([]string{}, dst.Keywords...)
	seen := map[string]bool{}
	for _, k := range res.keywords {
		seen[strings.ToLower(k)] = true
	}
	for _, k := range src.Keywords {
		if !seen[strings.ToLower(k)] {
			seen[strings.ToLower(k)] = true
			res.keywords = append(res.keywords, k)
			res.Keywords++
		}
	}
	return res, nil
}

// NewMember is one group or contact to add to a circle.
type NewMember struct {
	Type string `json:"type"`
	Ref  string `json:"ref"`
}

// AddMembers adds groups and contacts to a circle in one transaction. A
// group does NOT bring its people in as contacts any more: which circle a
// person is in is computed from the groups (see circle_model.go). A contact
// given here was chosen by hand, so it is 'manual'.
// It returns how many of the given members were new.
func (s *Store) AddMembers(circleID int64, members []NewMember) (int, error) {
	tx, err := s.DB.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	now := time.Now().Unix()
	insert := `INSERT INTO circle_members (circle_id, member_type, member_ref, added_at, source) VALUES (?,?,?,?,'manual')
		ON CONFLICT(circle_id, member_type, member_ref) DO NOTHING`
	promote := `UPDATE circle_members SET source = 'manual' WHERE circle_id = ? AND member_type = ? AND member_ref = ?`
	added := 0
	for _, m := range members {
		if m.Ref == "" || (m.Type != MemberGroup && m.Type != MemberContact) {
			continue
		}
		r, err := tx.Exec(insert, circleID, m.Type, m.Ref, now)
		if err != nil {
			return 0, err
		}
		if n, _ := r.RowsAffected(); n > 0 {
			added++
		} else if _, err := tx.Exec(promote, circleID, m.Type, m.Ref); err != nil {
			return 0, err
		}
	}
	return added, tx.Commit()
}
