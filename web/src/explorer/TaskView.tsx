import { useEffect, useMemo, useState } from 'react'
import {
  api,
  type Circle,
  type Contact,
  type MaybeDone,
  type Me,
  type Task,
  type TaskDetail,
  type TaskMessageLink,
  type TaskStatus,
} from '../api'
import { clockTime, jidUser, mediaURL } from './format'
import { Avatar, DoneCircle, Icon, Toast } from './TaskRow'
import {
  KIND_BADGE,
  KIND_LABEL,
  RED_TEXT,
  dueText,
  isMine,
  itemMessages,
  parseItems,
  requestedAt,
  toggleItemInDesc,
  shortDate,
} from './taskUtil'

// Roles shown as "Where it came from". Other roles are listed below it.
const SOURCE_ROLES = new Set(['origin', 'evidence', 'related'])
const OTHER_LABEL: Record<string, string> = {
  completion: 'Finished here',
  comment: 'Comment',
  attachment: 'Attachment',
}

function toDateInput(ts: number): string {
  if (!ts) return ''
  const d = new Date(ts * 1000)
  return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`
}

// TaskView is the task detail side panel: who, status, due, the items as a
// checklist, and the messages it came from as chat bubbles.
export function TaskView({
  taskId,
  contacts,
  circles,
  nameMap,
  me,
  version,
  onClose,
  onOpenMessage,
  onChanged,
  onDeleted,
  onToggleDone,
  onReject,
  onRemind,
}: {
  taskId: number
  contacts: Contact[]
  circles: Circle[]
  nameMap: Map<string, string>
  me: Me | null
  version: number
  onClose: () => void
  onOpenMessage: (chatJid: string, messageId: string, ts: number) => void
  onChanged: () => void
  onDeleted: () => void
  onToggleDone: (t: Task) => void
  onReject: (t: Task) => void
  onRemind: (t: Task) => void
}) {
  const [detail, setDetail] = useState<TaskDetail | null>(null)
  const [failed, setFailed] = useState(false)
  const [titleDraft, setTitleDraft] = useState('')
  const [editingTitle, setEditingTitle] = useState(false)
  const [assigning, setAssigning] = useState(false)
  const [addingCircle, setAddingCircle] = useState(false)

  function reload() {
    return api
      .getTask(taskId)
      .then((d) => {
        setDetail(d)
        setFailed(false)
      })
      .catch(() => setFailed(true))
  }
  useEffect(() => {
    reload()
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [taskId, version])

  const task = detail?.task && detail.task.id === taskId ? detail.task : null
  const msgs = useMemo(() => detail?.messages || [], [detail])
  const sources = useMemo(() => {
    const seen = new Set<string>()
    return msgs
      .filter((m) => SOURCE_ROLES.has(m.role))
      .sort((a, b) => (a.timestamp || 0) - (b.timestamp || 0))
      .filter((m) => {
        const k = m.chat_jid + '|' + m.message_id
        if (seen.has(k)) return false
        seen.add(k)
        return true
      })
  }, [msgs])
  const others = msgs.filter((m) => !SOURCE_ROLES.has(m.role))

  // safe runs a write, then reloads. A failed write shows a small error.
  const [err, setErr] = useState('')
  useEffect(() => {
    if (!err) return
    const id = window.setTimeout(() => setErr(''), 6000)
    return () => window.clearTimeout(id)
  }, [err])
  async function safe(fn: () => Promise<unknown>, after?: () => void) {
    try {
      await fn()
      after?.()
    } catch (e) {
      setErr('Could not save: ' + (e as Error).message)
    }
    await reload()
    onChanged()
  }
  const patch = (body: Parameters<typeof api.updateTask>[1]) => safe(() => api.updateTask(taskId, body))

  // toggleItem reads the task again first, so an item the scanner just added
  // is not lost when the description is written back.
  const toggleItem = (it: ReturnType<typeof parseItems>[number], i: number) =>
    safe(async () => {
      const fresh = await api.getTask(taskId)
      const desc = fresh.task.description
      await api.updateTask(taskId, { description: toggleItemInDesc(desc, it, i, !it.done) })
    })

  const shell = (body: React.ReactNode) => (
    <aside
      aria-label="Task details"
      className="absolute inset-0 z-20 flex min-h-0 flex-col bg-neutral-950 @3xl:relative @3xl:w-[400px] @3xl:shrink-0 @3xl:border-s @3xl:border-neutral-800"
    >
      {body}
      {err && <Toast msg={err} />}
    </aside>
  )

  if (!task) {
    return shell(
      <div className="flex flex-1 flex-col items-center justify-center gap-2 text-sm text-neutral-500">
        {failed ? 'Could not load this task.' : 'Loading…'}
        <button onClick={onClose} className="text-xs text-emerald-600 hover:underline">
          Back to the list
        </button>
      </div>,
    )
  }

  const done = task.status === 'done'
  const items = parseItems(task)
  const itemMsg = itemMessages(items, msgs)
  const doneCount = items.filter((i) => i.done).length
  const due = dueText(task)
  const ownerName = isMine(task.assignee_jid, me)
    ? 'Me'
    : task.owner_name || (task.assignee_jid ? nameMap.get(task.assignee_jid) || '+' + jidUser(task.assignee_jid) : '')
  const askerName = isMine(task.creator_jid, me) ? 'Me' : task.requester_name || 'Unknown'
  const taskCircles = circles.filter((c) => (task.circle_ids || []).includes(c.id))
  const isGroup = task.origin_chat_jid.endsWith('@g.us')

  const pickCls =
    'inline-flex max-w-full items-center gap-1.5 rounded-md border border-neutral-800 bg-neutral-900 px-2 py-[3px] text-[13px] text-neutral-200 hover:border-neutral-700 outline-none'

  return shell(
    <>
      <div className="flex items-start gap-2 border-b border-neutral-800 px-4 py-3">
        <button
          onClick={onClose}
          aria-label="Back to the list"
          className="rounded-md p-1 text-neutral-400 hover:bg-neutral-900 @3xl:hidden [&>svg]:h-4 [&>svg]:w-4"
        >
          {Icon.back}
        </button>
        <div className="min-w-0 flex-1">
          {editingTitle ? (
            <input
              autoFocus
              dir="auto"
              value={titleDraft}
              onChange={(e) => setTitleDraft(e.target.value)}
              onBlur={() => {
                setEditingTitle(false)
                if (titleDraft.trim() && titleDraft !== task.title) patch({ title: titleDraft.trim() })
              }}
              onKeyDown={(e) => {
                if (e.key === 'Enter') (e.target as HTMLInputElement).blur()
                if (e.key === 'Escape') setEditingTitle(false)
              }}
              className="w-full rounded-md border border-neutral-700 bg-neutral-900 px-2 py-1 text-[15.5px] font-semibold outline-none"
            />
          ) : (
            <button
              onClick={() => {
                setTitleDraft(task.title)
                setEditingTitle(true)
              }}
              dir="auto"
              title="Edit the title"
              className={'block w-full text-start text-[15.5px] font-semibold ' + (done ? 'text-neutral-500 line-through' : 'text-neutral-100')}
            >
              {task.title}
            </button>
          )}
          <div className="mt-1.5 flex flex-wrap items-center gap-1.5">
            {KIND_LABEL[task.kind] && (
              <span className={'rounded-full px-[7px] py-0.5 text-[10.5px] font-semibold ' + KIND_BADGE[task.kind]}>
                {KIND_LABEL[task.kind]}
              </span>
            )}
            <span dir="auto" className="text-xs text-neutral-500">
              {task.chat_name ? (isGroup ? 'in ' : '') + task.chat_name + ' · ' : ''}
              Asked {shortDate(requestedAt(task))}
            </span>
          </div>
        </div>
        <button
          onClick={onClose}
          aria-label="Close"
          title="Close"
          className="hidden rounded-md p-1 text-neutral-400 hover:bg-neutral-900 @3xl:block [&>svg]:h-4 [&>svg]:w-4"
        >
          {Icon.x}
        </button>
      </div>

      <div className="min-h-0 flex-1 overflow-y-auto px-4 pb-4 pt-1">
        {!done && task.maybe_done && (
          <MaybeDoneBox
            md={task.maybe_done}
            onSee={() => onOpenMessage(task.maybe_done!.chat_jid, task.maybe_done!.message_id, task.maybe_done!.ts)}
            onYes={() => safe(() => api.settleMaybeDone(taskId, 'confirm'))}
            onNo={() => safe(() => api.settleMaybeDone(taskId, 'dismiss'))}
          />
        )}
        <div className="mt-3.5 grid grid-cols-[96px_1fr] items-center gap-x-2.5 gap-y-1.5 text-[13px]">
          <span className="text-neutral-400">Who does it</span>
          <span className="relative">
            <button onClick={() => setAssigning((a) => !a)} className={pickCls}>
              {ownerName ? (
                <>
                  <Avatar name={ownerName} />
                  <span dir="auto" className="truncate">{ownerName}</span>
                </>
              ) : (
                'Nobody yet'
              )}{' '}
              ▾
            </button>
            {assigning && (
              <PersonPicker
                contacts={contacts}
                nameMap={nameMap}
                me={me}
                onPick={async (jid) => {
                  setAssigning(false)
                  await patch({ assignee_jid: jid })
                }}
                onClose={() => setAssigning(false)}
              />
            )}
          </span>
          <span className="text-neutral-400">Asked by</span>
          <span className="inline-flex min-w-0 items-center gap-1.5 text-neutral-200">
            <Avatar name={askerName} />
            <span dir="auto" className="truncate">{askerName}</span>
          </span>
          <span className="text-neutral-400">Status</span>
          <span>
            <select
              value={task.status === 'in_progress' ? 'open' : task.status}
              onChange={(e) => patch({ status: e.target.value as TaskStatus })}
              className={pickCls}
              aria-label="Status"
            >
              <option value="open">Open</option>
              <option value="done">Done</option>
              {task.status === 'cancelled' && <option value="cancelled">Cancelled</option>}
            </select>
          </span>
          <span className="text-neutral-400">Due</span>
          <span className="flex items-center gap-2">
            <input
              type="date"
              value={toDateInput(task.due_at)}
              onChange={(e) => {
                const v = e.target.value
                patch({ due_at: v ? Math.floor(new Date(v + 'T12:00').getTime() / 1000) : 0 })
              }}
              className={pickCls + (due?.late && !done ? ' ' + RED_TEXT : '')}
              aria-label="Due date"
            />
            {due?.late && !done && <span className={'text-xs ' + RED_TEXT}>{due.text.split('· ')[1]}</span>}
          </span>
          <span className="text-neutral-400">Priority</span>
          <span>
            <select
              value={task.priority || 'normal'}
              onChange={(e) => patch({ priority: e.target.value })}
              className={pickCls}
              aria-label="Priority"
            >
              <option value="low">Low</option>
              <option value="normal">Normal</option>
              <option value="high">High</option>
            </select>
          </span>
          <span className="self-start pt-0.5 text-neutral-400">Circles</span>
          <span className="flex flex-wrap items-center gap-1.5">
            {taskCircles.map((c) => (
              <span
                key={c.id}
                className="inline-flex items-center gap-1 rounded-full px-2 py-0.5 text-xs"
                style={{ backgroundColor: (c.color || '#64748b') + '26', color: c.color || undefined }}
              >
                <span dir="auto">{c.name}</span>
                <button
                  onClick={() => safe(() => api.removeTaskCircle(taskId, c.id))}
                  aria-label={'Remove from ' + c.name}
                  className="opacity-70 hover:opacity-100"
                >
                  ✕
                </button>
              </span>
            ))}
            <span className="relative">
              <button
                onClick={() => setAddingCircle((a) => !a)}
                className="rounded-full border border-neutral-700 px-2 py-0.5 text-xs text-neutral-400 hover:bg-neutral-900"
              >
                + Circle
              </button>
              {addingCircle && (
                <div className="absolute left-0 top-7 z-20 max-h-56 w-48 overflow-y-auto rounded-lg border border-neutral-700 bg-neutral-950 p-1 shadow-xl">
                  {circles
                    .filter((c) => !(task.circle_ids || []).includes(c.id))
                    .map((c) => (
                      <button
                        key={c.id}
                        onClick={() => {
                          setAddingCircle(false)
                          void safe(() => api.addTaskCircle(taskId, c.id))
                        }}
                        className="flex w-full items-center gap-2 rounded-md px-2 py-1 text-left text-sm hover:bg-neutral-900"
                      >
                        <span className="h-2.5 w-2.5 rounded-full" style={{ backgroundColor: c.color || '#64748b' }} />
                        <span dir="auto" className="truncate">{c.name}</span>
                      </button>
                    ))}
                </div>
              )}
            </span>
          </span>
        </div>

        {items.length > 0 && (
          <section className="mt-3.5">
            <h5 className="mb-1.5 text-[11.5px] font-semibold text-neutral-500">
              Items · {doneCount} of {items.length} done
            </h5>
            {items.map((it, i) => {
              const m = itemMsg[i]
              return (
                <div key={i} className="flex items-start gap-2 border-b border-neutral-800 py-1.5 text-[13px] last:border-b-0">
                  <DoneCircle
                    small
                    done={it.done}
                    onClick={() => toggleItem(it, i)}
                  />
                  <span dir="auto" className={'flex-1 text-start ' + (it.done ? 'text-neutral-500 line-through' : 'text-neutral-100')}>
                    {it.text}
                  </span>
                  {m && (
                    <button
                      onClick={() => onOpenMessage(m.chat_jid, m.message_id, m.timestamp || 0)}
                      title="Show the message this came from"
                      className="whitespace-nowrap text-[11.5px] text-emerald-600 hover:underline"
                    >
                      See message
                    </button>
                  )}
                </div>
              )
            })}
          </section>
        )}

        {(sources.length > 0 || task.evidence) && (
          <section className="mt-3.5">
            <h5 className="mb-1.5 text-[11.5px] font-semibold text-neutral-500">Where it came from</h5>
            <div className="flex flex-col gap-2 rounded-[10px] bg-wa-wallpaper p-2.5">
              {sources.length > 0
                ? sources.map((m) => (
                    <Bubble
                      key={m.chat_jid + m.message_id}
                      m={m}
                      nameMap={nameMap}
                      showChat={m.chat_jid !== task.origin_chat_jid}
                      onOpen={() => onOpenMessage(m.chat_jid, m.message_id, m.timestamp || 0)}
                    />
                  ))
                : (
                    <div dir="auto" className="max-w-[90%] self-start rounded-[7.5px] bg-wa-bubble-in px-2.5 py-1.5 text-[13px] text-neutral-100 shadow-[0_1px_.5px_rgba(11,20,26,.13)]">
                      {task.evidence}
                    </div>
                  )}
            </div>
          </section>
        )}

        {others.length > 0 && (
          <section className="mt-3.5">
            <h5 className="mb-1.5 text-[11.5px] font-semibold text-neutral-500">Other linked messages</h5>
            {others.map((m) => (
              <div key={m.role + m.chat_jid + m.message_id} className="group flex items-start gap-2 border-b border-neutral-800 py-1.5 text-[13px] last:border-b-0">
                <button
                  onClick={() => onOpenMessage(m.chat_jid, m.message_id, m.timestamp || 0)}
                  className="min-w-0 flex-1 text-start"
                >
                  <span className="text-[11px] text-neutral-500">{OTHER_LABEL[m.role] || m.role}</span>
                  <div dir="auto" className="line-clamp-2 text-neutral-200">
                    {m.content || (m.media_type ? 'Media: ' + m.media_type : 'Whole chat')}
                  </div>
                </button>
                <button
                  onClick={() =>
                    safe(() =>
                      api.unlinkTaskMessage(taskId, { chat_jid: m.chat_jid, message_id: m.message_id, role: m.role }),
                    )
                  }
                  className="text-xs text-neutral-500 opacity-0 hover:text-red-500 group-hover:opacity-100"
                  title="Unlink this message"
                >
                  Unlink
                </button>
              </div>
            ))}
          </section>
        )}
        <div className="mt-6 text-end">
          <button
            onClick={async () => {
              if (!confirm(`Delete the task "${task.title}" for good? This cannot be undone.`)) return
              try {
                await api.deleteTask(taskId)
              } catch (e) {
                setErr('Could not delete: ' + (e as Error).message)
                return
              }
              onChanged()
              onDeleted()
            }}
            className="text-xs text-neutral-500 hover:text-neutral-200 hover:underline"
          >
            Delete this task
          </button>
        </div>
      </div>

      <div className="flex flex-wrap items-center gap-1.5 border-t border-neutral-800 px-4 py-2.5">
        <button
          onClick={() => onToggleDone(task)}
          className="inline-flex items-center gap-1.5 rounded-md border border-emerald-600 bg-emerald-600 px-2.5 py-1 text-[12.5px] font-semibold text-white hover:bg-emerald-700 [&>svg]:h-3.5 [&>svg]:w-3.5"
        >
          {Icon.check}
          {done ? 'Not done' : 'Done'}
        </button>
        {task.kind === 'on_me' || !task.assignee_jid || isMine(task.assignee_jid, me) ? (
          task.origin_chat_jid && (
            <button
              onClick={() => onOpenMessage(task.origin_chat_jid, task.origin_message_id, requestedAt(task))}
              title="Open the chat where this was asked"
              className={footBtn}
            >
              {Icon.reply}
              Reply in chat
            </button>
          )
        ) : (
          <button onClick={() => onRemind(task)} className={footBtn} title="Write a reminder. You send it yourself.">
            {Icon.bell}
            <span dir="auto">Remind {(task.owner_name || '').split(' ')[0]}</span>
          </button>
        )}
        <span className="flex-1" />
        {task.review_status !== 'rejected' && (
          <button onClick={() => onReject(task)} className={footBtn + ' border-transparent'}>
            {Icon.ban}
            Not a task
          </button>
        )}
      </div>
    </>,
  )
}

const footBtn =
  'inline-flex items-center gap-1.5 whitespace-nowrap rounded-md border border-neutral-700 px-2.5 py-1 text-[12.5px] text-neutral-200 hover:bg-neutral-900 [&>svg]:h-3.5 [&>svg]:w-3.5'

function Bubble({
  m,
  nameMap,
  showChat,
  onOpen,
}: {
  m: TaskMessageLink
  nameMap: Map<string, string>
  showChat: boolean
  onOpen: () => void
}) {
  const who = m.is_from_me
    ? ''
    : (m.sender && nameMap.get(m.sender)) || m.sender_name || m.push_name || (m.sender ? '+' + jidUser(m.sender) : '')
  const url = mediaURL(m.media_path)
  const ts = m.timestamp || 0
  return (
    <div
      className={
        'max-w-[90%] rounded-[7.5px] px-2.5 pb-1 pt-1.5 text-[13px] text-neutral-100 shadow-[0_1px_.5px_rgba(11,20,26,.13)] ' +
        (m.is_from_me ? 'self-end bg-wa-bubble-out' : 'self-start bg-wa-bubble-in')
      }
    >
      {who && (
        <div dir="auto" className="text-[11.5px] font-semibold text-emerald-600">
          {who}
        </div>
      )}
      {m.media_type === 'image' && url ? <img src={url} alt="" className="mb-1 max-h-40 rounded" /> : null}
      {m.media_type && m.media_type !== 'image' && !m.content && (
        <div className="text-neutral-400">Media: {m.media_type}</div>
      )}
      {m.content && (
        <div dir="auto" className="whitespace-pre-wrap break-words">
          {m.content}
        </div>
      )}
      <div className="mt-0.5 flex justify-between gap-2.5 text-[10.5px] text-neutral-500">
        {m.message_id ? (
          <button onClick={onOpen} className="text-emerald-600 hover:underline" title="Open this message in the chat">
            Open in chat
          </button>
        ) : (
          <span />
        )}
        <span>
          {showChat ? 'other chat · ' : ''}
          {ts ? shortDate(ts) + ', ' + clockTime(ts) : ''}
        </span>
      </div>
    </div>
  )
}

function PersonPicker({
  contacts,
  nameMap,
  me,
  onPick,
  onClose,
}: {
  contacts: Contact[]
  nameMap: Map<string, string>
  me: Me | null
  onPick: (jid: string) => void
  onClose: () => void
}) {
  const [q, setQ] = useState('')
  const rows = useMemo(() => {
    const needle = q.trim().toLowerCase()
    if (!needle) return []
    return contacts
      .map((c) => ({ jid: c.jid, label: nameMap.get(c.jid) || c.name || c.push_name || '+' + (c.phone || jidUser(c.jid)) }))
      .filter((r) => r.label.toLowerCase().includes(needle))
      .slice(0, 30)
  }, [q, contacts, nameMap])
  return (
    <>
      <div className="fixed inset-0 z-30" onClick={onClose} />
      <div className="absolute left-0 top-8 z-40 w-60 rounded-lg border border-neutral-700 bg-neutral-950 p-2 shadow-xl">
        <input
          autoFocus
          value={q}
          onChange={(e) => setQ(e.target.value)}
          placeholder="Search people"
          className="mb-2 w-full rounded-md border border-neutral-700 bg-neutral-900 px-2 py-1 text-sm outline-none"
        />
        {me?.own_jid && (
          <button
            onClick={() => onPick(me.own_jid)}
            className="mb-1 w-full rounded-md px-2 py-1 text-left text-sm text-neutral-200 hover:bg-neutral-900"
          >
            Me
          </button>
        )}
        <button
          onClick={() => onPick('')}
          className="mb-1 w-full rounded-md px-2 py-1 text-left text-xs text-neutral-500 hover:bg-neutral-900"
        >
          Nobody
        </button>
        <div className="max-h-48 overflow-y-auto">
          {rows.map((r) => (
            <button
              key={r.jid}
              onClick={() => onPick(r.jid)}
              dir="auto"
              className="block w-full truncate rounded-md px-2 py-1 text-start text-sm hover:bg-neutral-900"
            >
              {r.label}
            </button>
          ))}
        </div>
      </div>
    </>
  )
}

// evidenceText is the proof's words, without the "[image:path]" marker.
function evidenceText(s: string): string {
  return s
    .split('\n')
    .map((l) => l.replace(/^\[image:[^\]]*\]\s*/, '').trim())
    .filter(Boolean)
    .join(' ')
}

// MaybeDoneBox: the chat may say the task is finished, but the check was not
// sure. One click settles it: Yes closes the task, No removes the mark.
function MaybeDoneBox({
  md,
  onSee,
  onYes,
  onNo,
}: {
  md: MaybeDone
  onSee: () => void
  onYes: () => Promise<void>
  onNo: () => Promise<void>
}) {
  const [busy, setBusy] = useState(false)
  const run = async (fn: () => Promise<void>) => {
    if (busy) return
    setBusy(true)
    try {
      await fn()
    } finally {
      setBusy(false)
    }
  }
  const who = md.is_from_me ? 'You' : md.sender_name || 'Someone'
  const when = md.ts ? shortDate(md.ts) + ' ' + clockTime(md.ts) : ''
  const words = evidenceText(md.evidence)
  return (
    <section
      aria-label="Maybe done"
      className="mt-3.5 rounded-[10px] border border-sky-600/40 bg-[rgba(14,165,233,.08)] p-3 text-[13px]"
    >
      <h5 className="text-[12.5px] font-semibold text-sky-700 [[data-theme=dark]_&]:text-sky-300">Maybe done</h5>
      <p className="mt-1 text-neutral-300">
        <span dir="auto" className="font-medium text-neutral-100">{who}</span>
        {when && <span className="text-neutral-500">, {when}</span>}
        {words && ':'}
      </p>
      {words && (
        <p dir="auto" className="mt-1 line-clamp-4 text-start text-neutral-200">
          {words}
        </p>
      )}
      <div className="mt-2.5 flex flex-wrap items-center gap-2">
        <button
          disabled={busy}
          onClick={() => run(onYes)}
          className="rounded-md bg-emerald-600 px-2.5 py-1 text-[12.5px] font-semibold text-white hover:bg-emerald-700 disabled:opacity-60"
        >
          Yes, it's done
        </button>
        <button
          disabled={busy}
          onClick={() => run(onNo)}
          className="rounded-md border border-neutral-700 px-2.5 py-1 text-[12.5px] text-neutral-200 hover:bg-neutral-900 disabled:opacity-60"
        >
          No
        </button>
        <button onClick={onSee} className="ms-auto text-[12px] text-emerald-600 hover:underline">
          See message
        </button>
      </div>
    </section>
  )
}
