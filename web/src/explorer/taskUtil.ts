import type { Chat, Contact, Me, Task, TaskCounts, TaskMessageLink } from '../api'

// Small shared helpers for the Tasks page, the task detail and the chat
// tasks panel. Plain functions, no React.

export type TaskViewName = 'on_me' | 'asked_by_me' | 'team_client' | 'overdue' | 'maybe_done' | 'unsorted' | 'done' | 'rejected' | 'archived'
export type TasksSelection = { kind: 'view'; view: TaskViewName } | { kind: 'circle'; id: number }
export type GroupBy = 'date' | 'person' | 'chat' | 'circle'
export type SortDir = 'newest' | 'oldest'

export const VIEW_TEXT: Record<TaskViewName, { title: string; hint: string; empty: string; emptyHint: string }> = {
  on_me: {
    title: 'On me',
    hint: 'Things people asked you to do.',
    empty: 'Nothing on you.',
    emptyHint: 'New asks from your chats show up here on their own.',
  },
  asked_by_me: {
    title: 'Asked by me',
    hint: 'Things you asked others to do.',
    empty: 'You are not waiting on anyone.',
    emptyHint: 'When you ask someone for something in a chat, it shows here.',
  },
  team_client: {
    title: 'Team (clients)',
    hint: 'Client work your team owns.',
    empty: 'No open client work.',
    emptyHint: 'Client asks your team owns show up here.',
  },
  overdue: {
    title: 'Overdue',
    hint: 'Open tasks past their due date.',
    empty: 'Nothing is late.',
    emptyHint: 'Tasks with a past due date show up here.',
  },
  maybe_done: {
    title: 'Maybe done',
    hint: 'The chat may say these are finished. Say yes or no.',
    empty: 'Nothing to check.',
    emptyHint: 'When a chat may show a task is finished, it waits here for you.',
  },
  unsorted: {
    title: 'Unsorted',
    hint: 'Open tasks that are not in any circle yet. Open one to put it in a circle.',
    empty: 'Every open task is in a circle.',
    emptyHint: 'A task the AI could not place in a circle waits here.',
  },
  done: { title: 'Done', hint: 'Finished tasks.', empty: 'Nothing done yet.', emptyHint: 'Tasks you finish move here.' },
  archived: {
    title: 'Archived',
    hint: 'Open tasks with no action for 90 days. Bring one back to give it 90 new days.',
    empty: 'Nothing archived.',
    emptyHint: 'An open task moves here when nothing happens on it for 90 days.',
  },
  rejected: {
    title: 'Not a task',
    hint: 'Things you removed. They teach the scanner.',
    empty: 'Nothing here.',
    emptyHint: 'When you press Not a task, it moves here. You can bring it back.',
  },
}

// The default grouping of each list.
export function defaultGroup(sel: TasksSelection): GroupBy {
  if (sel.kind === 'view' && sel.view === 'asked_by_me') return 'person'
  if (sel.kind === 'view' && sel.view === 'team_client') return 'chat'
  return 'date'
}

// selKey names a selection for localStorage.
export function selKey(sel: TasksSelection): string {
  return sel.kind === 'circle' ? 'circle' : sel.view
}

export const isOpen = (t: Task) => t.status === 'open' || t.status === 'in_progress'
export const now = () => Math.floor(Date.now() / 1000)
export const isOverdue = (t: Task) => isOpen(t) && t.due_at > 0 && t.due_at < now()
export const isMaybeDone = (t: Task) => isOpen(t) && !!t.maybe_done
// isUnsorted: an open task that is in no circle (its own or rolled up).
export const isUnsorted = (t: Task) =>
  isOpen(t) && t.review_status !== 'rejected' && (t.circle_ids_all || t.circle_ids || []).length === 0
export const requestedAt = (t: Task) => t.requested_at || t.created_at || 0
// "New": made in the last 24 hours, asked in the last 2 days, and not acted
// on yet. The ask date matters too: a rescan re-makes old tasks, and those
// are not new to you.
export const isNew = (t: Task) =>
  isOpen(t) &&
  t.review_status === 'pending_review' &&
  t.created_at >= now() - 86400 &&
  requestedAt(t) >= now() - 2 * 86400

// taskCircleIdsAll is the task's circles plus every circle above them (a
// sub-circle's task also belongs to its parents). The server sends it as
// circle_ids_all; an old server only sends circle_ids.
export const taskCircleIdsAll = (t: Task): number[] => t.circle_ids_all || t.circle_ids || []

// matchesView says if a task belongs in a sidebar list.
// For a circle, a parent shows its sub-circles' tasks (decision 2): the
// server's circle_ids_all rolls the circles up, so the Tasks page and the
// circle home show the same number. `scope` (the circle and its sub-circles)
// is only a fallback for a task without circle_ids_all.
export function matchesView(t: Task, sel: TasksSelection, scope?: Set<number>): boolean {
  if (sel.kind === 'view' && sel.view === 'rejected') return t.review_status === 'rejected'
  if (sel.kind === 'view' && sel.view === 'archived') return t.status === 'archived'
  if (t.review_status === 'rejected') return false
  if (sel.kind === 'circle') {
    if (!isOpen(t)) return false
    if (t.circle_ids_all) return t.circle_ids_all.includes(sel.id)
    const ids = t.circle_ids || []
    return scope ? ids.some((id) => scope.has(id)) : ids.includes(sel.id)
  }
  switch (sel.view) {
    case 'done':
      return t.status === 'done'
    case 'overdue':
      return isOverdue(t)
    case 'maybe_done':
      return isMaybeDone(t)
    case 'unsorted':
      return isUnsorted(t)
    default:
      return isOpen(t) && t.kind === sel.view
  }
}

// countTasks counts a task list the same way the server does for
// /api/v2/tasks/counts (CountTasks in internal/db/task_kind.go). Focus uses
// it: the page shows one circle's tasks, so its numbers must count only them.
// An open task with no kind counts as on_me, like on the server.
export function countTasks(tasks: Task[]): TaskCounts {
  const c: TaskCounts = { on_me: 0, asked_by_me: 0, team_client: 0, done: 0, not_a_task: 0, archived: 0, overdue: 0, due_soon: 0, maybe_done: 0 }
  const n = now()
  const soon = n + 3 * 24 * 3600
  for (const t of tasks) {
    if (t.review_status === 'rejected') {
      c.not_a_task++
      continue
    }
    if (t.status === 'done') {
      c.done++
      continue
    }
    if (t.status === 'cancelled') continue
    if (t.status === 'archived') {
      c.archived++
      continue
    }
    if (t.kind === 'asked_by_me') c.asked_by_me++
    else if (t.kind === 'team_client') c.team_client++
    else c.on_me++
    if (t.due_at > 0 && t.due_at < n) c.overdue++
    else if (t.due_at >= n && t.due_at <= soon) c.due_soon++
    if (t.maybe_done) c.maybe_done++
  }
  return c
}

// The person on a row: who asked (on me) or who does it (asked by me, team).
export function personOf(t: Task, me?: Me | null): { word: 'From' | 'To'; name: string; jid: string } {
  if (t.kind === 'on_me') {
    const name = isMine(t.creator_jid, me || null) ? 'me' : t.requester_name || 'someone'
    return { word: 'From', name, jid: t.creator_jid }
  }
  const name = isMine(t.assignee_jid, me || null) ? 'me' : t.owner_name || 'nobody yet'
  return { word: 'To', name, jid: t.assignee_jid }
}

export const KIND_LABEL: Record<string, string> = {
  on_me: 'On me',
  asked_by_me: 'Asked by me',
  team_client: 'Team',
}
// Literal class strings so Tailwind keeps them. Dark text is lighter.
export const KIND_BADGE: Record<string, string> = {
  on_me: 'bg-[rgba(0,168,132,.14)] text-[#00715a] [[data-theme=dark]_&]:text-[#5eead4]',
  asked_by_me: 'bg-[rgba(99,102,241,.15)] text-[#4338ca] [[data-theme=dark]_&]:text-[#a5b4fc]',
  team_client: 'bg-[rgba(245,158,11,.16)] text-[#92400e] [[data-theme=dark]_&]:text-[#fcd34d]',
}
export const MAYBE_BADGE = 'bg-[rgba(14,165,233,.14)] text-[#0369a1] [[data-theme=dark]_&]:text-[#7dd3fc]'
export const RED_TEXT = 'text-[#b91c1c] [[data-theme=dark]_&]:text-[#fca5a5]'
export const RED_BADGE = 'bg-[rgba(239,68,68,.13)] text-[#b91c1c] [[data-theme=dark]_&]:text-[#fca5a5]'

export const STATUS_WORD: Record<string, string> = {
  open: 'Open',
  in_progress: 'Doing',
  done: 'Done',
  cancelled: 'Cancelled',
  archived: 'Archived',
}

export function shortDate(ts: number): string {
  if (!ts) return ''
  const d = new Date(ts * 1000)
  const sameYear = d.getFullYear() === new Date().getFullYear()
  return d.toLocaleDateString('en-GB', { day: 'numeric', month: 'short', year: sameYear ? undefined : 'numeric' })
}

// dueText gives "Due 1 Dec" or "Due 24 Nov · 4 days late".
export function dueText(t: Task): { text: string; late: boolean } | null {
  if (!t.due_at) return null
  if (!isOverdue(t)) return { text: 'Due ' + shortDate(t.due_at), late: false }
  const days = Math.max(1, Math.floor((now() - t.due_at) / 86400))
  return { text: `Due ${shortDate(t.due_at)} · ${days} day${days === 1 ? '' : 's'} late`, late: true }
}

// Items: a done item is stored as "- [x] text" in the description.
export interface Item {
  text: string
  done: boolean
}
export function parseItems(t: Task): Item[] {
  return (t.items || []).map((s) => {
    const m = s.match(/^\[(x|X)\]\s*/)
    return m ? { text: s.slice(m[0].length), done: true } : { text: s, done: false }
  })
}
// setItemDone rewrites the n-th "- " line of a description.
export function setItemDone(desc: string, n: number, done: boolean): string {
  let i = -1
  return desc
    .split('\n')
    .map((l) => {
      const tr = l.trim()
      if (!tr.startsWith('- ')) return l
      i++
      if (i !== n) return l
      const body = tr.slice(2).replace(/^\[(x|X)\]\s*/, '')
      return '- ' + (done ? '[x] ' : '') + body
    })
    .join('\n')
}

// toggleItemInDesc marks one item line done or not done. It finds the line by
// its text (the scanner may have added lines since the page loaded), and
// falls back to the n-th item line.
export function toggleItemInDesc(desc: string, item: Item, n: number, done: boolean): string {
  const lines = desc.split('\n')
  const idx = lines.findIndex((l) => {
    const tr = l.trim()
    return tr.startsWith('- ') && tr.slice(2).replace(/^\[(x|X)\]\s*/, '').trim() === item.text.trim()
  })
  if (idx < 0) return setItemDone(desc, n, done)
  lines[idx] = '- ' + (done ? '[x] ' : '') + item.text.trim()
  return lines.join('\n')
}

// itemMessages maps each item to its evidence message. The extractor links
// one evidence message per item, in item order, so when the counts match the
// n-th evidence message is the n-th item's source.
export function itemMessages(items: Item[], msgs: TaskMessageLink[]): (TaskMessageLink | null)[] {
  const ev = msgs
    .filter((m) => m.role === 'evidence')
    .sort((a, b) => (a.added_at - b.added_at) || ((a.timestamp || 0) - (b.timestamp || 0)))
  if (ev.length !== items.length) return items.map(() => null)
  return ev
}

// isMine says if a JID is the account owner (phone or LID form).
export function isMine(jid: string, me: Me | null): boolean {
  if (!jid || !me) return false
  const u = (j: string) => j.split('@')[0].split(':')[0]
  return u(jid) === u(me.own_jid) || (!!me.own_lid && u(jid) === u(me.own_lid))
}

// dmFor finds the DM chat for a person JID, in whichever form the chat list
// knows it (phone or LID).
// '' means there is no chat with this person yet.
export function dmFor(jid: string, contacts: Contact[], chats: Chat[]): string {
  if (!jid) return ''
  const has = (j: string) => chats.some((c) => c.jid === j)
  if (has(jid)) return jid
  const user = jid.split('@')[0].split(':')[0]
  const c = contacts.find(
    (c) => c.jid === jid || c.lid === user || (c.lid && c.lid + '@lid' === jid) || c.phone === user,
  )
  const forms = [
    c?.phone ? c.phone + '@s.whatsapp.net' : '',
    c?.lid ? (c.lid.includes('@') ? c.lid : c.lid + '@lid') : '',
    jid.endsWith('@s.whatsapp.net') ? jid : '',
  ].filter(Boolean)
  return forms.find(has) || ''
}

// remindText builds the reminder draft. Arabic when most titles are Arabic.
export function remindText(name: string, tasks: Task[]): string {
  const ar = /[؀-ۿ]/
  const arabic = tasks.filter((t) => ar.test(t.title)).length * 2 > tasks.length
  const first = name.split(' ')[0]
  const lines = tasks.map((t, i) => `${i + 1}. ${t.title}`).join('\n')
  return arabic
    ? `السلام عليكم ${first}،\nتذكير بسيط بهذه الأمور:\n${lines}\nشكراً لك`
    : `Hi ${first}, a quick check on these:\n${lines}\nThanks!`
}

// dateBucket names the request-date group of a time.
export function dateBucket(ts: number): { key: string; label: string } {
  if (!ts) return { key: 'none', label: 'No date' }
  const d = new Date(ts * 1000)
  const today = new Date()
  today.setHours(0, 0, 0, 0)
  const day = new Date(d)
  day.setHours(0, 0, 0, 0)
  const diff = Math.round((today.getTime() - day.getTime()) / 86400000)
  if (diff <= 0) return { key: 'a', label: 'Today' }
  if (diff === 1) return { key: 'b', label: 'Yesterday' }
  if (diff < 7) return { key: 'c', label: 'This week' }
  if (diff < 14) return { key: 'd', label: 'Last week' }
  const label = d.toLocaleDateString('en-GB', {
    month: 'long',
    year: d.getFullYear() === today.getFullYear() ? undefined : 'numeric',
  })
  return { key: 'm' + d.getFullYear() + '-' + d.getMonth(), label: 'Earlier in ' + label }
}

export interface TaskGroup {
  key: string
  label: string
  color?: string
  person?: { name: string; jid: string }
  tasks: Task[]
}

// groupTasks sorts by request date and splits into groups. Groups keep the
// order of their first task, so the newest group comes first.
export function groupTasks(
  tasks: Task[],
  by: GroupBy,
  dir: SortDir,
  circleName: (id: number) => { name: string; color?: string } | null,
  me?: Me | null,
): TaskGroup[] {
  const sign = dir === 'newest' ? -1 : 1
  const sorted = [...tasks].sort((a, b) => sign * (requestedAt(a) - requestedAt(b)) || b.id - a.id)
  const out = new Map<string, TaskGroup>()
  for (const t of sorted) {
    let key: string, label: string, color: string | undefined, person: TaskGroup['person']
    if (by === 'person') {
      const p = personOf(t, me)
      key = 'p:' + (p.jid || p.name)
      label = p.name === 'me' ? 'Me' : p.name
      person = { name: p.name, jid: p.jid }
    } else if (by === 'chat') {
      key = 'c:' + t.origin_chat_jid
      label = t.chat_name || 'No chat'
    } else if (by === 'circle') {
      const cid = t.circle_ids?.[0]
      const c = cid != null ? circleName(cid) : null
      key = 'o:' + (c ? cid : 'none')
      label = c ? c.name : 'No circle'
      color = c?.color
    } else {
      const b = dateBucket(requestedAt(t))
      key = 'd:' + b.key
      label = b.label
    }
    let g = out.get(key)
    if (!g) {
      g = { key, label, color, person, tasks: [] }
      out.set(key, g)
    }
    g.tasks.push(t)
  }
  return [...out.values()]
}

// initials and avatarColor draw the small letter avatars.
const COLORS = ['#00a884', '#6366f1', '#d97706', '#0ea5e9', '#db2777', '#7c3aed', '#059669']
export function avatarColor(name: string): string {
  let h = 0
  for (const c of name) h = (h * 31 + c.charCodeAt(0)) >>> 0
  return COLORS[h % COLORS.length]
}
export function initials(name: string): string {
  return name
    .replace(/[()+]/g, '')
    .split(/\s+/)
    .filter(Boolean)
    .slice(0, 2)
    .map((w) => w[0])
    .join('')
    .toUpperCase()
}
