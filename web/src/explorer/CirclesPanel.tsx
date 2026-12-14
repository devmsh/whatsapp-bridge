import { useState } from 'react'
import { api, type Circle } from '../api'
import { pickColor } from './colors'
import { CircleTree, type RowCounts } from './circles/CircleTree'
import { descendantIds } from './circleTree'
import { useFeature } from '../features'

// CirclesPanel is the Circles page sidebar: the shared circle tree (search,
// recent, counts per row) with a create box, and Suggestions and Unsorted
// chats at the bottom. Drag a circle onto another to move it there; use ⤒
// to take it out to the top level.
export function CirclesPanel({
  circles,
  counts,
  selected,
  recoActive,
  unassignedActive,
  unassignedCount,
  onOpen,
  onOpenReco,
  onOpenUnassigned,
  onCreated,
  onChanged,
}: {
  circles: Circle[]
  counts?: Map<number, RowCounts>
  selected: number | null
  recoActive: boolean
  unassignedActive: boolean
  unassignedCount: number
  onOpen: (id: number) => void
  onOpenReco: () => void
  onOpenUnassigned: () => void
  onCreated: (c: Circle) => void
  onChanged: () => void
}) {
  const meetingsOn = useFeature('meetings')
  const [creating, setCreating] = useState(false)
  const [name, setName] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  // The tree row (its key) that shows the "new sub-circle" box.
  const [creatingUnder, setCreatingUnder] = useState<string | null>(null)
  const [subName, setSubName] = useState('')
  const [subBusy, setSubBusy] = useState(false)

  async function create() {
    const n = name.trim()
    if (!n || busy) return
    setBusy(true)
    try {
      const c = await api.createCircle(n, pickColor(circles))
      setName('')
      setCreating(false)
      onCreated(c)
    } finally {
      setBusy(false)
    }
  }

  function flash(msg: string) {
    setError(msg)
    setTimeout(() => setError(''), 3500)
  }

  // move puts a circle under another one, or at the top level (to = null).
  // Drag MOVES: the circle leaves the parent it was dragged from. A circle
  // with two parents keeps the other one. The server also refuses a loop.
  async function move(childId: number, from: number | null, to: number | null) {
    if (childId === to) return
    if (to != null && descendantIds(circles, childId).has(to)) {
      flash('A circle cannot go inside its own sub-circle.')
      return
    }
    const ref = String(childId)
    try {
      if (to != null) {
        await api.addCircleMember(to, 'circle', ref)
        if (from != null && from !== to) await api.removeCircleMember(from, 'circle', ref)
      } else {
        const parents = circles.filter((c) => (c.child_circles || []).includes(childId))
        for (const p of parents) await api.removeCircleMember(p.id, 'circle', ref)
      }
      onChanged()
    } catch (e) {
      flash((e as Error).message)
    }
  }

  async function createSub(parentId: number) {
    const n = subName.trim()
    if (!n || subBusy) return
    setSubBusy(true)
    try {
      const sub = await api.createCircle(n, pickColor(circles))
      await api.addCircleMember(parentId, 'circle', String(sub.id))
      setSubName('')
      setCreatingUnder(null)
      onChanged()
    } catch (e) {
      setError((e as Error).message)
      setTimeout(() => setError(''), 3500)
    } finally {
      setSubBusy(false)
    }
  }

  const actionBtn =
    'grid h-6 w-6 place-items-center rounded text-neutral-500 hover:bg-neutral-800 hover:text-neutral-100'

  return (
    <div className="flex min-h-0 flex-1 flex-col">
      <div className="p-2">
        {creating ? (
          <div className="flex gap-2">
            <input
              autoFocus
              value={name}
              onChange={(e) => setName(e.target.value)}
              onKeyDown={(e) => {
                if (e.key === 'Enter') create()
                if (e.key === 'Escape') setCreating(false)
              }}
              placeholder="Circle name"
              className="min-w-0 flex-1 rounded-lg border border-neutral-700 bg-neutral-900 px-3 py-2 text-sm outline-none focus:border-neutral-500"
            />
            <button
              onClick={create}
              disabled={busy}
              className="rounded-lg bg-emerald-500 px-3 text-sm font-medium text-neutral-950 disabled:opacity-50"
            >
              Add
            </button>
          </div>
        ) : (
          <button
            onClick={() => setCreating(true)}
            className="w-full rounded-lg border border-dashed border-neutral-700 px-3 py-2 text-sm text-neutral-400 transition hover:border-neutral-500 hover:text-neutral-200"
          >
            + New circle
          </button>
        )}
        <div className="mt-2 flex flex-wrap items-center gap-x-2 gap-y-1 px-1 text-[11px] text-neutral-400" aria-hidden="true">
          <span className="rounded-full bg-red-500/15 px-1.5 font-bold text-red-400">2</span> need you
          <span className="rounded-full bg-neutral-800 px-1.5 font-bold text-neutral-300">5</span> open tasks
          {meetingsOn && <span>Mon = next meeting</span>}
        </div>
      </div>

      {error && (
        <div className="mx-2 mb-1 rounded-lg bg-red-500/15 px-3 py-1.5 text-xs text-red-300">{error}</div>
      )}

      <CircleTree
        circles={circles}
        counts={counts}
        selectedId={selected}
        showRecent
        recordRecent
        label="Circles"
        emptyText="No circles yet. Create one to group chats and contacts."
        onSelect={onOpen}
        drag={{ onMove: move }}
        rowActions={(n, tabIndex) => (
          <>
            <button
              onClick={() => {
                setSubName('')
                setCreatingUnder(n.key)
              }}
              aria-label={`New sub-circle in ${n.circle.name}`}
              title="New sub-circle"
              tabIndex={tabIndex}
              className={actionBtn}
            >
              +
            </button>
            {n.parentId != null && (
              <button
                onClick={() => move(n.circle.id, n.parentId, null)}
                aria-label={`Move ${n.circle.name} to the top level`}
                title="Move to the top level"
                tabIndex={tabIndex}
                className={actionBtn}
              >
                ⤒
              </button>
            )}
          </>
        )}
        afterRow={(n) =>
          creatingUnder === n.key ? (
            <div className="flex gap-2 py-1.5 pe-2" style={{ paddingInlineStart: 8 + (n.depth + 1) * 16 }}>
              <input
                autoFocus
                value={subName}
                onChange={(e) => setSubName(e.target.value)}
                onKeyDown={(e) => {
                  e.stopPropagation()
                  if (e.key === 'Enter') createSub(n.circle.id)
                  if (e.key === 'Escape') {
                    e.preventDefault()
                    setCreatingUnder(null)
                    setSubName('')
                  }
                }}
                placeholder="Sub-circle name"
                aria-label={`New sub-circle in ${n.circle.name}`}
                className="min-w-0 flex-1 rounded-lg border border-neutral-700 bg-neutral-950 px-2 py-1 text-sm outline-none focus:border-neutral-500"
              />
              <button
                onClick={() => createSub(n.circle.id)}
                disabled={subBusy}
                className="rounded-lg bg-emerald-500 px-2 text-xs font-medium text-neutral-950 disabled:opacity-50"
              >
                Add
              </button>
            </div>
          ) : null
        }
      />
      {/* Suggestions and the computed "Unsorted chats" list sit at the
          bottom, like the mockup. Unsorted is never stored: it is every live
          chat still waiting for a circle. */}
      <div className="shrink-0 border-t border-neutral-800 p-2">
        <button
          onClick={onOpenReco}
          aria-current={recoActive ? 'page' : undefined}
          className={
            'flex w-full items-center gap-2 rounded-lg px-3 py-2 text-sm transition ' +
            (recoActive ? 'bg-neutral-800 font-semibold text-neutral-100' : 'text-neutral-200 hover:bg-neutral-900')
          }
        >
          Suggestions
        </button>
        <button
          onClick={onOpenUnassigned}
          aria-current={unassignedActive ? 'page' : undefined}
          className={
            'flex w-full items-center gap-2 rounded-lg px-3 py-2 text-sm transition ' +
            (unassignedActive ? 'bg-neutral-800 font-semibold text-neutral-100' : 'text-neutral-200 hover:bg-neutral-900')
          }
        >
          <span>Unsorted chats</span>
          {unassignedCount > 0 && (
            <span className="ms-auto rounded-full bg-neutral-800 px-2 text-[11px] text-neutral-300">{unassignedCount}</span>
          )}
        </button>
      </div>
    </div>
  )
}
