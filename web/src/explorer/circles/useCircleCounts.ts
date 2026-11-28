import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import type { Circle } from '../../api'
import { usePoll } from '../../hooks/usePoll'
import { clockTime } from '../format'
import type { RowCounts } from './CircleTree'

// useCircleCounts gives the numbers on each row of the circle tree:
// needs you, open tasks and the day of the next meeting.
//
// One call (GET /api/v2/circles/counts) gives every circle. It uses the
// circle home rules (sub-circles rolled up, hidden chats out while locked),
// so a row matches its page.
//
// When it loads again:
//   - every 5 minutes while the app is visible and the Circles tab is open
//     (usePoll),
//   - at once when tasks change (`version`, the same number the circle page
//     reloads on), when hidden chats lock or unlock, or when the circle list
//     changes,
//   - when you come back to the Circles tab, only if one of those changed
//     while you were away or the numbers are older than 5 minutes.
const MAX_AGE = 300_000

// CircleRowCounts is one row of GET /api/v2/circles/counts.
interface CircleRowCounts {
  id: number
  needs_you: number
  open_tasks: number
  /** Unix seconds of the next meeting, 0 when there is none. */
  next_meeting: number
}

async function fetchCircleCounts(): Promise<CircleRowCounts[]> {
  const res = await fetch('/api/v2/circles/counts?subs=1')
  if (!res.ok) throw new Error(`${res.status}`)
  return res.json()
}

export function useCircleCounts(circles: Circle[], enabled: boolean, version = 0): Map<number, RowCounts> {
  const [raw, setRaw] = useState<Map<number, CircleRowCounts>>(new Map())
  const [unlockV, setUnlockV] = useState(0)
  useEffect(() => {
    const on = () => setUnlockV((v) => v + 1)
    window.addEventListener('wa.unlock-changed', on)
    return () => window.removeEventListener('wa.unlock-changed', on)
  }, [])

  // The circle list changes (a new circle, a new nesting): load again.
  const shape = useMemo(
    () =>
      circles
        .map((c) => `${c.id}:${(c.parent_ids || []).join('.')}`)
        .sort()
        .join(','),
    [circles],
  )
  const key = `${shape}|${version}|${unlockV}`

  const enabledRef = useRef(enabled)
  enabledRef.current = enabled
  const last = useRef({ key: '', at: 0 })
  const seq = useRef(0)

  const load = useCallback(async () => {
    if (!enabledRef.current || !shape) return
    const my = ++seq.current
    last.current = { key, at: Date.now() }
    try {
      const rows = await fetchCircleCounts()
      // Only the newest load may write (an older one can end later).
      if (my !== seq.current) return
      setRaw(new Map((rows || []).map((r) => [r.id, r])))
    } catch {
      // Keep the old numbers; the next tick tries again.
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [key])
  // usePoll ticks at once when `load` changes (a new key) and when the app
  // becomes visible again; the age check skips a tick that is too soon.
  const tick = useCallback(() => {
    if (last.current.key === key && Date.now() - last.current.at < MAX_AGE - 5_000) return
    return load()
  }, [key, load])
  usePoll(tick, MAX_AGE, [tick])
  // Back on the Circles tab: load only when the numbers are stale.
  useEffect(() => {
    if (enabled) void tick()
  }, [enabled, tick])

  return useMemo(() => {
    const now = Date.now() / 1000
    const out = new Map<number, RowCounts>()
    for (const c of circles) {
      const r = raw.get(c.id)
      // A meeting that started since the last load is not "next" any more.
      const next = r?.next_meeting && r.next_meeting >= now ? r.next_meeting : undefined
      out.set(c.id, {
        needs: r?.needs_you || undefined,
        open: r?.open_tasks || undefined,
        next: dayText(next),
      })
    }
    return out
  }, [circles, raw])
}

// dayText: "14:00" for today, a short day name for this week, else a date.
export function dayText(ts?: number): string | undefined {
  if (!ts) return undefined
  const d = new Date(ts * 1000)
  const now = new Date()
  if (d.toDateString() === now.toDateString()) return clockTime(ts)
  const days = (d.getTime() - now.getTime()) / 86400000
  if (days > 0 && days < 6) return d.toLocaleDateString('en-GB', { weekday: 'short' })
  return d.toLocaleDateString('en-GB', { day: 'numeric', month: 'short' })
}
