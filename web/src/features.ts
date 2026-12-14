import { useSyncExternalStore } from 'react'

// Feature flags from the bridge (GET /api/v2/features). A feature that is
// off keeps its code, but the UI hides it. Until the flags load, every
// feature counts as off, so a hidden feature never flashes on screen.

export type FeatureName = 'meetings'

let flags: Record<string, boolean> = {}
let loaded = false
let started = false
const listeners = new Set<() => void>()

function load() {
  if (started) return
  started = true
  fetch('/api/v2/features')
    .then((r) => (r.ok ? r.json() : {}))
    .then((f: Record<string, boolean>) => {
      flags = f || {}
      loaded = true
      listeners.forEach((l) => l())
    })
    .catch(() => {})
}

function subscribe(l: () => void) {
  load()
  listeners.add(l)
  return () => listeners.delete(l)
}

// useFeature reports whether a feature is on.
export function useFeature(name: FeatureName): boolean {
  return useSyncExternalStore(subscribe, () => flags[name] === true)
}

// useFeaturesLoaded reports whether the flags came back from the bridge.
// Use it before acting on "off" (like leaving a page), not just hiding.
export function useFeaturesLoaded(): boolean {
  return useSyncExternalStore(subscribe, () => loaded)
}
