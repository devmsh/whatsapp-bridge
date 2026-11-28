import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { api, type Circle, type Meeting } from '../../api'
import { usePoll } from '../../hooks/usePoll'
import { clockTime } from '../format'
import type { RowCounts } from './CircleTree'

// useCircleCounts gives the numbers on each row of the circle tree:
// needs you, open tasks (both from the circle home API, so they match the
// page), and the day of the next meeting.
//
// The home API gives the counts of a circle and of its direct sub-circles.
// So one call per top-level circle and per circle that has sub-circles
// covers every row. The calls go 3 at a time, not all at once.
//
// When it loads again:
//   - every 5 minutes while the app is visible and the Circles tab is open
//     (usePoll),
//   - at once when tasks change (`version`, the same number the circle page
//     reloads on), when hidden chats lock or unlock, or when the circle list
//     changes,
//   - when you come back to the Circles tab, only if one of those changed
//     while you were away or the numbers are older than 5 minutes.
const BATCH = 3
const MAX_AGE = 300_000

export function useCircleCounts(circles: Circle[], enabled: boolean, version = 0): Map<number, RowCounts> {
  const [raw, setRaw] = useState<Map<number, { needs: number; open: number }>>(new Map())
  const [meetings, setMeetings] = useState<Meeting[]>([])
  const [unlockV, setUnlockV] = useState(0)
  useEffect(() => {
    const on = () => setUnlockV((v) => v + 1)
    window.addEventListener('wa.unlock-changed', on)
    return () => window.removeEventListener('wa.unlock-changed', on)
  }, [])

  // Which circles to ask: top level, and any circle with sub-circles.
  const askIds = useMemo(() => {
    const ids: number[] = []
    for (const c of circles) {
      if (c.archived_at) continue // archived circles are left out of counts
      const top = !c.parent_ids || c.parent_ids.length === 0
      if (top || (c.child_circles?.length ?? 0) > 0) ids.push(c.id)
    }
    return ids.sort((a, b) => a - b)
  }, [circles])
  const askKey = askIds.join(',')
  const key = `${askKey}|${version}|${unlockV}`

  const enabledRef = useRef(enabled)
  enabledRef.current = enabled
  const last = useRef({ key: '', at: 0 })
  const seq = useRef(0)

  const load = useCallback(async () => {
    if (!enabledRef.current || askIds.length === 0) return
    const my = ++seq.current
    last.current = { key, at: Date.now() }
    const out = new Map<number, { needs: number; open: number }>()
    // Only the newest load may write (an older one can end later).
    for (let i = 0; i < askIds.length; i += BATCH) {
      await Promise.all(
        askIds.slice(i, i + BATCH).map((id) =>
          api
            .circleHome(id, true)
            .then((h) => {
              out.set(id, { needs: h.counts.needs_you, open: h.counts.open_tasks.total })
              for (const ch of h.children || [])
                out.set(ch.id, { needs: ch.counts.needs_you, open: ch.counts.open_tasks.total })
            })
            .catch(() => {}),
        ),
      )
      if (my !== seq.current) return
    }
    setRaw(out)
    api
      .meetings({ upcoming: true })
      .then((m) => my === seq.current && setMeetings(m || []))
      .catch(() => {})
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
    // Next meeting per circle, rolled up to every parent above it. Like the
    // home API, nothing rolls up to or from an archived circle: it still
    // lists its parent (so Restore puts it back), but that link is skipped.
    const active = new Set(circles.filter((c) => !c.archived_at).map((c) => c.id))
    const parents = new Map<number, number[]>()
    for (const c of circles) parents.set(c.id, active.has(c.id) ? (c.parent_ids || []).filter((p) => active.has(p)) : [])
    const next = new Map<number, number>()
    const now = Date.now() / 1000
    for (const m of meetings) {
      const at = m.starts_at || 0
      if (!at || at < now) continue
      const seen = new Set<number>()
      const stack = (m.circles || []).map((c) => c.id)
      while (stack.length) {
        const id = stack.pop()!
        if (seen.has(id)) continue
        seen.add(id)
        const cur = next.get(id)
        if (cur == null || at < cur) next.set(id, at)
        stack.push(...(parents.get(id) || []))
      }
    }
    const out = new Map<number, RowCounts>()
    for (const c of circles) {
      const r = raw.get(c.id)
      out.set(c.id, {
        needs: r?.needs || undefined,
        open: r?.open || undefined,
        next: dayText(next.get(c.id)),
      })
    }
    return out
  }, [circles, raw, meetings])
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
