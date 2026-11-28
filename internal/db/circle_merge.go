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
	SourceID     int64  `json:"source_id"`
	SourceName   string `json:"source_name"`
	TargetID     int64  `json:"target_id"`
	TargetName   string `json:"target_name"`
	Members      int    `json:"members"`        // members of the source that are new in the target
	SubCircles   int    `json:"sub_circles"`    // sub-circles of the source that now sit under the target
	Tasks        int    `json:"tasks"`          // tasks newly pinned to the target
	Meetings     int    `json:"meetings"`       // meetings newly linked to the target
	Keywords     int    `json:"keywords"`       // keywords newly added to the target
	WasSubCircle bool   `json:"was_sub_circle"` // the source was a direct sub-circle of the target
	DryRun       bool   `json:"dry_run"`
}

// ErrMergeLoop is returned when the target sits inside the source. Merging
// would make the target contain itself.
var ErrMergeLoop = errors.New("that circle is inside this one; merge the other way")

// MergeCircle moves everything from the source circle into the target circle
// and deletes the source. It runs in one transaction.
//
//   - Members (groups, contacts, sub-circles) move with no duplicates.
//   - The source's sub-circles become the target's sub-circles.
//   - Every "circle" link to the source is removed (the target's link too,
//     when the source was its sub-circle).
//   - Task pins and meeting links move with no duplicates.
//   - Keywords are joined; the target keeps its name and color.
//
// It refuses when the target is the source or sits inside the source.
// With dryRun the work is rolled back and only the counts come back.
func (s *Store) MergeCircle(sourceID, targetID int64, dryRun bool) (*MergeResult, error) {
	if sourceID == targetID {
		return nil, fmt.Errorf("a circle cannot merge into itself")
	}
	src, err := s.GetCircle(sourceID)
	if err != nil {
		return nil, err
	}
	dst, err := s.GetCircle(targetID)
	if err != nil {
		return nil, err
	}
	if src == nil || dst == nil {
		return nil, fmt.Errorf("circle not found")
	}
	if s.circleReaches(sourceID, targetID) {
		return nil, ErrMergeLoop
	}

	res := &MergeResult{SourceID: src.ID, SourceName: src.Name, TargetID: dst.ID,
		TargetName: dst.Name, DryRun: dryRun}

	tx, err := s.DB.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	srcRef := strconv.FormatInt(sourceID, 10)
	var n int
	if tx.QueryRow(`SELECT COUNT(*) FROM circle_members WHERE circle_id = ? AND member_type = ? AND member_ref = ?`,
		targetID, MemberCircle, srcRef).Scan(&n) == nil && n > 0 {
		res.WasSubCircle = true
	}

	now := time.Now().Unix()
	count := func(r sql.Result) int {
		k, _ := r.RowsAffected()
		return int(k)
	}

	// Members. The loop check above means no sub-circle of the source can
	// reach the target, so moving them never makes a loop.
	r, err := tx.Exec(`INSERT OR IGNORE INTO circle_members (circle_id, member_type, member_ref, added_at)
		SELECT ?, member_type, member_ref, ? FROM circle_members
		WHERE circle_id = ? AND member_type != ?`, targetID, now, sourceID, MemberCircle)
	if err != nil {
		return nil, err
	}
	res.Members = count(r)
	r, err = tx.Exec(`INSERT OR IGNORE INTO circle_members (circle_id, member_type, member_ref, added_at)
		SELECT ?, member_type, member_ref, ? FROM circle_members
		WHERE circle_id = ? AND member_type = ? AND member_ref != ?`,
		targetID, now, sourceID, MemberCircle, strconv.FormatInt(targetID, 10))
	if err != nil {
		return nil, err
	}
	res.SubCircles = count(r)

	// Every link to the source goes away, from its parents and anyone else.
	if _, err := tx.Exec(`DELETE FROM circle_members WHERE member_type = ? AND member_ref = ?`,
		MemberCircle, srcRef); err != nil {
		return nil, err
	}

	r, err = tx.Exec(`INSERT OR IGNORE INTO task_circles (task_id, circle_id, added_at)
		SELECT task_id, ?, added_at FROM task_circles WHERE circle_id = ?`, targetID, sourceID)
	if err != nil {
		return nil, err
	}
	res.Tasks = count(r)

	r, err = tx.Exec(`INSERT OR IGNORE INTO meeting_circles (meeting_id, circle_id, added_at)
		SELECT meeting_id, ?, added_at FROM meeting_circles WHERE circle_id = ?`, targetID, sourceID)
	if err != nil {
		return nil, err
	}
	res.Meetings = count(r)

	// Keywords: the target's first, then the source's new ones.
	kws := append([]string{}, dst.Keywords...)
	seen := map[string]bool{}
	for _, k := range kws {
		seen[strings.ToLower(k)] = true
	}
	for _, k := range src.Keywords {
		if !seen[strings.ToLower(k)] {
			seen[strings.ToLower(k)] = true
			kws = append(kws, k)
			res.Keywords++
		}
	}
	if _, err := tx.Exec(`UPDATE circles SET keywords = ?, updated_at = ? WHERE id = ?`,
		encodeKeywords(kws), now, targetID); err != nil {
		return nil, err
	}

	// Remove the source and its own rows. The foreign keys cascade too, but
	// do it by hand so it works even when foreign keys are off.
	for _, q := range []string{
		`DELETE FROM circle_members WHERE circle_id = ?`,
		`DELETE FROM task_circles WHERE circle_id = ?`,
		`DELETE FROM meeting_circles WHERE circle_id = ?`,
		`DELETE FROM circle_digests WHERE circle_id = ?`,
		`DELETE FROM circles WHERE id = ?`,
	} {
		if _, err := tx.Exec(q, sourceID); err != nil {
			return nil, err
		}
	}
	// The target's digest is kept: it refreshes by itself after new messages,
	// and deleting it would start a new AI run at once.
	if _, err := tx.Exec(`DELETE FROM entity_profiles WHERE entity_type = 'circle' AND entity_ref = ?`, srcRef); err != nil {
		return nil, err
	}

	if dryRun {
		return res, nil // the deferred Rollback undoes it all
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return res, nil
}
