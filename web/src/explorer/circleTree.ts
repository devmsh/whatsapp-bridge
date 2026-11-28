import type { Circle } from '../api'

// This file is the one place that turns the flat circle list into a tree.
// Every circle tree and picker in the app uses it.
//
// Circles are a graph, not a strict tree: a circle can sit under more than one
// parent, and a bad edge could form a loop. The walk below keeps the path it
// came from, so a loop can never recurse forever. Anything never reached (an
// orphan, or a member of a cycle) is added at the end as a top-level row, so a
// circle can never vanish.

export interface CircleNode {
  circle: Circle
  depth: number
  /** The parent on this path, or null at the top level. */
  parentId: number | null
  /** Unique per place in the tree: a circle with two parents shows twice. */
  key: string
  children: CircleNode[]
}

function byName(a: Circle, b: Circle) {
  return a.name.localeCompare(b.name)
}

// buildCircleTree returns the top-level nodes, each with its children, sorted
// by name at every level.
export function buildCircleTree(circles: Circle[]): CircleNode[] {
  const byId = new Map(circles.map((c) => [c.id, c]))
  const isChild = new Set<number>()
  for (const c of circles) for (const id of c.child_circles || []) if (byId.has(id)) isChild.add(id)

  const placed = new Set<number>()
  function walk(c: Circle, depth: number, parentId: number | null, path: number[]): CircleNode {
    placed.add(c.id)
    const here = [...path, c.id]
    const kids = (c.child_circles || [])
      .map((id) => byId.get(id))
      .filter((x): x is Circle => !!x && !here.includes(x.id))
      .sort(byName)
    return {
      circle: c,
      depth,
      parentId,
      key: here.join('/'),
      children: kids.map((k) => walk(k, depth + 1, c.id, here)),
    }
  }

  const roots = circles
    .filter((c) => !isChild.has(c.id))
    .sort(byName)
    .map((c) => walk(c, 0, null, []))
  for (const c of [...circles].sort(byName)) {
    if (!placed.has(c.id)) roots.push(walk(c, 0, null, []))
  }
  return roots
}

// descendantIds returns every circle under id (not id itself), loop-safe.
// It follows every stored link, archived circles too, so a loop check sees
// the links that come back on Restore.
export function descendantIds(circles: Circle[], id: number): Set<number> {
  return walkDown(circles, id, false)
}

// scopeIds is the circle and every circle under it, as the filters and
// roll-ups count them. Like the server (LoadCircleGraph), it skips any link
// to or from an archived circle: an archived circle stands alone.
export function scopeIds(circles: Circle[], id: number): Set<number> {
  const out = walkDown(circles, id, true)
  out.add(id)
  return out
}

const archived = (c?: Circle) => !!c && (c.archived_at ?? 0) > 0

function walkDown(circles: Circle[], id: number, activeOnly: boolean): Set<number> {
  const byId = new Map(circles.map((c) => [c.id, c]))
  const out = new Set<number>()
  const kids = (x: number) => {
    const c = byId.get(x)
    if (!activeOnly) return c?.child_circles || []
    if (!c || archived(c)) return []
    return (c.child_circles || []).filter((k) => byId.has(k) && !archived(byId.get(k)))
  }
  const stack = [...kids(id)]
  while (stack.length) {
    const x = stack.pop()!
    if (x === id || out.has(x)) continue
    out.add(x)
    stack.push(...kids(x))
  }
  return out
}

// circlePath returns the names from the top down to the circle's parent, by
// the first parent at each step ("OneStudio › ID8"). Empty at the top level.
export function circlePath(circles: Circle[], id: number): string[] {
  const byId = new Map(circles.map((c) => [c.id, c]))
  const parentOf = new Map<number, number>()
  for (const c of circles) for (const k of c.child_circles || []) if (!parentOf.has(k)) parentOf.set(k, c.id)
  const out: string[] = []
  const seen = new Set<number>([id])
  let p = parentOf.get(id)
  while (p != null && !seen.has(p)) {
    seen.add(p)
    const c = byId.get(p)
    if (!c) break
    out.unshift(c.name)
    p = parentOf.get(p)
  }
  return out
}

// A circle flattened out of the tree, ready to drop into a <select>.
export interface CircleOption {
  id: number
  name: string
  depth: number
  /** Indented name. A native <option> cannot nest, so the depth is drawn in. */
  label: string
}

// Non-breaking spaces: a plain space collapses inside an <option> in some
// browsers, which would flatten the tree back out.
const PAD = '   '

// flattenCircleTree returns one row per place in the tree, in the order you
// see them in the sidebar, each with its depth. "ZED" shows under "BVX" instead
// of in a flat A–Z list where a sub-circle looks like a top-level one.
export function flattenCircleTree(circles: Circle[]): CircleOption[] {
  const out: CircleOption[] = []
  const visit = (n: CircleNode) => {
    const c = n.circle
    out.push({
      id: c.id,
      name: c.name,
      depth: n.depth,
      label: n.depth === 0 ? c.name : PAD.repeat(n.depth) + '↳ ' + c.name,
    })
    n.children.forEach(visit)
  }
  buildCircleTree(circles).forEach(visit)
  return out
}
