import { useCallback, useMemo, useState } from 'react'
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
// covers every row. Each call is small and fast (about 50 ms). Polled every
// 5 minutes, and only while the app is visible (usePoll).
export function useCircleCounts(circles: Circle[], enabled: boolean): Map<number, RowCounts> {
  const [raw, setRaw] = useState<Map<number, { needs: number; open: number }>>(new Map())
  const [meetings, setMeetings] = useState<Meeting[]>([])

  // Which circles to ask: top level, and any circle with sub-circles.
  const askIds = useMemo(() => {
    const ids: number[] = []
    for (const c of circles) {
      const top = !c.parent_ids || c.parent_ids.length === 0
      if (top || (c.child_circles?.length ?? 0) > 0) ids.push(c.id)
    }
    return ids.sort((a, b) => a - b)
  }, [circles])
  const askKey = askIds.join(',')

  const load = useCallback(async () => {
    if (!enabled || askIds.length === 0) return
    const out = new Map<number, { needs: number; open: number }>()
    await Promise.all(
      askIds.map((id) =>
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
    setRaw(out)
    api
      .meetings({ upcoming: true })
      .then((m) => setMeetings(m || []))
      .catch(() => {})
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [enabled, askKey])
  usePoll(load, 300_000, [load])

  return useMemo(() => {
    // Next meeting per circle, rolled up to every parent above it.
    const parents = new Map<number, number[]>()
    for (const c of circles) parents.set(c.id, c.parent_ids || [])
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
