import { useEffect, useRef, useState } from 'react'
import { api, type ChatCirclesInfo, type Circle } from '../../api'
import { usePoll } from '../../hooks/usePoll'
import { navigate } from '../../router/hash'
import { descendantIds } from '../circleTree'

// Small pieces that link to a circle home (#/circles/<id>). A chip opens the
// circle; changing membership is always a separate "Edit circles" action.

// openCircle opens a circle home. It is a user action, so it adds a history
// entry (Back returns to where you were). It keeps the open chat and task:
// Explorer hides them while the circle page is on screen (Escape and the mac
// shell treat them as closed) and shows them again on Back.
export function openCircle(id: number) {
  navigate({ kind: 'circle', id, tab: 'home' })
}

const DOT_FALLBACK = '#737373'

// leafCircleIds drops a circle when a circle under it is in the list too:
// [MoFA, Sentra, ID8, OneStudio] is just MoFA (its parents are implied).
// The order of the list is kept.
export function leafCircleIds(ids: number[], circles: Circle[]): number[] {
  const set = new Set(ids)
  return ids.filter((id) => {
    for (const d of descendantIds(circles, id)) if (set.has(d)) return false
    return true
  })
}

// CircleChipLink is one circle as a link: colour dot, name, "›".
export function CircleChipLink({
  circle,
  onOpen,
  suffix,
  title,
  go = openCircle,
}: {
  circle: Pick<Circle, 'id' | 'name' | 'color'>
  /** Runs before the circle opens (close a panel, for example). */
  onOpen?: () => void
  /** Opens the circle. The default changes the URL to #/circles/<id>. */
  go?: (id: number) => void
  /** Extra text after the name, like "+2". */
  suffix?: string
  title?: string
}) {
  return (
    <button
      type="button"
      onClick={(e) => {
        e.stopPropagation()
        onOpen?.()
        go(circle.id)
      }}
      // The chip can sit inside a row that opens on Enter (TaskRow). Keep the
      // key here, so Enter opens only the circle.
      onKeyDown={(e) => {
        if (e.key === 'Enter' || e.key === ' ') e.stopPropagation()
      }}
      title={title || `Open ${circle.name}`}
      className="inline-flex min-w-0 max-w-[14rem] items-center gap-1.5 rounded-full border border-neutral-700 bg-neutral-950 px-2 py-[1px] text-xs text-neutral-200 transition hover:border-emerald-500 hover:text-emerald-300"
    >
      <span
        aria-hidden="true"
        className="h-2 w-2 shrink-0 rounded-full"
        style={{ backgroundColor: circle.color || DOT_FALLBACK }}
      />
      <bdi className="truncate">{circle.name}</bdi>
      {suffix && <span className="text-neutral-400">{suffix}</span>}
      <span aria-hidden="true" className="text-neutral-400">
        ›
      </span>
    </button>
  )
}

// useChatCirclesInfo loads the circles of one chat (and if a DM is shared).
// `version` reloads it after an edit here. `reloadKey` reloads it after an
// edit somewhere else (pass the circles list: it changes after every circle
// edit, merge or unlock). Only a new chat clears it first, so a reload does
// not make the chip flicker.
export function useChatCirclesInfo(jid: string, version: number, reloadKey?: unknown) {
  const [info, setInfo] = useState<ChatCirclesInfo | null>(null)
  const lastJid = useRef(jid)
  useEffect(() => {
    let cancel = false
    if (lastJid.current !== jid) {
      lastJid.current = jid
      setInfo(null)
    }
    api
      .chatCirclesInfo(jid)
      // An older bridge answers this path with a plain chat row (no
      // circle_ids): show no chip then.
      .then((i) => !cancel && setInfo(Array.isArray(i?.circle_ids) ? i : null))
      .catch(() => {
        /* keep the last info */
      })
    return () => {
      cancel = true
    }
  }, [jid, version, reloadKey])
  // Never show the circles of the chat you just left.
  return info && info.jid === jid ? info : null
}

// ChatCircleChip is the circle chip next to the chat name.
//   - Group, or a DM fully in a circle: a link with the circle name, and
//     "+N" when the chat is in more circles (the other ones are in the list
//     behind "▾").
//   - Shared DM: "Shared · N circles ▾", a small list of links.
//   - No circle: nothing (Edit circles still adds one).
export function ChatCircleChip({ info, circles }: { info: ChatCirclesInfo | null; circles: Circle[] }) {
  const [open, setOpen] = useState(false)
  const btnRef = useRef<HTMLButtonElement>(null)
  useEffect(() => setOpen(false), [info?.jid])
  if (!info) return null
  const byId = new Map(circles.map((c) => [c.id, c]))
  const mine = info.circle_ids.map((id) => byId.get(id)).filter((c): c is Circle => !!c)
  if (mine.length === 0) return null

  const close = () => {
    setOpen(false)
    btnRef.current?.focus()
  }

  const list = open && (
    <>
      <div className="fixed inset-0 z-10" onClick={() => setOpen(false)} />
      <div
        role="dialog"
        aria-label={info.shared ? 'Circles of this person' : 'Circles of this chat'}
        onKeyDown={(e) => {
          if (e.key === 'Escape') {
            // Close only this list: not the panel, not Focus, no relock.
            e.preventDefault()
            e.stopPropagation()
            close()
          }
        }}
        className="absolute start-0 top-7 z-20 flex max-h-72 w-64 max-w-[calc(100vw-2rem)] flex-col overflow-y-auto rounded-lg border border-neutral-700 bg-neutral-950 p-1 shadow-xl"
      >
        {info.shared && (
          <p className="px-2 pb-1 pt-1 text-[11.5px] text-neutral-400">
            This person is in {mine.length} circles, so the chat belongs to none of them.
          </p>
        )}
        {mine.map((c, i) => (
          <button
            key={c.id}
            autoFocus={i === 0}
            onClick={() => {
              setOpen(false)
              openCircle(c.id)
            }}
            className="flex w-full items-center gap-2 rounded-md px-2 py-1.5 text-start text-sm text-neutral-200 hover:bg-neutral-900 focus:bg-neutral-900 focus:outline-none"
          >
            <span
              aria-hidden="true"
              className="h-2.5 w-2.5 shrink-0 rounded-full"
              style={{ backgroundColor: c.color || DOT_FALLBACK }}
            />
            <bdi className="min-w-0 flex-1 truncate">{c.name}</bdi>
            <span aria-hidden="true" className="text-neutral-400">
              ›
            </span>
          </button>
        ))}
      </div>
    </>
  )

  const more = (
    <button
      ref={btnRef}
      type="button"
      onClick={() => setOpen((o) => !o)}
      aria-expanded={open}
      aria-haspopup="dialog"
      title={info.shared ? `This person is in ${mine.length} circles` : `In ${mine.length} circles`}
      className="inline-flex shrink-0 items-center gap-1 rounded-full border border-neutral-700 bg-neutral-950 px-2 py-[1px] text-xs text-neutral-300 transition hover:border-emerald-500 hover:text-emerald-300"
    >
      {info.shared ? `Shared · ${mine.length} circles` : `+${mine.length - 1}`}
      <span aria-hidden="true" className="text-neutral-400">
        ▾
      </span>
    </button>
  )

  return (
    <span className="relative flex min-w-0 items-center gap-1">
      {!info.shared && <CircleChipLink circle={mine[0]} />}
      {(info.shared || mine.length > 1) && more}
      {list}
    </span>
  )
}

// useCircleChatMap loads the circles of every chat for the chat list (dots
// and the circle filter). It polls slowly with usePoll (visibility-gated) and
// reloads when `version` changes (after a circle edit).
//
// `loaded` is false until the first good answer. Focus must wait for it: with
// no map yet, every chat looks outside the circle. After a failed load it
// tries again soon (15 s), not after the slow 5 minutes.
export function useCircleChatMap(version: unknown): { map: Record<string, ChatCirclesInfo>; loaded: boolean } {
  const [map, setMap] = useState<Record<string, ChatCirclesInfo>>({})
  const [loaded, setLoaded] = useState(false)
  const [failed, setFailed] = useState(false)
  usePoll(
    async () => {
      try {
        setMap(await api.circleChatMap())
        setLoaded(true)
        setFailed(false)
      } catch {
        /* keep the last map, try again soon */
        setFailed(true)
      }
    },
    failed ? 15_000 : 300_000,
    [version],
  )
  return { map, loaded }
}
