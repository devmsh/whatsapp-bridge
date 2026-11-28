import { useState } from 'react'
import type { Task } from '../api'
import { Icon } from './TaskRow'
import { remindText } from './taskUtil'

// RemindDraft is the small window behind "Remind". It shows one editable
// message with every open item for that person. "Open in chat" puts the text
// in the person's chat box. It never sends by itself.
export function RemindDraft({
  name,
  tasks,
  canOpen,
  onOpenInChat,
  onClose,
}: {
  name: string
  tasks: Task[]
  canOpen: boolean
  onOpenInChat: (text: string) => void
  onClose: () => void
}) {
  const [text, setText] = useState(() => remindText(name, tasks))
  return (
    <div
      className="absolute inset-0 z-40 grid place-items-center bg-[rgba(11,20,26,.45)]"
      onClick={onClose}
      onKeyDown={(e) => {
        if (e.key === 'Escape') onClose()
      }}
    >
      <div
        role="dialog"
        aria-label={'Remind ' + name}
        onClick={(e) => e.stopPropagation()}
        className="w-[min(440px,92%)] overflow-hidden rounded-xl bg-neutral-950 shadow-[0_10px_40px_rgba(0,0,0,.35)]"
      >
        <div dir="auto" className="px-4 pb-1.5 pt-3.5 text-[15px] font-semibold text-neutral-100">
          Remind {name}
        </div>
        <div className="px-4 pb-2.5 text-[13px] text-neutral-400">
          {tasks.length} open item{tasks.length === 1 ? '' : 's'}. Edit the text if you like. Nothing is sent
          until you press send in the chat.
          <textarea
            autoFocus
            dir="auto"
            value={text}
            onChange={(e) => setText(e.target.value)}
            className="mt-2 min-h-[150px] w-full resize-y rounded-lg border border-neutral-700 bg-neutral-900 p-2.5 text-[13px] text-neutral-100 outline-none focus:border-emerald-600"
          />
        </div>
        <div className="flex items-center justify-end gap-2 px-4 pb-3.5 pt-2.5">
          {!canOpen && <span className="me-auto text-xs text-neutral-500">No chat with this person yet</span>}
          <button
            onClick={onClose}
            className="rounded-md border border-neutral-700 px-2.5 py-1 text-[12.5px] text-neutral-200 hover:bg-neutral-900"
          >
            Cancel
          </button>
          <button
            disabled={!canOpen || !text.trim()}
            onClick={() => onOpenInChat(text)}
            className="inline-flex items-center gap-1.5 rounded-md border border-emerald-600 bg-emerald-600 px-2.5 py-1 text-[12.5px] font-semibold text-white hover:bg-emerald-700 disabled:opacity-50 [&>svg]:h-3.5 [&>svg]:w-3.5"
          >
            {Icon.chat}
            <span dir="auto">Open in chat with {name.split(' ')[0]}</span>
          </button>
        </div>
      </div>
    </div>
  )
}
