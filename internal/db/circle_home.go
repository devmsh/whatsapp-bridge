package db

import (
	"slices"
	"sort"
	"strings"
	"time"
)

// The circle home: everything one circle page shows, computed in one pass.
// The web UI (another task) builds the page on this.

// HomeOptions carries the request's view rules.
type HomeOptions struct {
	// Subs rolls sub-circles up into the circle (default on in the API).
	Subs bool
	// KeepTask says whether a task may be shown (the Tasks page private-mode
	// rule). nil keeps all.
	KeepTask func(id int64, originChat string) bool
	// HideChat says a chat (any form) must not show. Hidden chats while
	// locked. nil hides none.
	HideChat func(jid string) bool
	// SelfPats find mentions of me in messages.mentions (see
	// UnreadMentionCounts). Empty: no mention items.
	SelfPats []string
	// Now is the clock (0 = time.Now()).
	Now int64
}

// HomeRef is a circle in a breadcrumb or a list.
type HomeRef struct {
	ID    int64  `json:"id"`
	Name  string `json:"name"`
	Color string `json:"color"`
}

// HomeTaskCounts are open tasks by kind. An open task with no kind counts as
// on_me, the same as the Tasks sidebar.
type HomeTaskCounts struct {
	Total      int `json:"total"`
	OnMe       int `json:"on_me"`
	AskedByMe  int `json:"asked_by_me"`
	TeamClient int `json:"team_client"`
}

// HomeCounts are the numbers at the top of a circle (and on each sub-circle
// card).
type HomeCounts struct {
	NeedsYou        int            `json:"needs_you"`
	OpenTasks       HomeTaskCounts `json:"open_tasks"`
	MaybeDone       int            `json:"maybe_done"`
	MeetingsNext14d int            `json:"meetings_next_14d"`
	ActiveChats30d  int            `json:"active_chats_30d"`
}

// HomeChild is a sub-circle card.
type HomeChild struct {
	HomeRef
	Counts HomeCounts `json:"counts"`
}

// NeedItem is one ranked "needs you" row. The ranking is FocusStream's:
// overdue 3 > awaiting reply 2.5 > due today 2 > maybe done 1.5 > mention 1.
type NeedItem struct {
	Kind     string  `json:"kind"` // overdue | awaiting_reply | due_today | maybe_done | mention
	Score    float64 `json:"score"`
	TaskID   int64   `json:"task_id,omitempty"`
	Title    string  `json:"title"`
	ChatJID  string  `json:"chat_jid,omitempty"`
	ChatName string  `json:"chat_name,omitempty"`
	TS       int64   `json:"ts"`
	Count    int     `json:"count,omitempty"` // mentions: how many unread
	// CircleID and CircleName are the sub-circle the item comes from, when
	// it is rolled up from one ("in MoFA"). Empty when it is the open circle.
	CircleID   int64  `json:"circle_id,omitempty"`
	CircleName string `json:"circle_name,omitempty"`
}

// HomeTask is a task row of the circle home: the task, plus the sub-circle
// it comes from when it is rolled up from one ("in MoFA"). Empty when the
// task is in the open circle itself.
type HomeTask struct {
	Task
	CircleID   int64  `json:"circle_id,omitempty"`
	CircleName string `json:"circle_name,omitempty"`
}

// HomeMeeting is a meeting row.
type HomeMeeting struct {
	ID            int64  `json:"id"`
	Title         string `json:"title"`
	Status        string `json:"status"`
	ReviewStatus  string `json:"review_status"`
	StartsAt      int64  `json:"starts_at"`
	OriginChatJID string `json:"origin_chat_jid"`
}

// HomeChat is a chat row.
type HomeChat struct {
	JID           string  `json:"jid"`
	Name          string  `json:"name"`
	Kind          string  `json:"kind"` // group | dm
	Via           string  `json:"via"`  // group | manual | computed
	LastMessageAt int64   `json:"last_message_at"`
	UnreadCount   int     `json:"unread_count"`
	Archived      bool    `json:"archived"`
	AwaitingReply bool    `json:"awaiting_reply,omitempty"`
	circles       []int64 // the circles of the tree that hold the chat
}

// HomePerson is a person row.
type HomePerson struct {
	JID          string   `json:"jid"`
	Name         string   `json:"name"`
	CircleID     int64    `json:"circle_id,omitempty"` // the (sub-)circle they are fully in
	Manual       bool     `json:"manual,omitempty"`    // added by hand
	OtherCircles []string `json:"other_circles"`       // shared: the circles outside this tree; [] when fully in
}

// HomeDigest is the age of the circle's AI digest.
type HomeDigest struct {
	Date    int64 `json:"date"`
	AgeDays int   `json:"age_days"`
}

// HomeMeetings: upcoming (next 14 days), recent (last 30 days), no time yet.
type HomeMeetings struct {
	Upcoming []HomeMeeting `json:"upcoming"`
	Recent   []HomeMeeting `json:"recent"`
	NoTime   []HomeMeeting `json:"no_time"`
}

// HomeChats: active in the last 30 days, and quiet (older, or archived).
type HomeChats struct {
	Active []HomeChat `json:"active"`
	Quiet  []HomeChat `json:"quiet"`
}

// HomePeople: fully in the circle, and shared with other circles.
type HomePeople struct {
	FullyIn []HomePerson `json:"fully_in"`
	Shared  []HomePerson `json:"shared"`
}

// CircleHome is the whole page.
type CircleHome struct {
	Circle       *Circle      `json:"circle"`
	Subs         bool         `json:"subs"`
	Breadcrumb   []HomeRef    `json:"breadcrumb"`
	Children     []HomeChild  `json:"children"`
	Counts       HomeCounts   `json:"counts"`
	NeedsYou     []NeedItem   `json:"needs_you"`
	Tasks        []HomeTask   `json:"tasks"`
	Meetings     HomeMeetings `json:"meetings"`
	Chats        HomeChats    `json:"chats"`
	People       HomePeople   `json:"people"`
	Digest       *HomeDigest  `json:"digest"`
	Stale        bool         `json:"stale"` // no activity in 30 days
	LastActivity int64        `json:"last_activity"`
}

const (
	homeActiveWindow   = 30 * 86400
	homeAwaitingWindow = 7 * 86400
	homeMeetingAhead   = 14 * 86400
	homeMeetingBack    = 30 * 86400
	homeNeedsCap       = 30
)

// homeData is loaded once per request and shared by the circle and its
// sub-circle cards.
type homeData struct {
	s        *Store
	m        *CircleModel
	opt      HomeOptions
	now      int64
	tasks    []Task
	meetings map[int64][]HomeMeeting // circle -> meetings linked to it
	chats    map[string]Chat
	deleted  map[string]bool
	names    map[string]string
	lastIn   map[string]bool // DM jid -> last message is from them
	mentions map[string]int
}

// CircleHome builds the circle home. It returns nil when the circle does
// not exist.
func (s *Store) CircleHome(id int64, opt HomeOptions) (*CircleHome, error) {
	c, err := s.GetCircle(id)
	if err != nil || c == nil {
		return nil, err
	}
	// LoadCircleModelFor lets an archived circle still claim its own people.
	cm, err := s.LoadCircleModelFor(id)
	if err != nil {
		return nil, err
	}
	d, err := s.newHomeDataWith(opt, cm)
	if err != nil {
		return nil, err
	}
	m := d.m

	h := &CircleHome{Circle: c, Subs: opt.Subs, Breadcrumb: []HomeRef{}, Children: []HomeChild{}}
	path := m.Path(id)
	if m.Archived(id) {
		// The graph drops an archived circle's links, so the path is built
		// from the parent it still has in the table.
		path = []int64{id}
		if ps := s.parentCircles(id); len(ps) > 0 {
			path = append(m.Path(slices.Min(ps)), id)
		}
	}
	for _, pid := range path {
		pc := m.Circles[pid]
		h.Breadcrumb = append(h.Breadcrumb, HomeRef{ID: pid, Name: pc.Name, Color: pc.Color})
	}
	for _, cid := range m.Children[id] {
		cc := m.Circles[cid]
		part := d.build(cid, true, false)
		h.Children = append(h.Children, HomeChild{HomeRef: HomeRef{ID: cid, Name: cc.Name, Color: cc.Color}, Counts: part.Counts})
	}
	sort.Slice(h.Children, func(i, j int) bool {
		return strings.ToLower(h.Children[i].Name) < strings.ToLower(h.Children[j].Name)
	})

	full := d.build(id, opt.Subs, true)
	h.Counts, h.NeedsYou, h.Tasks = full.Counts, full.NeedsYou, full.Tasks
	h.Meetings = full.Meetings
	h.Chats = full.Chats
	h.People = full.People
	h.Stale, h.LastActivity = full.Stale, full.LastActivity

	if dg, _ := s.GetCircleDigest(id); dg != nil {
		h.Digest = &HomeDigest{Date: dg.GeneratedAt, AgeDays: int((d.now - dg.GeneratedAt) / 86400)}
	}
	return h, nil
}

// newHomeData loads the circle model and the shared rows once.
func (s *Store) newHomeData(opt HomeOptions) (*homeData, error) {
	m, err := s.LoadCircleModel()
	if err != nil {
		return nil, err
	}
	return s.newHomeDataWith(opt, m)
}

// newHomeDataWith is newHomeData with a circle model the caller loaded.
func (s *Store) newHomeDataWith(opt HomeOptions, m *CircleModel) (*homeData, error) {
	d := &homeData{s: s, m: m, opt: opt, now: opt.Now, meetings: map[int64][]HomeMeeting{},
		chats: map[string]Chat{}, deleted: map[string]bool{}, names: map[string]string{},
		lastIn: map[string]bool{}, mentions: map[string]int{}}
	if d.now == 0 {
		d.now = time.Now().Unix()
	}
	if err := d.load(); err != nil {
		return nil, err
	}
	return d, nil
}

// CircleRowCounts are the numbers on one row of the circle tree.
type CircleRowCounts struct {
	ID        int64 `json:"id"`
	NeedsYou  int   `json:"needs_you"`
	OpenTasks int   `json:"open_tasks"`
	// NextMeeting is the start of the next meeting that is not closed (any
	// day ahead, not only the next 14), 0 when there is none.
	NextMeeting int64 `json:"next_meeting"`
}

// CircleCounts gives the tree row numbers of every circle in one pass: the
// rows are loaded once and shared, like the sub-circle cards of a home. The
// roll-up rules are the home's (opt.Subs), so a row matches its page.
func (s *Store) CircleCounts(opt HomeOptions) ([]CircleRowCounts, error) {
	d, err := s.newHomeData(opt)
	if err != nil {
		return nil, err
	}
	ids := make([]int64, 0, len(d.m.Circles))
	for id := range d.m.Circles {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	out := make([]CircleRowCounts, 0, len(ids))
	for _, id := range ids {
		p := d.build(id, opt.Subs, false)
		row := CircleRowCounts{ID: id, NeedsYou: p.Counts.NeedsYou, OpenTasks: p.Counts.OpenTasks.Total}
		for cid := range d.m.Subtree(id, opt.Subs) {
			for _, mt := range d.meetings[cid] {
				if mt.StartsAt < d.now || meetingClosed(mt.Status) {
					continue
				}
				if row.NextMeeting == 0 || mt.StartsAt < row.NextMeeting {
					row.NextMeeting = mt.StartsAt
				}
			}
		}
		out = append(out, row)
	}
	return out, nil
}

func meetingClosed(status string) bool {
	return status == "cancelled" || status == "lapsed" || status == "resolved"
}

func (d *homeData) hide(jid string) bool {
	return d.opt.HideChat != nil && d.opt.HideChat(jid)
}

func (d *homeData) load() error {
	s := d.s
	rows, err := s.DB.Query(`SELECT ` + taskColumns() + ` FROM tasks
		WHERE status IN ('open','in_progress') AND review_status != 'rejected'
		ORDER BY COALESCE(NULLIF(due_at,0), 9999999999), updated_at DESC`)
	if err != nil {
		return err
	}
	all, err := s.scanTaskList(rows)
	if err != nil {
		return err
	}
	for _, t := range all {
		if d.opt.KeepTask != nil && !d.opt.KeepTask(t.ID, t.OriginChatJID) {
			continue
		}
		if t.MaybeDone != nil && d.hide(t.MaybeDone.ChatJID) {
			t.MaybeDone = nil
		}
		d.tasks = append(d.tasks, t)
	}

	mrows, err := s.DB.Query(`SELECT mc.circle_id, m.id, m.title, m.status, m.review_status, m.starts_at, m.origin_chat_jid
		FROM meeting_circles mc JOIN meetings m ON m.id = mc.meeting_id
		WHERE m.review_status != 'rejected'`)
	if err != nil {
		return err
	}
	for mrows.Next() {
		var cid int64
		var hm HomeMeeting
		if mrows.Scan(&cid, &hm.ID, &hm.Title, &hm.Status, &hm.ReviewStatus, &hm.StartsAt, &hm.OriginChatJID) != nil {
			continue
		}
		if hm.OriginChatJID != "" && d.hide(hm.OriginChatJID) {
			continue
		}
		d.meetings[cid] = append(d.meetings[cid], hm)
	}
	mrows.Close()

	crows, err := s.DB.Query(`SELECT jid, name, chat_type, last_message_at, unread_count, is_archived, is_muted, deleted_at FROM chats`)
	if err != nil {
		return err
	}
	for crows.Next() {
		var c Chat
		var del int64
		if crows.Scan(&c.JID, &c.Name, &c.ChatType, &c.LastMessageAt, &c.UnreadCount, &c.IsArchived, &c.IsMuted, &del) != nil {
			continue
		}
		d.chats[c.JID] = c
		if del > 0 {
			d.deleted[c.JID] = true
		}
	}
	crows.Close()
	return nil
}

func (d *homeData) chatName(jid string) string {
	if v, ok := d.names[jid]; ok {
		return v
	}
	v := d.s.ChatName(jid)
	d.names[jid] = v
	return v
}

// awaiting says the DM's last message is from the other person and recent.
func (d *homeData) awaiting(jid string, c Chat) bool {
	if strings.HasSuffix(jid, "@g.us") || c.IsArchived || c.LastMessageAt < d.now-homeAwaitingWindow {
		return false
	}
	if v, ok := d.lastIn[jid]; ok {
		return v
	}
	var fromMe int
	err := d.s.DB.QueryRow(`SELECT is_from_me FROM messages WHERE chat_jid = ?
		ORDER BY timestamp DESC LIMIT 1`, jid).Scan(&fromMe)
	v := err == nil && fromMe == 0
	d.lastIn[jid] = v
	return v
}

// from picks the sub-circle an item comes from, for the "in MoFA" chip. It
// is 0 when the item is in the open circle itself, or in no circle of the
// tree.
//
// The links are first cut to the tree, then to their leaves: a circle is
// dropped when a circle under it is linked too ([MoFA, Sentra, ID8] is just
// MoFA; its parents are implied). This is the rule of leafCircleIds in the
// web app. When more leaves are left, the deepest wins (then the smaller id).
//
// openWins is for chats: a chat that is a direct member of the open circle
// gets no chip, even when a sub-circle holds it too. A task link to the open
// circle is often only a rolled-up parent link, so tasks use the leaf rule.
func (d *homeData) from(open int64, tree map[int64]bool, ids []int64, openWins bool) (int64, string) {
	in := []int64{}
	for _, cid := range ids {
		if cid == 0 || !tree[cid] {
			continue
		}
		if openWins && cid == open {
			return 0, ""
		}
		in = append(in, cid)
	}
	pick, depth := int64(0), 0
	for _, cid := range d.m.Collapse(in) { // sorted by id
		if cid == open {
			return 0, "" // only left when nothing under it is linked
		}
		if n := len(d.m.Path(cid)); n > depth {
			pick, depth = cid, n
		}
	}
	if pick == 0 {
		return 0, ""
	}
	if c, ok := d.m.Circles[pick]; ok {
		return pick, c.Name
	}
	return 0, ""
}

type homePart struct {
	Counts       HomeCounts
	NeedsYou     []NeedItem
	Tasks        []HomeTask
	Meetings     HomeMeetings
	Chats        HomeChats
	People       HomePeople
	Stale        bool
	LastActivity int64
}

// build computes one circle (with subs: its subtree). lists=false computes
// only what the counts need (sub-circle cards).
func (d *homeData) build(id int64, subs, lists bool) homePart {
	var p homePart
	m := d.m
	tree := m.Subtree(id, subs)
	p.Tasks = []HomeTask{}
	p.NeedsYou = []NeedItem{}
	p.Meetings.Upcoming, p.Meetings.Recent, p.Meetings.NoTime = []HomeMeeting{}, []HomeMeeting{}, []HomeMeeting{}
	p.Chats.Active, p.Chats.Quiet = []HomeChat{}, []HomeChat{}
	p.People.FullyIn, p.People.Shared = []HomePerson{}, []HomePerson{}

	// Tasks: linked to a circle of the subtree.
	dayEnd := endOfDay(d.now)
	for _, t := range d.tasks {
		in := false
		for _, cid := range t.CircleIDs {
			if tree[cid] {
				in = true
				break
			}
		}
		if !in {
			continue
		}
		fromID, fromName := d.from(id, tree, t.CircleIDs, false)
		p.Tasks = append(p.Tasks, HomeTask{Task: t, CircleID: fromID, CircleName: fromName})
		p.Counts.OpenTasks.Total++
		switch t.Kind {
		case KindAskedByMe:
			p.Counts.OpenTasks.AskedByMe++
		case KindTeamClient:
			p.Counts.OpenTasks.TeamClient++
		default:
			p.Counts.OpenTasks.OnMe++
		}
		chatName := t.ChatName
		switch {
		case t.DueAt > 0 && t.DueAt < d.now:
			p.NeedsYou = append(p.NeedsYou, NeedItem{Kind: "overdue", Score: 3, TaskID: t.ID, Title: t.Title,
				ChatJID: t.OriginChatJID, ChatName: chatName, TS: t.DueAt, CircleID: fromID, CircleName: fromName})
		case t.DueAt >= d.now && t.DueAt <= dayEnd:
			p.NeedsYou = append(p.NeedsYou, NeedItem{Kind: "due_today", Score: 2, TaskID: t.ID, Title: t.Title,
				ChatJID: t.OriginChatJID, ChatName: chatName, TS: t.DueAt, CircleID: fromID, CircleName: fromName})
		}
		if t.MaybeDone != nil {
			p.Counts.MaybeDone++
			p.NeedsYou = append(p.NeedsYou, NeedItem{Kind: "maybe_done", Score: 1.5, TaskID: t.ID, Title: t.Title,
				ChatJID: t.MaybeDone.ChatJID, ChatName: d.chatName(t.MaybeDone.ChatJID), TS: t.MaybeDone.TS,
				CircleID: fromID, CircleName: fromName})
		}
	}

	// Meetings linked to a circle of the subtree, once each.
	seenMeeting := map[int64]bool{}
	for cid := range tree {
		for _, mt := range d.meetings[cid] {
			if seenMeeting[mt.ID] {
				continue
			}
			seenMeeting[mt.ID] = true
			closed := meetingClosed(mt.Status)
			switch {
			case mt.StartsAt == 0:
				if !closed && mt.Status != "held" {
					p.Meetings.NoTime = append(p.Meetings.NoTime, mt)
				}
			case mt.StartsAt >= d.now && mt.StartsAt <= d.now+homeMeetingAhead:
				if !closed {
					p.Meetings.Upcoming = append(p.Meetings.Upcoming, mt)
				}
			case mt.StartsAt < d.now && mt.StartsAt >= d.now-homeMeetingBack:
				if mt.Status != "cancelled" {
					p.Meetings.Recent = append(p.Meetings.Recent, mt)
				}
			}
		}
	}
	sort.Slice(p.Meetings.Upcoming, func(i, j int) bool { return p.Meetings.Upcoming[i].StartsAt < p.Meetings.Upcoming[j].StartsAt })
	sort.Slice(p.Meetings.Recent, func(i, j int) bool { return p.Meetings.Recent[i].StartsAt > p.Meetings.Recent[j].StartsAt })
	sort.Slice(p.Meetings.NoTime, func(i, j int) bool { return p.Meetings.NoTime[i].ID > p.Meetings.NoTime[j].ID })
	p.Counts.MeetingsNext14d = len(p.Meetings.Upcoming)

	// Chats. One row per person: the phone and @lid forms of one DM are
	// one chat; the most recent form wins.
	cc, _ := d.s.CircleChats(m, id, subs)
	byKey := map[string]int{}
	rowsOut := []HomeChat{}
	unread := map[string]int{}
	chatCircles := map[string][]int64{}
	for _, ch := range cc {
		if d.deleted[ch.JID] || d.hide(ch.JID) {
			continue
		}
		c, ok := d.chats[ch.JID]
		if !ok && ch.Via != "group" {
			continue // a manual contact with no chat yet
		}
		kind := "dm"
		key := ch.JID
		if strings.HasSuffix(ch.JID, "@g.us") {
			kind = "group"
		} else if pp := m.Person(ch.JID); pp != nil {
			key = pp.Key
		}
		row := HomeChat{JID: ch.JID, Kind: kind, Via: ch.Via, LastMessageAt: c.LastMessageAt,
			UnreadCount: c.UnreadCount, Archived: c.IsArchived, circles: ch.CircleIDs}
		if i, ok := byKey[key]; ok {
			// Both forms are one chat: it is in the circles of both.
			both := append(append([]int64{}, rowsOut[i].circles...), row.circles...)
			if row.LastMessageAt > rowsOut[i].LastMessageAt {
				row.UnreadCount += rowsOut[i].UnreadCount
				rowsOut[i] = row
			} else {
				rowsOut[i].UnreadCount += row.UnreadCount
			}
			rowsOut[i].circles = both
			continue
		}
		byKey[key] = len(rowsOut)
		rowsOut = append(rowsOut, row)
	}
	for i := range rowsOut {
		r := &rowsOut[i]
		if r.LastMessageAt > p.LastActivity {
			p.LastActivity = r.LastMessageAt
		}
		if kind := r.Kind; kind == "dm" && d.awaiting(r.JID, d.chats[r.JID]) {
			r.AwaitingReply = true
		}
		if r.UnreadCount > 0 && !r.Archived {
			unread[r.JID] = r.UnreadCount
			chatCircles[r.JID] = r.circles
		}
		active := !r.Archived && r.LastMessageAt >= d.now-homeActiveWindow
		if active {
			p.Counts.ActiveChats30d++
		}
		if lists || r.AwaitingReply {
			r.Name = d.chatName(r.JID)
		}
		if r.AwaitingReply {
			fromID, fromName := d.from(id, tree, r.circles, true)
			p.NeedsYou = append(p.NeedsYou, NeedItem{Kind: "awaiting_reply", Score: 2.5, Title: "Waiting for your reply",
				ChatJID: r.JID, ChatName: r.Name, TS: r.LastMessageAt, CircleID: fromID, CircleName: fromName})
		}
		if lists {
			if active {
				p.Chats.Active = append(p.Chats.Active, *r)
			} else {
				p.Chats.Quiet = append(p.Chats.Quiet, *r)
			}
		}
	}
	p.Stale = p.LastActivity < d.now-homeActiveWindow
	sort.Slice(p.Chats.Active, func(i, j int) bool { return p.Chats.Active[i].LastMessageAt > p.Chats.Active[j].LastMessageAt })
	sort.Slice(p.Chats.Quiet, func(i, j int) bool { return p.Chats.Quiet[i].LastMessageAt > p.Chats.Quiet[j].LastMessageAt })

	// Mentions of me in unread messages.
	if len(d.opt.SelfPats) > 0 && len(unread) > 0 {
		// Sub-circle cards ask about the same chats: ask each chat once.
		ask := map[string]int{}
		for j, n := range unread {
			if _, done := d.mentions[j]; !done {
				ask[j] = n
			}
		}
		got, _ := d.s.UnreadMentionCounts(ask, d.opt.SelfPats, 100)
		for j := range ask {
			d.mentions[j] = got[j]
		}
		for j := range unread {
			if n := d.mentions[j]; n > 0 {
				c := d.chats[j]
				fromID, fromName := d.from(id, tree, chatCircles[j], true)
				p.NeedsYou = append(p.NeedsYou, NeedItem{Kind: "mention", Score: 1, Title: "You were mentioned",
					ChatJID: j, ChatName: d.chatName(j), TS: c.LastMessageAt, Count: n, CircleID: fromID, CircleName: fromName})
			}
		}
	}

	sort.SliceStable(p.NeedsYou, func(i, j int) bool {
		if p.NeedsYou[i].Score != p.NeedsYou[j].Score {
			return p.NeedsYou[i].Score > p.NeedsYou[j].Score
		}
		return p.NeedsYou[i].TS > p.NeedsYou[j].TS
	})
	p.Counts.NeedsYou = len(p.NeedsYou)
	if len(p.NeedsYou) > homeNeedsCap {
		p.NeedsYou = p.NeedsYou[:homeNeedsCap]
	}

	if !lists {
		return p
	}

	// People: fully in a circle of the subtree, or shared with it.
	for _, pp := range m.People() {
		hidden := false
		for _, f := range pp.Forms {
			if d.hide(f) {
				hidden = true
			}
		}
		if hidden {
			continue
		}
		home := int64(0)
		for _, h := range pp.Home {
			if tree[h] {
				home = h
				break
			}
		}
		if home != 0 {
			p.People.FullyIn = append(p.People.FullyIn, HomePerson{JID: pp.Key, Name: d.s.PersonName(pp.Key),
				CircleID: home, Manual: len(pp.Manual) > 0, OtherCircles: []string{}})
			continue
		}
		touches := false
		for _, c := range pp.Computed {
			if tree[c] {
				touches = true
			}
		}
		if !touches {
			continue
		}
		others := []string{}
		seen := map[int64]bool{}
		for _, c := range append(append([]int64{}, pp.Computed...), pp.Home...) {
			if !tree[c] && !seen[c] {
				seen[c] = true
				others = append(others, m.Circles[c].Name)
			}
		}
		if len(others) == 0 {
			// Every circle of theirs is inside this tree (for example two
			// sibling sub-circles): seen from here they are fully in it.
			p.People.FullyIn = append(p.People.FullyIn, HomePerson{JID: pp.Key, Name: d.s.PersonName(pp.Key),
				CircleID: id, OtherCircles: []string{}})
			continue
		}
		sort.Strings(others)
		p.People.Shared = append(p.People.Shared, HomePerson{JID: pp.Key, Name: d.s.PersonName(pp.Key), OtherCircles: others})
	}
	byName := func(ps []HomePerson) {
		sort.Slice(ps, func(i, j int) bool { return strings.ToLower(ps[i].Name) < strings.ToLower(ps[j].Name) })
	}
	byName(p.People.FullyIn)
	byName(p.People.Shared)
	return p
}

func endOfDay(now int64) int64 {
	t := time.Unix(now, 0)
	y, mo, da := t.Date()
	return time.Date(y, mo, da, 23, 59, 59, 0, t.Location()).Unix()
}
