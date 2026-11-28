import { useCallback, useState } from 'react'
import { api, type Chat, type Circle, type Contact, type Me, type Task } from '../api'
import { usePoll } from '../hooks/usePoll'
import { useTaskActions } from '../hooks/useTaskActions'
import { RemindDraft } from './RemindDraft'
import { Icon, TaskRow, Toast } from './TaskRow'
import { TaskView } from './TaskView'
import { dmFor, isOpen, requestedAt } from './taskUtil'

// One shared empty list, so the actions hook does not see a new list on
// every render while loading.
const EMPTY: Task[] = []

// ChatTasksPanel is the side panel behind the "Tasks N" pill in a chat
// header. It lists the tasks made in this chat and the tasks from other
// chats with a message linked here, with the same rows and actions as the
// Tasks page.
export function ChatTasksPanel({
  jid,
  title,
  version,
  chats,
  contacts,
  circles,
  nameMap,
  me,
  onClose,
  onChanged,
  onOpenChat,
  onOpenMessage,
}: {
  jid: string
  title: string
  version: number
  chats: Chat[]
  contacts: Contact[]
  circles: Circle[]
  nameMap: Map<string, string>
  me: Me | null
  onClose: () => void
  onChanged: () => void
  onOpenChat: (jid: string, draft?: string) => void
  onOpenMessage: (chatJid: string, messageId: string, ts: number) => void
}) {
  const [tasks, setTasks] = useState<Task[] | null>(null)
  const [tab, setTab] = useState<'open' | 'done'>('open')
  const [detail, setDetail] = useState<number | null>(null)
  const [remind, setRemind] = useState<{ name: string; jid: string } | null>(null)
  const [creating, setCreating] = useState(false)
  const [newTitle, setNewTitle] = useState('')

  const load = useCallback(() => {
    return api
      .tasks({ chat: jid })
      .then((t) => setTasks(t || []))
      .catch(() => setTasks([]))
  }, [jid])
  usePoll(load, 60_000, [load, version])

  const changed = () => {
    void load()
    onChanged()
  }
  const acts = useTaskActions(tasks || EMPTY, changed)
  const live = acts.view.filter((t) => t.review_status !== 'rejected' || acts.linger.has(t.id))
  const inTab = (t: Task) => acts.linger.has(t.id) || (tab === 'open' ? isOpen(t) : t.status === 'done')
  const byDate = (a: Task, b: Task) => requestedAt(b) - requestedAt(a)
  // A DM counts in both its phone and LID forms: compare the user part too.
  const user = (j: string) => j.split('@')[0]
  const madeHere = (t: Task) => t.origin_chat_jid === jid || user(t.origin_chat_jid) === user(jid)
  const made = live.filter((t) => madeHere(t) && inTab(t)).sort(byDate)
  const linked = live.filter((t) => !madeHere(t) && inTab(t)).sort(byDate)
  const openN = live.filter((t) => isOpen(t) && t.review_status !== 'rejected').length

  const remindTasks = remind
    ? live.filter((t) => isOpen(t) && t.kind !== 'on_me' && t.assignee_jid === remind.jid)
    : []
  const remindDM = remind ? dmFor(remind.jid, contacts, chats) : ''

  async function create() {
    if (!newTitle.trim()) return
    try {
      const t = await api.createTask({ title: newTitle.trim(), origin_chat_jid: jid })
      setNewTitle('')
      setCreating(false)
      changed()
      setDetail(t.id)
    } catch (e) {
      acts.setToast({ msg: 'Could not add the task: ' + (e as Error).message })
    }
  }

  // Closed groups in this panel (kept while the app is open).
  const [closedSections, setClosedSections] = useState<Set<string>>(new Set())
  const toggleSection = (label: string) =>
    setClosedSections((prev) => {
      const next = new Set(prev)
      if (next.has(label)) next.delete(label)
      else next.add(label)
      return next
    })

  const section = (label: string, list: Task[], showChat: boolean) =>
    list.length > 0 && (
      <section>
        <div className="mb-1.5 mt-3.5 flex items-center gap-2 text-xs text-neutral-400 first:mt-0.5">
          <button
            onClick={() => toggleSection(label)}
            aria-expanded={!closedSections.has(label)}
            title={closedSections.has(label) ? 'Open this group' : 'Close this group'}
            className="flex items-center gap-2 rounded-md py-0.5 pr-1 text-left hover:text-neutral-200"
          >
            <span aria-hidden className={'inline-block w-3 text-[10px] transition-transform ' + (closedSections.has(label) ? '' : 'rotate-90')}>
              ▶
            </span>
            <b className="text-[13px] text-neutral-200">{label}</b>
            <span>{list.length}</span>
          </button>
        </div>
        {!closedSections.has(label) && list.map((t) => (
          <TaskRow
            key={t.id}
            t={t}
            me={me}
            badge
            hideChat={!showChat}
            circles={circles}
            selected={detail === t.id}
            leaving={acts.leaving.has(t.id)}
            onOpen={() => setDetail(t.id)}
            onToggleDone={() => acts.toggleDone(t)}
            onReject={() => acts.reject(t)}
            onOpenChat={() => onOpenMessage(t.origin_chat_jid, t.origin_message_id, t.requested_at || 0)}
          />
        ))}
      </section>
    )

  return (
    <aside
      aria-label="Tasks of this chat"
      className="@container absolute inset-y-0 end-0 z-20 flex min-h-0 w-full flex-col border-s sm:max-w-[380px] border-neutral-800 bg-neutral-950 shadow-[0_0_24px_rgba(0,0,0,.18)] @[880px]/chat:relative @[880px]/chat:w-[340px] @[880px]/chat:shrink-0 @[880px]/chat:shadow-none"
    >
      <div className="flex items-start gap-2 border-b border-neutral-800 px-4 py-3">
        <button
          onClick={onClose}
          aria-label="Back to the chat"
          className="rounded-md p-1 text-neutral-400 hover:bg-neutral-900 sm:hidden [&>svg]:h-4 [&>svg]:w-4"
        >
          {Icon.back}
        </button>
        <div className="min-w-0 flex-1">
          <div className="text-[15px] font-semibold text-neutral-100">Tasks of this chat</div>
          <div className="truncate text-xs text-neutral-500">
            <bdi>{title}</bdi> · made here or linked here
          </div>
        </div>
        <button
          onClick={onClose}
          aria-label="Close"
          className="hidden rounded-md p-1 text-neutral-400 hover:bg-neutral-900 sm:block [&>svg]:h-4 [&>svg]:w-4"
        >
          {Icon.x}
        </button>
      </div>
      <div className="flex items-center gap-1.5 border-b border-neutral-800 px-3 py-2">
        {(['open', 'done'] as const).map((k) => (
          <button
            key={k}
            onClick={() => setTab(k)}
            aria-pressed={tab === k}
            className={
              'rounded-full px-2.5 py-1 text-xs ' +
              (tab === k ? 'bg-emerald-600 font-semibold text-white' : 'bg-neutral-800 text-neutral-300')
            }
          >
            {k === 'open' ? `Open ${openN}` : 'Done'}
          </button>
        ))}
        <span className="flex-1" />
        <button
          onClick={() => setCreating(true)}
          className="rounded-md border border-neutral-700 px-2 py-0.5 text-xs text-neutral-200 hover:bg-neutral-900"
        >
          + New task
        </button>
      </div>
      {creating && (
        <div className="flex gap-2 border-b border-neutral-800 px-3 py-2">
          <input
            autoFocus
            dir="auto"
            value={newTitle}
            onChange={(e) => setNewTitle(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === 'Enter') create()
              if (e.key === 'Escape') setCreating(false)
            }}
            placeholder="What needs doing?"
            className="min-w-0 flex-1 rounded-md border border-neutral-700 bg-neutral-900 px-2 py-1 text-sm outline-none focus:border-emerald-600"
          />
          <button onClick={create} className="rounded-md bg-emerald-600 px-2.5 text-xs font-semibold text-white">
            Add
          </button>
        </div>
      )}
      <div className="min-h-0 flex-1 overflow-y-auto px-3 pb-10 pt-2.5">
        {tasks === null ? (
          <div className="py-10 text-center text-sm text-neutral-500">Loading…</div>
        ) : made.length === 0 && linked.length === 0 ? (
          <div className="px-6 py-12 text-center text-neutral-400">
            <b className="mb-1 block text-[14.5px] text-neutral-200">
              {tab === 'open' ? 'No open tasks from this chat.' : 'Nothing done yet.'}
            </b>
            <p className="mx-auto max-w-[300px] text-[13px]">
              When someone asks for something here, it shows up on its own.
            </p>
          </div>
        ) : (
          <>
            {section('Made in this chat', made, false)}
            {section('Linked here', linked, true)}
          </>
        )}
      </div>

      {detail != null && (
        <TaskView
          taskId={detail}
          contacts={contacts}
          circles={circles}
          nameMap={nameMap}
          me={me}
          version={version}
          onClose={() => setDetail(null)}
          onOpenMessage={onOpenMessage}
          onChanged={changed}
          onDeleted={() => setDetail(null)}
          onToggleDone={(t) => acts.toggleDone(t)}
          onReject={(t) => {
            acts.reject(t)
            setDetail(null)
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
    </aside>
  )
}
