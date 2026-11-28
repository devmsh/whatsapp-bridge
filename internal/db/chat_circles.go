package db

import "sort"

// ChatCircles says which circles one chat belongs to, for the circle chip
// in the chat header and the dot in the chat list.
//
//   - A group belongs to the circles that hold it directly.
//   - A DM of a person fully in a circle belongs to that circle (Home).
//   - A DM of a shared person belongs to no single circle. Shared is true
//     and CircleIDs lists the circles the person appears in.
type ChatCircles struct {
	JID       string  `json:"jid"`
	Kind      string  `json:"kind"` // group | dm
	Shared    bool    `json:"shared"`
	CircleIDs []int64 `json:"circle_ids"`
}

// sortByName orders circle ids by circle name, so "the first circle" is the
// same everywhere.
func (g *CircleGraph) sortByName(ids []int64) []int64 {
	out := append([]int64{}, ids...)
	sort.SliceStable(out, func(i, j int) bool {
		a, b := g.Circles[out[i]].Name, g.Circles[out[j]].Name
		if a != b {
			return a < b
		}
		return out[i] < out[j]
	})
	return out
}

// groupCircleMap returns group JID -> the circles that hold it directly.
func (s *Store) groupCircleMap() (map[string][]int64, error) {
	rows, err := s.DB.Query(`SELECT member_ref, circle_id FROM circle_members WHERE member_type = 'group'`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]int64{}
	for rows.Next() {
		var j string
		var cid int64
		if rows.Scan(&j, &cid) == nil {
			out[j] = append(out[j], cid)
		}
	}
	return out, rows.Err()
}

// ChatCirclesFor returns the circles of one chat (see ChatCircles).
func (s *Store) ChatCirclesFor(m *CircleModel, jid string) (ChatCircles, error) {
	out := ChatCircles{JID: jid, Kind: "dm", CircleIDs: []int64{}}
	if isGroupJID(jid) {
		out.Kind = "group"
		gm, err := s.groupCircleMap()
		if err != nil {
			return out, err
		}
		out.CircleIDs = m.sortByName(gm[jid])
		return out, nil
	}
	if p := m.Person(jid); p != nil {
		if p.Shared() {
			out.Shared = true
			out.CircleIDs = m.sortByName(p.Computed)
		} else {
			out.CircleIDs = m.sortByName(p.Home)
		}
	}
	return out, nil
}

// ChatCircleMap returns the circles of every chat that has any, keyed by
// chat JID (both forms of a DM). Hidden chats are left out, so the chat list
// never learns anything about them while they are locked.
func (s *Store) ChatCircleMap(m *CircleModel) (map[string]ChatCircles, error) {
	hidden := s.HiddenChatForms()
	gm, err := s.groupCircleMap()
	if err != nil {
		return nil, err
	}
	out := map[string]ChatCircles{}
	for j, ids := range gm {
		if hidden[j] {
			continue
		}
		out[j] = ChatCircles{JID: j, Kind: "group", CircleIDs: m.sortByName(ids)}
	}
	for _, p := range m.People() {
		ids, shared := p.Home, false
		if p.Shared() {
			ids, shared = p.Computed, true
		}
		if len(ids) == 0 {
			continue
		}
		for _, f := range m.dmChatForms(p) {
			if hidden[f] {
				continue
			}
			out[f] = ChatCircles{JID: f, Kind: "dm", Shared: shared, CircleIDs: m.sortByName(ids)}
		}
	}
	return out, nil
}

func isGroupJID(jid string) bool {
	return len(jid) > 5 && jid[len(jid)-5:] == "@g.us"
}
