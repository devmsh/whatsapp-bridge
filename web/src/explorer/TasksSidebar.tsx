import { useMemo } from 'react'
import type { Circle, Task, TaskCounts } from '../api'
import { CircleTree, type RowCounts } from './circles/CircleTree'
import { isOpen, isUnsorted, RED_BADGE, taskCircleIdsAll, type TaskViewName, type TasksSelection } from './taskUtil'

export type { TasksSelection } from './taskUtil'

// The lists, in sidebar order. Overdue has a red count. Done and Not a task
// show no count. Maybe done shows only when it has tasks (or is open).
type ListDef = {
  view: TaskViewName
  label: string
  short: string
  dot: string
  count?: keyof TaskCounts
  red?: boolean
  onlyWhenSome?: boolean
}
const LISTS: ListDef[] = [
  { view: 'on_me', label: 'On me', short: 'On me', dot: '#00a884', count: 'on_me' },
  { view: 'asked_by_me', label: 'Asked by me', short: 'Asked by me', dot: '#6366f1', count: 'asked_by_me' },
  { view: 'team_client', label: 'Team (clients)', short: 'Team', dot: '#d97706', count: 'team_client' },
  { view: 'overdue', label: 'Overdue', short: 'Overdue', dot: '#ef4444', count: 'overdue', red: true },
  { view: 'maybe_done', label: 'Maybe done', short: 'Maybe done', dot: '#0ea5e9', count: 'maybe_done', onlyWhenSome: true },
  { view: 'unsorted', label: 'Unsorted', short: 'Unsorted', dot: 'var(--color-neutral-500)', onlyWhenSome: true },
  { view: 'done', label: 'Done', short: 'Done', dot: 'var(--color-neutral-600)' },
  { view: 'archived', label: 'Archived', short: 'Archived', dot: 'var(--color-neutral-600)' },
  { view: 'rejected', label: 'Not a task', short: 'Not a task', dot: 'var(--color-neutral-600)' },
]

// useCircleCounts counts open tasks per circle (rejected ones left out). A
// parent circle counts its sub-circles' tasks too (circle_ids_all), once
// each, so the number matches the list a click shows and the circle home.
export function useCircleCounts(tasks: Task[]) {
  return useMemo(() => {
    const m = new Map<number, number>()
    for (const t of tasks) {
      if (t.review_status === 'rejected' || !isOpen(t)) continue
      for (const id of new Set(taskCircleIdsAll(t))) m.set(id, (m.get(id) || 0) + 1)
    }
    return m
  }, [tasks])
}

// shownLists leaves out a list that shows only when it has tasks, unless it
// is the open one (so it does not vanish under you after the last click).
// Unsorted has no server count: it is counted from the tasks.
function shownLists(counts: TaskCounts | null, selected: TasksSelection, unsorted: number): ListDef[] {
  return LISTS.filter(
    (l) =>
      !l.onlyWhenSome ||
      (l.count && counts && counts[l.count] > 0) ||
      (l.view === 'unsorted' && unsorted > 0) ||
      (selected.kind === 'view' && selected.view === l.view),
  )
}
const countOf = (l: ListDef, counts: TaskCounts | null, unsorted: number) =>
  l.view === 'unsorted' ? unsorted : l.count && counts ? counts[l.count] : 0
const useUnsorted = (tasks: Task[]) => useMemo(() => tasks.filter(isUnsorted).length, [tasks])

const same = (a: TasksSelection, b: TasksSelection) =>
  a.kind === b.kind && (a.kind === 'circle' ? a.id === (b as { id: number }).id : a.view === (b as { view: string }).view)

// TasksSidebar is the left column of the Tasks page.
export function TasksSidebar({
  tasks,
  counts,
  circles,
  scope,
  selected,
  onSelect,
}: {
  tasks: Task[]
  counts: TaskCounts | null
  circles: Circle[]
  /** Focus is on: only these circles (the Focus circle and its sub-circles)
      in the tree. `tasks` and `counts` are already cut down by Explorer. */
  scope?: Set<number> | null
  selected: TasksSelection
  onSelect: (s: TasksSelection) => void
}) {
  const byCircle = useCircleCounts(tasks)
  const unsorted = useUnsorted(tasks)
  // Under Focus a task also counts for the circles above X (circle_ids_all),
  // so keep the tree to X and its sub-circles: X sits at the top.
  const treeCircles = useMemo(() => (scope ? circles.filter((c) => scope.has(c.id)) : circles), [circles, scope])
  // Only circles with open tasks, shown as the shared tree (their parents
  // stay, so a sub-circle still sits under its parent).
  const withTasks = useMemo(
    () => new Set([...byCircle].filter(([id, n]) => n > 0 && (!scope || scope.has(id))).map(([id]) => id)),
    [byCircle, scope],
  )
  // The count on a row is the open tasks of the circle and its sub-circles
  // (already rolled up by circle_ids_all).
  const treeCounts = useMemo(() => {
    const m = new Map<number, RowCounts>()
    for (const [id, n] of byCircle) if (n > 0) m.set(id, { open: n })
    return m
  }, [byCircle])
  return (
    <nav aria-label="Task lists" className="flex min-h-0 flex-1 flex-col overflow-y-auto py-2">
      {shownLists(counts, selected, unsorted).map((l) => (
        <div key={l.view}>
          {l.view === 'done' && <div className="mx-3 my-1.5 h-px bg-neutral-800" />}
          <Row
            label={l.label}
            dot={l.dot}
            count={countOf(l, counts, unsorted)}
            red={l.red}
            active={same(selected, { kind: 'view', view: l.view })}
            onClick={() => onSelect({ kind: 'view', view: l.view })}
          />
        </div>
      ))}
      {withTasks.size > 0 && (
        <>
          <h4 className="px-3 pb-1 pt-3 text-[11px] font-semibold text-neutral-500">Circles</h4>
          <CircleTree
            circles={treeCircles}
            only={withTasks}
            counts={treeCounts}
            selectedId={selected.kind === 'circle' ? selected.id : null}
            search={withTasks.size > 8}
            label="Filter tasks by circle"
            onSelect={(id) => onSelect({ kind: 'circle', id })}
          />
        </>
      )}
    </nav>
  )
}

function Row({
  label,
  dot,
  count,
  active,
  red,
  onClick,
}: {
  label: string
  dot: string
  count: number
  active?: boolean
  red?: boolean
  onClick: () => void
}) {
  return (
    <button
      onClick={onClick}
      aria-current={active ? 'page' : undefined}
      className={
        'flex w-full items-center gap-2 px-3 py-[7px] text-start text-[13.5px] transition ' +
        (active ? 'bg-neutral-800 font-semibold text-neutral-100' : 'text-neutral-300 hover:bg-neutral-900')
      }
    >
      <span className="h-[9px] w-[9px] shrink-0 rounded-full" style={{ background: dot }} />
      <span dir="auto" className="min-w-0 flex-1 truncate">
        {label}
      </span>
      {count > 0 && (
        <span
          className={
            'shrink-0 rounded-full px-[7px] py-px text-[11px] font-semibold ' +
            (red ? RED_BADGE : active ? 'bg-neutral-700 text-neutral-200' : 'bg-neutral-800 text-neutral-400')
          }
        >
          {count}
        </span>
      )}
    </button>
  )
}

// TaskChips is the one-row version of the sidebar for a narrow window.
// Circles come after the lists.
export function TaskChips({
  tasks,
  counts,
  circles,
  scope,
  selected,
  onSelect,
}: {
  tasks: Task[]
  counts: TaskCounts | null
  circles: Circle[]
  /** Focus is on: only these circles get a chip. */
  scope?: Set<number> | null
  selected: TasksSelection
  onSelect: (s: TasksSelection) => void
}) {
  const byCircle = useCircleCounts(tasks)
  const unsorted = useUnsorted(tasks)
  const chip = (key: string, label: string, n: number, sel: TasksSelection) => {
    const on = same(selected, sel)
    return (
      <button
        key={key}
        onClick={() => onSelect(sel)}
        aria-pressed={on}
        className={
          'shrink-0 whitespace-nowrap rounded-full px-2.5 py-1 text-xs ' +
          (on ? 'bg-emerald-600 font-semibold text-white' : 'bg-neutral-800 text-neutral-300')
        }
      >
        <span dir="auto">{label}</span>
        {n > 0 && <span className="ms-[3px] opacity-75">{n}</span>}
      </button>
    )
  }
  return (
    <div role="toolbar" aria-label="Task lists" className="flex gap-1.5 overflow-x-auto border-b border-neutral-800 px-3 py-2 [scrollbar-width:none]">
      {shownLists(counts, selected, unsorted).map((l) => chip(l.view, l.short, countOf(l, counts, unsorted), { kind: 'view', view: l.view }))}
      {circles
        .filter((c) => (byCircle.get(c.id) || 0) > 0 && (!scope || scope.has(c.id)))
        .map((c) => chip('c' + c.id, c.name, 0, { kind: 'circle', id: c.id }))}
    </div>
  )
}
