import { useEffect, useRef, useState } from 'react'
import type { Circle } from '../api'
import { CirclePicker, useChatCircles } from './circles/CirclePicker'

// ChatCircles is the control to add/remove the open chat to circles.
// The list is the shared circle picker (circles/CirclePicker.tsx).
// variant 'button' (the ⋮ menu) shows the circles count; variant 'link' (next
// to the chat name) is a small "Edit circles" text action.
export function ChatCircles({
  jid,
  circles,
  onChanged,
  variant = 'button',
}: {
  jid: string
  circles: Circle[]
  onChanged: () => void
  variant?: 'button' | 'link'
}) {
  const state = useChatCircles(jid, onChanged)
  const [open, setOpen] = useState(false)
  const btnRef = useRef<HTMLButtonElement>(null)
  // Esc closes the list and puts focus back on the button.
  const close = () => {
    setOpen(false)
    btnRef.current?.focus()
  }

  useEffect(() => setOpen(false), [jid])

  const mine = circles.filter((c) => state.ids?.has(c.id))

  const trigger =
    variant === 'link' ? (
      <button
        ref={btnRef}
        type="button"
        onClick={() => setOpen((o) => !o)}
        aria-expanded={open}
        aria-haspopup="dialog"
        className="shrink-0 rounded px-1 text-xs text-emerald-400 transition hover:text-emerald-300 hover:underline"
        title="Add this chat to circles or take it out"
      >
        Edit circles
      </button>
    ) : null

  return (
    <div className="relative shrink-0">
      {trigger ?? (
      <button
        ref={btnRef}
        onClick={() => setOpen((o) => !o)}
        aria-expanded={open}
        className="flex items-center gap-1.5 rounded-lg border border-neutral-700 px-2.5 py-1.5 text-xs text-neutral-300 transition hover:bg-neutral-800"
        title="Add this chat to circles"
      >
        {mine.length > 0 ? (
          <>
            <span className="flex -space-x-1">
              {mine.slice(0, 3).map((c) => (
                <span
                  key={c.id}
                  className="h-3 w-3 rounded-full ring-1 ring-neutral-900"
                  style={{ backgroundColor: c.color || '#737373' }}
                />
              ))}
            </span>
            <span>
              {mine.length} circle{mine.length > 1 ? 's' : ''}
            </span>
          </>
        ) : (
          <span>＋ Add to circle</span>
        )}
        <span className="text-neutral-500">▾</span>
      </button>
      )}

      {open && (
        <>
          <div className="fixed inset-0 z-10" onClick={() => setOpen(false)} />
          <div
            role="dialog"
            aria-label="Edit circles"
            className={
              'absolute z-20 flex ' + (variant === 'link' ? 'start-0 top-7 ' : 'end-0 top-9 ') +
              'max-h-80 w-72 flex-col rounded-lg border border-neutral-700 bg-neutral-950 py-2 shadow-xl'
            }
          >
            <CirclePicker circles={circles} state={state} onClose={close} />
          </div>
        </>
      )}
    </div>
  )
}
