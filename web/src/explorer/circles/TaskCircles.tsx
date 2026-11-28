import { useRef, useState } from 'react'
import type { Circle, Task, TaskCircleLink } from '../../api'
import { CircleChipLink, leafCircleIds } from './CircleLinks'
import { CircleTree } from './CircleTree'

// Why a task sits in a circle, in words for the chip tooltip.
const SOURCE_TEXT: Record<string, string> = {
  chat: 'From a group in this circle',
  person: 'From the chat of a person in this circle',
  ai: 'Chosen by AI',
  manual: 'Pinned by you',
  legacy: 'Old rule (every circle of the person)',
}

// How many chips show before "+N more".
const SHOWN = 5

// taskLinks returns the task's circle links. An old server sends only
// circle_ids: those count as not pinned by hand.
export function taskLinks(t: Task): TaskCircleLink[] {
  if (t.circle_links && t.circle_links.length) return t.circle_links
  return (t.circle_ids || []).map((id) => ({ circle_id: id, source: '' }))
}

// TaskCircles shows the circles of a task as links to the circle home, an
// "×" to unpin a circle you pinned by hand, and "Pin to circle" (the shared
// circle tree: a tick pins, a second click unpins). Circles that came from
// the chat or the AI cannot be unpinned here (they come back on the next
// recompute), so they show greyed in the picker.
export function TaskCircles({
  task,
  circles,
  busy,
  onPin,
  onUnpin,
  onOpenCircle,
}: {
  task: Task
  circles: Circle[]
  busy: Set<number>
  onPin: (circleId: number) => void
  onUnpin: (circleId: number) => void
  /** Runs before a circle opens (close the panel, for example). */
  onOpenCircle?: () => void
}) {
  const [picking, setPicking] = useState(false)
  const [showAll, setShowAll] = useState(false)
  const btnRef = useRef<HTMLButtonElement>(null)
  const byId = new Map(circles.map((c) => [c.id, c]))
  const all = taskLinks(task).filter((l) => byId.has(l.circle_id))
  // Show the most specific circles (a parent is implied by its sub-circle),
  // but always a circle you pinned by hand, so you can unpin it.
  const leaves = new Set(leafCircleIds(all.map((l) => l.circle_id), circles))
  const links = all.filter((l) => l.source === 'manual' || leaves.has(l.circle_id))
  const shown = showAll ? links : links.slice(0, SHOWN)

  const checked = new Set(all.map((l) => l.circle_id))
  const disabled = new Map<number, string>()
  for (const l of all) {
    if (l.source !== 'manual') disabled.set(l.circle_id, (SOURCE_TEXT[l.source] || 'Linked') + '. Not pinned by you.')
  }
  const close = () => {
    setPicking(false)
    btnRef.current?.focus()
  }

  return (
    <span className="flex flex-wrap items-center gap-1.5">
      {shown.map((l) => {
        const c = byId.get(l.circle_id)!
        const manual = l.source === 'manual'
        return (
          <span key={c.id} className="inline-flex items-center gap-0.5">
            <CircleChipLink
              circle={c}
              onOpen={onOpenCircle}
              title={`Open ${c.name}. ${SOURCE_TEXT[l.source] || ''}`.trim()}
            />
            {manual && (
              <button
                type="button"
                disabled={busy.has(c.id)}
                onClick={() => onUnpin(c.id)}
                aria-label={'Unpin from ' + c.name}
                title={'Unpin from ' + c.name}
                className="rounded px-0.5 text-xs text-neutral-400 hover:text-neutral-200 disabled:opacity-40"
              >
                ✕
              </button>
            )}
          </span>
        )
      })}
      {links.length > SHOWN && (
        <button
          type="button"
          onClick={() => setShowAll((s) => !s)}
          className="rounded-full px-1.5 text-xs text-neutral-400 hover:text-neutral-200"
        >
          {showAll ? 'Show less' : `+${links.length - SHOWN} more`}
        </button>
      )}
      {links.length === 0 && <span className="text-xs text-neutral-400">No circle</span>}
      <span className="relative">
        <button
          ref={btnRef}
          type="button"
          onClick={() => setPicking((p) => !p)}
          aria-expanded={picking}
          aria-haspopup="dialog"
          className="rounded px-1 text-xs text-emerald-700 hover:underline [[data-theme=dark]_&]:text-emerald-400"
        >
          Pin to circle
        </button>
        {picking && (
          <>
            <div className="fixed inset-0 z-10" onClick={() => setPicking(false)} />
            <div
              role="dialog"
              aria-label="Pin to circle"
              onKeyDown={(e) => {
                if (e.key === 'Escape' && !e.defaultPrevented) {
                  // Close only this list: not the task panel.
                  e.preventDefault()
                  e.stopPropagation()
                  close()
                }
              }}
              className="absolute end-0 top-6 z-20 flex max-h-80 w-72 flex-col rounded-lg border border-neutral-700 bg-neutral-950 py-2 shadow-xl"
            >
              <CircleTree
                circles={circles}
                mode="pick"
                checked={checked}
                busy={busy}
                disabled={disabled}
                onSelect={(id) => (checked.has(id) ? onUnpin(id) : onPin(id))}
                onEscape={close}
                autoFocus
                label="Pin to circle"
                emptyText="No circles yet."
              />
              <p className="px-3 pt-1 text-[11.5px] text-neutral-400">A tick pins the task. Click again to unpin.</p>
            </div>
          </>
        )}
      </span>
    </span>
  )
}
