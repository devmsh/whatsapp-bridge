import { useEffect, useState } from 'react'
import { api } from '../api'

// ClientChatSection is the "Client chat" switch in Contact info / Group info.
// When it is on, the task extractor also keeps a client's request to your
// team in this chat (GET/PUT /chats/{jid}/client).
export function ClientChatSection({ jid }: { jid: string }) {
  const [on, setOn] = useState<boolean | null>(null) // null while loading
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState('')

  useEffect(() => {
    let cancelled = false
    api
      .clientChat(jid)
      .then((r) => {
        if (!cancelled) setOn(r.client)
      })
      .catch(() => {
        if (!cancelled) setOn(false)
      })
    return () => {
      cancelled = true
    }
  }, [jid])

  async function toggle() {
    if (on === null || saving) return
    const next = !on
    setOn(next) // show it now; undo if the save fails
    setSaving(true)
    setError('')
    try {
      const r = await api.setClientChat(jid, next)
      setOn(r.client)
    } catch (e) {
      setOn(!next)
      setError(e instanceof Error ? e.message : 'Could not save')
    } finally {
      setSaving(false)
    }
  }

  return (
    <section className="border-b border-neutral-800">
      <button
        role="switch"
        aria-checked={on === true}
        onClick={toggle}
        disabled={on === null || saving}
        className="flex w-full items-center gap-3 px-4 py-3 text-left transition hover:bg-neutral-800/40 disabled:opacity-60"
      >
        <span className="flex h-9 w-9 items-center justify-center rounded-full bg-sky-500/15 text-sky-300">
          {/* Briefcase glyph: a chat with a client. */}
          <svg viewBox="0 0 24 24" width="16" height="16" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
            <rect x="3" y="7" width="18" height="13" rx="2" />
            <path d="M8 7V5a2 2 0 0 1 2-2h4a2 2 0 0 1 2 2v2" />
          </svg>
        </span>
        <div className="flex-1">
          <div className="text-sm text-neutral-100">Client chat</div>
          <div className="text-[11px] text-neutral-500">
            {on
              ? "Tasks include a client's requests to your team"
              : 'Tasks include only work on you or asked by you'}
          </div>
        </div>
        <span
          className={
            'relative inline-flex h-5 w-9 shrink-0 items-center rounded-full transition ' +
            (on ? 'bg-emerald-500/70' : 'bg-neutral-700')
          }
        >
          <span
            className={
              'inline-block h-4 w-4 rounded-full bg-white transition ' +
              (on ? 'translate-x-4' : 'translate-x-0.5')
            }
          />
        </span>
      </button>
      {error && <p className="px-4 pb-3 text-[11px] text-red-300">{error}</p>}
    </section>
  )
}
