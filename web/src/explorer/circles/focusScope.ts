import { useSyncExternalStore } from 'react'
import type { ChatCirclesInfo, Circle, Meeting, SearchHit, Task } from '../../api'
import { descendantIds } from '../circleTree'
import { taskCircleIdsAll } from '../taskUtil'

// Focus: an app-wide filter on one circle (the switch on the circle page).
// While Focus is on for circle X, the chat list, Tasks, Meetings and Mentions
// show only X (and its sub-circles).
//
// Notifications are NOT filtered. That is a safe default we chose: Focus
// never silences a message. The Focus bar tooltip says so too.
//
// Where the state lives: the URL query, `?focus=<id>`. It is not in hidden
// storage, so a reload keeps Focus only when the URL says so. navigate()
// (router/hash.ts) keeps the query when it changes the hash, so Focus stays
// on across routes. Back and Forward land on old URLs that may not have the
// query, so we put it back (replaceState): Back never turns Focus off. Esc
// and Exit turn it off.

const KEY = 'focus'

function fromURL(): number | null {
  const v = new URLSearchParams(window.location.search).get(KEY)
  const n = Number(v)
  return v && Number.isInteger(n) && n > 0 ? n : null
}

let current: number | null = typeof window === 'undefined' ? null : fromURL()
const listeners = new Set<() => void>()

// writeURL puts the current value in the query, without a new history entry.
function writeURL() {
  if (fromURL() === current) return
  const q = new URLSearchParams(window.location.search)
  if (current == null) q.delete(KEY)
  else q.set(KEY, String(current))
  const s = q.toString()
  const url = window.location.pathname + (s ? '?' + s : '') + window.location.hash
  window.history.replaceState(window.history.state, '', url)
}

if (typeof window !== 'undefined') {
  // Back / Forward: keep Focus as it is now, fix the URL.
  window.addEventListener('popstate', writeURL)
  window.addEventListener('hashchange', writeURL)
}

// setFocus turns Focus on for one circle, or off (null), everywhere.
export function setFocus(id: number | null) {
  if (current === id) return
  current = id
  writeURL()
  listeners.forEach((l) => l())
}

function subscribe(cb: () => void) {
  listeners.add(cb)
  return () => {
    listeners.delete(cb)
  }
}

const get = () => current

// useFocusId returns the circle in Focus (null when Focus is off).
export function useFocusId(): number | null {
  return useSyncExternalStore(subscribe, get)
}

// focusScope is the circle and all its sub-circles.
export function focusScope(circles: Circle[], id: number | null): Set<number> | null {
  if (id == null) return null
  return new Set([id, ...descendantIds(circles, id)])
}

// chatInScope: a chat belongs to the scope when one of its circles is in it.
// A shared DM (the person is in several circles) belongs to none, the same
// rule as the circle home and the chat list's circle filter. Hidden chats are
// not in the chat map, so they are never in scope.
export function chatInScope(info: ChatCirclesInfo | undefined, scope: Set<number>): boolean {
  return !!info && !info.shared && info.circle_ids.some((id) => scope.has(id))
}

// taskInFocus: circle_ids_all already rolls a sub-circle's task up to its
// parents, so "in X" is just "X is in circle_ids_all".
export function taskInFocus(t: Task, id: number): boolean {
  return taskCircleIdsAll(t).includes(id)
}

// meetingInScope: one of the meeting's circles is X or under X.
export function meetingInScope(m: Meeting, scope: Set<number>): boolean {
  return (m.circles || []).some((c) => scope.has(c.id))
}

// hitInScope says if a search result belongs to the Focus circle. Search
// still finds everything; the bar marks the results outside the circle.
export function hitInScope(
  h: SearchHit,
  scope: Set<number>,
  focusId: number,
  chatMap: Record<string, ChatCirclesInfo>,
  tasks: Task[],
): boolean {
  switch (h.kind) {
    case 'contact':
    case 'group':
      return chatInScope(chatMap[h.id], scope)
    case 'message':
      return !!h.chat_jid && chatInScope(chatMap[h.chat_jid], scope)
    case 'circle':
      return scope.has(Number(h.id))
    case 'task': {
      const t = tasks.find((x) => String(x.id) === h.id)
      return !!t && taskInFocus(t, focusId)
    }
    default:
      return true
  }
}
