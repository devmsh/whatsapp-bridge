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

export async function restoreCircle(id: number): Promise<void> {
  await api.unarchiveCircle(id)
}
