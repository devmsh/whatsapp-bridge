import { useEffect, useState } from 'react'
import { api, type AIEngine, type HiddenStorage, type MediaPolicy } from './api'
import { isUnlocked } from './hidden'
import { readTheme, setTheme, type ThemeChoice } from './theme'

const TYPES: { key: keyof MediaPolicy; label: string; hint: string }[] = [
  { key: 'images', label: 'Images', hint: 'Photos' },
  { key: 'audio', label: 'Voice notes & audio', hint: 'Voice messages' },
  { key: 'video', label: 'Video', hint: 'Can be large' },
  { key: 'documents', label: 'Documents', hint: 'PDFs, files' },
  { key: 'stickers', label: 'Stickers', hint: '' },
]

const THEMES: { value: ThemeChoice; label: string }[] = [
  { value: 'light', label: 'Light' },
  { value: 'dark', label: 'Dark' },
  { value: 'system', label: 'System' },
]

// ThemePicker switches the palette. The change is instant — setTheme stamps the
// resolved theme on <html> and the CSS repaints — so there is nothing to save.
function ThemePicker() {
  const [choice, setChoice] = useState<ThemeChoice>(() => readTheme())

  function pick(next: ThemeChoice) {
    setChoice(next)
    setTheme(next)
  }

  return (
    <div className="mb-6">
      <div className="mb-2 text-sm font-medium">Appearance</div>
      <div className="flex gap-1 rounded-lg bg-neutral-950 p-1">
        {THEMES.map((t) => (
          <button
            key={t.value}
            onClick={() => pick(t.value)}
            aria-pressed={choice === t.value}
            className={
              'flex-1 rounded-md px-3 py-1.5 text-sm transition ' +
              (choice === t.value
                ? 'bg-neutral-800 font-medium text-neutral-100'
                : 'text-neutral-400 hover:text-neutral-200')
            }
          >
            {t.label}
          </button>
        ))}
      </div>
      <p className="mt-2 text-xs text-neutral-500">
        System follows your Mac's light or dark setting and changes with it.
      </p>
    </div>
  )
}

const ENGINE_LABELS: Record<string, string> = {
  claude: 'Claude (your subscription)',
  ollama: 'Ollama (local model)',
}

// AIEngineSetting picks the engine that does the AI work (tasks, meetings)
// and that engine's model. Each engine keeps its own model.
function AIEngineSetting() {
  const [state, setState] = useState<AIEngine | null>(null)
  const [ollamaModels, setOllamaModels] = useState<string[]>([])
  const [error, setError] = useState('')

  useEffect(() => {
    api.aiEngine().then(setState).catch(() => {})
    api.ollamaModels().then((r) => setOllamaModels(r.models || [])).catch(() => {})
  }, [])

  async function save(engine: string, model?: string) {
    setError('')
    try {
      setState(await api.setAIEngine(engine, model))
    } catch (e) {
      setError(e instanceof Error ? e.message : 'Could not save')
    }
  }

  if (!state) return null
  const models = state.engine === 'claude' ? state.claude_models : ollamaModels
  const options = models.includes(state.model) ? models : [state.model, ...models]
  return (
    <div className="mb-6">
      <div className="mb-2 text-sm font-medium">AI engine</div>
      <div className="space-y-1">
        {state.engines.map((e) => (
          <label
            key={e}
            className="flex cursor-pointer items-center justify-between rounded-lg px-3 py-2 hover:bg-neutral-800"
          >
            <span className="text-sm">{ENGINE_LABELS[e] || e}</span>
            <input
              type="radio"
              name="ai-engine"
              checked={state.engine === e}
              onChange={() => save(e)}
              className="h-4 w-4 accent-emerald-500"
            />
          </label>
        ))}
      </div>
      <div className="mt-2 flex items-center justify-between rounded-lg px-3 py-2">
        <span className="text-sm">Model</span>
        <select
          value={state.model}
          onChange={(ev) => save(state.engine, ev.target.value)}
          className="rounded-md border border-neutral-700 bg-neutral-950 px-2 py-1 text-sm"
        >
          {options.map((m) => (
            <option key={m} value={m}>
              {m}
            </option>
          ))}
        </select>
      </div>
      <p className={`px-3 text-xs ${state.ready ? 'text-neutral-500' : 'text-red-400'}`}>
        {state.ready ? 'Ready.' : `Not ready: ${state.ready_error}. AI jobs wait until it is.`}
      </p>
      {error && <p className="mt-1 px-3 text-xs text-red-400">{error}</p>}
    </div>
  )
}

// HiddenStorageSetting is the "don't save hidden chats" switch. Turning it on
// deletes everything already saved for hidden chats, so it asks once more
// before it does that. Changing it needs the hidden chats to be unlocked.
function HiddenStorageSetting() {
  const [state, setState] = useState<HiddenStorage | null>(null)
  const [confirming, setConfirming] = useState(false)
  const [busy, setBusy] = useState(false)
  const [note, setNote] = useState('')
  const unlocked = isUnlocked()

  useEffect(() => {
    api.hiddenStorage().then(setState).catch(() => {})
  }, [])

  async function apply(noSave: boolean) {
    setBusy(true)
    setNote('')
    try {
      const next = await api.setHiddenStorage(noSave)
      setState(next)
      if (next.purged) {
        const mb = Math.round(next.purged.bytes_freed / 1024 / 1024)
        setNote(
          `Deleted ${next.purged.messages} messages and ${next.purged.files_deleted} files (${mb} MB).`,
        )
      }
    } catch (e) {
      setNote(e instanceof Error ? e.message : 'Could not save')
    } finally {
      setBusy(false)
      setConfirming(false)
    }
  }

  if (!state) return null
  return (
    <div className="mb-6">
      <div className="mb-2 text-sm font-medium">Hidden chats</div>
      <label className="flex items-center justify-between rounded-lg px-3 py-2">
        <span className="text-sm">
          Don&apos;t save hidden chats
          <span className="ml-2 text-xs text-neutral-500">{state.hidden_count} hidden</span>
        </span>
        <input
          type="checkbox"
          checked={state.no_save}
          disabled={!unlocked || busy}
          onChange={() => (state.no_save ? apply(false) : setConfirming(true))}
          className="h-4 w-4 accent-emerald-500"
        />
      </label>
      <p className="px-3 text-xs text-neutral-500">
        {unlocked
          ? 'When on, the bridge saves no messages or media of hidden chats. They stay on your phone.'
          : 'Unlock hidden chats to change this.'}
      </p>
      {confirming && (
        <div className="mt-2 rounded-lg border border-red-900 bg-red-950/40 p-3 text-xs">
          <p className="mb-2">
            This deletes all saved messages and media of your hidden chats from this Mac. You
            cannot undo it.
          </p>
          <div className="flex gap-2">
            <button
              onClick={() => apply(true)}
              disabled={busy}
              className="rounded-md bg-red-600 px-3 py-1 font-medium text-white hover:bg-red-500 disabled:opacity-50"
            >
              {busy ? 'Deleting…' : 'Turn on and delete'}
            </button>
            <button
              onClick={() => setConfirming(false)}
              className="rounded-md px-3 py-1 text-neutral-400 hover:text-neutral-200"
            >
              Cancel
            </button>
          </div>
        </div>
      )}
      {note && <p className="mt-2 px-3 text-xs text-emerald-400">{note}</p>}
    </div>
  )
}

// MediaSettings is a modal to control which media auto-downloads. Changes apply
// to newly received messages immediately and persist across restarts.
export function MediaSettings({ onClose }: { onClose: () => void }) {
  const [policy, setPolicy] = useState<MediaPolicy | null>(null)
  const [saving, setSaving] = useState(false)
  const [saved, setSaved] = useState(false)

  useEffect(() => {
    api.mediaSettings().then(setPolicy).catch(() => {})
  }, [])

  function toggle(key: keyof MediaPolicy) {
    if (!policy) return
    setPolicy({ ...policy, [key]: !policy[key] })
    setSaved(false)
  }

  async function save() {
    if (!policy) return
    setSaving(true)
    try {
      const next = await api.setMediaSettings(policy)
      setPolicy(next)
      setSaved(true)
    } finally {
      setSaving(false)
    }
  }

  return (
    <div
      className="fixed inset-0 z-50 flex items-center justify-center bg-black/60 p-4"
      onClick={onClose}
    >
      <div
        className="w-full max-w-md rounded-2xl border border-neutral-800 bg-neutral-900 p-6 text-neutral-100"
        onClick={(e) => e.stopPropagation()}
      >
        <div className="mb-4 flex items-center justify-between">
          <h2 className="text-base font-semibold">Settings</h2>
          <button onClick={onClose} className="text-neutral-500 hover:text-neutral-300">
            ✕
          </button>
        </div>

        <ThemePicker />

        <AIEngineSetting />

        <HiddenStorageSetting />

        <div className="mb-2 text-sm font-medium">Media download</div>

        {!policy ? (
          <div className="py-8 text-center text-sm text-neutral-500">Loading…</div>
        ) : (
          <>
            <p className="mb-4 text-xs text-neutral-500">
              Choose what downloads automatically. Skipped media is still recorded — only the file
              is not saved.
            </p>

            <div className="space-y-1">
              {TYPES.map((t) => (
                <label
                  key={t.key}
                  className="flex cursor-pointer items-center justify-between rounded-lg px-3 py-2 hover:bg-neutral-800"
                >
                  <span className="text-sm">
                    {t.label}
                    {t.hint && <span className="ml-2 text-xs text-neutral-500">{t.hint}</span>}
                  </span>
                  <input
                    type="checkbox"
                    checked={!!policy[t.key]}
                    onChange={() => toggle(t.key)}
                    className="h-4 w-4 accent-emerald-500"
                  />
                </label>
              ))}
            </div>

            <div className="mt-4 flex items-center justify-between rounded-lg px-3 py-2">
              <span className="text-sm">
                Max size <span className="text-xs text-neutral-500">(MB, 0 = no limit)</span>
              </span>
              <input
                type="number"
                min={0}
                value={policy.max_size_mb}
                onChange={(e) => {
                  setPolicy({ ...policy, max_size_mb: Math.max(0, Number(e.target.value) || 0) })
                  setSaved(false)
                }}
                className="w-20 rounded-md border border-neutral-700 bg-neutral-950 px-2 py-1 text-right text-sm"
              />
            </div>

            <button
              onClick={save}
              disabled={saving}
              className="mt-5 w-full rounded-lg bg-emerald-500 px-4 py-2 text-sm font-medium text-neutral-950 transition hover:bg-emerald-400 disabled:opacity-50"
            >
              {saving ? 'Saving…' : saved ? 'Saved ✓' : 'Save'}
            </button>
          </>
        )}
      </div>
    </div>
  )
}
