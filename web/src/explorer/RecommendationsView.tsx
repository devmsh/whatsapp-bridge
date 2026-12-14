import { useEffect, useState } from 'react'
import {
  api,
  type Circle,
  type RecMember,
  type Recommendation,
  type RecsResponse,
  type UncoveredChat,
} from '../api'
import { isArchived } from './circles/archive'

// RecommendationsView shows smart suggestions to build circles, each applyable
// in one click. Hiding a card persists (it won't come back) and the next
// suggestion fills its place; hidden ones can be restored from a small footer.
export function RecommendationsView({
  onChanged,
  onOpenCircle,
}: {
  onChanged: () => void
  onOpenCircle: (id: number) => void
}) {
  const [recs, setRecs] = useState<RecsResponse | null>(null)
  const [loading, setLoading] = useState(true)
  const [showHidden, setShowHidden] = useState(false)
  const [circles, setCircles] = useState<Circle[]>([])

  function load() {
    setLoading(true)
    api
      .recommendations(6)
      .then((r) => setRecs(r))
      .catch(() => setRecs({ active: [], hidden: [] }))
      .finally(() => setLoading(false))
    api
      .circles()
      .then((cs) => setCircles([...cs].sort((a, b) => a.name.localeCompare(b.name))))
      .catch(() => setCircles([]))
  }

  useEffect(load, [])

  async function dismiss(id: string) {
    await api.dismissRecommendation(id).catch(() => {})
    load() // backfill the next suggestion
  }

  async function restore(id: string) {
    await api.restoreRecommendation(id).catch(() => {})
    load()
  }

  const active = recs?.active || []
  const hidden = recs?.hidden || []
  const uncovered = recs?.uncovered?.chats || []

  function applied() {
    load()
    onChanged()
  }

  return (
    <div className="flex h-full flex-col">
      <header className="flex items-center justify-between border-b border-neutral-800 px-4 py-3">
        <div>
          <div className="text-sm font-semibold">✨ Recommendations</div>
          <div className="text-xs text-neutral-500">Smart ways to build your circles</div>
        </div>
        <button
          onClick={load}
          className="rounded-lg border border-neutral-700 px-3 py-1 text-xs text-neutral-300 hover:bg-neutral-800"
        >
          Refresh
        </button>
      </header>

      <div className="min-h-0 flex-1 overflow-y-auto p-4">
        {loading && !recs && <div className="py-10 text-center text-sm text-neutral-600">Analyzing…</div>}
        {/* Stays mounted while it reloads, so an open list does not close. */}
        {uncovered.length > 0 && <UncoveredList chats={uncovered} circles={circles} onApplied={applied} />}
        {!loading && active.length === 0 && (
          <div className="py-10 text-center text-sm text-neutral-600">
            {uncovered.length > 0
              ? 'No other suggestions. Sort the chats above into circles.'
              : 'No suggestions right now. Create a few circles and check back.'}
          </div>
        )}
        <div className="mx-auto flex max-w-2xl flex-col gap-3">
          {active.map((r) => (
            <RecCard
              key={r.id}
              rec={r}
              circles={circles}
              onDismiss={() => dismiss(r.id)}
              onApplied={(circleId) => {
                load()
                onChanged()
                if (circleId) onOpenCircle(circleId)
              }}
            />
          ))}
        </div>

        {hidden.length > 0 && (
          <div className="mx-auto mt-6 max-w-2xl border-t border-neutral-800 pt-3">
            <button
              onClick={() => setShowHidden((s) => !s)}
              className="text-xs text-neutral-500 hover:text-neutral-300"
            >
              {showHidden ? '▾' : '▸'} {hidden.length} hidden
            </button>
            {showHidden && (
              <div className="mt-2 flex flex-col gap-1">
                {hidden.map((r) => (
                  <div
                    key={r.id}
                    className="flex items-center gap-2 rounded-lg px-2 py-1.5 text-xs text-neutral-400 hover:bg-neutral-900"
                  >
                    <span dir="auto" className="min-w-0 flex-1 truncate">
                      {r.name || r.title}
                    </span>
                    <button
                      onClick={() => restore(r.id)}
                      className="shrink-0 rounded-md border border-neutral-700 px-2 py-0.5 text-[11px] text-neutral-300 hover:bg-neutral-800"
                    >
                      Restore
                    </button>
                  </div>
                ))}
              </div>
            )}
          </div>
        )}
      </div>
    </div>
  )
}

function RecCard({
  rec,
  circles,
  onDismiss,
  onApplied,
}: {
  rec: Recommendation
  circles: Circle[]
  onDismiss: () => void
  onApplied: (circleId?: number) => void
}) {
  const [name, setName] = useState(rec.name || '')
  const [busy, setBusy] = useState(false)
  const [picking, setPicking] = useState(false)
  const [error, setError] = useState('')
  // The last item rejected on this card, so a wrong click can be undone.
  const [undo, setUndo] = useState<{ key: string; label: string } | null>(null)
  // Refs of items handled on this card, hidden until the list reloads.
  const [gone, setGone] = useState<Set<string>>(new Set())

  const members = rec.members.filter((m) => !gone.has(m.ref))
  const groups = members.filter((m) => m.type === 'group')
  const people = members.filter((m) => m.type === 'contact')
  // One by one makes sense when there is a choice to make.
  const perItem = members.length > 1 && rec.kind !== 'activity'

  // addOne puts a single item into the suggested circle.
  async function addOne(m: RecMember) {
    if (busy || !rec.circle_id) return
    setBusy(true)
    setError('')
    try {
      await api.applyRecommendation('', rec.circle_id, [m])
      setGone((g) => new Set(g).add(m.ref))
      onApplied()
    } catch (e) {
      setError(e instanceof Error ? e.message : 'Could not add')
    } finally {
      setBusy(false)
    }
  }

  // skipOne rejects a single item. It does not come back.
  async function skipOne(m: RecMember) {
    if (busy) return
    setError('')
    setGone((g) => new Set(g).add(m.ref))
    try {
      const r = await api.skipRecommendationMember(rec.id, rec.circle_id, m.ref)
      setUndo({ key: r.key, label: m.label })
    } catch (e) {
      setGone((g) => {
        const n = new Set(g)
        n.delete(m.ref)
        return n
      })
      setError(e instanceof Error ? e.message : 'Could not remove')
    }
  }

  async function undoSkip() {
    if (!undo) return
    await api.restoreRecommendation(undo.key).catch(() => {})
    setUndo(null)
    onApplied() // reload brings the item back
  }

  async function apply() {
    if (busy) return
    setBusy(true)
    setError('')
    let createdId: number | undefined
    try {
      let circleId = rec.circle_id
      if (rec.type === 'new_circle') {
        const created = await api.createCircle(name.trim() || rec.name || 'Circle', rec.color || '#22c55e')
        circleId = createdId = created.id
      }
      if (circleId) await api.applyRecommendation(rec.id, circleId, members)
      // Opening the circle only makes sense for a new one.
      onApplied(rec.type === 'new_circle' ? circleId : undefined)
    } catch (e) {
      // Do not leave an empty new circle behind.
      if (createdId) await api.deleteCircle(createdId).catch(() => {})
      setError(e instanceof Error ? e.message : 'Could not add')
    } finally {
      setBusy(false)
    }
  }

  // addTo puts the members into another, existing circle.
  async function addTo(circleId: number) {
    if (busy) return
    setBusy(true)
    setError('')
    try {
      await api.applyRecommendation(rec.id, circleId, members)
      onApplied()
    } catch (e) {
      setError(e instanceof Error ? e.message : 'Could not add')
    } finally {
      setBusy(false)
    }
  }

  return (
    <div className="rounded-xl border border-neutral-800 bg-neutral-900 p-4">
      <div className="mb-2 flex items-start justify-between gap-2">
        <div className="min-w-0">
          {rec.type === 'new_circle' ? (
            <div className="flex items-center gap-2">
              <span
                className="h-3 w-3 shrink-0 rounded-full"
                style={{ backgroundColor: rec.color || '#737373' }}
              />
              <input
                value={name}
                onChange={(e) => setName(e.target.value)}
                dir="auto"
                className="min-w-0 rounded-md border border-transparent bg-transparent text-sm font-semibold outline-none hover:border-neutral-700 focus:border-neutral-600"
              />
            </div>
          ) : (
            <div dir="auto" className="text-sm font-semibold">
              {rec.title}
            </div>
          )}
          <div className="mt-1 text-xs text-neutral-500">{rec.reason}</div>
        </div>
        <button onClick={onDismiss} className="shrink-0 text-neutral-600 hover:text-neutral-300">
          ✕
        </button>
      </div>

      {perItem ? (
        <div className="mb-3 flex flex-col divide-y divide-neutral-800/70">
          {[...groups, ...people].map((m) => (
            <ItemRow
              key={m.type + m.ref}
              member={m}
              busy={busy}
              onAdd={rec.circle_id ? () => addOne(m) : undefined}
              onSkip={() => skipOne(m)}
            />
          ))}
        </div>
      ) : (
        <div className="mb-3 flex flex-wrap gap-1.5">
          {groups.map((m) => (
            <Chip key={'g' + m.ref} icon="#" label={m.label} tone="sky" />
          ))}
          {people.map((m) => (
            <Chip key={'c' + m.ref} icon="@" label={m.label} tone="neutral" />
          ))}
        </div>
      )}
      {undo && (
        <div className="mb-2 text-xs text-neutral-500">
          Removed <span dir="auto">“{undo.label}”</span>.{' '}
          <button onClick={undoSkip} className="text-neutral-300 underline hover:text-white">
            Undo
          </button>
        </div>
      )}

      <div className="flex flex-wrap items-center gap-2">
        <button
          onClick={apply}
          disabled={busy || members.length === 0}
          className="rounded-lg bg-emerald-500 px-4 py-1.5 text-sm font-medium text-neutral-950 transition hover:bg-emerald-400 disabled:opacity-50"
        >
          {busy
            ? 'Adding…'
            : rec.type === 'new_circle'
              ? `Create circle (${members.length})`
              : rec.kind === 'activity'
                ? `Add to ${circleName(circles, rec.circle_id)}`
                : members.length === 1
                  ? 'Add 1'
                  : `Add all ${members.length}`}
        </button>
        {(rec.type === 'new_circle' || rec.kind === 'activity') &&
          (picking ? (
            <CirclePicker
              circles={circles}
              exclude={rec.circle_id}
              busy={busy}
              onPick={addTo}
              onCancel={() => setPicking(false)}
            />
          ) : (
            <button
              onClick={() => setPicking(true)}
              disabled={busy}
              className="rounded-lg border border-neutral-700 px-3 py-1.5 text-sm text-neutral-300 hover:bg-neutral-800 disabled:opacity-50"
            >
              {rec.type === 'new_circle' ? 'Add to circle…' : 'Pick another circle'}
            </button>
          ))}
      </div>
      {error && <div className="mt-2 text-xs text-red-400">{error}</div>}
    </div>
  )
}

function circleName(circles: Circle[], id?: number) {
  return circles.find((c) => c.id === id)?.name || 'circle'
}

// CirclePicker is a small "choose a circle, then Add" control.
function CirclePicker({
  circles,
  exclude,
  busy,
  onPick,
  onCancel,
}: {
  circles: Circle[]
  exclude?: number
  busy: boolean
  onPick: (id: number) => void
  onCancel: () => void
}) {
  const options = circles.filter((c) => c.id !== exclude && !isArchived(c))
  const [id, setId] = useState<number>(options[0]?.id || 0)
  if (options.length === 0) {
    return <span className="text-xs text-neutral-500">No circles yet.</span>
  }
  return (
    <span className="inline-flex items-center gap-1.5">
      <select
        value={id}
        onChange={(e) => setId(Number(e.target.value))}
        aria-label="Circle"
        className="rounded-lg border border-neutral-700 bg-neutral-950 px-2 py-1.5 text-sm text-neutral-200 outline-none focus:border-neutral-500"
      >
        {options.map((c) => (
          <option key={c.id} value={c.id}>
            {c.name}
          </option>
        ))}
      </select>
      <button
        onClick={() => id && onPick(id)}
        disabled={busy || !id}
        className="rounded-lg bg-emerald-500 px-3 py-1.5 text-sm font-medium text-neutral-950 hover:bg-emerald-400 disabled:opacity-50"
      >
        Add
      </button>
      <button onClick={onCancel} className="px-1 text-sm text-neutral-500 hover:text-neutral-300">
        Cancel
      </button>
    </span>
  )
}

// UncoveredList is the "N active chats are in no circle" box. Each chat can
// go to its suggested circle in one click, or to any circle you pick.
function UncoveredList({
  chats,
  circles,
  onApplied,
}: {
  chats: UncoveredChat[]
  circles: Circle[]
  onApplied: () => void
}) {
  const [open, setOpen] = useState(false)
  const suggested = chats.filter((c) => c.circle_id).length
  return (
    <div className="mx-auto mb-4 max-w-2xl rounded-xl border border-amber-500/30 bg-amber-500/5 p-3">
      <button
        onClick={() => setOpen((o) => !o)}
        className="flex w-full items-center justify-between gap-2 text-start"
      >
        <span className="text-sm font-medium text-amber-200">
          {chats.length} active {chats.length === 1 ? 'chat is' : 'chats are'} in no circle
        </span>
        <span className="shrink-0 text-xs text-neutral-400">
          {suggested} with a suggestion {open ? '▾' : '▸'}
        </span>
      </button>
      <div className="mt-0.5 text-xs text-neutral-500">Used in the last 30 days. Busiest first.</div>
      {open && (
        <div className="mt-2 flex flex-col gap-1">
          {chats.map((c) => (
            <UncoveredRow key={c.jid} chat={c} circles={circles} onApplied={onApplied} />
          ))}
        </div>
      )}
    </div>
  )
}

function UncoveredRow({
  chat,
  circles,
  onApplied,
}: {
  chat: UncoveredChat
  circles: Circle[]
  onApplied: () => void
}) {
  const [busy, setBusy] = useState(false)
  const [picking, setPicking] = useState(false)
  const [error, setError] = useState('')
  const member: RecMember = { type: chat.kind, ref: chat.jid, label: chat.name }

  async function addTo(id: number) {
    if (busy) return
    setBusy(true)
    setError('')
    try {
      await api.applyRecommendation('', id, [member])
      onApplied()
    } catch (e) {
      setError(e instanceof Error ? e.message : 'Could not add')
      setBusy(false)
    }
  }

  return (
    <div className="flex flex-wrap items-center gap-2 rounded-lg px-2 py-1.5 hover:bg-neutral-900">
      <span className="text-xs opacity-60">{chat.kind === 'group' ? '#' : '@'}</span>
      <div className="min-w-0 flex-1">
        <div dir="auto" className="truncate text-sm text-neutral-200">
          {chat.name}
        </div>
        <div className="truncate text-[11px] text-neutral-500">
          {chat.recent_count} messages{chat.reason ? ' · ' + chat.reason : ' · no circle fits yet'}
        </div>
        {error && <div className="text-[11px] text-red-400">{error}</div>}
      </div>
      {picking ? (
        <CirclePicker
          circles={circles}
          busy={busy}
          onPick={addTo}
          onCancel={() => setPicking(false)}
        />
      ) : (
        <span className="inline-flex shrink-0 gap-1.5">
          {chat.circle_id ? (
            <button
              onClick={() => addTo(chat.circle_id!)}
              disabled={busy}
              className="rounded-md bg-emerald-500/90 px-2 py-0.5 text-[11px] font-medium text-neutral-950 hover:bg-emerald-400 disabled:opacity-50"
            >
              Add to {chat.circle_name}
            </button>
          ) : null}
          <button
            onClick={() => setPicking(true)}
            disabled={busy}
            className="rounded-md border border-neutral-700 px-2 py-0.5 text-[11px] text-neutral-300 hover:bg-neutral-800 disabled:opacity-50"
          >
            {chat.circle_id ? 'Other…' : 'Add to circle…'}
          </button>
        </span>
      )}
    </div>
  )
}

// ItemRow is one suggested group or person, with its own reason and its
// own Add and ✕, so each one can be taken or rejected alone.
function ItemRow({
  member,
  busy,
  onAdd,
  onSkip,
}: {
  member: RecMember
  busy: boolean
  onAdd?: () => void
  onSkip: () => void
}) {
  const isGroup = member.type === 'group'
  return (
    <div className="flex items-center gap-2 py-1.5">
      <span className={'w-3 text-xs ' + (isGroup ? 'text-sky-400' : 'text-neutral-500')}>
        {isGroup ? '#' : '@'}
      </span>
      <div className="min-w-0 flex-1">
        <div dir="auto" className="truncate text-sm text-neutral-200" title={member.label}>
          {member.label}
        </div>
        {member.why && <div className="truncate text-[11px] text-neutral-500">{member.why}</div>}
      </div>
      {onAdd && (
        <button
          onClick={onAdd}
          disabled={busy}
          className="shrink-0 rounded-md bg-emerald-500/90 px-2 py-0.5 text-[11px] font-medium text-neutral-950 hover:bg-emerald-400 disabled:opacity-50"
        >
          Add
        </button>
      )}
      <button
        onClick={onSkip}
        disabled={busy}
        title="Not this one. It will not be suggested again."
        aria-label={'Reject ' + member.label}
        className="shrink-0 rounded-md border border-neutral-700 px-2 py-0.5 text-[11px] text-neutral-400 hover:bg-neutral-800 hover:text-neutral-200 disabled:opacity-50"
      >
        ✕
      </button>
    </div>
  )
}

function Chip({ icon, label, tone }: { icon: string; label: string; tone: 'sky' | 'neutral' }) {
  return (
    <span
      dir="auto"
      className={
        'inline-flex max-w-[200px] items-center gap-1 truncate rounded-full px-2 py-0.5 text-xs ' +
        (tone === 'sky' ? 'bg-sky-600/20 text-sky-200' : 'bg-neutral-800 text-neutral-300')
      }
    >
      <span className="opacity-60">{icon}</span>
      <span className="truncate">{label}</span>
    </span>
  )
}
