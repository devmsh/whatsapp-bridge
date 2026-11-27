package api

import (
	"net/http"
	"path/filepath"
	"strings"
)

// handleMedia streams a file stored under the bridge's media directory.
//
// Hidden-chats privacy is enforced here too: the URL alone identifies a file,
// but every file we serve was downloaded by a specific message — so we look
// up the chats that use it via the messages table and check access to them.
// One file can be shared by messages in many chats; we serve it when the
// caller may open ANY of those chats. Without this check, anyone with a media URL could fetch a
// file from a locked DM without unlocking it. Files not referenced by any
// message (e.g. a stale upload) are denied to be safe.
func (s *Server) handleMedia(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		methodNotAllowed(w)
		return
	}
	// /api/v2/media/{subpath...}
	subPath := strings.TrimPrefix(r.URL.Path, "/api/v2/media/")
	if subPath == "" {
		jsonError(w, 400, "path required")
		return
	}

	// Validate that the path doesn't escape the media directory.
	clean := filepath.Clean(subPath)
	if strings.Contains(clean, "..") {
		jsonError(w, 400, "invalid path")
		return
	}

	// The messages table stores media_path with a "store/" prefix (the bridge's
	// data dir). Reconstruct that form and look up the chats that use it.
	storedPath := "store/" + clean
	owners := s.store.ChatJIDsForMediaPath(storedPath)
	if len(owners) == 0 {
		// No message references this file — refuse rather than leak orphans.
		jsonError(w, 404, "not found")
		return
	}
	allowed := false
	for _, jid := range owners {
		if s.canAccessChat(r, jid) {
			allowed = true
			break
		}
	}
	if !allowed {
		jsonError(w, 403, "chat is locked")
		return
	}

	fullPath := filepath.Join(s.mediaDir, clean)
	http.ServeFile(w, r, fullPath)
}
