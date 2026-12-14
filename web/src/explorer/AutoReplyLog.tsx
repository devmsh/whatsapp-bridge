import { useCallback, useState } from 'react'
import { api, type AutoReply } from '../api'
import { usePoll } from '../hooks/usePoll'

function timeOf(ts: number): string {
  const ms = ts > 1e12 ? ts : ts * 1000
  return new Date(ms).toLocaleString([], {
    month: 'short',
    day: 'numeric',
    hour: '2-digit',
    minute: '2-digit',
  })
}

// AutoReplyLog shows what auto reply did since the user last looked. A small
// bar sits on top of the chat list while there is something unseen; it opens
// a list of sent replies and of messages left for the user.
// It polls with usePoll (stops when the window is hidden), never setInterval.
export function AutoReplyLog({ onOpenChat }: { onOpenChat: (jid: string) => void }) {
  const [items, setItems] = useState<AutoReply[]>([])
  const [unseen, setUnseen] = useState(0)
  const [open, setOpen] = useState(false)
  const [error, setError] = useState('')

  const load = useCallback(async () => {
    try {
      const r = await api.autoReplies(true)
      setItems(r.items || [])
      setUnseen(r.unseen || 0)
    } catch {
      // The bridge may not have this yet. Show nothing.
    }
  }, [])
  usePoll(load, 30_000, [load])

  async function markAllSeen() {
    setError('')
    try {
      await api.markAutoReplySeen('all')
      setItems([])
      setUnseen(0)
      setOpen(false)
    } catch (e) {
      setError(e instanceof Error ? e.message : 'Could not save')
    }
  }

  // openItem marks one row seen and opens its chat (sent and left rows).
  function openItem(it: AutoReply) {
    api.markAutoReplySeen(it.id).catch(() => {})
    setItems((xs) => xs.filter((x) => x.id !== it.id))
    setUnseen((n) => Math.max(0, n - 1))
    setOpen(false)
    onOpenChat(it.chat_jid)
  }

  if (unseen <= 0 || items.length === 0) return null

  const sent = items.filter((i) => i.status === 'sent')
  const left = items.filter((i) => i.status !== 'sent')
  const sentChats = new Set(sent.map((i) => i.chat_jid)).size

  return (
    <div className="border-b border-neutral-800">
      <button
        onClick={() => setOpen(!open)}
        aria-expanded={open}
        className="flex w-full items-center justify-between px-3 py-2 text-xs text-emerald-200 hover:bg-neutral-900"
      >
        <span>
          🤖{' '}
          {sentChats > 0 && (
            <>
              Auto replied in {sentChats} chat{sentChats === 1 ? '' : 's'}
            </>
          )}
          {left.length > 0 && (
            <span className="text-amber-300">
              {sentChats > 0 ? ' · ' : ''}
              {left.length} left for you
            </span>
          )}
        </span>
        <span className="text-neutral-500">{open ? '▾' : '▸'}</span>
      </button>
      {open && (
        <div className="max-h-80 space-y-2 overflow-y-auto px-3 pb-3 text-xs">
          {left.length > 0 && (
            <div>
              <div className="mb-1 font-medium text-amber-300">Left for you</div>
              <ul className="space-y-1">
                {left.map((it) => (
                  <li key={it.id}>
                    <button
                      onClick={() => openItem(it)}
                      className="w-full rounded-lg border border-amber-900/60 bg-amber-950/30 px-2 py-1.5 text-start hover:border-amber-700"
                    >
                      <div className="flex justify-between gap-2">
                        <span dir="auto" className="font-medium text-neutral-100">
                          {it.chat_name || it.chat_jid}
                        </span>
                        <span className="shrink-0 text-neutral-500">{timeOf(it.created_at)}</span>
                      </div>
                      {it.trigger_preview && (
                        <div dir="auto" className="truncate text-neutral-400">
                          {it.trigger_preview}
                        </div>
                      )}
                      <div dir="auto" className="text-amber-200/80">
                        {it.status === 'failed' ? 'Failed: ' : ''}
                        {it.reason}
                      </div>
                      {(it.options || []).length > 0 && (
                        <div className="mt-1 flex flex-wrap gap-1">
                          {(it.options || []).map((o, i) => (
                            <span
                              key={i}
                              dir="auto"
                              className="rounded border border-amber-800/60 px-1.5 py-0.5 text-amber-100"
                            >
                              {o}
                            </span>
                          ))}
                        </div>
                      )}
                    </button>
                  </li>
                ))}
              </ul>
            </div>
          )}
          {sent.length > 0 && (
            <div>
              <div className="mb-1 font-medium text-emerald-300">Sent</div>
              <ul className="space-y-1">
                {sent.map((it) => (
                  <li key={it.id}>
                    <button
                      onClick={() => openItem(it)}
                      className="w-full rounded-lg border border-neutral-800 bg-neutral-900/40 px-2 py-1.5 text-start hover:border-neutral-600"
                    >
                      <div className="flex justify-between gap-2">
                        <span dir="auto" className="font-medium text-neutral-100">
                          {it.chat_name || it.chat_jid}
                        </span>
                        <span className="shrink-0 text-neutral-500">{timeOf(it.created_at)}</span>
                      </div>
                      <div dir="auto" className="whitespace-pre-wrap text-neutral-300">
                        {it.text}
                      </div>
                    </button>
                  </li>
                ))}
              </ul>
            </div>
          )}
          <div className="flex items-center justify-between pt-1">
            <span className="text-neutral-500">Click an item to open that chat.</span>
            <button
              onClick={markAllSeen}
              className="rounded-md border border-neutral-700 px-2 py-0.5 text-neutral-300 hover:bg-neutral-800"
            >
              Mark all seen
            </button>
          </div>
          {error && <div className="text-red-400">{error}</div>}
        </div>
      )}
    </div>
  )
}
