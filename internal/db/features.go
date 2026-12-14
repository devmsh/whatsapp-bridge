package db

import (
	"database/sql"
	"sort"
)

// Feature flags turn a whole feature on or off. The code stays; only the
// switch changes. A flag is stored in sync_state as "feature:<name>" = "1"
// or "0". With no stored value, the default below is used.

// FeatureMeetings is the meetings feature: the meeting finder, the meeting
// pages and bars in the UI, and the meeting tools for the agent.
const FeatureMeetings = "meetings"

// featureDefaults lists every known flag and its default.
var featureDefaults = map[string]bool{
	FeatureMeetings: false, // turned off on 2026-12-02
}

// KnownFeature reports whether name is a flag this build knows.
func KnownFeature(name string) bool {
	_, ok := featureDefaults[name]
	return ok
}

// FeatureOnDB reads a flag with a plain *sql.DB (the MCP server has no Store).
func FeatureOnDB(q *sql.DB, name string) bool {
	var v string
	if q != nil && q.QueryRow(`SELECT value FROM sync_state WHERE key = ?`, "feature:"+name).Scan(&v) == nil {
		switch v {
		case "1":
			return true
		case "0":
			return false
		}
	}
	return featureDefaults[name]
}

// FeatureOn reports whether a feature is on.
func (s *Store) FeatureOn(name string) bool { return FeatureOnDB(s.DB, name) }

// SetFeature turns a feature on or off.
func (s *Store) SetFeature(name string, on bool) error {
	v := "0"
	if on {
		v = "1"
	}
	return s.PutSyncState("feature:"+name, v)
}

// Features returns every known flag with its current value.
func (s *Store) Features() map[string]bool {
	names := make([]string, 0, len(featureDefaults))
	for n := range featureDefaults {
		names = append(names, n)
	}
	sort.Strings(names)
	out := make(map[string]bool, len(names))
	for _, n := range names {
		out[n] = s.FeatureOn(n)
	}
	return out
}
