import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import {
  api,
  type BriefingPayload,
  type Chat,
  type Circle,
  type CircleHome as HomeData,
  type Contact,
  type Group,
  type HomeChat,
  type HomeMeeting,
  type Me,
  type MemberType,
  type Message,
  type NeedItem,
  type Tag,
  type Task,
} from '../../api'
import type { MentionEntry } from '../format'
import { usePoll } from '../../hooks/usePoll'
import { useTaskActions } from '../../hooks/useTaskActions'
import { navigate, type CircleTab } from '../../router/hash'
import { getChatUnlockToken, hasAnyChatUnlock, isUnlocked } from '../../hidden'
import { MessageThread } from '../MessageThread'
import { TaskView } from '../TaskView'
import { TaskRow, Toast } from '../TaskRow'
import { RemindDraft } from '../RemindDraft'
import { ChatAvatar } from '../ChatAvatar'
import { clockTime } from '../format'
import { KIND_BADGE, MAYBE_BADGE, RED_BADGE, dmFor, isMine, isOpen, isOverdue, personOf, requestedAt, shortDate } from '../taskUtil'
import { ArchiveBanner } from './ArchiveBanner'
import { readKept, writeKept, restoreCircle } from './archive'
import { CirclePeople } from './CirclePeople'
import { CircleSettingsTab, splitNotes } from './CircleSettingsTab'
import { AddMembers } from './AddMembers'
import { useFeature } from '../../features'

const EMPTY: Task[] = []

// A home row rolled up from a sub-circle says which one ("in MoFA"). The
// fields are empty when the row is in the open circle itself.
type FromCircle = { circle_id?: number; circle_name?: string }

// FromChip is the small "in <sub-circle>" tag on a rolled-up row.
function FromChip({ name }: { name?: string }) {
  if (!name) return null
  return (
    <span className="inline-flex max-w-[12rem] shrink-0 items-center rounded-full border border-neutral-800 px-[7px] text-[11.5px] text-neutral-400">
      <span className="truncate">
        in <bdi>{name}</bdi>
      </span>
    </span>
  )
}
const user = (j: string) => j.split('@')[0].split(':')[0]

type Panel =
  | { kind: 'chat'; jid: string; draft?: string; jump?: { id: string; ts?: number } }
  | { kind: 'task'; id: number }
  | { kind: 'meeting'; m: HomeMeeting }
  | { kind: 'briefing' }

type TaskTab = 'on_me' | 'asked_by_me' | 'team_client'

// sameUser: two JIDs are the same person (the device part is left out).
function sameUser(a: string, b: string): boolean {
  const u = (j: string) => j.split('@')[0].split(':')[0]
  return !!a && !!b && u(a) === u(b)
}

// ago: "5 min ago", "3 h ago", "yesterday", "4 days ago".
function ago(ts: number): string {
  if (!ts) return ''
  const s = Math.max(0, Date.now() / 1000 - ts)
  if (s < 3600) return `${Math.max(1, Math.round(s / 60))} min ago`
  if (s < 86400) return `${Math.round(s / 3600)} h ago`
  const d = Math.floor(s / 86400)
  return d === 1 ? 'yesterday' : `${d} days ago`
}

// meetingWhen: "Mon 3 Dec · 14:00", time first in meeting rows.
function meetingWhen(ts: number): string {
  if (!ts) return 'No time yet'
  const d = new Date(ts * 1000)
  return d.toLocaleDateString('en-GB', { weekday: 'short', day: 'numeric', month: 'short' }) + ' · ' + clockTime(ts)
}

// subsKey: the "include sub-circles" choice, remembered per circle.
const subsKey = (id: number) => 'wa.circle-subs.' + id
function readSubs(id: number): boolean {
  try {
    return localStorage.getItem(subsKey(id)) !== '0'
  } catch {
    return true
  }
}
function writeSubs(id: number, on: boolean) {
  try {
    localStorage.setItem(subsKey(id), on ? '1' : '0')
  } catch {}
}

// The side panel is a full-screen layer below this width (Tailwind lg).
const WIDE = '(min-width: 1024px)'
function useWide(): boolean {
  const [wide, setWide] = useState(() => typeof window === 'undefined' || !window.matchMedia || window.matchMedia(WIDE).matches)
  useEffect(() => {
    if (!window.matchMedia) return
    const m = window.matchMedia(WIDE)
    const on = () => setWide(m.matches)
    m.addEventListener('change', on)
    return () => m.removeEventListener('change', on)
  }, [])
  return wide
}

// CircleHome is one circle's page inside the normal app layout. It has a
// header (breadcrumb, name, purpose, briefing age, Focus switch, ⋯ menu),
// three tabs (Home, People, Settings, kept in the URL) and a side panel for a
// chat, a task, a meeting or the briefing. The page never unmounts while the
// panel is open, so closing the panel keeps your scroll place.
export function CircleHome({
  circleId,
  tab,
  circles,
  chats,
  contacts,
  groups,
  nameMap,
  mentionIndex,
  selfDigits,
  liveMsg,
  allTags,
  contactTags,
  allTasks,
  me,
  taskVersion,
  focusOn,
  onFocus,
  onVisibleChat,
  onCirclesChanged,
  onTagsChanged,
  onTasksChanged,
  onOpenCircleTasks,
  onOpenTasksPage,
  onOpenMeeting,
  onOpenChatTasks,
  onSent,
  onBack,
  onDeleted,
}: {
  circleId: number
  tab: CircleTab
  circles: Circle[]
  chats: Chat[]
  contacts: Contact[]
  groups: Group[]
  nameMap: Map<string, string>
  mentionIndex: Map<string, MentionEntry>
  selfDigits?: Set<string>
  liveMsg: Message | null
  allTags: Tag[]
  contactTags: Record<string, Tag[]>
  allTasks: Task[]
  me: Me | null
  taskVersion: number
  focusOn: boolean
  onFocus: (on: boolean) => void
  /** Tells the app which chat is on screen (the mac app and notifications use it). */
  onVisibleChat: (jid: string | null) => void
  onCirclesChanged: () => void
  onTagsChanged: () => void
  onTasksChanged: () => void
  onOpenCircleTasks: (id: number) => void
  onOpenTasksPage: () => void
  onOpenMeeting: (id: number) => void
  onOpenChatTasks: (jid: string) => void
  onSent?: (m: Message) => void
  onBack: () => void
  onDeleted: () => void
}) {
  const meetingsOn = useFeature('meetings')
  const [subs, setSubs] = useState(() => readSubs(circleId))
  const [home, setHome] = useState<HomeData | null>(null)
  const [failed, setFailed] = useState(false)
  const [panel, setPanel] = useState<Panel | null>(null)
  const [menuOpen, setMenuOpen] = useState(false)
  const [exportOpen, setExportOpen] = useState(false)
  const [mergeFocus, setMergeFocus] = useState(false)
  const [taskTab, setTaskTab] = useState<TaskTab>('on_me')
  const [showAll, setShowAll] = useState({ needs: false, tasks: false, noTime: false, quiet: false })
  const [staleHidden, setStaleHidden] = useState(() => readKept(circleId))
  const [adding, setAdding] = useState<MemberType | null>(null)
  const [remind, setRemind] = useState<{ name: string; jid: string } | null>(null)
  const [briefNote, setBriefNote] = useState('')
  const [settleErr, setSettleErr] = useState('')
  const [version, setVersion] = useState(0)

  // A new circle: read its own sub-circle choice, close the panel and menus.
  const lastId = useRef(circleId)
  useEffect(() => {
    if (lastId.current === circleId) return
    lastId.current = circleId
    setSubs(readSubs(circleId))
    setHome(null)
    setPanel(null)
    setMenuOpen(false)
    setAdding(null)
    setStaleHidden(readKept(circleId))
    setShowAll({ needs: false, tasks: false, noTime: false, quiet: false })
    setBriefNote('')
  }, [circleId])

  // Opening a circle home is a visit: it goes first in the tree's "Recent"
  // group (saved on the server, so the mac app and the web agree).
  useEffect(() => {
    api
      .pushRecentCircle(circleId)
      .then((ids) => window.dispatchEvent(new CustomEvent('wa.circles-recent', { detail: ids })))
      .catch(() => {})
  }, [circleId])

  const load = useCallback(() => {
    return api
      .circleHome(circleId, subs)
      .then((h) => {
        if (h.circle.id !== lastId.current) return
        setHome(h)
        setFailed(false)
      })
      .catch(() => setFailed(true))
  }, [circleId, subs])
  usePoll(load, 60_000, [load, taskVersion, version])

  const reload = useCallback(() => {
    setVersion((v) => v + 1)
    onTasksChanged()
  }, [onTasksChanged])

  // Lock or unlock of hidden chats (the sidebar badge, the lock dialog).
  // The home data, the tasks and the open panel may show hidden chats, so
  // after a relock they go away at once, then the page loads again.
  useEffect(() => {
    function onUnlock() {
      if (!isUnlocked()) {
        setHome(null)
        setPanel(null)
        setRemind(null)
      }
      setVersion((v) => v + 1)
    }
    // A chat opened with its own unlock was locked again: close its panel.
    function onChatUnlock(e: Event) {
      const jid = (e as CustomEvent<{ chatJID?: string }>).detail?.chatJID
      if (!jid || getChatUnlockToken(jid)) return
      setPanel((p) => (p?.kind === 'chat' && p.jid === jid ? null : p))
    }
    window.addEventListener('wa.unlock-changed', onUnlock)
    window.addEventListener('wa.chat-unlock-changed', onChatUnlock)
    return () => {
      window.removeEventListener('wa.unlock-changed', onUnlock)
      window.removeEventListener('wa.chat-unlock-changed', onChatUnlock)
    }
  }, [])

  // Tell the app which chat is on screen (only a chat panel shows one).
  const panelChat = panel?.kind === 'chat' ? panel.jid : null
  useEffect(() => {
    onVisibleChat(panelChat)
  }, [panelChat, onVisibleChat])
  useEffect(() => () => onVisibleChat(null), [onVisibleChat])

  // Escape steps back one level per press:
  //   0. hidden chats are unlocked: the app relocks (we do nothing here)
  //   1. a menu, picker or dialog is open: close it
  //   2. the side panel is open: close it
  //   3. otherwise the app turns Focus off (Explorer).
  // This listens on document, which runs before the window listeners in
  // Explorer, and marks the press as used with preventDefault.
  const panelRef = useRef(panel)
  panelRef.current = panel
  const menuRef = useRef(menuOpen)
  menuRef.current = menuOpen
  useEffect(() => {
    function onKey(e: KeyboardEvent) {
      if (e.key !== 'Escape' || e.defaultPrevented) return
      if (isUnlocked() || hasAnyChatUnlock()) return
      const t = e.target as HTMLElement | null
      // A field with text in it keeps Escape (cancel an edit, a search...).
      // An empty field (like the chat composer, which takes focus) does not.
      if (t && (t.tagName === 'INPUT' || t.tagName === 'TEXTAREA' || t.tagName === 'SELECT' || t.isContentEditable)) {
        const v = (t as HTMLInputElement).value
        if (t.tagName === 'SELECT' || t.isContentEditable || (v && v.length > 0)) return
      }
      if (menuRef.current) {
        e.preventDefault()
        setMenuOpen(false)
        return
      }
      // Other menus and dialogs use a full-screen "fixed inset-0" layer.
      const layers = document.querySelectorAll<HTMLElement>('.fixed.inset-0')
      if (layers.length > 0) {
        e.preventDefault()
        const top = layers[layers.length - 1]
        setTimeout(() => {
          if (top.isConnected) top.click()
        }, 0)
        return
      }
      // A reply or an edit is open in the panel chat: that Escape cancels
      // it (MessageThread), the panel stays open.
      if (document.querySelector('[data-escape-busy]')) return
      if (panelRef.current) {
        e.preventDefault()
        setPanel(null)
      }
    }
    document.addEventListener('keydown', onKey)
    return () => document.removeEventListener('keydown', onKey)
  }, [])

  // Focus: opening the panel moves focus into it (a chat focuses its own
  // composer), closing it gives focus back to the row that opened it.
  const wide = useWide()
  const asideRef = useRef<HTMLElement>(null)
  const pageRef = useRef<HTMLDivElement>(null)
  const openerRef = useRef<HTMLElement | null>(null)
  const panelOpen = panel != null
  const panelKey = panel ? panel.kind + ':' + (panel.kind === 'chat' ? panel.jid : panel.kind === 'task' ? panel.id : panel.kind === 'meeting' ? panel.m.id : '') : ''
  useEffect(() => {
    if (!panelOpen) {
      const el = openerRef.current
      openerRef.current = null
      if (el && el.isConnected) el.focus()
      return
    }
  }, [panelOpen])
  useEffect(() => {
    if (!panelKey) return
    const t = window.setTimeout(() => {
      const a = asideRef.current
      if (a && !a.contains(document.activeElement)) a.focus()
    }, 0)
    return () => window.clearTimeout(t)
  }, [panelKey])
  // Below lg the panel covers the page: the page under it is inert, so Tab
  // stays in the panel.
  useEffect(() => {
    const el = pageRef.current
    if (!el) return
    el.toggleAttribute('inert', panelOpen && !wide)
    return () => el.removeAttribute('inert')
  }, [panelOpen, wide])
  const showPanel = useCallback((p: Panel | null) => {
    if (!panelRef.current && p) {
      const a = document.activeElement
      openerRef.current = a instanceof HTMLElement && a !== document.body ? a : null
    }
    setPanel(p)
  }, [])

  const circle = circles.find((c) => c.id === circleId) || home?.circle
  const hasKids = (circle?.child_circles?.length ?? 0) > 0 || (home?.children.length ?? 0) > 0
  const purpose = splitNotes(circle?.notes).purpose
  // A Restore (the bar here or the Settings tab) marks the circle as kept,
  // so read it again when the archived state changes.
  const archivedAt = circle?.archived_at ?? 0
  useEffect(() => {
    setStaleHidden(readKept(circleId))
  }, [archivedAt, circleId])

  const acts = useTaskActions(home?.tasks || EMPTY, reload)
  const taskById = useMemo(() => new Map((home?.tasks || []).map((t) => [t.id, t])), [home])
  // remindTarget is the person to remind for a task I asked for: the
  // assignee, or (no assignee yet) the other side of the DM it came from.
  // null for my own tasks.
  const remindTarget = (t: Task): { name: string; jid: string } | null => {
    if (t.kind !== 'asked_by_me' && t.kind !== 'team_client') return null
    if (t.assignee_jid)
      return isMine(t.assignee_jid, me) ? null : { name: t.owner_name || nameMap.get(t.assignee_jid) || 'them', jid: t.assignee_jid }
    const c = t.origin_chat_jid
    if (c && !c.endsWith('@g.us') && !isMine(c, me)) return { name: nameMap.get(c) || 'them', jid: c }
    return null
  }
  // fromCircles: for a task rolled up from a sub-circle, that one circle,
  // so the row shows an "in MoFA" chip (a link to it). Else none.
  const fromCircles = (t: Task): Circle[] | undefined => {
    const f = t as Task & FromCircle
    if (!f.circle_id || !f.circle_name || f.circle_id === circleId) return undefined
    const c = circles.find((x) => x.id === f.circle_id)
    return [{ ...(c || ({ id: f.circle_id, color: '' } as Circle)), name: 'in ' + (c?.name || f.circle_name) }]
  }
  const kindOf = (t: Task): TaskTab => (t.kind === '' ? 'on_me' : t.kind)
  const openTasks = acts.view
    .filter((t) => (isOpen(t) && t.review_status !== 'rejected') || acts.linger.has(t.id))
    .filter((t) => kindOf(t) === taskTab)
    .sort((a, b) => Number(isOverdue(b)) - Number(isOverdue(a)) || requestedAt(b) - requestedAt(a))

  // Tasks from shared 1-to-1 chats that the AI did not put in any circle.
  const unsorted = useMemo(() => {
    if (!home) return { n: 0, names: [] as string[] }
    const shared = new Map(home.people.shared.map((p) => [user(p.jid), p.name]))
    const names = new Set<string>()
    let n = 0
    for (const t of allTasks) {
      if (!isOpen(t) || t.review_status === 'rejected') continue
      if ((t.circle_ids_all || t.circle_ids || []).length > 0) continue
      const nm = shared.get(user(t.origin_chat_jid))
      if (nm === undefined) continue
      n++
      if (nm) names.add(nm)
    }
    return { n, names: [...names].slice(0, 3) }
  }, [home, allTasks])

  const setTab = (t: CircleTab) => navigate({ kind: 'circle', id: circleId, tab: t })

  async function settle(id: number, action: 'confirm' | 'dismiss') {
    setSettleErr('')
    try {
      await api.settleMaybeDone(id, action)
      reload()
    } catch (e) {
      setSettleErr('Could not save: ' + (e as Error).message)
    }
  }

  async function refreshBriefing() {
    setBriefNote('Asking for a new briefing…')
    try {
      const r = await api.circleDigest(circleId)
      setBriefNote(r.refreshing ? 'A new briefing is being made. It shows here in a minute.' : 'The briefing is up to date.')
    } catch {
      setBriefNote('Could not ask for a new briefing.')
    }
  }

  async function deleteThis() {
    if (!circle || !confirm(`Delete the circle "${circle.name}"? Its chats and people are not deleted.`)) return
    try {
      await api.deleteCircle(circleId)
      onCirclesChanged()
      onDeleted()
    } catch (e) {
      alert('Could not delete: ' + (e as Error).message)
    }
  }

  const openChat = (jid: string, draft?: string, jump?: { id: string; ts?: number }) =>
    showPanel({ kind: 'chat', jid, draft, jump })

  // --- header ---------------------------------------------------------------
  const crumbs = home?.breadcrumb || []
  const digest = home?.digest
  const restore = async () => {
    try {
      await restoreCircle(circleId)
      onCirclesChanged()
      reload()
    } catch (e) {
      alert('Could not restore the circle: ' + (e as Error).message)
    }
  }
  const header = (
    <header className="pb-1">
      {archivedAt > 0 && (
        <div
          role="status"
          className="mb-3 flex flex-wrap items-center gap-2 rounded-lg border border-amber-500/40 bg-amber-500/10 px-3 py-2 text-sm text-neutral-200"
        >
          <span>This circle is archived. Its chats, tasks and meetings are kept.</span>
          <button
            onClick={restore}
            className="rounded-md bg-emerald-600 px-2.5 py-1 text-xs font-medium text-white hover:bg-emerald-500"
          >
            Restore
          </button>
        </div>
      )}
      <div className="flex min-w-0 flex-wrap items-center gap-1 text-[13px] text-neutral-400">
        <button
          onClick={onBack}
          className="me-1 inline-flex items-center gap-1 rounded-md border border-neutral-800 px-2 py-0.5 text-neutral-300 hover:bg-neutral-900 md:hidden"
        >
          <span aria-hidden>‹</span> Circles
        </button>
        {crumbs.length <= 1 ? (
          <span>Top level</span>
        ) : (
          crumbs.map((c, i) => (
            <span key={c.id} className="inline-flex items-center gap-1">
              {i > 0 && <span aria-hidden>›</span>}
              {i < crumbs.length - 1 ? (
                <button onClick={() => navigate({ kind: 'circle', id: c.id, tab: 'home' })} className="hover:text-neutral-100 hover:underline">
                  <bdi>{c.name}</bdi>
                </button>
              ) : (
                <span className="text-neutral-300">
                  <bdi>{c.name}</bdi>
                </span>
              )}
            </span>
          ))
        )}
      </div>
      <div className="mt-2 flex items-start gap-3">
        <span className="mt-2.5 h-3.5 w-3.5 shrink-0 rounded-full" style={{ backgroundColor: circle?.color || '#8696a0' }} />
        <div className="min-w-0 flex-1">
          <h1 dir="auto" className="truncate text-2xl font-bold leading-tight text-neutral-100">
            <bdi>{circle?.name || 'Circle'}</bdi>
          </h1>
          {purpose ? (
            <p dir="auto" className="mt-0.5 text-sm text-neutral-300">
              {purpose}
            </p>
          ) : (
            circle && (
              <p className="mt-0.5 text-sm text-neutral-400">
                No purpose yet.{' '}
                <button onClick={() => setTab('settings')} className="font-medium text-emerald-700 hover:underline [[data-theme=dark]_&]:text-emerald-400">
                  Add one line
                </button>
              </p>
            )
          )}
        </div>
        <div className="flex shrink-0 items-center gap-2 pt-1">
          <button
            role="switch"
            aria-checked={focusOn}
            onClick={() => onFocus(!focusOn)}
            className="flex items-center gap-2 rounded-md px-1 py-1 text-sm text-neutral-200 hover:bg-neutral-900"
            title={focusOn ? 'Turn Focus off' : 'Focus on this circle'}
          >
            <span className={'relative h-5 w-9 rounded-full transition ' + (focusOn ? 'bg-emerald-600' : 'bg-neutral-700')}>
              <span
                className={
                  'absolute top-0.5 h-4 w-4 rounded-full bg-white shadow transition-all ' + (focusOn ? 'start-[18px]' : 'start-0.5')
                }
              />
            </span>
            Focus
          </button>
          <div className="relative">
            <button
              onClick={() => setMenuOpen((v) => !v)}
              aria-label="More actions"
              aria-expanded={menuOpen}
              className="grid h-8 w-8 place-items-center rounded-md text-neutral-400 hover:bg-neutral-900 hover:text-neutral-100"
            >
              <svg viewBox="0 0 24 24" width="16" height="16" fill="currentColor" aria-hidden="true">
                <circle cx="5" cy="12" r="1.7" />
                <circle cx="12" cy="12" r="1.7" />
                <circle cx="19" cy="12" r="1.7" />
              </svg>
            </button>
            {menuOpen && (
              <>
                <div className="fixed inset-0 z-30" onClick={() => setMenuOpen(false)} aria-hidden="true" />
                <div role="menu" className="absolute end-0 top-full z-40 mt-1 w-48 overflow-hidden rounded-lg border border-neutral-700 bg-neutral-900 py-1 shadow-2xl">
                  {[
                    { label: 'Settings', run: () => setTab('settings') },
                    { label: 'Export chats…', run: () => setExportOpen(true) },
                    {
                      label: 'Merge into…',
                      run: () => {
                        setMergeFocus(true)
                        setTab('settings')
                      },
                    },
                    {
                      label: 'Delete…',
                      danger: true,
                      run: deleteThis,
                    },
                  ].map((it) => (
                    <button
                      key={it.label}
                      role="menuitem"
                      onClick={() => {
                        setMenuOpen(false)
                        void it.run()
                      }}
                      className={'block w-full px-3 py-2 text-start text-sm hover:bg-neutral-800 ' + (it.danger ? 'text-red-500' : 'text-neutral-200')}
                    >
                      {it.label}
                    </button>
                  ))}
                </div>
              </>
            )}
          </div>
        </div>
      </div>
      <div className="ms-[26px] mt-2 flex flex-wrap items-center gap-x-2 gap-y-1 text-[13px]">
        {digest ? (
          <span className={digest.age_days > 14 ? 'text-amber-600' : 'text-neutral-400'}>
            Briefing from {digest.age_days === 0 ? 'today' : digest.age_days === 1 ? 'yesterday' : `${digest.age_days} days ago`}
            {digest.age_days > 14 && ' · it is old'}
          </span>
        ) : (
          <span className="text-neutral-400">{home ? 'No briefing yet' : ''}</span>
        )}
        {home && (
          <>
            <span className="text-neutral-500" aria-hidden>
              ·
            </span>
            <button onClick={refreshBriefing} className="font-medium text-emerald-700 hover:underline [[data-theme=dark]_&]:text-emerald-400">
              Refresh
            </button>
            {digest && (
              <>
                <span className="text-neutral-500" aria-hidden>
                  ·
                </span>
                <button onClick={() => showPanel({ kind: 'briefing' })} className="font-medium text-emerald-700 hover:underline [[data-theme=dark]_&]:text-emerald-400">
                  Read briefing
                </button>
              </>
            )}
          </>
        )}
        {briefNote && <span className="text-neutral-400">· {briefNote}</span>}
      </div>
      <nav className="mt-4 flex gap-1 border-b border-neutral-800" aria-label="Circle tabs">
        {(['home', 'people', 'settings'] as CircleTab[]).map((t) => (
          <button
            key={t}
            onClick={() => setTab(t)}
            aria-current={tab === t ? 'page' : undefined}
            className={
              '-mb-px border-b-2 px-3 py-2 text-sm capitalize transition ' +
              (tab === t ? 'border-emerald-600 font-semibold text-neutral-100' : 'border-transparent text-neutral-400 hover:text-neutral-200')
            }
          >
            {t}
          </button>
        ))}
      </nav>
    </header>
  )

  // --- home tab ---------------------------------------------------------------
  const sectionTitle = (title: string, n?: number | string, right?: React.ReactNode) => (
    <div className="mb-2 mt-7 flex items-baseline gap-2">
      <h2 className="text-[16px] font-semibold text-neutral-100">{title}</h2>
      {n !== undefined && <span className="text-sm text-neutral-400">{n}</span>}
      <span className="flex-1" />
      {right}
    </div>
  )

  const needRow = (n: NeedItem & FromCircle, i: number) => {
    const t = n.task_id ? taskById.get(n.task_id) : undefined
    let badge = ''
    let cls = ''
    let title = n.title
    let meta = ''
    let action: React.ReactNode = null
    const btn = 'shrink-0 rounded-md border border-neutral-700 px-2.5 py-1 text-xs font-medium text-neutral-200 hover:bg-neutral-900'
    const p = t ? personOf(t, me) : null
    const kindText = t && p ? `${t.kind === 'asked_by_me' ? 'Asked by me' : t.kind === 'team_client' ? 'Team' : 'On me'} · ${p.word.toLowerCase()} ${p.name}` : ''
    if (n.kind === 'overdue' || n.kind === 'due_today') {
      badge = n.kind === 'overdue' ? 'Overdue' : 'Due today'
      cls = n.kind === 'overdue' ? RED_BADGE : 'bg-amber-500/15 text-amber-700 [[data-theme=dark]_&]:text-amber-300'
      const late = t?.due_at ? Math.max(1, Math.floor((Date.now() / 1000 - t.due_at) / 86400)) : 0
      meta = [kindText, n.kind === 'overdue' && late ? `${late} day${late === 1 ? '' : 's'} late` : 'Today'].filter(Boolean).join(' · ')
      // A task I asked someone else for: "Remind" them (the mockup). The
      // person is the assignee, or, with no assignee yet, the other side of
      // the DM the task came from.
      const who = t ? remindTarget(t) : null
      if (who)
        action = (
          <button className={btn} onClick={() => setRemind(who)}>
            Remind
          </button>
        )
      else if (n.task_id)
        action = (
          <button className={btn} onClick={() => showPanel({ kind: 'task', id: n.task_id! })}>
            Open
          </button>
        )
    } else if (n.kind === 'maybe_done') {
      badge = 'Maybe done'
      cls = MAYBE_BADGE
      const md = t?.maybe_done
      meta = md
        ? [md.ts ? shortDate(md.ts) : '', `Looks done: ${md.is_from_me ? 'you' : md.sender_name || 'someone'} said “${md.evidence}”`].filter(Boolean).join(' · ')
        : 'Looks done'
      action = n.task_id ? (
        <span className="flex shrink-0 gap-1.5">
          <button onClick={() => settle(n.task_id!, 'confirm')} className="rounded-md bg-emerald-600 px-2.5 py-1 text-xs font-semibold text-white hover:bg-emerald-500">
            Yes, done
          </button>
          <button onClick={() => settle(n.task_id!, 'dismiss')} className={btn}>
            Not yet
          </button>
        </span>
      ) : null
    } else {
      badge = n.kind === 'mention' ? 'Mention' : 'Waiting for you'
      cls = n.kind === 'mention' ? KIND_BADGE.asked_by_me : KIND_BADGE.on_me
      title = n.chat_name || nameMap.get(n.chat_jid || '') || 'A chat'
      meta =
        n.kind === 'mention'
          ? `${ago(n.ts)} · ${n.count || 1} unread mention${(n.count || 1) === 1 ? '' : 's'}`
          : `${ago(n.ts)} · waiting for your reply`
      action = n.chat_jid ? (
        <button className={btn} onClick={() => openChat(n.chat_jid!)}>
          Reply
        </button>
      ) : null
    }
    const open = () => (n.task_id ? showPanel({ kind: 'task', id: n.task_id }) : n.chat_jid ? openChat(n.chat_jid) : undefined)
    const on =
      (panel?.kind === 'task' && panel.id === n.task_id) || (!n.task_id && panel?.kind === 'chat' && panel.jid === n.chat_jid)
    return (
      <div
        key={n.kind + (n.task_id || n.chat_jid || i)}
        className={
          'flex items-start gap-3 rounded-xl border bg-neutral-950 px-3 py-2.5 transition ' +
          (on ? 'border-emerald-600' : 'border-neutral-800 hover:border-neutral-700')
        }
      >
        <button onClick={open} className="flex min-w-0 flex-1 flex-col items-start gap-1 text-start">
          <span className="flex min-w-0 max-w-full items-start gap-2">
            <span className={'mt-0.5 shrink-0 rounded-full px-2 py-0.5 text-[11px] font-semibold ' + cls}>{badge}</span>
            <span dir="auto" className="min-w-0 text-[14px] font-semibold text-neutral-100">
              <bdi>{title}</bdi>
            </span>
          </span>
          {(meta || n.circle_name) && (
            <span className="flex min-w-0 max-w-full flex-wrap items-center gap-x-1.5 gap-y-0.5">
              {meta && (
                <span dir="auto" className="line-clamp-2 text-xs text-neutral-400">
                  {meta}
                </span>
              )}
              <FromChip name={n.circle_name} />
            </span>
          )}
        </button>
        {action}
      </div>
    )
  }

  const meetingRow = (m: HomeMeeting) => (
    <button
      key={m.id}
      onClick={() => showPanel({ kind: 'meeting', m })}
      className={
        'flex w-full items-center gap-3 px-3 py-2.5 text-start hover:bg-neutral-900 ' +
        (panel?.kind === 'meeting' && panel.m.id === m.id ? 'bg-neutral-900' : '')
      }
    >
      <span className="w-[120px] shrink-0 text-xs text-neutral-400">{m.starts_at ? meetingWhen(m.starts_at) : 'No time yet'}</span>
      <span dir="auto" className="min-w-0 flex-1 truncate text-sm text-neutral-100">
        <bdi>{m.title}</bdi>
      </span>
      <span className="shrink-0 text-[11px] capitalize text-neutral-400">{m.status.replace('_', ' ')}</span>
    </button>
  )

  const chatRow = (c: HomeChat) => {
    const nm = nameMap.get(c.jid) || c.name || '+' + user(c.jid)
    return (
      <button
        key={c.jid}
        onClick={() => openChat(c.jid)}
        className={
          'flex w-full items-center gap-3 px-3 py-2 text-start hover:bg-neutral-900 ' +
          (panelChat === c.jid ? 'bg-neutral-900' : '')
        }
      >
        <ChatAvatar jid={c.jid} title={nm} group={c.kind === 'group'} size={32} />
        <span className="min-w-0 flex-1">
          <span dir="auto" className="block truncate text-sm text-neutral-100">
            <bdi>{nm}</bdi>
          </span>
          <span className="block truncate text-xs text-neutral-400">
            {[ago(c.last_message_at), c.kind === 'group' ? 'Group' : c.via === 'manual' ? 'Added by hand' : 'Person', c.awaiting_reply ? 'waiting for your reply' : '', c.archived ? 'archived' : '']
              .filter(Boolean)
              .join(' · ')}
          </span>
        </span>
        {c.unread_count > 0 && (
          <span className="shrink-0 rounded-full bg-emerald-600 px-1.5 text-[11px] font-semibold leading-[18px] text-white">{c.unread_count}</span>
        )}
      </button>
    )
  }

  const box = 'divide-y divide-neutral-800 overflow-hidden rounded-xl border border-neutral-800'
  const fold = 'mt-1.5 text-xs font-medium text-neutral-400 hover:text-neutral-200'

  // A new circle with nothing in it: one clear next step, not four empty
  // sections. member_count also counts hidden chats, so a circle that has
  // only hidden chats is not called empty (and not offered for delete).
  const empty =
    !!home &&
    (circle?.member_count ?? 0) === 0 &&
    home.children.length === 0 &&
    home.tasks.length === 0 &&
    home.meetings.upcoming.length + home.meetings.recent.length + home.meetings.no_time.length === 0 &&
    home.chats.active.length + home.chats.quiet.length === 0
  const emptyTab = (
    <div className="mt-10 rounded-2xl border border-dashed border-neutral-700 px-6 py-10 text-center">
      <h2 className="text-lg font-semibold text-neutral-100">Nothing in this circle yet</h2>
      <p className="mt-2 text-sm text-neutral-400">Add a group or a person. Their chats, tasks and meetings will show here.</p>
      <div className="mt-4 flex flex-wrap justify-center gap-2">
        <button onClick={() => setAdding('group')} className="rounded-md bg-emerald-600 px-3 py-1.5 text-sm font-semibold text-white hover:bg-emerald-500">
          Add a group
        </button>
        <button onClick={() => setAdding('contact')} className="rounded-md border border-neutral-700 px-3 py-1.5 text-sm text-neutral-200 hover:bg-neutral-900">
          Add a person
        </button>
      </div>
      <p className="mt-4 text-[13px] text-neutral-400">
        Or{' '}
        <button onClick={deleteThis} className="font-medium text-red-500 hover:underline">
          delete this circle
        </button>{' '}
        if you do not need it.
      </p>
    </div>
  )

  const homeTab = home && (
    <div className="pb-16">
      {hasKids && (
        <label className="mt-4 flex w-fit cursor-pointer items-center gap-2 text-sm text-neutral-200">
          <button
            role="switch"
            aria-checked={subs}
            onClick={() => {
              writeSubs(circleId, !subs)
              setSubs(!subs)
            }}
            className={'relative h-5 w-9 rounded-full transition ' + (subs ? 'bg-emerald-600' : 'bg-neutral-700')}
          >
            <span className={'absolute top-0.5 h-4 w-4 rounded-full bg-white shadow transition-all ' + (subs ? 'start-[18px]' : 'start-0.5')} />
          </button>
          Include sub-circles ({home.children.length})
        </label>
      )}

      <ArchiveBanner
        circle={circle}
        circles={circles}
        stale={home.stale && !staleHidden}
        onKeep={() => {
          writeKept(circleId)
          setStaleHidden(true)
        }}
        onOpenSettings={() => setTab('settings')}
        onChanged={() => {
          onCirclesChanged()
          reload()
        }}
      />

      {sectionTitle('Needs you', home.needs_you.length)}
      {settleErr && <div className="mb-2 rounded-md bg-red-500/15 px-3 py-1.5 text-xs text-red-500">{settleErr}</div>}
      {home.needs_you.length === 0 ? (
        <p className="text-sm text-neutral-400">Nothing needs you here. Good.</p>
      ) : (
        <div className="space-y-1.5">
          {(showAll.needs ? home.needs_you : home.needs_you.slice(0, 6)).map(needRow)}
          {home.needs_you.length > 6 && (
            <button className={fold} onClick={() => setShowAll((s) => ({ ...s, needs: !s.needs }))}>
              {showAll.needs ? 'Show less' : `Show all ${home.needs_you.length}`}
            </button>
          )}
        </div>
      )}

      {sectionTitle(
        'Tasks',
        `${home.counts.open_tasks.total} open`,
        <button onClick={() => onOpenCircleTasks(circleId)} className="text-sm font-medium text-emerald-700 hover:underline [[data-theme=dark]_&]:text-emerald-400">
          Open in Tasks
        </button>,
      )}
      <div className="mb-2 inline-flex rounded-lg bg-neutral-900 p-0.5" role="tablist">
        {(
          [
            ['on_me', 'On me', home.counts.open_tasks.on_me],
            ['asked_by_me', 'Asked by me', home.counts.open_tasks.asked_by_me],
            ['team_client', 'Team', home.counts.open_tasks.team_client],
          ] as [TaskTab, string, number][]
        ).map(([k, label, n]) => (
          <button
            key={k}
            role="tab"
            aria-selected={taskTab === k}
            onClick={() => setTaskTab(k)}
            className={
              'rounded-md px-3 py-1 text-[13px] ' +
              (taskTab === k ? 'bg-neutral-950 font-semibold text-neutral-100 shadow-sm' : 'text-neutral-400 hover:text-neutral-200')
            }
          >
            {label} <span className="text-neutral-400">{n}</span>
          </button>
        ))}
      </div>
      {unsorted.n > 0 && (
        <div className="mb-2 rounded-xl border border-dashed border-neutral-700 px-3 py-2 text-[13px] text-neutral-300">
          {unsorted.n} task{unsorted.n === 1 ? '' : 's'} from shared chats
          {unsorted.names.length > 0 && (
            <>
              {' ('}
              {unsorted.names.map((nm, i) => (
                <span key={nm}>
                  {i > 0 && ', '}
                  <bdi>{nm}</bdi>
                </span>
              ))}
              {')'}
            </>
          )}{' '}
          {unsorted.n === 1 ? 'is' : 'are'} not sorted into a circle yet.{' '}
          <button onClick={onOpenTasksPage} className="font-medium text-emerald-700 hover:underline [[data-theme=dark]_&]:text-emerald-400">
            Sort them
          </button>
        </div>
      )}
      {openTasks.length === 0 ? (
        <p className="text-sm text-neutral-400">No open tasks here.</p>
      ) : (
        <div>
          {(showAll.tasks ? openTasks : openTasks.slice(0, 8)).map((t) => (
            <TaskRow
              key={t.id}
              t={t}
              me={me}
              badge
              selected={panel?.kind === 'task' && panel.id === t.id}
              circles={fromCircles(t)}
              leaving={acts.leaving.has(t.id)}
              onOpen={() => showPanel({ kind: 'task', id: t.id })}
              onToggleDone={() => acts.toggleDone(t)}
              onReject={() => acts.reject(t)}
              onOpenChat={() => openChat(t.origin_chat_jid, undefined, t.origin_message_id ? { id: t.origin_message_id, ts: t.requested_at || undefined } : undefined)}
            />
          ))}
          {openTasks.length > 8 && (
            <button className={fold} onClick={() => setShowAll((s) => ({ ...s, tasks: !s.tasks }))}>
              {showAll.tasks ? 'Show less' : `Show all ${openTasks.length}`}
            </button>
          )}
        </div>
      )}

      {/* Hidden while the meetings feature flag is off. */}
      {meetingsOn && (
        <>
      {sectionTitle('Meetings', undefined)}
      {home.meetings.upcoming.length + home.meetings.recent.length + home.meetings.no_time.length === 0 ? (
        <p className="text-sm text-neutral-400">No meetings in this circle yet.</p>
      ) : (
        <div className="space-y-3">
          {home.meetings.upcoming.length > 0 && (
            <div>
              <div className="mb-1 text-xs font-semibold text-neutral-400">Next 14 days</div>
              <div className={box}>{home.meetings.upcoming.map(meetingRow)}</div>
            </div>
          )}
          {home.meetings.recent.length > 0 && (
            <div>
              <div className="mb-1 text-xs font-semibold text-neutral-400">Last 30 days</div>
              <div className={box}>{home.meetings.recent.map(meetingRow)}</div>
            </div>
          )}
          {home.meetings.no_time.length > 0 && (
            <div>
              <button className={fold} aria-expanded={showAll.noTime} onClick={() => setShowAll((s) => ({ ...s, noTime: !s.noTime }))}>
                {showAll.noTime ? '▾' : '▸'} No time yet ({home.meetings.no_time.length})
              </button>
              {showAll.noTime && <div className={box + ' mt-1'}>{home.meetings.no_time.map(meetingRow)}</div>}
            </div>
          )}
        </div>
      )}
        </>
      )}

      {sectionTitle('Chats', `${home.chats.active.length} active`)}
      {home.chats.active.length === 0 && home.chats.quiet.length === 0 ? (
        <p className="text-sm text-neutral-400">No chats.</p>
      ) : (
        <>
          {home.chats.active.length > 0 && <div className={box}>{home.chats.active.map(chatRow)}</div>}
          {home.chats.quiet.length > 0 && (
            <>
              <button className={fold} aria-expanded={showAll.quiet} onClick={() => setShowAll((s) => ({ ...s, quiet: !s.quiet }))}>
                {showAll.quiet ? '▾' : '▸'} Quiet chats ({home.chats.quiet.length})
              </button>
              {showAll.quiet && <div className={box + ' mt-1'}>{home.chats.quiet.map(chatRow)}</div>}
            </>
          )}
        </>
      )}

      {home.children.length > 0 && (
        <>
          {sectionTitle('Sub-circles', home.children.length)}
          <div className="grid grid-cols-[repeat(auto-fill,minmax(180px,1fr))] gap-2">
            {home.children.map((ch) => (
              <button
                key={ch.id}
                onClick={() => navigate({ kind: 'circle', id: ch.id, tab: 'home' })}
                className="rounded-xl border border-neutral-800 px-3 py-2.5 text-start hover:border-neutral-700 hover:bg-neutral-900"
              >
                <span className="flex items-center gap-2">
                  <span className="h-2.5 w-2.5 shrink-0 rounded-full" style={{ backgroundColor: ch.color }} />
                  <span dir="auto" className="truncate text-sm font-semibold text-neutral-100">
                    <bdi>{ch.name}</bdi>
                  </span>
                </span>
                <span className="mt-1 block text-xs text-neutral-400">
                  {ch.counts.needs_you} need you · {ch.counts.open_tasks.total} open · {ch.counts.active_chats_30d} active chats
                </span>
              </button>
            ))}
          </div>
        </>
      )}
    </div>
  )

  // --- side panel -------------------------------------------------------------
  const closeBar = (title: React.ReactNode) => (
    <div className="flex shrink-0 items-center gap-2 border-b border-neutral-800 px-3 py-2">
      <button onClick={() => setPanel(null)} className="rounded-md px-1.5 py-1 text-sm text-neutral-300 hover:bg-neutral-900 lg:hidden">
        ‹ Back
      </button>
      <div className="min-w-0 flex-1 truncate text-sm font-semibold text-neutral-100">{title}</div>
      <button onClick={() => setPanel(null)} aria-label="Close" className="hidden rounded-md p-1 text-neutral-400 hover:bg-neutral-900 hover:text-neutral-100 lg:block">
        ✕
      </button>
    </div>
  )

  let panelBody: React.ReactNode = null
  if (panel?.kind === 'chat') {
    panelBody = (
      <div className="flex h-full min-h-0 flex-col">
        {/* No title bar of its own: the chat header is the panel header
            (with Back on a phone, Close on a wide screen), like the mockup. */}
        <div className="@container/chat relative flex min-h-0 flex-1">
          <div className="min-w-0 flex-1">
          <MessageThread
            key={panel.jid}
            jid={panel.jid}
            chats={chats}
            nameMap={nameMap}
            mentionIndex={mentionIndex}
            selfDigits={selfDigits}
            liveMsg={liveMsg}
            circles={circles}
            allTags={allTags}
            contactTags={contactTags}
            initialDraft={panel.draft || ''}
            onDraftConsumed={() => setPanel((p) => (p?.kind === 'chat' ? { ...p, draft: undefined } : p))}
            onCirclesChanged={onCirclesChanged}
            onTagsChanged={onTagsChanged}
            onOpenMeeting={onOpenMeeting}
            onOpenTask={(id) => showPanel({ kind: 'task', id })}
            onTasksChanged={reload}
            onOpenChatTasks={onOpenChatTasks}
            onOpenChat={(jid, draft) => openChat(jid, draft)}
            onOpenCircle={(id) => navigate({ kind: 'circle', id, tab: 'home' })}
            pendingJumpId={panel.jump || null}
            onJumpHandled={() => setPanel((p) => (p?.kind === 'chat' ? { ...p, jump: undefined } : p))}
            onSent={onSent}
            onClosePanel={() => setPanel(null)}
          />
          </div>
        </div>
      </div>
    )
  } else if (panel?.kind === 'task') {
    panelBody = (
      <TaskView
        key={panel.id}
        taskId={panel.id}
        contacts={contacts}
        circles={circles}
        nameMap={nameMap}
        me={me}
        version={taskVersion + version}
        onClose={() => setPanel(null)}
        onOpenMessage={(jid, id, ts) => openChat(jid, undefined, id ? { id, ts: ts || undefined } : undefined)}
        onChanged={reload}
        onDeleted={() => setPanel(null)}
        onToggleDone={(t) => acts.toggleDone(t)}
        onReject={(t) => {
          acts.reject(t)
          setPanel(null)
        }}
        onRemind={(t) => setRemind(remindTarget(t) || { name: t.owner_name || 'them', jid: t.assignee_jid })}
      />
    )
  } else if (panel?.kind === 'meeting') {
    const m = panel.m
    panelBody = (
      <div className="flex h-full min-h-0 flex-col">
        {closeBar('Meeting')}
        <div className="min-h-0 flex-1 overflow-y-auto p-4">
          <h3 dir="auto" className="text-lg font-semibold text-neutral-100">
            <bdi>{m.title}</bdi>
          </h3>
          <p className="mt-1 text-sm text-neutral-400">
            {m.starts_at ? meetingWhen(m.starts_at) : 'No time yet'} · <span className="capitalize">{m.status.replace('_', ' ')}</span>
          </p>
          <div className="mt-4 flex flex-wrap gap-2">
            <button onClick={() => onOpenMeeting(m.id)} className="rounded-md bg-emerald-600 px-3 py-1.5 text-sm font-semibold text-white hover:bg-emerald-500">
              Open in Meetings
            </button>
            {m.origin_chat_jid && (
              <button onClick={() => openChat(m.origin_chat_jid)} className="rounded-md border border-neutral-700 px-3 py-1.5 text-sm text-neutral-200 hover:bg-neutral-900">
                Open the chat
              </button>
            )}
          </div>
        </div>
      </div>
    )
  } else if (panel?.kind === 'briefing') {
    panelBody = (
      <div className="flex h-full min-h-0 flex-col">
        {closeBar('Briefing')}
        <BriefingBody circleId={circleId} />
      </div>
    )
  }

  const remindTasks = remind
    ? (home?.tasks || []).filter((t) => isOpen(t) && sameUser(remindTarget(t)?.jid || '', remind.jid))
    : []
  const remindDM = remind ? dmFor(remind.jid, contacts, chats) : ''

  return (
    <div data-circle-tab={tab} className="relative flex h-full min-h-0">
      <div ref={pageRef} className="min-w-0 flex-1 overflow-y-auto">
        <div className="mx-auto max-w-[880px] px-4 pt-4 md:px-8 md:pt-6">
          {header}
          {!home && !failed && <p className="py-10 text-center text-sm text-neutral-400">Loading…</p>}
          {!home && failed && (
            <div className="py-10 text-center text-sm text-neutral-400">
              Could not load this circle.{' '}
              <button onClick={() => void load()} className="text-emerald-700 hover:underline [[data-theme=dark]_&]:text-emerald-400">
                Try again
              </button>
            </div>
          )}
          {home && tab === 'home' && (empty ? emptyTab : homeTab)}
          {home && tab === 'people' && (
            <div className="mt-5">
              <CirclePeople
                home={home}
                circles={circles}
                chats={chats}
                contacts={contacts}
                groups={groups}
                nameMap={nameMap}
                onOpenChat={(jid) => openChat(dmFor(jid, contacts, chats) || jid)}
                onOpenCircle={(id) => navigate({ kind: 'circle', id, tab: 'home' })}
                onChanged={() => {
                  onCirclesChanged()
                  reload()
                }}
              />
            </div>
          )}
          {tab === 'settings' && circle && (
            <div className="mt-5">
              <CircleSettingsTab
                circle={circle}
                circles={circles}
                chats={chats}
                contacts={contacts}
                groups={groups}
                nameMap={nameMap}
                mergeFocus={mergeFocus}
                onChanged={() => {
                  onCirclesChanged()
                  reload()
                }}
                onOpenChat={openChat}
                onOpenCircle={(id) => navigate({ kind: 'circle', id, tab: 'home' })}
                onMerged={(id) => {
                  onCirclesChanged()
                  navigate({ kind: 'circle', id, tab: 'home' }, { replace: true })
                }}
                onDeleted={onDeleted}
              />
            </div>
          )}
        </div>
      </div>

      {panel && (
        <aside
          ref={asideRef}
          tabIndex={-1}
          role={wide ? 'complementary' : 'dialog'}
          aria-modal={wide ? undefined : true}
          aria-label={
            panel.kind === 'chat'
              ? 'Chat: ' + (nameMap.get(panel.jid) || '+' + user(panel.jid))
              : panel.kind === 'task'
                ? 'Task'
                : panel.kind === 'meeting'
                  ? 'Meeting: ' + panel.m.title
                  : 'Briefing'
          }
          className="@container absolute inset-0 z-20 flex min-h-0 flex-col bg-neutral-950 lg:relative lg:inset-auto lg:w-[440px] lg:shrink-0 lg:border-s lg:border-neutral-800 outline-none"
        >
          <div className="relative flex min-h-0 flex-1 flex-col">{panelBody}</div>
        </aside>
      )}

      {acts.toast && <Toast msg={acts.toast.msg} onUndo={acts.toast.undo} />}
      {remind && (
        <RemindDraft
          name={remind.name}
          tasks={remindTasks}
          canOpen={!!remindDM}
          onClose={() => setRemind(null)}
          onOpenInChat={(text) => {
            setRemind(null)
            openChat(remindDM, text)
          }}
        />
      )}
      {exportOpen && circle && <ExportDialog circle={circle} onClose={() => setExportOpen(false)} />}
      {adding && (
        <AddMembers
          circleId={circleId}
          kind={adding}
          existing={[]}
          circles={circles}
          chats={chats}
          contacts={contacts}
          groups={groups}
          nameMap={nameMap}
          onClose={() => setAdding(null)}
          onAdded={() => {
            onCirclesChanged()
            reload()
          }}
        />
      )}
    </div>
  )
}

// BriefingBody loads the circle briefing when the panel opens (a click).
// It never refreshes by itself.
function BriefingBody({ circleId }: { circleId: number }) {
  const [d, setD] = useState<BriefingPayload | null | undefined>(undefined)
  useEffect(() => {
    let cancel = false
    api
      .circleDigest(circleId)
      .then((r) => !cancel && setD(r.digest))
      .catch(() => !cancel && setD(null))
    return () => {
      cancel = true
    }
  }, [circleId])
  return (
    <div className="min-h-0 flex-1 overflow-y-auto p-4 text-sm">
      {d === undefined ? (
        <p className="text-neutral-400">Loading…</p>
      ) : !d ? (
        <p className="text-neutral-400">No briefing yet.</p>
      ) : (
        <>
          <p className="mb-2 text-xs text-neutral-400">Made {new Date(d.generated_at * 1000).toLocaleString('en-GB')}</p>
          <p dir="auto" className="whitespace-pre-wrap leading-relaxed text-neutral-200">
            {d.summary}
          </p>
        </>
      )}
    </div>
  )
}

// ExportDialog downloads every chat of the circle as text. The server
// leaves out hidden, archived and deleted chats, so no unlock is needed.
function ExportDialog({ circle, onClose }: { circle: Circle; onClose: () => void }) {
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  async function run() {
    setBusy(true)
    setError('')
    try {
      const date = new Date().toISOString().slice(0, 10)
      const safe = (circle.name || 'circle').replace(/[\\/:*?"<>|]/g, '_')
      await api.exportCircle(circle.id, `circle-${safe}-${date}.zip`)
      onClose()
    } catch (e) {
      setError((e as Error).message)
    } finally {
      setBusy(false)
    }
  }
  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/60 p-4" onClick={onClose}>
      <div
        role="dialog"
        aria-modal="true"
        aria-label="Export chats"
        onClick={(e) => e.stopPropagation()}
        className="w-full max-w-sm rounded-2xl border border-neutral-800 bg-neutral-900 p-5"
      >
        <h2 className="text-base font-semibold text-neutral-100">Export chats</h2>
        <p className="mt-2 text-sm text-neutral-300">
          This makes a .zip with every chat in <bdi>{circle.name}</bdi> and its sub-circles, as text.
        </p>
        <p className="mt-2 text-sm text-neutral-400">Hidden, archived and deleted chats are not in the file.</p>
        {error && <p className="mt-2 text-xs text-red-500">{error}</p>}
        <div className="mt-4 flex justify-end gap-2">
          <button onClick={onClose} className="rounded-md border border-neutral-700 px-3 py-1.5 text-sm text-neutral-200 hover:bg-neutral-800">
            Cancel
          </button>
          <button onClick={run} disabled={busy} className="rounded-md bg-emerald-600 px-3 py-1.5 text-sm font-semibold text-white disabled:opacity-50">
            {busy ? 'Preparing…' : 'Download'}
          </button>
        </div>
      </div>
    </div>
  )
}
