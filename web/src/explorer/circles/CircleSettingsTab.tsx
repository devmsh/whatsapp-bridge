import { useCallback, useEffect, useState } from 'react'
import {
  api,
  type Chat,
  type Circle,
  type CircleMember,
  type Contact,
  type Group,
  type MemberType,
  type MergeResult,
} from '../../api'
import { CIRCLE_COLORS, pickColor } from '../colors'
import { initial, jidUser } from '../format'
import { AddMembers } from './AddMembers'
import { confirmArchive, isArchived, restoreCircle } from './archive'

// splitNotes: the first line of the notes is the circle's purpose (shown
// under its name). The rest is free notes.
export function splitNotes(notes?: string): { purpose: string; rest: string } {
  const s = notes || ''
  const i = s.indexOf('\n')
  if (i < 0) return { purpose: s.trim(), rest: '' }
  return { purpose: s.slice(0, i).trim(), rest: s.slice(i + 1).replace(/^\n+/, '') }
}

// CircleSettingsTab is the Settings tab of a circle page: name, colour,
// purpose, keywords, notes, members by type, merge, and delete. Text fields
// save when you leave them. It replaces the old CircleView "Manage" panel
// and the CircleSettings dialog.
export function CircleSettingsTab({
  circle,
  circles,
  chats,
  contacts,
  groups,
  nameMap,
  mergeFocus,
  onChanged,
  onOpenChat,
  onOpenCircle,
  onMerged,
  onDeleted,
}: {
  circle: Circle
  circles: Circle[]
  chats: Chat[]
  contacts: Contact[]
  groups: Group[]
  nameMap: Map<string, string>
  /** Scroll to the merge part when the page opens (from the ⋯ menu). */
  mergeFocus: boolean
  onChanged: () => void
  onOpenChat: (jid: string) => void
  onOpenCircle: (id: number) => void
  onMerged: (targetId: number) => void
  onDeleted: () => void
}) {
  const split = splitNotes(circle.notes)
  const [name, setName] = useState(circle.name)
  const [color, setColor] = useState(circle.color)
  const [purpose, setPurpose] = useState(split.purpose)
  const [rest, setRest] = useState(split.rest)
  const [keywords, setKeywords] = useState<string[]>(circle.keywords || [])
  const [kwDraft, setKwDraft] = useState('')
  const [saved, setSaved] = useState<'' | 'saving' | 'saved' | 'error'>('')
  const [members, setMembers] = useState<CircleMember[] | null>(null)
  const [adding, setAdding] = useState<MemberType | null>(null)
  const [newSub, setNewSub] = useState<string | null>(null)
  const [error, setError] = useState('')

  // A new circle (or a change from another place) resets the form.
  useEffect(() => {
    const s = splitNotes(circle.notes)
    setName(circle.name)
    setColor(circle.color)
    setPurpose(s.purpose)
    setRest(s.rest)
    setKeywords(circle.keywords || [])
  }, [circle.id, circle.name, circle.color, circle.notes, circle.keywords])

  const loadMembers = useCallback(() => {
    api
      .getCircle(circle.id)
      .then((d) => setMembers(d.members || []))
      .catch(() => setMembers([]))
  }, [circle.id])
  useEffect(loadMembers, [loadMembers])

  useEffect(() => {
    if (mergeFocus) document.getElementById('circle-merge')?.scrollIntoView({ block: 'start' })
  }, [mergeFocus, members])

  async function save(patch: Partial<{ name: string; color: string; purpose: string; rest: string; keywords: string[] }>) {
    const n = (patch.name ?? name).trim() || circle.name
    const p = (patch.purpose ?? purpose).trim()
    const r = (patch.rest ?? rest).trim()
    const notes = p && r ? p + '\n' + r : p || (r ? '\n' + r : '')
    setSaved('saving')
    try {
      await api.updateCircle(circle.id, {
        name: n,
        color: patch.color ?? color,
        notes,
        keywords: patch.keywords ?? keywords,
      })
      setSaved('saved')
      onChanged()
    } catch {
      setSaved('error')
    }
  }

  function addKeyword() {
    const k = kwDraft.trim()
    setKwDraft('')
    if (!k || keywords.some((x) => x.toLowerCase() === k.toLowerCase())) return
    const next = [...keywords, k]
    setKeywords(next)
    void save({ keywords: next })
  }

  async function remove(m: CircleMember) {
    setError('')
    try {
      await api.removeCircleMember(circle.id, m.member_type, m.member_ref)
      loadMembers()
      onChanged()
    } catch (e) {
      setError((e as Error).message)
    }
  }

  async function createSub() {
    const n = (newSub || '').trim()
    if (!n) return
    setError('')
    try {
      const sub = await api.createCircle(n, pickColor(circles))
      await api.addCircleMember(circle.id, 'circle', String(sub.id))
      setNewSub(null)
      loadMembers()
      onChanged()
    } catch (e) {
      setError((e as Error).message)
    }
  }

  // Archive or restore. Archive moves the sub-circles up, so the member
  // list is read again.
  async function toggleArchive() {
    try {
      if (isArchived(circle)) await restoreCircle(circle.id)
      else if (!(await confirmArchive(circle, circles))) return
      loadMembers()
      onChanged()
    } catch (e) {
      setError((e as Error).message)
    }
  }

  async function deleteCircle() {
    if (!confirm(`Delete the circle "${circle.name}"? Its chats and people are not deleted.`)) return
    try {
      await api.deleteCircle(circle.id)
      onChanged()
      onDeleted()
    } catch (e) {
      setError((e as Error).message)
    }
  }

  const list = members || []
  const subs = list.filter((m) => m.member_type === 'circle')
  const groupRows = list.filter((m) => m.member_type === 'group')
  const people = list.filter((m) => m.member_type === 'contact')
  const label = (m: CircleMember) =>
    m.member_type === 'circle'
      ? circles.find((c) => String(c.id) === m.member_ref)?.name || `Circle ${m.member_ref}`
      : nameMap.get(m.member_ref) || '+' + jidUser(m.member_ref)

  const field = 'w-full rounded-lg border border-neutral-800 bg-neutral-900 px-3 py-2 text-sm outline-none focus:border-emerald-600'
  const lbl = 'mb-1.5 mt-5 block text-[13px] font-semibold text-neutral-200 first:mt-0'
  const hint = 'mt-1 text-xs text-neutral-400'

  return (
    <div className="pb-16">
      <label className={lbl} htmlFor="circle-name">
        Name
      </label>
      <input
        id="circle-name"
        dir="auto"
        value={name}
        onChange={(e) => setName(e.target.value)}
        onBlur={() => name.trim() !== circle.name && save({})}
        className={field}
      />

      <span className={lbl}>Colour</span>
      <div className="flex flex-wrap gap-2" role="radiogroup" aria-label="Colour">
        {CIRCLE_COLORS.map((col) => (
          <button
            key={col}
            role="radio"
            aria-checked={color === col}
            aria-label={col}
            onClick={() => {
              setColor(col)
              void save({ color: col })
            }}
            className={
              'h-7 w-7 rounded-full transition hover:scale-110 ' +
              (color === col ? 'ring-2 ring-neutral-100 ring-offset-2 ring-offset-neutral-950' : '')
            }
            style={{ backgroundColor: col }}
          />
        ))}
      </div>

      <label className={lbl} htmlFor="circle-purpose">
        Purpose
      </label>
      <input
        id="circle-purpose"
        dir="auto"
        value={purpose}
        onChange={(e) => setPurpose(e.target.value.replace(/\n/g, ' '))}
        onBlur={() => purpose.trim() !== splitNotes(circle.notes).purpose && save({})}
        placeholder="One line: what is this circle for?"
        className={field}
      />
      <p className={hint}>Shown under the name. The AI also reads it when it sorts tasks.</p>

      <span className={lbl}>Keywords</span>
      <div className="flex flex-wrap items-center gap-1.5 rounded-lg border border-neutral-800 bg-neutral-900 px-2 py-1.5">
        {keywords.map((k) => (
          <span key={k} className="inline-flex items-center gap-1 rounded-full border border-neutral-700 bg-neutral-950 px-2 py-0.5 text-xs text-neutral-200">
            <bdi>{k}</bdi>
            <button
              onClick={() => {
                const next = keywords.filter((x) => x !== k)
                setKeywords(next)
                void save({ keywords: next })
              }}
              aria-label={`Remove keyword ${k}`}
              className="text-neutral-400 hover:text-red-400"
            >
              ✕
            </button>
          </span>
        ))}
        <input
          dir="auto"
          value={kwDraft}
          onChange={(e) => setKwDraft(e.target.value)}
          onKeyDown={(e) => {
            if (e.key === 'Enter') {
              e.preventDefault()
              addKeyword()
            }
          }}
          onBlur={addKeyword}
          placeholder="Add a word, then Enter"
          aria-label="Add a keyword"
          className="min-w-[140px] flex-1 bg-transparent px-1 py-0.5 text-sm outline-none"
        />
      </div>
      <p className={hint}>Words that mean a chat or task belongs here. They help suggestions and the AI.</p>

      <label className={lbl} htmlFor="circle-notes">
        Notes
      </label>
      <textarea
        id="circle-notes"
        dir="auto"
        rows={3}
        value={rest}
        onChange={(e) => setRest(e.target.value)}
        onBlur={() => rest.trim() !== splitNotes(circle.notes).rest.trim() && save({})}
        className={field + ' resize-y'}
      />
      <p className={hint} aria-live="polite">
        {saved === 'saving'
          ? 'Saving…'
          : saved === 'saved'
            ? 'Saved.'
            : saved === 'error'
              ? 'Could not save. Try again.'
              : 'Changes save when you leave a field.'}
      </p>

      <h3 className="mb-1 mt-8 text-[15px] font-semibold text-neutral-100">Members</h3>
      {error && <div className="mb-2 rounded-md bg-red-500/15 px-3 py-1.5 text-xs text-red-300">{error}</div>}
      {members === null ? (
        <p className="text-sm text-neutral-400">Loading…</p>
      ) : (
        <>
          <MemberBlock
            title="Groups"
            count={groupRows.length}
            action={{ text: 'Add group', onClick: () => setAdding('group') }}
          >
            {groupRows.map((m) => (
              <MemberRow
                key={m.member_ref}
                label={label(m)}
                badge="#"
                color="bg-emerald-600 text-white"
                onOpen={() => onOpenChat(m.member_ref)}
                onRemove={() => remove(m)}
              />
            ))}
          </MemberBlock>

          <MemberBlock
            title="Sub-circles"
            count={subs.length}
            action={{ text: 'New sub-circle', onClick: () => setNewSub('') }}
            action2={{ text: 'Add a circle', onClick: () => setAdding('circle') }}
          >
            {newSub !== null && (
              <div className="flex gap-2 px-3 py-2">
                <input
                  autoFocus
                  dir="auto"
                  value={newSub}
                  onChange={(e) => setNewSub(e.target.value)}
                  onKeyDown={(e) => {
                    if (e.key === 'Enter') createSub()
                    if (e.key === 'Escape') {
                      e.preventDefault()
                      e.stopPropagation()
                      setNewSub(null)
                    }
                  }}
                  placeholder="Sub-circle name"
                  className="min-w-0 flex-1 rounded-md border border-neutral-700 bg-neutral-950 px-2 py-1 text-sm outline-none focus:border-emerald-600"
                />
                <button onClick={createSub} className="rounded-md bg-emerald-600 px-3 text-xs font-semibold text-white">
                  Add
                </button>
              </div>
            )}
            {subs.map((m) => {
              const c = circles.find((x) => String(x.id) === m.member_ref)
              return (
                <MemberRow
                  key={m.member_ref}
                  label={label(m)}
                  dot={c?.color}
                  onOpen={() => onOpenCircle(Number(m.member_ref))}
                  onRemove={() => remove(m)}
                  removeText="Take out"
                />
              )
            })}
          </MemberBlock>

          <MemberBlock
            title="People added to this circle"
            count={people.length}
            action={{ text: 'Add person', onClick: () => setAdding('contact') }}
          >
            {people.map((m) => (
              <MemberRow
                key={m.member_ref}
                label={label(m)}
                color="bg-neutral-700 text-neutral-100"
                onOpen={() => onOpenChat(m.member_ref)}
                onRemove={() => remove(m)}
              />
            ))}
          </MemberBlock>
        </>
      )}

      <div id="circle-merge" className="scroll-mt-4">
        <MergeSection circle={circle} circles={circles} onMerged={onMerged} />
      </div>

      <h3 className="mb-1 mt-8 text-[15px] font-semibold text-neutral-100">{isArchived(circle) ? 'Restore' : 'Archive'}</h3>
      <p className="mb-2 text-xs text-neutral-400">
        {isArchived(circle)
          ? 'This circle is archived. Restore puts it back in the circle list, the filters and the counts.'
          : 'Hides the circle from the circle list, the filters and the counts. Nothing is deleted. Its sub-circles move up one level.'}
      </p>
      <button
        onClick={toggleArchive}
        className={
          isArchived(circle)
            ? 'rounded-lg bg-emerald-600 px-3 py-1.5 text-sm font-semibold text-white hover:bg-emerald-500'
            : 'rounded-lg border border-neutral-700 px-3 py-1.5 text-sm text-neutral-200 hover:bg-neutral-900'
        }
      >
        {isArchived(circle) ? 'Restore this circle' : 'Archive this circle'}
      </button>

      <h3 className="mb-1 mt-8 text-[15px] font-semibold text-neutral-100">Delete</h3>
      <p className="mb-2 text-xs text-neutral-400">Deletes the circle only. Its chats, people, tasks and meetings stay.</p>
      <button
        onClick={deleteCircle}
        className="rounded-lg border border-red-500/40 px-3 py-1.5 text-sm text-red-500 hover:bg-red-500/10"
      >
        Delete this circle
      </button>

      {adding && (
        <AddMembers
          circleId={circle.id}
          kind={adding}
          existing={list}
          circles={circles}
          chats={chats}
          contacts={contacts}
          groups={groups}
          nameMap={nameMap}
          onClose={() => setAdding(null)}
          onAdded={() => {
            loadMembers()
            onChanged()
          }}
        />
      )}
    </div>
  )
}

function MemberBlock({
  title,
  count,
  action,
  action2,
  children,
}: {
  title: string
  count: number
  action: { text: string; onClick: () => void }
  action2?: { text: string; onClick: () => void }
  children: React.ReactNode
}) {
  const btn = 'rounded-md border border-neutral-700 px-2.5 py-1 text-xs font-medium text-neutral-200 hover:bg-neutral-900'
  return (
    <section className="mt-4">
      <div className="mb-1.5 flex items-center gap-2">
        <span className="flex-1 text-[13px] font-semibold text-neutral-300">
          {title} ({count})
        </span>
        {action2 && (
          <button onClick={action2.onClick} className={btn}>
            {action2.text}
          </button>
        )}
        <button onClick={action.onClick} className={btn}>
          {action.text}
        </button>
      </div>
      <div className="divide-y divide-neutral-800 rounded-xl border border-neutral-800">
        {children}
        {count === 0 && <div className="px-3 py-2.5 text-xs text-neutral-400">None yet.</div>}
      </div>
    </section>
  )
}

function MemberRow({
  label,
  badge,
  color,
  dot,
  onOpen,
  onRemove,
  removeText = 'Remove',
}: {
  label: string
  badge?: string
  color?: string
  dot?: string
  onOpen: () => void
  onRemove: () => void
  removeText?: string
}) {
  return (
    <div className="group flex items-center gap-3 px-3 py-2">
      <button onClick={onOpen} className="flex min-w-0 flex-1 items-center gap-3 text-start">
        {dot ? (
          <span className="ms-1 h-2.5 w-2.5 shrink-0 rounded-full" style={{ backgroundColor: dot }} />
        ) : (
          <span className={'flex h-8 w-8 shrink-0 items-center justify-center rounded-full text-xs font-semibold ' + (color || '')}>
            {badge || initial(label)}
          </span>
        )}
        <span dir="auto" className="min-w-0 truncate text-sm text-neutral-100">
          <bdi>{label}</bdi>
        </span>
      </button>
      <button onClick={onRemove} className="shrink-0 rounded-md px-2 py-1 text-xs text-neutral-400 hover:bg-neutral-900 hover:text-red-500">
        {removeText}
      </button>
    </div>
  )
}

// MergeSection moves this circle into another one, then deletes it. A
// sub-circle gets "Merge into <parent>" first, as a one-click choice.
// Nothing changes before the confirm step, which shows what will move.
function MergeSection({
  circle,
  circles,
  onMerged,
}: {
  circle: Circle
  circles: Circle[]
  onMerged: (targetId: number) => void
}) {
  const parentIds = circles.find((c) => c.id === circle.id)?.parent_ids || circle.parent_ids || []
  const parents = circles.filter((c) => parentIds.includes(c.id) || c.child_circles?.includes(circle.id))
  // A circle cannot merge into its own sub-circles (at any depth).
  const inside = new Set<number>()
  const stack = [circle.id]
  while (stack.length) {
    const id = stack.pop()!
    for (const ch of circles.find((c) => c.id === id)?.child_circles || []) {
      if (!inside.has(ch)) {
        inside.add(ch)
        stack.push(ch)
      }
    }
  }
  const others = circles
    .filter((c) => c.id !== circle.id && !inside.has(c.id) && !isArchived(c))
    .sort((a, b) => a.name.localeCompare(b.name))
  const [targetId, setTargetId] = useState<number>(others[0]?.id || 0)
  const [preview, setPreview] = useState<MergeResult | null>(null)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')

  async function ask(id: number) {
    if (!id || busy) return
    setBusy(true)
    setError('')
    try {
      setPreview(await api.mergePreview(circle.id, id))
    } catch (e) {
      setError(e instanceof Error ? e.message : 'Cannot merge')
    } finally {
      setBusy(false)
    }
  }

  async function confirm() {
    if (!preview || busy) return
    setBusy(true)
    setError('')
    try {
      await api.mergeCircle(circle.id, preview.target_id)
      onMerged(preview.target_id)
    } catch (e) {
      setError(e instanceof Error ? e.message : 'Cannot merge')
      setBusy(false)
    }
  }

  if (others.length === 0) return null

  return (
    <section>
      <h3 className="mb-1 mt-8 text-[15px] font-semibold text-neutral-100">Merge</h3>
      <p className="mb-2 text-xs text-neutral-400">Move everything into another circle, then delete this one.</p>
      {!preview && (
        <>
          {parents.map((p) => (
            <button
              key={p.id}
              onClick={() => ask(p.id)}
              disabled={busy}
              className="mb-2 w-full rounded-lg border border-neutral-700 px-3 py-2 text-start text-sm text-neutral-200 hover:bg-neutral-900 disabled:opacity-50"
            >
              Merge into <bdi>{p.name}</bdi> <span className="text-xs text-neutral-400">(its parent)</span>
            </button>
          ))}
          <div className="flex gap-2">
            <select
              value={targetId}
              onChange={(e) => setTargetId(Number(e.target.value))}
              aria-label="Merge into"
              className="min-w-0 flex-1 rounded-lg border border-neutral-700 bg-neutral-950 px-3 py-2 text-sm outline-none focus:border-neutral-500"
            >
              {others.map((c) => (
                <option key={c.id} value={c.id}>
                  {c.name}
                </option>
              ))}
            </select>
            <button
              onClick={() => ask(targetId)}
              disabled={busy || !targetId}
              className="rounded-lg border border-neutral-700 px-3 text-sm text-neutral-200 hover:bg-neutral-900 disabled:opacity-50"
            >
              Merge into…
            </button>
          </div>
        </>
      )}
      {preview && (
        <div className="rounded-lg border border-red-500/40 bg-red-500/5 p-3">
          <div className="text-sm font-medium text-neutral-100">
            Merge “<bdi>{preview.source_name}</bdi>” into “<bdi>{preview.target_name}</bdi>”?
          </div>
          <ul className="mt-2 list-disc ps-5 text-xs text-neutral-400">
            <li>{preview.members} new members move in (members already there are not added twice).</li>
            {preview.sub_circles > 0 && <li>{preview.sub_circles} sub-circles move under it.</li>}
            {preview.parents > 0 && <li>{preview.parents} other parent circles will hold it instead.</li>}
            {preview.dropped_links?.length > 0 && (
              <li className="text-amber-500">
                Links from {preview.dropped_links.join(', ')} are removed: they would make a loop.
              </li>
            )}
            <li>
              {preview.tasks} tasks and {preview.meetings} meetings move.
            </li>
            {preview.keywords > 0 && <li>{preview.keywords} keywords are added.</li>}
            <li>The other circle keeps its name and colour. This circle is deleted. You cannot undo this.</li>
          </ul>
          <div className="mt-3 flex gap-2">
            <button
              onClick={confirm}
              disabled={busy}
              className="rounded-lg bg-red-500 px-3 py-1.5 text-sm font-medium text-white hover:bg-red-400 disabled:opacity-50"
            >
              {busy ? 'Merging…' : 'Merge and delete'}
            </button>
            <button
              onClick={() => setPreview(null)}
              disabled={busy}
              className="rounded-lg border border-neutral-700 px-3 py-1.5 text-sm text-neutral-300 hover:bg-neutral-900"
            >
              Cancel
            </button>
          </div>
        </div>
      )}
      {error && <div className="mt-2 text-xs text-red-500">{error}</div>}
    </section>
  )
}
