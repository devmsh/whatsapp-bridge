package reco

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Activity suggestions: every chat you used in the last 30 days that sits in
// no circle gets the existing circle that fits it best. The signal is real
// people, not words in a name:
//   - a group: how many of its people (not you) are already in the circle;
//   - a direct chat: how many of the circle's groups the person is in.
//
// A shared word in the name only breaks ties.

const (
	activityWindow = 30 * 86400
	// staleAfter drops name-based suggestions built from groups nobody used
	// for this long.
	staleAfter = 60 * 86400
)

// UncoveredChat is one active chat that is in no circle, with the best
// circle for it (CircleID 0 = no good fit; it stays "Unsorted").
type UncoveredChat struct {
	Kind          string `json:"kind"` // "group" | "contact"
	JID           string `json:"jid"`
	Name          string `json:"name"`
	RecentCount   int    `json:"recent_count"`
	LastMessageAt int64  `json:"last_message_at"`
	CircleID      int64  `json:"circle_id,omitempty"`
	CircleName    string `json:"circle_name,omitempty"`
	Reason        string `json:"reason,omitempty"`
	Shared        int    `json:"shared,omitempty"` // shared people (group) or shared groups (direct chat)
}

// people resolves the many forms of one person (phone JID, @lid JID) to one
// key: the phone JID when it is known.
type people struct {
	lidToPhone map[string]string // "123@lid" -> "966...@s.whatsapp.net"
	phoneToLID map[string]string
}

func (e *Engine) loadPeople() *people {
	p := &people{lidToPhone: map[string]string{}, phoneToLID: map[string]string{}}
	add := func(lid, phoneJID string) {
		lid = strings.TrimSuffix(lid, "@lid")
		if lid == "" || !strings.HasSuffix(phoneJID, "@s.whatsapp.net") {
			return
		}
		// A fake phone JID is the LID number put in the phone place. It is
		// not a phone, so it never wins over a real one.
		if jidUser(phoneJID) == lid {
			return
		}
		p.lidToPhone[lid+"@lid"] = phoneJID
		p.phoneToLID[phoneJID] = lid + "@lid"
	}
	if rows, err := e.s.DB.Query(`SELECT jid, lid FROM contacts WHERE lid != ''`); err == nil {
		for rows.Next() {
			var j, l string
			if rows.Scan(&j, &l) == nil {
				add(l, j)
			}
		}
		rows.Close()
	}
	if rows, err := e.s.DB.Query(`SELECT jid, phone FROM group_participants WHERE phone != '' AND jid LIKE '%@lid'`); err == nil {
		for rows.Next() {
			var j, ph string
			if rows.Scan(&j, &ph) == nil {
				add(j, ph+"@s.whatsapp.net")
			}
		}
		rows.Close()
	}
	return p
}

// key returns the one key for a person.
func (p *people) key(jid string) string {
	if ph, ok := p.lidToPhone[jid]; ok {
		return ph
	}
	return jid
}

// forms returns every known form of a person.
func (p *people) forms(jid string) []string {
	k := p.key(jid)
	out := []string{k}
	if l, ok := p.phoneToLID[k]; ok {
		out = append(out, l)
	}
	if k != jid {
		out = append(out, jid)
	}
	return out
}

type circleProfile struct {
	id     int64
	name   string
	terms  []string        // name + keywords
	groups map[string]bool // direct group members
	people map[string]bool // person keys: contact members + people of its groups
}

// Uncovered lists the active chats of the last 30 days that are in no
// circle, each with the best circle for it. Busiest first.
func (e *Engine) Uncovered(ownPhone string) ([]UncoveredChat, error) {
	now := time.Now().Unix()
	pp := e.loadPeople()

	me := map[string]bool{}
	if ownPhone != "" {
		for _, f := range pp.forms(ownPhone + "@s.whatsapp.net") {
			me[f] = true
		}
	}
	if v, _, _ := e.s.GetSyncState("own_jid"); v != "" {
		for _, f := range pp.forms(v) {
			me[f] = true
		}
	}

	hidden := map[string]bool{}
	for j := range e.s.HiddenChatForms() {
		hidden[j] = true
		hidden[pp.key(j)] = true
	}

	// Group participants by person key.
	groupPeople := map[string]map[string]bool{}
	if rows, err := e.s.DB.Query(`SELECT group_jid, jid, phone FROM group_participants`); err == nil {
		for rows.Next() {
			var gj, j, ph string
			if rows.Scan(&gj, &j, &ph) != nil {
				continue
			}
			if ph == strings.TrimSuffix(j, "@lid") {
				ph = "" // a fake phone: the LID number again
			}
			k := pp.key(canonicalPart(j, ph))
			if me[k] {
				continue
			}
			if groupPeople[gj] == nil {
				groupPeople[gj] = map[string]bool{}
			}
			groupPeople[gj][k] = true
		}
		rows.Close()
	}

	// Circles, from their direct members only, so the most specific circle
	// wins over a big parent that holds everything.
	circles, _ := e.s.ListActiveCircles()
	profiles := map[int64]*circleProfile{}
	order := []int64{}
	for _, c := range circles {
		cp := &circleProfile{id: c.ID, name: c.Name, groups: map[string]bool{}, people: map[string]bool{}}
		for _, t := range append([]string{c.Name}, c.Keywords...) {
			if len([]rune(normTerm(t))) >= 3 {
				cp.terms = append(cp.terms, t)
			}
		}
		profiles[c.ID] = cp
		order = append(order, c.ID)
	}
	coveredGroups := map[string]bool{}
	coveredPeople := map[string]bool{}
	if rows, err := e.s.DB.Query(`SELECT circle_id, member_type, member_ref FROM circle_members`); err == nil {
		for rows.Next() {
			var cid int64
			var mt, ref string
			if rows.Scan(&cid, &mt, &ref) != nil {
				continue
			}
			cp := profiles[cid]
			switch mt {
			case "group":
				coveredGroups[ref] = true
				if cp != nil {
					cp.groups[ref] = true
				}
			case "contact":
				k := pp.key(ref)
				coveredPeople[k] = true
				coveredPeople[ref] = true
				if cp != nil && !me[k] {
					cp.people[k] = true
				}
			}
		}
		rows.Close()
	}
	for _, cp := range profiles {
		for gj := range cp.groups {
			for k := range groupPeople[gj] {
				cp.people[k] = true
			}
		}
	}
	// A person in the groups of a circle is covered: their DM is computed
	// into that circle (fully in) or shared between circles.
	if m, err := e.s.LoadCircleModel(); err == nil {
		for _, p := range m.People() {
			if len(p.Home) > 0 || len(p.Computed) > 0 {
				for _, f := range p.Forms {
					coveredPeople[f] = true
				}
			}
		}
	}
	sc := newScorer(profiles, order, e.circleParents())

	names := e.chatNames()
	left := map[string]bool{}
	if rows, err := e.s.DB.Query(`SELECT jid FROM groups WHERE left_at != 0`); err == nil {
		for rows.Next() {
			var j string
			if rows.Scan(&j) == nil {
				left[j] = true
			}
		}
		rows.Close()
	}
	deleted := map[string]bool{} // deleted or archived
	if rows, err := e.s.DB.Query(`SELECT jid FROM chats WHERE deleted_at != 0 OR is_archived != 0`); err == nil {
		for rows.Next() {
			var j string
			if rows.Scan(&j) == nil {
				deleted[j] = true
			}
		}
		rows.Close()
	}

	rows, err := e.s.DB.Query(`SELECT chat_jid, COUNT(*), MAX(timestamp) FROM messages
		WHERE timestamp >= ? GROUP BY chat_jid`, now-activityWindow)
	if err != nil {
		return nil, err
	}
	type act struct {
		jid   string
		count int
		last  int64
	}
	var acts []act
	for rows.Next() {
		var a act
		if rows.Scan(&a.jid, &a.count, &a.last) == nil {
			acts = append(acts, a)
		}
	}
	rows.Close()

	// One row per person: a DM can show up under both forms.
	byKey := map[string]int{}
	out := []UncoveredChat{}
	for _, a := range acts {
		isGroup := strings.HasSuffix(a.jid, "@g.us")
		isDM := strings.HasSuffix(a.jid, "@s.whatsapp.net") || strings.HasSuffix(a.jid, "@lid")
		if !isGroup && !isDM {
			continue // broadcast, newsletter, status
		}
		k := a.jid
		if isDM {
			k = pp.key(a.jid)
		}
		if hidden[a.jid] || hidden[k] || deleted[a.jid] || left[a.jid] || me[k] {
			continue
		}
		if isGroup && coveredGroups[a.jid] {
			continue
		}
		if isDM && (coveredPeople[k] || coveredPeople[a.jid]) {
			continue
		}
		if i, ok := byKey[k]; ok {
			out[i].RecentCount += a.count
			if a.last > out[i].LastMessageAt {
				out[i].LastMessageAt = a.last
			}
			continue
		}
		u := UncoveredChat{Kind: "group", JID: a.jid, RecentCount: a.count, LastMessageAt: a.last}
		if isDM {
			u.Kind = "contact"
		}
		u.Name = firstNonEmpty(names[a.jid], names[k], "+"+jidUser(k))
		byKey[k] = len(out)
		out = append(out, u)
	}

	// People of the groups that are in no circle, for the direct-chat hop.
	personGroups := map[string][]string{}
	for gj, ps := range groupPeople {
		if coveredGroups[gj] || hidden[gj] || left[gj] {
			continue
		}
		for k := range ps {
			personGroups[k] = append(personGroups[k], gj)
		}
	}

	// Sibling groups: other live groups that share a rare word in the name
	// ("Sarde Support" and "Sarde New Design"). Their people help break ties.
	wordGroups := map[string][]string{}
	for gj := range groupPeople {
		if hidden[gj] || left[gj] {
			continue
		}
		for _, w := range tokenize(names[gj]) {
			w = strings.ToLower(w)
			if !stop[w] && len([]rune(w)) >= 3 {
				wordGroups[w] = append(wordGroups[w], gj)
			}
		}
	}
	siblingPeople := func(gj string) map[string]bool {
		out := map[string]bool{}
		for _, w := range tokenize(names[gj]) {
			sib := wordGroups[strings.ToLower(w)]
			if len(sib) < 2 || len(sib) > 10 {
				continue
			}
			for _, o := range sib {
				if o == gj {
					continue
				}
				for k := range groupPeople[o] {
					out[k] = true
				}
			}
		}
		return out
	}

	for i := range out {
		u := &out[i]
		if u.Kind == "group" {
			total := len(groupPeople[u.JID])
			// The floor: enough real overlap to be worth one click.
			floor := func(m matchResult) bool {
				return m.shared >= 2 || (m.shared >= 1 && (m.nameHit || total <= 2))
			}
			m, ok := sc.best(groupPeople[u.JID], "", u.Name, siblingPeople(u.JID), floor)
			if !ok {
				continue
			}
			u.CircleID, u.CircleName, u.Shared = m.c.id, m.c.name, m.shared
			verb := "are"
			if m.shared == 1 {
				verb = "is"
			}
			u.Reason = fmt.Sprintf("%d of its %s %s in %s.", m.shared, plural(total, "person", "people"), verb, m.c.name)
			if m.nameHit {
				u.Reason += " The name matches too."
			}
			continue
		}

		// A direct chat: first the circle's own groups that the person is in.
		k := pp.key(u.JID)
		var best *circleProfile
		var bestGroups []string
		for _, cid := range order {
			cp := profiles[cid]
			var in []string
			for gj := range cp.groups {
				// Never a hidden group, one you left, or a big community.
				if hidden[gj] || left[gj] || len(groupPeople[gj]) > maxHopGroup+1 {
					continue
				}
				if groupPeople[gj][k] {
					in = append(in, gj)
				}
			}
			if len(in) > len(bestGroups) {
				best, bestGroups = cp, in
			}
		}
		if best != nil {
			sort.Strings(bestGroups)
			u.CircleID, u.CircleName, u.Shared = best.id, best.name, len(bestGroups)
			u.Reason = fmt.Sprintf("In %d %s group(s): %s.", len(bestGroups), best.name, groupList(bestGroups, names))
			continue
		}
		// Then one hop: a group (in no circle) that the person shares with
		// people of a circle.
		var hop matchResult
		hopGroup := ""
		for _, gj := range personGroups[k] {
			// Only small working groups: sharing a big community group with
			// someone says nothing about work together.
			others := len(groupPeople[gj]) - 1
			if others > maxHopGroup {
				continue
			}
			m, ok := sc.best(groupPeople[gj], k, names[gj], nil,
				func(m matchResult) bool { return m.shared >= 2 || (m.shared >= 1 && others <= 2) })
			if !ok {
				continue
			}
			if hopGroup == "" || m.score > hop.score {
				hop, hopGroup = m, gj
			}
		}
		if hopGroup == "" {
			continue
		}
		u.CircleID, u.CircleName, u.Shared = hop.c.id, hop.c.name, hop.shared
		u.Reason = fmt.Sprintf("Shares the group “%s” with %s from %s.",
			firstNonEmpty(names[hopGroup], hopGroup), plural(hop.shared, "person", "people"), hop.c.name)
	}

	sort.SliceStable(out, func(i, j int) bool {
		if out[i].RecentCount != out[j].RecentCount {
			return out[i].RecentCount > out[j].RecentCount
		}
		return out[i].LastMessageAt > out[j].LastMessageAt
	})
	return out, nil
}

// activityRecs turns the uncovered chats that have a good circle into
// one-click "add to circle" suggestions. They rank above all other kinds.
func activityRecs(unc []UncoveredChat) []Recommendation {
	out := []Recommendation{}
	for _, u := range unc {
		if u.CircleID == 0 {
			continue
		}
		out = append(out, Recommendation{
			ID:       "act:" + u.JID,
			Type:     "add_to_circle",
			Kind:     "activity",
			CircleID: u.CircleID,
			Title:    "Add “" + u.Name + "” to “" + u.CircleName + "”",
			Reason:   u.Reason + " " + strconv.Itoa(u.RecentCount) + " messages in the last 30 days.",
			Score:    1000 + float64(u.RecentCount),
			Members:  []RecMember{{Type: u.Kind, Ref: u.JID, Label: u.Name}},
		})
	}
	return out
}

// chatNames maps chat and contact JIDs to a display name.
func (e *Engine) chatNames() map[string]string {
	m := e.loadContactNames()
	if rows, err := e.s.DB.Query(`SELECT jid, name FROM groups WHERE name != ''`); err == nil {
		for rows.Next() {
			var j, n string
			if rows.Scan(&j, &n) == nil {
				m[j] = n
			}
		}
		rows.Close()
	}
	if rows, err := e.s.DB.Query(`SELECT jid, name FROM chats WHERE name != ''`); err == nil {
		for rows.Next() {
			var j, n string
			if rows.Scan(&j, &n) == nil && m[j] == "" {
				m[j] = n
			}
		}
		rows.Close()
	}
	if rows, err := e.s.DB.Query(`SELECT lid, name, push_name, business_name FROM contacts WHERE lid != ''`); err == nil {
		for rows.Next() {
			var l, n, p, b string
			if rows.Scan(&l, &n, &p, &b) == nil {
				if best := firstNonEmpty(n, b, p); best != "" {
					m[strings.TrimSuffix(l, "@lid")+"@lid"] = best
				}
			}
		}
		rows.Close()
	}
	return m
}

// normTerm lowercases and drops everything but letters and digits.
func normTerm(s string) string {
	return strings.ToLower(splitRe.ReplaceAllString(s, ""))
}

// nameMatches reports whether a chat name holds one of the circle's terms
// as whole words ("ECO" matches "ECO team", not "onecommunity").
func nameMatches(name string, terms []string) bool {
	words := nameWords(name)
	if len(words) == 0 {
		return false
	}
	for _, t := range terms {
		tw := nameWords(t)
		if len(tw) == 0 {
			continue
		}
	next:
		for i := 0; i+len(tw) <= len(words); i++ {
			for j := range tw {
				if words[i+j] != tw[j] {
					continue next
				}
			}
			return true
		}
	}
	return false
}

// nameWords splits a name into lowercase words.
func nameWords(s string) []string {
	out := []string{}
	for _, w := range splitRe.Split(strings.ToLower(s), -1) {
		if w != "" {
			out = append(out, w)
		}
	}
	return out
}

// groupList names up to two groups, then "+N more".
func groupList(jids []string, names map[string]string) string {
	out := []string{}
	for i, gj := range jids {
		if i == 2 {
			out = append(out, fmt.Sprintf("+%d more", len(jids)-2))
			break
		}
		out = append(out, firstNonEmpty(names[gj], gj))
	}
	return strings.Join(out, ", ")
}

// circleParents maps a circle id to its direct parent circle ids.
func (e *Engine) circleParents() map[int64][]int64 {
	out := map[int64][]int64{}
	rows, err := e.s.DB.Query(`SELECT circle_id, member_ref FROM circle_members WHERE member_type = 'circle'`)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var parent int64
		var ref string
		if rows.Scan(&parent, &ref) != nil {
			continue
		}
		if child, err := strconv.ParseInt(ref, 10, 64); err == nil {
			out[child] = append(out[child], parent)
		}
	}
	return out
}

// scorer ranks circles for a set of people.
//
// A person counts most for their most specific circles. Someone in MoFA is
// also in MoFA's parents (Sentra, ID8, OneStudio), but that is the same
// fact, so only MoFA gets the point. And a person in many unrelated circles
// (a colleague in every project) gives each one only a small share.
type scorer struct {
	profiles map[int64]*circleProfile
	order    []int64
	weight   map[string]map[int64]float64 // person -> circle -> share
}

func newScorer(profiles map[int64]*circleProfile, order []int64, parents map[int64][]int64) *scorer {
	ancestors := map[int64]map[int64]bool{}
	var walk func(id int64, seen map[int64]bool)
	walk = func(id int64, seen map[int64]bool) {
		for _, p := range parents[id] {
			if !seen[p] {
				seen[p] = true
				walk(p, seen)
			}
		}
	}
	for _, id := range order {
		seen := map[int64]bool{}
		walk(id, seen)
		ancestors[id] = seen
	}
	in := map[string][]int64{}
	for _, id := range order {
		for k := range profiles[id].people {
			in[k] = append(in[k], id)
		}
	}
	w := map[string]map[int64]float64{}
	for k, cs := range in {
		// drop a circle when a sub-circle of it also holds this person
		hidden := map[int64]bool{}
		for _, c := range cs {
			for a := range ancestors[c] {
				hidden[a] = true
			}
		}
		leaves := []int64{}
		for _, c := range cs {
			if !hidden[c] {
				leaves = append(leaves, c)
			}
		}
		w[k] = map[int64]float64{}
		for _, c := range leaves {
			w[k][c] = 1 / float64(len(leaves))
		}
	}
	return &scorer{profiles: profiles, order: order, weight: w}
}

// nameBonus is what the circle name or a keyword in the chat name adds. It
// is half a specific shared person: it only breaks ties.
const nameBonus = 0.5

// maxHopGroup is the biggest group (other people) a direct chat may borrow
// a circle from.
const maxHopGroup = 15

type matchResult struct {
	c       *circleProfile
	score   float64
	shared  int // people of the set who are in the circle at all
	nameHit bool
}

// best returns the best circle for a set of people (skip = a person to leave
// out) that passes ok. People of sibling groups (same name word) count half.
// A name match adds a little, mostly to break ties.
func (sc *scorer) best(ps map[string]bool, skip, name string, siblings map[string]bool,
	ok func(matchResult) bool) (matchResult, bool) {
	var best matchResult
	found := false
	for _, cid := range sc.order {
		cp := sc.profiles[cid]
		m := matchResult{c: cp, nameHit: nameMatches(name, cp.terms)}
		for k := range ps {
			if k == skip || !cp.people[k] {
				continue
			}
			m.shared++
			m.score += sc.weight[k][cid]
		}
		for k := range siblings {
			if k != skip && !ps[k] && cp.people[k] {
				m.score += 0.5 * sc.weight[k][cid]
			}
		}
		if m.score == 0 && !m.nameHit {
			continue
		}
		if m.nameHit {
			m.score += nameBonus
		}
		if ok != nil && !ok(m) {
			continue
		}
		if !found || m.score > best.score ||
			(m.score == best.score && len(cp.people) < len(best.c.people)) {
			best, found = m, true
		}
	}
	return best, found
}

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return strconv.Itoa(n) + " " + many
}
