package db

import (
	"database/sql"
	"sort"
	"strconv"
	"strings"
)

// The circle model: which circle a person (and so their DM) belongs to.
//
// Nothing here is stored. It is computed from the groups that sit in each
// circle:
//
//   - A person who is in the groups of only ONE circle is "fully in" that
//     circle. A sub-circle and its parents count as one circle: the person is
//     fully in the most specific one.
//   - A person who is in the groups of SEVERAL circles is "shared". Their DM
//     belongs to no single circle.
//   - A contact the user added BY HAND to a circle (circle_members, source
//     'manual') is fully in that circle, whatever the groups say.
//
// Groups that say nothing do not count: a group I left, a hidden group, and
// a very big group (more than BigGroupSize people).

// Contact member sources (circle_members.source).
const (
	SourceManual = "manual" // the user added the contact by hand
	SourceAuto   = "auto"   // added automatically with a group (old rule)
)

// Task circle link sources (task_circles.source).
const (
	LinkChat   = "chat"   // the task came from a group chat in the circle
	LinkPerson = "person" // the task came from the DM of a person fully in the circle
	LinkAI     = "ai"     // the classifier chose it (confidence >= the bar)
	LinkManual = "manual" // the user pinned it; never removed by a recompute
	LinkLegacy = "legacy" // made by the old "every circle of the owner" rule
)

// BigGroupSize: a group with more people than this says nothing about
// which circle a person belongs to.
const BigGroupSize = 50

// CircleGraph is the circle tree (a graph: a circle may have more parents).
type CircleGraph struct {
	Parents  map[int64][]int64
	Children map[int64][]int64
	Circles  map[int64]Circle
}

// LoadCircleGraph reads every circle and every nesting link.
func (s *Store) LoadCircleGraph() (*CircleGraph, error) {
	g := &CircleGraph{Parents: map[int64][]int64{}, Children: map[int64][]int64{}, Circles: map[int64]Circle{}}
	rows, err := s.DB.Query(`SELECT id, name, color, notes, keywords, created_at, updated_at, archived_at FROM circles`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var c Circle
		var kw string
		if rows.Scan(&c.ID, &c.Name, &c.Color, &c.Notes, &kw, &c.CreatedAt, &c.UpdatedAt, &c.ArchivedAt) == nil {
			c.Keywords = parseKeywords(kw)
			g.Circles[c.ID] = c
		}
	}
	rows.Close()
	rows, err = s.DB.Query(`SELECT circle_id, member_ref FROM circle_members WHERE member_type = 'circle'`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var pid int64
		var ref string
		if rows.Scan(&pid, &ref) != nil {
			continue
		}
		cid, err := strconv.ParseInt(ref, 10, 64)
		if err != nil {
			continue
		}
		// An archived circle stands alone: its link to a parent stays in the
		// table (so Restore puts it back), but nothing rolls up through it.
		if g.Archived(cid) || g.Archived(pid) {
			continue
		}
		g.Parents[cid] = append(g.Parents[cid], pid)
		g.Children[pid] = append(g.Children[pid], cid)
	}
	for k := range g.Parents {
		sort.Slice(g.Parents[k], func(i, j int) bool { return g.Parents[k][i] < g.Parents[k][j] })
	}
	for k := range g.Children {
		sort.Slice(g.Children[k], func(i, j int) bool { return g.Children[k][i] < g.Children[k][j] })
	}
	return g, rows.Err()
}

// Archived reports whether the circle is archived.
func (g *CircleGraph) Archived(id int64) bool {
	c, ok := g.Circles[id]
	return ok && c.ArchivedAt > 0
}

// Subtree returns the circle and every circle under it. Loop-safe. With
// subs false it is the circle alone.
func (g *CircleGraph) Subtree(id int64, subs bool) map[int64]bool {
	out := map[int64]bool{id: true}
	if !subs {
		return out
	}
	stack := []int64{id}
	for len(stack) > 0 {
		cur := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		for _, c := range g.Children[cur] {
			if !out[c] {
				out[c] = true
				stack = append(stack, c)
			}
		}
	}
	return out
}

// Ancestors returns every circle above id (not id itself). Loop-safe.
func (g *CircleGraph) Ancestors(id int64) map[int64]bool {
	out := map[int64]bool{}
	stack := append([]int64{}, g.Parents[id]...)
	for len(stack) > 0 {
		cur := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if out[cur] || cur == id {
			continue
		}
		out[cur] = true
		stack = append(stack, g.Parents[cur]...)
	}
	return out
}

// Collapse keeps only the most specific circles of a set: a circle is
// dropped when another circle of the set sits under it. So {BIV, ZOD} with
// ZOD inside BIV is {ZOD}: one line, not two. The result is sorted.
func (g *CircleGraph) Collapse(ids []int64) []int64 {
	set := map[int64]bool{}
	for _, id := range ids {
		set[id] = true
	}
	drop := map[int64]bool{}
	for id := range set {
		for a := range g.Ancestors(id) {
			if set[a] {
				drop[a] = true
			}
		}
	}
	out := []int64{}
	for id := range set {
		if !drop[id] {
			out = append(out, id)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

// Path returns the path from a root down to id (id last). With more than one
// parent it follows the smallest parent id, so the path is stable.
func (g *CircleGraph) Path(id int64) []int64 {
	path := []int64{id}
	seen := map[int64]bool{id: true}
	cur := id
	for {
		ps := g.Parents[cur]
		if len(ps) == 0 {
			break
		}
		next := int64(0)
		for _, p := range ps {
			if !seen[p] {
				next = p
				break
			}
		}
		if next == 0 {
			break
		}
		seen[next] = true
		path = append([]int64{next}, path...)
		cur = next
	}
	return path
}

// PathName is "OneStudio › ID8 › MoFA".
func (g *CircleGraph) PathName(id int64) string {
	names := []string{}
	for _, p := range g.Path(id) {
		names = append(names, g.Circles[p].Name)
	}
	return strings.Join(names, " › ")
}

// Person is one human, with all the forms of their JID merged.
type Person struct {
	Key   string   `json:"jid"`   // the phone JID when known, else the @lid JID
	Forms []string `json:"forms"` // every known JID form (phone JID, @lid JID)
	// Computed are the circles whose counted groups hold this person,
	// collapsed (a sub-circle and its parents are one).
	Computed []int64 `json:"computed"`
	// Manual are the circles the user added this person to by hand.
	Manual []int64 `json:"manual"`
	// Home are the circles the person is fully in: the manual ones when
	// there are any, else the one computed circle. Empty for a shared person.
	Home []int64 `json:"home"`
}

// Shared says the person sits in the groups of several circles and was not
// placed by hand.
func (p *Person) Shared() bool { return len(p.Home) == 0 && len(p.Computed) >= 2 }

// CircleModel is the computed membership of people in circles.
type CircleModel struct {
	*CircleGraph
	people   map[string]*Person // key -> person
	keyOf    map[string]string  // any form -> key
	dmChats  map[string]bool    // DM chat JIDs that exist in the chats table
	manualOf map[string][]int64 // exact manual member ref -> circles
}

// personKeys resolves the forms of one person (phone JID, @lid JID) to one
// key. A "fake phone" (the LID number in the phone place) is not a phone and
// never wins over a real one.
type personKeys struct {
	lidToPhone map[string]string // "123@lid" -> "966...@s.whatsapp.net"
	phoneToLID map[string]string
}

func (pk *personKeys) add(lid, phoneJID string) {
	lid = strings.TrimSuffix(lid, "@lid")
	if lid == "" || !strings.HasSuffix(phoneJID, "@s.whatsapp.net") {
		return
	}
	if jidDigits(phoneJID) == lid {
		return
	}
	pk.lidToPhone[lid+"@lid"] = phoneJID
	pk.phoneToLID[phoneJID] = lid + "@lid"
}

func (pk *personKeys) key(jid string) string {
	if ph, ok := pk.lidToPhone[jid]; ok {
		return ph
	}
	return jid
}

func (s *Store) loadPersonKeys() *personKeys {
	pk := &personKeys{lidToPhone: map[string]string{}, phoneToLID: map[string]string{}}
	if rows, err := s.DB.Query(`SELECT jid, lid FROM contacts WHERE lid != ''`); err == nil {
		for rows.Next() {
			var j, l string
			if rows.Scan(&j, &l) == nil {
				pk.add(l, j)
			}
		}
		rows.Close()
	}
	if rows, err := s.DB.Query(`SELECT jid, phone FROM group_participants WHERE phone != '' AND jid LIKE '%@lid'`); err == nil {
		for rows.Next() {
			var j, ph string
			if rows.Scan(&j, &ph) == nil {
				pk.add(j, ph+"@s.whatsapp.net")
			}
		}
		rows.Close()
	}
	return pk
}

// CountedGroups returns, per circle, the groups that say who is in it:
// direct group members that I did not leave, that are not hidden, and that
// have at most BigGroupSize people.
func (s *Store) countedGroups() (map[int64][]string, map[string]bool, error) {
	hidden := s.HiddenChatForms()
	left := map[string]bool{}
	if rows, err := s.DB.Query(`SELECT jid FROM groups WHERE left_at > 0`); err == nil {
		for rows.Next() {
			var j string
			if rows.Scan(&j) == nil {
				left[j] = true
			}
		}
		rows.Close()
	}
	size := map[string]int{}
	if rows, err := s.DB.Query(`SELECT group_jid, COUNT(*) FROM group_participants GROUP BY group_jid`); err == nil {
		for rows.Next() {
			var j string
			var n int
			if rows.Scan(&j, &n) == nil {
				size[j] = n
			}
		}
		rows.Close()
	}
	rows, err := s.DB.Query(`SELECT circle_id, member_ref FROM circle_members WHERE member_type = 'group'`)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	out := map[int64][]string{}
	used := map[string]bool{}
	for rows.Next() {
		var cid int64
		var g string
		if rows.Scan(&cid, &g) != nil {
			continue
		}
		if left[g] || hidden[g] || size[g] > BigGroupSize {
			continue
		}
		out[cid] = append(out[cid], g)
		used[g] = true
	}
	return out, used, rows.Err()
}

// LoadCircleModel computes, for every person in a counted group or added by
// hand, the circles they are fully in. This is the one place that decides
// which circle a DM belongs to. An archived circle claims no one here.
func (s *Store) LoadCircleModel() (*CircleModel, error) {
	return s.loadCircleModel(nil)
}

// LoadCircleModelFor is the model to use for one circle's own page and
// chats. When that circle is archived it still claims its people, so its
// home shows them and their DMs, as before the archive. Other archived
// circles still claim no one.
func (s *Store) LoadCircleModelFor(id int64) (*CircleModel, error) {
	var at int64
	s.DB.QueryRow(`SELECT archived_at FROM circles WHERE id = ?`, id).Scan(&at)
	if at == 0 {
		return s.loadCircleModel(nil)
	}
	return s.loadCircleModel(func(cid int64) bool { return cid == id })
}

// LoadCircleModelWithArchived counts archived circles too. Use it where a
// person "sits in some circle" matters, not which one: Unsorted chats. So an
// archive does not push the archived circle's people into Unsorted.
func (s *Store) LoadCircleModelWithArchived() (*CircleModel, error) {
	return s.loadCircleModel(func(int64) bool { return true })
}

// loadCircleModel builds the model. keep says which archived circles still
// claim people (nil: none).
func (s *Store) loadCircleModel(keep func(int64) bool) (*CircleModel, error) {
	g, err := s.LoadCircleGraph()
	if err != nil {
		return nil, err
	}
	m := &CircleModel{CircleGraph: g, people: map[string]*Person{}, keyOf: map[string]string{},
		dmChats: map[string]bool{}, manualOf: map[string][]int64{}}
	pk := s.loadPersonKeys()
	me := s.LoadMe()
	skip := func(cid int64) bool { return g.Archived(cid) && (keep == nil || !keep(cid)) }

	person := func(jid string) *Person {
		k := pk.key(jid)
		p := m.people[k]
		if p == nil {
			p = &Person{Key: k, Forms: []string{k}, Computed: []int64{}, Manual: []int64{}, Home: []int64{}}
			if l, ok := pk.phoneToLID[k]; ok {
				p.Forms = append(p.Forms, l)
			}
			m.people[k] = p
			for _, f := range p.Forms {
				m.keyOf[f] = k
			}
		}
		if jid != k && m.keyOf[jid] == "" {
			p.Forms = append(p.Forms, jid)
			m.keyOf[jid] = k
		}
		return p
	}

	groups, used, err := s.countedGroups()
	if err != nil {
		return nil, err
	}
	members := map[string][]string{} // group -> person keys
	if len(used) > 0 {
		rows, err := s.DB.Query(`SELECT group_jid, jid, phone FROM group_participants`)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var gj, j, ph string
			if rows.Scan(&gj, &j, &ph) != nil || !used[gj] {
				continue
			}
			if ph == strings.TrimSuffix(j, "@lid") {
				ph = "" // a fake phone: the LID number again
			}
			ref := j
			if ph != "" {
				ref = ph + "@s.whatsapp.net"
			}
			if me.Is(ref) || me.Is(j) {
				continue
			}
			p := person(ref)
			if j != ref && m.keyOf[j] == "" {
				p.Forms = append(p.Forms, j)
				m.keyOf[j] = p.Key
			}
			members[gj] = append(members[gj], p.Key)
		}
		rows.Close()
	}
	computed := map[string][]int64{}
	for cid, gs := range groups {
		if skip(cid) {
			continue // an archived circle claims no one
		}
		for _, gj := range gs {
			for _, k := range members[gj] {
				computed[k] = append(computed[k], cid)
			}
		}
	}

	manual := map[string][]int64{}
	rows, err := s.DB.Query(`SELECT circle_id, member_ref FROM circle_members
		WHERE member_type = 'contact' AND COALESCE(source, 'manual') = 'manual'`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var cid int64
		var ref string
		if rows.Scan(&cid, &ref) != nil || me.Is(ref) || skip(cid) {
			continue
		}
		p := person(ref)
		manual[p.Key] = append(manual[p.Key], cid)
		m.manualOf[ref] = append(m.manualOf[ref], cid)
	}
	rows.Close()

	for k, p := range m.people {
		p.Computed = g.Collapse(computed[k])
		p.Manual = g.Collapse(manual[k])
		switch {
		case len(p.Manual) > 0:
			p.Home = p.Manual
		case len(p.Computed) == 1:
			p.Home = p.Computed
		}
	}

	if rows, err := s.DB.Query(`SELECT jid FROM chats WHERE jid NOT LIKE '%@g.us' AND deleted_at = 0`); err == nil {
		for rows.Next() {
			var j string
			if rows.Scan(&j) == nil {
				m.dmChats[j] = true
			}
		}
		rows.Close()
	}
	return m, nil
}

// Person returns the person behind any JID form, or nil when the model does
// not know them (in no counted group and never added by hand).
func (m *CircleModel) Person(jid string) *Person {
	if k, ok := m.keyOf[jid]; ok {
		return m.people[k]
	}
	return nil
}

// People returns every known person, by key.
func (m *CircleModel) People() []*Person {
	out := make([]*Person, 0, len(m.people))
	for _, p := range m.people {
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return out
}

// DMCircles returns the circles a DM belongs to: the circles its person is
// fully in. A shared person's DM, or an unknown one, belongs to none.
func (m *CircleModel) DMCircles(jid string) []int64 {
	if p := m.Person(jid); p != nil {
		return p.Home
	}
	return []int64{}
}

// dmChatForms returns the forms of a person that exist as a DM chat.
func (m *CircleModel) dmChatForms(p *Person) []string {
	out := []string{}
	for _, f := range p.Forms {
		if m.dmChats[f] {
			out = append(out, f)
		}
	}
	return out
}

// CircleChat is one chat that belongs to a circle, and why.
type CircleChat struct {
	JID      string `json:"jid"`
	Via      string `json:"via"` // group | manual | computed
	CircleID int64  `json:"circle_id"`
	// CircleIDs are all the circles of the tree that hold the chat (CircleID
	// is the first of them). The home uses them for the "in MoFA" chip.
	CircleIDs []int64 `json:"circle_ids,omitempty"`
}

// CircleChats returns the chats of a circle (and its sub-circles when subs
// is true): its groups, the contacts added by hand, and the DMs of the
// people fully in it. It does NOT drop hidden or archived chats; callers do
// (FlattenCircleChats for AI, the home API for display).
func (s *Store) CircleChats(m *CircleModel, circleID int64, subs bool) ([]CircleChat, error) {
	tree := m.Subtree(circleID, subs)
	out := []CircleChat{}
	seen := map[string]int{} // jid -> index in out
	add := func(jid, via string, cid int64) {
		if jid == "" {
			return
		}
		if i, ok := seen[jid]; ok {
			// The first circle keeps the row; note the other circles too.
			for _, x := range out[i].CircleIDs {
				if x == cid {
					return
				}
			}
			out[i].CircleIDs = append(out[i].CircleIDs, cid)
			return
		}
		seen[jid] = len(out)
		out = append(out, CircleChat{JID: jid, Via: via, CircleID: cid, CircleIDs: []int64{cid}})
	}
	ids := make([]int64, 0, len(tree))
	for id := range tree {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	for _, id := range ids {
		rows, err := s.DB.Query(`SELECT member_type, member_ref, COALESCE(source, 'manual') FROM circle_members
			WHERE circle_id = ? AND member_type IN ('group', 'contact') ORDER BY member_type DESC, added_at`, id)
		if err != nil {
			return out, err
		}
		for rows.Next() {
			var mt, ref, src string
			if rows.Scan(&mt, &ref, &src) != nil {
				continue
			}
			switch {
			case mt == MemberGroup:
				add(ref, "group", id)
			case src == SourceManual:
				// The ref as stored, plus its twin when that chat exists.
				add(ref, "manual", id)
				if p := m.Person(ref); p != nil {
					for _, f := range m.dmChatForms(p) {
						add(f, "manual", id)
					}
				}
			}
		}
		rows.Close()
	}
	for _, p := range m.People() {
		if len(p.Manual) > 0 {
			continue // handled above, by its stored ref
		}
		for _, h := range p.Home {
			if tree[h] {
				for _, f := range m.dmChatForms(p) {
					add(f, "computed", h)
				}
			}
		}
	}
	return out, nil
}

// FlattenCircleChats returns the de-duplicated chat JIDs (groups and DMs)
// of a circle, descending into nested circles. Loop-safe.
//
// Every circle-level AI job funnels through here: auto extraction, circle
// digests, briefings, exports, Focus. Dropping hidden, archived and deleted
// chats at this one point keeps them out of all of them. Membership rows are
// left alone — unarchiving brings the chat straight back into the circle.
func (s *Store) FlattenCircleChats(circleID int64) ([]string, error) {
	m, err := s.LoadCircleModelFor(circleID)
	if err != nil {
		return []string{}, err
	}
	chats, err := s.CircleChats(m, circleID, true)
	// With twins: a DM can come back in its other form (phone JID or @lid),
	// and hidden_chats often holds only one of them.
	excluded := map[string]bool{}
	for _, j := range s.AIExcludedJIDsWithTwins() {
		excluded[j] = true
	}
	jids := []string{}
	for _, c := range chats {
		if !excluded[c.JID] {
			jids = append(jids, c.JID)
		}
	}
	return jids, err
}

// --- contact member sources ---

// migrateCircleSources adds circle_members.source and task_circles.source /
// confidence to an old database, and labels the rows that already exist.
// Each table's steps run in one transaction, so a crash or a busy error in
// the middle leaves the table as it was and the next start tries again.
// It runs once per table: only when the column is missing.
func migrateCircleSources(sqlDB *sql.DB) error {
	ts := backfillTS(sqlDB)
	if err := migrateInTx(sqlDB, "circle_members", []string{
		`ALTER TABLE circle_members ADD COLUMN source TEXT NOT NULL DEFAULT 'manual'`,
		markAutoContactsSQL,
	}, ts); err != nil {
		return err
	}
	// Old rows: a link the old rule would make (circle of the chat, or of the
	// owner or the DM person) stays 'legacy' (the default). Any other link
	// was made on purpose, so it becomes 'manual'. The default is 'legacy'
	// so code that does not know the column can never make a pin by mistake.
	return migrateInTx(sqlDB, "task_circles", []string{
		`ALTER TABLE task_circles ADD COLUMN source TEXT NOT NULL DEFAULT 'legacy'`,
		`ALTER TABLE task_circles ADD COLUMN confidence REAL NOT NULL DEFAULT 0`,
		markManualTaskCirclesSQL,
	}, ts)
}

// migrateInTx runs steps in one transaction when table has no source
// column yet. A step that has "?1" gets ts.
func migrateInTx(sqlDB *sql.DB, table string, steps []string, ts int64) error {
	tx, err := sqlDB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var n int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM pragma_table_info(?) WHERE name = 'source'`, table).Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return nil
	}
	for _, q := range steps {
		var args []any
		if strings.Contains(q, "?1") {
			args = append(args, ts)
		}
		if _, err := tx.Exec(q, args...); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// backfillTS is when the one-time "pull group people in as contacts"
// backfill ran (its sync_state row), or 0.
func backfillTS(sqlDB *sql.DB) int64 {
	var ts int64
	sqlDB.QueryRow(`SELECT updated_at FROM sync_state WHERE key = 'circle_contact_backfill_v1'`).Scan(&ts)
	return ts
}

// markAutoContactsSQL: a contact member is 'auto' when it is a participant
// of a group in the same circle AND it was added together with that group
// (added_at within 2 seconds), or by the one-time backfill (?1, within 2
// seconds of when it ran). The person can be stored in either form: a
// participant is often only "<lid>@lid" with no phone while the contact row
// is the phone JID, so the match also goes through contacts.lid.
const markAutoContactsSQL = `UPDATE circle_members SET source = 'auto'
	WHERE member_type = 'contact' AND EXISTS (
		SELECT 1 FROM circle_members g
		JOIN group_participants gp ON gp.group_jid = g.member_ref
		WHERE g.circle_id = circle_members.circle_id AND g.member_type = 'group'
		  AND (gp.jid = circle_members.member_ref
		       OR (gp.phone != '' AND gp.phone || '@s.whatsapp.net' = circle_members.member_ref)
		       OR (gp.lid != '' AND gp.lid || '@lid' = circle_members.member_ref)
		       OR EXISTS (SELECT 1 FROM contacts ct
		          WHERE ct.lid != ''
		            AND (ct.jid = circle_members.member_ref OR ct.lid || '@lid' = circle_members.member_ref)
		            AND (gp.jid = ct.jid OR gp.jid = ct.lid || '@lid' OR gp.lid = ct.lid
		                 OR (gp.phone != '' AND gp.phone || '@s.whatsapp.net' = ct.jid))))
		  AND (ABS(g.added_at - circle_members.added_at) <= 2
		       OR (?1 > 0 AND ABS(circle_members.added_at - ?1) <= 2)))`

// markManualTaskCirclesSQL marks as 'manual' every old task link that the
// old automatic rule would not make (see the migration).
const markManualTaskCirclesSQL = `UPDATE task_circles SET source = 'manual'
	WHERE NOT EXISTS (
		SELECT 1 FROM tasks t JOIN circle_members cm ON cm.circle_id = task_circles.circle_id
		WHERE t.id = task_circles.task_id AND (
			(cm.member_type = 'group' AND cm.member_ref = t.origin_chat_jid)
			OR (cm.member_type = 'contact' AND cm.member_ref IN (
				t.origin_chat_jid, t.assignee_jid,
				COALESCE((SELECT c.jid FROM contacts c WHERE c.jid = t.assignee_jid OR c.lid || '@lid' = t.assignee_jid OR c.lid = t.assignee_jid LIMIT 1), ''),
				COALESCE((SELECT c.jid FROM contacts c WHERE c.lid || '@lid' = t.origin_chat_jid LIMIT 1), '')))))`

// ContactSourceCounts returns how many contact members are manual and auto.
func (s *Store) ContactSourceCounts() (manual, auto int) {
	s.DB.QueryRow(`SELECT COALESCE(SUM(source = 'manual'), 0), COALESCE(SUM(source = 'auto'), 0)
		FROM circle_members WHERE member_type = 'contact'`).Scan(&manual, &auto)
	return manual, auto
}

// AutoContact is an automatic contact member and what the model now says.
type AutoContact struct {
	CircleID int64   `json:"circle_id"`
	Ref      string  `json:"ref"`
	Home     []int64 `json:"home"`     // circles the person is fully in now (computed)
	Computed []int64 `json:"computed"` // circles of their groups
	Why      string  `json:"why"`
}

// AutoContacts lists every 'auto' contact member, with what the model now
// says about the person. These rows are not needed any more: the model
// computes the same thing from the groups.
func (s *Store) AutoContacts(m *CircleModel) ([]AutoContact, error) {
	rows, err := s.DB.Query(`SELECT circle_id, member_ref FROM circle_members
		WHERE member_type = 'contact' AND source = 'auto' ORDER BY circle_id, member_ref`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AutoContact{}
	for rows.Next() {
		var a AutoContact
		if rows.Scan(&a.CircleID, &a.Ref) != nil {
			continue
		}
		a.Home, a.Computed = []int64{}, []int64{}
		if p := m.Person(a.Ref); p != nil {
			a.Home, a.Computed = p.Home, p.Computed
		}
		switch {
		case len(a.Home) == 1:
			a.Why = "fully in " + m.Circles[a.Home[0]].Name + " (computed)"
		case len(a.Computed) >= 2:
			a.Why = "shared: in groups of " + strconv.Itoa(len(a.Computed)) + " circles"
		default:
			a.Why = "no counted group (left, hidden or big group)"
		}
		out = append(out, a)
	}
	return out, rows.Err()
}
