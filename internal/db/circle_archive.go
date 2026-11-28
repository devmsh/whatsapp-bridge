package db

import (
	"database/sql"
	"strconv"
	"time"
)

// Archive a circle.
//
// An archived circle keeps everything: its members, its tasks, its meetings
// and its chats. It is only left out:
//   - of the circle tree's main list and the circle filters (the web UI),
//   - of counts and roll-ups (LoadCircleGraph drops its nesting links),
//   - of the circle model (it claims no person, so no DM goes to it and a
//     person it shared with one other circle is now fully in that one).
//     Two places still count it: its own page and chats (LoadCircleModelFor),
//     and Unsorted chats (its people are sorted, not loose),
//   - of suggestions and of the circle the AI may pick for a new task.
//
// It can still be opened by its URL, and Restore brings it back.
//
// Sub-circles: archiving one circle never hides another. Its sub-circles move
// up to its parents (or to the top level when it has none). Its own link to
// its parents stays, so Restore puts it back in the same place. The moved
// sub-circles do not move back on Restore.

// ArchiveResult says what an archive changed.
type ArchiveResult struct {
	ArchivedAt int64   `json:"archived_at"`
	MovedUp    []int64 `json:"moved_up"` // sub-circles that moved to the parents
}

// ArchiveCircle archives a circle and moves its sub-circles up. It returns
// sql.ErrNoRows when the circle does not exist. Archiving an archived circle
// changes nothing and keeps the first date.
func (s *Store) ArchiveCircle(id int64) (*ArchiveResult, error) {
	tx, err := s.DB.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	var at int64
	if err := tx.QueryRow(`SELECT archived_at FROM circles WHERE id = ?`, id).Scan(&at); err != nil {
		return nil, err
	}
	res := &ArchiveResult{ArchivedAt: at, MovedUp: []int64{}}
	if at > 0 {
		return res, nil
	}
	now := time.Now().Unix()
	res.ArchivedAt = now
	ref := strconv.FormatInt(id, 10)

	parents, err := queryInt64s(tx, `SELECT circle_id FROM circle_members WHERE member_type = 'circle' AND member_ref = ?`, ref)
	if err != nil {
		return nil, err
	}
	kids, err := queryStringsTx(tx, `SELECT member_ref FROM circle_members WHERE circle_id = ? AND member_type = 'circle'`, id)
	if err != nil {
		return nil, err
	}
	for _, k := range kids {
		for _, p := range parents {
			// p already reaches k through id, so this adds no loop.
			if _, err := tx.Exec(`INSERT OR IGNORE INTO circle_members (circle_id, member_type, member_ref, added_at, source)
				VALUES (?, 'circle', ?, ?, 'manual')`, p, k, now); err != nil {
				return nil, err
			}
		}
		if cid, err := strconv.ParseInt(k, 10, 64); err == nil {
			res.MovedUp = append(res.MovedUp, cid)
		}
	}
	if _, err := tx.Exec(`DELETE FROM circle_members WHERE circle_id = ? AND member_type = 'circle'`, id); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(`UPDATE circles SET archived_at = ?, updated_at = ? WHERE id = ?`, now, now, id); err != nil {
		return nil, err
	}
	return res, tx.Commit()
}

// UnarchiveCircle restores an archived circle. It returns sql.ErrNoRows when
// the circle does not exist.
func (s *Store) UnarchiveCircle(id int64) error {
	r, err := s.DB.Exec(`UPDATE circles SET archived_at = 0, updated_at = ? WHERE id = ?`, time.Now().Unix(), id)
	if err != nil {
		return err
	}
	if n, _ := r.RowsAffected(); n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// ListActiveCircles is ListCircles without the archived circles. Use it for
// anything that suggests a circle or picks one by itself.
func (s *Store) ListActiveCircles() ([]Circle, error) {
	all, err := s.ListCircles()
	out := make([]Circle, 0, len(all))
	for _, c := range all {
		if c.ArchivedAt == 0 {
			out = append(out, c)
		}
	}
	return out, err
}

type querier interface {
	Query(query string, args ...any) (*sql.Rows, error)
}

func queryInt64s(q querier, query string, args ...any) ([]int64, error) {
	rows, err := q.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []int64{}
	for rows.Next() {
		var v int64
		if err := rows.Scan(&v); err != nil {
			return out, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}
