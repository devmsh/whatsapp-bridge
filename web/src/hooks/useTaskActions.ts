import { useCallback, useEffect, useRef, useState } from 'react'
import { api, type Task } from '../api'

export interface TaskToast {
  msg: string
  undo?: () => void
}

// useTaskActions holds the quick actions shared by the Tasks page and the
// chat tasks panel: Done, Not a task, Bring back, each with an Undo toast.
//
// Changes show at once (an override on top of the loaded list) and the list
// is reloaded after the server answers. A row that just changed lingers for a
// moment, so you see what happened before it leaves the list.
export function useTaskActions(tasks: Task[], onChanged: () => void) {
  const [overrides, setOverrides] = useState<Record<number, Partial<Task>>>({})
  const [linger, setLinger] = useState<Set<number>>(new Set())
  const [leaving, setLeaving] = useState<Set<number>>(new Set())
  const [toast, setToastState] = useState<TaskToast | null>(null)
  const timer = useRef<number | undefined>(undefined)

  // Fresh data from the server wins over the local overrides.
  useEffect(() => {
    setOverrides({})
  }, [tasks])

  const setToast = useCallback((t: TaskToast | null) => {
    window.clearTimeout(timer.current)
    setToastState(t)
    if (t) timer.current = window.setTimeout(() => setToastState(null), 6000)
  }, [])
  useEffect(() => () => window.clearTimeout(timer.current), [])

  const patch = (id: number, p: Partial<Task>) => setOverrides((o) => ({ ...o, [id]: { ...o[id], ...p } }))
  const hold = (id: number, ms: number) => {
    setLinger((s) => new Set(s).add(id))
    window.setTimeout(() => {
      setLeaving((s) => new Set(s).add(id))
      window.setTimeout(() => {
        setLinger((s) => {
          const n = new Set(s)
          n.delete(id)
          return n
        })
        setLeaving((s) => {
          const n = new Set(s)
          n.delete(id)
          return n
        })
      }, 220)
    }, ms)
  }

  const run = async (fn: () => Promise<unknown>) => {
    try {
      await fn()
    } catch (e) {
      setToast({ msg: 'Could not save: ' + (e as Error).message })
    }
    onChanged()
  }

  const toggleDone = useCallback(
    (t: Task) => {
      const was = t.status === 'done'
      const next = was ? 'open' : 'done'
      patch(t.id, { status: next, review_status: 'accepted' })
      hold(t.id, 1200)
      void run(() => api.updateTask(t.id, { status: next }))
      if (!was)
        setToast({
          msg: 'Marked done.',
          undo: () => {
            patch(t.id, { status: t.status })
            setToast(null)
            void run(() => api.updateTask(t.id, { status: t.status }))
          },
        })
    },
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [onChanged, setToast],
  )

  const reject = useCallback(
    (t: Task) => {
      // Rejected at once; the row lingers only for its leave animation.
      patch(t.id, { review_status: 'rejected' })
      setLinger((s) => new Set(s).add(t.id))
      setLeaving((s) => new Set(s).add(t.id))
      window.setTimeout(() => {
        setLinger((s) => {
          const n = new Set(s)
          n.delete(t.id)
          return n
        })
        setLeaving((s) => {
          const n = new Set(s)
          n.delete(t.id)
          return n
        })
      }, 220)
      void run(() => api.reviewTask(t.id, 'rejected'))
      setToast({
        msg: 'Moved to Not a task.',
        undo: () => {
          patch(t.id, { review_status: 'pending_review' })
          setToast(null)
          void run(() => api.reviewTask(t.id, 'pending_review'))
        },
      })
    },
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [onChanged, setToast],
  )

  const restore = useCallback(
    (t: Task) => {
      patch(t.id, { review_status: 'pending_review' })
      void run(() => api.reviewTask(t.id, 'pending_review'))
      setToast({
        msg: 'Put back in its list.',
        undo: () => {
          patch(t.id, { review_status: 'rejected' })
          setToast(null)
          void run(() => api.reviewTask(t.id, 'rejected'))
        },
      })
    },
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [onChanged, setToast],
  )

  // bringBack moves an archived task back to open. The server gives it 90
  // new days. No Undo: the sweep archives it again only after 90 days.
  const bringBack = useCallback(
    (t: Task) => {
      patch(t.id, { status: 'open' })
      hold(t.id, 1200)
      void run(() => api.bringBackTask(t.id))
      setToast({ msg: 'Brought back. It has 90 new days.' })
    },
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [onChanged, setToast],
  )

  // view applies the overrides to the loaded list.
  const view = tasks.map((t) => (overrides[t.id] ? { ...t, ...overrides[t.id] } : t))
  return { view, linger, leaving, toast, setToast, toggleDone, reject, restore, bringBack }
}
