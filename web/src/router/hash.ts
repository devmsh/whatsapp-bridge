import { useMemo, useSyncExternalStore } from 'react'

// A very small hash router. The URL after "#" is the only source of truth
// for which page is open. Hash URLs never reach the Go server, and the
// macOS app keeps the hash on reload.
//
// Routes today:
//   (empty)                    no page in the URL (chats and the other tabs)
//   #/circles                  the Circles list
//   #/circles/<id>             one circle (home tab)
//   #/circles/<id>/<tab>       one circle, tab = home | people | settings
//   #chat=<jid>                old deep link to a chat (read only, kept working)
//
// Chats are not written to the URL yet. When they are: never write a hidden
// chat, or a chat that is only unlocked for now.

export type CircleTab = 'home' | 'people' | 'settings'

export type Route =
  | { kind: 'none' }
  | { kind: 'circles' }
  | { kind: 'circle'; id: number; tab: CircleTab }
  | { kind: 'chat'; jid: string }

const TABS: CircleTab[] = ['home', 'people', 'settings']

export function parseHash(hash: string): Route {
  const legacy = /(?:^|[#&])chat=([^&]+)/.exec(hash)
  if (legacy) {
    try {
      return { kind: 'chat', jid: decodeURIComponent(legacy[1]) }
    } catch {
      return { kind: 'none' }
    }
  }
  const parts = hash.replace(/^#\/?/, '').split('/').filter(Boolean)
  if (parts[0] !== 'circles') return { kind: 'none' }
  if (parts.length === 1) return { kind: 'circles' }
  const id = Number(parts[1])
  if (!Number.isInteger(id) || id <= 0) return { kind: 'circles' }
  const tab = TABS.includes(parts[2] as CircleTab) ? (parts[2] as CircleTab) : 'home'
  return { kind: 'circle', id, tab }
}

export function formatRoute(r: Route): string {
  switch (r.kind) {
    case 'none':
      return ''
    case 'circles':
      return '#/circles'
    case 'circle':
      return r.tab === 'home' ? `#/circles/${r.id}` : `#/circles/${r.id}/${r.tab}`
    case 'chat':
      return '#chat=' + encodeURIComponent(r.jid)
  }
}

// pushState and replaceState do not fire any event, so navigate() tells
// the subscribers itself. Back and Forward fire popstate / hashchange.
const listeners = new Set<() => void>()

function subscribe(cb: () => void) {
  listeners.add(cb)
  window.addEventListener('hashchange', cb)
  window.addEventListener('popstate', cb)
  return () => {
    listeners.delete(cb)
    window.removeEventListener('hashchange', cb)
    window.removeEventListener('popstate', cb)
  }
}

const getHash = () => window.location.hash

// navigate opens a route. Call it only for a user action: it adds a history
// entry, so Back works. Use { replace: true } to change the URL without a new
// entry (fixes, redirects, privacy). It does nothing when the URL is already
// the same, so a change that came from the URL never pushes again.
export function navigate(to: Route, opts: { replace?: boolean } = {}) {
  const hash = formatRoute(to)
  if (hash === window.location.hash) return
  const url = window.location.pathname + window.location.search + hash
  if (opts.replace) window.history.replaceState(window.history.state, '', url)
  else window.history.pushState(null, '', url)
  listeners.forEach((l) => l())
}

// useRoute returns the current route and re-renders when it changes.
export function useRoute(): Route {
  const hash = useSyncExternalStore(subscribe, getHash)
  return useMemo(() => parseHash(hash), [hash])
}
