import { useEffect, useMemo, useState } from 'react'
import { api, type Chat, type Circle, type Contact, type Me, type Task, type TaskCounts } from '../api'
import { useTaskActions } from '../hooks/useTaskActions'
import { RemindDraft } from './RemindDraft'
import { Avatar, Icon, TaskRow, Toast } from './TaskRow'
import { TaskChips } from './TasksSidebar'
import { TaskView } from './TaskView'
import { scopeIds } from './circleTree'
import { taskInFocus } from './circles/focusScope'
import { openCircle } from './circles/CircleLinks'
import {
  VIEW_TEXT,
  defaultGroup,
  dmFor,
  groupTasks,
  isOpen,
  matchesView,
  selKey,
  type GroupBy,
  type SortDir,
  type TasksSelection,
} from './taskUtil'

// TasksView is the Tasks page: the list of the chosen sidebar view, grouped
// and sorted, with the task detail as a side panel. In a narrow window the
// sidebar becomes a row of chips and the detail covers the list.
export function TasksView({
  tasks,
  loaded,
  failed,
  counts,
  focus,
  circles,
  chats,
  contacts,
  nameMap,
  me,
  version,
  selection,
  chips,
  selectedTask,
  onSelect,
  onSelectTask,
  onChanged,
  onRetry,
  onOpenChat,
  onOpenMessage,
}: {
  tasks: Task[]
  loaded: boolean
  failed?: boolean
  counts: TaskCounts | null
  /** Focus is on: `tasks` and `counts` are already only this circle's.
      A line under the title says so, and a new task goes into the circle. */
  focus?: { id: number; name: string; scope: Set<number> } | null
  circles: Circle[]
  chats: Chat[]
  contacts: Contact[]
  nameMap: Map<string, string>
  me: Me | null
  version: number
  selection: TasksSelection
  /** Show the narrow-window chips (they hide on a wide window). */
  chips?: boolean
  selectedTask: number | null
  onSelect?: (s: TasksSelection) => void
  onSelectTask: (id: number | null) => void
  onChanged: () => void
  onRetry?: () => void
  onOpenChat: (jid: string, draft?: string) => void
  onOpenMessage: (chatJid: string, messageId: string, ts: number) => void
}) {
  // The Archived view has its own list: the normal task list (`tasks`)
  // leaves archived tasks out, so ask the server for them here.
  const archivedView = selection.kind === 'view' && selection.view === 'archived'
  const [archived, setArchived] = useState<Task[] | null>(null)
  useEffect(() => {
    if (!archivedView) return
    let live = true
    api
      .tasks({ status: 'archived' })
      .then((t) => live && setArchived(t || []))
      .catch(() => live && setArchived([]))
    return () => {
      live = false
    }
  }, [archivedView, version])
  // Under Focus, only the Focus circle's archived tasks.
  const archivedShown = useMemo(
    () => (!archived ? [] : focus ? archived.filter((t) => taskInFocus(t, focus.id)) : archived),
    [archived, focus],
  )
  const isLoaded = archivedView ? archived !== null : loaded
  const acts = useTaskActions(archivedView ? archivedShown : tasks, onChanged)
  const [creating, setCreating] = useState(false)
  const [newTitle, setNewTitle] = useState('')
  const [busy, setBusy] = useState(false)
  const [remind, setRemind] = useState<{ name: string; jid: string } | null>(null)

  // Group and sort are kept per view.
  const key = selKey(selection)
  const [prefs, setPrefs] = useState<Record<string, { g?: GroupBy; s?: SortDir }>>(() => {
    try {
      return JSON.parse(localStorage.getItem('tasks.viewPrefs') || '{}')
    } catch {
      return {}
    }
  })
  const groupBy = prefs[key]?.g || defaultGroup(selection)
  const sortDir = prefs[key]?.s || 'newest'
  const setPref = (p: { g?: GroupBy; s?: SortDir }) => {
    const next = { ...prefs, [key]: { ...prefs[key], ...p } }
    setPrefs(next)
    localStorage.setItem('tasks.viewPrefs', JSON.stringify(next))
  }

  // Closed groups, kept per view and grouping between visits.
  const collapseKey = `tasks.collapsed.${key}.${groupBy}`
  const [collapsed, setCollapsed] = useState<Set<string>>(() => loadCollapsed(collapseKey))
  useEffect(() => setCollapsed(loadCollapsed(collapseKey)), [collapseKey])
  const saveCollapsed = (next: Set<string>) => {
    setCollapsed(next)
    try {
      localStorage.setItem(collapseKey, JSON.stringify([...next]))
    } catch {
      /* storage full or blocked: keep it in memory only */
    }
  }
  const toggleGroup = (k: string) => {
    const next = new Set(collapsed)
    if (next.has(k)) next.delete(k)
    else next.add(k)
    saveCollapsed(next)
  }

  // A parent circle shows its sub-circles' tasks too.
  const scope = useMemo(
    () => (selection.kind === 'circle' ? scopeIds(circles, selection.id) : undefined),
    [selection, circles],
  )
  const list = useMemo(
    () => acts.view.filter((t) => matchesView(t, selection, scope) || acts.linger.has(t.id)),
    [acts.view, acts.linger, selection, scope],
  )
  const circleById = useMemo(() => new Map(circles.map((c) => [c.id, c])), [circles])
  const groups = useMemo(
    () => groupTasks(list, groupBy, sortDir, (id) => circleById.get(id) || null, me),
    [list, groupBy, sortDir, circleById, me],
  )

  const view = selection.kind === 'view' ? selection.view : null
  const circle = selection.kind === 'circle' ? circleById.get(selection.id) : null
  const text = view
    ? VIEW_TEXT[view]
    : {
        title: circle?.name || 'Circle',
        hint: 'Open tasks in this circle.',
        empty: 'No open tasks in this circle.',
        emptyHint: 'Tasks from chats in this circle show up here.',
      }
  // The kind badge only helps when a list mixes kinds.
  const mixed = !(view === 'on_me' || view === 'asked_by_me' || view === 'team_client')

  // Remind lists every open item for that person that is not on me.
  const remindTasks = remind
    ? acts.view.filter(
        (t) =>
          isOpen(t) &&
          t.review_status !== 'rejected' &&
          t.kind !== 'on_me' &&
          (remind.jid ? t.assignee_jid === remind.jid : t.owner_name === remind.name),
      )
    : []
  const remindDM = remind ? dmFor(remind.jid, contacts, chats) : ''

  async function createTask() {
    if (!newTitle.trim() || busy) return
    setBusy(true)
    try {
      const t = await api.createTask({
        title: newTitle.trim(),
        // Under Focus a new task goes into the Focus circle, so it stays in
        // view.
        circle_id: selection.kind === 'circle' ? selection.id : focus?.id,
      })
      setNewTitle('')
      setCreating(false)
      onChanged()
      onSelectTask(t.id)
    } catch (e) {
      acts.setToast({ msg: 'Could not add the task: ' + (e as Error).message })
    } finally {
      setBusy(false)
    }
  }

  const selCls =
    'cursor-pointer rounded-md border border-neutral-700 bg-neutral-900 px-2 py-1 text-[12.5px] text-neutral-200 outline-none'

  let body: React.ReactNode
  if (!isLoaded && !failed) {
    body = [62, 48, 56].map((w, i) => (
      <div key={i} className="mb-1.5 rounded-xl border border-neutral-800 p-3">
        <div className="my-1.5 h-2.5 animate-pulse rounded bg-neutral-800" style={{ width: w + '%' }} />
        <div className="my-1.5 h-2 w-2/5 animate-pulse rounded bg-neutral-800" />
        <div className="my-1.5 h-2 w-1/2 animate-pulse rounded bg-neutral-800" />
      </div>
    ))
  } else if (failed) {
    body = (
      <Empty title="Could not load tasks." hint="The bridge did not answer. Check that it is running, then try again.">
        {onRetry && (
          <button onClick={onRetry} className="mt-3 rounded-md border border-neutral-700 px-2.5 py-1 text-[12.5px] text-neutral-200 hover:bg-neutral-900">
            Try again
          </button>
        )}
      </Empty>
    )
  } else if (list.length === 0) {
    body = <Empty title={text.empty} hint={text.emptyHint} />
  } else {
    body = groups.map((g) => {
      const open = g.tasks.filter(isOpen).length
      const canRemind = groupBy === 'person' && g.person && g.tasks.some((t) => t.kind !== 'on_me' && isOpen(t))
      const closed = collapsed.has(g.key)
      return (
        <section key={g.key}>
          <div className="mb-1.5 mt-3.5 flex items-center gap-2 text-xs text-neutral-400 first:mt-0.5">
            <button
              onClick={() => toggleGroup(g.key)}
              aria-expanded={!closed}
              title={closed ? 'Open this group' : 'Close this group'}
              className="flex min-w-0 items-center gap-2 rounded-md py-0.5 pr-1 text-left hover:text-neutral-200"
            >
              <span aria-hidden className={'inline-block w-3 text-[10px] transition-transform ' + (closed ? '' : 'rotate-90')}>
                ▶
              </span>
            {g.person && <Avatar name={g.label} size={22} />}
            {g.color && <span className="h-2 w-2 rounded-full" style={{ background: g.color }} />}
            <b dir="auto" className="text-[13px] text-neutral-200">
              {g.label}
            </b>
            <span>{g.person ? `${open} open` : g.tasks.length}</span>
            </button>
            <span className="flex-1" />
            {canRemind && (
              <button
                onClick={() => setRemind({ name: g.person!.name, jid: g.person!.jid })}
                title={`Write one message to ${g.label} with all open items. You send it yourself.`}
                className="inline-flex items-center gap-1 rounded-md border border-neutral-700 px-2 py-0.5 text-xs text-neutral-200 hover:bg-neutral-900 [&>svg]:h-3.5 [&>svg]:w-3.5"
              >
                {Icon.bell}
                Remind
              </button>
            )}
          </div>
          {!closed && g.tasks.map((t) => (
            <TaskRow
              key={t.id}
              t={t}
              me={me}
              selected={selectedTask === t.id}
              badge={mixed}
              hideChat={groupBy === 'chat'}
              circles={groupBy === 'circle' ? undefined : circles}
              leaving={acts.leaving.has(t.id)}
              onOpen={() => onSelectTask(t.id)}
              onToggleDone={() => acts.toggleDone(t)}
              onReject={view === 'rejected' ? undefined : () => acts.reject(t)}
              onRestore={
                view === 'rejected' ? () => acts.restore(t) : view === 'archived' ? () => acts.bringBack(t) : undefined
              }
              onOpenChat={() => onOpenMessage(t.origin_chat_jid, t.origin_message_id, t.requested_at || 0)}
            />
          ))}
        </section>
      )
    })
  }

  const shown = list.filter((t) => !acts.linger.has(t.id) || matchesView(t, selection, scope)).length

  return (
    <div className="@container relative flex h-full min-h-0">
      <section className="@container flex min-w-0 flex-1 flex-col">
        {chips && onSelect && (
          <div className="md:hidden">
            <TaskChips tasks={tasks} counts={counts} circles={circles} scope={focus?.scope} selected={selection} onSelect={onSelect} />
          </div>
        )}
        <header className="border-b border-neutral-800 px-3 pb-2.5 pt-3 @lg:px-5">
          <div className="flex items-center gap-2">
            <div className="min-w-0 flex-1">
              <div className="text-[15px] font-semibold text-neutral-100" dir="auto">
                {text.title}
              </div>
              <div className="text-xs text-neutral-500">
                {isLoaded && shown > 0
                  ? `${shown} ${view === 'done' || view === 'rejected' || view === 'archived' ? (shown === 1 ? 'task' : 'tasks') : 'open'} · `
                  : ''}
                {text.hint}
              </div>
              {focus && (
                <div className="text-xs text-emerald-700 [[data-theme=dark]_&]:text-emerald-400">
                  Showing <bdi className="font-semibold">{focus.name}</bdi> only
                </div>
              )}
            </div>
            {circle && (
              <button
                onClick={() => openCircle(circle.id)}
                title={`Open the ${circle.name} circle`}
                className="shrink-0 rounded-md px-2 py-1 text-[12.5px] font-medium text-emerald-600 hover:bg-neutral-900 hover:text-emerald-700"
              >
                Open circle ›
              </button>
            )}
            <button
              onClick={() => setCreating(true)}
              className="shrink-0 rounded-md border border-emerald-600 bg-emerald-600 px-2.5 py-1 text-[12.5px] font-semibold text-white hover:bg-emerald-700"
            >
              + New
            </button>
          </div>
          {isLoaded && list.length > 0 && (
            <div className="mt-2.5 flex flex-wrap items-center gap-2 text-[12.5px] text-neutral-400">
              <label className="flex items-center gap-1.5">
                Group
                <select
                  value={groupBy}
                  onChange={(e) => setPref({ g: e.target.value as GroupBy })}
                  className={selCls}
                  aria-label="Group tasks by"
                >
                  <option value="date">By request date</option>
                  <option value="person">By person</option>
                  <option value="chat">By chat</option>
                  <option value="circle">By circle</option>
                </select>
              </label>
              <select
                value={sortDir}
                onChange={(e) => setPref({ s: e.target.value as SortDir })}
                className={selCls}
                aria-label="Sort by request date"
              >
                <option value="newest">Newest first</option>
                <option value="oldest">Oldest first</option>
              </select>
              {groups.length > 1 && (
                <button
                  onClick={() =>
                    saveCollapsed(collapsed.size >= groups.length ? new Set() : new Set(groups.map((g) => g.key)))
                  }
                  className="rounded-md px-2 py-1 text-xs text-neutral-400 hover:bg-neutral-900 hover:text-neutral-200"
                >
                  {collapsed.size >= groups.length ? 'Open all' : 'Close all'}
                </button>
              )}
            </div>
          )}
          {creating && (
            <div className="mt-3 flex gap-2">
              <input
                autoFocus
                dir="auto"
                value={newTitle}
                onChange={(e) => setNewTitle(e.target.value)}
                onKeyDown={(e) => {
                  if (e.key === 'Enter') createTask()
                  if (e.key === 'Escape') {
                    setCreating(false)
                    setNewTitle('')
                  }
                }}
                placeholder="What needs doing?"
                className="min-w-0 flex-1 rounded-lg border border-neutral-700 bg-neutral-900 px-3 py-1.5 text-sm outline-none focus:border-emerald-600"
              />
              <button
                onClick={createTask}
                disabled={busy || !newTitle.trim()}
                className="rounded-lg bg-emerald-600 px-3 text-sm font-medium text-white disabled:opacity-50"
              >
                Add
              </button>
              <button
                onClick={() => {
                  setCreating(false)
                  setNewTitle('')
                }}
                className="rounded-lg border border-neutral-700 px-3 text-sm text-neutral-300 hover:bg-neutral-900"
              >
                Cancel
              </button>
            </div>
          )}
        </header>
        <div className="min-h-0 flex-1 overflow-y-auto px-2.5 pb-16 pt-3 @lg:px-5">{body}</div>
      </section>

      {selectedTask != null && (
        <TaskView
          taskId={selectedTask}
          contacts={contacts}
          circles={circles}
          nameMap={nameMap}
          me={me}
          version={version}
          onClose={() => onSelectTask(null)}
          onOpenMessage={onOpenMessage}
          onChanged={onChanged}
          onDeleted={() => onSelectTask(null)}
          onToggleDone={(t) => acts.toggleDone(t)}
          onReject={(t) => {
            acts.reject(t)
            onSelectTask(null)
          }}
          onRemind={(t) => setRemind({ name: t.owner_name || 'them', jid: t.assignee_jid })}
        />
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
            onOpenChat(remindDM, text)
          }}
        />
      )}
    </div>
  )
}

function Empty({ title, hint, children }: { title: string; hint: string; children?: React.ReactNode }) {
  return (
    <div className="px-6 py-14 text-center text-neutral-400">
      <b className="mb-1 block text-[14.5px] text-neutral-200">{title}</b>
      <p className="mx-auto max-w-[300px] text-[13px]">{hint}</p>
      {children}
    </div>
  )
}

// loadCollapsed reads the closed group keys saved for one view + grouping.
function loadCollapsed(key: string): Set<string> {
  try {
    const raw = localStorage.getItem(key)
    return new Set(raw ? (JSON.parse(raw) as string[]) : [])
  } catch {
    return new Set()
  }
}
