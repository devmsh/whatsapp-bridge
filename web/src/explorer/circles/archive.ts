import { api, type Circle } from '../../api'

// Archive and restore one circle. The stale banner, the archived bar and the
// Settings tab all use these, so the confirm text is the same everywhere.
//
// Archive deletes nothing. The circle leaves the lists, the filters and the
// counts. Its sub-circles move up to its parents (or to the top level), so
// no other circle is hidden.

export function isArchived(c?: Circle | null): boolean {
  return !!c && (c.archived_at ?? 0) > 0
}

// archiveConfirmText says what will happen, in plain words.
export function archiveConfirmText(c: Circle, circles: Circle[]): string {
  const byId = new Map(circles.map((x) => [x.id, x]))
  const kids = (c.child_circles || []).map((id) => byId.get(id)?.name).filter((n): n is string => !!n)
  const parents = (c.parent_ids || []).map((id) => byId.get(id)).filter((p): p is Circle => !!p && !isArchived(p))
  const lines = [
    `Archive the circle "${c.name}"?`,
    '',
    'It leaves the circle list, the filters and the counts.',
    'Its chats, tasks and meetings are not deleted.',
  ]
  if (kids.length) {
    const where = parents.length ? `"${parents.map((p) => p.name).join('", "')}"` : 'the top level'
    lines.push(`Its sub-circles (${kids.join(', ')}) move up to ${where}.`)
  }
  lines.push('', 'You can restore it from "Archived" at the bottom of the circle list.')
  return lines.join('\n')
}

// confirmArchive asks, then archives. It returns true when the circle was
// archived. An error is thrown to the caller.
export async function confirmArchive(c: Circle, circles: Circle[]): Promise<boolean> {
  if (!confirm(archiveConfirmText(c, circles))) return false
  await api.archiveCircle(c.id)
  return true
}

// restoreCircle brings the circle back. It also counts as "Keep it": the
// circle is often still quiet, and asking "Archive this circle?" right after
// a Restore makes no sense.
export async function restoreCircle(id: number): Promise<void> {
  await api.unarchiveCircle(id)
  writeKept(id)
}

// Kept: "Keep it" on the no-activity banner (or a Restore). It hides the
// banner for 30 days for that circle, then it asks again. Per browser only.
const keepKey = (id: number) => 'wa.circle-keep.' + id
const KEEP_FOR = 30 * 86400 * 1000
export function readKept(id: number): boolean {
  try {
    const at = Number(localStorage.getItem(keepKey(id)) || 0)
    return at > 0 && Date.now() - at < KEEP_FOR
  } catch {
    return false
  }
}
export function writeKept(id: number) {
  try {
    localStorage.setItem(keepKey(id), String(Date.now()))
  } catch {}
}
