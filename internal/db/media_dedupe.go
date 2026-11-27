package db

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"sort"
)

// MediaCopy is a media file (and its thumbnail) that a message already saved.
type MediaCopy struct {
	MediaPath     string
	ThumbnailPath string
}

// MediaCopiesBySHA256 returns the saved files of messages that have the same
// media hash, oldest message first. The caller checks which file still exists
// on disk. It returns an empty slice (never nil) when there is no match.
//
// Only messages in chats that are NOT hidden count. A hidden chat's files can
// be deleted by a purge at any time; if a new message pointed to such a file,
// a purge running at the same moment could delete it under the new message.
// A file that a normal chat also uses is never deleted by a purge.
func (s *Store) MediaCopiesBySHA256(sha string) []MediaCopy {
	out := []MediaCopy{}
	if sha == "" {
		return out
	}
	rows, err := s.DB.Query(`SELECT media_path, MAX(thumbnail_path) FROM messages
		WHERE media_sha256 = ? AND media_path != ''
		  AND chat_jid NOT IN (SELECT chat_jid FROM hidden_chats)
		GROUP BY media_path ORDER BY MIN(timestamp) LIMIT 5`, sha)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var c MediaCopy
		if rows.Scan(&c.MediaPath, &c.ThumbnailPath) == nil {
			out = append(out, c)
		}
	}
	return out
}

// MediaPathInUse reports whether any message still points to path, as its
// media file or its thumbnail. Code that deletes a media file must check this
// first, because many messages can share one file.
func (s *Store) MediaPathInUse(path string) bool {
	var n int
	err := s.DB.QueryRow(`SELECT 1 FROM messages WHERE media_path = ? OR thumbnail_path = ? LIMIT 1`,
		path, path).Scan(&n)
	return err == nil && n == 1
}

// DedupeResult says what DedupeMediaFiles did (or would do in dry-run).
type DedupeResult struct {
	FilesChecked  int      // files on disk that messages point to
	FilesHashed   int      // files that had a same-size twin, so we hashed them
	Groups        int      // sets of files with the same content
	FilesRemoved  int      // extra copies deleted (or to delete in dry-run)
	BytesFreed    int64    // bytes of the extra copies
	RowsRepointed int64    // message rows moved to the kept copy
	Removed       []string // paths of the extra copies
}

type dedupeFile struct {
	path  string // as stored in the messages table
	size  int64
	first int64 // oldest message timestamp that uses it
}

// DedupeMediaFiles finds media files with the same bytes, keeps the copy of
// the oldest message, points the other messages to it, and deletes the extra
// files. root is the folder that the stored paths are relative to (the repo
// root, because paths look like "store/videos/x.mp4"). Only files with the
// same size are hashed. Media files and thumbnails are handled as two
// separate sets. With dryRun it only reads: nothing in the DB or on disk
// changes, and the result says what it would do.
func (s *Store) DedupeMediaFiles(root string, dryRun bool) (DedupeResult, error) {
	res := DedupeResult{Removed: []string{}}
	type move struct{ from, to, sha string }
	var moves []move
	var thumbMoves []move
	var hashes []move // from = kept path, sha = its hash (fills media_sha256)

	for _, col := range []string{"media_path", "thumbnail_path"} {
		files, err := s.dedupeCandidates(root, col)
		if err != nil {
			return res, err
		}
		res.FilesChecked += len(files)
		bySize := map[int64][]dedupeFile{}
		for _, f := range files {
			bySize[f.size] = append(bySize[f.size], f)
		}
		for _, same := range bySize {
			if len(same) < 2 {
				continue
			}
			byHash := map[string][]dedupeFile{}
			for _, f := range same {
				sum, err := hashFile(absMediaPath(root, f.path))
				if err != nil {
					continue
				}
				res.FilesHashed++
				byHash[sum] = append(byHash[sum], f)
			}
			for sum, group := range byHash {
				if col == "media_path" {
					for _, f := range group {
						hashes = append(hashes, move{from: f.path, sha: sum})
					}
				}
				if len(group) < 2 {
					continue
				}
				// Keep the file of the oldest message; path breaks ties.
				sort.Slice(group, func(i, j int) bool {
					if group[i].first != group[j].first {
						return group[i].first < group[j].first
					}
					return group[i].path < group[j].path
				})
				res.Groups++
				keep := group[0]
				for _, dup := range group[1:] {
					m := move{from: dup.path, to: keep.path, sha: sum}
					if col == "media_path" {
						moves = append(moves, m)
					} else {
						thumbMoves = append(thumbMoves, m)
					}
					res.FilesRemoved++
					res.BytesFreed += dup.size
					res.Removed = append(res.Removed, dup.path)
				}
			}
		}
	}
	sort.Strings(res.Removed)
	if dryRun {
		return res, nil
	}

	tx, err := s.DB.Begin()
	if err != nil {
		return res, err
	}
	for _, h := range hashes {
		if _, err := tx.Exec(`UPDATE messages SET media_sha256 = ? WHERE media_path = ?`, h.sha, h.from); err != nil {
			tx.Rollback()
			return res, err
		}
	}
	for _, m := range moves {
		r, err := tx.Exec(`UPDATE messages SET media_path = ?, media_sha256 = ? WHERE media_path = ?`, m.to, m.sha, m.from)
		if err != nil {
			tx.Rollback()
			return res, err
		}
		n, _ := r.RowsAffected()
		res.RowsRepointed += n
	}
	for _, m := range thumbMoves {
		r, err := tx.Exec(`UPDATE messages SET thumbnail_path = ? WHERE thumbnail_path = ?`, m.to, m.from)
		if err != nil {
			tx.Rollback()
			return res, err
		}
		n, _ := r.RowsAffected()
		res.RowsRepointed += n
	}
	if err := tx.Commit(); err != nil {
		return res, err
	}

	// Delete the extra copies, but never a file that a message still uses.
	res.FilesRemoved, res.BytesFreed = 0, 0
	removed := []string{}
	for _, p := range res.Removed {
		if s.MediaPathInUse(p) {
			continue
		}
		abs := absMediaPath(root, p)
		fi, err := os.Stat(abs)
		if err != nil {
			continue
		}
		if os.Remove(abs) == nil {
			res.FilesRemoved++
			res.BytesFreed += fi.Size()
			removed = append(removed, p)
		}
	}
	res.Removed = removed
	return res, nil
}

// dedupeCandidates lists the distinct paths in column col that exist on disk.
func (s *Store) dedupeCandidates(root, col string) ([]dedupeFile, error) {
	rows, err := s.DB.Query(`SELECT ` + col + `, MIN(timestamp) FROM messages
		WHERE ` + col + ` != '' GROUP BY ` + col)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []dedupeFile{}
	for rows.Next() {
		var f dedupeFile
		if rows.Scan(&f.path, &f.first) != nil {
			continue
		}
		fi, err := os.Stat(absMediaPath(root, f.path))
		if err != nil || !fi.Mode().IsRegular() || fi.Size() == 0 {
			continue
		}
		f.size = fi.Size()
		out = append(out, f)
	}
	return out, rows.Err()
}

func absMediaPath(root, p string) string {
	if filepath.IsAbs(p) || root == "" {
		return p
	}
	return filepath.Join(root, p)
}

func hashFile(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
