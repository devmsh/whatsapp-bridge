package db

import (
	"database/sql"
	"strings"
)

// modelErrorPrefixes are the starts of error texts that a model call can
// return as if they were its answer. Such text must never be saved as a
// purpose, a profile or a briefing.
var modelErrorPrefixes = []string{
	"Claude Code returned an error",
	"query failed",
	"Failed to authenticate",
}

// IsModelError says if a model answer is really an error message.
func IsModelError(text string) bool {
	t := strings.TrimSpace(text)
	for _, p := range modelErrorPrefixes {
		if strings.HasPrefix(t, p) {
			return true
		}
	}
	return false
}

// modelErrorWhere is the SQL test for the same prefixes on one column.
func modelErrorWhere(col string) (string, []any) {
	parts := make([]string, 0, len(modelErrorPrefixes))
	args := make([]any, 0, len(modelErrorPrefixes))
	for _, p := range modelErrorPrefixes {
		parts = append(parts, "ltrim("+col+") LIKE ? ESCAPE '\\'")
		esc := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(p)
		args = append(args, esc+"%")
	}
	return "(" + strings.Join(parts, " OR ") + ")", args
}

// ClearModelErrors removes model error text that was saved as content:
//   - a profile (purpose) keeps its row, but the text moves to the error
//     field and the status becomes "error" (the UI shows "Not ready yet."
//     and the refresh scan tries it again after a short wait);
//   - a circle briefing row is deleted, so the next refresh writes a new one.
//
// It is safe to run on every start. It returns how many rows it changed.
func ClearModelErrors(db *sql.DB) (profiles, digests int64, err error) {
	where, args := modelErrorWhere("description")
	res, err := db.Exec(`UPDATE entity_profiles
		SET error = description, description = '', status = 'error'
		WHERE source = 'auto' AND `+where, args...)
	if err != nil {
		return 0, 0, err
	}
	profiles, _ = res.RowsAffected()

	where, args = modelErrorWhere("summary")
	res, err = db.Exec(`DELETE FROM circle_digests WHERE `+where, args...)
	if err != nil {
		return profiles, 0, err
	}
	digests, _ = res.RowsAffected()
	return profiles, digests, nil
}
