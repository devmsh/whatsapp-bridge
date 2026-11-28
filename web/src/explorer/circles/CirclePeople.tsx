import { useState } from 'react'
import {
  api,
  type Chat,
  type Circle,
  type CircleHome,
  type CircleMember,
  type Contact,
  type Group,
  type HomePerson,
  type MemberType,
  type Task,
} from '../../api'
import { ProfileCard } from '../ProfileCard'
import { avatarColor, initials, isOpen } from '../taskUtil'
import { AddMembers } from './AddMembers'

const user = (j: string) => j.split('@')[0]

// CirclePeople is the People tab of a circle page.
//   - Only in this circle: people who appear in the groups of this circle
//     only. Their 1-to-1 chat, tasks and meetings belong here.
//   - Shared with other circles: people in several circles. Their 1-to-1
//     chat belongs to no single circle; each task is sorted one by one.
// A person added by hand can be removed here. The others come from groups.
export function CirclePeople({
  home,
  circles,
  chats,
  contacts,
  groups,
  nameMap,
  onOpenChat,
  onOpenCircle,
  onChanged,
}: {
  home: CircleHome
  circles: Circle[]
  chats: Chat[]
  contacts: Contact[]
  groups: Group[]
  nameMap: Map<string, string>
  onOpenChat: (jid: string) => void
  onOpenCircle: (id: number) => void
  onChanged: () => void
}) {
  const [adding, setAdding] = useState<MemberType | null>(null)
  const [existing, setExisting] = useState<CircleMember[]>([])
  const [error, setError] = useState('')
  const circleId = home.circle.id

  // Open tasks per person (both phone and LID forms count).
  const openBy = new Map<string, number>()
  for (const t of home.tasks as Task[]) {
    if (!isOpen(t) || t.review_status === 'rejected') continue
    for (const j of new Set([t.assignee_jid, t.creator_jid, t.origin_chat_jid].filter(Boolean).map(user)))
      openBy.set(j, (openBy.get(j) || 0) + 1)
  }

  async function openAdd(kind: MemberType) {
    try {
      const d = await api.getCircle(circleId)
      setExisting(d.members || [])
    } catch {
      setExisting([])
    }
    setAdding(kind)
  }

  async function remove(p: HomePerson) {
    setError('')
    try {
      await api.removeCircleMember(p.circle_id || circleId, 'contact', p.jid)
      onChanged()
    } catch (e) {
      setError((e as Error).message)
    }
  }

  const byName = new Map(circles.map((c) => [c.name, c]))
  const name = (p: HomePerson) => (p.name && p.name !== user(p.jid) ? p.name : nameMap.get(p.jid) || '+' + user(p.jid))
  const sub = (p: HomePerson) => {
    const n = openBy.get(user(p.jid)) || 0
    const parts: string[] = []
    if (p.circle_id && p.circle_id !== circleId) {
      const c = circles.find((x) => x.id === p.circle_id)
      if (c) parts.push('In ' + c.name)
    }
    if (p.manual) parts.push('Added by hand')
    parts.push(n === 0 ? 'No open tasks here' : `${n} open task${n === 1 ? '' : 's'} here`)
    return parts.join(' · ')
  }

  const row = (p: HomePerson) => (
    <div key={p.jid} className="flex items-start gap-3 px-3 py-2.5">
      <button onClick={() => onOpenChat(p.jid)} className="flex min-w-0 flex-1 items-start gap-3 text-start">
        <span
          className="flex h-9 w-9 shrink-0 items-center justify-center rounded-full text-xs font-semibold text-white"
          style={{ backgroundColor: avatarColor(name(p)) }}
        >
          {initials(name(p))}
        </span>
        <span className="min-w-0 flex-1">
          <span dir="auto" className="block truncate text-sm font-medium text-neutral-100">
            <bdi>{name(p)}</bdi>
          </span>
          <span className="block truncate text-xs text-neutral-400">{sub(p)}</span>
        </span>
      </button>
      {p.other_circles.length > 0 && (
        <span className="hidden max-w-[45%] flex-wrap justify-end gap-1 sm:flex">
          {p.other_circles.slice(0, 4).map((n) => {
            const c = byName.get(n)
            return (
              <button
                key={n}
                onClick={() => c && onOpenCircle(c.id)}
                className="inline-flex items-center gap-1 rounded-full border border-neutral-800 px-2 py-0.5 text-[11px] text-neutral-300 hover:bg-neutral-900"
              >
                <span className="h-1.5 w-1.5 rounded-full" style={{ backgroundColor: c?.color || '#8696a0' }} />
                <bdi>{n}</bdi>
              </button>
            )
          })}
          {p.other_circles.length > 4 && (
            <span className="rounded-full border border-neutral-800 px-2 py-0.5 text-[11px] text-neutral-400">
              +{p.other_circles.length - 4} more
            </span>
          )}
        </span>
      )}
      {p.manual && (
        <button
          onClick={() => remove(p)}
          className="shrink-0 rounded-md px-2 py-1 text-xs text-neutral-400 hover:bg-neutral-900 hover:text-red-500"
        >
          Remove
        </button>
      )}
    </div>
  )

  const fully = home.people.fully_in || []
  const shared = home.people.shared || []
  const btn = 'rounded-md border border-neutral-700 px-2.5 py-1 text-xs font-medium text-neutral-200 hover:bg-neutral-900'

  return (
    <div className="pb-16">
      <div className="mb-2 flex flex-wrap items-center justify-end gap-2">
        <button onClick={() => openAdd('group')} className={btn}>
          Add group
        </button>
        <button onClick={() => openAdd('contact')} className={btn}>
          Add person
        </button>
      </div>
      {error && <div className="mb-2 rounded-md bg-red-500/15 px-3 py-1.5 text-xs text-red-300">{error}</div>}

      <h3 className="text-[15px] font-semibold text-neutral-100">
        Only in this circle <span className="text-sm font-normal text-neutral-400">{fully.length}</span>
      </h3>
      <p className="mb-2 mt-0.5 text-xs text-neutral-400">
        They are only in groups of this circle, so their 1-to-1 chat, tasks and meetings belong here.
      </p>
      <div className="divide-y divide-neutral-800 rounded-xl border border-neutral-800">
        {fully.length === 0 ? <p className="px-3 py-3 text-xs text-neutral-400">Nobody yet.</p> : fully.map(row)}
      </div>

      <h3 className="mt-7 text-[15px] font-semibold text-neutral-100">
        Shared with other circles <span className="text-sm font-normal text-neutral-400">{shared.length}</span>
      </h3>
      <p className="mb-2 mt-0.5 text-xs text-neutral-400">
        Their 1-to-1 chat belongs to no single circle. Each task from it is sorted one by one.
      </p>
      <div className="divide-y divide-neutral-800 rounded-xl border border-neutral-800">
        {shared.length === 0 ? <p className="px-3 py-3 text-xs text-neutral-400">Nobody.</p> : shared.map(row)}
      </div>

      <h3 className="mb-2 mt-7 text-[15px] font-semibold text-neutral-100">About this circle</h3>
      <div className="overflow-hidden rounded-xl border border-neutral-800">
        <ProfileCard type="circle" ref_={String(circleId)} />
      </div>

      {adding && (
        <AddMembers
          circleId={circleId}
          kind={adding}
          existing={existing}
          circles={circles}
          chats={chats}
          contacts={contacts}
          groups={groups}
          nameMap={nameMap}
          onClose={() => setAdding(null)}
          onAdded={onChanged}
        />
      )}
    </div>
  )
}
