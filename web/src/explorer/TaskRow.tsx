import type { Circle, Me, Task } from '../api'
import { CircleChipLink, leafCircleIds } from './circles/CircleLinks'
import {
  KIND_BADGE,
  KIND_LABEL,
  MAYBE_BADGE,
  RED_TEXT,
  avatarColor,
  dueText,
  initials,
  isNew,
  parseItems,
  personOf,
  requestedAt,
  shortDate,
} from './taskUtil'

// Small line icons used by the task screens.
export const Icon = {
  check: (
    <svg viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth="2.2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
      <path d="M3.5 8.5l3 3 6-7" />
    </svg>
  ),
  ban: (
    <svg viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth="1.6" aria-hidden="true">
      <circle cx="8" cy="8" r="6" />
      <path d="M3.8 3.8l8.4 8.4" />
    </svg>
  ),
  chat: (
    <svg viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth="1.6" strokeLinejoin="round" aria-hidden="true">
      <path d="M2.5 3.5h11v7.5H7l-3 2.5V11H2.5z" />
    </svg>
  ),
  bell: (
    <svg viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth="1.6" strokeLinejoin="round" aria-hidden="true">
      <path d="M4 11V7a4 4 0 018 0v4l1.2 1.3H2.8zM6.5 13.5a1.6 1.6 0 003 0" />
    </svg>
  ),
  back: (
    <svg viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth="1.8" strokeLinecap="round" aria-hidden="true">
      <path d="M10 3L5 8l5 5" />
    </svg>
  ),
  x: (
    <svg viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth="1.8" strokeLinecap="round" aria-hidden="true">
      <path d="M4 4l8 8M12 4l-8 8" />
    </svg>
  ),
  reply: (
    <svg viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth="1.6" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
      <path d="M6.5 4L2.5 8l4 4M3 8h6.5a4 4 0 014 4" />
    </svg>
  ),
  list: (
    <svg viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth="1.6" strokeLinecap="round" aria-hidden="true">
      <path d="M5.5 4.5h8M5.5 8h8M5.5 11.5h8" />
      <circle cx="2.8" cy="4.5" r=".6" fill="currentColor" />
      <circle cx="2.8" cy="8" r=".6" fill="currentColor" />
      <circle cx="2.8" cy="11.5" r=".6" fill="currentColor" />
    </svg>
  ),
}

export function Avatar({ name, size = 20 }: { name: string; size?: number }) {
  return (
    <span
      className="inline-grid shrink-0 place-items-center rounded-full font-bold text-white"
      style={{ width: size, height: size, fontSize: size * 0.45, background: avatarColor(name) }}
      aria-hidden="true"
    >
      {initials(name)}
    </span>
  )
}

// DoneCircle is the round Done button at the start of a row.
export function DoneCircle({
  done,
  small,
  onClick,
}: {
  done: boolean
  small?: boolean
  onClick: () => void
}) {
  return (
    <button
      onClick={(e) => {
        e.stopPropagation()
        onClick()
      }}
      aria-label={done ? 'Mark as not done' : 'Mark done'}
      title={done ? 'Mark as not done' : 'Done'}
      className={
        'mt-px grid shrink-0 place-items-center rounded-full border-[1.6px] p-0 transition ' +
        (small ? 'h-[17px] w-[17px] [&>svg]:h-2.5 [&>svg]:w-2.5 ' : 'h-5 w-5 [&>svg]:h-3 [&>svg]:w-3 ') +
        (done
          ? 'border-emerald-600 bg-emerald-600 text-white'
          : 'border-neutral-600 text-transparent hover:border-emerald-600 hover:text-emerald-600')
      }
    >
      {Icon.check}
    </button>
  )
}

const Dot = () => <span className="mx-[7px] text-neutral-600">·</span>

// TaskRow is one task in a list: Done circle, title, kind badge (mixed lists
// only), the first two items, one meta line, and quick actions.
export function TaskRow({
  t,
  me,
  selected,
  badge,
  hideChat,
  leaving,
  onOpen,
  onToggleDone,
  onReject,
  onRestore,
  onOpenChat,
  circles,
}: {
  t: Task
  me?: Me | null
  /** When given, the task's first circle shows as a link to the circle home. */
  circles?: Circle[]
  selected?: boolean
  badge?: boolean
  hideChat?: boolean
  leaving?: boolean
  onOpen: () => void
  onToggleDone: () => void
  onReject?: () => void
  onRestore?: () => void
  onOpenChat?: () => void
}) {
  const done = t.status === 'done'
  const p = personOf(t, me)
  const items = parseItems(t)
  const sameDM = !t.origin_chat_jid.endsWith('@g.us') && t.chat_name === p.name
  const due = done ? null : dueText(t)
  const asked = requestedAt(t)
  // The most specific circles only (a parent is implied by its sub-circle).
  const rowCircles = circles
    ? leafCircleIds(t.circle_ids || [], circles)
        .map((id) => circles.find((c) => c.id === id))
        .filter((c): c is Circle => !!c)
    : []
  return (
    <div
      className={
        'group mb-1.5 rounded-xl border bg-neutral-950 transition-[opacity,transform,border-color] duration-200 ' +
        (selected
          ? 'border-emerald-600 shadow-[inset_0_0_0_1px_var(--color-emerald-600)] '
          : 'border-neutral-800 hover:border-neutral-700 ') +
        (leaving ? '-translate-x-3 opacity-0' : '')
      }
    >
      <div
        role="button"
        tabIndex={0}
        onClick={onOpen}
        onKeyDown={(e) => {
          // Only Enter on the row itself: Enter on a button inside it (done,
          // circle chip, actions) must not also open the task.
          if (e.key === 'Enter' && e.target === e.currentTarget) onOpen()
        }}
        className="flex cursor-pointer items-start gap-2.5 p-2.5 @2xl:px-3"
      >
        <DoneCircle done={done} onClick={onToggleDone} />
        <div className="min-w-0 flex-1">
          <div className="flex items-start gap-2">
            <div
              dir="auto"
              className={
                'min-w-0 flex-1 text-start text-sm font-semibold ' +
                (done ? 'text-neutral-500 line-through' : 'text-neutral-100')
              }
            >
              {t.title}
            </div>
            {!done && t.maybe_done && (
              <span
                title="The chat may say this is finished. Open the task to say yes or no."
                className={'mt-px shrink-0 whitespace-nowrap rounded-full px-[7px] py-0.5 text-[10.5px] font-semibold ' + MAYBE_BADGE}
              >
                Maybe done
              </span>
            )}
            {badge && KIND_LABEL[t.kind] && (
              <span className={'mt-px shrink-0 whitespace-nowrap rounded-full px-[7px] py-0.5 text-[10.5px] font-semibold ' + KIND_BADGE[t.kind]}>
                {KIND_LABEL[t.kind]}
              </span>
            )}
          </div>
          {items.length > 0 && (
            <ul className="mt-1 text-[12.5px] text-neutral-400">
              {items.slice(0, 2).map((it, i) => (
                <li key={i} className="flex items-baseline gap-1.5">
                  <span className="h-1 w-1 shrink-0 -translate-y-0.5 rounded-full bg-neutral-600" />
                  <span dir="auto" className={'min-w-0 ' + (it.done ? 'line-through opacity-70' : '')}>
                    {it.text}
                  </span>
                </li>
              ))}
              {items.length > 2 && <li className="text-neutral-500">+{items.length - 2} more</li>}
            </ul>
          )}
          <div className="mt-1.5 flex flex-wrap items-center gap-x-4 gap-y-1 text-xs text-neutral-500">
            <span className="inline-flex flex-wrap items-center">
              {isNew(t) && (
                <>
                  <span className="font-semibold text-emerald-600">New</span>
                  <Dot />
                </>
              )}
              <span dir="auto" className="font-medium text-neutral-200">
                {p.word} {p.name}
              </span>
              {!hideChat && !sameDM && t.chat_name && (
                <>
                  <Dot />
                  <span dir="auto">
                    {t.origin_chat_jid.endsWith('@g.us') ? 'in ' : ''}
                    {t.chat_name}
                  </span>
                </>
              )}
            </span>
            <span className="inline-flex flex-wrap items-center">
              {asked > 0 && <span>Asked {shortDate(asked)}</span>}
              {items.length > 0 && (
                <>
                  {asked > 0 && <Dot />}
                  <span>
                    {items.length} item{items.length === 1 ? '' : 's'}
                  </span>
                </>
              )}
            </span>
            {due && (
              <span className={due.late ? 'font-semibold ' + RED_TEXT : 'text-neutral-400'}>{due.text}</span>
            )}
            {rowCircles.length > 0 && (
              <CircleChipLink
                circle={rowCircles[0]}
                suffix={rowCircles.length > 1 ? `+${rowCircles.length - 1}` : undefined}
              />
            )}
          </div>
        </div>
        <div
          className="flex shrink-0 gap-0.5 transition-opacity @2xl:opacity-0 @2xl:group-focus-within:opacity-100 @2xl:group-hover:opacity-100"
        >
          {onRestore ? (
            <RowBtn label="Bring back" title="Put it back in its list" onClick={onRestore} />
          ) : (
            <>
              {onReject && (
                <RowBtn
                  icon={Icon.ban}
                  label="Not a task"
                  title="Not a task: remove it from the list"
                  onClick={onReject}
                />
              )}
              {onOpenChat && t.origin_chat_jid && (
                <RowBtn
                  icon={Icon.chat}
                  label="Open chat"
                  title="Open the chat at this message"
                  onClick={onOpenChat}
                />
              )}
            </>
          )}
        </div>
      </div>
    </div>
  )
}

function RowBtn({
  icon,
  label,
  title,
  onClick,
}: {
  icon?: React.ReactNode
  label: string
  title: string
  onClick: () => void
}) {
  return (
    <button
      onClick={(e) => {
        e.stopPropagation()
        onClick()
      }}
      title={title}
      aria-label={label}
      className="inline-flex items-center gap-1 whitespace-nowrap rounded-md px-[7px] py-1 text-xs text-neutral-400 hover:bg-neutral-900 hover:text-neutral-100 [&>svg]:h-3.5 [&>svg]:w-3.5"
    >
      {icon}
      <span className={icon ? 'hidden @2xl:inline' : ''}>{label}</span>
    </button>
  )
}

// Toast is the small bar at the bottom with an Undo button.
export function Toast({ msg, onUndo }: { msg: string; onUndo?: () => void }) {
  return (
    <div
      role="status"
      className="absolute bottom-4 left-1/2 z-30 flex -translate-x-1/2 items-center gap-3.5 whitespace-nowrap rounded-lg bg-[#111b21] py-2 pl-3.5 pr-3 text-[13px] text-[#e9edef] shadow-[0_6px_20px_rgba(0,0,0,.3)] [[data-theme=dark]_&]:bg-[#e9edef] [[data-theme=dark]_&]:text-[#111b21]"
    >
      {msg}
      {onUndo && (
        <button
          onClick={onUndo}
          className="font-bold text-[#25d366] [[data-theme=dark]_&]:text-[#008069]"
        >
          Undo
        </button>
      )}
    </div>
  )
}
