import { useEffect, useMemo, useRef, useState, type ReactNode } from 'react'
import { api, type Circle } from '../../api'
import { buildCircleTree, circlePath, type CircleNode } from '../circleTree'
import { clockTime } from '../format'
import { isArchived } from './archive'

// CircleTree is the one circle tree of the app. Every place that lists
// circles uses it: the Circles page, the Focus switcher, the Tasks sidebar,
// the "add a sub-circle" list, and the chat circle picker.
//
// Two modes:
//   - "navigate": a click opens (or filters by) one circle. The open one is
//     highlighted.
//   - "pick": every row has a checkbox; a click adds or removes.
//
// It has a search box, an optional "Recent" section (kept on the server),
// counts per row, fold/unfold, and the keyboard: ↑ ↓ move, → ← unfold/fold,
// Enter picks, Esc clears the search and then calls onEscape.
//
// Archived circles are left out of every tree. Only the Circles page (the
// tree with "Recent") shows them, in a folded "Archived (N)" section at the
// bottom. In pick mode an archived circle that is ticked stays, so it can be
// unticked.
//
// The counts sit in fixed columns at the end of each row (needs you, open
// tasks, next meeting), so they line up at every depth. A column that no row
// uses is left out, so the names get the space.

/** Counts on one row. A missing number hides its pill. */
export interface RowCounts {
  needs?: number
  open?: number
  /** Short text for the next meeting, like "Tue" or "14:00". */
  next?: string
}

type Row =
  | { kind: 'node'; key: string; node: CircleNode; hasKids: boolean; open: boolean }
  | { kind: 'flat'; key: string; circle: Circle; sub?: string }

export interface CircleTreeProps {
  circles: Circle[]
  mode?: 'navigate' | 'pick'
  onSelect: (id: number) => void
  /** navigate: the open circle. */
  selectedId?: number | null
  /** pick: the circles that are ticked. */
  checked?: Set<number>
  /** Rows waiting for a save. */
  busy?: Set<number>
  /** Rows you cannot pick, with the reason shown on hover. */
  disabled?: Map<number, string>
  /** Counts per row. When not given, the circle's own API fields are used. */
  counts?: Map<number, RowCounts>
  /** Show only these circles (and the parents above them). */
  only?: Set<number>
  /** Show the "Recent" section (navigate mode). */
  showRecent?: boolean
  /** Show archived circles in a folded section at the bottom. Default: on
   *  when showRecent is on (the Circles page), off everywhere else. */
  showArchived?: boolean
  /** Save a picked circle as recent (when it opens a circle). */
  recordRecent?: boolean
  search?: boolean
  autoFocus?: boolean
  onEscape?: () => void
  label?: string
  emptyText?: ReactNode
  /** Small buttons at the end of a tree row (shown on hover and focus).
   *  They sit next to the row, not inside it. Give each button the tabIndex
   *  you get: only the row that holds the tree's Tab stop has tabbable
   *  buttons, so the tree stays one Tab stop plus that row's buttons. */
  rowActions?: (n: CircleNode, tabIndex: 0 | -1) => ReactNode
  /** Something to show just under a tree row (like a "new sub-circle" box). */
  afterRow?: (n: CircleNode) => ReactNode
  /** Drag a row onto another to move it there. */
  drag?: {
    onMove: (childId: number, fromParentId: number | null, toParentId: number | null) => void
  }
  /** Class for the scroll area. */
  listClassName?: string
}

// nextLabel turns a unix time into "14:00" today, else a short day name.
function nextLabel(ts?: number | null): string | undefined {
  if (!ts) return undefined
  const d = new Date(ts * 1000)
  const now = new Date()
  if (d.toDateString() === now.toDateString()) return clockTime(ts)
  const days = (d.getTime() - now.getTime()) / 86400000
  if (days > 0 && days < 6) return d.toLocaleDateString(undefined, { weekday: 'short' })
  return d.toLocaleDateString(undefined, { day: 'numeric', month: 'short' })
}

function apiCounts(c: Circle): RowCounts {
  return {
    needs: c.counts?.needs_you,
    open: c.counts?.open_tasks,
    next: nextLabel(c.next_meeting_at),
  }
}

function byName(a: Circle, b: Circle) {
  return a.name.localeCompare(b.name)
}

// prune keeps a node when it, or something under it, is in `only`.
function prune(nodes: CircleNode[], only: Set<number>): CircleNode[] {
  const out: CircleNode[] = []
  for (const n of nodes) {
    const kids = prune(n.children, only)
    if (only.has(n.circle.id) || kids.length) out.push({ ...n, children: kids })
  }
  return out
}

export function CircleTree({
  circles,
  mode = 'navigate',
  onSelect,
  selectedId = null,
  checked,
  busy,
  disabled,
  counts,
  only,
  showRecent = false,
  showArchived,
  recordRecent = false,
  search = true,
  autoFocus = false,
  onEscape,
  label = 'Circles',
  emptyText = 'No circles yet.',
  rowActions,
  afterRow,
  drag,
  listClassName = '',
}: CircleTreeProps) {
  const [q, setQ] = useState('')
  const [collapsed, setCollapsed] = useState<Set<number>>(new Set())
  const [recent, setRecent] = useState<number[]>([])
  const [activeKey, setActiveKey] = useState<string | null>(null)
  const [dragging, setDragging] = useState<{ id: number; from: number | null } | null>(null)
  const [archOpen, setArchOpen] = useState(false)
  const [overKey, setOverKey] = useState<string | null>(null)
  const inputRef = useRef<HTMLInputElement>(null)
  const rowRefs = useRef(new Map<string, HTMLDivElement>())

  // Recent circles come from the server. If the call fails (an older bridge),
  // the section just stays hidden.
  useEffect(() => {
    if (!showRecent) return
    let cancel = false
    api
      .recentCircles()
      .then((ids) => !cancel && setRecent(ids))
      .catch(() => {})
    // A circle home that opens records the visit and sends the new list.
    function onRecent(e: Event) {
      const ids = (e as CustomEvent<number[]>).detail
      if (Array.isArray(ids)) setRecent(ids)
    }
    window.addEventListener('wa.circles-recent', onRecent)
    return () => {
      cancel = true
      window.removeEventListener('wa.circles-recent', onRecent)
    }
  }, [showRecent])

  // live: the circles of the tree. archived: the folded section.
  const withArchived = showArchived ?? (showRecent && mode === 'navigate')
  const live = useMemo(
    () => circles.filter((c) => !isArchived(c) || (mode === 'pick' && !!checked?.has(c.id))),
    [circles, mode, checked],
  )
  const archived = useMemo(
    () => (withArchived ? circles.filter((c) => isArchived(c) && (!only || only.has(c.id))).sort(byName) : []),
    [circles, withArchived, only],
  )
  // Opening an archived circle (by URL) unfolds the section, so its row shows.
  useEffect(() => {
    if (selectedId != null && archived.some((c) => c.id === selectedId)) setArchOpen(true)
  }, [selectedId, archived])

  const byId = useMemo(() => new Map(live.map((c) => [c.id, c])), [live])
  const tree = useMemo(() => {
    const t = buildCircleTree(live)
    return only ? prune(t, only) : t
  }, [live, only])

  const needle = q.trim().toLowerCase()
  const rows: Row[] = useMemo(() => {
    if (needle) {
      return [...live, ...archived]
        .filter((c) => (!only || only.has(c.id)) && c.name.toLowerCase().includes(needle))
        .sort((a, b) => {
          const sa = a.name.toLowerCase().startsWith(needle) ? 0 : 1
          const sb = b.name.toLowerCase().startsWith(needle) ? 0 : 1
          return sa - sb || a.name.localeCompare(b.name)
        })
        .map((c) => ({
          kind: 'flat' as const,
          key: 'q' + c.id,
          circle: c,
          sub: isArchived(c) ? 'Archived' : circlePath(live, c.id).join(' › ') || 'Top level',
        }))
    }
    const out: Row[] = []
    if (showRecent && mode === 'navigate') {
      for (const id of recent) {
        const c = byId.get(id)
        if (c && (!only || only.has(id))) out.push({ kind: 'flat', key: 'r' + id, circle: c })
      }
    }
    const visit = (n: CircleNode) => {
      const hasKids = n.children.length > 0
      const open = hasKids && !collapsed.has(n.circle.id)
      out.push({ kind: 'node', key: n.key, node: n, hasKids, open })
      if (open) n.children.forEach(visit)
    }
    tree.forEach(visit)
    if (archOpen) for (const c of archived) out.push({ kind: 'flat', key: 'a' + c.id, circle: c })
    return out
  }, [needle, live, archived, archOpen, only, showRecent, mode, recent, byId, tree, collapsed])

  const recentCount = !needle ? rows.filter((r) => r.key[0] === 'r').length : 0
  // Rows before the "Archived" section.
  const mainCount = needle ? rows.length : rows.length - (archOpen ? archived.length : 0)

  // Which count columns any row uses. The same for every row, so they line up.
  const cols = useMemo(() => {
    const on = { needs: false, open: false, next: false }
    for (const c of live) {
      const n = counts?.get(c.id) ?? apiCounts(c)
      if (n.needs) on.needs = true
      if (n.open) on.open = true
      if (n.next) on.next = true
    }
    return on
  }, [live, counts])
  const activeIndex = Math.max(
    0,
    rows.findIndex((r) => r.key === activeKey),
  )
  // The row that takes Tab focus: the active one, else the open circle.
  const tabKey =
    rows.find((r) => r.key === activeKey)?.key ??
    rows.find((r) => (r.kind === 'node' ? r.node.circle.id : r.circle.id) === selectedId)?.key ??
    rows[0]?.key

  function rowCircle(r: Row): Circle {
    return r.kind === 'node' ? r.node.circle : r.circle
  }

  function focusRow(i: number) {
    const r = rows[Math.max(0, Math.min(rows.length - 1, i))]
    if (!r) return
    setActiveKey(r.key)
    rowRefs.current.get(r.key)?.focus()
  }

  function setFold(id: number, fold: boolean) {
    setCollapsed((s) => {
      const n = new Set(s)
      if (fold) n.add(id)
      else n.delete(id)
      return n
    })
  }

  function pick(c: Circle) {
    if (disabled?.has(c.id) || busy?.has(c.id)) return
    if (mode === 'navigate' && recordRecent) {
      // Shown at once. The circle home that opens saves the visit.
      setRecent((r) => [c.id, ...r.filter((x) => x !== c.id)].slice(0, 5))
    }
    onSelect(c.id)
  }

  function onKeyDown(e: React.KeyboardEvent) {
    const inInput = e.target === inputRef.current
    // Only the search box and the rows use the tree keys. Keys from other
    // things in the tree (row buttons, the "new sub-circle" box) are theirs.
    if (!inInput && (e.target as HTMLElement).getAttribute?.('role') !== 'treeitem') return
    const r = rows[activeIndex]
    switch (e.key) {
      case 'ArrowDown':
        e.preventDefault()
        focusRow(inInput ? 0 : activeIndex + 1)
        return
      case 'ArrowUp':
        e.preventDefault()
        if (!inInput && activeIndex === 0 && search) inputRef.current?.focus()
        else if (!inInput) focusRow(activeIndex - 1)
        return
      case 'Home':
        if (inInput) return
        e.preventDefault()
        focusRow(0)
        return
      case 'End':
        if (inInput) return
        e.preventDefault()
        focusRow(rows.length - 1)
        return
      case 'ArrowRight':
      case 'ArrowLeft': {
        if (inInput || !r || r.kind !== 'node') return
        e.preventDefault()
        // In a right-to-left page the arrows swap.
        const rtl = getComputedStyle(e.currentTarget).direction === 'rtl'
        const unfold = (e.key === 'ArrowRight') !== rtl
        if (unfold && r.hasKids && !r.open) setFold(r.node.circle.id, false)
        else if (!unfold && r.open) setFold(r.node.circle.id, true)
        else if (!unfold && r.node.parentId != null) {
          const pi = rows.findIndex((x) => x.kind === 'node' && x.key === r.key.split('/').slice(0, -1).join('/'))
          if (pi >= 0) focusRow(pi)
        }
        return
      }
      case 'Enter':
      case ' ':
        if (inInput && e.key === ' ') return
        if (inInput && rows.length === 0) return
        e.preventDefault()
        if (r) pick(rowCircle(inInput ? rows[0] : r))
        return
      case 'Escape':
        if (q) {
          // Clearing the search is not an overlay. With no onEscape (the
          // tree is on a page, not in a popup), let the Esc go on, so the
          // privacy relock still fires.
          if (onEscape) {
            e.preventDefault()
            e.stopPropagation()
          }
          setQ('')
          inputRef.current?.focus()
        } else if (onEscape) {
          e.preventDefault()
          e.stopPropagation()
          onEscape()
        }
        return
    }
  }

  function renderCounts(c: Circle) {
    // An archived circle is left out of counts: its columns stay empty.
    const n: RowCounts = isArchived(c) ? {} : counts?.get(c.id) ?? apiCounts(c)
    const parts: string[] = []
    if (n.needs) parts.push(`${n.needs} need you`)
    if (n.open) parts.push(`${n.open} open tasks`)
    if (n.next) parts.push(`next meeting ${n.next}`)
    const any = cols.needs || cols.open || cols.next
    return {
      text: parts.join(', '),
      node: any ? (
        <span className="flex shrink-0 items-center gap-1" aria-hidden="true">
          {cols.needs && (
            <span className="flex w-[30px] justify-end">
              {!!n.needs && (
                <span title={`${n.needs} need you`} className="min-w-[18px] rounded-full bg-red-500/15 px-1 text-center text-[11px] font-bold leading-[18px] text-red-400">
                  {n.needs}
                </span>
              )}
            </span>
          )}
          {cols.open && (
            <span className="flex w-[30px] justify-end">
              {!!n.open && (
                <span title={`${n.open} open tasks`} className="min-w-[18px] rounded-full bg-neutral-800 px-1 text-center text-[11px] font-bold leading-[18px] text-neutral-300">
                  {n.open}
                </span>
              )}
            </span>
          )}
          {cols.next && (
            <span title={n.next ? 'Next meeting' : undefined} className="w-[42px] truncate text-end text-[11px] text-neutral-400">
              {n.next}
            </span>
          )}
        </span>
      ) : null,
    }
  }

  function renderRow(r: Row, i: number) {
    const c = rowCircle(r)
    const node = r.kind === 'node' ? r.node : null
    const depth = node ? node.depth : 0
    const isOn = mode === 'navigate' && c.id === selectedId
    const isChecked = mode === 'pick' && !!checked?.has(c.id)
    const off = disabled?.get(c.id)
    const isBusy = !!busy?.has(c.id)
    const cnt = renderCounts(c)
    const canDrag = !!drag && !!node && !needle
    const isOver = overKey === r.key
    const name =
      c.name + (cnt.text ? `, ${cnt.text}` : '') + (off ? `, ${off}` : '') + (isBusy ? ', saving' : '')

    const acts = node && rowActions ? rowActions(node, r.key === tabKey ? 0 : -1) : null

    return (
      <div key={r.key}>
        <div className="group relative flex items-center">
          <div
            ref={(el) => {
              if (el) rowRefs.current.set(r.key, el)
              else rowRefs.current.delete(r.key)
            }}
            role="treeitem"
            aria-level={depth + 1}
            aria-label={name}
            aria-selected={mode === 'navigate' ? isOn : undefined}
            aria-checked={mode === 'pick' ? isChecked : undefined}
            aria-expanded={r.kind === 'node' && r.hasKids ? r.open : undefined}
            aria-disabled={off || isBusy ? true : undefined}
            tabIndex={r.key === tabKey ? 0 : -1}
            title={off}
            onFocus={() => setActiveKey(r.key)}
            onClick={() => {
              setActiveKey(r.key)
              pick(c)
            }}
            draggable={canDrag}
            onDragStart={(e) => {
              if (!node) return
              e.dataTransfer.setData('text/plain', String(c.id))
              e.dataTransfer.effectAllowed = 'move'
              setDragging({ id: c.id, from: node.parentId })
            }}
            onDragEnd={() => {
              setDragging(null)
              setOverKey(null)
            }}
            onDragOver={(e) => {
              if (dragging && node && dragging.id !== c.id) {
                e.preventDefault()
                setOverKey(r.key)
              }
            }}
            onDragLeave={() => setOverKey((k) => (k === r.key ? null : k))}
            onDrop={(e) => {
              e.preventDefault()
              const d = dragging
              setDragging(null)
              setOverKey(null)
              if (d && drag && d.id !== c.id && d.from !== c.id) drag.onMove(d.id, d.from, c.id)
            }}
            style={{ paddingInlineStart: 8 + depth * 16 }}
            className={
              'flex min-h-[34px] min-w-0 flex-1 cursor-pointer select-none items-center gap-2 rounded-lg pe-2 text-start text-sm outline-none transition focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-emerald-500 ' +
              (isOver
                ? 'bg-emerald-500/10 ring-2 ring-inset ring-emerald-500'
                : isOn
                  ? 'bg-neutral-800 font-semibold text-neutral-100'
                  : (isArchived(c) ? 'text-neutral-400' : 'text-neutral-200') + ' hover:bg-neutral-900') +
              (off || isBusy ? ' cursor-default opacity-50' : '') +
              (dragging?.id === c.id ? ' opacity-50' : '')
            }
          >
            <span
              aria-hidden="true"
              onClick={(e) => {
                if (r.kind !== 'node' || !r.hasKids) return
                e.stopPropagation()
                setFold(c.id, r.open)
              }}
              className={
                'grid h-4 w-4 shrink-0 place-items-center text-[10px] text-neutral-500 hover:text-neutral-200 ' +
                (r.kind === 'node' && r.open ? 'rotate-90' : 'rtl:-scale-x-100')
              }
            >
              {r.kind === 'node' && r.hasKids ? '▶' : ''}
            </span>
            {mode === 'pick' && (
              <span
                aria-hidden="true"
                className={
                  'flex h-4 w-4 shrink-0 items-center justify-center rounded border text-[11px] ' +
                  (isChecked ? 'border-emerald-500 bg-emerald-500 text-neutral-950' : 'border-neutral-600')
                }
              >
                {isChecked ? '✓' : ''}
              </span>
            )}
            <span className="h-2.5 w-2.5 shrink-0 rounded-full" style={{ backgroundColor: c.color || '#737373' }} />
            <span className="min-w-0 flex-1" title={off ? undefined : c.name}>
              <span className="block truncate">
                <bdi>{c.name}</bdi>
              </span>
              {r.kind === 'flat' && r.sub && (
                <span className="block truncate text-[11.5px] font-normal text-neutral-500">
                  <bdi>{r.sub}</bdi>
                </span>
              )}
            </span>
            {isBusy && <span className="shrink-0 text-xs text-neutral-500">…</span>}
            {cnt.node}
          </div>
          {acts && (
            // Over the end of the row, not beside it: the buttons take no
            // width, so every row has the same room for its name and counts.
            <span className="pointer-events-none absolute end-1 top-1/2 flex -translate-y-1/2 items-center gap-0.5 rounded-md bg-neutral-900 ps-1 opacity-0 transition group-focus-within:pointer-events-auto group-focus-within:opacity-100 group-hover:pointer-events-auto group-hover:opacity-100">
              {acts}
            </span>
          )}
        </div>
        {node && afterRow?.(node)}
        {i === recentCount - 1 && <div className="px-2 pb-1 pt-3 text-[11px] font-semibold uppercase tracking-wide text-neutral-500">All circles</div>}
      </div>
    )
  }

  return (
    <div className="flex min-h-0 flex-1 flex-col" onKeyDown={onKeyDown}>
      {search && (
        <div className="px-2 pb-1.5">
          <input
            ref={inputRef}
            autoFocus={autoFocus}
            value={q}
            onChange={(e) => {
              setQ(e.target.value)
              setActiveKey(null)
            }}
            placeholder="Search circles"
            aria-label="Search circles"
            className="w-full rounded-lg border border-neutral-700 bg-neutral-950 px-3 py-1.5 text-sm outline-none placeholder:text-neutral-500 focus:border-neutral-500"
          />
        </div>
      )}
      <div role="tree" aria-label={label} aria-multiselectable={mode === 'pick' || undefined} className={'min-h-0 flex-1 overflow-y-auto px-1 ' + listClassName}>
        {needle && (
          <div className="px-2 pb-1 pt-1 text-[11px] font-semibold uppercase tracking-wide text-neutral-500">
            {rows.length} found
          </div>
        )}
        {!needle && recentCount > 0 && (
          <div className="px-2 pb-1 pt-1 text-[11px] font-semibold uppercase tracking-wide text-neutral-500">Recent</div>
        )}
        {live.length + archived.length === 0 ? (
          <div className="p-4 text-center text-xs text-neutral-500">{emptyText}</div>
        ) : needle && rows.length === 0 ? (
          <div className="p-3 text-center text-xs text-neutral-500">
            No circle called “<bdi>{q.trim()}</bdi>”.
          </div>
        ) : (
          <>
            {rows.slice(0, mainCount).map((r, i) => renderRow(r, i))}
            {!needle && archived.length > 0 && (
              <button
                type="button"
                onClick={() => setArchOpen((o) => !o)}
                aria-expanded={archOpen}
                className="mt-2 flex w-full items-center gap-2 rounded-lg px-2 py-1.5 text-start text-[11px] font-semibold uppercase tracking-wide text-neutral-500 hover:bg-neutral-900 hover:text-neutral-300"
              >
                <span aria-hidden="true" className={'grid h-4 w-4 place-items-center text-[10px] ' + (archOpen ? 'rotate-90' : 'rtl:-scale-x-100')}>
                  ▶
                </span>
                Archived ({archived.length})
              </button>
            )}
            {rows.slice(mainCount).map((r, j) => renderRow(r, mainCount + j))}
          </>
        )}
        {drag && dragging && dragging.from != null && (
          <div
            onDragOver={(e) => {
              e.preventDefault()
              setOverKey('top')
            }}
            onDragLeave={() => setOverKey((k) => (k === 'top' ? null : k))}
            onDrop={(e) => {
              e.preventDefault()
              const d = dragging
              setDragging(null)
              setOverKey(null)
              if (d) drag.onMove(d.id, d.from, null)
            }}
            className={
              'mx-1 mt-2 rounded-lg border border-dashed px-3 py-3 text-center text-xs ' +
              (overKey === 'top' ? 'border-emerald-500 bg-emerald-500/10 text-emerald-300' : 'border-neutral-700 text-neutral-400')
            }
          >
            Drop here to move to the top level
          </div>
        )}
      </div>
    </div>
  )
}
