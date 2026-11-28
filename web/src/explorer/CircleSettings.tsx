import { useState } from 'react'
import { api, type Circle, type MergeResult } from '../api'
import { CIRCLE_COLORS } from './colors'

// CircleSettings edits a circle's name, color, notes, and keywords. Keywords are
// saved and then persistently match new groups/contacts — surfaced both in the
// circle's "Suggested" section and in the Recommendations list.
export function CircleSettings({
  circle,
  circles,
  onClose,
  onChanged,
  onMerged,
}: {
  circle: Circle
  circles: Circle[]
  onClose: () => void
  onChanged: () => void
  onMerged: (targetId: number) => void
}) {
  const [name, setName] = useState(circle.name)
  const [color, setColor] = useState(circle.color || CIRCLE_COLORS[0])
  const [notes, setNotes] = useState(circle.notes || '')
  const [keywords, setKeywords] = useState<string[]>(circle.keywords || [])
  const [kwDraft, setKwDraft] = useState('')
  const [saving, setSaving] = useState(false)
  const [saved, setSaved] = useState(false)

  function addKeyword() {
    const k = kwDraft.trim()
    if (!k) return
    if (!keywords.some((x) => x.toLowerCase() === k.toLowerCase())) {
      setKeywords([...keywords, k])
      setSaved(false)
    }
    setKwDraft('')
  }

  function removeKeyword(k: string) {
    setKeywords(keywords.filter((x) => x !== k))
    setSaved(false)
  }

  async function save() {
    setSaving(true)
    try {
      await api.updateCircle(circle.id, { name: name.trim() || circle.name, color, notes, keywords })
      setSaved(true)
      onChanged()
    } finally {
      setSaving(false)
    }
  }

  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/60 p-4" onClick={onClose}>
      <div
        className="flex max-h-[85vh] w-full max-w-lg flex-col rounded-2xl border border-neutral-800 bg-neutral-900"
        onClick={(e) => e.stopPropagation()}
      >
        <div className="flex items-center justify-between border-b border-neutral-800 px-5 py-3">
          <h2 className="text-sm font-semibold">Circle settings</h2>
          <button onClick={onClose} className="text-neutral-500 hover:text-neutral-200">
            ✕
          </button>
        </div>

        <div className="min-h-0 flex-1 overflow-y-auto p-5">
          <label className="mb-1 block text-xs text-neutral-500">Name</label>
          <input
            value={name}
            onChange={(e) => {
              setName(e.target.value)
              setSaved(false)
            }}
            dir="auto"
            className="mb-4 w-full rounded-lg border border-neutral-700 bg-neutral-950 px-3 py-2 text-sm outline-none focus:border-neutral-500"
          />

          <label className="mb-1 block text-xs text-neutral-500">Color</label>
          <div className="mb-4 flex flex-wrap gap-2">
            {CIRCLE_COLORS.map((col) => (
              <button
                key={col}
                onClick={() => {
                  setColor(col)
                  setSaved(false)
                }}
                className={
                  'h-6 w-6 rounded-full transition hover:scale-110 ' +
                  (color === col ? 'ring-2 ring-white ring-offset-2 ring-offset-neutral-900' : '')
                }
                style={{ backgroundColor: col }}
              />
            ))}
          </div>

          {/* Keywords */}
          <label className="mb-1 block text-xs text-neutral-500">
            Keywords <span className="text-neutral-600">— auto-suggest matching groups & contacts</span>
          </label>
          <div className="mb-2 flex flex-wrap gap-1.5">
            {keywords.length === 0 && (
              <span className="text-xs text-neutral-600">No keywords yet.</span>
            )}
            {keywords.map((k) => (
              <span
                key={k}
                dir="auto"
                className="inline-flex items-center gap-1 rounded-full bg-emerald-500/15 px-2 py-0.5 text-xs text-emerald-200"
              >
                {k}
                <button onClick={() => removeKeyword(k)} className="text-emerald-300/70 hover:text-red-300">
                  ✕
                </button>
              </span>
            ))}
          </div>
          <div className="mb-4 flex gap-2">
            <input
              value={kwDraft}
              onChange={(e) => setKwDraft(e.target.value)}
              onKeyDown={(e) => {
                if (e.key === 'Enter') {
                  e.preventDefault()
                  addKeyword()
                }
              }}
              placeholder="Add a keyword, e.g. Neo Later"
              className="min-w-0 flex-1 rounded-lg border border-neutral-700 bg-neutral-950 px-3 py-2 text-sm outline-none focus:border-neutral-500"
            />
            <button
              onClick={addKeyword}
              className="rounded-lg border border-neutral-700 px-3 text-sm text-neutral-200 hover:bg-neutral-800"
            >
              Add
            </button>
          </div>

          <label className="mb-1 block text-xs text-neutral-500">Notes (optional)</label>
          <textarea
            value={notes}
            onChange={(e) => {
              setNotes(e.target.value)
              setSaved(false)
            }}
            dir="auto"
            rows={2}
            className="mb-4 w-full resize-none rounded-lg border border-neutral-700 bg-neutral-950 px-3 py-2 text-sm outline-none focus:border-neutral-500"
          />

          <button
            onClick={save}
            disabled={saving}
            className="w-full rounded-lg bg-emerald-500 px-4 py-2 text-sm font-medium text-neutral-950 transition hover:bg-emerald-400 disabled:opacity-50"
          >
            {saving ? 'Saving…' : saved ? 'Saved ✓' : 'Save'}
          </button>
          <p className="mt-2 text-center text-[11px] text-neutral-600">
            Matches appear in this circle's “Suggested” list and in Recommendations.
          </p>

          <MergeSection circle={circle} circles={circles} onMerged={onMerged} />
        </div>
      </div>
    </div>
  )
}

// MergeSection moves this circle into another one and deletes it. A
// sub-circle gets "Merge into <parent>" as the first, one-click choice.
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
  // The circle passed in may come without parent ids; the list has them.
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
    .filter((c) => c.id !== circle.id && !inside.has(c.id))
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
    <div className="mt-6 border-t border-neutral-800 pt-4">
      <label className="mb-1 block text-xs text-neutral-500">
        Merge <span className="text-neutral-600">— move everything into another circle, then delete this one</span>
      </label>

      {!preview && (
        <>
          {parents.map((p) => (
            <button
              key={p.id}
              onClick={() => ask(p.id)}
              disabled={busy}
              dir="auto"
              className="mb-2 w-full rounded-lg border border-neutral-700 px-3 py-2 text-start text-sm text-neutral-200 hover:bg-neutral-800 disabled:opacity-50"
            >
              Merge into {p.name} <span className="text-xs text-neutral-500">(its parent)</span>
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
              className="rounded-lg border border-neutral-700 px-3 text-sm text-neutral-200 hover:bg-neutral-800 disabled:opacity-50"
            >
              Merge into…
            </button>
          </div>
        </>
      )}

      {preview && (
        <div className="rounded-lg border border-red-500/40 bg-red-500/5 p-3">
          <div dir="auto" className="text-sm font-medium text-neutral-100">
            Merge “{preview.source_name}” into “{preview.target_name}”?
          </div>
          <ul className="mt-2 list-disc ps-5 text-xs text-neutral-400">
            <li>{preview.members} new members move in (members already there are not added twice).</li>
            {preview.sub_circles > 0 && <li>{preview.sub_circles} sub-circles move under “{preview.target_name}”.</li>}
            {preview.parents > 0 && (
              <li>
                {preview.parents} other parent circles will hold “{preview.target_name}” instead.
              </li>
            )}
            {preview.dropped_links?.length > 0 && (
              <li className="text-amber-300">
                Links from {preview.dropped_links.join(', ')} are removed: “{preview.target_name}” already holds
                them, so the link would make a loop.
              </li>
            )}
            <li>
              {preview.tasks} tasks and {preview.meetings} meetings move.
            </li>
            {preview.keywords > 0 && <li>{preview.keywords} keywords are added.</li>}
            <li>
              “{preview.target_name}” keeps its name and color. “{preview.source_name}” is deleted. You cannot undo
              this.
            </li>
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
              className="rounded-lg border border-neutral-700 px-3 py-1.5 text-sm text-neutral-300 hover:bg-neutral-800"
            >
              Cancel
            </button>
          </div>
        </div>
      )}
      {error && <div className="mt-2 text-xs text-red-400">{error}</div>}
    </div>
  )
}
