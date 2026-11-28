import { useMemo, useState } from 'react'
import { api, type Chat, type Circle, type CircleMember, type Contact, type Group, type MemberType } from '../../api'
import { chatListTime, initial, jidUser } from '../format'
import { descendantIds } from '../circleTree'
import { CircleTree } from './CircleTree'

type Item = { ref: string; label: string; sub: string; type: MemberType; at: number }

// AddMembers is the dialog that adds groups, people or circles to a circle.
// `kind` picks what it lists. Moved here from the old CircleView.
export function AddMembers({
  circleId,
  kind,
  existing,
  circles,
  chats,
  contacts,
  groups,
  nameMap,
  onClose,
  onAdded,
}: {
  circleId: number
  kind: MemberType
  existing: CircleMember[]
  circles: Circle[]
  chats: Chat[]
  contacts: Contact[]
  groups: Group[]
  nameMap: Map<string, string>
  onClose: () => void
  onAdded: () => void
}) {
  const [q, setQ] = useState('')
  const [pending, setPending] = useState<Set<string>>(new Set())
  const [error, setError] = useState('')

  const has = useMemo(() => {
    const s = new Set<string>()
    for (const m of existing) s.add(m.member_type + ':' + m.member_ref)
    return s
  }, [existing])

  // Rows with the newest message first.
  const lastAt = useMemo(() => {
    const m = new Map<string, number>()
    for (const ch of chats) m.set(ch.jid, ch.last_message_at || 0)
    return m
  }, [chats])

  const items = useMemo(() => {
    const needle = q.trim().toLowerCase()
    let list: Item[] = []
    if (kind === 'group')
      list = groups.map((g) => ({
        ref: g.jid,
        label: g.name || g.jid,
        sub: 'Group',
        type: 'group' as const,
        at: lastAt.get(g.jid) || 0,
      }))
    else if (kind === 'contact')
      list = contacts
        .filter((c) => !c.is_hidden)
        .map((c) => ({
          ref: c.jid,
          label: nameMap.get(c.jid) || c.name || c.push_name || '+' + (c.phone || jidUser(c.jid)),
          sub: '+' + (c.phone || jidUser(c.jid)),
          type: 'contact' as const,
          at: lastAt.get(c.jid) || 0,
        }))
    return list
      .filter((it) => !has.has(it.type + ':' + it.ref))
      .filter((it) => !needle || it.label.toLowerCase().includes(needle) || it.ref.toLowerCase().includes(needle))
      .sort((a, b) => b.at - a.at)
      .slice(0, 100)
  }, [kind, q, groups, contacts, has, nameMap, lastAt])

  // Circles that cannot go inside this one: itself, the ones already inside,
  // and the ones above it (that would make a loop).
  const blocked = useMemo(() => {
    const m = new Map<number, string>()
    for (const c of circles) {
      if (c.id === circleId) m.set(c.id, 'This circle')
      else if (has.has('circle:' + c.id)) m.set(c.id, 'Already inside')
      else if (descendantIds(circles, c.id).has(circleId)) m.set(c.id, 'It is above this circle')
    }
    return m
  }, [circles, circleId, has])

  async function add(type: MemberType, ref: string) {
    const key = type + ':' + ref
    setPending((p) => new Set(p).add(key))
    setError('')
    try {
      await api.addCircleMember(circleId, type, ref)
      onAdded()
    } catch (e) {
      setError((e as Error).message)
    } finally {
      setPending((p) => {
        const n = new Set(p)
        n.delete(key)
        return n
      })
    }
  }

  const title = kind === 'group' ? 'Add a group' : kind === 'contact' ? 'Add a person' : 'Add a circle inside'

  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/60 p-4" onClick={onClose}>
      <div
        role="dialog"
        aria-label={title}
        className="flex h-[70vh] w-full max-w-md flex-col rounded-2xl border border-neutral-800 bg-neutral-900"
        onClick={(e) => e.stopPropagation()}
      >
        <div className="flex items-center justify-between border-b border-neutral-800 px-4 py-3">
          <h2 className="text-sm font-semibold">{title}</h2>
          <button onClick={onClose} aria-label="Close" className="text-neutral-500 hover:text-neutral-200">
            ✕
          </button>
        </div>
        {error && <div className="mx-3 mt-2 rounded-md bg-red-500/15 px-3 py-1.5 text-xs text-red-300">{error}</div>}

        {kind === 'circle' ? (
          <div className="flex min-h-0 flex-1 flex-col pb-2 pt-3">
            <CircleTree
              circles={circles}
              disabled={blocked}
              busy={new Set([...pending].filter((k) => k.startsWith('circle:')).map((k) => Number(k.slice(7))))}
              autoFocus
              label="Add a circle inside this one"
              onSelect={(id) => add('circle', String(id))}
              onEscape={onClose}
            />
          </div>
        ) : (
          <>
            <div className="p-3">
              <input
                autoFocus
                value={q}
                onChange={(e) => setQ(e.target.value)}
                placeholder={kind === 'group' ? 'Search groups' : 'Search people'}
                className="w-full rounded-lg border border-neutral-700 bg-neutral-950 px-3 py-2 text-sm outline-none focus:border-neutral-500"
              />
            </div>
            <div className="min-h-0 flex-1 overflow-y-auto px-2 pb-2">
              {items.length === 0 && <div className="p-4 text-center text-xs text-neutral-500">Nothing to add</div>}
              {items.map((it) => (
                <button
                  key={it.type + ':' + it.ref}
                  onClick={() => add(it.type, it.ref)}
                  disabled={pending.has(it.type + ':' + it.ref)}
                  className="flex w-full items-center gap-3 rounded-lg px-2 py-2 text-left transition hover:bg-neutral-800 disabled:opacity-40"
                >
                  <span
                    className={
                      'flex h-8 w-8 shrink-0 items-center justify-center rounded-full text-xs font-semibold ' +
                      (it.type === 'group' ? 'bg-sky-600/30 text-sky-300' : 'bg-neutral-700 text-neutral-200')
                    }
                  >
                    {initial(it.label)}
                  </span>
                  <span className="min-w-0 flex-1">
                    <span dir="auto" className="block truncate text-sm">
                      <bdi>{it.label}</bdi>
                    </span>
                    <span className="block truncate text-xs text-neutral-400">{it.sub}</span>
                  </span>
                  {it.at > 0 && <span className="shrink-0 text-xs text-neutral-400">{chatListTime(it.at)}</span>}
                  <span className="shrink-0 text-emerald-500">+</span>
                </button>
              ))}
            </div>
          </>
        )}
      </div>
    </div>
  )
}
