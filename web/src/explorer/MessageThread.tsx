import { useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react'
import { api, type CallEvent, type Chat, type ChatEvent, type Circle, type GroupParticipant, type Message, type PresenceEntry, type Tag } from '../api'
import {
  chatTitle, dayLabel, isGroup, isNewsletter, isStatus, jidUser, mediaURL, senderTitle,
  type MentionEntry,
} from './format'
import { senderColor } from './colors'
import { MessageBubble } from './MessageBubble'
import { ChatCircles } from './ChatCircles'
import { ChatCircleChip, useChatCirclesInfo } from './circles/CircleLinks'
import { useChatCircles } from './circles/CirclePicker'
import { TagChips, TagEditor } from './Tags'
import { ExtractionsModal } from './Extractions'
import { ProfileCard } from './ProfileCard'
import { ChatAvatar } from './ChatAvatar'
import { DraftRepliesPopover } from './DraftReplies'
import { DashboardModal } from './Dashboard'
import { HideChatDialog } from './HideChatDialog'
import { hasAnyChatUnlock, isUnlocked, setUnlockToken } from '../hidden'
import { ImageLightbox, type LightboxImage } from './ImageLightbox'
import { ForwardPicker } from './ForwardPicker'
import { EmojiPicker } from './EmojiPicker'
import { QuickReplyPicker } from './QuickReplyPicker'
import { MessageInfo } from './MessageInfo'
import { PollComposer } from './PollComposer'
import { MeetingBar } from './MeetingBar'
import { ScheduleSendModal } from './ScheduleSendModal'
import { SendLocationModal } from './SendLocationModal'
import { SendContactModal } from './SendContactModal'
import { StickerTray } from './StickerTray'
import { useScheduledMessages, type ScheduledMessage } from '../hooks/useScheduledMessages'
import { SharedMediaModal } from './SharedMediaModal'
import { GroupInfoModal } from './GroupInfoModal'
import { ContactInfoModal } from './ContactInfoModal'
import { ClickToChatModal } from './ClickToChatModal'
import { ChatLabelPicker } from './ChatLabelPicker'
import { useChatWallpaper } from '../hooks/useChatWallpaper'
import { HeaderOverflow } from './HeaderOverflow'
import { usePoll } from '../hooks/usePoll'
import { useBlocklist } from '../hooks/useBlocklist'
import { usePinnedMessages } from '../hooks/usePinnedMessages'

const PAGE = 100

// MessageThread loads and renders the conversation for one chat, appends live
// messages, and supports loading earlier history.
export function MessageThread({
  jid,
  chats,
  nameMap,
  mentionIndex,
  selfDigits,
  liveMsg,
  circles,
  allTags,
  contactTags,
  initialDraft = '',
  onDraftConsumed,
  onCirclesChanged,
  onTagsChanged,
  onOpenTask,
  onOpenMeeting,
  onTasksChanged,
  onOpenChatTasks,
  onOpenChat,
  onOpenCircle,
  onSent,
  pendingJumpId,
  onJumpHandled,
  openTaskCount = 0,
  tasksPanelOpen = false,
  onToggleTasksPanel,
  onClosePanel,
}: {
  jid: string
  chats: Chat[]
  nameMap: Map<string, string>
  mentionIndex: Map<string, MentionEntry>
  /** Digit identifiers of the current user — bubbles use this to highlight
   *  @-mention chips that ping you (and add a faint emerald ring on the
   *  bubble itself when you've been mentioned). */
  selfDigits?: Set<string>
  liveMsg: Message | null
  circles: Circle[]
  allTags: Tag[]
  contactTags: Record<string, Tag[]>
  initialDraft?: string
  onDraftConsumed?: () => void
  onCirclesChanged: () => void
  onTagsChanged: () => void
  onOpenTask: (id: number) => void
  /** Open the full meeting page — used by the bar above the composer. */
  onOpenMeeting?: (id: number) => void
  onTasksChanged: () => void
  onOpenChatTasks: (jid: string) => void
  onOpenChat?: (jid: string, draft?: string) => void
  onOpenCircle?: (id: number) => void
  onSent?: (m: Message) => void
  /** Message the parent (Explorer) wants us to jump to — set when the
   *  universal search or the Mentions page picks a message result. The
   *  thread fires jumpToMessage(id) + calls onJumpHandled to clear it. When
   *  `ts` is supplied and the message isn't in the loaded window, the
   *  thread asks the bridge for a bigger window anchored on that timestamp
   *  (see api.messages' includeTs) instead of giving up — this is what lets
   *  the Mentions page land on a mention older than the default page. Search
   *  hits don't carry a timestamp, so they keep the old "Load earlier is the
   *  escape hatch" behaviour. */
  pendingJumpId?: { id: string; ts?: number } | null
  onJumpHandled?: () => void
  /** Open tasks of this chat (made here or linked here), for the header pill. */
  openTaskCount?: number
  tasksPanelOpen?: boolean
  /** Opens or closes the chat tasks panel. No pill without it. */
  onToggleTasksPanel?: () => void
  /** The chat is in a side panel (the circle home). The header gets Back
   *  (phone) and Close (wide) and is lighter: no tags button and no AI
   *  purpose line (the full chat keeps them). */
  onClosePanel?: () => void
}) {
  const [messages, setMessages] = useState<Message[]>([])
  // Protocol-level events scoped to this chat (disappearing-timer changes,
  // etc). Loaded alongside messages, merged into the Timeline by timestamp.
  const [chatEvents, setChatEvents] = useState<ChatEvent[]>([])
  // Voice / video call events for this chat — also merged into the Timeline
  // as inline pills (WA mobile shows "📞 Voice call · 14:32" inline).
  const [chatCalls, setChatCalls] = useState<CallEvent[]>([])
  const [limit, setLimit] = useState(PAGE)
  const [loading, setLoading] = useState(true)
  const [hasMore, setHasMore] = useState(false)
  const [extracting, setExtracting] = useState(false)
  const [showHistory, setShowHistory] = useState(false)
  const [liveRunId, setLiveRunId] = useState<string | null>(null)
  const [showDrafts, setShowDrafts] = useState(false)
  const [composerDraft, setComposerDraft] = useState('')
  const [showDashboard, setShowDashboard] = useState(false)
  const [showHideDialog, setShowHideDialog] = useState(false)
  const [replyTo, setReplyTo] = useState<Message | null>(null)
  // The message currently being edited (your own text bubble, inside WA's
  // 15-minute window). Setting it puts the Composer into edit mode: textarea
  // pre-filled with the original body, a pencil-marked chip above, and Send
  // routes through api.edit instead of api.send. Mutually exclusive with
  // replyTo — picking one clears the other.
  const [editingMsg, setEditingMsg] = useState<Message | null>(null)
  // null = closed. Index into lightboxImages when the user clicks an image.
  const [lightboxIdx, setLightboxIdx] = useState<number | null>(null)
  // null = closed. The message staged for forwarding to N other chats.
  const [forwardMsg, setForwardMsg] = useState<Message | null>(null)
  // null = closed. The own-message whose delivery receipts the user wants
  // to inspect via the "Info" action. Opens MessageInfo modal.
  const [infoMsg, setInfoMsg] = useState<Message | null>(null)
  // Shared-media grid open/closed. WA's chat-info → Media tab equivalent.
  // Tapping a thumbnail closes this and re-opens the existing lightbox at
  // that index, so the gallery-to-image flow re-uses cycle-N machinery.
  const [mediaGalleryOpen, setMediaGalleryOpen] = useState(false)
  // Group info modal open/closed (groups only). WA's chat-info → Members
  // tab equivalent: hero avatar + member count + sorted participant list
  // with admin badges. Clicking a member opens a DM with them.
  const [groupInfoOpen, setGroupInfoOpen] = useState(false)
  // Date-jump open/closed. Clicking the 📅 button in the chat header
  // pops a native date input; picking a date scrolls to the first
  // message on/after that day in the loaded window.
  const [dateJumpOpen, setDateJumpOpen] = useState(false)
  // Contact info modal open/closed (DMs only). The DM-side equivalent of
  // GroupInfo — focused hero + tags + activity, plus a footer link to
  // the heavier Dashboard view.
  const [contactInfoOpen, setContactInfoOpen] = useState(false)
  // Click-to-chat (wa.me link + QR) modal — DMs only.
  const [clickToChatOpen, setClickToChatOpen] = useState(false)
  // Chat-labels picker popover (WA Business color labels).
  const [labelPickerOpen, setLabelPickerOpen] = useState(false)
  // IDs of messages the user has selected for batch actions. Non-empty
  // means "select mode" is on; bubbles then show a checkbox overlay
  // and clicking a bubble toggles its selection instead of acting on it.
  const [selectedIds, setSelectedIds] = useState<Set<string>>(new Set())
  // null = closed. When set, ForwardPicker opens in multi-message mode
  // with these messages pre-loaded for the batch forward action.
  const [batchForward, setBatchForward] = useState<Message[] | null>(null)
  // Whether a file is currently being dragged over the thread area — drives
  // the "Drop to send" overlay. Drag enter/leave events fire on every child
  // so we count them to avoid flicker.
  const [dragging, setDragging] = useState(false)
  const dragDepth = useRef(0)
  // Callback ref the Composer hands us on mount so we can push a File into
  // its attachment slot when the user drops one on the thread.
  const composerSetAttachment = useRef<((f: File) => void) | null>(null)

  // Build the carousel from every downloaded image in the current message
  // window. Sender labels match the rest of the thread (per-sender color is
  // handled inside the lightbox via the sender string — color is bubble-only).
  const lightboxImages: LightboxImage[] = useMemo(() => {
    const out: LightboxImage[] = []
    for (const m of messages) {
      if (m.media_type !== 'image' || !m.media_path) continue
      const url = mediaURL(m.media_path, m.chat_jid)
      if (!url) continue
      out.push({
        id: m.id,
        url,
        caption: m.media_caption,
        sender: m.is_from_me
          ? 'You'
          : senderTitle(m.sender, m.sender_name, m.push_name, nameMap),
        timestamp: m.timestamp,
      })
    }
    return out
  }, [messages, nameMap])

  function openLightboxFor(msg: Message) {
    const i = lightboxImages.findIndex((img) => img.id === msg.id)
    if (i >= 0) setLightboxIdx(i)
  }
  const scrollRef = useRef<HTMLDivElement>(null)
  const stickToBottom = useRef(true)
  // Mirror of stickToBottom as React state, so the floating scroll-to-bottom
  // FAB can render conditionally. We keep the ref alongside because the
  // useLayoutEffect that pins the view runs synchronously and would race a
  // setState.
  const [atBottom, setAtBottom] = useState(true)
  // Number of incoming messages that arrived while the user was scrolled up
  // — drives the small badge on the FAB, exactly like WhatsApp's "↓ 3" pill.
  // Own messages don't count; sending one already snaps the view to bottom.
  const [unreadBelow, setUnreadBelow] = useState(0)
  // In-chat search state. The magnifying-glass in the header toggles the
  // search bar; query filters the currently-loaded message window;
  // matchIndex steps through hits via ↑/↓ / Enter. Mirrors WA's per-chat
  // search UX — closed by Esc or the ✕ button.
  const [searchOpen, setSearchOpen] = useState(false)
  // Pinned messages for this chat (WA "Pin message"), client-side.
  const { pins, pinnedIds, pin, unpin } = usePinnedMessages(jid)
  const togglePin = (m: Message) => {
    if (pinnedIds.has(m.id)) {
      unpin(m.id)
      return
    }
    const who = m.is_from_me ? 'You' : senderTitle(m.sender, m.sender_name, m.push_name, nameMap)
    let text = m.content || ''
    if (m.is_deleted) text = '<message deleted>'
    else if (!text && m.media_type) text = '<' + m.media_type + '>'
    pin({ id: m.id, who, text, timestamp: m.timestamp })
  }
  const [searchQuery, setSearchQuery] = useState('')
  const [searchIdx, setSearchIdx] = useState(0)
  // Transient "flash this message" state — set by jumpToMessage when the
  // user clicks a quoted-reply preview, auto-cleared after a brief moment.
  // Visualized the same way as the search highlight (amber ring on the
  // matching bubble) but lives in a separate state so a search-in-progress
  // doesn't get permanently overridden by a one-shot jump.
  const [flashId, setFlashId] = useState<string | null>(null)
  const flashTimer = useRef<number | null>(null)
  // Which pendingJumpId.id we've already tried an anchored (includeTs)
  // fetch for, so a target that genuinely doesn't exist (deleted, wrong
  // chat) fails once instead of refetching on every render.
  const triedAnchorRef = useRef<string | null>(null)
  // Which pendingJumpId.id we've already scheduled jumpToMessage for, so
  // the pendingJumpId effect re-running (e.g. right after its own anchored
  // fetch lands) doesn't schedule a second jump for the same target.
  const jumpedForRef = useRef<string | null>(null)
  // Snapshot of unread_count taken when we first open this chat — drives
  // the "X unread messages" divider that splits the timeline between read
  // and unread. We freeze it here so the divider stays put even as the
  // bridge re-fetches the chat list and unread_count starts climbing again
  // (or drops to 0 because we marked-read). Cleared on every chat switch.
  const initialUnreadRef = useRef<number>(0)
  // One-shot guard so the unread-divider auto-scroll only fires once per
  // chat open. Otherwise every subsequent live-message append would yank
  // the user back to the divider — they want to follow the conversation
  // forward, not relive the unread batch every tick.
  const scrolledToDividerRef = useRef<boolean>(false)

  const chat = chats.find((c) => c.jid === jid)
  const title = chat ? chatTitle(chat, nameMap) : '+' + jidUser(jid)
  const group = isGroup(jid)
  const isContact = !group && !isStatus(jid) && !isNewsletter(jid)
  // Subscribe + poll presence for DMs. presenceLine is '' when there's
  // nothing fresh to show (privacy-hidden, stale, or not yet learned).
  const presence = useDmPresence(isContact ? jid : null)
  const presenceLine = presence ? formatPresence(presence) : ''
  // Self-heal the contact's display name on chat open. The bridge does a
  // GetUserInfo + GetBusinessProfile lookup (with a per-JID hourly cooldown,
  // so this stays cheap to call every open) and upserts verified_name /
  // business_name / is_business, so DMs from unknown businesses surface
  // their actual name instead of a raw phone number. On success we kick the
  // shared 'wa.chats-changed' event so Explorer reloads contacts + chats.
  useEffect(() => {
    if (!isContact) return
    let cancelled = false
    api
      .refreshContactProfile(jid)
      .then((c) => {
        if (!cancelled && c) {
          window.dispatchEvent(new CustomEvent('wa.chats-changed'))
        }
      })
      .catch(() => {})
    return () => {
      cancelled = true
    }
  }, [jid, isContact])
  // For groups, poll the typing cache so we can render WA's
  // "X is typing…" / "X and Y are typing…" / "Several people are typing…"
  // header line. Resolved to display names via nameMap.
  const groupTyping = useGroupTyping(group ? jid : null)
  const groupTypingLine = group ? formatGroupTyping(groupTyping, nameMap) : ''
  // Per-chat wallpaper tint, picked from the chat-row context menu's
  // "Wallpaper…" item. Empty string = the default look (no tint).
  // Updates live across tabs via the storage / custom event the hook
  // subscribes to internally.
  const { color: wallpaper } = useChatWallpaper(jid)

  // For group headers, fall back to a "N members" subtitle when nobody is
  // typing — same shorthand WA uses, and a more useful default than the
  // literal "Group". We re-use the bridge's groupParticipants endpoint
  // (already cached server-side; the composer's @-picker hits it too for
  // groups, so a refresh costs ~one extra request).
  //
  // The same fetch also fills adminJids — the set of participant JIDs
  // that hold admin / owner privileges in this group. Pass down to
  // bubbles so each one can paint a small "admin" badge next to the
  // sender name, useful in busy groups for "did the founder say this?".
  const [memberCount, setMemberCount] = useState<number | null>(null)
  const [adminJids, setAdminJids] = useState<Set<string> | null>(null)
  useEffect(() => {
    if (!group) {
      setMemberCount(null)
      setAdminJids(null)
      return
    }
    let cancelled = false
    api.groupParticipants(jid).then((p) => {
      if (cancelled) return
      setMemberCount(p.length)
      const set = new Set<string>()
      for (const m of p) {
        if (!(m.is_admin || m.is_super_admin)) continue
        // Cover all the JID shapes a sender can arrive as on the wire.
        if (m.jid) set.add(m.jid)
        if (m.lid) set.add(m.lid + '@lid')
        if (m.phone) set.add(m.phone + '@s.whatsapp.net')
      }
      setAdminJids(set)
    }).catch(() => {})
    return () => { cancelled = true }
  }, [group, jid])

  // Load when the chat or page size changes.
  useEffect(() => {
    let cancelled = false
    setLoading(true)
    api
      .messages(jid, limit)
      .then((msgs) => {
        if (cancelled) return
        setMessages(msgs || [])
        setHasMore((msgs?.length || 0) >= limit)
        setLoading(false)
      })
      .catch(() => !cancelled && setLoading(false))
    // Protocol-level events (disappearing-timer changes etc) — fire in
    // parallel with messages; the Timeline merges by timestamp on render.
    // Failures are silent: missing system pills don't break the chat.
    api
      .chatEvents(jid, 200)
      .then((ev) => {
        if (!cancelled) setChatEvents(ev || [])
      })
      .catch(() => !cancelled && setChatEvents([]))
    // Call events — same parallel fetch + silent failure pattern.
    api
      .chatCalls(jid, 200)
      .then((cs) => {
        if (!cancelled) setChatCalls(cs || [])
      })
      .catch(() => !cancelled && setChatCalls([]))
    return () => {
      cancelled = true
    }
  }, [jid, limit])

  // Reset page size + clear any per-message UI when switching chats.
  useEffect(() => {
    setLimit(PAGE)
    stickToBottom.current = true
    setAtBottom(true)
    setUnreadBelow(0)
    setReplyTo(null)
    setEditingMsg(null)
    setLightboxIdx(null)
    setForwardMsg(null)
    setInfoMsg(null)
    setMediaGalleryOpen(false)
    setGroupInfoOpen(false)
    setContactInfoOpen(false)
    setDateJumpOpen(false)
    setSelectedIds(new Set())
    setBatchForward(null)
    setSearchOpen(false)
    setSearchQuery('')
    setSearchIdx(0)
    setFlashId(null)
    if (flashTimer.current) {
      window.clearTimeout(flashTimer.current)
      flashTimer.current = null
    }
    // A new chat deserves its own shot at an anchored (includeTs) fetch and
    // its own jump, even if the previous chat happened to land on (or was
    // asked to land on) the same message id.
    triedAnchorRef.current = null
    jumpedForRef.current = null
    // Snapshot the chat's unread count for the divider. `chats` may still
    // be loading (chat undefined → 0), in which case no divider — same as
    // WA when there's nothing unread.
    initialUnreadRef.current = chats.find((c) => c.jid === jid)?.unread_count ?? 0
    // Reset the once-per-chat unread-divider auto-scroll guard so the new
    // chat gets its own shot at landing on its divider.
    scrolledToDividerRef.current = false
  }, [jid])

  // Find the boundary where the "X unread messages" divider goes. We walk
  // messages newest → oldest, counting incoming (not is_from_me) messages
  // until we've reached the snapshotted unread_count; the divider lands
  // right before that message — i.e. between read history and the first
  // unread reply. Capped at 50 so a chat that's been ignored for weeks
  // doesn't render an absurd "327 unread messages" line.
  //
  // When the snapshot is 0 (chat was already caught up when opened, or
  // chats hadn't loaded yet) we render nothing — same as WA.
  const unreadDivider = useMemo<{ beforeId: string; count: number } | null>(() => {
    const target = Math.min(initialUnreadRef.current, 50)
    if (target <= 0 || messages.length === 0) return null
    let count = 0
    for (let i = messages.length - 1; i >= 0; i--) {
      const m = messages[i]
      if (m.is_from_me) continue
      count++
      if (count === target) return { beforeId: m.id, count: target }
    }
    return null
  }, [messages])

  // Global Cmd/Ctrl+F intercept — opens the in-chat search bar instead
  // of the browser's native find. WA Web does the same; the magnifying-
  // glass button in the chat header is still the discoverable path.
  // Shift+Cmd+F is left untouched so the user can still reach the
  // browser's find if they really want it.
  useEffect(() => {
    function onKey(e: KeyboardEvent) {
      if ((e.metaKey || e.ctrlKey) && !e.shiftKey && !e.altKey && e.key.toLowerCase() === 'f') {
        e.preventDefault()
        setSearchOpen(true)
      }
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [])

  // Build the ordered list of message IDs that match the search query.
  // Search runs only on the currently-loaded window (no backend round-trip
  // for this v1); use "Load earlier messages" to widen the haystack.
  const matchIds = useMemo<string[]>(() => {
    const q = searchQuery.trim().toLowerCase()
    if (!q) return []
    const out: string[] = []
    for (const m of messages) {
      if (m.is_deleted) continue
      const hay = ((m.content || '') + ' ' + (m.media_caption || '')).toLowerCase()
      if (hay.includes(q)) out.push(m.id)
    }
    return out
  }, [messages, searchQuery])

  // Clamp the active index whenever the match list shrinks.
  useEffect(() => {
    if (searchIdx >= matchIds.length) setSearchIdx(Math.max(0, matchIds.length - 1))
  }, [matchIds.length, searchIdx])

  // Scroll the active match into view as it changes. Uses data-msg-id on
  // the row wrappers Timeline emits — cheap querySelector, no prop drilling.
  const activeMatchId = matchIds[searchIdx]
  useEffect(() => {
    if (!activeMatchId) return
    const root = scrollRef.current
    if (!root) return
    const el = root.querySelector(`[data-msg-id="${CSS.escape(activeMatchId)}"]`) as HTMLElement | null
    if (el) {
      stickToBottom.current = false
      el.scrollIntoView({ block: 'center', behavior: 'smooth' })
    }
  }, [activeMatchId])

  // Append a live message that belongs to this chat. If the user is scrolled
  // up reading older history, bump the unread-below counter so the FAB's
  // badge climbs (WA's "↓ 3" pill). Own messages never count toward it —
  // sending one snaps the view to bottom in handleSent.
  useEffect(() => {
    if (!liveMsg || liveMsg.chat_jid !== jid) return
    setMessages((prev) => {
      if (prev.some((m) => m.id === liveMsg.id)) return prev
      return [...prev, liveMsg]
    })
    if (!stickToBottom.current && !liveMsg.is_from_me) {
      setUnreadBelow((n) => n + 1)
    }
  }, [liveMsg, jid])

  // Keep the view pinned to the newest message after loads/appends —
  // EXCEPT on the very first paint of a chat with unread messages, where
  // we'd rather land on the unread divider (so the user sees the first
  // unread reply at the top of the viewport, exactly like WA). The
  // scrolledToDividerRef guard makes it once-per-chat-open: every later
  // live append falls through to the normal pin-to-bottom path.
  useLayoutEffect(() => {
    const el = scrollRef.current
    if (!el) return
    if (
      !scrolledToDividerRef.current &&
      initialUnreadRef.current > 0 &&
      messages.length > 0
    ) {
      const divider = el.querySelector('[data-unread-divider]') as HTMLElement | null
      if (divider) {
        scrolledToDividerRef.current = true
        // Don't keep snapping back to the bottom on subsequent renders.
        stickToBottom.current = false
        setAtBottom(false)
        divider.scrollIntoView({ block: 'start', behavior: 'auto' })
        return
      }
    }
    if (stickToBottom.current) el.scrollTop = el.scrollHeight
  }, [messages, loading])

  function onScroll() {
    const el = scrollRef.current
    if (!el) return
    const nowAtBottom = el.scrollHeight - el.scrollTop - el.clientHeight < 80
    stickToBottom.current = nowAtBottom
    // Only re-render when the boundary flips, not on every scroll tick.
    setAtBottom((prev) => {
      if (prev === nowAtBottom) return prev
      // Bottom reached → clear the unread counter; the user has caught up.
      if (nowAtBottom) setUnreadBelow(0)
      return nowAtBottom
    })
  }

  // Smooth scroll to the newest message + reset the unread-below counter.
  // Called from the floating ↓ FAB.
  function scrollToBottom() {
    const el = scrollRef.current
    if (!el) return
    stickToBottom.current = true
    el.scrollTo({ top: el.scrollHeight, behavior: 'smooth' })
    setAtBottom(true)
    setUnreadBelow(0)
  }

  function loadEarlier() {
    stickToBottom.current = false
    setAtBottom(false)
    // Grow from whichever is bigger: `limit` (what we last asked the server
    // for) or `messages.length` (what's actually shown). An anchored jump
    // (see the pendingJumpId effect) can load more messages than `limit`
    // tracks without bumping it — basing this off `limit` alone would ask
    // for fewer messages than are already on screen and look like a shrink.
    setLimit((l) => Math.max(l, messages.length) + PAGE)
  }

  // Optimistic star/unstar: flip is_starred in the local message immediately
  // so the bubble's footer ⭐ + the hover button update before the bridge
  // round-trip. Roll back if /star or /unstar errors.
  async function handleStar(target: Message, next: boolean) {
    setMessages((prev) =>
      prev.map((m) => (m.id === target.id ? { ...m, is_starred: next } : m)),
    )
    try {
      if (next) await api.star(jid, target.id)
      else await api.unstar(jid, target.id)
    } catch (e) {
      setMessages((prev) =>
        prev.map((m) => (m.id === target.id ? { ...m, is_starred: !next } : m)),
      )
      console.warn('star toggle failed:', e)
    }
  }

  // Apply my own reaction optimistically: hit /api/v2/react and append a
  // chip below the bubble immediately, replacing any previous reaction I had
  // on that message. WhatsApp treats reactions as self-replacing per user.
  async function handleReact(target: Message, emoji: string) {
    setMessages((prev) =>
      prev.map((m) => {
        if (m.id !== target.id) return m
        const others = (m.reactions || []).filter((r) => r.sender !== '__me__')
        const next = emoji
          ? [
              ...others,
              {
                message_id: m.id,
                chat_jid: m.chat_jid,
                sender: '__me__',
                sender_name: 'You',
                emoji,
                timestamp: Math.floor(Date.now() / 1000),
              },
            ]
          : others
        return { ...m, reactions: next }
      }),
    )
    try {
      await api.react(jid, target.id, emoji)
    } catch (e) {
      // Roll the optimistic edit back if the bridge rejected it.
      setMessages((prev) =>
        prev.map((m) => (m.id === target.id ? { ...m, reactions: target.reactions } : m)),
      )
      console.warn('react failed:', e)
    }
  }

  // Switch the Composer into edit mode for one of your own bubbles. Reply
  // and edit are mutually exclusive (the chip slot is shared and WA does the
  // same), so picking edit clears any in-flight reply target.
  function startEdit(target: Message) {
    setReplyTo(null)
    setEditingMsg(target)
  }

  // Copy a single bubble's text to the clipboard. We prefer the message
  // body, then the media caption — the same shorthand the chat-list
  // preview uses. Fails silently if the browser's clipboard API isn't
  // available (older Safari without HTTPS, etc.); the button's transient
  // "Copied!" state is gated on click anyway, so a silent failure is no
  // worse than the user not seeing the affordance.
  function copyMessage(target: Message) {
    const text = target.content || target.media_caption || ''
    if (!text) return
    try {
      navigator.clipboard?.writeText(text)
    } catch {
      // Older browsers without the async clipboard API — fall back to
      // the legacy execCommand path via a hidden textarea.
      try {
        const ta = document.createElement('textarea')
        ta.value = text
        ta.style.position = 'fixed'
        ta.style.left = '-9999px'
        document.body.appendChild(ta)
        ta.select()
        document.execCommand('copy')
        document.body.removeChild(ta)
      } catch {}
    }
  }

  // Toggle a message's inclusion in the selection set. Adds when missing,
  // removes when present; an empty set exits select-mode automatically
  // (the SelectionBar render gates on size > 0).
  function toggleSelect(id: string) {
    setSelectedIds((prev) => {
      const next = new Set(prev)
      if (next.has(id)) next.delete(id)
      else next.add(id)
      return next
    })
  }

  const selectMode = selectedIds.size > 0

  // Derived state the SelectionBar uses to label its buttons. We compute
  // these once per render (cheap — selection is at most a few items) so the
  // bar can show "Unstar" instead of "Star" when every selected message is
  // already starred (toggle behaviour), and so it can disable the Delete
  // button when no own messages are selected (revoke only works on yours).
  const selectionPicked = selectMode ? messages.filter((m) => selectedIds.has(m.id)) : []
  const selectionAllStarred =
    selectionPicked.length > 0 && selectionPicked.every((m) => !!m.is_starred)
  const selectionHasOwn = selectionPicked.some((m) => m.is_from_me && !m.is_deleted)

  // Star or unstar every selected message in one pass. Toggles based on
  // current state: all-starred → unstar all; otherwise → star all. Same
  // semantics WA uses when you long-press multiple and tap the star.
  async function batchStar() {
    if (selectionPicked.length === 0) return
    const next = !selectionAllStarred
    // Optimistic local flip so the gutter ⭐ + footer ★ update before the
    // round-trip. The handleStar single-message path does the same.
    setMessages((prev) =>
      prev.map((m) => (selectedIds.has(m.id) ? { ...m, is_starred: next } : m)),
    )
    setSelectedIds(new Set())
    for (const m of selectionPicked) {
      try {
        if (next) await api.star(jid, m.id)
        else await api.unstar(jid, m.id)
      } catch (e) {
        console.warn('batch star failed:', e)
      }
    }
  }

  // Revoke every selected own-message (delete-for-everyone). Confirms
  // first — WA does the same; mass-deletes are not undoable. Only
  // is_from_me messages are eligible; others silently skip. Local
  // is_deleted flip is optimistic per row.
  async function batchDelete() {
    const own = selectionPicked.filter((m) => m.is_from_me && !m.is_deleted)
    if (own.length === 0) return
    const word = own.length === 1 ? 'message' : 'messages'
    if (!window.confirm(`Delete ${own.length} ${word} for everyone? This can't be undone.`)) {
      return
    }
    setMessages((prev) =>
      prev.map((m) => (own.some((o) => o.id === m.id) ? { ...m, is_deleted: true } : m)),
    )
    setSelectedIds(new Set())
    for (const m of own) {
      try {
        await api.revoke(jid, m.id)
      } catch (e) {
        console.warn('batch delete failed:', e)
      }
    }
  }

  // jumpToDate scrolls to the first message on (or after) the picked
  // calendar day. We can't auto-load earlier pages — if the chosen day
  // is before the loaded window, surface a tiny alert telling the user
  // to widen with "Load earlier". Returns true on success.
  function jumpToDate(yyyymmdd: string): boolean {
    if (!yyyymmdd || messages.length === 0) return false
    // yyyymmdd is local time "YYYY-MM-DD" from <input type=date>.
    const [y, m, d] = yyyymmdd.split('-').map((n) => parseInt(n, 10))
    if (!y || !m || !d) return false
    const startMs = new Date(y, m - 1, d, 0, 0, 0, 0).getTime()
    const target = messages.find((msg) => msg.timestamp * 1000 >= startMs)
    if (!target) return false
    jumpToMessage(target.id)
    return true
  }

  // Honor a parent-driven jump request (universal search / Mentions page →
  // message hit). If the target is already in the loaded window, just jump
  // + notify the parent so the same id doesn't keep firing on every
  // re-render. Otherwise, when the caller supplied the message's timestamp
  // (Mentions does; search hits don't), fetch a bigger window anchored on
  // it — see api.messages' includeTs — instead of giving up. Without a
  // timestamp we keep the old behaviour: a search hit outside the loaded
  // window is the user's cue to click "Load earlier" themselves.
  //
  // The "already loaded" branch below is deliberately the ONLY place that
  // schedules jumpToMessage, reached either directly (target was already in
  // view) or via this same effect re-running once the anchored fetch's
  // setMessages lands (messages.length is a dependency). `jumpedForRef`
  // stops that re-run from scheduling a second, redundant jump for the same
  // target. `triedAnchorRef` and `setLimit` are deliberately NOT set again
  // once the fetch resolves — bumping `limit` here used to trigger the
  // ordinary [jid, limit] load effect to refetch a moment later, which
  // raced this effect's own scroll (see loadEarlier for how "Load earlier"
  // still grows correctly from an anchored fetch that didn't touch `limit`).
  useEffect(() => {
    if (!pendingJumpId || loading) return
    const { id, ts } = pendingJumpId
    if (jumpedForRef.current === id) return
    if (messages.some((m) => m.id === id)) {
      jumpedForRef.current = id
      // Defer to next frame so layout-effect's pin-to-bottom doesn't fight
      // us on the same render.
      requestAnimationFrame(() => {
        jumpToMessage(id)
        onJumpHandled?.()
      })
      return
    }
    if (!ts || triedAnchorRef.current === id) return
    triedAnchorRef.current = id
    setLoading(true)
    api
      .messages(jid, limit, ts)
      .then((msgs) => {
        // Apply only if we're still after this same target — stale if the
        // user jumped elsewhere (a new id) or switched chats (which resets
        // the ref) while this was in flight. Deliberately NOT a per-effect
        // `cancelled` closure: React 18 StrictMode's dev-only double-invoke
        // runs this effect's cleanup immediately after the first mount,
        // which would cancel the one fetch we just started before it had a
        // chance to resolve, while the second invocation skips starting a
        // new one because the ref is already set. The ref survives that
        // dance; a closure flag doesn't.
        if (triedAnchorRef.current !== id) return
        setMessages(msgs || [])
        setHasMore((msgs?.length || 0) >= limit)
        setLoading(false)
        // No jumpToMessage call here — messages.length just changed, so
        // this effect re-runs and the "already loaded" branch above takes
        // it from here, exactly once (guarded by jumpedForRef).
      })
      .catch(() => setLoading(false))
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [pendingJumpId, messages.length, loading])

  // Jump to a specific message in the thread (used when the user clicks a
  // quoted-reply preview to find the original). Reuses the same data-msg-id
  // anchor + amber ring the search uses, but auto-clears after 1.6s so the
  // jump feels like a quick flash rather than a sticky highlight. Silently
  // no-ops if the message isn't in the loaded window — WA's "Load earlier"
  // is the escape hatch.
  function jumpToMessage(id: string) {
    const root = scrollRef.current
    if (!root) return
    const el = root.querySelector(`[data-msg-id="${CSS.escape(id)}"]`) as HTMLElement | null
    if (!el) return
    stickToBottom.current = false
    el.scrollIntoView({ block: 'center', behavior: 'smooth' })
    setFlashId(id)
    if (flashTimer.current) window.clearTimeout(flashTimer.current)
    flashTimer.current = window.setTimeout(() => {
      setFlashId(null)
      flashTimer.current = null
    }, 1600)
  }

  // Called by the Composer after api.edit succeeds. Mutates the local bubble
  // so the new text + the small italic "edited" marker appear right away,
  // without waiting for a refetch.
  function applyLocalEdit(messageID: string, newText: string) {
    setMessages((prev) =>
      prev.map((m) =>
        m.id === messageID
          ? { ...m, content: newText, is_edit: true }
          : m,
      ),
    )
  }

  // Append a just-sent message locally. Sent messages go straight through the
  // send API and are not echoed over the SSE stream, so we add them here.
  // Sending always snaps to bottom — matches WA: hitting Enter scrolls you
  // back to the newest message even if you were reading history.
  function handleSent(m: Message) {
    stickToBottom.current = true
    setAtBottom(true)
    setUnreadBelow(0)
    setMessages((prev) => (prev.some((p) => p.id === m.id) ? prev : [...prev, m]))
    onSent?.(m)
  }

  const canSend = !isStatus(jid) && !isNewsletter(jid)
  // Block-state: hide the composer for blocked DMs and show the WA-style
  // "you can't message this contact" banner with a one-click Unblock.
  // Groups are never "blocked" individually (you block participants, not
  // the room) so the check is DM-only.
  const { blocked: blockedSet } = useBlocklist()
  const isBlocked = isContact && blockedSet.has(jid)
  // Scheduled-messages chip: count of pending scheduled messages for this
  // chat (read live from the same localStorage queue Composer writes to).
  // Click opens the management popover with Cancel / Send-now per row.
  const scheduledForChat = useScheduledMessages().forJID(jid)
  // The chat's circles for the chip under the name. Bumped after an edit.
  // Both also reload when `circles` changes (an edit somewhere else).
  const [circleInfoVersion, setCircleInfoVersion] = useState(0)
  const circleInfo = useChatCirclesInfo(jid, circleInfoVersion, circles)
  // One picker state for both "Edit circles" triggers (under the name and in
  // the ⋮ menu), so they always show the same ticks.
  const circleState = useChatCircles(
    jid,
    () => {
      setCircleInfoVersion((v) => v + 1)
      onCirclesChanged()
    },
    circles,
  )
  // A DM can be in circles through groups, with no stored link. The picker
  // shows those ticked and greyed, so it matches the chip.
  const computedCircles = useMemo(() => {
    const m = new Map<number, string>()
    if (!circleInfo || circleInfo.kind !== 'dm') return m
    for (const id of circleInfo.circle_ids) {
      m.set(id, 'In this circle through its groups. Not added by you.')
    }
    return m
  }, [circleInfo])
  const circleNote =
    circleInfo?.shared && circleInfo.circle_ids.length > 0
      ? `This person is in ${circleInfo.circle_ids.length} circles through groups, so the chat is shared.`
      : undefined
  const [showScheduledPopover, setShowScheduledPopover] = useState(false)

  return (
    <div className="flex h-full flex-col">
      <header className={'flex items-center border-b border-neutral-800 ' + (onClosePanel ? 'gap-2.5 px-3 py-2' : 'gap-3 px-4 py-3')}>
        {onClosePanel && (
          <button
            onClick={onClosePanel}
            aria-label="Back"
            title="Back"
            className="-ms-1 shrink-0 rounded-md px-1.5 py-1 text-sm text-neutral-300 hover:bg-neutral-900 lg:hidden"
          >
            ‹ Back
          </button>
        )}
        <button
          onClick={() => setShowDashboard(true)}
          title="See everything about this chat"
          className="relative transition hover:opacity-80"
        >
          <ChatAvatar jid={jid} title={title} group={group} size={36} />
          {/* Small emerald dot in the avatar's bottom-right when the peer
              is currently online (DMs only — groups have no single
              presence). The subtitle still reads "online" / "typing…" /
              "last seen X"; this is just the at-a-glance avatar cue WA
              shows on its chat header. Ringed in the header background
              colour so it pops against any photo. */}
          {presence?.status === 'available' &&
            presence.updated_at &&
            Math.floor(Date.now() / 1000) - presence.updated_at < 90 && (
              <span
                aria-hidden="true"
                title="Online"
                className="pointer-events-none absolute bottom-0 right-0 h-2.5 w-2.5 rounded-full bg-emerald-400 ring-2 ring-neutral-950"
              />
            )}
        </button>
        <div className="min-w-0 flex-1">
          {/* The chat title is now clickable — mirrors WA's "tap the name
              to see who" gesture. For groups it opens the focused Group
              info modal (cycle 38); for DMs it opens the existing
              Dashboard (which also opens from the avatar — a wider tap
              target for the same destination). */}
          <button
            onClick={() => (group ? setGroupInfoOpen(true) : setContactInfoOpen(true))}
            dir="auto"
            title={group ? 'Group members + admins' : 'Contact info'}
            className="block w-full truncate text-start text-sm font-semibold transition hover:opacity-80"
          >
            {title}
          </button>
          {/* Its own line under the name (like the mockup), so a long name
              and the chip never push each other out: the circle chip (a link
              to the circle home) and a separate small "Edit circles". */}
          <div className="relative flex min-w-0 items-center gap-1.5 py-0.5">
            <ChatCircleChip info={circleInfo} circles={circles} />
            <ChatCircles
              jid={jid}
              circles={circles}
              state={circleState}
              computed={computedCircles}
              note={circleNote}
              variant="link"
            />
          </div>
          <div className="flex items-center gap-1.5 truncate text-xs">
            <span
              className={
                'truncate ' +
                // Highlight typing in emerald (same accent as own bubbles) so
                // 'typing…' actually pops the way it does in official WA.
                ((group ? groupTypingLine : presenceLine === 'typing…')
                  ? 'text-emerald-400'
                  : 'text-neutral-500')
              }
            >
              {group
                ? groupTypingLine ||
                  (memberCount !== null
                    ? `${memberCount} ${memberCount === 1 ? 'member' : 'members'}`
                    : 'Group')
                : presenceLine || jid.replace('@s.whatsapp.net', '')}
            </span>
            {/* Mute chip — bell-slash + (when there's an expiry) the
                relative "left" until the mute lifts. WA mobile shows this
                right next to the contact name. Click toggles unmute via
                the same context-menu action the chat-list row uses (handled
                upstream by the menu API, not wired here directly — for now
                clicking just routes to the info modal). */}
            {chat?.is_muted && (
              <button
                onClick={() => (group ? setGroupInfoOpen(true) : setContactInfoOpen(true))}
                title={formatMuteTooltip(chat.muted_until)}
                className="flex shrink-0 items-center gap-0.5 rounded-full bg-neutral-800 px-1.5 py-0.5 text-[10px] font-medium text-neutral-400 transition hover:bg-neutral-700 hover:text-neutral-200"
              >
                <svg viewBox="0 0 24 24" width="10" height="10" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
                  <path d="M13.73 21a2 2 0 0 1-3.46 0" />
                  <path d="M18.63 13A17.89 17.89 0 0 1 18 8" />
                  <path d="M6.26 6.26A5.86 5.86 0 0 0 6 8c0 7-3 9-3 9h14" />
                  <path d="M18 8a6 6 0 0 0-9.33-5" />
                  <line x1="1" y1="1" x2="23" y2="23" />
                </svg>
                {formatMuteRemaining(chat.muted_until)}
              </button>
            )}
            {/* Disappearing-messages chip: small clock + the active timer
                ("24h" / "7d" / "90d"). Mirrors WA mobile's header indicator
                — there's no other passive surface telling you the chat is
                on a self-destruct timer, and that absence has bitten people
                forever. Hidden when the timer is off. Click jumps into the
                info modal where the picker lives. */}
            {chat && (chat.disappearing_timer ?? 0) > 0 && (
              <button
                onClick={() => (group ? setGroupInfoOpen(true) : setContactInfoOpen(true))}
                title={`Messages disappear after ${formatDisappearing(chat.disappearing_timer || 0)} — tap to change`}
                className="flex shrink-0 items-center gap-0.5 rounded-full bg-amber-500/15 px-1.5 py-0.5 text-[10px] font-medium text-amber-300 transition hover:bg-amber-500/25"
              >
                <svg viewBox="0 0 24 24" width="10" height="10" fill="none" stroke="currentColor" strokeWidth="2.5" strokeLinecap="round" strokeLinejoin="round">
                  <circle cx="12" cy="12" r="9" />
                  <path d="M12 7v5l3 2" />
                </svg>
                {formatDisappearing(chat.disappearing_timer || 0)}
              </button>
            )}
            {/* Scheduled-messages chip — same row as the disappearing chip.
                Shows when this chat has at least one pending scheduled
                message; click toggles the management popover below the
                header. Indigo so it doesn't collide with the amber clock
                that means "self-destruct timer" and the emerald that means
                "typing". */}
            {/* Tasks pill: open tasks made in this chat or linked here.
                Opens the chat tasks panel beside the thread. Hidden at 0. */}
            {onToggleTasksPanel && openTaskCount > 0 && (
              <button
                onClick={onToggleTasksPanel}
                aria-pressed={tasksPanelOpen}
                title="Open tasks of this chat"
                className={
                  'flex shrink-0 items-center gap-1 rounded-full bg-[rgba(0,168,132,.14)] px-1.5 py-0.5 text-[10px] font-semibold text-[#00715a] transition hover:bg-[rgba(0,168,132,.24)] [[data-theme=dark]_&]:text-[#5eead4] ' +
                  (tasksPanelOpen ? 'outline outline-[1.5px] outline-emerald-600' : '')
                }
              >
                <svg viewBox="0 0 16 16" width="10" height="10" fill="none" stroke="currentColor" strokeWidth="1.8" strokeLinecap="round" aria-hidden="true">
                  <path d="M5.5 4.5h8M5.5 8h8M5.5 11.5h8" />
                  <circle cx="2.8" cy="4.5" r=".7" fill="currentColor" />
                  <circle cx="2.8" cy="8" r=".7" fill="currentColor" />
                  <circle cx="2.8" cy="11.5" r=".7" fill="currentColor" />
                </svg>
                Tasks {openTaskCount}
              </button>
            )}
            {scheduledForChat.length > 0 && (
              <div className="relative">
                <button
                  onClick={() => setShowScheduledPopover((v) => !v)}
                  title={`${scheduledForChat.length} scheduled message${scheduledForChat.length === 1 ? '' : 's'} — tap to manage`}
                  className="flex shrink-0 items-center gap-0.5 rounded-full bg-indigo-500/15 px-1.5 py-0.5 text-[10px] font-medium text-indigo-300 transition hover:bg-indigo-500/25"
                >
                  <svg viewBox="0 0 24 24" width="10" height="10" fill="none" stroke="currentColor" strokeWidth="2.5" strokeLinecap="round" strokeLinejoin="round">
                    <circle cx="12" cy="12" r="9" />
                    <path d="M12 7v5l3 2" />
                  </svg>
                  {scheduledForChat.length} scheduled
                </button>
                {showScheduledPopover && (
                  <ScheduledPopover
                    jid={jid}
                    items={scheduledForChat}
                    onClose={() => setShowScheduledPopover(false)}
                  />
                )}
              </div>
            )}
          </div>
          {isContact && (contactTags[jid]?.length ?? 0) > 0 && (
            <div className="mt-1">
              <TagChips tags={contactTags[jid] || []} />
            </div>
          )}
        </div>
        {isContact && !onClosePanel && (
          <TagEditor
            jid={jid}
            tags={contactTags[jid] || []}
            allTags={allTags}
            onChanged={onTagsChanged}
          />
        )}
        {/* WhatsApp keeps this header to a couple of icons plus an overflow.
            Ours holds more actions, so it is a labelled menu rather than a row
            of icons nobody can read. */}
        <HeaderOverflow
          items={[
            ...(group
              ? [
                  {
                    id: 'extract',
                    label: extracting ? 'Extracting…' : 'Extract tasks',
                    hint: 'Find work items in this group with AI',
                    icon: <span aria-hidden="true">✨</span>,
                    disabled: extracting,
                    onClick: async () => {
                      if (extracting) return
                      setExtracting(true)
                      try {
                        const r = await api.extractTasks(jid, title)
                        setLiveRunId(r.run_id)
                        setShowHistory(true)
                      } catch (e) {
                        alert('Extraction failed to start: ' + (e as Error).message)
                      } finally {
                        setExtracting(false)
                      }
                    },
                  },
                  {
                    id: 'history',
                    label: 'Extraction history',
                    hint: 'Past runs and what the agent did',
                    icon: <span aria-hidden="true">🕘</span>,
                    onClick: () => setShowHistory(true),
                  },
                ]
              : []),
            {
              id: 'drafts',
              label: 'Reply in my style',
              hint: 'Drafts that sound like you (AI)',
              icon: <span aria-hidden="true">✨</span>,
              onClick: () => setShowDrafts(true),
            },
            {
              id: 'tasks',
              label: 'Tasks in this chat',
              icon: <span aria-hidden="true">✓</span>,
              onClick: () => (onToggleTasksPanel ? onToggleTasksPanel() : onOpenChatTasks(jid)),
            },
            {
              id: 'search',
              label: 'Search in this chat',
              hint: 'Cmd-F',
              icon: (
                <svg viewBox="0 0 24 24" width="15" height="15" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
                  <circle cx="11" cy="11" r="7" />
                  <line x1="21" y1="21" x2="16.65" y2="16.65" />
                </svg>
              ),
              active: searchOpen,
              onClick: () => setSearchOpen((v) => !v),
            },
            {
              id: 'media',
              label: 'Media, links and docs',
              icon: (
                <svg viewBox="0 0 24 24" width="15" height="15" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
                  <rect x="3" y="3" width="18" height="18" rx="2" />
                  <circle cx="8.5" cy="8.5" r="1.5" />
                  <polyline points="21 15 16 10 5 21" />
                </svg>
              ),
              onClick: () => setMediaGalleryOpen(true),
            },
            ...(group
              ? [
                  {
                    id: 'members',
                    label: 'Group members',
                    hint: 'Participants and admins',
                    icon: (
                      <svg viewBox="0 0 24 24" width="15" height="15" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
                        <path d="M17 21v-2a4 4 0 0 0-4-4H5a4 4 0 0 0-4 4v2" />
                        <circle cx="9" cy="7" r="4" />
                      </svg>
                    ),
                    onClick: () => setGroupInfoOpen(true),
                  },
                ]
              : []),
            ...(isContact
              ? [
                  {
                    id: 'click-to-chat',
                    label: 'Click-to-chat link & QR',
                    icon: (
                      <svg viewBox="0 0 24 24" width="15" height="15" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
                        <rect x="3" y="3" width="7" height="7" rx="1" />
                        <rect x="14" y="3" width="7" height="7" rx="1" />
                        <rect x="3" y="14" width="7" height="7" rx="1" />
                        <path d="M14 14h3v3h-3zM19 19h2v2h-2z" />
                      </svg>
                    ),
                    onClick: () => setClickToChatOpen(true),
                  },
                ]
              : []),
            {
              id: 'jump-to-date',
              label: 'Jump to a date',
              icon: (
                <svg viewBox="0 0 24 24" width="15" height="15" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
                  <rect x="3" y="4.5" width="18" height="16" rx="2" />
                  <path d="M3 9.5h18M8 3v3M16 3v3" />
                </svg>
              ),
              active: dateJumpOpen,
              keepOpen: true,
              onClick: () => setDateJumpOpen((v) => !v),
            },
            {
              id: 'labels',
              label: 'Labels',
              icon: (
                <svg viewBox="0 0 24 24" width="15" height="15" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
                  <path d="M20.59 13.41 13.42 20.58a2 2 0 0 1-2.83 0L2 12V2h10l8.59 8.59a2 2 0 0 1 0 2.82z" />
                  <line x1="7" y1="7" x2="7.01" y2="7" />
                </svg>
              ),
              active: labelPickerOpen,
              keepOpen: true,
              onClick: () => setLabelPickerOpen((v) => !v),
            },
            {
              id: 'export',
              label: 'Export chat',
              hint: 'Save the conversation as a text file',
              icon: (
                <svg viewBox="0 0 24 24" width="15" height="15" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
                  <path d="M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4" />
                  <polyline points="7 10 12 15 17 10" />
                  <line x1="12" y1="15" x2="12" y2="3" />
                </svg>
              ),
              disabled: messages.length === 0,
              onClick: () => exportChat(title, jid, group, messages, nameMap),
            },
            chat?.is_hidden
              ? {
                  id: 'unhide',
                  label: 'Unhide this chat',
                  hint: 'It returns to your main list',
                  icon: <span aria-hidden="true">🔓</span>,
                  onClick: async () => {
                    await api.unhideChat(jid)
                    // Tell the rest of the UI the locked set changed; the chat
                    // list refetches and the chat moves out of private mode.
                    window.dispatchEvent(new CustomEvent('wa.unlock-changed'))
                  },
                }
              : {
                  id: 'hide',
                  label: 'Hide this chat',
                  hint: 'Also deletes its AI-derived data',
                  icon: <span aria-hidden="true">🔒</span>,
                  danger: true,
                  onClick: () => setShowHideDialog(true),
                },
          ]}
          footer={
            <div className="space-y-2">
              {/* These manage popovers of their own, so they live below the
                  divider where a click never closes the menu. */}
              {dateJumpOpen && <DateJumpInline onJump={jumpToDate} />}
              {labelPickerOpen && (
                <ChatLabelPicker jid={jid} onClose={() => setLabelPickerOpen(false)} />
              )}
              <ChatCircles
                jid={jid}
                circles={circles}
                state={circleState}
                computed={computedCircles}
                note={circleNote}
              />
            </div>
          }
        />
        {onClosePanel && (
          <button
            onClick={onClosePanel}
            aria-label="Close"
            title="Close (Esc)"
            className="hidden shrink-0 rounded-md p-1 text-neutral-400 hover:bg-neutral-900 hover:text-neutral-100 lg:block"
          >
            ✕
          </button>
        )}
      </header>

      {(group || isContact) && !onClosePanel && <ProfileCard type={group ? 'group' : 'contact'} ref_={jid} />}

      {searchOpen && (
        <SearchBar
          query={searchQuery}
          onQueryChange={(q) => { setSearchQuery(q); setSearchIdx(0) }}
          matchCount={matchIds.length}
          activeIdx={searchIdx}
          onPrev={() => setSearchIdx((i) => (matchIds.length ? (i - 1 + matchIds.length) % matchIds.length : 0))}
          onNext={() => setSearchIdx((i) => (matchIds.length ? (i + 1) % matchIds.length : 0))}
          onClose={() => { setSearchOpen(false); setSearchQuery(''); setSearchIdx(0) }}
        />
      )}

      {selectMode && (
        <SelectionBar
          count={selectedIds.size}
          selectionAllStarred={selectionAllStarred}
          selectionHasOwn={selectionHasOwn}
          onCancel={() => setSelectedIds(new Set())}
          onForward={() => {
            // Preserve thread order — selectedIds is a Set with no ordering.
            // Map back to messages in the same order they appear in the
            // thread so the forwarded sequence reads correctly on the
            // receiving end.
            const picked = messages.filter((m) => selectedIds.has(m.id))
            if (picked.length === 0) return
            setBatchForward(picked)
          }}
          onStar={() => batchStar()}
          onDelete={() => batchDelete()}
        />
      )}

      {/* Pinned-message banner — WA's strip above the thread. Shows the most
          recently pinned message; tap to jump to it, ✕ to unpin. */}
      {pins.length > 0 && (
        <div className="flex shrink-0 items-center gap-2 border-b border-neutral-800 bg-neutral-900/80 px-4 py-2">
          <svg viewBox="0 0 24 24" width="15" height="15" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" className="shrink-0 text-sky-300" aria-hidden="true">
            <path d="M12 17v5" />
            <path d="M9 10.76a2 2 0 0 1-1.11 1.79l-1.78.9A2 2 0 0 0 5 15.24V16a1 1 0 0 0 1 1h12a1 1 0 0 0 1-1v-.76a2 2 0 0 0-1.11-1.79l-1.78-.9A2 2 0 0 1 15 10.76V7a1 1 0 0 1 1-1 2 2 0 0 0 0-4H8a2 2 0 0 0 0 4 1 1 0 0 1 1 1z" />
          </svg>
          <button
            onClick={() => jumpToMessage(pins[pins.length - 1].id)}
            className="min-w-0 flex-1 text-left"
            title="Jump to pinned message"
          >
            <div className="text-[11px] font-medium text-sky-300">
              Pinned{pins.length > 1 ? ` · ${pins.length} messages` : ''}
            </div>
            <div className="truncate text-xs text-neutral-300">
              <span className="text-neutral-500">{pins[pins.length - 1].who}: </span>
              {pins[pins.length - 1].text}
            </div>
          </button>
          <button
            onClick={() => unpin(pins[pins.length - 1].id)}
            title="Unpin"
            aria-label="Unpin message"
            className="flex h-7 w-7 shrink-0 items-center justify-center rounded text-neutral-500 transition hover:bg-neutral-800 hover:text-neutral-200"
          >
            <svg viewBox="0 0 24 24" width="14" height="14" fill="none" stroke="currentColor" strokeWidth="2.5" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
              <path d="M18 6 6 18M6 6l12 12" />
            </svg>
          </button>
        </div>
      )}

      {/* Scroll wrapper: stays `relative` so the floating ↓ FAB + the drop
          overlay anchor to it (and don't scroll out of view) while the inner
          div handles all the actual scrolling. Inline background carries the
          per-chat wallpaper tint (cycle 37); empty when no wallpaper picked. */}
      <div
        // .wa-wallpaper paints WhatsApp's warm off-white plus the tiled doodle
        // pattern. A per-chat tint still wins when the user picked one, in
        // which case the doodle rides on top of their colour.
        className={'relative min-h-0 flex-1' + (wallpaper ? '' : ' wa-wallpaper')}
        style={wallpaper ? { backgroundColor: wallpaper } : undefined}
        // Drag-and-drop: any file dropped onto the thread becomes the
        // composer's next attachment (same staging path as paperclip /
        // paste from loop #7). We count enter/leave depth so dragging
        // over child elements doesn't flicker the overlay.
        onDragEnter={(e) => {
          if (!canSend) return
          if (!Array.from(e.dataTransfer.types).includes('Files')) return
          dragDepth.current += 1
          setDragging(true)
        }}
        onDragOver={(e) => {
          if (canSend && Array.from(e.dataTransfer.types).includes('Files')) {
            e.preventDefault()
            e.dataTransfer.dropEffect = 'copy'
          }
        }}
        onDragLeave={() => {
          if (!canSend) return
          dragDepth.current = Math.max(0, dragDepth.current - 1)
          if (dragDepth.current === 0) setDragging(false)
        }}
        onDrop={(e) => {
          if (!canSend) return
          dragDepth.current = 0
          setDragging(false)
          const file = e.dataTransfer.files?.[0]
          if (!file) return
          e.preventDefault()
          composerSetAttachment.current?.(file)
        }}
      >
        <div
          ref={scrollRef}
          onScroll={onScroll}
          className="h-full overflow-y-auto px-4 py-4"
        >
          {loading && messages.length === 0 ? (
            <SkeletonThread />
          ) : messages.length === 0 ? (
            <div className="py-10 text-center text-sm text-neutral-600">No messages</div>
          ) : (
            <>
              {hasMore && (
                <div className="mb-4 text-center">
                  <button
                    onClick={loadEarlier}
                    className="rounded-full border border-neutral-700 px-4 py-1 text-xs text-neutral-400 transition hover:bg-neutral-800"
                  >
                    Load earlier messages
                  </button>
                </div>
              )}
              <Timeline
                messages={messages}
                events={chatEvents}
                calls={chatCalls}
                group={group}
                nameMap={nameMap}
                mentionIndex={mentionIndex}
                onOpenTask={onOpenTask}
                onTasksChanged={onTasksChanged}
                onOpenChat={onOpenChat}
                onReply={canSend ? (m) => { setEditingMsg(null); setReplyTo(m) } : undefined}
                onReact={canSend ? handleReact : undefined}
                onForward={setForwardMsg}
                onStar={handleStar}
                onEdit={canSend ? startEdit : undefined}
                onInfo={setInfoMsg}
                onCopy={copyMessage}
                onOpenImage={openLightboxFor}
                onJumpToMessage={jumpToMessage}
                selfDigits={selfDigits}
                highlightId={flashId || activeMatchId}
                unreadDivider={unreadDivider}
                highlightQuery={searchOpen ? searchQuery : ''}
                selectMode={selectMode}
                selectedIds={selectedIds}
                onToggleSelect={toggleSelect}
                adminJids={adminJids}
                onPin={togglePin}
                pinnedIds={pinnedIds}
              />
            </>
          )}
        </div>
        {!atBottom && (
          <ScrollToBottomFab unread={unreadBelow} onClick={scrollToBottom} />
        )}
        {dragging && (
          <div className="pointer-events-none absolute inset-0 flex items-center justify-center bg-emerald-500/10 backdrop-blur-sm">
            <div className="rounded-2xl border-2 border-dashed border-emerald-400/70 bg-neutral-900/80 px-8 py-6 text-center text-sm text-emerald-100 shadow-lg">
              <div className="mb-2 text-3xl">📎</div>
              Drop to attach
            </div>
          </div>
        )}
      </div>

      {/* The meeting this chat is about, right above where you type — the one
          coming up, or the one just held. */}
      {onOpenMeeting && <MeetingBar chatJID={jid} onOpen={onOpenMeeting} />}

      {canSend && !isBlocked && (
        <Composer
          jid={jid}
          group={group}
          initialText={composerDraft || initialDraft}
          replyTo={replyTo}
          editingMsg={editingMsg}
          nameMap={nameMap}
          onClearReply={() => setReplyTo(null)}
          onClearEdit={() => setEditingMsg(null)}
          onEdited={applyLocalEdit}
          onDraftConsumed={() => {
            if (composerDraft) setComposerDraft('')
            else onDraftConsumed?.()
          }}
          onSent={handleSent}
          setAttachmentRef={(setter) => {
            composerSetAttachment.current = setter
          }}
        />
      )}

      {canSend && isBlocked && <BlockedComposerBanner jid={jid} title={title} />}

      {showDrafts && (
        <DraftRepliesPopover
          jid={jid}
          newestTs={messages.reduce(
            (max, m) => (m.is_from_me ? max : Math.max(max, m.timestamp || 0)),
            0,
          )}
          onPick={(text, quoteMsgId) => {
            setComposerDraft(text)
            // Quote the message the draft answers, when it is loaded.
            const target = quoteMsgId ? messages.find((m) => m.id === quoteMsgId) : undefined
            if (target) {
              setEditingMsg(null)
              setReplyTo(target)
            }
            setShowDrafts(false)
          }}
          onClose={() => setShowDrafts(false)}
        />
      )}

      {showDashboard && (
        <DashboardModal
          kind={group ? 'group' : 'contact'}
          jid={jid}
          onOpenChat={(j) => {
            setShowDashboard(false)
            // Same chat: noop. Different chat would require an explorer-level open.
            if (j !== jid) onOpenChatTasks(j) // best-effort fallback
          }}
          onOpenTask={(id) => {
            setShowDashboard(false)
            onOpenTask(id)
          }}
          onOpenCircle={(id) => {
            setShowDashboard(false)
            onOpenCircle?.(id)
          }}
          onClose={() => setShowDashboard(false)}
        />
      )}

      {showHideDialog && (
        <HideChatDialog
          jid={jid}
          title={title}
          onDone={() => {
            setShowHideDialog(false)
            // Stay in the normal view after hiding — drop any unlock token so
            // the chat list refreshes locked (the hidden chat just disappears
            // from sight; the user is not flipped into "private mode").
            setUnlockToken(null)
            onTasksChanged()
            onCirclesChanged()
            window.dispatchEvent(new CustomEvent('wa.unlock-changed'))
          }}
          onClose={() => setShowHideDialog(false)}
        />
      )}

      {showHistory && (
        <ExtractionsModal
          title={title}
          fetchRuns={() => api.listExtractions(jid)}
          liveRunId={liveRunId}
          onClose={() => {
            setShowHistory(false)
            // After a fresh run, refresh tasks counter / show the chat tasks list.
            if (liveRunId) {
              onTasksChanged()
              if (onToggleTasksPanel) {
                if (!tasksPanelOpen) onToggleTasksPanel()
              } else onOpenChatTasks(jid)
            }
            setLiveRunId(null)
          }}
        />
      )}

      {lightboxIdx !== null && (
        <ImageLightbox
          images={lightboxImages}
          index={lightboxIdx}
          onIndex={setLightboxIdx}
          onClose={() => setLightboxIdx(null)}
        />
      )}

      {mediaGalleryOpen && (
        <SharedMediaModal
          title={title}
          messages={messages}
          images={lightboxImages}
          nameMap={nameMap}
          onClose={() => setMediaGalleryOpen(false)}
          onOpenIndex={(i) => {
            setMediaGalleryOpen(false)
            setLightboxIdx(i)
          }}
        />
      )}

      {groupInfoOpen && group && (
        <GroupInfoModal
          jid={jid}
          title={title}
          memberCount={memberCount}
          nameMap={nameMap}
          onClose={() => setGroupInfoOpen(false)}
          onOpenChat={(j) => onOpenChat?.(j) ?? onOpenChatTasks(j)}
        />
      )}

      {contactInfoOpen && !group && (
        <ContactInfoModal
          jid={jid}
          title={title}
          onClose={() => setContactInfoOpen(false)}
          onOpenDashboard={() => {
            setContactInfoOpen(false)
            setShowDashboard(true)
          }}
        />
      )}

      {clickToChatOpen && !group && (
        <ClickToChatModal
          phone={jid.split('@')[0].split(':')[0]}
          name={title}
          onClose={() => setClickToChatOpen(false)}
        />
      )}

      {forwardMsg && (
        <ForwardPicker
          msg={forwardMsg}
          chats={chats}
          nameMap={nameMap}
          onClose={() => setForwardMsg(null)}
        />
      )}

      {batchForward && (
        <ForwardPicker
          msgs={batchForward}
          chats={chats}
          nameMap={nameMap}
          onClose={() => {
            setBatchForward(null)
            // After forwarding, exit select mode — the user's done with
            // this batch. WA matches this behaviour: a sent forward closes
            // selection.
            setSelectedIds(new Set())
          }}
        />
      )}

      {infoMsg && (
        <MessageInfo
          msg={infoMsg}
          nameMap={nameMap}
          onClose={() => setInfoMsg(null)}
        />
      )}
    </div>
  )
}

// Composer is the message input at the bottom of a thread. Enter sends,
// Shift+Enter inserts a newline. dir="auto" keeps Arabic/English typing aligned.
// When a `replyTo` is set, the composer shows a quoted-message chip above the
// textarea and routes the send through api.reply instead of api.send — exactly
// like the official WA reply UX.
function Composer({
  jid,
  group,
  initialText = '',
  replyTo,
  editingMsg,
  nameMap,
  onClearReply,
  onClearEdit,
  onEdited,
  onDraftConsumed,
  onSent,
  setAttachmentRef,
}: {
  jid: string
  group: boolean
  initialText?: string
  replyTo?: Message | null
  /** When set, the composer is in edit mode for this (own) message: textarea
   *  pre-fills with the original body, Send routes through api.edit, and the
   *  attach button is disabled (WA's /edit only rewrites text). */
  editingMsg?: Message | null
  nameMap?: Map<string, string>
  onClearReply?: () => void
  /** Called when the user cancels edit mode (Esc, ✕ on the chip, or after
   *  the edit succeeds). */
  onClearEdit?: () => void
  /** Called after api.edit succeeds, so the thread can mutate the local
   *  message in-place (new text + is_edit=true) without a refetch. */
  onEdited?: (messageID: string, newText: string) => void
  onDraftConsumed?: () => void
  onSent: (m: Message) => void
  /** Optional callback the parent uses to push a File into the attachment
   *  slot from outside the composer — used by drag-and-drop on the thread. */
  setAttachmentRef?: (setter: ((f: File) => void) | null) => void
}) {
  const [text, setText] = useState('')
  const [sending, setSending] = useState(false)
  const [error, setError] = useState('')
  // Staged attachment (paperclip-picked, paste-pasted, or drop-dropped). It
  // lives entirely client-side until send() is called — at which point we
  // upload it, then either api.send or api.reply with the returned path.
  const [attachment, setAttachment] = useState<File | null>(null)
  const [uploading, setUploading] = useState(false)
  // When true and the current attachment is photo / video / voice, /send
  // gets view_once: true and the recipient sees the cycle-79 badge.
  // Resets to false whenever the user removes / replaces the attachment.
  const [viewOnce, setViewOnce] = useState(false)
  // When true and the current attachment is a .webp image, /send gets
  // sticker: true and the recipient sees it as a sticker — no compression,
  // no caption framing, just the raw WA sticker bubble. Only legal on
  // image/webp; the toggle hides itself otherwise.
  const [sendAsSticker, setSendAsSticker] = useState(false)
  // Voice-recording state. Tapping the mic button asks for mic permission,
  // opens a MediaRecorder, and swaps the composer for a thin recording bar
  // (mic dot + mm:ss timer + ✕ cancel + ➤ send). On send we wrap the chunks
  // into a File and route through the same upload+send pipeline as any
  // staged attachment, so the bubble appears as an audio bubble locally and
  // the bridge ships it through whatsmeow's media path. WA's real PTT (the
  // "voice note" message_type with waveform metadata) needs a backend hop;
  // this v1 ships a standard audio attachment, which the recipient still
  // plays inline.
  const [isRecording, setIsRecording] = useState(false)
  const [recSeconds, setRecSeconds] = useState(0)
  const mediaRecorderRef = useRef<MediaRecorder | null>(null)
  const recChunksRef = useRef<Blob[]>([])
  const recTimerRef = useRef<number | null>(null)
  const recStreamRef = useRef<MediaStream | null>(null)
  // Discard-on-stop flag: cancel sets it true so the recorder's onstop
  // handler knows not to ship anything. Avoids a "send anyway" race when
  // stop() fires before we can wire a separate cancel path.
  const recDiscardRef = useRef(false)
  const taRef = useRef<HTMLTextAreaElement>(null)
  const fileRef = useRef<HTMLInputElement>(null)
  // Emoji picker open/closed. Lives next to the attach button on the left
  // of the composer; click toggles, click-outside / Esc closes (handled
  // inside EmojiPicker so the textarea keeps its own keydown wiring clean).
  const [emojiOpen, setEmojiOpen] = useState(false)
  // Narrow chat only: the tool buttons row is open (the "+" button).
  const [toolsOpen, setToolsOpen] = useState(false)
  // Sticker-tray popover toggle. Picks a server-path sticker from
  // /api/v2/stickers/recent and fires api.send with sticker:true.
  const [stickerTrayOpen, setStickerTrayOpen] = useState(false)
  // Quick-replies picker popover (WA Business canned responses).
  const [quickRepliesOpen, setQuickRepliesOpen] = useState(false)
  // In-flight flag while a sticker send is firing. Hides the picker on
  // success; on failure surfaces an inline error.
  const [stickerSending, setStickerSending] = useState(false)
  // Poll-create modal open/closed. Opens via the bar-chart icon in the
  // composer footer; the modal handles the rest (question + options + send).
  // Lives here in Composer so it can reuse jid + onSent without re-plumbing.
  const [pollOpen, setPollOpen] = useState(false)
  // When true, the ScheduleSendModal is open over the composer. Picking a
  // time stages the current text + (already-uploaded) attachment into the
  // localStorage scheduled queue.
  const [scheduleOpen, setScheduleOpen] = useState(false)
  // Hook into the shared scheduled-message queue so this composer can stage
  // a new entry — the autopilot in Explorer takes over from there.
  const scheduled = useScheduledMessages()
  // Send-location modal toggle. The bridge accepts coordinates straight in
  // a dedicated POST /send-location, so the composer just opens the picker
  // and lets it fire when the user confirms.
  const [locationOpen, setLocationOpen] = useState(false)
  // Send-contact modal toggle. Sibling to the location modal — same UX
  // pattern, different payload (ContactMessage vs LocationMessage).
  const [contactShareOpen, setContactShareOpen] = useState(false)
  // Open mention-picker state: when the user is typing '@<query>' in the
  // textarea we open an autocomplete of group participants. `start` is the
  // caret position of the '@'; `query` is what's been typed after it.
  // Null when no picker is open.
  const [mention, setMention] = useState<{ start: number; query: string } | null>(null)
  const [mentionIdx, setMentionIdx] = useState(0)
  // jidByDigits remembers which LID-digits we inserted as a mention token,
  // so on send we can collect MentionedJIDs from the final text without
  // re-querying anything. Survives across composer edits.
  const jidByDigits = useRef<Map<string, string>>(new Map())
  // Group participants, lazily loaded the first time we open the picker.
  const [participants, setParticipants] = useState<GroupParticipant[] | null>(null)
  useEffect(() => {
    if (!group) return
    let cancelled = false
    api.groupParticipants(jid).then((p) => { if (!cancelled) setParticipants(p) }).catch(() => {})
    return () => { cancelled = true }
  }, [group, jid])
  // Object URL of the attachment for the inline preview (image/video).
  // Revoked when the attachment changes / clears so we don't leak memory.
  const previewURL = useMemo(() => {
    if (!attachment) return ''
    if (!attachment.type.startsWith('image/') && !attachment.type.startsWith('video/')) return ''
    return URL.createObjectURL(attachment)
  }, [attachment])
  useEffect(() => {
    if (!previewURL) return
    return () => URL.revokeObjectURL(previewURL)
  }, [previewURL])

  // Focus + jump-to-end whenever a fresh reply target appears.
  useEffect(() => {
    if (!replyTo) return
    const el = taRef.current
    if (!el) return
    el.focus()
    const len = el.value.length
    el.setSelectionRange(len, len)
  }, [replyTo?.id])

  // Cancel reply with Escape, matching official WA.
  useEffect(() => {
    if (!replyTo) return
    function onKey(e: KeyboardEvent) {
      // A menu or dialog already used this press.
      if (e.key === 'Escape' && !e.defaultPrevented) {
        // Mark the press as used, so nothing else acts on it. Not while
        // hidden chats are unlocked: then the app relock must still run.
        if (!isUnlocked() && !hasAnyChatUnlock()) e.preventDefault()
        onClearReply?.()
      }
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [replyTo?.id, onClearReply])

  // Entering edit mode: copy the original body into the textarea, drop any
  // staged attachment (WA's edit can't carry media), focus + place caret at
  // the end so typing extends the existing text. Leaving edit mode (cleared
  // by parent) restores the empty composer.
  useEffect(() => {
    if (!editingMsg) {
      // Only clear the textarea on edit-exit if it still holds the original —
      // the user might have already moved on and typed something fresh.
      return
    }
    setAttachment(null)
    setText(editingMsg.content || '')
    requestAnimationFrame(() => {
      resize()
      const el = taRef.current
      if (!el) return
      el.focus()
      const len = el.value.length
      el.setSelectionRange(len, len)
    })
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [editingMsg?.id])

  // Escape leaves edit mode without sending.
  useEffect(() => {
    if (!editingMsg) return
    function onKey(e: KeyboardEvent) {
      if (e.key === 'Escape' && !e.defaultPrevented) {
        if (!isUnlocked() && !hasAnyChatUnlock()) e.preventDefault()
        setText('')
        onClearEdit?.()
      }
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [editingMsg?.id, onClearEdit])

  // Hand the parent a setter so drag-and-drop on the thread can stage an
  // attachment without colocating composer state up there.
  useEffect(() => {
    setAttachmentRef?.(setAttachment)
    return () => setAttachmentRef?.(null)
  }, [setAttachmentRef])

  function resize() {
    const el = taRef.current
    if (!el) return
    el.style.height = 'auto'
    el.style.height = Math.min(el.scrollHeight, 160) + 'px'
  }

  // Auto-focus the composer when the user opens a new chat. WA's
  // desktop client does the same — letting the user start typing
  // immediately without an extra click. Skipped in edit mode (the
  // edit effect handles focus itself with the original body's
  // text + caret position) and when there's a pending draft fill
  // (the initialText effect will focus after it places the cursor).
  useEffect(() => {
    if (editingMsg) return
    if (initialText) return
    // Defer past the layout-effect that pins the thread to bottom so
    // focus doesn't compete with scroll.
    requestAnimationFrame(() => {
      taRef.current?.focus()
    })
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [jid])

  // Apply a draft from a "Nudge" / "Reply in origin" action exactly once.
  // We don't overwrite user-typed text: only fill when the field is empty.
  useEffect(() => {
    if (!initialText) return
    if (text.trim() === '') {
      setText(initialText)
      requestAnimationFrame(resize)
      taRef.current?.focus()
      // place caret at the end so the user can keep typing
      requestAnimationFrame(() => {
        const el = taRef.current
        if (el) el.setSelectionRange(initialText.length, initialText.length)
      })
    }
    onDraftConsumed?.()
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [initialText])

  // Per-chat draft persistence. Typed-but-not-sent text is saved on every
  // keystroke (see the textarea's onChange below) and restored when the
  // user comes back to the same chat — mirrors WA's own behavior where
  // switching threads never loses what you were typing. Keyed on jid so
  // each chat has its own buffer; cleared on send (see send() and
  // sendVoice()) so a sent message doesn't keep popping back.
  //
  // We deliberately save in onChange instead of a useEffect: it would
  // otherwise fire on every jid change, writing the OLD chat's text
  // under the NEW chat's key before the load completes.
  useEffect(() => {
    try {
      // Text the user typed before wins. Else use a draft handed in by an
      // action (Remind, Nudge, Reply in origin). This effect runs after the
      // one that places initialText, so without this it wiped the draft.
      const saved = localStorage.getItem(draftKey(jid))
      setText(saved || initialText || '')
      requestAnimationFrame(resize)
    } catch {
      setText('')
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [jid])

  // An emptied box drops the saved draft, whatever emptied it (not only a
  // keystroke): else the old draft comes back the next time the chat opens.
  // Only a change from some text to none counts, so the first render (still
  // empty while the draft loads) never removes it. Leaving edit mode empties
  // the box too, but the saved draft is the text from before the edit: keep it.
  const prevBox = useRef({ text: '', editing: false })
  useEffect(() => {
    const was = prevBox.current
    prevBox.current = { text, editing: !!editingMsg }
    if (!was.text.trim() || text.trim() || editingMsg || was.editing) return
    try {
      if (localStorage.getItem(draftKey(jid)) == null) return
      localStorage.removeItem(draftKey(jid))
      window.dispatchEvent(new CustomEvent('wa.draft-changed'))
    } catch {}
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [text, editingMsg])

  // --- voice recording ---

  // Ask the browser for the mic, start a MediaRecorder, and tick a 1s timer
  // so the UI can render mm:ss. We prefer webm/opus (Chrome) but fall back
  // to the browser default — on Safari that's mp4/aac, which the bridge
  // still treats as audio. Any error (permission denied, no device) is
  // surfaced through the same error banner the send() flow uses.
  async function startRecording() {
    if (isRecording) return
    setError('')
    try {
      const stream = await navigator.mediaDevices.getUserMedia({ audio: true })
      recStreamRef.current = stream
      const mime = MediaRecorder.isTypeSupported('audio/webm;codecs=opus')
        ? 'audio/webm;codecs=opus'
        : MediaRecorder.isTypeSupported('audio/webm')
        ? 'audio/webm'
        : ''
      const rec = mime ? new MediaRecorder(stream, { mimeType: mime }) : new MediaRecorder(stream)
      recChunksRef.current = []
      recDiscardRef.current = false
      rec.ondataavailable = (e) => {
        if (e.data && e.data.size > 0) recChunksRef.current.push(e.data)
      }
      rec.onstop = () => {
        // Always stop the mic track so the browser drops the recording dot.
        recStreamRef.current?.getTracks().forEach((t) => t.stop())
        recStreamRef.current = null
        const shouldDiscard = recDiscardRef.current
        const chunks = recChunksRef.current
        recChunksRef.current = []
        if (!shouldDiscard && chunks.length > 0) {
          const type = rec.mimeType || 'audio/webm'
          const blob = new Blob(chunks, { type })
          sendVoice(blob, type).catch((e) => {
            setError(e instanceof Error ? e.message : 'Failed to send voice')
          })
        }
      }
      mediaRecorderRef.current = rec
      rec.start()
      setRecSeconds(0)
      setIsRecording(true)
      // 1-second ticker. Capped so a runaway recording can't blow up the
      // counter; 5 minutes is well past any reasonable voice note.
      recTimerRef.current = window.setInterval(() => {
        setRecSeconds((s) => (s >= 300 ? s : s + 1))
      }, 1000)
    } catch (e) {
      setError(
        e instanceof Error && e.name === 'NotAllowedError'
          ? 'Microphone permission denied'
          : e instanceof Error ? e.message : 'Could not start recording',
      )
    }
  }

  // Stop the recorder. `discard=true` throws the chunks away (cancel button);
  // false ships them through onstop → sendVoice. Either way we clean up the
  // timer + recording-mode UI immediately so the user gets snappy feedback,
  // even if the upload takes a moment.
  function stopRecording(discard: boolean) {
    const rec = mediaRecorderRef.current
    if (!rec) return
    recDiscardRef.current = discard
    if (recTimerRef.current) {
      window.clearInterval(recTimerRef.current)
      recTimerRef.current = null
    }
    setIsRecording(false)
    setRecSeconds(0)
    if (rec.state !== 'inactive') rec.stop()
    mediaRecorderRef.current = null
  }

  // Upload the recorded blob and ship it as a regular media send. Mirrors
  // the upload+send branch of send() but skipping the staged-attachment
  // state (which is async and would race with stopRecording). The local
  // echo uses media_type='audio' so the bubble renders with our existing
  // audio bubble (play/pause/progress), even before the SSE round-trip.
  async function sendVoice(blob: Blob, mime: string) {
    if (sending) return
    setSending(true)
    setError('')
    try {
      const ext = mime.includes('webm') ? 'webm' : mime.includes('mp4') ? 'm4a' : 'ogg'
      const file = new File([blob], `voice-${Date.now()}.${ext}`, { type: mime })
      setUploading(true)
      let mediaPath: string
      try {
        const up = await api.upload(file)
        mediaPath = up.path
      } finally {
        setUploading(false)
      }
      const res = replyTo
        ? await api.reply(jid, replyTo.id, '', { mediaPath })
        : await api.send(jid, '', { mediaPath })
      const echoed: Message = {
        id: res.message_id,
        chat_jid: jid,
        sender: '',
        sender_name: '',
        push_name: '',
        content: '',
        timestamp: res.timestamp,
        is_from_me: true,
        is_group: group,
        message_type: 'media',
        media_type: 'audio',
        media_filename: file.name,
        media_size: file.size,
        media_mime: mime,
      }
      if (replyTo) {
        echoed.reply_to_id = replyTo.id
        echoed.reply_to_sender = replyTo.sender
        echoed.reply_to_content =
          replyTo.content || replyTo.media_caption || mediaWord(replyTo.media_type)
      }
      onSent(echoed)
      onClearReply?.()
    } finally {
      setSending(false)
    }
  }

  // Clean up any in-flight recording when the composer unmounts (e.g. user
  // switches chats mid-record). Otherwise the mic stays open in the
  // browser's tab bar.
  useEffect(() => {
    return () => {
      if (recTimerRef.current) window.clearInterval(recTimerRef.current)
      recStreamRef.current?.getTracks().forEach((t) => t.stop())
      const rec = mediaRecorderRef.current
      if (rec && rec.state !== 'inactive') {
        recDiscardRef.current = true
        try { rec.stop() } catch {}
      }
    }
  }, [])

  // schedule stages the current composer state for a future send via the
  // localStorage queue + the Explorer-mounted autopilot. Mirrors send()'s
  // upload step so scheduled media gets uploaded *now* (the File object
  // can't survive localStorage round-trip), then stored as media_path.
  async function schedule(when: number) {
    const body = text.trim()
    if (!body && !attachment) return
    setSending(true)
    setError('')
    try {
      let mediaPath: string | undefined
      if (attachment) {
        setUploading(true)
        try {
          const up = await api.upload(attachment)
          mediaPath = up.path
        } finally {
          setUploading(false)
        }
      }
      const mentionedJIDs = collectMentionedJIDs()
      scheduled.schedule({
        jid,
        text: body,
        scheduled_at: when,
        media_path: mediaPath,
        mentioned_jids: mentionedJIDs.length > 0 ? mentionedJIDs : undefined,
      })
      // Clear the composer same as a real send — gives the user the same
      // tactile feedback that "it left the input box".
      setText('')
      setAttachment(null)
      onClearReply?.()
      // No echoed bubble in the timeline — the message hasn't been sent
      // yet. The user sees the scheduled queue surface elsewhere (the
      // header chip, in a future cycle).
      try {
        localStorage.removeItem(draftKey(jid))
        window.dispatchEvent(new CustomEvent('wa.draft-changed'))
      } catch {}
    } catch (e) {
      setError(e instanceof Error ? e.message : 'Failed to schedule')
    } finally {
      setSending(false)
    }
  }

  async function send() {
    const body = text.trim()
    // Edit-mode path: rewrite the existing message's text and bail before any
    // upload / send routing. Empty edits are blocked (WA does the same — the
    // /edit endpoint also rejects empty new_text).
    if (editingMsg) {
      if (!body || body === editingMsg.content) {
        // No-op: nothing to save / nothing changed. Just leave edit mode.
        onClearEdit?.()
        setText('')
        return
      }
      if (sending) return
      setSending(true)
      setError('')
      try {
        await api.edit(jid, editingMsg.id, body)
        onEdited?.(editingMsg.id, body)
        onClearEdit?.()
        setText('')
        requestAnimationFrame(resize)
      } catch (e) {
        setError(e instanceof Error ? e.message : 'Failed to edit')
      } finally {
        setSending(false)
      }
      return
    }
    // Allow caption-less media sends — WA does too.
    if (!body && !attachment) return
    if (sending) return
    setSending(true)
    setError('')
    try {
      // Upload first if there's an attachment, so the bridge has a real
      // server-side path to feed to whatsmeow's media upload.
      let mediaPath: string | undefined
      if (attachment) {
        setUploading(true)
        try {
          const up = await api.upload(attachment)
          mediaPath = up.path
        } finally {
          setUploading(false)
        }
      }
      // Routing matrix:
      //   reply + media  → /reply with media_path (already supported)
      //   reply + text   → /reply
      //   media          → /send with media_path
      //   text           → /send
      const mentionedJIDs = collectMentionedJIDs()
      // view_once only meaningful with a real attachment — propagating it
      // on a text-only send is a no-op upstream but adds wire noise. We
      // also skip it on replies for now: WA tolerates view-once on the
      // wrapping message but the bridge's /reply path doesn't carry the
      // envelope yet (separate handler), and a half-applied view-once is
      // worse than none.
      const wantViewOnce = !!mediaPath && viewOnce && !replyTo
      const wantSticker = !!mediaPath && sendAsSticker && !replyTo &&
        attachment?.type === 'image/webp'
      const res = replyTo
        ? await api.reply(jid, replyTo.id, body, {
            mediaPath,
            mentionedJIDs: mentionedJIDs.length > 0 ? mentionedJIDs : undefined,
          })
        : await api.send(jid, body, {
            mediaPath,
            mentionedJIDs: mentionedJIDs.length > 0 ? mentionedJIDs : undefined,
            viewOnce: wantViewOnce ? true : undefined,
            sticker: wantSticker ? true : undefined,
          })
      // Echo locally so the bubble lands instantly. For media we don't have
      // the server's permanent path yet, but the caption + a placeholder
      // media_type is enough to render a "Photo" / "Video" / "Document" chip
      // until the SSE round-trip overwrites it with the real download.
      const mediaKind = attachment ? guessMediaKind(attachment) : ''
      const echoed: Message = {
        id: res.message_id,
        chat_jid: jid,
        sender: '',
        sender_name: '',
        push_name: '',
        content: body,
        timestamp: res.timestamp,
        is_from_me: true,
        is_group: group,
        message_type: mediaKind ? 'media' : 'text',
      }
      if (mediaKind) {
        echoed.media_type = mediaKind
        echoed.media_caption = body
        echoed.media_filename = attachment?.name
        echoed.media_size = attachment?.size
      }
      if (replyTo) {
        echoed.reply_to_id = replyTo.id
        echoed.reply_to_sender = replyTo.sender
        echoed.reply_to_content =
          replyTo.content || replyTo.media_caption || mediaWord(replyTo.media_type)
      }
      onSent(echoed)
      onClearReply?.()
      setText('')
      setAttachment(null)
      setViewOnce(false) // back to default for the next attachment
      setSendAsSticker(false)
      // The text-change effect already removes empty drafts, but be explicit
      // here so the key disappears synchronously with the successful send —
      // no chance of a stale draft surviving a fast chat-switch. Notify the
      // chat list so its "Draft: …" pill clears in the same tick.
      try {
        localStorage.removeItem(draftKey(jid))
        window.dispatchEvent(new CustomEvent('wa.draft-changed'))
      } catch {}
      requestAnimationFrame(resize)
    } catch (e) {
      setError(e instanceof Error ? e.message : 'Failed to send')
    } finally {
      setSending(false)
    }
  }

  // updateMentionContext re-scans the textarea around the caret to find an
  // open '@<query>' token and open/close the picker accordingly. Triggered
  // on input + on selection change. The token is the contiguous word the
  // caret sits in, starting with '@' followed by letters/digits (no spaces,
  // no newlines, no further '@').
  function updateMentionContext(value: string, caret: number) {
    if (!group) {
      if (mention) setMention(null)
      return
    }
    // Walk backward from caret until we hit whitespace or '@'.
    let i = caret
    while (i > 0) {
      const ch = value[i - 1]
      if (ch === '@') {
        const start = i - 1
        // The char before '@' must be start-of-text or whitespace — otherwise
        // we're looking at an email-like string, not a mention.
        if (start === 0 || /\s/.test(value[start - 1])) {
          const query = value.slice(start + 1, caret)
          // Reject if the query itself contains weird chars; bail otherwise.
          if (/^[\p{L}\p{N}._-]*$/u.test(query)) {
            setMention({ start, query })
            setMentionIdx(0)
            return
          }
        }
        break
      }
      if (/\s/.test(ch)) break
      i--
    }
    if (mention) setMention(null)
  }

  // Filter participants by the open query. Match against display name (any
  // word starting with the query) AND phone digits / LID digits, so typing
  // either a name or a prefix of the number works.
  const filteredParticipants = useMemo<GroupParticipant[]>(() => {
    if (!mention || !participants) return []
    const q = mention.query.toLowerCase().trim()
    const all = participants.slice()
    if (!q) return all.slice(0, 8)
    const out: GroupParticipant[] = []
    for (const p of all) {
      const name = (p.display_name || '').toLowerCase()
      const phone = (p.phone || '').toLowerCase()
      const lid = (p.lid || '').toLowerCase()
      if (
        name.includes(q) ||
        phone.startsWith(q) ||
        lid.startsWith(q) ||
        nameMap?.get(p.jid)?.toLowerCase().includes(q)
      ) {
        out.push(p)
        if (out.length >= 8) break
      }
    }
    return out
  }, [mention?.query, participants, nameMap])

  // pickMention replaces the '@<query>' token in the textarea with
  // '@<LID-digits> ' and remembers the JID so we can include it in
  // mentioned_jids on send. LID-digits is the form WA's wire protocol
  // expects in mention tokens, and matches what /messages stores.
  function pickMention(p: GroupParticipant) {
    if (!mention) return
    // Prefer LID digits (the form WA stores mentions as), fall back to phone
    // digits when the participant has no LID resolved yet.
    const lidDigits = (p.lid || '').split('@')[0].split(':')[0]
    const phoneDigits = (p.phone || p.jid || '').split('@')[0].split(':')[0]
    const digits = lidDigits || phoneDigits
    if (!digits) return
    // Remember the digits → full JID mapping so send() can collect the
    // MentionedJID list later. The bridge stores `lid` as bare digits but
    // `jid` always carries the full suffix (@lid or @s.whatsapp.net),
    // which is what whatsmeow needs to actually ping someone.
    const fullJID = lidDigits ? `${lidDigits}@lid` : p.jid
    jidByDigits.current.set(digits, fullJID)
    // Splice the token into the textarea: drop '@<query>', insert
    // '@<digits> ' (with a trailing space — feels right after picking).
    const before = text.slice(0, mention.start)
    const after = text.slice(mention.start + 1 + mention.query.length)
    const insert = '@' + digits + ' '
    const next = before + insert + after
    setText(next)
    setMention(null)
    setMentionIdx(0)
    // Restore focus + place caret right after the inserted token.
    requestAnimationFrame(() => {
      const el = taRef.current
      if (!el) return
      el.focus()
      const pos = before.length + insert.length
      el.setSelectionRange(pos, pos)
      resize()
    })
  }

  // Insert one emoji at the textarea's current caret position, then keep
  // the caret right after it. Mirrors how WA's mobile composer behaves —
  // picker stays open so you can rattle off several in a row, only Esc /
  // click-outside actually closes it. Also persists the draft (same path
  // the textarea's onChange would have taken if the user had typed it).
  function insertEmoji(emoji: string) {
    const el = taRef.current
    const caret = el?.selectionStart ?? text.length
    const before = text.slice(0, caret)
    const after = text.slice(caret)
    const next = before + emoji + after
    setText(next)
    if (!editingMsg) {
      try {
        if (next.trim()) localStorage.setItem(draftKey(jid), next)
        else localStorage.removeItem(draftKey(jid))
        window.dispatchEvent(new CustomEvent('wa.draft-changed'))
      } catch {}
    }
    requestAnimationFrame(() => {
      const el2 = taRef.current
      if (!el2) return
      el2.focus()
      const pos = before.length + emoji.length
      el2.setSelectionRange(pos, pos)
      resize()
    })
  }

  // insertQuickReply drops a saved canned response into the composer at the
  // caret (same draft-persist path as insertEmoji), adding separating spaces
  // so it never butts up against existing words.
  function insertQuickReply(reply: string) {
    const el = taRef.current
    const caret = el?.selectionStart ?? text.length
    const before = text.slice(0, caret)
    const after = text.slice(caret)
    const lead = before && !/\s$/.test(before) ? ' ' : ''
    const trail = after && !/^\s/.test(after) ? ' ' : ''
    const next = before + lead + reply + trail + after
    setText(next)
    if (!editingMsg) {
      try {
        if (next.trim()) localStorage.setItem(draftKey(jid), next)
        else localStorage.removeItem(draftKey(jid))
        window.dispatchEvent(new CustomEvent('wa.draft-changed'))
      } catch {}
    }
    requestAnimationFrame(() => {
      const el2 = taRef.current
      if (!el2) return
      el2.focus()
      const pos = before.length + lead.length + reply.length
      el2.setSelectionRange(pos, pos)
      resize()
    })
  }

  // wrapSelection takes a WA markup marker (*, _, ~, `) and wraps the
  // textarea's current selection in it — what the keyboard shortcuts
  // below cast to. With no selection it inserts the pair and parks the
  // caret between them so the next keystrokes fill the body. Persists
  // the draft on the same path the onChange handler uses so a Cmd+B
  // mid-typing doesn't silently break draft survival across chat switches.
  function wrapSelection(marker: string) {
    const el = taRef.current
    if (!el) return
    const start = el.selectionStart ?? text.length
    const end = el.selectionEnd ?? text.length
    const before = text.slice(0, start)
    const selection = text.slice(start, end)
    const after = text.slice(end)
    const next = before + marker + selection + marker + after
    setText(next)
    if (!editingMsg) {
      try {
        if (next.trim()) localStorage.setItem(draftKey(jid), next)
        else localStorage.removeItem(draftKey(jid))
        window.dispatchEvent(new CustomEvent('wa.draft-changed'))
      } catch {}
    }
    requestAnimationFrame(() => {
      const el2 = taRef.current
      if (!el2) return
      el2.focus()
      // Selection → caret lands right after the closing marker (so the
      // user can keep typing past the wrap). No selection → between the
      // markers so the next keystrokes fill the body.
      const caret = selection.length > 0 ? end + marker.length * 2 : start + marker.length
      el2.setSelectionRange(caret, caret)
      resize()
    })
  }

  function onKeyDown(e: React.KeyboardEvent<HTMLTextAreaElement>) {
    // While the @-picker is open, arrow keys / Enter / Tab / Esc target the
    // picker — never the textarea. Otherwise Enter sends, Shift+Enter is a
    // newline (existing behavior).
    if (mention && filteredParticipants.length > 0) {
      if (e.key === 'ArrowDown') {
        e.preventDefault()
        setMentionIdx((i) => (i + 1) % filteredParticipants.length)
        return
      }
      if (e.key === 'ArrowUp') {
        e.preventDefault()
        setMentionIdx((i) => (i - 1 + filteredParticipants.length) % filteredParticipants.length)
        return
      }
      if (e.key === 'Enter' || e.key === 'Tab') {
        e.preventDefault()
        pickMention(filteredParticipants[mentionIdx])
        return
      }
      if (e.key === 'Escape') {
        e.preventDefault()
        setMention(null)
        return
      }
    }
    // WA-style markup shortcuts on plain ⌘/⌃ + letter. The composer
    // re-uses the same markers RichText already understands (cycle 4):
    //   ⌘B → *bold*    ⌘I → _italic_
    //   ⌘⇧X → ~strike~ ⌘E → `monospace`   (Cmd+E mirrors Slack's choice)
    // We intercept before browser defaults — Cmd+B in a textarea is a
    // no-op anyway since plain textareas have no rich formatting.
    if ((e.metaKey || e.ctrlKey) && !e.altKey) {
      const k = e.key.toLowerCase()
      if (!e.shiftKey && k === 'b') { e.preventDefault(); wrapSelection('*'); return }
      if (!e.shiftKey && k === 'i') { e.preventDefault(); wrapSelection('_'); return }
      if (!e.shiftKey && k === 'e') { e.preventDefault(); wrapSelection('`'); return }
      if (e.shiftKey && k === 'x')  { e.preventDefault(); wrapSelection('~'); return }
    }
    if (e.key === 'Enter' && !e.shiftKey) {
      e.preventDefault()
      send()
    }
  }

  // Paste-handler turns ⌘V of an image (or any file) on the textarea into a
  // staged attachment — same shortcut WA users expect.
  function onPaste(e: React.ClipboardEvent<HTMLTextAreaElement>) {
    const f = Array.from(e.clipboardData.files).find((f) => f.size > 0)
    if (f) {
      e.preventDefault()
      setAttachment(f)
    }
  }

  // collectMentionedJIDs walks the typed text, picks every '@<digits>' token
  // whose digits we previously inserted via pickMention, and returns the
  // matching JIDs. Done at send time (not before) so deleted mentions don't
  // get pinged — if the user backspaces over a token it shouldn't ping.
  function collectMentionedJIDs(): string[] {
    const seen = new Set<string>()
    const re = /@(\d{7,16})\b/g
    let m: RegExpExecArray | null
    while ((m = re.exec(text)) !== null) {
      const jid = jidByDigits.current.get(m[1])
      if (jid) seen.add(jid)
    }
    return Array.from(seen)
  }

  // Send is allowed when there's typed text or a staged attachment, except
  // in edit mode where only text counts (attachments are disabled anyway).
  const canSendNow = editingMsg
    ? text.trim().length > 0 && !sending
    : (text.trim().length > 0 || attachment !== null) && !sending

  // Show the mic button instead of send when the user has nothing typed and
  // no attachment staged — matches WA, where the right-side icon morphs
  // between paper-plane and microphone depending on intent.
  const showMicInsteadOfSend = !editingMsg && text.trim().length === 0 && !attachment

  return (
    // data-escape-busy: a reply or an edit is open, so Escape belongs to
    // the composer. The circle side panel and Focus step aside then.
    <div className="border-t border-neutral-800 px-4 py-3" data-escape-busy={replyTo || editingMsg ? '' : undefined}>
      {error && <div className="mb-1 text-xs text-red-400">{error}</div>}
      {isRecording ? (
        <RecordingBar
          seconds={recSeconds}
          uploading={uploading || sending}
          stream={recStreamRef.current}
          onCancel={() => stopRecording(true)}
          onSend={() => stopRecording(false)}
        />
      ) : (
        <>
          {editingMsg ? (
            <EditingChip onClear={() => { setText(''); onClearEdit?.() }} />
          ) : replyTo ? (
            <ReplyQuote
              msg={replyTo}
              nameMap={nameMap || new Map()}
              onClear={() => onClearReply?.()}
            />
          ) : null}
          {attachment && !editingMsg && (
            <AttachmentPreview
              file={attachment}
              previewURL={previewURL}
              viewOnce={viewOnce}
              onToggleViewOnce={() => setViewOnce((v) => !v)}
              sendAsSticker={sendAsSticker}
              onToggleSticker={() => setSendAsSticker((v) => !v)}
              onClear={() => {
                setAttachment(null)
                setViewOnce(false) // reset alongside the file
                setSendAsSticker(false)
              }}
            />
          )}
          <input
            ref={fileRef}
            type="file"
            className="hidden"
            onChange={(e) => {
              const f = e.target.files?.[0]
              if (f) setAttachment(f)
              // Reset so picking the same file again still fires onChange.
              e.target.value = ''
            }}
          />
          {/* Narrow chat (a "chat" container under 560px, like the circle
              side panel): the tool buttons hide behind one "+" button and
              open as their own row above the text box, so the text box keeps
              the free width. A full-width chat looks the same as before. */}
          <div className="flex items-end gap-2 @max-[560px]/chat:flex-wrap">
            <button
              onClick={() => setToolsOpen((v) => !v)}
              title={toolsOpen ? 'Hide tools' : 'More tools'}
              aria-label={toolsOpen ? 'Hide tools' : 'More tools'}
              aria-expanded={toolsOpen}
              className={
                'hidden h-10 w-10 shrink-0 items-center justify-center rounded-full text-xl leading-none transition @max-[560px]/chat:flex ' +
                (toolsOpen ? 'bg-neutral-800 text-neutral-100' : 'text-neutral-400 hover:bg-neutral-800 hover:text-neutral-200')
              }
            >
              {toolsOpen ? '×' : '+'}
            </button>
            <div
              className={
                'contents ' +
                (toolsOpen
                  ? '@max-[560px]/chat:order-first @max-[560px]/chat:flex @max-[560px]/chat:basis-full @max-[560px]/chat:flex-wrap @max-[560px]/chat:gap-1'
                  : '@max-[560px]/chat:hidden')
              }
            >
            <button
              onClick={() => fileRef.current?.click()}
              disabled={!!editingMsg}
              title={editingMsg ? 'Attachments are disabled while editing' : 'Attach a file'}
              aria-label="Attach a file"
              className="flex h-10 w-10 shrink-0 items-center justify-center rounded-full text-neutral-400 transition hover:bg-neutral-800 hover:text-neutral-200 disabled:cursor-not-allowed disabled:opacity-40 disabled:hover:bg-transparent"
            >
              <svg viewBox="0 0 24 24" width="20" height="20" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
                <path d="M21.44 11.05 12.25 20.24a6 6 0 0 1-8.49-8.49l9.19-9.19a4 4 0 0 1 5.66 5.66L9.41 17.41a2 2 0 0 1-2.83-2.83l8.49-8.49" />
              </svg>
            </button>
            {/* Send location — the second "share" verb after paperclip. WA
                lumps both under one + menu on mobile; we keep them as
                discrete buttons because desktop pointer affordances are
                cheap. Disabled during edit (same reason as paperclip). */}
            <button
              onClick={() => setLocationOpen(true)}
              disabled={!!editingMsg}
              title={editingMsg ? 'Location share is disabled while editing' : 'Send location'}
              aria-label="Send location"
              className="flex h-10 w-10 shrink-0 items-center justify-center rounded-full text-neutral-400 transition hover:bg-neutral-800 hover:text-neutral-200 disabled:cursor-not-allowed disabled:opacity-40 disabled:hover:bg-transparent"
            >
              <svg viewBox="0 0 24 24" width="20" height="20" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
                <circle cx="12" cy="10" r="3" />
                <path d="M12 21s-7-7.58-7-12a7 7 0 0 1 14 0c0 4.42-7 12-7 12z" />
              </svg>
            </button>
            {/* Send contact card — the third "share" verb, completes WA's
                paperclip menu. Person glyph; opens a contact picker that
                ships the chosen contact as a vCard message. */}
            <button
              onClick={() => setContactShareOpen(true)}
              disabled={!!editingMsg}
              title={editingMsg ? 'Contact share is disabled while editing' : 'Share contact'}
              aria-label="Share contact"
              className="flex h-10 w-10 shrink-0 items-center justify-center rounded-full text-neutral-400 transition hover:bg-neutral-800 hover:text-neutral-200 disabled:cursor-not-allowed disabled:opacity-40 disabled:hover:bg-transparent"
            >
              <svg viewBox="0 0 24 24" width="20" height="20" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
                <path d="M20 21v-2a4 4 0 0 0-4-4H8a4 4 0 0 0-4 4v2" />
                <circle cx="12" cy="7" r="4" />
              </svg>
            </button>
            {/* Quick replies — WA Business canned responses. Pops a picker
                above the button; pick → insert the text into the composer. */}
            <div className="relative shrink-0">
              <button
                onClick={() => setQuickRepliesOpen((v) => !v)}
                disabled={!!editingMsg}
                title={editingMsg ? 'Quick replies are disabled while editing' : 'Quick replies'}
                aria-label="Quick replies"
                aria-expanded={quickRepliesOpen}
                className={
                  'flex h-10 w-10 items-center justify-center rounded-full transition disabled:cursor-not-allowed disabled:opacity-40 ' +
                  (quickRepliesOpen
                    ? 'bg-neutral-800 text-emerald-300'
                    : 'text-neutral-400 hover:bg-neutral-800 hover:text-neutral-200')
                }
              >
                <svg viewBox="0 0 24 24" width="20" height="20" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
                  <path d="M3 11.5a8.38 8.38 0 0 1 8.5-8.5 8.5 8.5 0 0 1 8.5 8.5 8.38 8.38 0 0 1-8.5 8.5 8.38 8.38 0 0 1-3.8-.9L3 21l1.9-5.7a8.38 8.38 0 0 1-.9-3.8z" />
                  <path d="m8 11 2.5 2.5L15 9" />
                </svg>
              </button>
              {quickRepliesOpen && (
                <QuickReplyPicker
                  onPick={insertQuickReply}
                  onClose={() => setQuickRepliesOpen(false)}
                />
              )}
            </div>
            <div className="relative shrink-0">
              <button
                onClick={() => setEmojiOpen((v) => !v)}
                title="Insert emoji"
                aria-label="Insert emoji"
                aria-expanded={emojiOpen}
                className={
                  'flex h-10 w-10 items-center justify-center rounded-full transition ' +
                  (emojiOpen
                    ? 'bg-neutral-800 text-amber-300'
                    : 'text-neutral-400 hover:bg-neutral-800 hover:text-neutral-200')
                }
              >
                <svg viewBox="0 0 24 24" width="20" height="20" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
                  <circle cx="12" cy="12" r="9" />
                  <path d="M8 14s1.5 2 4 2 4-2 4-2" />
                  <circle cx="9" cy="10" r="0.6" fill="currentColor" />
                  <circle cx="15" cy="10" r="0.6" fill="currentColor" />
                </svg>
              </button>
              {emojiOpen && (
                <EmojiPicker
                  onPick={insertEmoji}
                  onClose={() => setEmojiOpen(false)}
                />
              )}
            </div>
            {/* Sticker tray — sibling of the emoji button. Click → pop a
                "Recents" grid; pick → fires api.send(jid, '', {
                mediaPath, sticker:true }). No upload step: bridge paths
                are reused as-is. Disabled while a previous sticker send
                is in flight to avoid double-fires. */}
            <div className="relative shrink-0">
              <button
                onClick={() => setStickerTrayOpen((v) => !v)}
                disabled={!!editingMsg || stickerSending}
                title={editingMsg ? 'Stickers are disabled while editing' : 'Stickers'}
                aria-label="Stickers"
                aria-expanded={stickerTrayOpen}
                className={
                  'flex h-10 w-10 items-center justify-center rounded-full transition disabled:cursor-not-allowed disabled:opacity-40 ' +
                  (stickerTrayOpen
                    ? 'bg-neutral-800 text-violet-300'
                    : 'text-neutral-400 hover:bg-neutral-800 hover:text-neutral-200')
                }
              >
                {/* Square-with-smile — recognisable "sticker" sigil */}
                <svg viewBox="0 0 24 24" width="20" height="20" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
                  <path d="M21 15V6a2 2 0 0 0-2-2H5a2 2 0 0 0-2 2v13a2 2 0 0 0 2 2h9z" />
                  <path d="M21 15h-4a2 2 0 0 0-2 2v4" />
                  <path d="M8 11s1 1.5 4 1.5S16 11 16 11" />
                </svg>
              </button>
              {stickerTrayOpen && (
                <div className="absolute bottom-12 left-0 z-30">
                  <StickerTray
                    jid={jid}
                    onClose={() => setStickerTrayOpen(false)}
                    onPick={async (path) => {
                      if (stickerSending) return
                      setStickerSending(true)
                      try {
                        const res = await api.send(jid, '', {
                          mediaPath: path,
                          sticker: true,
                        })
                        const echoed: Message = {
                          id: res.message_id,
                          chat_jid: jid,
                          sender: '',
                          sender_name: '',
                          push_name: '',
                          content: '',
                          timestamp: res.timestamp,
                          is_from_me: true,
                          is_group: group,
                          message_type: 'media',
                          media_type: 'sticker',
                          media_path: path,
                          media_mime: 'image/webp',
                        }
                        onSent(echoed)
                        setStickerTrayOpen(false)
                      } catch (e) {
                        setError(e instanceof Error ? e.message : 'Sticker send failed')
                      } finally {
                        setStickerSending(false)
                      }
                    }}
                  />
                </div>
              )}
            </div>
            <button
              onClick={() => setPollOpen(true)}
              disabled={!!editingMsg}
              title={editingMsg ? 'Polls are disabled while editing' : 'Create poll'}
              aria-label="Create poll"
              className="flex h-10 w-10 shrink-0 items-center justify-center rounded-full text-neutral-400 transition hover:bg-neutral-800 hover:text-neutral-200 disabled:cursor-not-allowed disabled:opacity-40 disabled:hover:bg-transparent"
            >
              {/* bar-chart — reads as "poll" without needing a label */}
              <svg viewBox="0 0 24 24" width="20" height="20" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
                <line x1="6" y1="20" x2="6" y2="12" />
                <line x1="12" y1="20" x2="12" y2="6" />
                <line x1="18" y1="20" x2="18" y2="14" />
              </svg>
            </button>
            </div>
            <div className="relative min-w-0 flex-1">
              {mention && filteredParticipants.length > 0 && (
                <MentionPicker
                  participants={filteredParticipants}
                  nameMap={nameMap}
                  highlighted={mentionIdx}
                  onPick={pickMention}
                  onHover={setMentionIdx}
                />
              )}
              <textarea
                ref={taRef}
                dir="auto"
                rows={1}
                value={text}
                onChange={(e) => {
                  let v = e.target.value
                  let caret = e.target.selectionStart ?? v.length
                  // Slack/Discord-style emoji shortcodes: :fire: → 🔥.
                  // Runs only when the new value contains a ':' so the
                  // common typing path stays a no-op. When a replacement
                  // fires we re-anchor the caret to the natural "just
                  // past the emoji" position.
                  const sub = applyEmojiShortcodes(v, caret)
                  if (sub) {
                    v = sub.next
                    caret = sub.caret
                    requestAnimationFrame(() => {
                      const el = taRef.current
                      if (el) el.setSelectionRange(caret, caret)
                    })
                  }
                  setText(v)
                  resize()
                  updateMentionContext(v, caret)
                  // Persist per-chat draft on every keystroke (skipped while
                  // editing — see the draft persistence note above). The
                  // custom event lets the chat list's "Draft: …" indicator
                  // refresh live; localStorage's `storage` event only fires
                  // in *other* tabs, not the one that did the write.
                  if (!editingMsg) {
                    try {
                      if (v.trim()) localStorage.setItem(draftKey(jid), v)
                      else localStorage.removeItem(draftKey(jid))
                      window.dispatchEvent(new CustomEvent('wa.draft-changed'))
                    } catch {}
                  }
                }}
                onKeyDown={onKeyDown}
                onPaste={onPaste}
                onSelect={(e) => updateMentionContext(text, (e.target as HTMLTextAreaElement).selectionStart)}
                placeholder={
                  editingMsg ? 'Edit message…' : attachment ? 'Add a caption…' : 'Type a message'
                }
                className="max-h-40 min-h-[2.5rem] w-full resize-none rounded-2xl border border-neutral-800 bg-neutral-900 px-3 py-2 text-sm outline-none placeholder:text-neutral-600 focus:border-neutral-600"
              />
            </div>
            {showMicInsteadOfSend ? (
              <button
                onClick={startRecording}
                title="Record voice message"
                aria-label="Record voice message"
                className="flex h-10 w-10 shrink-0 items-center justify-center rounded-full text-neutral-400 transition hover:bg-neutral-800 hover:text-neutral-200"
              >
                <svg viewBox="0 0 24 24" width="20" height="20" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
                  <rect x="9" y="3" width="6" height="12" rx="3" />
                  <path d="M5 11a7 7 0 0 0 14 0" />
                  <path d="M12 18v3" />
                </svg>
              </button>
            ) : (
              <>
                {/* Schedule-send sits to the left of Send when there's
                    actually something to send. Hidden in edit mode (you
                    can't schedule an edit) and while sending. */}
                {!editingMsg && canSendNow && (
                  <button
                    onClick={() => setScheduleOpen(true)}
                    title="Schedule send"
                    aria-label="Schedule send"
                    className="flex h-10 w-10 shrink-0 items-center justify-center rounded-full text-neutral-400 transition hover:bg-neutral-800 hover:text-neutral-200"
                  >
                    {/* Clock-with-tick — same glyph WA Business uses. */}
                    <svg viewBox="0 0 24 24" width="18" height="18" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
                      <circle cx="12" cy="12" r="9" />
                      <path d="M12 7v5l3 2" />
                    </svg>
                  </button>
                )}
                <button
                  onClick={send}
                  disabled={!canSendNow}
                  className="flex h-10 w-10 shrink-0 items-center justify-center rounded-full bg-emerald-600 text-neutral-950 transition hover:bg-emerald-500 disabled:cursor-not-allowed disabled:opacity-40"
                  title={editingMsg ? 'Save edit' : uploading ? 'Uploading…' : 'Send'}
                >
                  {sending ? '…' : editingMsg ? '✓' : '➤'}
                </button>
              </>
            )}
          </div>
        </>
      )}
      {scheduleOpen && (
        <ScheduleSendModal
          onClose={() => setScheduleOpen(false)}
          onPick={(when) => {
            void schedule(when)
          }}
        />
      )}
      {locationOpen && (
        <SendLocationModal
          jid={jid}
          onClose={() => setLocationOpen(false)}
          onSent={() => {
            // The bridge accepted the location message; the SSE round-trip
            // will deliver the real bubble. We don't echo a placeholder
            // here — the timeline already handles incoming-from-self
            // messages via the stream subscription.
          }}
        />
      )}
      {contactShareOpen && (
        <SendContactModal
          chatJID={jid}
          onClose={() => setContactShareOpen(false)}
          onSent={() => {
            // SSE round-trip delivers the real VCard bubble; same as
            // location share, no echo needed.
          }}
        />
      )}
      {pollOpen && (
        <PollComposer
          jid={jid}
          onClose={() => setPollOpen(false)}
          onSent={(messageID, question, options, maxSelections) => {
            // Echo a poll bubble immediately. The PollBubble inside it
            // re-fetches /api/v2/polls/{id} on mount; the bridge persists
            // the poll body synchronously during createPoll, so that
            // fetch returns the row we just wrote.
            const echoed: Message = {
              id: messageID,
              chat_jid: jid,
              sender: '',
              sender_name: '',
              push_name: '',
              content: '[poll] ' + question,
              timestamp: Math.floor(Date.now() / 1000),
              is_from_me: true,
              is_group: group,
              message_type: 'poll',
              poll_id: messageID,
            }
            void options
            void maxSelections
            onSent(echoed)
          }}
        />
      )}
    </div>
  )
}

// BlockedComposerBanner takes the composer's slot when the open DM is on
// the user's blocklist. Same shape and spacing as the composer so the
// thread doesn't visually jump when a block/unblock fires — just the
// affordance changes: read-only message + a single Unblock button.
//
// WA's exact pattern: the textarea disappears, the bar shrinks, and the
// only thing you can do from this chat is unblock. Tap Unblock → instant
// flip; the composer comes back the moment useBlocklist refetches.
// ScheduledPopover lists this chat's pending scheduled messages with a
// per-row Cancel + "Send now" action. Anchored under the header chip; uses
// a fixed-inset click-away catcher to dismiss when the user taps elsewhere.
//
// Each row shows the message body (truncated), media-attached marker, when
// it will fire (relative + absolute), and the two action buttons. Empty
// queue is impossible (we don't render the chip in that case), so no empty
// state.
function ScheduledPopover({
  jid,
  items,
  onClose,
}: {
  jid: string
  items: ScheduledMessage[]
  onClose: () => void
}) {
  const { cancel } = useScheduledMessages()
  const [busyId, setBusyId] = useState<string | null>(null)

  async function sendNow(m: ScheduledMessage) {
    if (busyId) return
    setBusyId(m.id)
    try {
      await api.send(m.jid, m.text, {
        mediaPath: m.media_path,
        mentionedJIDs: m.mentioned_jids,
      })
      cancel(m.id)
    } catch (e) {
      window.alert('Send failed: ' + (e instanceof Error ? e.message : 'unknown error'))
    } finally {
      setBusyId(null)
    }
  }

  return (
    <>
      {/* Click-away catcher — fires onClose if the user clicks outside the
          popover but doesn't intercept the popover's own clicks. */}
      <div
        onClick={onClose}
        className="fixed inset-0 z-30"
        aria-hidden="true"
      />
      <div className="absolute right-0 top-full z-40 mt-1 w-80 max-w-[92vw] overflow-hidden rounded-xl border border-neutral-700 bg-neutral-900 shadow-2xl shadow-black/60">
        <div className="border-b border-neutral-800 px-3 py-2 text-[10px] font-semibold uppercase tracking-wider text-neutral-500">
          Scheduled in this chat
        </div>
        <ul className="max-h-80 overflow-y-auto">
          {items.map((m) => {
            const when = new Date(m.scheduled_at * 1000)
            const inSec = m.scheduled_at - Math.floor(Date.now() / 1000)
            const rel = relativeWhen(inSec)
            const isBusy = busyId === m.id
            const preview = m.text || (m.media_path ? '[media]' : '(empty)')
            return (
              <li key={m.id} className="border-b border-neutral-900 last:border-b-0">
                <div className="px-3 py-2">
                  <div dir="auto" className="line-clamp-2 text-sm text-neutral-100">
                    {preview}
                    {m.media_path && (
                      <span className="ml-1 rounded bg-neutral-800 px-1 py-0.5 text-[10px] uppercase tracking-wider text-neutral-400">
                        media
                      </span>
                    )}
                  </div>
                  <div className="mt-0.5 flex items-baseline justify-between text-[11px] text-neutral-500">
                    <span>{fmtAbsoluteWhen(when)} · {rel}</span>
                  </div>
                  <div className="mt-1.5 flex justify-end gap-2">
                    <button
                      onClick={() => cancel(m.id)}
                      disabled={isBusy}
                      className="rounded border border-neutral-700 px-2 py-0.5 text-[11px] text-neutral-300 transition hover:bg-neutral-800 disabled:opacity-50"
                    >
                      Cancel
                    </button>
                    <button
                      onClick={() => void sendNow(m)}
                      disabled={isBusy}
                      className="rounded bg-emerald-600 px-2 py-0.5 text-[11px] font-medium text-white transition hover:bg-emerald-500 disabled:opacity-50"
                    >
                      {isBusy ? 'Sending…' : 'Send now'}
                    </button>
                  </div>
                </div>
              </li>
            )
          })}
        </ul>
        {void jid}
      </div>
    </>
  )
}

// relativeWhen — short "in 2h", "in 14m", "in 3d", "now" / "overdue" string
// for the popover. Negative values render as "overdue" so the user can see
// failed-retry entries even after their original time has passed.
function relativeWhen(sec: number): string {
  if (sec < 0) return 'overdue'
  if (sec < 60) return 'in <1m'
  if (sec < 3600) return `in ${Math.round(sec / 60)}m`
  if (sec < 86400) return `in ${Math.round(sec / 3600)}h`
  return `in ${Math.round(sec / 86400)}d`
}

// fmtAbsoluteWhen — the same shorthand the schedule modal uses for presets
// ("Today 18:42" / "Tomorrow 09:00" / "Wed 03 09:00"), used here for the
// popover's secondary line.
function fmtAbsoluteWhen(d: Date): string {
  const now = new Date()
  const sameDay = (a: Date, b: Date) =>
    a.getFullYear() === b.getFullYear() && a.getMonth() === b.getMonth() && a.getDate() === b.getDate()
  const tomorrow = new Date()
  tomorrow.setDate(now.getDate() + 1)
  const hh = d.getHours().toString().padStart(2, '0')
  const mm = d.getMinutes().toString().padStart(2, '0')
  const time = `${hh}:${mm}`
  if (sameDay(d, now)) return `Today ${time}`
  if (sameDay(d, tomorrow)) return `Tomorrow ${time}`
  return `${d.toLocaleDateString(undefined, { weekday: 'short', day: '2-digit', month: 'short' })} ${time}`
}

function BlockedComposerBanner({ jid, title }: { jid: string; title: string }) {
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')

  async function unblock() {
    if (busy) return
    setBusy(true)
    setError('')
    try {
      await api.blockContact(jid, 'unblock')
      // Same event ContactInfoModal dispatches — useBlocklist refetches and
      // MessageThread flips back to rendering the real composer.
      window.dispatchEvent(new CustomEvent('wa.blocklist-changed'))
    } catch (e) {
      setError(e instanceof Error ? e.message : 'Unblock failed')
    } finally {
      setBusy(false)
    }
  }

  return (
    <div className="border-t border-neutral-800 bg-neutral-900/60 px-4 py-3">
      <div className="flex items-center gap-3">
        <span aria-hidden="true" className="flex h-7 w-7 shrink-0 items-center justify-center rounded-full bg-red-500/15 text-red-300">
          {/* Slashed-circle "no entry" glyph — matches the WA blocked icon. */}
          <svg viewBox="0 0 24 24" width="14" height="14" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
            <circle cx="12" cy="12" r="9" />
            <path d="M5.6 5.6l12.8 12.8" />
          </svg>
        </span>
        <div className="min-w-0 flex-1">
          <div className="truncate text-sm text-neutral-200">
            You can't message <span dir="auto" className="font-medium">{title}</span>
          </div>
          <div className="truncate text-[11px] text-neutral-500">
            They're blocked. Unblock to send messages and see their presence again.
          </div>
        </div>
        <button
          onClick={unblock}
          disabled={busy}
          className="shrink-0 rounded-lg border border-neutral-700 px-3 py-1.5 text-xs font-medium text-neutral-200 transition hover:bg-neutral-800 disabled:opacity-50"
        >
          {busy ? 'Unblocking…' : 'Unblock'}
        </button>
      </div>
      {error && <div className="mt-2 text-[11px] text-red-300">{error}</div>}
    </div>
  )
}

// AttachmentPreview shows the staged file above the textarea so the user can
// confirm what they're about to send. Images and videos render as a small
// thumbnail; everything else shows a paperclip + filename + size, the same
// shorthand WA uses in its "send file" sheet.
function AttachmentPreview({
  file,
  previewURL,
  viewOnce,
  onToggleViewOnce,
  sendAsSticker,
  onToggleSticker,
  onClear,
}: {
  file: File
  previewURL: string
  /** When true the parent will send this attachment as WA view-once.
   *  Only meaningful for image / video / audio — the toggle hides itself
   *  for plain documents (WA doesn't support view-once on those). */
  viewOnce: boolean
  onToggleViewOnce: () => void
  /** When true the parent will send this attachment as a WA sticker
   *  instead of a plain image. Only meaningful for .webp — the toggle
   *  hides itself for everything else. */
  sendAsSticker: boolean
  onToggleSticker: () => void
  onClear: () => void
}) {
  const sizeStr =
    file.size < 1024
      ? `${file.size} B`
      : file.size < 1024 * 1024
        ? `${(file.size / 1024).toFixed(0)} KB`
        : `${(file.size / (1024 * 1024)).toFixed(1)} MB`
  const isImage = file.type.startsWith('image/')
  const isVideo = file.type.startsWith('video/')
  const isAudio = file.type.startsWith('audio/')
  const isWebp = file.type === 'image/webp'
  const viewOnceEligible = isImage || isVideo || isAudio
  return (
    <div className="mb-2 flex items-center gap-3 rounded-lg bg-neutral-900 p-2 text-xs">
      {isImage && previewURL ? (
        <img src={previewURL} alt="" className="h-14 w-14 rounded object-cover" />
      ) : isVideo && previewURL ? (
        <video src={previewURL} className="h-14 w-14 rounded object-cover" muted />
      ) : (
        <div className="flex h-14 w-14 items-center justify-center rounded bg-neutral-800 text-2xl">
          📄
        </div>
      )}
      <div className="min-w-0 flex-1">
        <div className="truncate text-neutral-200">{file.name || 'Attachment'}</div>
        <div className="text-neutral-500">{sizeStr}</div>
      </div>
      {/* Send-as-sticker toggle — eligible only for .webp (WA stickers
          are always WebP). Active state matches the sticker palette. */}
      {isWebp && (
        <button
          onClick={onToggleSticker}
          title={
            sendAsSticker
              ? 'Sending as sticker — tap to send as plain image'
              : 'Send as sticker — no compression, no caption framing'
          }
          aria-label="Toggle send-as-sticker"
          className={
            'flex h-7 w-7 shrink-0 items-center justify-center rounded-full transition ' +
            (sendAsSticker
              ? 'bg-violet-500/20 text-violet-300 hover:bg-violet-500/30'
              : 'text-neutral-500 hover:bg-neutral-800 hover:text-neutral-200')
          }
        >
          {/* Smiling-face / sticker glyph */}
          <svg viewBox="0 0 24 24" width="14" height="14" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
            <circle cx="12" cy="12" r="9" />
            <path d="M8 14s1.5 2 4 2 4-2 4-2" />
            <line x1="9" y1="9" x2="9.01" y2="9" />
            <line x1="15" y1="9" x2="15.01" y2="9" />
          </svg>
        </button>
      )}
      {/* View-once toggle — eligible for photo / video / voice only.
          Active state is rose so it visually matches the receive-side
          "🔥 View once" badge in MessageBubble. */}
      {viewOnceEligible && (
        <button
          onClick={onToggleViewOnce}
          title={
            viewOnce
              ? 'Sending as view-once — tap to make permanent'
              : 'Send as view-once — recipient can open it just once'
          }
          aria-label="Toggle view-once"
          className={
            'flex h-7 w-7 shrink-0 items-center justify-center rounded-full transition ' +
            (viewOnce
              ? 'bg-rose-500/20 text-rose-300 hover:bg-rose-500/30'
              : 'text-neutral-500 hover:bg-neutral-800 hover:text-neutral-200')
          }
        >
          <svg viewBox="0 0 24 24" width="14" height="14" fill="currentColor" aria-hidden="true">
            <path d="M13.5.67s.74 2.65.74 4.8c0 2.06-1.35 3.73-3.41 3.73-2.07 0-3.63-1.67-3.63-3.73l.03-.36C5.21 7.51 4 10.62 4 14a8 8 0 0 0 16 0c0-4.16-2-7.88-6.5-13.33z" />
          </svg>
        </button>
      )}
      <button
        onClick={onClear}
        title="Remove attachment"
        aria-label="Remove attachment"
        className="flex h-7 w-7 shrink-0 items-center justify-center rounded-full text-neutral-500 transition hover:bg-neutral-800 hover:text-neutral-200"
      >
        ✕
      </button>
    </div>
  )
}

// useDmPresence subscribes the bridge to presence updates for `jid` once,
// then polls the cached entry every few seconds while the chat is open.
// whatsmeow only pushes presence beacons after a subscribe call, so the
// first poll usually returns nothing — that's fine; the header just stays
// on the fallback (phone number) until the first update lands.
//
// Pass `null` to disable (groups, status, newsletters).
function useDmPresence(jid: string | null): PresenceEntry | null {
  const [entry, setEntry] = useState<PresenceEntry | null>(null)
  useEffect(() => {
    if (!jid) {
      setEntry(null)
      return
    }
    // Subscribe is fire-and-forget — failures (e.g. peer blocks presence)
    // are normal and shouldn't pollute the UI with errors.
    api.presenceSubscribe(jid).catch(() => {})
  }, [jid])
  // Polling is visibility-gated: a hidden window must not keep asking the
  // bridge for presence every 3 s.
  usePoll(
    async () => {
      if (!jid) return
      const p = await api.presenceGet(jid).catch(() => null)
      setEntry(p)
    },
    3000,
    [jid],
  )
  return entry
}

// formatPresence turns a PresenceEntry into the short string WA shows under
// the chat name: 'typing…', 'online', 'last seen today at 14:32', etc.
// Returns '' when there is nothing meaningful to show, so the caller can
// fall back to the phone number.
function formatPresence(p: PresenceEntry): string {
  const now = Math.floor(Date.now() / 1000)
  const age = now - (p.updated_at || 0)
  // Active typing — but only while the beacon is recent. The peer stops
  // sending 'composing' once they pause, so an old composing entry isn't
  // really 'still typing'. WA itself ages these out in ~10s.
  if (p.status === 'composing' && age < 10) return 'typing…'
  // Voice notes are their own state in WhatsApp, not a flavour of typing.
  if (p.status === 'recording' && age < 10) return 'recording audio…'
  // 'available' (online) is also a beacon — peers send periodic refreshes;
  // assume offline after ~90s of silence.
  if (p.status === 'available' && age < 90) return 'online'
  // Otherwise show last-seen if we have it. last_seen=0 means the peer hid
  // it via WA privacy — render nothing rather than a misleading 'never'.
  if (p.status === 'unavailable' && p.last_seen && p.last_seen > 0) {
    return 'last seen ' + formatLastSeen(p.last_seen)
  }
  return ''
}

// useGroupTyping polls /chats/{jid}/typing every 3 s for groups, returning
// the set of sender JIDs currently composing. The bridge's in-memory cache
// auto-expires entries after ~10s, so a stale list never lingers.
//
// Pass `null` to disable (used for DMs / status / newsletters).
function useGroupTyping(jid: string | null): string[] {
  const [typers, setTypers] = useState<string[]>([])
  useEffect(() => {
    if (!jid) {
      setTypers([])
      return
    }
  }, [jid])
  usePoll(
    async () => {
      if (!jid) return
      const list = await api.chatTyping(jid).catch(() => [] as string[])
      setTypers(list)
    },
    3000,
    [jid],
  )
  return typers
}

// formatGroupTyping turns the typer set into the WA-style header string,
// resolved through nameMap so we show display names rather than raw JIDs:
//
//   1 typer  → "Sarah is typing…"
//   2 typers → "Sarah and Aymen are typing…"
//   3+       → "Several people are typing…"  (matches official WA cap)
//
// Returns '' when nobody is typing, so the caller can fall back to "Group".
// formatMuteRemaining is the tiny label inside the header mute chip.
// "Muted" alone when there's no expiry (always-muted) or the timestamp has
// already passed; otherwise the short relative "Nh left" / "Nm left" /
// "Nd left" — same shorthand WA mobile uses.
function formatMuteRemaining(until?: number): string {
  if (!until || until === 0) return 'Muted'
  const now = Math.floor(Date.now() / 1000)
  const diff = until - now
  if (diff <= 0) return 'Muted'
  if (diff < 60) return 'Muted · <1m'
  if (diff < 3600) return `Muted · ${Math.round(diff / 60)}m left`
  if (diff < 86400) return `Muted · ${Math.round(diff / 3600)}h left`
  return `Muted · ${Math.round(diff / 86400)}d left`
}

// formatMuteTooltip is the longer hover-text on the same chip — spells out
// the absolute time the mute lifts, so a user who wants to know "exactly
// when does this come back" can hover and see it.
function formatMuteTooltip(until?: number): string {
  if (!until || until === 0) return 'Muted until you unmute manually — tap to open Info'
  const now = Math.floor(Date.now() / 1000)
  if (until <= now) return 'Mute has expired — tap to open Info'
  const d = new Date(until * 1000)
  const sameDay = (a: Date, b: Date) =>
    a.getFullYear() === b.getFullYear() && a.getMonth() === b.getMonth() && a.getDate() === b.getDate()
  const today = new Date()
  const hh = d.getHours().toString().padStart(2, '0')
  const mm = d.getMinutes().toString().padStart(2, '0')
  if (sameDay(d, today)) return `Muted until ${hh}:${mm} today — tap to open Info`
  return `Muted until ${d.toLocaleDateString(undefined, { day: 'numeric', month: 'short' })} ${hh}:${mm} — tap to open Info`
}

// formatDisappearing turns a disappearing-messages timer (seconds) into the
// short label the header chip and tooltips share. WA only allows three live
// values, so this is fast-path; anything else degrades to "Nd" so the chip
// still says something useful if the bridge ever expands the set.
function formatDisappearing(sec: number): string {
  if (sec === 86400) return '24h'
  if (sec === 604800) return '7d'
  if (sec === 7776000) return '90d'
  if (sec >= 86400) return `${Math.round(sec / 86400)}d`
  return `${Math.round(sec / 3600)}h`
}

function formatGroupTyping(jids: string[], nameMap: Map<string, string>): string {
  if (jids.length === 0) return ''
  // Resolve to first names (split on whitespace so "Mohammed Ali" → "Mohammed")
  const names = jids.map((j) => {
    const full = nameMap.get(j) || ''
    if (full) return full.split(/\s+/)[0]
    // Fall back to the bare phone digits, prefixed, so the header isn't blank.
    return '+' + (j.split('@')[0] || '').split(':')[0]
  })
  if (names.length === 1) return `${names[0]} is typing…`
  if (names.length === 2) return `${names[0]} and ${names[1]} are typing…`
  return 'Several people are typing…'
}

// formatLastSeen mirrors the WA format: 'today at 14:32', 'yesterday at
// 18:05', otherwise 'May 19 at 11:40' / 'Mar 3, 2025 at 09:15' for older.
function formatLastSeen(ts: number): string {
  const d = new Date(ts * 1000)
  const today = new Date()
  const yesterday = new Date()
  yesterday.setDate(today.getDate() - 1)
  const sameDay = (a: Date, b: Date) =>
    a.getFullYear() === b.getFullYear() && a.getMonth() === b.getMonth() && a.getDate() === b.getDate()
  const hh = d.getHours().toString().padStart(2, '0')
  const mm = d.getMinutes().toString().padStart(2, '0')
  const time = `${hh}:${mm}`
  if (sameDay(d, today)) return `today at ${time}`
  if (sameDay(d, yesterday)) return `yesterday at ${time}`
  const datePart = d.toLocaleDateString(undefined, {
    day: 'numeric',
    month: 'short',
    year: d.getFullYear() === today.getFullYear() ? undefined : 'numeric',
  })
  return `${datePart} at ${time}`
}

// exportChat takes the currently-loaded messages of a thread and ships
// them to the user as a plain-text download — same shape WA's "Export
// chat" produces: one line per message with [YYYY-MM-DD HH:MM] sender:
// text. Media bubbles render as "<sender>: 📷 Photo" / "🎤 Voice
// message" using the same shorthand the chat-list preview uses. Strictly
// what's loaded in the thread; "Load earlier" widens the export window.
function exportChat(
  title: string,
  jid: string,
  group: boolean,
  messages: Message[],
  nameMap: Map<string, string>,
): void {
  if (messages.length === 0) return
  const lines: string[] = []
  lines.push(`WhatsApp Chat — ${title}`)
  lines.push(`Exported ${new Date().toISOString()}`)
  lines.push('')
  for (const m of messages) {
    const ts = new Date(m.timestamp * 1000)
    const stamp = `${ts.getFullYear()}-${pad2(ts.getMonth() + 1)}-${pad2(ts.getDate())} ${pad2(ts.getHours())}:${pad2(ts.getMinutes())}`
    const sender = m.is_from_me
      ? 'You'
      : group
        ? senderTitle(m.sender, m.sender_name, m.push_name, nameMap)
        : title
    let body: string
    if (m.is_deleted) {
      body = '🚫 deleted message'
    } else if (m.media_type) {
      const word = mediaWord(m.media_type) || 'Media'
      body = m.media_caption ? `${word}: ${m.media_caption}` : word
    } else {
      body = m.content || ''
    }
    lines.push(`[${stamp}] ${sender}: ${body}`)
  }
  const text = lines.join('\n')
  const safeTitle = title.replace(/[^\p{L}\p{N}_-]+/gu, '_').slice(0, 80) || 'chat'
  const stamp = new Date().toISOString().slice(0, 10)
  const filename = `whatsapp-${safeTitle}-${stamp}.txt`
  const blob = new Blob([text], { type: 'text/plain;charset=utf-8' })
  const url = URL.createObjectURL(blob)
  const a = document.createElement('a')
  a.href = url
  a.download = filename
  document.body.appendChild(a)
  a.click()
  document.body.removeChild(a)
  // Defer revoke past the click handler so the browser has time to
  // start the download in slow / quirky environments.
  setTimeout(() => URL.revokeObjectURL(url), 1000)
  void jid // future enhancement could fetch a wider window via the API
}

// draftKey is the localStorage namespace for the Composer's per-chat draft
// persistence. Kept as a tiny helper so the prefix lives in one place and
// future cleanup (a "clear all drafts" action, a version bump, etc.) only
// has to touch this line.
function draftKey(jid: string): string {
  return `wa.draft.${jid}`
}

// EMOJI_SHORTCODES — Slack / Discord style auto-replace. Type `:fire:`
// → 🔥. Keep the map short and unambiguous; users who want the full
// picker go to the smiley button (cycle 8). Add to this list as users
// request — keys are matched case-insensitive, the closing colon
// gates the replace so a partial `:smi` doesn't fire mid-type.
const EMOJI_SHORTCODES: Record<string, string> = {
  smile: '😊', grin: '😄', joy: '😂', laughing: '😆', wink: '😉',
  heart: '❤️', hearts: '💕', broken_heart: '💔',
  thumbsup: '👍', '+1': '👍', thumbsdown: '👎', '-1': '👎',
  ok: '👌', wave: '👋', pray: '🙏', clap: '👏', muscle: '💪',
  fire: '🔥', tada: '🎉', eyes: '👀', check: '✅', cross: '❌',
  warn: '⚠️', warning: '⚠️', rocket: '🚀', thinking: '🤔',
  '100': '💯', star: '⭐', idea: '💡', sparkles: '✨', point_up: '☝️',
  sob: '😭', cry: '😢', smirk: '😏', shrug: '🤷', mind_blown: '🤯',
  party: '🥳', cool: '😎', sunglasses: '😎', sleep: '😴',
  shipit: '🚢', bug: '🐛', boom: '💥', sweat: '😅', salt: '🧂',
  coffee: '☕️', beer: '🍺', pizza: '🍕', cake: '🎂',
}

// applyEmojiShortcodes scans the text for `:word:` tokens that match the
// map and rewrites them in place. Returns the new text + the caret offset
// adjustment so the textarea's caret can be re-anchored where the user
// expects (just past the most-recent replacement). Returns null when
// nothing changed — caller skips the setState round-trip.
function applyEmojiShortcodes(
  text: string,
  caret: number,
): { next: string; caret: number } | null {
  if (!text.includes(':')) return null
  let out = ''
  let i = 0
  let newCaret = caret
  let changed = false
  const re = /:([+-]?\w+):/g
  let m: RegExpExecArray | null
  while ((m = re.exec(text)) !== null) {
    const key = m[1].toLowerCase()
    const emoji = EMOJI_SHORTCODES[key]
    if (!emoji) continue
    // Flush text up to the match.
    out += text.slice(i, m.index)
    out += emoji
    const removed = m[0].length
    const added = emoji.length
    // Adjust caret: if the original caret was past the end of this
    // match, shift it by the size delta. If it was inside, snap it to
    // just past the emoji (the natural place to continue typing).
    const matchEnd = m.index + removed
    if (caret >= matchEnd) {
      newCaret += added - removed
    } else if (caret > m.index) {
      newCaret = out.length
    }
    i = matchEnd
    changed = true
  }
  if (!changed) return null
  out += text.slice(i)
  return { next: out, caret: newCaret }
}

// guessMediaKind maps a browser File's MIME type to the same media_type the
// bridge stores — used to render an accurate local echo bubble before the
// SSE re-fetch lands.
function guessMediaKind(f: File): string {
  if (f.type.startsWith('image/')) return 'image'
  if (f.type.startsWith('video/')) return 'video'
  if (f.type.startsWith('audio/')) return 'audio'
  return 'document'
}

// ReplyQuote is the small chip the Composer renders above its textarea while a
// reply target is staged — mirrors the official WA "you're replying to X"
// preview: colored vertical stripe, sender name in their per-sender color, a
// single-line snippet of the quoted body, and an × to cancel.
// MentionPicker is the small autocomplete that floats above the textarea
// while the user is typing '@<query>' inside a group. Up/Down highlight,
// Enter/Tab pick, Esc cancels — all handled by the composer's onKeyDown.
// We just render the list and call onHover/onPick for mouse interaction.
function MentionPicker({
  participants,
  nameMap,
  highlighted,
  onPick,
  onHover,
}: {
  participants: GroupParticipant[]
  nameMap?: Map<string, string>
  highlighted: number
  onPick: (p: GroupParticipant) => void
  onHover: (i: number) => void
}) {
  return (
    <div className="absolute bottom-full left-0 right-0 z-30 mb-1 max-h-60 overflow-y-auto rounded-xl bg-neutral-900 shadow-lg ring-1 ring-neutral-800">
      {participants.map((p, i) => {
        // Label precedence matches the rest of the UI (chatTitle / senderTitle):
        // GroupParticipant.display_name first, then the contact name resolved
        // through nameMap (which buildNameMap stitches together from contacts
        // and groups), then the raw '+<phone>' fallback so we never show
        // just the JID.
        const name =
          p.display_name ||
          nameMap?.get(p.jid) ||
          ('+' + (p.phone || p.jid.split('@')[0] || ''))
        const phone = p.phone ? '+' + p.phone : ''
        const initial = (name.replace(/^\+/, '').trim()[0] || '?').toUpperCase()
        const active = i === highlighted
        return (
          <button
            key={p.jid}
            onMouseDown={(e) => { e.preventDefault(); onPick(p) }}
            onMouseEnter={() => onHover(i)}
            className={
              'flex w-full items-center gap-2 px-3 py-2 text-left transition ' +
              (active ? 'bg-emerald-500/15' : 'hover:bg-neutral-800')
            }
          >
            <div className="flex h-7 w-7 shrink-0 items-center justify-center rounded-full bg-neutral-700 text-xs font-semibold text-neutral-200">
              {initial}
            </div>
            <div className="min-w-0 flex-1">
              <div dir="auto" className="truncate text-sm text-neutral-100">
                {name}
              </div>
              {phone && phone !== name && (
                <div className="truncate text-[11px] text-neutral-500">{phone}</div>
              )}
            </div>
            {(p.is_admin || p.is_super_admin) && (
              <span className="shrink-0 text-[10px] uppercase tracking-wider text-emerald-300">
                {p.is_super_admin ? 'owner' : 'admin'}
              </span>
            )}
          </button>
        )
      })}
    </div>
  )
}

// DateJumpButton is the 📅 chip in the chat header that lets the user
// jump directly to a calendar date in the thread. Click → small popover
// with a native <input type=date> (no third-party datepicker, no library
// hit). Pick a date + Jump → onJump(yyyy-mm-dd) — MessageThread's
// jumpToDate finds the first message on or after that day in the loaded
// window and fires the existing scroll-and-flash. A "Not found" hint
// appears when the date is outside the loaded window so the user knows
// they need to "Load earlier" first.
// DateJumpInline is the date picker as it appears inside the overflow menu.
//
// It used to be a button that owned its own popover. Inside a menu that is one
// popover too many — and its outside-click handler fought the menu's, closing
// both. The menu now owns opening and closing; this is just the panel.
function DateJumpInline({ onJump }: { onJump: (yyyymmdd: string) => boolean }) {
  const inputRef = useRef<HTMLInputElement>(null)
  const [notFound, setNotFound] = useState(false)
  const [picked, setPicked] = useState('')

  useEffect(() => {
    requestAnimationFrame(() => inputRef.current?.focus())
  }, [])

  function tryJump() {
    if (!picked) return
    if (onJump(picked)) {
      setPicked('')
      setNotFound(false)
    } else {
      setNotFound(true)
    }
  }

  // Cap the picker at today — no point jumping to a future date.
  const today = new Date()
  const maxIso = `${today.getFullYear()}-${pad2(today.getMonth() + 1)}-${pad2(today.getDate())}`

  return (
    <div>
      <div className="mb-1 text-[10px] uppercase tracking-wider text-neutral-500">
        Jump to date
      </div>
      <div className="flex gap-1.5">
        <input
          ref={inputRef}
          type="date"
          max={maxIso}
          value={picked}
          onChange={(e) => {
            setPicked(e.target.value)
            setNotFound(false)
          }}
          onKeyDown={(e) => {
            if (e.key === 'Enter') {
              e.preventDefault()
              tryJump()
            }
          }}
          className="min-w-0 flex-1 rounded-md border border-neutral-800 bg-neutral-950 px-2 py-1.5 text-sm text-neutral-100 outline-none focus:border-neutral-600"
        />
        <button
          onClick={tryJump}
          disabled={!picked}
          className="shrink-0 rounded bg-emerald-600 px-2.5 text-[11px] font-medium text-neutral-950 transition hover:bg-emerald-500 disabled:cursor-not-allowed disabled:opacity-40"
        >
          Go
        </button>
      </div>
      {notFound && (
        <div className="mt-1.5 text-[11px] text-amber-300/90">
          No messages from that date in the loaded window — try "Load earlier" first.
        </div>
      )}
    </div>
  )
}

function pad2(n: number): string {
  return n < 10 ? '0' + n : String(n)
}

// SelectionBar sits between the chat header and the message thread while
// multi-select is on. Mirrors WA's top action bar: count, batch actions
// (Star/Unstar toggle, Delete-for-everyone, Forward), and a ✕ to cancel.
// Esc also cancels — installed here (not the thread) so the binding
// unmounts as soon as the user leaves select mode.
function SelectionBar({
  count,
  selectionAllStarred,
  selectionHasOwn,
  onCancel,
  onForward,
  onStar,
  onDelete,
}: {
  count: number
  selectionAllStarred: boolean
  selectionHasOwn: boolean
  onCancel: () => void
  onForward: () => void
  onStar: () => void
  onDelete: () => void
}) {
  useEffect(() => {
    function onKey(e: KeyboardEvent) {
      if (e.key === 'Escape') onCancel()
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [onCancel])
  return (
    <div className="flex items-center gap-2 border-b border-neutral-800 bg-emerald-500/10 px-4 py-2">
      <button
        onClick={onCancel}
        title="Cancel selection (Esc)"
        aria-label="Cancel selection"
        className="flex h-7 w-7 items-center justify-center rounded text-neutral-300 transition hover:bg-emerald-500/15 hover:text-neutral-100"
      >
        ✕
      </button>
      <div className="flex-1 text-sm font-medium text-emerald-200 tabular-nums">
        {count} selected
      </div>
      {/* Star / Unstar toggle — label flips when every selected message is
          already starred, matching WA's own behaviour. */}
      <button
        onClick={onStar}
        title={selectionAllStarred ? 'Unstar selected messages' : 'Star selected messages'}
        aria-label={selectionAllStarred ? 'Unstar selected messages' : 'Star selected messages'}
        className={
          'flex h-8 w-8 items-center justify-center rounded-lg transition ' +
          (selectionAllStarred
            ? 'bg-amber-500/20 text-amber-300 hover:bg-amber-500/30'
            : 'text-neutral-300 hover:bg-emerald-500/15 hover:text-neutral-100')
        }
      >
        <svg viewBox="0 0 24 24" width="15" height="15" fill={selectionAllStarred ? 'currentColor' : 'none'} stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
          <polygon points="12 2 15.09 8.26 22 9.27 17 14.14 18.18 21.02 12 17.77 5.82 21.02 7 14.14 2 9.27 8.91 8.26 12 2" />
        </svg>
      </button>
      {/* Delete is only enabled when at least one selected message is yours
          and not already deleted — revoke (delete-for-everyone) doesn't
          work on others' messages, same constraint WA shows. */}
      <button
        onClick={onDelete}
        disabled={!selectionHasOwn}
        title={selectionHasOwn ? 'Delete selected messages for everyone' : 'Only your own messages can be deleted for everyone'}
        aria-label="Delete selected messages"
        className="flex h-8 w-8 items-center justify-center rounded-lg text-neutral-300 transition hover:bg-red-500/20 hover:text-red-300 disabled:cursor-not-allowed disabled:opacity-40 disabled:hover:bg-transparent disabled:hover:text-neutral-300"
      >
        <svg viewBox="0 0 24 24" width="15" height="15" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
          <polyline points="3 6 5 6 21 6" />
          <path d="M19 6v14a2 2 0 0 1-2 2H7a2 2 0 0 1-2-2V6m3 0V4a2 2 0 0 1 2-2h4a2 2 0 0 1 2 2v2" />
        </svg>
      </button>
      <button
        onClick={onForward}
        title="Forward selected messages"
        aria-label="Forward selected messages"
        className="flex items-center gap-1.5 rounded-lg bg-emerald-600 px-3 py-1.5 text-xs font-medium text-neutral-950 transition hover:bg-emerald-500"
      >
        <svg viewBox="0 0 24 24" width="14" height="14" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
          <polyline points="15 17 20 12 15 7" />
          <path d="M4 18v-2a4 4 0 0 1 4-4h12" />
        </svg>
        Forward
      </button>
    </div>
  )
}

// SearchBar is the slim find-in-chat strip that drops in between the chat
// header and the message list when the user clicks the magnifying glass.
// Mirrors the keyboard ergonomics of WA's own search bar: typing filters
// matches, Enter or ↓ advances, Shift+Enter or ↑ steps back, Esc closes.
// The "X / Y" counter goes faint while there are no matches so the user
// can see at a glance that they've typed past anything in the loaded
// window (use "Load earlier messages" to widen the haystack).
function SearchBar({
  query,
  onQueryChange,
  matchCount,
  activeIdx,
  onPrev,
  onNext,
  onClose,
}: {
  query: string
  onQueryChange: (q: string) => void
  matchCount: number
  activeIdx: number
  onPrev: () => void
  onNext: () => void
  onClose: () => void
}) {
  const ref = useRef<HTMLInputElement>(null)
  useEffect(() => {
    ref.current?.focus()
  }, [])
  const hasHits = matchCount > 0
  const positionLabel = hasHits ? `${activeIdx + 1} / ${matchCount}` : query ? '0 / 0' : ''
  return (
    <div className="flex items-center gap-2 border-b border-neutral-800 bg-neutral-950 px-4 py-2">
      <svg viewBox="0 0 24 24" width="14" height="14" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" className="text-neutral-500" aria-hidden="true">
        <circle cx="11" cy="11" r="7" />
        <path d="m21 21-4.3-4.3" />
      </svg>
      <input
        ref={ref}
        value={query}
        onChange={(e) => onQueryChange(e.target.value)}
        onKeyDown={(e) => {
          if (e.key === 'Escape') { e.preventDefault(); onClose(); return }
          if (e.key === 'Enter') {
            e.preventDefault()
            e.shiftKey ? onPrev() : onNext()
            return
          }
          if (e.key === 'ArrowDown') { e.preventDefault(); onNext(); return }
          if (e.key === 'ArrowUp')   { e.preventDefault(); onPrev(); return }
        }}
        placeholder="Search in chat…"
        className="flex-1 bg-transparent text-sm outline-none placeholder:text-neutral-600"
      />
      {positionLabel && (
        <span
          className={
            'shrink-0 text-[11px] tabular-nums ' +
            (hasHits ? 'text-neutral-400' : 'text-red-400/80')
          }
        >
          {positionLabel}
        </span>
      )}
      <button
        onClick={onPrev}
        disabled={!hasHits}
        title="Previous match (Shift+Enter)"
        aria-label="Previous match"
        className="flex h-7 w-7 items-center justify-center rounded text-neutral-400 transition hover:bg-neutral-800 hover:text-neutral-200 disabled:cursor-not-allowed disabled:opacity-40"
      >
        <svg viewBox="0 0 24 24" width="14" height="14" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
          <polyline points="18 15 12 9 6 15" />
        </svg>
      </button>
      <button
        onClick={onNext}
        disabled={!hasHits}
        title="Next match (Enter)"
        aria-label="Next match"
        className="flex h-7 w-7 items-center justify-center rounded text-neutral-400 transition hover:bg-neutral-800 hover:text-neutral-200 disabled:cursor-not-allowed disabled:opacity-40"
      >
        <svg viewBox="0 0 24 24" width="14" height="14" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
          <polyline points="6 9 12 15 18 9" />
        </svg>
      </button>
      <button
        onClick={onClose}
        title="Close search (Esc)"
        aria-label="Close search"
        className="flex h-7 w-7 items-center justify-center rounded text-neutral-500 transition hover:bg-neutral-800 hover:text-neutral-200"
      >
        ✕
      </button>
    </div>
  )
}

// RecordingBar takes over the composer footer while a voice note is being
// recorded. Mirrors WhatsApp's recording UX in a desktop-friendly form: a
// pulsing red dot, a mm:ss timer that ticks every second, a live waveform
// of the mic input, a ✕ to discard and a green ➤ to stop + send. Press
// Esc anywhere to discard, matching the rest of the composer's
// cancel-with-escape muscle memory.
function RecordingBar({
  seconds,
  uploading,
  stream,
  onCancel,
  onSend,
}: {
  seconds: number
  uploading: boolean
  /** Live MediaStream from the recorder — drives the waveform. Null while
   *  the recorder is briefly starting up; canvas just stays empty then. */
  stream: MediaStream | null
  onCancel: () => void
  onSend: () => void
}) {
  // Esc to discard — installed only while the bar is mounted, so it doesn't
  // collide with the other Esc handlers (reply, edit) when they're inactive.
  useEffect(() => {
    function onKey(e: KeyboardEvent) {
      if (e.key === 'Escape') onCancel()
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [onCancel])
  const mm = Math.floor(seconds / 60).toString().padStart(1, '0')
  const ss = (seconds % 60).toString().padStart(2, '0')
  return (
    <div className="flex items-center gap-3 rounded-2xl bg-neutral-900 px-3 py-2">
      <button
        onClick={onCancel}
        title="Discard (Esc)"
        aria-label="Discard recording"
        className="flex h-10 w-10 shrink-0 items-center justify-center rounded-full text-neutral-400 transition hover:bg-neutral-800 hover:text-red-300"
      >
        <svg viewBox="0 0 24 24" width="18" height="18" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
          <polyline points="3 6 5 6 21 6" />
          <path d="M19 6v14a2 2 0 0 1-2 2H7a2 2 0 0 1-2-2V6m3 0V4a2 2 0 0 1 2-2h4a2 2 0 0 1 2 2v2" />
        </svg>
      </button>
      <div className="flex flex-1 items-center gap-3 text-sm text-neutral-200">
        {/* Pulsing red dot — same affordance WA uses to say "live mic". */}
        <span className="relative inline-flex h-3 w-3 shrink-0">
          <span className="absolute inline-flex h-full w-full animate-ping rounded-full bg-red-500 opacity-60" />
          <span className="relative inline-flex h-3 w-3 rounded-full bg-red-500" />
        </span>
        <span className="shrink-0 font-mono tabular-nums">
          {mm}:{ss}
        </span>
        {uploading ? (
          <span className="text-xs text-neutral-500">Sending…</span>
        ) : (
          <RecordingWaveform stream={stream} />
        )}
      </div>
      <button
        onClick={onSend}
        disabled={uploading}
        title="Send voice message"
        aria-label="Send voice message"
        className="flex h-10 w-10 shrink-0 items-center justify-center rounded-full bg-emerald-600 text-neutral-950 transition hover:bg-emerald-500 disabled:cursor-not-allowed disabled:opacity-40"
      >
        {uploading ? '…' : '➤'}
      </button>
    </div>
  )
}

// RecordingWaveform draws a live frequency-bar visualisation of the mic
// stream — the WA recording UX cue. Uses the Web Audio API's AnalyserNode
// on the MediaStream and renders 32 bars per frame onto a canvas. The
// canvas auto-resizes to fit its flex slot (devicePixelRatio aware so it
// stays sharp on retina). Bars are red to match the recording state's
// colour language; idle / silent input collapses to a thin baseline so
// the user knows the mic is live even before they speak.
function RecordingWaveform({ stream }: { stream: MediaStream | null }) {
  const canvasRef = useRef<HTMLCanvasElement>(null)
  useEffect(() => {
    if (!stream || !canvasRef.current) return
    // Some browsers prefix AudioContext; the spread keeps strict-mode happy.
    const AC: typeof AudioContext =
      window.AudioContext ||
      (window as unknown as { webkitAudioContext: typeof AudioContext }).webkitAudioContext
    const ac = new AC()
    const source = ac.createMediaStreamSource(stream)
    const analyser = ac.createAnalyser()
    analyser.fftSize = 64
    analyser.smoothingTimeConstant = 0.6
    source.connect(analyser)
    const data = new Uint8Array(analyser.frequencyBinCount) // 32 bins
    const canvas = canvasRef.current
    const ctx = canvas.getContext('2d')
    if (!ctx) return
    let raf = 0
    function draw() {
      analyser.getByteFrequencyData(data)
      const dpr = window.devicePixelRatio || 1
      const w = canvas.clientWidth
      const h = canvas.clientHeight
      if (canvas.width !== Math.floor(w * dpr) || canvas.height !== Math.floor(h * dpr)) {
        canvas.width = Math.floor(w * dpr)
        canvas.height = Math.floor(h * dpr)
      }
      ctx!.setTransform(dpr, 0, 0, dpr, 0, 0)
      ctx!.clearRect(0, 0, w, h)
      const bars = data.length
      const gap = 2
      const barW = Math.max(1, (w - gap * (bars - 1)) / bars)
      ctx!.fillStyle = 'rgba(248, 113, 113, 0.85)'
      for (let i = 0; i < bars; i++) {
        const v = data[i] / 255
        const bh = Math.max(2, v * h * 0.9)
        const x = i * (barW + gap)
        const y = (h - bh) / 2
        ctx!.fillRect(x, y, barW, bh)
      }
      raf = requestAnimationFrame(draw)
    }
    draw()
    return () => {
      cancelAnimationFrame(raf)
      // close() is async on some browsers but we don't need its promise.
      try { ac.close() } catch {}
    }
  }, [stream])
  return <canvas ref={canvasRef} className="h-6 flex-1" aria-hidden="true" />
}

// SkeletonThread is what we paint while the first /messages fetch is in
// flight — gives the user something that looks like the chat will look,
// instead of a stark "Loading…" line. WA Web does the same. Six fake
// rows alternating in/out with varying widths so the eye reads them as
// a real conversation instead of identical placeholders. Pulse from
// Tailwind's animate-pulse so we don't ship a custom keyframe.
function SkeletonThread() {
  // Right side = "mine" (emerald), left = "theirs" (neutral) — same
  // alignment + tint the real bubbles use.
  const rows: Array<{ mine: boolean; widthPct: number }> = [
    { mine: false, widthPct: 56 },
    { mine: false, widthPct: 42 },
    { mine: true,  widthPct: 38 },
    { mine: false, widthPct: 64 },
    { mine: true,  widthPct: 50 },
    { mine: false, widthPct: 30 },
  ]
  return (
    <div className="flex animate-pulse flex-col gap-2 py-2">
      {rows.map((r, i) => (
        <div key={i} className={'flex ' + (r.mine ? 'justify-end' : 'justify-start')}>
          <div
            className={
              'h-9 rounded-2xl ' +
              (r.mine ? 'bg-emerald-700/30' : 'bg-neutral-800')
            }
            style={{ width: r.widthPct + '%' }}
          />
        </div>
      ))}
    </div>
  )
}

// ScrollToBottomFab is the small floating ↓ button WhatsApp pops at the
// bottom-right of a chat thread once you scroll up out of the live view.
// Tap it to smooth-scroll back to the newest message. When new incoming
// messages have arrived while you were reading history we stack a small
// emerald badge on top with the count — same shorthand as official WA's
// "↓ 3" pill. 99+ caps the badge so it never breaks the circle.
function ScrollToBottomFab({
  unread,
  onClick,
}: {
  unread: number
  onClick: () => void
}) {
  return (
    <button
      onClick={onClick}
      title="Scroll to bottom"
      aria-label="Scroll to bottom"
      className="absolute bottom-4 right-4 z-20 flex h-10 w-10 items-center justify-center rounded-full bg-neutral-800 text-neutral-200 shadow-lg ring-1 ring-neutral-700 transition hover:bg-neutral-700"
    >
      <svg
        viewBox="0 0 24 24"
        width="18"
        height="18"
        fill="none"
        stroke="currentColor"
        strokeWidth="2"
        strokeLinecap="round"
        strokeLinejoin="round"
        aria-hidden="true"
      >
        <polyline points="6 9 12 15 18 9" />
      </svg>
      {unread > 0 && (
        <span className="absolute -right-1 -top-1 flex h-5 min-w-[20px] items-center justify-center rounded-full bg-emerald-500 px-1 text-[10px] font-semibold tabular-nums text-neutral-950">
          {unread > 99 ? '99+' : unread}
        </span>
      )}
    </button>
  )
}

// EditingChip is the slim banner the Composer shows above the textarea while
// the user is editing one of their own messages. Sits in the same slot the
// ReplyQuote uses for a fresh reply — at most one of the two is visible at a
// time, mirroring official WA's mutually-exclusive edit / reply UX.
function EditingChip({ onClear }: { onClear: () => void }) {
  return (
    <div
      className="mb-2 flex items-center gap-2 rounded-lg bg-neutral-900 py-1.5 pr-2 text-xs"
      style={{ borderInlineStart: `3px solid #06cf9c`, paddingInlineStart: '10px' }}
    >
      <svg
        viewBox="0 0 24 24"
        width="14"
        height="14"
        fill="none"
        stroke="#06cf9c"
        strokeWidth="2"
        strokeLinecap="round"
        strokeLinejoin="round"
        aria-hidden="true"
      >
        <path d="M12 20h9" />
        <path d="M16.5 3.5a2.121 2.121 0 0 1 3 3L7 19l-4 1 1-4 12.5-12.5z" />
      </svg>
      <div className="flex-1">
        <div className="text-[11px] font-semibold text-emerald-300">Editing message</div>
        <div className="text-neutral-500">Press Esc to cancel · Enter to save</div>
      </div>
      <button
        onClick={onClear}
        title="Cancel edit (Esc)"
        aria-label="Cancel edit"
        className="-mr-1 mt-0.5 flex h-5 w-5 shrink-0 items-center justify-center rounded-full text-neutral-500 transition hover:bg-neutral-800 hover:text-neutral-200"
      >
        ✕
      </button>
    </div>
  )
}

function ReplyQuote({
  msg,
  nameMap,
  onClear,
}: {
  msg: Message
  nameMap: Map<string, string>
  onClear: () => void
}) {
  const youSent = msg.is_from_me
  const senderLabel = youSent
    ? 'You'
    : senderTitle(msg.sender, msg.sender_name, msg.push_name, nameMap)
  const color = youSent ? '#06cf9c' : senderColor(msg.sender)
  const snippet =
    msg.content || msg.media_caption || mediaWord(msg.media_type) || 'Message'
  return (
    <div
      className="mb-2 flex items-start gap-2 rounded-lg bg-neutral-900 py-1.5 pr-2 text-xs"
      style={{ borderInlineStart: `3px solid ${color}`, paddingInlineStart: '10px' }}
    >
      <div className="min-w-0 flex-1">
        <div className="text-[11px] font-semibold" style={{ color }}>
          {senderLabel}
        </div>
        <div dir="auto" className="line-clamp-1 text-neutral-300">
          {snippet}
        </div>
      </div>
      <button
        onClick={onClear}
        title="Cancel reply (Esc)"
        aria-label="Cancel reply"
        className="-mr-1 mt-0.5 flex h-5 w-5 shrink-0 items-center justify-center rounded-full text-neutral-500 transition hover:bg-neutral-800 hover:text-neutral-200"
      >
        ✕
      </button>
    </div>
  )
}

// mediaWord turns a media type into a one-word stand-in for the chip / echo
// when the original message has no text body — same shorthand the chat-list
// preview already uses.
function mediaWord(t?: string): string {
  switch (t) {
    case 'image': return '📷 Photo'
    case 'video': return '🎥 Video'
    case 'voice_note': return '🎤 Voice message'
    case 'audio': return '🎵 Audio'
    case 'document': return '📄 Document'
    case 'sticker': return '🌟 Sticker'
    default: return ''
  }
}

// Timeline renders bubbles with day separators between different dates.
function Timeline({
  messages,
  events,
  calls,
  group,
  nameMap,
  mentionIndex,
  onOpenTask,
  onTasksChanged,
  onOpenChat,
  onReply,
  onReact,
  onForward,
  onStar,
  onEdit,
  onInfo,
  onCopy,
  onOpenImage,
  onJumpToMessage,
  selfDigits,
  highlightId,
  unreadDivider,
  highlightQuery,
  selectMode,
  selectedIds,
  onToggleSelect,
  adminJids,
  onPin,
  pinnedIds,
}: {
  messages: Message[]
  /** Protocol-level events scoped to this chat — disappearing-timer
   *  changes etc. Rendered as centered grey/amber system pills in their
   *  timestamp position alongside regular bubbles. */
  events?: ChatEvent[]
  /** Voice / video call events for this chat — rendered as inline
   *  "📞 Voice call · 14:32" pills the same way WA mobile folds calls
   *  into the chat thread. Multiple events_log rows for the same call_id
   *  collapse to a single pill. */
  calls?: CallEvent[]
  group: boolean
  nameMap: Map<string, string>
  mentionIndex: Map<string, MentionEntry>
  onOpenTask: (id: number) => void
  onTasksChanged: () => void
  onOpenChat?: (jid: string, draft?: string) => void
  onReply?: (msg: Message) => void
  onReact?: (msg: Message, emoji: string) => void
  onForward?: (msg: Message) => void
  onStar?: (msg: Message, starred: boolean) => void
  onEdit?: (msg: Message) => void
  /** Open the Message Info overlay for one of your own messages — shows
   *  per-recipient delivered / read timestamps. Only wired for mine. */
  onInfo?: (msg: Message) => void
  /** Copy the bubble's text body to the clipboard. Suppressed for empty
   *  / deleted rows by the canCopy gate in MessageBubble. */
  onCopy?: (msg: Message) => void
  onOpenImage?: (msg: Message) => void
  /** Click handler for the quoted-reply preview chip — jumps to + flashes
   *  the original message. No-ops silently if the target isn't loaded. */
  onJumpToMessage?: (id: string) => void
  selfDigits?: Set<string>
  /** Message ID of the current search match — gets an emerald ring around
   *  its bubble + is the scrollIntoView target driven from MessageThread. */
  highlightId?: string
  /** When set, render a "N unread messages" divider just before the row
   *  with id = beforeId. Snapshotted at chat-open so the line stays put. */
  unreadDivider?: { beforeId: string; count: number } | null
  /** Forwarded to each bubble's RichText: wraps in-bubble matches of this
   *  string with an amber <mark> so search hits are visible inside the
   *  bubble, not just by a ring around it. Empty / undefined = no-op. */
  highlightQuery?: string
  /** Multi-select state. selectMode = true when the user has at least one
   *  bubble selected (drives the checkbox overlay + click-to-toggle on
   *  every bubble row). onToggleSelect adds/removes from the set. */
  selectMode?: boolean
  selectedIds?: Set<string>
  onToggleSelect?: (id: string) => void
  /** Sender JIDs (in any of the wire forms) that hold group admin /
   *  owner privileges. The bubble paints a small "admin" pill next to
   *  the colored sender name when its sender is in this set. */
  adminJids?: Set<string> | null
  /** Pin / unpin a message (WhatsApp "Pin message"). pinnedIds marks which
   *  message ids are currently pinned so the bubble shows the filled state. */
  onPin?: (msg: Message) => void
  pinnedIds?: Set<string>
}) {
  // Same-sender bursts cluster together: a new day, a new sender, or a >60s
  // gap from the previous message ends one cluster and starts another. WA does
  // exactly this — sender label only on the first bubble of the cluster, and
  // a tighter vertical gap between bubbles inside it.
  const CLUSTER_GAP_S = 60

  // Coalesce raw call-event rows into one logical "call" per call_id —
  // WA emits offer / accept / terminate as separate rows, but the UI only
  // wants a single pill summarising what happened. We keep the *earliest*
  // row's timestamp (the offer / ring time) and pick the most useful
  // event_type seen across the bundle (missed > rejected > accepted >
  // anything else) so the label matches the user's experience.
  type CoalescedCall = {
    call_id: string
    ts: number
    event_type: string
    is_video: boolean
  }
  const coalesced: CoalescedCall[] = (() => {
    const acc = new Map<string, CoalescedCall>()
    const priority = (t: string) =>
      t === 'missed' ? 4
      : t === 'terminate-by-caller' ? 3
      : t === 'reject' ? 3
      : t === 'accept' ? 2
      : 1
    for (const c of calls || []) {
      const prev = acc.get(c.call_id)
      const dataLower = (c.data || '').toLowerCase()
      const isVideo = /video/.test(dataLower)
      if (!prev) {
        acc.set(c.call_id, {
          call_id: c.call_id,
          ts: c.timestamp,
          event_type: c.event_type,
          is_video: isVideo,
        })
      } else {
        if (c.timestamp < prev.ts) prev.ts = c.timestamp
        if (priority(c.event_type) > priority(prev.event_type)) {
          prev.event_type = c.event_type
        }
        if (isVideo) prev.is_video = true
      }
    }
    return [...acc.values()].sort((a, b) => a.ts - b.ts)
  })()

  // Merge messages + protocol events + calls into one chronological stream
  // so the system pills land between bubbles at the right position. Cluster
  // logic resets on each system row too — a "disappearing was changed"
  // interrupts the run of bubbles even when it's from the same sender as
  // before.
  type Row =
    | { kind: 'msg'; msg: Message; firstInGroup: boolean; ts: number }
    | { kind: 'event'; event: ChatEvent; ts: number }
    | { kind: 'call'; call: CoalescedCall; ts: number }
  const merged: Row[] = []
  // Multi-way merge by timestamp.
  const msgIter = messages.slice()
  const evIter = (events || []).slice().sort((a, b) => a.timestamp - b.timestamp)
  const callIter = coalesced
  let mi = 0
  let ei = 0
  let ci = 0
  while (mi < msgIter.length || ei < evIter.length || ci < callIter.length) {
    const m = msgIter[mi]
    const e = evIter[ei]
    const c = callIter[ci]
    // Pick whichever stream has the smallest timestamp still available.
    const ts = Math.min(
      m ? m.timestamp : Infinity,
      e ? e.timestamp : Infinity,
      c ? c.ts : Infinity,
    )
    if (m && m.timestamp === ts) {
      merged.push({ kind: 'msg', msg: m, firstInGroup: false, ts: m.timestamp })
      mi++
    } else if (e && e.timestamp === ts) {
      merged.push({ kind: 'event', event: e, ts: e.timestamp })
      ei++
    } else if (c) {
      merged.push({ kind: 'call', call: c, ts: c.ts })
      ci++
    }
  }

  // Group by dayLabel, preserving order. Cluster logic (firstInGroup) is
  // computed per-day so the first row of each section is always firstInGroup
  // — matches the old reset-on-day-break behaviour. Each group becomes its
  // own <section> below so the day pill at the top can stick (WA's drifting
  // date header).
  const groups: { day: string; rows: Row[] }[] = []
  {
    let cur: { day: string; rows: Row[] } | null = null
    let lastKey = ''
    let lastTs = 0
    for (const row of merged) {
      const day = dayLabel(row.ts)
      if (!cur || cur.day !== day) {
        cur = { day, rows: [] }
        groups.push(cur)
        lastKey = ''
        lastTs = 0
      }
      if (row.kind === 'msg') {
        const senderKey = row.msg.is_from_me ? '__me__' : row.msg.sender
        const firstInGroup = senderKey !== lastKey || row.msg.timestamp - lastTs > CLUSTER_GAP_S
        lastKey = senderKey
        lastTs = row.msg.timestamp
        cur.rows.push({ kind: 'msg', msg: row.msg, firstInGroup, ts: row.ts })
      } else {
        // Event + call rows interrupt the cluster — reset so the next
        // bubble becomes firstInGroup again. Mirrors WA's visual break.
        lastKey = ''
        lastTs = 0
        cur.rows.push(row)
      }
    }
  }

  return (
    <div className="flex flex-col">
      {groups.map(({ day, rows }) => (
        <section key={day}>
          {/* Sticky day pill — anchors to the top of this section in the
              scroll container, so as the user scrolls the date drifts:
              the current day stays at the top of the viewport until the
              next day's section pushes it out. WA's exact behaviour.
              pointer-events-none so it never steals clicks from bubbles
              passing under it. */}
          <div className="pointer-events-none sticky top-0 z-10 my-3 flex justify-center">
            <span className="rounded-full bg-neutral-800/95 px-3 py-1 text-[11px] text-neutral-400 shadow shadow-black/40 backdrop-blur-sm">
              {day}
            </span>
          </div>
          {rows.map((row, i) => {
            if (row.kind === 'event') {
              // System pill — centered grey/amber line that interrupts the
              // bubble stream. Today only ephemeral_setting is rendered;
              // unknown event_types degrade to a neutral fallback so they
              // never crash the timeline even when the bridge gains new
              // ones the client hasn't taught itself about yet.
              return (
                <SystemPill
                  key={'ev:' + row.event.id}
                  event={row.event}
                  nameMap={nameMap}
                />
              )
            }
            if (row.kind === 'call') {
              return <CallPill key={'call:' + row.call.call_id} call={row.call} />
            }
            const m = row.msg
            const firstInGroup = row.firstInGroup
            return (
            <div key={m.id + m.timestamp} data-msg-id={m.id}>
              {unreadDivider && unreadDivider.beforeId === m.id && (
                // Horizontal "N unread messages" line, drawn just before the
                // first unread incoming message. Emerald so it pops against
                // the neutral thread without competing with day separators.
                // data-unread-divider lets the thread's layout-effect find
                // it for the once-per-chat-open auto-scroll.
                <div
                  data-unread-divider="true"
                  className="my-3 flex items-center gap-3 text-[11px] font-medium text-emerald-300/80"
                >
                  <div className="h-px flex-1 bg-emerald-500/30" />
                  <span className="uppercase tracking-wider">
                    {unreadDivider.count} unread {unreadDivider.count === 1 ? 'message' : 'messages'}
                  </span>
                  <div className="h-px flex-1 bg-emerald-500/30" />
                </div>
              )}
              <div
                className={
                  // First row in the day section gets no top margin — the
                  // sticky pill above already provides the gap. Subsequent
                  // rows follow the cluster rule: firstInGroup → mt-2,
                  // continuation → tighter mt-0.5.
                  (i === 0 ? '' : firstInGroup ? 'mt-2' : 'mt-0.5') +
                  ' ' +
                  (selectMode ? 'relative cursor-pointer rounded-md' : '') +
                  ' ' +
                  (selectMode && selectedIds?.has(m.id)
                    ? 'bg-emerald-500/10 ring-1 ring-emerald-500/40'
                    : '')
                }
                onClick={selectMode && onToggleSelect ? () => onToggleSelect(m.id) : undefined}
              >
                <MessageBubble
                  msg={m}
                  group={group}
                  nameMap={nameMap}
                  mentionIndex={mentionIndex}
                  onOpenTask={onOpenTask}
                  onTasksChanged={onTasksChanged}
                  onOpenChat={onOpenChat}
                  // Suppress per-bubble actions while in select mode — the
                  // whole row becomes a toggle target instead, and the
                  // SelectionBar owns the batch actions.
                  onReply={selectMode ? undefined : onReply}
                  onReact={selectMode ? undefined : onReact}
                  onForward={selectMode ? undefined : onForward}
                  onStar={selectMode ? undefined : onStar}
                  onEdit={selectMode ? undefined : onEdit}
                  onInfo={selectMode ? undefined : onInfo}
                  onSelect={selectMode || !onToggleSelect ? undefined : (msg) => onToggleSelect(msg.id)}
                  onCopy={selectMode ? undefined : onCopy}
                  onOpenImage={selectMode ? undefined : onOpenImage}
                  onJumpToMessage={selectMode ? undefined : onJumpToMessage}
                  selfDigits={selfDigits}
                  firstInGroup={firstInGroup}
                  highlighted={highlightId === m.id}
                  highlightQuery={highlightQuery}
                  senderIsAdmin={!!adminJids?.has(m.sender)}
                  onPin={selectMode ? undefined : onPin}
                  isPinned={!!pinnedIds?.has(m.id)}
                />
                {selectMode && (
                  <div
                    aria-hidden="true"
                    className={
                      'pointer-events-none absolute inset-y-0 flex items-center px-2 ' +
                      (m.is_from_me ? 'right-0' : 'left-0')
                    }
                  >
                    <span
                      className={
                        'flex h-5 w-5 items-center justify-center rounded-full border text-[10px] transition ' +
                        (selectedIds?.has(m.id)
                          ? 'border-emerald-500 bg-emerald-500 text-neutral-950'
                          : 'border-neutral-600 bg-neutral-900/70 text-transparent')
                      }
                    >
                      ✓
                    </span>
                  </div>
                )}
              </div>
            </div>
            )
          })}
        </section>
      ))}
    </div>
  )
}

// CallPill renders one coalesced call (offer/accept/terminate all collapsed
// to a single row) as the inline "📞 Voice call · 14:32" pill WA mobile
// folds into the chat thread. Colour tone reflects the outcome:
//   missed / reject → red-ish (you should notice it)
//   accept          → emerald (it actually connected)
//   anything else   → neutral
//
// The icon flips between phone (voice) and camera (video) based on the
// coalesced is_video flag.
function CallPill({
  call,
}: {
  call: { call_id: string; ts: number; event_type: string; is_video: boolean }
}) {
  const isMissed = call.event_type === 'missed'
  const isRejected = call.event_type === 'reject'
  const isAccepted = call.event_type === 'accept'
  const kind = call.is_video ? 'Video call' : 'Voice call'
  let label = kind
  if (isMissed) label = `Missed ${kind.toLowerCase()}`
  else if (isRejected) label = `Declined ${kind.toLowerCase()}`
  else if (isAccepted) label = kind // "accept" alone means the call went through
  const d = new Date(call.ts * 1000)
  const hh = d.getHours().toString().padStart(2, '0')
  const mm = d.getMinutes().toString().padStart(2, '0')
  const palette =
    isMissed || isRejected
      ? 'bg-red-500/10 text-red-200'
      : isAccepted
        ? 'bg-emerald-500/10 text-emerald-200'
        : 'bg-neutral-800/80 text-neutral-300'
  const dotPalette =
    isMissed || isRejected
      ? 'text-red-300/60'
      : isAccepted
        ? 'text-emerald-300/60'
        : 'text-neutral-500'
  return (
    <div className="my-2 flex justify-center">
      <span className={`inline-flex items-center gap-1.5 rounded-md px-2.5 py-1 text-[11px] ${palette}`}>
        {call.is_video ? (
          /* Camera glyph for video */
          <svg viewBox="0 0 24 24" width="11" height="11" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
            <path d="M22 8 16 12l6 4V8z" />
            <rect x="2" y="6" width="14" height="12" rx="2" />
          </svg>
        ) : (
          /* Phone-handset glyph for voice */
          <svg viewBox="0 0 24 24" width="11" height="11" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
            <path d="M22 16.92v3a2 2 0 0 1-2.18 2 19.79 19.79 0 0 1-8.63-3.07 19.5 19.5 0 0 1-6-6 19.79 19.79 0 0 1-3.07-8.67A2 2 0 0 1 4.11 2h3a2 2 0 0 1 2 1.72c.13.96.37 1.9.7 2.81a2 2 0 0 1-.45 2.11L8.09 9.91a16 16 0 0 0 6 6l1.27-1.27a2 2 0 0 1 2.11-.45c.91.33 1.85.57 2.81.7A2 2 0 0 1 22 16.92z" />
          </svg>
        )}
        {label}
        <span className={dotPalette}>· {hh}:{mm}</span>
      </span>
    </div>
  )
}

// SystemPill renders a single protocol-level event from the chat's event log
// as a small centered grey pill that interrupts the bubble stream. WA does
// the same thing — these lines are subtle but they tell you *why* the chat
// suddenly has a clock icon or a "you can't message" banner.
//
// Today only event_type="ephemeral_setting" is recognised (carries
// JSON {"timer":<seconds>}); future event types render with the generic
// label "—" so unknown bridge versions don't crash the timeline.
function SystemPill({
  event,
  nameMap,
}: {
  event: ChatEvent
  nameMap: Map<string, string>
}) {
  // Resolve actor name (the user who performed the action) and a names()
  // helper that turns a list of JIDs from event.data into a comma-joined
  // display string. Both fall back to the bare phone digits when nameMap
  // has nothing — readable, never blank.
  const actor = event.actor_jid
    ? (nameMap.get(event.actor_jid) || '+' + (event.actor_jid.split('@')[0] || '').split(':')[0])
    : 'Someone'
  const who = actor.split(/\s+/)[0]
  function names(jids: string[] | undefined): string {
    if (!jids || jids.length === 0) return 'someone'
    const labels = jids.map(
      (j) => (nameMap.get(j) || '+' + (j.split('@')[0] || '').split(':')[0]).split(/\s+/)[0],
    )
    if (labels.length === 1) return labels[0]
    if (labels.length === 2) return `${labels[0]} and ${labels[1]}`
    return `${labels[0]} and ${labels.length - 1} others`
  }
  let data: Record<string, unknown> = {}
  try {
    data = JSON.parse(event.data || '{}')
  } catch {}

  // Map each known event_type → human label. Unknown types degrade to the
  // generic "event_type with underscores stripped" fallback so a bridge
  // version that ships new types still renders readably.
  let label = ''
  let tone: 'amber' | 'neutral' | 'emerald' = 'neutral'
  switch (event.event_type) {
    case 'ephemeral_setting':
    case 'group_ephemeral_change': {
      const timer = Number(data.timer) || 0
      label = timer === 0
        ? `${who} turned disappearing messages off`
        : `${who} set disappearing messages to ${formatDisappearing(timer)}`
      tone = 'amber'
      break
    }
    case 'group_name_change':
      label = `${who} changed the group name to "${String(data.name || '')}"`
      tone = 'neutral'
      break
    case 'group_topic_change':
      label = `${who} changed the group description`
      tone = 'neutral'
      break
    case 'group_locked_change':
      label = data.is_locked
        ? `${who} locked group info — only admins can edit it now`
        : `${who} unlocked group info — anyone can edit it`
      tone = 'neutral'
      break
    case 'group_announce_change':
      label = data.is_announce
        ? `${who} made this an announcement group — only admins can send messages`
        : `${who} turned off announcement mode — anyone can send`
      tone = 'neutral'
      break
    case 'group_join':
      label = `${who} added ${names(data.jids as string[] | undefined)}`
      tone = 'emerald'
      break
    case 'group_leave':
      label = `${names(data.jids as string[] | undefined)} left`
      tone = 'neutral'
      break
    case 'group_promote':
      label = `${who} made ${names(data.jids as string[] | undefined)} an admin`
      tone = 'emerald'
      break
    case 'group_demote':
      label = `${who} dismissed ${names(data.jids as string[] | undefined)} as admin`
      tone = 'neutral'
      break
    default:
      label = event.event_type.replace(/_/g, ' ')
  }

  const ts = new Date(event.timestamp * 1000)
  const hh = ts.getHours().toString().padStart(2, '0')
  const mm = ts.getMinutes().toString().padStart(2, '0')
  const palette = {
    amber: 'bg-amber-500/10 text-amber-200',
    neutral: 'bg-neutral-800/80 text-neutral-300',
    emerald: 'bg-emerald-500/10 text-emerald-200',
  }[tone]
  const dotPalette = {
    amber: 'text-amber-300/60',
    neutral: 'text-neutral-500',
    emerald: 'text-emerald-300/60',
  }[tone]
  return (
    <div className="my-2 flex justify-center">
      <span className={`inline-flex max-w-[80%] items-center gap-1.5 rounded-md px-2.5 py-1 text-center text-[11px] ${palette}`}>
        {tone === 'amber' && (
          <svg viewBox="0 0 24 24" width="11" height="11" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
            <circle cx="12" cy="12" r="9" />
            <path d="M12 7v5l3 2" />
          </svg>
        )}
        {label}
        <span className={dotPalette}>· {hh}:{mm}</span>
      </span>
    </div>
  )
}
