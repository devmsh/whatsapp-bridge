import { useEffect, useRef, useState } from 'react'
import type { Circle } from '../api'
import { CircleTree } from './circles/CircleTree'

// FocusSwitcher is a standalone, reusable circle switcher: a compact trigger
// button showing the active circle (color swatch + name) or a neutral
// "Focus" label, plus a dropdown with the shared circle tree (search, recent). Clicking a row enters or
// re-targets Focus Mode via onSelect. Self-contained — does not import
// Explorer.tsx or FocusMode.tsx; those wire it in separately.
export function FocusSwitcher({
  circles,
  activeCircleId,
  onSelect,
}: {
  circles: Circle[]
  activeCircleId: number | null
  onSelect: (id: number) => void
}) {
  const [open, setOpen] = useState(false)
  const btnRef = useRef<HTMLButtonElement>(null)
  // close hides the list and puts focus back on the button (Esc or a pick),
  // so focus does not fall to the page body.
  const close = () => {
    setOpen(false)
    btnRef.current?.focus()
  }
  const active = activeCircleId != null ? circles.find((c) => c.id === activeCircleId) : undefined

  // Escape closes the list (and only the list).
  useEffect(() => {
    if (!open) return
    function onKey(e: KeyboardEvent) {
      if (e.key !== 'Escape') return
      e.preventDefault()
      close()
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [open])

  return (
    <div className="relative">
      <button
        ref={btnRef}
        onClick={() => setOpen((v) => !v)}
        title="Focus mode"
        aria-label="Focus mode"
        aria-expanded={open}
        className={
          'flex items-center gap-2 rounded-lg border border-neutral-700 bg-neutral-800 px-2.5 py-1.5 text-sm text-neutral-300 transition hover:bg-neutral-700 ' +
          (open ? 'bg-neutral-700 text-neutral-100' : '')
        }
      >
        {active ? (
          <>
            <span
              className="h-2.5 w-2.5 shrink-0 rounded-full"
              style={{ backgroundColor: active.color || '#737373' }}
            />
            <span className="max-w-[10rem] truncate">
              <bdi>{active.name}</bdi>
            </span>
          </>
        ) : (
          <span>Focus</span>
        )}
        <svg
          viewBox="0 0 24 24"
          width="12"
          height="12"
          fill="none"
          stroke="currentColor"
          strokeWidth="2"
          strokeLinecap="round"
          strokeLinejoin="round"
          aria-hidden="true"
          className="shrink-0"
        >
          <path d="M6 9l6 6 6-6" />
        </svg>
      </button>
      {open && (
        <>
          {/* Click-away catcher dismisses on any outside click. */}
          <div
            onClick={() => setOpen(false)}
            className="fixed inset-0 z-30"
            aria-hidden="true"
          />
          <div
            role="dialog"
            aria-label="Switch circle"
            className="absolute start-0 top-full z-40 mt-1 flex max-h-[26rem] w-72 flex-col rounded-lg border border-neutral-700 bg-neutral-950 py-2 shadow-2xl shadow-black/60"
          >
            <CircleTree
              circles={circles}
              selectedId={activeCircleId}
              showRecent
              recordRecent
              autoFocus
              label="Switch circle"
              onSelect={(id) => {
                onSelect(id)
                close()
              }}
              onEscape={close}
            />
          </div>
        </>
      )}
    </div>
  )
}
