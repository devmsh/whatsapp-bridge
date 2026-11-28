import { useState } from 'react'
import type { Circle } from '../../api'
import { confirmArchive, isArchived, restoreCircle } from './archive'

// ArchiveBanner is the bar at the top of the circle home:
//   - an archived circle: "This circle is archived · Restore",
//   - a circle with no activity in 30 days: Keep it / Archive / Open settings.
// It shows nothing when neither is true.
export function ArchiveBanner({
  circle,
  circles,
  stale,
  onKeep,
  onOpenSettings,
  onChanged,
}: {
  circle?: Circle
  circles: Circle[]
  /** No activity in 30 days, and not kept. */
  stale: boolean
  onKeep: () => void
  onOpenSettings: () => void
  /** The circle was archived or restored: reload the lists. */
  onChanged: () => void
}) {
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState('')
  if (!circle) return null
  const archived = isArchived(circle)
  if (!archived && !stale) return null

  // run does one change. fn returns false when the user said no.
  async function run(fn: () => Promise<boolean | void>) {
    setBusy(true)
    setErr('')
    try {
      if ((await fn()) !== false) onChanged()
    } catch (e) {
      setErr(e instanceof Error ? e.message : 'It did not work. Try again.')
    } finally {
      setBusy(false)
    }
  }

  if (archived) {
    return (
      <div role="status" className="mt-4 flex flex-wrap items-center gap-3 rounded-xl border border-neutral-700 bg-neutral-900 px-4 py-3 text-sm">
        <span className="min-w-0 flex-1 text-neutral-200">
          <b>This circle is archived.</b> It is not in the circle list, the filters or the counts. Nothing was deleted.
        </span>
        {err && <span className="text-xs text-red-500">{err}</span>}
        <button
          disabled={busy}
          onClick={() => run(() => restoreCircle(circle!.id))}
          className="rounded-md bg-emerald-600 px-2.5 py-1 text-xs font-semibold text-white hover:bg-emerald-500 disabled:opacity-50"
        >
          {busy ? 'Restoring…' : 'Restore'}
        </button>
      </div>
    )
  }

  return (
    <div className="mt-4 flex flex-wrap items-center gap-3 rounded-xl border border-amber-500/30 bg-amber-500/10 px-4 py-3 text-sm">
      <span className="min-w-0 flex-1 text-neutral-200">
        <b>No activity in 30 days.</b> No new messages, tasks or meetings. Archive this circle? Nothing is deleted.
      </span>
      {err && <span className="text-xs text-red-500">{err}</span>}
      <button
        disabled={busy}
        onClick={() => run(() => confirmArchive(circle!, circles))}
        className="rounded-md bg-emerald-600 px-2.5 py-1 text-xs font-semibold text-white hover:bg-emerald-500 disabled:opacity-50"
      >
        {busy ? 'Archiving…' : 'Archive'}
      </button>
      <button
        onClick={onKeep}
        title="We ask again in 30 days"
        className="rounded-md border border-neutral-700 px-2.5 py-1 text-xs text-neutral-200 hover:bg-neutral-900"
      >
        Keep it
      </button>
      <button onClick={onOpenSettings} className="rounded-md px-2 py-1 text-xs text-neutral-400 hover:text-neutral-200 hover:underline">
        Open settings
      </button>
    </div>
  )
}
