package api

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"

	"whatsapp-bridge-v2/internal/db"
	"whatsapp-bridge-v2/internal/reco"
)

const dismissedRecsKey = "dismissed_recs"

func (s *Server) loadDismissedRecs() map[string]bool {
	set := map[string]bool{}
	if v, _, _ := s.store.GetSyncState(dismissedRecsKey); v != "" {
		var ids []string
		if json.Unmarshal([]byte(v), &ids) == nil {
			for _, id := range ids {
				set[id] = true
			}
		}
	}
	return set
}

func (s *Server) saveDismissedRecs(set map[string]bool) error {
	ids := make([]string, 0, len(set))
	for id := range set {
		ids = append(ids, id)
	}
	b, _ := json.Marshal(ids)
	return s.store.PutSyncState(dismissedRecsKey, string(b))
}

// handleCircleRecommendations returns active suggestions (non-dismissed, top
// `limit`) and the hidden (dismissed) ones, so the UI can offer restore.
// GET /api/v2/circles/recommendations?limit=5
func (s *Server) handleCircleRecommendations(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		methodNotAllowed(w)
		return
	}
	limit := 5
	if v := r.URL.Query().Get("limit"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			limit = n
		}
	}
	all, uncovered, err := reco.New(s.store).Recommend(s.ownPhone())
	if err != nil {
		jsonError(w, 500, err.Error())
		return
	}
	dismissed := s.loadDismissedRecs()
	active := []reco.Recommendation{}
	hidden := []reco.Recommendation{}
	acts, others := 0, 0
	for _, rec := range all {
		if !dismissed[rec.ID] {
			rec.Members = dropSkipped(rec, dismissed)
			if len(rec.Members) == 0 {
				continue // every item was rejected one by one
			}
		}
		switch {
		case dismissed[rec.ID]:
			hidden = append(hidden, rec)
		case rec.Kind == "activity":
			// Suggestions from real chats come first, with their own cap.
			// The rest stay one click away in the "uncovered" list.
			if acts < maxActivityRecs {
				active = append(active, rec)
				acts++
			}
		case others < limit:
			active = append(active, rec)
			others++
		}
	}
	if uncovered == nil {
		uncovered = []reco.UncoveredChat{}
	}
	jsonOK(w, map[string]interface{}{
		"active":    active,
		"hidden":    hidden,
		"uncovered": map[string]any{"count": len(uncovered), "chats": uncovered},
	})
}

// maxRecMembers caps the items shown on one suggestion card.
const maxRecMembers = 8

// skipKey names one rejected item. For a suggestion that adds to a circle
// it is tied to the circle, so the item is not suggested to that circle
// again by any kind of suggestion. For a new circle it is tied to the
// suggestion.
func skipKey(recID string, circleID int64, ref string) string {
	if circleID > 0 {
		return "skip:c" + strconv.FormatInt(circleID, 10) + ":" + ref
	}
	return "skip:" + recID + ":" + ref
}

// dropSkipped removes the items the user rejected one by one, and trims
// the rest to maxRecMembers.
func dropSkipped(rec reco.Recommendation, dismissed map[string]bool) []reco.RecMember {
	out := []reco.RecMember{}
	for _, m := range rec.Members {
		if dismissed[skipKey(rec.ID, rec.CircleID, m.Ref)] {
			continue
		}
		out = append(out, m)
		if len(out) == maxRecMembers {
			break
		}
	}
	return out
}

// handleRecSkip rejects one item of a suggestion. It returns the key, so
// the UI can undo it with the restore call.
// POST /api/v2/circles/recommendations/skip  body {"id": "...", "circle_id": 2, "ref": "..."}
func (s *Server) handleRecSkip(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w)
		return
	}
	var req struct {
		ID       string `json:"id"`
		CircleID int64  `json:"circle_id"`
		Ref      string `json:"ref"`
	}
	if err := decodeJSON(r, &req); err != nil || req.Ref == "" || (req.ID == "" && req.CircleID == 0) {
		jsonError(w, 400, "ref and id or circle_id required")
		return
	}
	key := skipKey(req.ID, req.CircleID, req.Ref)
	set := s.loadDismissedRecs()
	set[key] = true
	if err := s.saveDismissedRecs(set); err != nil {
		jsonError(w, 500, err.Error())
		return
	}
	jsonOK(w, map[string]any{"success": true, "key": key})
}

// maxActivityRecs caps the activity cards shown at the top.
const maxActivityRecs = 10

// handleRecApply adds a suggestion's members to a circle the user picked:
// the suggested one, or any other ("Add to circle…"). A group does not
// bring its people in: their circle is computed from the groups. The suggestion is then
// dismissed, so it does not come back. An activity suggestion is not
// dismissed: once its chat is in a circle it stops showing by itself, and
// if the chat is taken out again it may be suggested again.
// POST /api/v2/circles/recommendations/apply
// body {"id": "new:sarde", "circle_id": 2, "members": [{"type":"group","ref":"..."}]}
func (s *Server) handleRecApply(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w)
		return
	}
	var req struct {
		ID       string           `json:"id"`
		CircleID int64            `json:"circle_id"`
		Members  []reco.RecMember `json:"members"`
	}
	if err := decodeJSON(r, &req); err != nil || req.CircleID == 0 || len(req.Members) == 0 {
		jsonError(w, 400, "circle_id and members required")
		return
	}
	if c, err := s.store.GetCircle(req.CircleID); err != nil || c == nil {
		jsonError(w, 404, "circle not found")
		return
	}
	hidden := s.store.HiddenChatForms()
	var add []db.NewMember
	for _, m := range req.Members {
		if !hidden[m.Ref] {
			add = append(add, db.NewMember{Type: m.Type, Ref: m.Ref})
		}
	}
	added, err := s.store.AddMembers(req.CircleID, add)
	if err != nil {
		jsonError(w, 500, err.Error())
		return
	}
	// Hide the suggestion only when something really went in.
	if added > 0 && req.ID != "" && !strings.HasPrefix(req.ID, "act:") {
		set := s.loadDismissedRecs()
		set[req.ID] = true
		if err := s.saveDismissedRecs(set); err != nil {
			jsonError(w, 500, err.Error())
			return
		}
	}
	jsonOK(w, map[string]any{"success": true, "added": added})
}

// handleCircleMerge merges this circle into another one and deletes it.
// GET  /api/v2/circles/{id}/merge?into=X  shows what would move (nothing changes)
// POST /api/v2/circles/{id}/merge         body {"into": X} does it
func (s *Server) handleCircleMerge(w http.ResponseWriter, r *http.Request, id int64) {
	var into int64
	dry := false
	switch r.Method {
	case http.MethodGet:
		dry = true
		into, _ = strconv.ParseInt(r.URL.Query().Get("into"), 10, 64)
	case http.MethodPost:
		var req struct {
			Into int64 `json:"into"`
		}
		if err := decodeJSON(r, &req); err != nil {
			jsonError(w, 400, "invalid JSON")
			return
		}
		into = req.Into
	default:
		methodNotAllowed(w)
		return
	}
	if into == 0 {
		jsonError(w, 400, "into required")
		return
	}
	res, err := s.store.MergeCircle(id, into, dry)
	if err != nil {
		jsonError(w, 400, err.Error())
		return
	}
	jsonOK(w, res)
}

// handleRecDismiss / handleRecRestore persist a recommendation's hidden state.
// POST /api/v2/circles/recommendations/dismiss  body {"id": "..."}
// POST /api/v2/circles/recommendations/restore  body {"id": "..."}
func (s *Server) handleRecDismiss(w http.ResponseWriter, r *http.Request) {
	s.toggleDismiss(w, r, true)
}

func (s *Server) handleRecRestore(w http.ResponseWriter, r *http.Request) {
	s.toggleDismiss(w, r, false)
}

func (s *Server) toggleDismiss(w http.ResponseWriter, r *http.Request, dismiss bool) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w)
		return
	}
	var req struct {
		ID string `json:"id"`
	}
	if err := decodeJSON(r, &req); err != nil || req.ID == "" {
		jsonError(w, 400, "id required")
		return
	}
	set := s.loadDismissedRecs()
	if dismiss {
		set[req.ID] = true
	} else {
		delete(set, req.ID)
	}
	if err := s.saveDismissedRecs(set); err != nil {
		jsonError(w, 500, err.Error())
		return
	}
	jsonOK(w, map[string]bool{"success": true})
}

// handleCircleUnassigned returns the virtual "Unassigned" circle: every live
// group AND person that is in no circle yet, each list ranked by how busy the
// chat has been over the last 30 days. It is computed, never stored, so it
// always reflects reality and empties itself as things get sorted.
// GET /api/v2/circles/unassigned
func (s *Server) handleCircleUnassigned(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		methodNotAllowed(w)
		return
	}
	groups, err := s.store.UnassignedGroups()
	if err != nil {
		jsonError(w, 500, err.Error())
		return
	}
	people, err := s.store.UnassignedPeople(s.ownPhone())
	if err != nil {
		jsonError(w, 500, err.Error())
		return
	}
	jsonOK(w, map[string]any{
		"count":  len(groups) + len(people),
		"groups": groups,
		"people": people,
	})
}

// handleCircles handles the collection: GET list, POST create.
// /api/v2/circles
func (s *Server) handleCircles(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		circles, err := s.store.ListCircles()
		if err != nil {
			jsonError(w, 500, err.Error())
			return
		}
		// child circle ids per parent, so the UI can render a tree
		childMap := map[int64][]int64{}
		if rows, qerr := s.store.DB.Query(
			`SELECT circle_id, member_ref FROM circle_members WHERE member_type = 'circle'`,
		); qerr == nil {
			for rows.Next() {
				var pid int64
				var ref string
				if rows.Scan(&pid, &ref) == nil {
					if cid, perr := strconv.ParseInt(ref, 10, 64); perr == nil {
						childMap[pid] = append(childMap[pid], cid)
					}
				}
			}
			rows.Close()
		}
		type circleOut struct {
			db.Circle
			ChildCircles []int64 `json:"child_circles"`
		}
		out := make([]circleOut, 0, len(circles))
		for _, c := range circles {
			ch := childMap[c.ID]
			if ch == nil {
				ch = []int64{}
			}
			out = append(out, circleOut{Circle: c, ChildCircles: ch})
		}
		jsonOK(w, out)
	case http.MethodPost:
		var req struct {
			Name  string `json:"name"`
			Color string `json:"color"`
			Notes string `json:"notes"`
		}
		if err := decodeJSON(r, &req); err != nil {
			jsonError(w, 400, "invalid JSON")
			return
		}
		if strings.TrimSpace(req.Name) == "" {
			jsonError(w, 400, "name required")
			return
		}
		c, err := s.store.CreateCircle(strings.TrimSpace(req.Name), req.Color, req.Notes)
		if err != nil {
			jsonError(w, 500, err.Error())
			return
		}
		jsonCreated(w, c)
	default:
		methodNotAllowed(w)
	}
}

// handleCircleForMember lists the circles that directly contain a member.
// GET /api/v2/circles/for-member?type=group|contact&ref=JID
func (s *Server) handleCircleForMember(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		methodNotAllowed(w)
		return
	}
	mt := r.URL.Query().Get("type")
	ref := r.URL.Query().Get("ref")
	if mt == "" || ref == "" {
		jsonError(w, 400, "type and ref required")
		return
	}
	circles, err := s.store.GetCirclesForMember(mt, ref)
	if err != nil {
		jsonError(w, 500, err.Error())
		return
	}
	if circles == nil {
		circles = []db.Circle{}
	}
	jsonOK(w, circles)
}

// handleCircleByID handles /api/v2/circles/{id} and sub-paths {id}/members,
// {id}/chats, {id}/contacts, {id}/suggestions, {id}/extract, {id}/export,
// {id}/digest, {id}/merge, {id}/home, {id}/archive, {id}/unarchive.
func (s *Server) handleCircleByID(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimPrefix(r.URL.Path, "/api/v2/circles/")
	parts := strings.SplitN(path, "/", 2)
	id, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil {
		jsonError(w, 400, "invalid circle id")
		return
	}
	sub := ""
	if len(parts) > 1 {
		sub = parts[1]
	}

	switch sub {
	case "members":
		s.handleCircleMembers(w, r, id)
	case "chats":
		s.handleCircleChats(w, r, id)
	case "suggestions":
		s.handleCircleSuggestions(w, r, id)
	case "contacts":
		s.handleCircleContacts(w, r, id)
	case "extract":
		s.handleCircleExtract(w, r, id)
	case "export":
		s.handleCircleExport(w, r, id)
	case "digest":
		s.handleCircleDigest(w, r, id)
	case "merge":
		s.handleCircleMerge(w, r, id)
	case "home":
		s.handleCircleHome(w, r, id)
	case "archive":
		s.handleCircleArchive(w, r, id, true)
	case "unarchive":
		s.handleCircleArchive(w, r, id, false)
	default:
		s.handleCircleEntity(w, r, id)
	}
}

// handleCircleContacts returns the circle's contact members enriched (group
// count, admin flag, tags), admins first.
// GET /api/v2/circles/{id}/contacts
func (s *Server) handleCircleContacts(w http.ResponseWriter, r *http.Request, id int64) {
	if r.Method != http.MethodGet {
		methodNotAllowed(w)
		return
	}
	cc, err := s.store.GetCircleContacts(id)
	if err != nil {
		jsonError(w, 500, err.Error())
		return
	}
	jsonOK(w, cc)
}

// ownPhone returns the linked account's phone number (without device suffix).
func (s *Server) ownPhone() string {
	if s.client == nil {
		return ""
	}
	if wa := s.client.GetWhatsmeowClient(); wa != nil && wa.Store != nil && wa.Store.ID != nil {
		return wa.Store.ID.User
	}
	return ""
}

// rememberOwnJID saves the linked account's JID where the store can read it.
// Meeting circles need it: the owner is in every meeting and must not count.
func (s *Server) rememberOwnJID() {
	if phone := s.ownPhone(); phone != "" {
		s.store.PutSyncState(db.OwnJIDKey, phone+"@s.whatsapp.net")
	}
}

// handleCircleSuggestions returns keyword-matched groups/contacts not yet in the circle.
// GET /api/v2/circles/{id}/suggestions
func (s *Server) handleCircleSuggestions(w http.ResponseWriter, r *http.Request, id int64) {
	if r.Method != http.MethodGet {
		methodNotAllowed(w)
		return
	}
	sugg, context, err := s.store.SuggestForCircle(id)
	if err != nil {
		jsonError(w, 500, err.Error())
		return
	}
	jsonOK(w, map[string]interface{}{"context": context, "suggestions": sugg})
}

// handleCircleEntity: GET details (+members), PUT update, DELETE remove.
func (s *Server) handleCircleEntity(w http.ResponseWriter, r *http.Request, id int64) {
	switch r.Method {
	case http.MethodGet:
		c, err := s.store.GetCircle(id)
		if err != nil {
			jsonError(w, 500, err.Error())
			return
		}
		if c == nil {
			jsonError(w, 404, "circle not found")
			return
		}
		members, _ := s.store.GetCircleMembers(id)
		// Hidden chats never show while locked (a hidden group or person
		// in this circle is left out of the list).
		if hide := s.lockedHiddenForms(r); len(hide) > 0 {
			kept := members[:0]
			for _, m := range members {
				if m.MemberType != db.MemberCircle && hiddenRef(hide, m.MemberRef) {
					continue
				}
				kept = append(kept, m)
			}
			members = kept
		}
		if len(members) == 0 {
			members = []db.CircleMember{}
		}
		jsonOK(w, map[string]interface{}{"circle": c, "members": members})
	case http.MethodPut:
		var req struct {
			Name     string   `json:"name"`
			Color    string   `json:"color"`
			Notes    string   `json:"notes"`
			Keywords []string `json:"keywords"`
		}
		if err := decodeJSON(r, &req); err != nil {
			jsonError(w, 400, "invalid JSON")
			return
		}
		if strings.TrimSpace(req.Name) == "" {
			jsonError(w, 400, "name required")
			return
		}
		// normalize keywords: trim, drop empties, dedupe
		seen := map[string]bool{}
		kws := []string{}
		for _, k := range req.Keywords {
			k = strings.TrimSpace(k)
			if k == "" || seen[strings.ToLower(k)] {
				continue
			}
			seen[strings.ToLower(k)] = true
			kws = append(kws, k)
		}
		if err := s.store.UpdateCircle(id, strings.TrimSpace(req.Name), req.Color, req.Notes, kws); err != nil {
			jsonError(w, 500, err.Error())
			return
		}
		c, _ := s.store.GetCircle(id)
		jsonOK(w, c)
	case http.MethodDelete:
		if err := s.store.DeleteCircle(id); err != nil {
			jsonError(w, 500, err.Error())
			return
		}
		jsonOK(w, map[string]bool{"success": true})
	default:
		methodNotAllowed(w)
	}
}

// handleCircleMembers: GET list, POST add, DELETE remove.
// Add/remove body: {"member_type": "group|contact|circle", "member_ref": "..."}
func (s *Server) handleCircleMembers(w http.ResponseWriter, r *http.Request, id int64) {
	switch r.Method {
	case http.MethodGet:
		members, err := s.store.GetCircleMembers(id)
		if err != nil {
			jsonError(w, 500, err.Error())
			return
		}
		if members == nil {
			members = []db.CircleMember{}
		}
		jsonOK(w, members)
	case http.MethodPost, http.MethodDelete:
		var req struct {
			MemberType string `json:"member_type"`
			MemberRef  string `json:"member_ref"`
		}
		if err := decodeJSON(r, &req); err != nil {
			jsonError(w, 400, "invalid JSON")
			return
		}
		if req.MemberType == "" || req.MemberRef == "" {
			jsonError(w, 400, "member_type and member_ref required")
			return
		}
		if r.Method == http.MethodPost {
			if err := s.store.AddCircleMember(id, req.MemberType, req.MemberRef); err != nil {
				jsonError(w, 400, err.Error())
				return
			}
			// A group no longer pulls its people in as contacts: which
			// circle a person is in is computed from the groups.
		} else {
			if err := s.store.RemoveCircleMember(id, req.MemberType, req.MemberRef); err != nil {
				jsonError(w, 500, err.Error())
				return
			}
		}
		jsonOK(w, map[string]bool{"success": true})
	default:
		methodNotAllowed(w)
	}
}

// handleCircleChats returns the flattened chat JIDs in a circle (incl nested).
func (s *Server) handleCircleChats(w http.ResponseWriter, r *http.Request, id int64) {
	if r.Method != http.MethodGet {
		methodNotAllowed(w)
		return
	}
	jids, err := s.store.FlattenCircleChats(id)
	if err != nil {
		jsonError(w, 500, err.Error())
		return
	}
	jsonOK(w, map[string]interface{}{"chat_jids": jids})
}

// lockedHiddenForms gives every form (JID, LID/phone twin) of the hidden
// chats when the request is locked. It is empty when the request is
// unlocked, so nothing is filtered then.
func (s *Server) lockedHiddenForms(r *http.Request) map[string]bool {
	if s.isUnlocked(r) {
		return nil
	}
	return s.store.HiddenChatForms()
}

// hiddenRef says a member ref (a JID, or bare phone digits) is a hidden chat.
func hiddenRef(hide map[string]bool, ref string) bool {
	if hide[ref] {
		return true
	}
	return !strings.Contains(ref, "@") && hide[ref+"@s.whatsapp.net"]
}
