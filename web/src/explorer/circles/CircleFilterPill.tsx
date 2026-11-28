import { useRef, useState } from 'react'
import type { Circle } from '../../api'
import { CircleTree } from './CircleTree'

// CircleFilterPill is the "Circle" pill of a filter row. A click opens the
// shared circle tree (with search); picking a circle filters to it (and its
// sub-circles, which the caller decides). When a circle is picked the pill
// shows its name and an "×" that clears it.
export function CircleFilterPill({
  circles,
  value,
  onChange,
  only,
  what = 'chats',
}: {
  circles: Circle[]
  value: number | null
  onChange: (id: number | null) => void
  /** Show only these circles in the tree (and the parents above them). */
  only?: Set<number>
  /** What the filter shows, for the hints: "chats", "meetings"... */
  what?: string
}) {
  const [open, setOpen] = useState(false)
  const btnRef = useRef<HTMLButtonElement>(null)
  const picked = value != null ? circles.find((c) => c.id === value) : undefined
  const close = () => {
    setOpen(false)
    btnRef.current?.focus()
  }
  const active = !!picked

  return (
    <span className="relative flex shrink-0 items-center">
      <button
        ref={btnRef}
        type="button"
        onClick={() => setOpen((o) => !o)}
        aria-expanded={open}
        aria-haspopup="dialog"
        title={picked ? `Only ${what} in ${picked.name}` : `Show the ${what} of one circle`}
        className={
          'flex shrink-0 items-center gap-1.5 rounded-full py-1 text-xs font-medium transition ' +
          (active ? 'bg-[#d9fdd3] ps-2.5 pe-6 text-[#017561]' : 'bg-neutral-800 px-3 text-neutral-400 hover:bg-neutral-700')
        }
      >
        {picked ? (
          <>
            <span
              aria-hidden="true"
              className="h-2 w-2 shrink-0 rounded-full"
              style={{ backgroundColor: picked.color || '#737373' }}
            />
            <bdi className="max-w-[9rem] truncate">{picked.name}</bdi>
          </>
        ) : (
          <span>Circle ▾</span>
        )}
      </button>
      {picked && (
        <button
          type="button"
          onClick={() => onChange(null)}
          aria-label={`Clear the circle filter (${picked.name})`}
          title="Clear the circle filter"
          className="absolute end-1 top-1/2 -translate-y-1/2 rounded-full px-1 text-[11px] text-[#017561] hover:bg-black/10"
        >
          ✕
        </button>
      )}
      {open && (
        <>
          <div className="fixed inset-0 z-10" onClick={() => setOpen(false)} />
          <div
            role="dialog"
            aria-label="Filter by circle"
            onKeyDown={(e) => {
              if (e.key === 'Escape' && !e.defaultPrevented) {
                e.preventDefault()
                e.stopPropagation()
                close()
              }
            }}
            className="absolute start-0 top-8 z-20 flex max-h-80 w-72 flex-col rounded-lg border border-neutral-700 bg-neutral-950 py-2 shadow-xl"
          >
            <CircleTree
              circles={circles}
              mode="navigate"
              selectedId={value}
              only={only}
              onSelect={(id) => {
                onChange(id === value ? null : id)
                setOpen(false)
              }}
              onEscape={close}
              autoFocus
              label={`Filter ${what} by circle`}
              emptyText="No circles yet."
            />
          </div>
        </>
      )}
    </span>
  )
}
