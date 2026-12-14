import { useCallback, useEffect, useRef, useState } from 'react'
import {
  api,
  type DraftRepliesResult,
  type DraftRequest,
  type GlobalStyle,
  type PersonPatch,
  type StyleDraft,
  type StylePerson,
  type StyleStats,
  type VoicePreview,
} from '../api'

// Timestamps are unix seconds. Accept ms too, so a unit mix-up does not
// show "new message" forever.
function toSec(ts: number): number {
  return ts > 1e12 ? Math.floor(ts / 1000) : ts
}

// statChips turns the style stats into a few short chips.
function statChips(s: StyleStats): string[] {
  const out: string[] = []
  if (s.my_count) out.push(`${s.my_count} of your messages`)
  if (s.median_words) out.push(`~${Math.round(s.median_words)} words`)
  if (s.multiline_pct) out.push(`${Math.round(s.multiline_pct)}% many lines`)
  if (s.emoji_pct) {
    const top = (s.top_emojis || []).slice(0, 3).map((e) => e.emoji).join('')
    out.push(`emoji ${Math.round(s.emoji_pct)}%${top ? ' ' + top : ''}`)
  } else if (s.my_count) {
    out.push('almost no emoji')
  }
  if (s.laugh_pct) out.push(`laughs ${Math.round(s.laugh_pct)}%`)
  if (s.full_stop_rare) out.push('no full stops')
  if (s.script === 'arabic') out.push('Arabic')
  else if (s.script === 'latin') out.push('Latin letters')
  else if (s.script === 'mixed') out.push('Arabic + Latin')
  return out
}

const GENDERS: { value: StylePerson['gender']; label: string }[] = [
  { value: '', label: 'Unknown' },
  { value: 'male', label: 'Man' },
  { value: 'female', label: 'Woman' },
]

// The voice note made for one draft, waiting for the user to listen.
type VoiceState = {
  index: number
  busy: boolean
  error: string
  preview: VoicePreview | null
  sent: boolean
}

// DraftRepliesPopover is the "Reply in my style" panel. It shows how the user
// writes in this chat, drafts that match, warnings, safety stops, a voice
// version to hear before sending, and the facts about the other person.
export function DraftRepliesPopover({
  jid,
  newestTs,
  onPick,
  onClose,
}: {
  jid: string
  // Timestamp (unix seconds) of the newest incoming message loaded in the
  // thread. My own messages do not make the drafts stale.
  newestTs: number
  onPick: (text: string, quoteMsgId: string) => void
  onClose: () => void
}) {
  const [result, setResult] = useState<DraftRepliesResult | null>(null)
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState<string | null>(null)
  const [stats, setStats] = useState<StyleStats | null>(null)
  const [person, setPerson] = useState<StylePerson | null>(null)
  const [global, setGlobal] = useState<GlobalStyle | null>(null)
  const [instruction, setInstruction] = useState('')
  const [remember, setRemember] = useState(false)
  const [voice, setVoice] = useState<VoiceState | null>(null)

  // A voice note made but not sent is deleted on "Draft again", on close,
  // and before a new "Voice" click.
  const pendingVoice = useRef<string | null>(null)
  // voiceSeq: a voice note that arrives after the user moved on is deleted.
  const voiceSeq = useRef(0)
  const dropVoice = useCallback(() => {
    voiceSeq.current++
    const id = pendingVoice.current
    pendingVoice.current = null
    if (id) api.deleteVoicePreview(id).catch(() => {})
  }, [])

  const load = useCallback(
    (body?: DraftRequest) => {
      setLoading(true)
      setError(null)
      dropVoice()
      setVoice(null)
      api
        .draftReplies(jid, body)
        .then((r) => setResult(r))
        .catch((e) => setError((e as Error).message))
        .finally(() => setLoading(false))
    },
    [jid, dropVoice],
  )

  useEffect(() => {
    load()
    api
      .chatStyle(jid)
      .then((r) => {
        setStats(r.stats)
        setPerson(r.person)
      })
      .catch(() => {})
    api.globalStyle().then(setGlobal).catch(() => {})
  }, [jid, load])

  useEffect(() => {
    pendingVoice.current = voice?.preview && !voice.sent ? voice.preview.id : null
  }, [voice])
  useEffect(() => () => dropVoice(), [dropVoice])

  const close = useCallback(() => {
    dropVoice()
    onClose()
  }, [dropVoice, onClose])

  // Escape closes the panel.
  useEffect(() => {
    function onKey(e: KeyboardEvent) {
      if (e.key === 'Escape') close()
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [close])

  function redraft() {
    const text = instruction.trim()
    load(text ? { instruction: text, remember } : undefined)
    if (text) {
      setInstruction('')
      setRemember(false)
    }
  }

  async function makeVoice(index: number, d: StyleDraft) {
    dropVoice()
    const seq = voiceSeq.current
    setVoice({ index, busy: true, error: '', preview: null, sent: false })
    try {
      const preview = await api.makeVoicePreview(jid, d.text)
      if (seq !== voiceSeq.current) {
        // The user moved on while it was made: do not keep it.
        api.deleteVoicePreview(preview.id).catch(() => {})
        return
      }
      pendingVoice.current = preview.id
      setVoice({ index, busy: false, error: '', preview, sent: false })
    } catch (e) {
      if (seq !== voiceSeq.current) return
      setVoice({ index, busy: false, error: (e as Error).message, preview: null, sent: false })
    }
  }

  async function sendVoice(d: StyleDraft) {
    if (!voice?.preview) return
    setVoice({ ...voice, busy: true, error: '' })
    try {
      await api.sendVoicePreview(voice.preview.id, jid, d.quote_msg_id)
      setVoice({ ...voice, busy: false, sent: true })
    } catch (e) {
      setVoice({ ...voice, busy: false, error: (e as Error).message })
    }
  }

  function cancelVoice() {
    dropVoice()
    setVoice(null)
  }

  const drafts = result?.drafts || []
  const needs = result?.needs_you || null
  const stale = !!result && !loading && toSec(newestTs) > toSec(result.newest_ts || 0)
  const chips = stats ? statChips(stats) : []
  const summary = result?.stats_summary || stats?.summary || ''

  return (
    <div
      className="fixed inset-0 z-50 flex items-center justify-center bg-black/60 p-6"
      onClick={close}
    >
      <div
        className="flex max-h-[90vh] w-full max-w-xl flex-col overflow-y-auto rounded-2xl border border-neutral-800 bg-neutral-950 p-4"
        onClick={(e) => e.stopPropagation()}
      >
        <div className="mb-3 flex items-center justify-between">
          <div className="text-sm font-semibold">✨ Reply in my style</div>
          <button
            onClick={close}
            className="rounded-lg border border-neutral-700 px-2 py-1 text-xs text-neutral-300 hover:bg-neutral-800"
          >
            Close
          </button>
        </div>

        {/* How you write here */}
        <div className="mb-3">
          <div className="mb-1 text-[11px] font-medium uppercase tracking-wide text-neutral-500">
            How you write here
          </div>
          {chips.length > 0 && (
            <div className="mb-1 flex flex-wrap gap-1">
              {chips.map((c) => (
                <span
                  key={c}
                  className="rounded-full bg-neutral-800 px-2 py-0.5 text-[11px] text-neutral-300"
                >
                  {c}
                </span>
              ))}
            </div>
          )}
          {summary ? (
            <div dir="auto" className="text-xs text-neutral-400">
              {summary}
            </div>
          ) : (
            chips.length === 0 && (
              <div className="text-xs text-neutral-500">
                {loading ? 'Reading your messages…' : 'Not enough of your messages here yet.'}
              </div>
            )
          )}
        </div>

        {person && (
          <PersonRow
            jid={jid}
            person={person}
            autoEnabled={!!global?.auto_enabled}
            onChange={setPerson}
          />
        )}

        {stale && (
          <div className="mb-3 flex items-center justify-between rounded-lg border border-sky-900 bg-sky-950/40 px-3 py-2 text-xs text-sky-200">
            <span>New message came in.</span>
            <button
              onClick={() => load()}
              className="rounded-md border border-sky-800 px-2 py-0.5 hover:bg-sky-900/60"
            >
              Draft again
            </button>
          </div>
        )}

        {loading && (
          <div className="py-10 text-center text-sm text-neutral-500">
            Reading the chat and matching how you write…
          </div>
        )}
        {!loading && error && (
          <div className="mb-3 rounded-lg border border-red-900 bg-red-950/40 px-3 py-2 text-xs text-red-300">
            Could not make drafts: {error}.{' '}
            <button onClick={() => load()} className="underline hover:text-red-100">
              Try again
            </button>
          </div>
        )}

        {!loading && needs && (
          <div className="mb-3 rounded-lg border border-amber-800 bg-amber-950/40 p-3 text-xs text-amber-100">
            <div className="mb-1 font-medium">This one needs you</div>
            <div dir="auto" className="mb-2">
              {needs.reason}
            </div>
            {needs.message_preview && (
              <div
                dir="auto"
                className="mb-2 whitespace-pre-wrap border-s-2 border-amber-700 ps-2 text-amber-200/80"
              >
                {needs.message_preview}
              </div>
            )}
            <div className="flex flex-wrap gap-1.5">
              {(needs.options || []).map((o, i) => (
                <button
                  key={i}
                  dir="auto"
                  onClick={() => onPick(o, needs.message_id)}
                  className="rounded-md border border-amber-700 px-2 py-1 text-start hover:bg-amber-900/50"
                >
                  {o}
                </button>
              ))}
              <button
                onClick={close}
                className="rounded-md px-2 py-1 text-amber-300/80 hover:text-amber-100"
              >
                Don&apos;t reply
              </button>
            </div>
          </div>
        )}

        {!loading && !error && !needs && drafts.length === 0 && (
          <div className="mb-3 text-sm text-neutral-500">
            Nothing to reply to. The chat is quiet, or your message is the last one. Use the box
            below to ask for a draft anyway.
          </div>
        )}

        {!loading && drafts.length > 0 && (
          <div className="mb-3 flex flex-col gap-2">
            {drafts.map((d, i) => (
              <div
                key={i}
                className="rounded-lg border border-neutral-800 bg-neutral-900/40 px-3 py-2"
              >
                {d.quote_preview && (
                  <div dir="auto" className="mb-1 truncate text-[11px] text-neutral-500">
                    ↪ replying to: {d.quote_preview}
                  </div>
                )}
                <div dir="auto" className="whitespace-pre-wrap text-sm text-neutral-100">
                  {d.text}
                </div>
                {(d.style || d.reason) && (
                  <div className="mt-1 text-[11px] text-neutral-500">
                    {d.style && (
                      <span className="me-2 rounded bg-neutral-800 px-1.5 py-0.5">{d.style}</span>
                    )}
                    <span dir="auto">{d.reason}</span>
                  </div>
                )}
                {(d.warnings || []).length > 0 && (
                  <div className="mt-1.5 flex flex-wrap gap-1">
                    {(d.warnings || []).map((w, j) => (
                      <span
                        key={j}
                        title={w.code}
                        className="rounded-full border border-amber-800/70 bg-amber-950/40 px-2 py-0.5 text-[11px] text-amber-200"
                      >
                        ⚠ {w.message}
                      </span>
                    ))}
                  </div>
                )}
                <div className="mt-2 flex gap-2">
                  <button
                    onClick={() => onPick(d.text, d.quote_msg_id)}
                    className="rounded-md bg-emerald-600 px-3 py-1 text-xs font-medium text-white hover:bg-emerald-500"
                  >
                    Use
                  </button>
                  {global?.tts_ready && (
                    <button
                      onClick={() => makeVoice(i, d)}
                      disabled={voice?.index === i && voice.busy}
                      className="rounded-md border border-neutral-700 px-3 py-1 text-xs text-neutral-300 hover:bg-neutral-800 disabled:opacity-50"
                    >
                      🎙 Voice
                    </button>
                  )}
                </div>

                {voice?.index === i && (
                  <div className="mt-2 rounded-md border border-neutral-800 bg-neutral-950 p-2 text-xs">
                    {voice.busy && !voice.preview && (
                      <div className="text-neutral-500">Making the voice note…</div>
                    )}
                    {voice.error && (
                      <div className="mb-1 text-red-400">Voice failed: {voice.error}</div>
                    )}
                    {voice.sent && <div className="text-emerald-400">Voice note sent ✓</div>}
                    {voice.preview && !voice.sent && (
                      <>
                        <audio controls src={voice.preview.url} className="mb-1 w-full" />
                        {voice.preview.heard && (
                          <div dir="auto" className="mb-2 text-neutral-400">
                            It says: {voice.preview.heard}
                          </div>
                        )}
                        <div className="flex gap-2">
                          <button
                            onClick={() => sendVoice(d)}
                            disabled={voice.busy}
                            className="rounded-md bg-emerald-600 px-3 py-1 font-medium text-white hover:bg-emerald-500 disabled:opacity-50"
                          >
                            {voice.busy ? 'Sending…' : 'Send voice'}
                          </button>
                          <button
                            onClick={cancelVoice}
                            disabled={voice.busy}
                            className="rounded-md px-3 py-1 text-neutral-400 hover:text-neutral-200 disabled:opacity-50"
                          >
                            Cancel
                          </button>
                        </div>
                      </>
                    )}
                    {!voice.preview && !voice.busy && (
                      <button
                        onClick={cancelVoice}
                        className="text-neutral-400 hover:text-neutral-200"
                      >
                        Close
                      </button>
                    )}
                  </div>
                )}
              </div>
            ))}
          </div>
        )}

        {/* Fix box: ask for a change and draft again. */}
        <div className="rounded-lg border border-neutral-800 p-2">
          <input
            dir="auto"
            value={instruction}
            onChange={(e) => setInstruction(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === 'Enter' && !loading) redraft()
            }}
            placeholder="What should change? (e.g. shorter, more like me)"
            className="w-full rounded-md border border-neutral-800 bg-neutral-900 px-2 py-1.5 text-sm text-neutral-100 placeholder:text-neutral-600 focus:border-neutral-600 focus:outline-none"
          />
          <div className="mt-2 flex items-center justify-between">
            <label className="flex items-center gap-1.5 text-xs text-neutral-400">
              <input
                type="checkbox"
                checked={remember}
                disabled={!instruction.trim()}
                onChange={(e) => setRemember(e.target.checked)}
                className="h-3.5 w-3.5 accent-emerald-500"
              />
              Remember this
            </label>
            <button
              onClick={redraft}
              disabled={loading}
              className="rounded-md border border-neutral-700 px-3 py-1 text-xs text-neutral-200 hover:bg-neutral-800 disabled:opacity-50"
            >
              Draft again
            </button>
          </div>
        </div>

        <p className="mt-3 text-[11px] text-neutral-600">
          Use fills the box and quotes the message. You can still edit before you send.
        </p>
      </div>
    </div>
  )
}

// PersonRow holds the facts about the other side of the chat. Closed by
// default. Each change saves right away.
function PersonRow({
  jid,
  person,
  autoEnabled,
  onChange,
}: {
  jid: string
  person: StylePerson
  autoEnabled: boolean
  onChange: (p: StylePerson) => void
}) {
  const [open, setOpen] = useState(false)
  const [nickname, setNickname] = useState(person.nickname || '')
  const [relation, setRelation] = useState(person.relation || '')
  const [confirmAuto, setConfirmAuto] = useState(false)
  const [error, setError] = useState('')

  async function save(patch: PersonPatch) {
    setError('')
    try {
      const r = await api.setChatStyle(jid, patch)
      onChange(r.person)
    } catch (e) {
      setError((e as Error).message)
    }
  }

  const facts = [
    GENDERS.find((g) => g.value === person.gender && g.value !== '')?.label,
    person.nickname,
    person.relation,
    person.private ? 'private' : '',
    person.auto_reply ? 'auto reply on' : '',
  ].filter(Boolean)

  return (
    <div className="mb-3 rounded-lg border border-neutral-800">
      <button
        onClick={() => setOpen(!open)}
        aria-expanded={open}
        className="flex w-full items-center justify-between px-3 py-2 text-xs text-neutral-300 hover:bg-neutral-900"
      >
        <span>
          About this person
          {facts.length > 0 && (
            <span dir="auto" className="ms-2 text-neutral-500">
              {facts.join(' · ')}
            </span>
          )}
        </span>
        <span className="text-neutral-500">{open ? '▾' : '▸'}</span>
      </button>
      {open && (
        <div className="space-y-2 border-t border-neutral-800 px-3 py-2 text-xs">
          <div className="flex items-center justify-between gap-2">
            <span className="text-neutral-400">Gender</span>
            <select
              value={person.gender}
              onChange={(e) => save({ gender: e.target.value as StylePerson['gender'] })}
              className="rounded-md border border-neutral-700 bg-neutral-950 px-2 py-1"
            >
              {GENDERS.map((g) => (
                <option key={g.value} value={g.value}>
                  {g.label}
                </option>
              ))}
            </select>
          </div>
          <div className="flex items-center justify-between gap-2">
            <span className="text-neutral-400">Nickname</span>
            <input
              dir="auto"
              value={nickname}
              onChange={(e) => setNickname(e.target.value)}
              onBlur={() => nickname !== (person.nickname || '') && save({ nickname })}
              placeholder="What you call them"
              className="w-48 rounded-md border border-neutral-700 bg-neutral-950 px-2 py-1"
            />
          </div>
          <div className="flex items-center justify-between gap-2">
            <span className="text-neutral-400">Relation</span>
            <input
              dir="auto"
              value={relation}
              onChange={(e) => setRelation(e.target.value)}
              onBlur={() => relation !== (person.relation || '') && save({ relation })}
              placeholder="e.g. brother, client, friend"
              className="w-48 rounded-md border border-neutral-700 bg-neutral-950 px-2 py-1"
            />
          </div>
          <label className="flex items-center justify-between gap-2">
            <span className="text-neutral-400">Private</span>
            <input
              type="checkbox"
              checked={person.private}
              onChange={(e) => save({ private: e.target.checked })}
              className="h-4 w-4 accent-emerald-500"
            />
          </label>
          <p className="-mt-1 text-neutral-500">
            Kept out of bulk replies. Auto reply still works if you switch it on here.
          </p>
          <label className="flex items-center justify-between gap-2">
            <span className="text-neutral-400">Auto reply</span>
            <input
              type="checkbox"
              checked={person.auto_reply}
              disabled={!autoEnabled && !person.auto_reply}
              onChange={(e) => {
                if (e.target.checked) setConfirmAuto(true)
                else save({ auto_reply: false })
              }}
              className="h-4 w-4 accent-emerald-500 disabled:opacity-40"
            />
          </label>
          {!autoEnabled && (
            <p className="text-neutral-500">
              Auto reply is off for all chats. Turn it on first in Settings, then My writing
              style.
            </p>
          )}
          {confirmAuto && (
            <div className="rounded-md border border-amber-800 bg-amber-950/40 p-2 text-amber-100">
              <p className="mb-2">
                It replies here in your style. It never sends money, codes, decisions, or answers
                to &quot;is this AI?&quot;, and never sends voice. You see every send in the log.
              </p>
              <div className="flex gap-2">
                <button
                  onClick={() => {
                    setConfirmAuto(false)
                    save({ auto_reply: true })
                  }}
                  className="rounded-md bg-amber-600 px-3 py-1 font-medium text-white hover:bg-amber-500"
                >
                  Turn on
                </button>
                <button
                  onClick={() => setConfirmAuto(false)}
                  className="rounded-md px-3 py-1 text-amber-300/80 hover:text-amber-100"
                >
                  Cancel
                </button>
              </div>
            </div>
          )}
          {error && <p className="text-red-400">Could not save: {error}</p>}
        </div>
      )}
    </div>
  )
}
