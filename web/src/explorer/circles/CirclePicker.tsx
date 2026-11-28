import { useEffect, useRef, useState } from 'react'
import { api, type Circle, type MemberType } from '../../api'
import { isGroup } from '../format'
import { CircleTree } from './CircleTree'

// useChatCircles loads which circles hold a chat (a group or a person) and
// adds or removes it. Both the chat menu and the chat list use it.
// `reloadKey` reloads the ticks when circles change somewhere else (pass the
// circles list). Only a new chat clears the ticks first, so a reload does not
// flicker.
export function useChatCircles(jid: string, onChanged?: () => void, reloadKey?: unknown) {
  const type: MemberType = isGroup(jid) ? 'group' : 'contact'
  const [ids, setIds] = useState<Set<number> | null>(null)
  const [busy, setBusy] = useState<Set<number>>(new Set())
  const [error, setError] = useState('')
  const lastJid = useRef(jid)

  useEffect(() => {
    let cancel = false
    if (lastJid.current !== jid) {
      lastJid.current = jid
      setIds(null)
    }
    api
      .circlesForMember(type, jid)
      .then((cs) => !cancel && setIds(new Set((cs || []).map((c) => c.id))))
      .catch(() => !cancel && setIds(new Set()))
    return () => {
      cancel = true
    }
  }, [jid, type, reloadKey])

  async function toggle(id: number) {
    if (!ids || busy.has(id)) return
    setBusy((b) => new Set(b).add(id))
    setError('')
    const isIn = ids.has(id)
    try {
      if (isIn) await api.removeCircleMember(id, type, jid)
      else await api.addCircleMember(id, type, jid)
      setIds((s) => {
        const n = new Set(s)
        if (isIn) n.delete(id)
        else n.add(id)
        return n
      })
      onChanged?.()
    } catch (e) {
      setError((e as Error).message)
    } finally {
      setBusy((b) => {
        const n = new Set(b)
        n.delete(id)
        return n
      })
    }
  }

  return { ids, busy, error, toggle }
}

// CirclePicker is the one "Edit circles" list for a chat: the shared circle
// tree with a checkbox per row. A click adds the chat to that circle or takes
// it out.
// The caller owns the state (useChatCircles), so a trigger button can show
// the same circles.
// `computed` are circles the chat is in without a stored link (a person who
// is in a circle through its groups). They show ticked and greyed, with the
// reason, so the picker matches the circle chip.
export function CirclePicker({
  circles,
  state,
  onClose,
  autoFocus = true,
  computed,
}: {
  circles: Circle[]
  state: ReturnType<typeof useChatCircles>
  onClose?: () => void
  autoFocus?: boolean
  computed?: Map<number, string>
}) {
  const { ids, busy, error, toggle } = state
  let checked = ids
  let disabled: Map<number, string> | undefined
  if (ids && computed && computed.size > 0) {
    checked = new Set(ids)
    disabled = new Map()
    for (const [id, why] of computed) {
      if (ids.has(id)) continue
      checked.add(id)
      disabled.set(id, why)
    }
  }
  return (
    <div className="flex min-h-0 flex-1 flex-col">
      {ids === null ? (
        <div className="p-3 text-center text-xs text-neutral-500">Loading…</div>
      ) : (
        <CircleTree
          circles={circles}
          mode="pick"
          checked={checked ?? undefined}
          busy={busy}
          disabled={disabled}
          onSelect={toggle}
          onEscape={onClose}
          autoFocus={autoFocus}
          label="Edit circles"
          emptyText="No circles yet. Create one in the Circles tab."
        />
      )}
      {error && <div className="px-2 pt-1 text-xs text-red-400">{error}</div>}
    </div>
  )
}

// CirclePickerModal shows the picker in a dialog (used from the chat list menu).
export function CirclePickerModal({
  jid,
  chatTitle,
  circles,
  onClose,
  onChanged,
}: {
  jid: string
  chatTitle: string
  circles: Circle[]
  onClose: () => void
  onChanged: () => void
}) {
  const state = useChatCircles(jid, onChanged)
  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/60 p-6" onClick={onClose}>
      <div
        role="dialog"
        aria-modal="true"
        aria-label="Edit circles"
        className="flex max-h-[70vh] w-full max-w-md flex-col rounded-2xl border border-neutral-800 bg-neutral-950 p-3"
        onClick={(e) => e.stopPropagation()}
        onKeyDown={(e) => {
          if (e.key === 'Escape' && !e.defaultPrevented) {
            e.preventDefault()
            onClose()
          }
        }}
      >
        <div className="mb-2 px-2">
          <div className="text-sm font-semibold">Edit circles</div>
          <div className="truncate text-xs text-neutral-500">
            <bdi>{chatTitle}</bdi>
          </div>
        </div>
        <CirclePicker circles={circles} state={state} onClose={onClose} />
        <div className="mt-2 flex items-center gap-2 px-2">
          <span className="flex-1 text-[11.5px] text-neutral-500">A click adds or removes this chat.</span>
          <button
            onClick={onClose}
            className="rounded-lg border border-neutral-700 px-3 py-1 text-xs text-neutral-300 hover:bg-neutral-800"
          >
            Close
          </button>
        </div>
      </div>
    </div>
  )
}
