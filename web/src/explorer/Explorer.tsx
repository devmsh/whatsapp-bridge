import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import {
  api,
  type Chat,
  type ChatPreview,
  type Circle,
  type Contact,
  type DeviceInfo,
  type Group,
  type Message,
  type Tag,
  type Task,
  type TaskCounts,
  type Me,
  type Meeting,
} from '../api'
import { buildMentionIndex, buildNameMap, chatTitle } from './format'
import { ChatList } from './ChatList'
import { ContactsPanel } from './ContactsPanel'
import { CirclesPanel } from './CirclesPanel'
import { RecommendationsView } from './RecommendationsView'
import { usePoll } from '../hooks/usePoll'
import { UnassignedView } from './UnassignedView'
import { DebugView } from './DebugView'
import { MentionsView } from './MentionsView'
import { MeetingsView } from './MeetingsView'
import { TasksSidebar } from './TasksSidebar'
import { countTasks, type TasksSelection } from './taskUtil'
import { ChatTasksPanel } from './ChatTasksPanel'
import { TasksView } from './TasksView'
import { MessageThread } from './MessageThread'
import { MediaSettings } from '../Settings'
import { PrivacySettings } from './PrivacySettings'
import { SelfProfile } from './SelfProfile'
import { NewslettersPanel } from './NewslettersPanel'
import { ProfilingStatusModal } from './ProfilingStatus'
import { BriefingModal } from './BriefingView'
import { SearchBar } from './Search'
import { AutoReplyLog } from './AutoReplyLog'
import Rail, { type RailItem } from './Rail'
import { HiddenLockModal } from './HiddenLock'
import { HideChatDialog } from './HideChatDialog'
import {
  setUnlockToken as setHiddenUnlockToken,
  isUnlocked,
  hasAnyChatUnlock,
  clearAllChatUnlocks,
} from '../hidden'
import { HiddenBadge } from './HiddenBadge'
import { ChatUnlockModal } from './ChatUnlockModal'
import { StarredPanel } from './StarredPanel'
import { QuickRepliesPanel } from './QuickRepliesPanel'
import { WorkingHours } from './WorkingHours'
import { CallsPanel } from './CallsPanel'
import { CircleHome } from './circles/CircleHome'
import { useCircleChatMap } from './circles/CircleLinks'
import { chatInScope, focusScope, hitInScope, meetingInScope, setFocus, taskInFocus, useFocusId } from './circles/focusScope'
import { useCircleCounts } from './circles/useCircleCounts'
import { useDesktopNotifications } from '../hooks/useDesktopNotifications'
import { useUnreadBadge } from '../hooks/useUnreadBadge'
import { useScheduledAutopilot } from '../hooks/useScheduledMessages'
import { ShortcutsHelp } from './ShortcutsHelp'
import { NewChatModal } from './NewChatModal'
import { navigate, parseHash, useRoute } from '../router/hash'
import { useFeature, useFeaturesLoaded } from '../features'

type Tab = 'chats' | 'contacts' | 'circles' | 'tasks' | 'calls' | 'meetings' | 'debug' | 'mentions'

// Explorer is the main app after onboarding: a chat list / contacts sidebar and
// a message thread, with live updates over SSE.
export function Explorer({ device }: { device?: DeviceInfo }) {
  const [chats, setChats] = useState<Chat[]>([])
  const [contacts, setContacts] = useState<Contact[]>([])
  const [groups, setGroups] = useState<Group[]>([])
  const [activity, setActivity] = useState<Map<string, number>>(new Map())
  const [circles, setCircles] = useState<Circle[]>([])
  const [tags, setTags] = useState<Tag[]>([])
  const [contactTags, setContactTags] = useState<Record<string, Tag[]>>({})
  // The URL (hash) is the only source for which circle page is open.
  // See router/hash.ts for the routes.
  const route = useRoute()
  const [tab, setTab] = useState<Tab>(() => {
    const k = parseHash(window.location.hash).kind
    return k === 'circles' || k === 'circle' ? 'circles' : 'chats'
  })
  const [selected, setSelected] = useState<string | null>(null)
  // The circle page open in the main area, from the URL.
  const circleId = route.kind === 'circle' ? route.id : null
  // The circle page tab from the URL (home | people | settings).
  const circleTab = route.kind === 'circle' ? route.tab : null
  // Focus: a switch on the circle page. While it is on, the chat list,
  // Tasks, Meetings and Mentions show only that circle (see
  // circles/focusScope.ts). It lives in the URL query (?focus=<id>), not in
  // storage. Notifications are not filtered.
  const focusId = useFocusId()
  const setFocusId = setFocus
  // The chat open in the circle page's side panel (null when none).
  const [circleChat, setCircleChat] = useState<string | null>(null)
  // Tracks whether the initial circles fetch has resolved (even if it came
  // back empty), so the validation effect below can distinguish "circles
  // haven't loaded yet" from "the user genuinely has zero circles".
  const [circlesLoaded, setCirclesLoaded] = useState(false)
  const [recoOpen, setRecoOpen] = useState(false)
  const [unassignedOpen, setUnassignedOpen] = useState(false)
  // Which chat list the sidebar is pointing at. Archived is a destination in
  // the sidebar now, so the list cannot own this any more.
  const [chatView, setChatView] = useState<'normal' | 'archived'>('normal')
  // Which meeting is open on the Meetings screen. Kept here so the bar above a
  // composer can jump straight to one from inside a chat.
  const [selectedMeeting, setSelectedMeeting] = useState<number | null>(null)
  // The badge counts meetings still AHEAD of you — including ones with no
  // agreed time, which are the ones waiting on a decision. It used to count
  // everything awaiting review, which on a full backfill is mostly meetings
  // that already happened.
  // The list is kept (not only its length) so Focus can count its circle's
  // meetings only.
  const [upcomingList, setUpcomingList] = useState<Meeting[]>([])
  // The meetings feature flag. Off: no meeting page, badge, bar or calls.
  const meetingsOn = useFeature('meetings')
  const flagsLoaded = useFeaturesLoaded()
  const meetingsOnRef = useRef(meetingsOn)
  meetingsOnRef.current = meetingsOn
  // Badge count for the sidebar. Refreshed whenever circles change, so filing a
  // group updates it straight away.
  const [unassignedCount, setUnassignedCount] = useState(0)
  const [selectedTask, setSelectedTask] = useState<number | null>(null)
  const [taskVersion, setTaskVersion] = useState(0)
  // Sidebar selection for the Tasks tab. Defaults to "On me".
  const [taskSelection, setTaskSelection] = useState<TasksSelection>({ kind: 'view', view: 'on_me' })
  // Flat list of every task, used by both the sidebar (circle counts) and the
  // main view (so we group/filter client-side). Reloaded when taskVersion
  // bumps, and polled.
  const [allTasks, setAllTasks] = useState<Task[]>([])
  const [tasksLoaded, setTasksLoaded] = useState(false)
  const [tasksFailed, setTasksFailed] = useState(false)
  const [taskCounts, setTaskCounts] = useState<TaskCounts | null>(null)
  // The account owner (own JID + LID), for "is this me" checks on tasks.
  const [me, setMe] = useState<Me | null>(null)
  // The tasks panel beside an open chat, and that chat's open task count.
  const [chatTasksOpen, setChatTasksOpen] = useState(false)
  const [chatTaskCount, setChatTaskCount] = useState(0)
  const [liveMsg, setLiveMsg] = useState<Message | null>(null)
  const [showSettings, setShowSettings] = useState(false)
  const [showPrivacy, setShowPrivacy] = useState(false)
  const [showSelfProfile, setShowSelfProfile] = useState(false)
  const [showNewsletters, setShowNewsletters] = useState(false)
  const [showShortcuts, setShowShortcuts] = useState(false)
  const [showCompose, setShowCompose] = useState(false)
  const [dndOpen, setDndOpen] = useState(false)
  // Message the universal search (or the Mentions page) asked us to land on
  // after the chat opens. MessageThread watches it, fires jumpToMessage once
  // the row is in the loaded window (fetching a bigger anchored window
  // first when `ts` is supplied and the row isn't there yet), then calls
  // onJumpHandled to clear it so the next chat-switch doesn't re-trigger an
  // old jump.
  const [pendingJumpId, setPendingJumpId] = useState<{ id: string; ts?: number } | null>(null)
  const [showProfiling, setShowProfiling] = useState(false)
  const [showBriefing, setShowBriefing] = useState(false)
  const [showStarred, setShowStarred] = useState(false)
  const [showQuickReplies, setShowQuickReplies] = useState(false)
  const [showWorkingHours, setShowWorkingHours] = useState(false)
  // Digit identifiers of the current user — used to color "@you" mention
  // chips in emerald so a ping in a busy group is obvious. WhatsApp's wire
  // format sends LID digits as the mention identifier; we keep the phone
  // form too so older messages and contacts still match.
  const selfDigits = useMemo(() => {
    const out = new Set<string>()
    const addJID = (j?: string) => {
      if (!j) return
      const digits = j.split('@')[0].split(':')[0]
      if (digits) out.add(digits)
    }
    addJID(device?.jid)
    addJID(device?.lid)
    return out
  }, [device?.jid, device?.lid])
  const [showUnlock, setShowUnlock] = useState(false)
  // For the right-click "Hide chat…" flow we open the dialog at the Explorer
  // level (so it works without first opening the chat). Hiding needs no auth.
  const [hideTarget, setHideTarget] = useState<{ jid: string; title: string } | null>(null)
  // pending composer drafts per chat — set by "Nudge" / "Reply" buttons in
  // TaskView, consumed once by MessageThread when it opens that chat.
  const [chatDrafts, setChatDrafts] = useState<Record<string, string>>({})
  // Hidden chats that have been temporarily unlocked via the per-chat
  // fingerprint flow. Indexed by JID — the value is the Chat row fetched
  // from /api/v2/chats/{jid} so MessageThread + the chat header have data
  // to render even though `chats` (the sidebar) doesn't include it.
  const [extraChats, setExtraChats] = useState<Record<string, Chat>>({})
  // Active per-chat unlock prompt. When set, the ChatUnlockModal pops up.
  const [unlockPrompt, setUnlockPrompt] = useState<{ jid: string; name: string } | null>(null)
  // After successful per-chat unlock, openChat is replayed for this JID.
  const pendingOpenRef = useRef<string | null>(null)

  const selectedRef = useRef<string | null>(null)
  selectedRef.current = selected
  // Snapshot of the currently-visible chats — read inside openChat to refuse
  // navigation to JIDs that aren't in the list (e.g. a hidden contact's DM
  // when locked). Mirror via ref so the callback stays stable.
  const chatsRef = useRef<Chat[]>([])
  chatsRef.current = chats

  const nameMap = useMemo(() => buildNameMap(contacts, groups), [contacts, groups])
  const mentionIndex = useMemo(() => buildMentionIndex(contacts), [contacts])

  // Initial loads. Also re-runs whenever the hidden-chats unlock state changes
  // so freshly-unlocked chats appear (or relocked ones disappear).
  useEffect(() => {
    function loadAll() {
      api.chats().then((c) => setChats(c || [])).catch(() => {})
      api.contacts().then((c) => setContacts(c || [])).catch(() => {})
      api.groups().then((g) => setGroups(g || [])).catch(() => {})
      api
        .chatStats()
        .then((stats) => {
          const m = new Map<string, number>()
          for (const st of stats || []) m.set(st.chat_jid, st.count)
          setActivity(m)
        })
        .catch(() => {})
      api
        .circles()
        // Loaded only on a good answer. A failed load must not look like
        // "no circles": that would turn Focus off and drop ?focus= for good.
        .then((c) => {
          setCircles(c)
          setCirclesLoaded(true)
        })
        .catch(() => {})
      api
        .unassignedGroups()
        .then((r) => setUnassignedCount(r.count || 0))
        .catch(() => {})
      if (meetingsOnRef.current) {
        api
          .meetings({ upcoming: true })
          .then((list) => setUpcomingList(list || []))
          .catch(() => {})
      }
      api.tags().then((t) => setTags(t || [])).catch(() => {})
      api.contactTagsMap().then((m) => setContactTags(m || {})).catch(() => {})
    }
    loadAll()
    window.addEventListener('wa.unlock-changed', loadAll)
    // 'wa.chats-changed' is dispatched by any mutation that doesn't already
    // have a refresh path of its own (e.g. DisappearingSection). It's cheap
    // — the full chats load is ~50 ms locally — and keeps every consumer of
    // the chats prop honest without each one wiring its own onChanged.
    window.addEventListener('wa.chats-changed', loadAll)
    // The composer's quick-reply picker fires this to open the manager
    // panel without prop-drilling through MessageThread.
    const openQuickReplies = () => setShowQuickReplies(true)
    window.addEventListener('wa.open-quick-replies', openQuickReplies)
    return () => {
      window.removeEventListener('wa.unlock-changed', loadAll)
      window.removeEventListener('wa.chats-changed', loadAll)
      window.removeEventListener('wa.open-quick-replies', openQuickReplies)
    }
  }, [])

  const reloadCircles = useCallback(() => {
    api
      .circles()
      .then((c) => {
        setCircles(c)
        setCirclesLoaded(true)
      })
      .catch(() => {})
    // The Unassigned badge moves with the circles: filing a group into one
    // takes it out of the list, so refresh both together.
    api.unassignedGroups().then((r) => setUnassignedCount(r.count || 0)).catch(() => {})
  }, [])

  // Keep allTasks fresh. Loaded on mount, not only when the Tasks tab opens:
  // the sidebar badge counts open tasks out of this list, so gating the load
  // on the tab left the badge blank until you clicked Tasks, and it then
  // appeared out of nowhere. The Meetings badge already loads its count up
  // front for the same reason.
  // Polled (visibility-gated) so tasks found by the scanner show up without
  // an action.
  const loadTasks = useCallback(() => {
    api
      .tasks({})
      .then((t) => {
        setAllTasks(t || [])
        setTasksLoaded(true)
        setTasksFailed(false)
      })
      .catch(() => setTasksFailed(true))
    api.taskCounts().then(setTaskCounts).catch(() => {})
  }, [])
  usePoll(loadTasks, 60_000, [loadTasks, taskVersion])
  useEffect(() => {
    api.me().then(setMe).catch(() => {})
  }, [])

  // Open task count of the open chat, for the "Tasks N" pill.
  // After a chat switch, the panel closes when the new chat has no tasks.
  const chatSwitchedRef = useRef(false)
  const loadChatTaskCount = useCallback(() => {
    if (!selected) return
    api
      .taskCounts(selected)
      .then((c) => {
        const n = (c.on_me || 0) + (c.asked_by_me || 0) + (c.team_client || 0)
        setChatTaskCount(n)
        if (chatSwitchedRef.current && n === 0) setChatTasksOpen(false)
        chatSwitchedRef.current = false
      })
      .catch(() => {})
  }, [selected])
  useEffect(() => {
    setChatTaskCount(0)
    chatSwitchedRef.current = true
  }, [selected])
  usePoll(loadChatTaskCount, 60_000, [loadChatTaskCount, taskVersion])

  const reloadTags = useCallback(() => {
    api.tags().then((t) => setTags(t || [])).catch(() => {})
    api.contactTagsMap().then((m) => setContactTags(m || {})).catch(() => {})
  }, [])

  // Tags can change outside this window — another session, a script, or a bulk
  // pass over the API — and the header chips would then show yesterday's
  // answer. usePoll rather than setInterval, because it is visibility-gated:
  // the mac app hides its window instead of quitting, and a bare interval keeps
  // polling all night. Two minutes is plenty for something edited by hand.
  usePoll(reloadTags, 120_000, [reloadTags])

  // A background worker that has stopped ticking is invisible by definition —
  // nothing fails, things just quietly stop happening. So the count of broken
  // ones rides on the Debugging row in the sidebar. Two minutes: this is a
  // "something has been wrong for a while" signal, not a live meter.
  const [brokenServices, setBrokenServices] = useState(0)
  usePoll(() => {
    api
      .debugOverview()
      .then((d) => setBrokenServices(d.services.filter((x) => x.health === 'broken').length))
      .catch(() => setBrokenServices(0))
  }, 120_000, [])

  // Count for the Mentions rail badge. A minute is plenty — mentions don't
  // need to feel instant, and usePoll stops the moment the window is hidden.
  // MentionsView also fires 'wa.mentions-changed' right after a dismiss or
  // reply so the badge doesn't wait up to a minute to catch up with what the
  // user just did — same shape as 'wa.chats-changed'.
  // We keep the chat of each mention (not just the count), so the badge can
  // follow Focus like the Mentions page does.
  const [mentionChats, setMentionChats] = useState<string[]>([])
  const reloadMentionsCount = useCallback(() => {
    api
      .mentions()
      .then((m) => setMentionChats((m || []).map((x) => x.chat_jid)))
      .catch(() => setMentionChats([]))
  }, [])
  usePoll(reloadMentionsCount, 60_000, [])
  useEffect(() => {
    window.addEventListener('wa.mentions-changed', reloadMentionsCount)
    return () => window.removeEventListener('wa.mentions-changed', reloadMentionsCount)
  }, [reloadMentionsCount])

  // Live message stream: append to the open chat and reorder the chat list.
  useEffect(() => {
    let closed = false
    let es: EventSource | null = null
    function connect() {
      if (closed) return
      es = new EventSource('/api/v2/stream')
      es.onmessage = (e) => {
        let m: Message
        try {
          m = JSON.parse(e.data)
        } catch {
          return
        }
        if (!m || !m.chat_jid) return
        setLiveMsg(m)
        setChats((prev) => bumpChat(prev, m, selectedRef.current))
        // Fire a desktop notification if the OS / user has opted in.
        // All gating (own / muted / focused-current-chat) lives inside.
        // Focus does NOT gate this, on purpose: a safe default, so no
        // message is ever silenced by Focus.
        fireNotificationRef.current(m)
      }
      es.onerror = () => {
        es?.close()
        if (!closed) setTimeout(connect, 1500)
      }
    }
    connect()
    return () => {
      closed = true
      es?.close()
    }
  }, [])

  const bumpTasks = useCallback(() => setTaskVersion((v) => v + 1), [])

  const openChat = useCallback((jid: string, draft?: string) => {
    if (draft) setChatDrafts((d) => ({ ...d, [jid]: draft }))

    // Case 1 — chat is in the visible sidebar list (normal path).
    if (chatsRef.current.some((c) => c.jid === jid)) {
      setRecoOpen(false)
      setUnassignedOpen(false)
      setSelectedTask(null)
      setTab('chats')
      setSelected(jid)
      setChats((prev) => prev.map((c) => (c.jid === jid ? { ...c, unread_count: 0 } : c)))
      return
    }

    // Case 2 — already temporarily unlocked via the per-chat flow.
    if (extraChats[jid]) {
      setRecoOpen(false)
      setUnassignedOpen(false)
      setSelectedTask(null)
      setTab('chats')
      setSelected(jid)
      return
    }

    // Case 3 — hidden contact's DM. Open the Touch ID modal; the actual
    // open happens in handleChatUnlocked after the user approves.
    const contact = contacts.find(
      (c) =>
        c.jid === jid ||
        (c.phone && c.phone + '@s.whatsapp.net' === jid) ||
        (c.lid && c.lid + '@lid' === jid),
    )
    if (contact?.is_hidden) {
      // Display priority matches WA mobile: a WA-verified business name and
      // the plain business name both beat a self-set push name.
      const name = contact.name || contact.verified_name || contact.business_name || contact.push_name || jid
      pendingOpenRef.current = jid
      setUnlockPrompt({ jid, name })
      return
    }

    // Fallthrough A — looks like a phone-style DM JID we've never chatted
    // with (NewChatModal's "Start chat with +XXX" shortcut, the Saved
    // Messages row, or a deep link). Stub it into extraChats so
    // MessageThread can render an empty thread with the composer; the
    // first send will land in the real chats table and the row will
    // graduate to the sidebar list.
    const phoneMatch = jid.match(/^(\d{6,15})@s\.whatsapp\.net$/)
    if (phoneMatch) {
      // If the target is our own JID (device suffix stripped) label it
      // "Saved messages" instead of the raw "+digits" — same hint WA
      // surfaces for the Message-yourself thread.
      const selfJID = device?.jid?.replace(/:\d+@/, '@')
      const isSelf = selfJID && selfJID === jid
      setExtraChats((prev) =>
        prev[jid]
          ? prev
          : {
              ...prev,
              [jid]: {
                jid,
                name: isSelf ? '⭐ Saved messages' : '+' + phoneMatch[1],
                chat_type: 'dm',
                last_message_at: 0,
                unread_count: 0,
                is_archived: false,
                is_pinned: false,
                is_muted: false,
              },
            },
      )
      setRecoOpen(false)
      setUnassignedOpen(false)
      setSelectedTask(null)
      setTab('chats')
      setSelected(jid)
      return
    }

    // Fallthrough B: still unknown — we genuinely can't route here.
    alert('This chat is locked or not available.')
  }, [contacts, extraChats, device?.jid])

  // "Open in chat" from the Mentions page: open the chat and land on the
  // exact message, fetching a bigger window anchored on its timestamp if
  // it's older than what the thread would normally load (see MessageThread's
  // pendingJumpId handling).
  const navigateToMention = useCallback(
    (chatJID: string, messageID: string, ts: number) => {
      openChat(chatJID)
      setPendingJumpId({ id: messageID, ts })
    },
    [openChat],
  )

  // Esc = panic relock.
  //
  // While private mode is on (the list shows only locked chats) or a single
  // locked chat is open via a per-chat unlock, Esc locks everything and drops
  // you back on the normal list. This is a privacy gesture, so it deliberately
  // fires even from the composer — a draft survives in useDrafts, an
  // over-the-shoulder glance does not.
  //
  // Modals still get first refusal: if one is open, Esc closes it and this
  // does nothing, so a single Esc never both closes a dialog AND relocks.
  // A circle page is on screen (not Suggestions or Unsorted).
  const onCirclePage = tab === 'circles' && circleId != null && !recoOpen && !unassignedOpen

  useEffect(() => {
    const anyOverlayOpen = () =>
      showSettings || showPrivacy || showSelfProfile ||
      showNewsletters || showShortcuts || showCompose || dndOpen ||
      showProfiling || showBriefing || showStarred || showQuickReplies ||
      showWorkingHours || showUnlock || recoOpen ||
      hideTarget !== null || unlockPrompt !== null ||
      // The task panel is hidden while a circle page is on screen (a circle
      // link opens the page and keeps the task for Back), so it is not an
      // open overlay then. The circle page itself is not an overlay: its own
      // Escape steps stand aside while hidden chats are unlocked, so the first
      // Escape relocks, and the relock goes to the normal list.
      (selectedTask !== null && !onCirclePage)

    async function onKey(e: KeyboardEvent) {
      if (e.key !== 'Escape' || e.defaultPrevented) return
      if (anyOverlayOpen()) return
      if (!isUnlocked() && !hasAnyChatUnlock()) return

      e.preventDefault()
      // Revoke server-side first so the token is dead even if the reload below
      // races; then clear both token flavours and return to the normal list.
      await api.hiddenLock().catch(() => {})
      setHiddenUnlockToken(null)
      clearAllChatUnlocks()
      setExtraChats({})
      setSelected(null)
      setTab('chats')
      // Replace (do not push) the URL, so a #chat= link to a locked chat is
      // gone and Back does not open it again.
      navigate({ kind: 'none' }, { replace: true })
    }

    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [
    showSettings, showPrivacy, showSelfProfile, showNewsletters,
    showShortcuts, showCompose, dndOpen, showProfiling, showBriefing,
    showStarred, showQuickReplies, showWorkingHours, showUnlock, recoOpen,
    hideTarget, unlockPrompt, selectedTask, onCirclePage,
  ])

  // Escape, last step: turn Focus off. Overlays, menus and the circle side
  // panel use Escape first (they mark the press with preventDefault), and
  // the hidden-chats relock always wins, so one press never does two things.
  useEffect(() => {
    if (focusId == null) return
    function onKey(e: KeyboardEvent) {
      if (e.key !== 'Escape' || e.defaultPrevented) return
      if (isUnlocked() || hasAnyChatUnlock()) return
      const t = e.target as HTMLElement | null
      if (t && (t.tagName === 'INPUT' || t.tagName === 'TEXTAREA' || t.tagName === 'SELECT' || t.isContentEditable)) {
        const v = (t as HTMLInputElement).value
        if (t.tagName === 'SELECT' || t.isContentEditable || (v && v.length > 0)) return
      }
      if (document.querySelector('.fixed.inset-0')) return
      // A reply or an edit is open: that Escape cancels it, not Focus.
      if (document.querySelector('[data-escape-busy]')) return
      e.preventDefault()
      setFocusId(null)
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [focusId])

  // Deep links into a chat, from two sources:
  //
  //   - 'wa-open-chat', dispatched by the macOS shell (macapp/) when a
  //     notification banner is clicked. It opens the chat in the normal
  //     layout (leaving a circle page).
  //   - a '#chat=<jid>' fragment, so a chat can be opened by URL the way
  //     WhatsApp Web supports.
  //
  // Both are no-ops in a plain browser session with no hash.
  useEffect(() => {
    const onOpenChatEvent = (e: Event) => {
      const jid = (e as CustomEvent<string>).detail
      if (typeof jid === 'string' && jid) openChat(jid)
    }
    window.addEventListener('wa-open-chat', onOpenChatEvent)

    const fromHash = () => {
      const r = parseHash(window.location.hash)
      if (r.kind === 'chat') openChat(r.jid)
    }
    fromHash()
    window.addEventListener('hashchange', fromHash)

    return () => {
      window.removeEventListener('wa-open-chat', onOpenChatEvent)
      window.removeEventListener('hashchange', fromHash)
    }
  }, [openChat])

  // The chat on screen: the circle page's side panel chat while a circle
  // page is open, else the open chat.
  // On the Circles tab with no circle open, the main pane shows "Pick a
  // circle" (or Suggestions / Unsorted), not the last chat.
  const visibleJid = onCirclePage ? circleChat : tab === 'circles' ? null : selected

  // Tell the macOS shell which chat is on screen so it can suppress banners
  // for the thread the user is already reading.
  // While a circle page is open, visibleJid is the chat in its side panel
  // (or none), even when `selected` is still set (a circle link keeps it for
  // Back). When the page closes, this runs again and reports `selected`.
  useEffect(() => {
    ;(window as any).webkit?.messageHandlers?.app?.postMessage({
      type: 'visible-chat',
      jid: visibleJid,
    })
  }, [visibleJid])

  // Called by ChatUnlockModal once Touch ID succeeded and a per-chat token
  // was stored. We fetch the chat row (now authorised by the new token via
  // the global fetch interceptor) and place it into extraChats so the rest
  // of the UI has data to render. Then we replay the original openChat.
  const handleChatUnlocked = useCallback(async (jid: string) => {
    setUnlockPrompt(null)
    try {
      const chat = await api.chat(jid)
      setExtraChats((prev) => ({ ...prev, [jid]: chat }))
      // Replay openChat for the same JID — extraChats now contains it.
      setRecoOpen(false)
      setUnassignedOpen(false)
      setSelectedTask(null)
      setTab('chats')
      setSelected(jid)
      pendingOpenRef.current = null
    } catch (e) {
      alert('Could not load chat: ' + (e as Error).message)
    }
  }, [])

  // Called by MessageThread once it has loaded a draft into its composer,
  // so the draft is single-use and doesn't reappear on re-render.
  const consumeChatDraft = useCallback((jid: string) => {
    setChatDrafts((d) => {
      if (!d[jid]) return d
      const next = { ...d }
      delete next[jid]
      return next
    })
  }, [])

  const openTask = useCallback((id: number) => {
    setRecoOpen(false)
    setUnassignedOpen(false)
    setSelected(null)
    setSelectedTask(id)
    setTab('tasks')
  }, [])

  // openChatTasks opens a chat with its tasks panel beside it.
  const openChatTasks = useCallback((jid: string) => {
    setChatTasksOpen(true)
    openChat(jid)
  }, [openChat])

  const chatTitleFor = (jid: string) => {
    const c = chats.find((x) => x.jid === jid) || extraChats[jid]
    return c ? chatTitle(c, nameMap) : nameMap.get(jid) || jid
  }

  // openTaskMessage opens a chat at one message (the same jump the Mentions
  // page uses). With no message id it just opens the chat.
  const openTaskMessage = useCallback(
    (chatJID: string, messageID: string, ts: number) => {
      if (!chatJID) return
      openChat(chatJID)
      if (messageID) setPendingJumpId({ id: messageID, ts: ts || undefined })
    },
    [openChat],
  )

  // Tab title + favicon badge driven by the total unread count across all
  // chats (muted ones excluded). Lets the user spot a new message from
  // another tab without focusing this one — same affordance as WA Web.
  useUnreadBadge(chats)
  // Scheduled-message autopilot — polls localStorage every 30 s and fires
  // any messages whose scheduled_at has passed via api.send. Mounted once
  // here at the app root so a single tab does the work even when the user
  // closes the chat (or has it in a different tab).
  useScheduledAutopilot()

  // Persist the last-opened chat across reloads so a browser refresh /
  // crash re-restores the user's spot. localStorage on selected change;
  // mount-time replay below. We deliberately don't track scroll position
  // — MessageThread pins to bottom or the unread divider, which is the
  // sensible landing each time anyway.
  useEffect(() => {
    try {
      if (selected) localStorage.setItem('wa.last-chat-jid', selected)
      else localStorage.removeItem('wa.last-chat-jid')
    } catch {}
  }, [selected])

  // Mount-time replay: once we have a chats snapshot (so openChat can
  // route case-1), reopen the last chat. Guarded so the replay only
  // fires once per page load and never overrides a manually-selected
  // chat (e.g., the user clicked a different row before chats loaded).
  const restoredRef = useRef(false)
  useEffect(() => {
    if (restoredRef.current) return
    // A circle URL on reload wins: do not jump to the last chat.
    if (route.kind === 'circles' || route.kind === 'circle') {
      restoredRef.current = true
      return
    }
    if (chats.length === 0) return
    if (selected) {
      restoredRef.current = true
      return
    }
    try {
      const last = localStorage.getItem('wa.last-chat-jid')
      if (last) {
        restoredRef.current = true
        openChat(last)
      }
    } catch {}
  }, [chats, selected, openChat, route.kind])

  // Clean up an old saved value from before circles had URLs.
  useEffect(() => {
    try {
      localStorage.removeItem('wa.focus-circle-id')
    } catch {}
  }, [])

  // Once circles have loaded (even if the list is empty), a URL for a circle
  // that does not exist (deleted, or a bad link) goes to the Circles list.
  // Replace, not push, so Back does not land on the broken URL again.
  useEffect(() => {
    if (
      circlesLoaded &&
      circleId != null &&
      !circles.some((c) => c.id === circleId)
    ) {
      navigate({ kind: 'circles' }, { replace: true })
    }
  }, [circles, circlesLoaded, circleId])

  // Focus on a circle that is gone (deleted, merged) turns off.
  useEffect(() => {
    if (circlesLoaded && focusId != null && !circles.some((c) => c.id === focusId)) setFocusId(null)
  }, [circles, circlesLoaded, focusId])

  // URL -> tab. Back/Forward onto #/circles or a circle page shows the
  // Circles tab; leaving it (to an empty URL) goes back to chats. Only sets
  // state, never the URL. Opening a circle closes Suggestions / Unsorted.
  useEffect(() => {
    if ((route.kind === 'circles' || route.kind === 'circle') && tab !== 'circles') setTab('circles')
    else if (route.kind === 'none' && tab === 'circles') setTab('chats')
    if (route.kind === 'circle') {
      setRecoOpen(false)
      setUnassignedOpen(false)
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [route])

  // Tab -> URL. A user who picks the Circles tab gets #/circles (a new
  // history entry); moving to another tab leaves it. navigate() does nothing
  // when the URL already matches, so this never loops with the effect above.
  useEffect(() => {
    if (tab === 'circles' && route.kind !== 'circles' && route.kind !== 'circle') {
      navigate({ kind: 'circles' })
    } else if (tab !== 'circles' && (route.kind === 'circles' || route.kind === 'circle')) {
      navigate({ kind: 'none' })
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [tab])

  // Global keyboard shortcuts:
  //   ⌘/Ctrl + K          → focus + select the universal search bar
  //   ⌘/Ctrl + /          → open the shortcuts help overlay
  //   ⌘/Ctrl + ⇧ + ]      → next chat in the visible list (WA Web mapping)
  //   ⌘/Ctrl + ⇧ + [      → previous chat in the visible list
  // Cmd+F is handled in MessageThread for in-chat find.
  useEffect(() => {
    function onKey(e: KeyboardEvent) {
      if (!(e.metaKey || e.ctrlKey) || e.altKey) return
      const k = e.key.toLowerCase()
      if (!e.shiftKey && k === 'k') {
        e.preventDefault()
        const el = document.getElementById('wa-universal-search') as HTMLInputElement | null
        if (el) {
          el.focus()
          el.select()
        }
        return
      }
      // The "?" character literally produced is typically e.key === '/' (the
      // unmodified key on US layouts) — we want this on Cmd+/ regardless of
      // whether Shift is held, so both ⌘/ and ⌘? open the panel.
      if (k === '/') {
        e.preventDefault()
        setShowShortcuts((v) => !v)
        return
      }
      // Cycle chats with ⌘⇧] (next) / ⌘⇧[ (prev). Some keyboard layouts
      // report these as ']' / '[' on key (Shift is already required by
      // the matchers above); others swap to '}' / '{' with Shift held.
      // Accept both.
      if (e.shiftKey && (k === ']' || k === '}')) {
        e.preventDefault()
        cycleChat(1)
        return
      }
      if (e.shiftKey && (k === '[' || k === '{')) {
        e.preventDefault()
        cycleChat(-1)
        return
      }
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [])

  // cycleChat moves the selection to the next or previous chat in the
  // visible normal-mode list. Skips archived + hidden (just like the
  // sidebar) and applies the same pinned-first, recency-second sort
  // ChatList uses, so the keyboard cycle matches what the user sees.
  function cycleChat(direction: -1 | 1) {
    const list = chatsRef.current
      .filter((c) => !c.is_archived && !c.is_hidden)
      .sort((a, b) => {
        const ap = a.is_pinned ? 1 : 0
        const bp = b.is_pinned ? 1 : 0
        if (ap !== bp) return bp - ap
        return (b.last_message_at || 0) - (a.last_message_at || 0)
      })
    if (list.length === 0) return
    const cur = selectedRef.current
    const i = cur ? list.findIndex((c) => c.jid === cur) : -1
    // From "no chat open" go to first (next) / last (prev) so the
    // shortcut always lands somewhere.
    const next =
      i < 0
        ? direction === 1 ? list[0] : list[list.length - 1]
        : list[(i + direction + list.length) % list.length]
    if (next) openChat(next.jid)
  }

  // Desktop notifications for live incoming messages. Gating, preview
  // formatting, permission + opt-out state all live inside the hook; we
  // just call fire(m) from the SSE handler below and render the optional
  // "Enable notifications" banner at the top of the sidebar.
  const notifications = useDesktopNotifications({
    chats,
    nameMap,
    selectedJid: visibleJid,
    onOpenChat: openChat,
  })
  // Stash fire() in a ref so the SSE useEffect (which subscribes once on
  // mount with empty deps) can always reach the latest closure without
  // re-subscribing the stream.
  const fireNotificationRef = useRef(notifications.fire)
  useEffect(() => { fireNotificationRef.current = notifications.fire }, [notifications.fire])

  const openCircleTasks = useCallback((id: number) => {
    setRecoOpen(false)
    setUnassignedOpen(false)
    setSelected(null)
    setSelectedTask(null)
    setTaskSelection({ kind: 'circle', id })
    setTab('tasks')
  }, [])


  const openContactDM = useCallback(
    (c: Contact) => {
      const jid = c.jid && c.jid.includes('@') ? c.jid : `${c.phone || ''}@s.whatsapp.net`
      setTab('chats')
      openChat(jid)
    },
    [openChat],
  )

  // openCircle opens a circle page (its home, not the Manage panel).
  const openCircle = useCallback((id: number) => {
    setRecoOpen(false)
    setUnassignedOpen(false)
    setSelected(null)
    setSelectedTask(null)
    navigate({ kind: 'circle', id, tab: 'home' })
  }, [])

  // Row counts for the circle tree (needs you, open tasks, next meeting).
  const circleCounts = useCircleCounts(circles, tab === 'circles', taskVersion)

  const openReco = useCallback(() => {
    if (parseHash(window.location.hash).kind === 'circle') navigate({ kind: 'circles' })
    setSelected(null)
    setSelectedTask(null)
    setUnassignedOpen(false)
    setRecoOpen(true)
  }, [])

  // Meetings feature off: leave the Meetings page and drop its badge.
  // On: load the badge (loadAll above skips it while the flag is off).
  useEffect(() => {
    if (!flagsLoaded) return
    if (!meetingsOn) {
      setUpcomingList([])
      return
    }
    api
      .meetings({ upcoming: true })
      .then((list) => setUpcomingList(list || []))
      .catch(() => {})
  }, [flagsLoaded, meetingsOn])
  useEffect(() => {
    if (flagsLoaded && !meetingsOn && tab === 'meetings') setTab('chats')
  }, [flagsLoaded, meetingsOn, tab])

  const openMeeting = useCallback((id: number) => {
    setSelectedMeeting(id)
    setRecoOpen(false)
    setUnassignedOpen(false)
    setTab('meetings')
  }, [])

  const openUnassigned = useCallback(() => {
    if (parseHash(window.location.hash).kind === 'circle') navigate({ kind: 'circles' })
    setSelected(null)
    setSelectedTask(null)
    setRecoOpen(false)
    setUnassignedOpen(false)
    setUnassignedOpen(true)
  }, [])

  // --- Mobile single-pane layout ----------------------------------------
  // The desktop two-pane layout (320px list + conversation) does not fit a
  // phone, so below `md` we show ONE pane: the list, or — once the user
  // opens something — the main pane full-screen with a Back affordance.
  // detailOpen = the main pane is showing navigated-into content.
  // A chat left selected from another tab is not on screen in Circles.
  const detailOpen = recoOpen || unassignedOpen || (selected != null && tab !== 'circles') || selectedTask != null
  // The Tasks tab renders its list in <main> (the sidebar holds only the
  // scope picker), so treat that tab as "show main" on mobile too.
  const showMainMobile =
    detailOpen ||
    onCirclePage ||
    tab === 'tasks' ||
    tab === 'meetings' ||
    tab === 'debug' ||
    tab === 'mentions'
  // Back steps up one level: detail → its list, then list → chats.
  const closeMobileDetail = () => {
    if (onCirclePage) return navigate({ kind: 'circles' })
    if (selected != null) return setSelected(null)
    if (recoOpen) return setRecoOpen(false)
    if (unassignedOpen) return setUnassignedOpen(false)
    if (selectedTask != null) return setSelectedTask(null)
    if (tab === 'meetings') {
      if (selectedMeeting != null) return setSelectedMeeting(null)
      return setTab('chats')
    }
    if (tab === 'tasks') return setTab('chats')
    if (tab === 'debug') return setTab('chats')
    if (tab === 'mentions') return setTab('chats')
  }

  // Maps a rail pick onto whichever piece of existing state owns that surface.
  // Some rail entries are tabs, some are overlay panels — the rail hides that.
  const railActive: RailItem =
    tab === 'chats' && chatView === 'archived'
      ? 'archived'
      : tab === 'contacts'
        ? 'chats'
        : (tab as RailItem)

  const onRailPick = (id: RailItem) => {
    switch (id) {
      case 'starred':
        setShowStarred(true)
        return
      case 'archived':
        // Archived is the chat list in its archived mode — same list, other
        // contents, exactly as WhatsApp does it.
        setChatView('archived')
        setTab('chats')
        return
      case 'chats':
        setChatView('normal')
        setTab('chats')
        return
      default:
        setTab(id as Tab)
    }
  }

  const focusCircle = focusId != null ? circles.find((c) => c.id === focusId) : undefined

  // Focus scope: the circle in Focus and its sub-circles. Null when off (or
  // the circle is not loaded yet, so nothing is filtered by a bad id).
  const scope = useMemo(() => (focusCircle ? focusScope(circles, focusCircle.id) : null), [circles, focusCircle])
  // The circles of every chat, for Focus on search results (the chat list
  // loads its own copy for its dots and filter).
  const { map: chatCircleMap, loaded: chatMapLoaded } = useCircleChatMap(circles)
  // Tasks under Focus: only the circle's tasks (circle_ids_all), and the
  // counts made from that list, so every number matches what is shown.
  const shownTasks = useMemo(
    () => (focusCircle ? allTasks.filter((t) => taskInFocus(t, focusCircle.id)) : allTasks),
    [allTasks, focusCircle],
  )
  const shownTaskCounts = useMemo(
    () => (focusCircle ? countTasks(shownTasks) : taskCounts),
    [focusCircle, shownTasks, taskCounts],
  )
  const focusInfo =
    focusCircle && scope ? { id: focusCircle.id, name: focusCircle.name, scope, chatsReady: chatMapLoaded } : null
  // Rail badges follow Focus too, so the rail and the pages show the same
  // numbers. Until the chat map loads we cannot filter, so they count all.
  const badgeChatInScope = useCallback(
    (jid: string) => !scope || !chatMapLoaded || chatInScope(chatCircleMap[jid], scope),
    [scope, chatMapLoaded, chatCircleMap],
  )
  const mentionsCount = useMemo(
    () => mentionChats.filter((jid) => badgeChatInScope(jid)).length,
    [mentionChats, badgeChatInScope],
  )
  const upcomingMeetings = scope ? upcomingList.filter((m) => meetingInScope(m, scope)).length : upcomingList.length
  // Focus on, and the Tasks page points at a circle outside it: go back to
  // "On me", or the list would be empty for no clear reason.
  useEffect(() => {
    if (scope && taskSelection.kind === 'circle' && !scope.has(taskSelection.id)) {
      setTaskSelection({ kind: 'view', view: 'on_me' })
    }
  }, [scope, taskSelection])

  return (
    <div className="flex h-screen flex-col overflow-hidden bg-neutral-950 text-neutral-100">
      {focusCircle && (
        // Focus bar: always on top of the app while Focus is on.
        <div
          role="status"
          className="flex shrink-0 flex-wrap items-center justify-center gap-x-2 bg-emerald-700 px-3 py-1 text-[13px] text-white"
          title="Focus shows only this circle in Chats, Tasks, Meetings and Mentions. Notifications still come from every chat."
        >
          <span className="h-2 w-2 shrink-0 rounded-full ring-1 ring-white/60" style={{ backgroundColor: focusCircle.color }} />
          <span>Focus:</span>
          <button
            onClick={() => openCircle(focusCircle.id)}
            className="max-w-[40vw] truncate font-semibold hover:underline"
            title="Open the circle"
          >
            <bdi>{focusCircle.name}</bdi>
          </button>
          <span aria-hidden>·</span>
          <button onClick={() => setFocusId(null)} className="underline hover:no-underline">
            Exit
          </button>
          <kbd className="hidden rounded border border-white/50 px-1 text-[11px] md:inline">Esc</kbd>
          {/* Visible text, not only a tooltip: touch, keyboard and screen
              reader users must also learn that notifications are not cut. */}
          <span className="text-[12px] text-white/80">
            Notifications still come from every chat.
          </span>
        </div>
      )}
    <div className="flex min-h-0 flex-1 overflow-hidden">
      {showSettings && <MediaSettings onClose={() => setShowSettings(false)} />}
      {showPrivacy && <PrivacySettings onClose={() => setShowPrivacy(false)} />}
      {showSelfProfile && <SelfProfile device={device} onClose={() => setShowSelfProfile(false)} />}
      {showNewsletters && (
        <NewslettersPanel
          onClose={() => setShowNewsletters(false)}
          onOpenChat={(j) => openChat(j)}
        />
      )}
      {showShortcuts && <ShortcutsHelp onClose={() => setShowShortcuts(false)} />}
      {showCompose && (
        <NewChatModal
          contacts={contacts}
          groups={groups}
          selfDevice={device}
          onPick={(jid) => openChat(jid)}
          onClose={() => setShowCompose(false)}
        />
      )}
      {showProfiling && <ProfilingStatusModal onClose={() => setShowProfiling(false)} />}
      {showUnlock && (
        <HiddenLockModal
          onUnlocked={() => setShowUnlock(false)}
          onClose={() => setShowUnlock(false)}
        />
      )}
      {unlockPrompt && (
        <ChatUnlockModal
          chatJID={unlockPrompt.jid}
          contactName={unlockPrompt.name}
          onUnlocked={handleChatUnlocked}
          onClose={() => {
            setUnlockPrompt(null)
            pendingOpenRef.current = null
          }}
        />
      )}
      {/* Right-click "Hide chat…" flow rendered here so it works from the list. */}
      {hideTarget && (
        <HideChatDialog
          jid={hideTarget.jid}
          title={hideTarget.title}
          onDone={() => {
            setHideTarget(null)
            // After hide: stay in the normal list view — drop any unlock token
            // so the user doesn't get flipped into the "private mode" view.
            setHiddenUnlockToken(null)
            bumpTasks()
            reloadCircles()
            window.dispatchEvent(new CustomEvent('wa.unlock-changed'))
          }}
          onClose={() => setHideTarget(null)}
        />
      )}
      {showBriefing && (
        <BriefingModal
            onOpenTask={(id) => {
            setShowBriefing(false)
            openTask(id)
          }}
          onOpenChat={(jid) => {
            setShowBriefing(false)
            openChat(jid)
          }}
          onClose={() => setShowBriefing(false)}
        />
      )}
      {showStarred && (
        <StarredPanel
          onOpenChat={(jid) => openChat(jid)}
          onClose={() => setShowStarred(false)}
        />
      )}
      {showQuickReplies && <QuickRepliesPanel onClose={() => setShowQuickReplies(false)} />}
      {showWorkingHours && <WorkingHours onClose={() => setShowWorkingHours(false)} />}

      {/* WhatsApp's left icon column. Hidden on mobile widths, where the
          list already occupies the whole screen. */}
      <div className={showMainMobile ? 'hidden md:flex' : 'hidden md:flex'}>
        <Rail
          active={railActive}
          onPick={onRailPick}
          onSettings={() => setShowSettings(true)}
          unreadChats={chats.reduce(
            (n, c) =>
              n + (!c.is_archived && !c.is_hidden && c.unread_count > 0 && badgeChatInScope(c.jid) ? 1 : 0),
            0,
          )}
          openTasks={shownTaskCounts ? shownTaskCounts.on_me + shownTaskCounts.asked_by_me + shownTaskCounts.team_client : 0}
          archivedCount={chats.reduce(
            (n, c) => n + (c.is_archived && !c.is_hidden ? 1 : 0),
            0,
          )}
          mentionsCount={mentionsCount}
          upcomingMeetings={upcomingMeetings}
          brokenServices={brokenServices}
          profileName={device?.push_name || 'You'}
          onProfile={() => setShowSelfProfile(true)}
        />
      </div>

      {/* Meetings brings its own list column, so the shared sidebar would be a
          second, empty panel next to it. Mentions and Debugging are single
          scrollable pages with no separate list either. */}
      <aside
        className={
          'w-full shrink-0 flex-col border-r border-neutral-800 md:w-80 ' +
          (tab === 'meetings' || tab === 'debug' || tab === 'mentions'
            ? 'hidden md:hidden '
            : 'md:flex ') +
          (showMainMobile ? 'hidden' : 'flex')
        }
      >
        {/* WhatsApp's list header: a large title on the left, actions on the
            right. The account identity moved to the rail's settings area —
            WA does not repeat it above every list. */}
        <header className="flex items-center justify-between gap-2 px-4 pb-1 pt-3">
          <h1
            className="truncate text-[26px] font-bold leading-tight tracking-[-0.02em] text-neutral-100"
            title={device?.push_name || device?.jid || 'Connected'}
          >
            {tab === 'chats'
              ? 'Chats'
              : tab === 'calls'
                ? 'Calls'
                : tab === 'circles'
                  ? 'Circles'
                  : tab === 'tasks'
                    ? 'Tasks'
                    : 'Contacts'}
          </h1>
          {/* WhatsApp keeps this header to a compose button and an overflow
              menu, so the title has room to breathe. Starred and Status moved
              to the rail; Channels folded into the overflow. Only the compose
              button, the DND toggle and the hidden-chats badge stay out —
              the last two render per-state and are worth one glance. */}
          <div className="flex shrink-0 items-center gap-0.5">
            <HiddenBadge onClick={() => setShowUnlock(true)} />
            <IconButton title="New chat" onClick={() => setShowCompose(true)}>
              <svg viewBox="0 0 24 24" width="18" height="18" fill="none" stroke="currentColor" strokeWidth="1.8" strokeLinecap="round" strokeLinejoin="round">
                <path d="M12 20h9" />
                <path d="M16.5 3.5a2.121 2.121 0 0 1 3 3L7 19l-4 1 1-4z" />
              </svg>
            </IconButton>
            <DndButton
              dndUntil={notifications.dndUntil}
              setDndUntil={notifications.setDndUntil}
              open={dndOpen}
              setOpen={setDndOpen}
            />
            <MoreMenu
              items={[
                {
                  label: 'Channels',
                  icon: (
                    <svg viewBox="0 0 24 24" width="14" height="14" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
                      <path d="M3 11l18-5v12L3 13v-2z" />
                      <path d="M11.6 16.8a3 3 0 1 1-5.8-1.6" />
                    </svg>
                  ),
                  onClick: () => setShowNewsletters(true),
                },
                {
                  label: 'Your profile',
                  icon: (
                    <svg viewBox="0 0 24 24" width="14" height="14" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
                      <path d="M20 21v-2a4 4 0 0 0-4-4H8a4 4 0 0 0-4 4v2" />
                      <circle cx="12" cy="7" r="4" />
                    </svg>
                  ),
                  onClick: () => setShowSelfProfile(true),
                },
                {
                  label: 'Privacy',
                  icon: (
                    <svg viewBox="0 0 24 24" width="14" height="14" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
                      <rect x="3" y="11" width="18" height="11" rx="2" />
                      <path d="M7 11V7a5 5 0 0 1 10 0v4" />
                    </svg>
                  ),
                  onClick: () => setShowPrivacy(true),
                },
                {
                  label: "Today's briefing",
                  icon: (
                    <svg viewBox="0 0 24 24" width="14" height="14" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
                      <line x1="18" y1="20" x2="18" y2="10" />
                      <line x1="12" y1="20" x2="12" y2="4" />
                      <line x1="6" y1="20" x2="6" y2="14" />
                    </svg>
                  ),
                  onClick: () => setShowBriefing(true),
                },
                {
                  label: 'Profiles & AI context',
                  icon: (
                    <svg viewBox="0 0 24 24" width="14" height="14" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
                      <path d="M12 2a5 5 0 0 0-5 5c0 1.5.7 2.8 1.8 3.7C7.1 11.7 6 13.7 6 16v3h12v-3c0-2.3-1.1-4.3-2.8-5.3A5 5 0 0 0 17 7a5 5 0 0 0-5-5z" />
                    </svg>
                  ),
                  onClick: () => setShowProfiling(true),
                },
                {
                  label: 'Media settings',
                  icon: (
                    <svg viewBox="0 0 24 24" width="14" height="14" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
                      <circle cx="12" cy="12" r="3" />
                      <path d="M19.4 15a1.65 1.65 0 0 0 .33 1.82l.06.06a2 2 0 0 1 0 2.83 2 2 0 0 1-2.83 0l-.06-.06a1.65 1.65 0 0 0-1.82-.33 1.65 1.65 0 0 0-1 1.51V21a2 2 0 0 1-4 0v-.09A1.65 1.65 0 0 0 9 19.4a1.65 1.65 0 0 0-1.82.33l-.06.06a2 2 0 0 1-2.83 0 2 2 0 0 1 0-2.83l.06-.06a1.65 1.65 0 0 0 .33-1.82 1.65 1.65 0 0 0-1.51-1H3a2 2 0 0 1 0-4h.09A1.65 1.65 0 0 0 4.6 9a1.65 1.65 0 0 0-.33-1.82l-.06-.06a2 2 0 0 1 0-2.83 2 2 0 0 1 2.83 0l.06.06a1.65 1.65 0 0 0 1.82.33H9a1.65 1.65 0 0 0 1-1.51V3a2 2 0 0 1 4 0v.09a1.65 1.65 0 0 0 1 1.51 1.65 1.65 0 0 0 1.82-.33l.06-.06a2 2 0 0 1 2.83 0 2 2 0 0 1 0 2.83l-.06.06a1.65 1.65 0 0 0-.33 1.82V9a1.65 1.65 0 0 0 1.51 1H21a2 2 0 0 1 0 4h-.09a1.65 1.65 0 0 0-1.51 1z" />
                    </svg>
                  ),
                  onClick: () => setShowSettings(true),
                },
                {
                  label: 'Quick replies',
                  icon: (
                    <svg viewBox="0 0 24 24" width="14" height="14" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
                      <path d="M3 11.5a8.38 8.38 0 0 1 8.5-8.5 8.5 8.5 0 0 1 8.5 8.5 8.38 8.38 0 0 1-8.5 8.5 8.38 8.38 0 0 1-3.8-.9L3 21l1.9-5.7a8.38 8.38 0 0 1-.9-3.8z" />
                    </svg>
                  ),
                  onClick: () => setShowQuickReplies(true),
                },
                {
                  label: 'Working hours',
                  icon: (
                    <svg viewBox="0 0 24 24" width="14" height="14" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
                      <circle cx="12" cy="12" r="10" />
                      <polyline points="12 6 12 12 16 14" />
                    </svg>
                  ),
                  onClick: () => setShowWorkingHours(true),
                },
                { divider: true },
                {
                  label: 'Log out',
                  destructive: true,
                  icon: (
                    <svg viewBox="0 0 24 24" width="14" height="14" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
                      <path d="M9 21H5a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2h4" />
                      <polyline points="16 17 21 12 16 7" />
                      <line x1="21" y1="12" x2="9" y2="12" />
                    </svg>
                  ),
                  onClick: () => api.logout(),
                },
              ]}
            />
          </div>
        </header>

        {notifications.permission === 'default' && !notifications.dismissed && (
          // One-shot prompt to enable native OS notifications. WA's web
          // client does the same up top. Click "Enable" → browser permission
          // dialog → if granted, alerts start firing on the SSE handler.
          // ✕ persists a dismissed flag so it doesn't keep nagging.
          <div className="flex items-center gap-2 border-b border-neutral-800 bg-neutral-900/60 px-3 py-2 text-xs text-neutral-300">
            <svg viewBox="0 0 24 24" width="15" height="15" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true" className="shrink-0 text-neutral-400">
              <path d="M18 8a6 6 0 0 0-12 0c0 7-3 9-3 9h18s-3-2-3-9" />
              <path d="M13.73 21a2 2 0 0 1-3.46 0" />
            </svg>
            <span className="flex-1 leading-snug">Get notified about new messages</span>
            <button
              onClick={notifications.request}
              className="shrink-0 rounded-md px-2 py-1 text-[11px] font-medium text-emerald-300 transition hover:bg-emerald-500/15"
            >
              Enable
            </button>
            <button
              onClick={notifications.dismissBanner}
              title="Dismiss"
              aria-label="Dismiss notification banner"
              className="flex h-6 w-6 shrink-0 items-center justify-center rounded text-neutral-500 transition hover:bg-neutral-800 hover:text-neutral-200"
            >
              <svg viewBox="0 0 24 24" width="13" height="13" fill="none" stroke="currentColor" strokeWidth="2.5" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
                <path d="M18 6 6 18M6 6l12 12" />
              </svg>
            </button>
          </div>
        )}

        <div className="border-b border-neutral-800 px-3 py-2">
          <SearchBar
            // Focus: search still finds everything, but marks what is
            // outside the circle.
            outside={
              focusInfo && chatMapLoaded
                ? (h) =>
                    hitInScope(h, focusInfo.scope, focusInfo.id, chatCircleMap, allTasks) ? null : focusInfo.name
                : undefined
            }
            onPick={(h) => {
              if (h.kind === 'contact' || h.kind === 'group') openChat(h.id)
              else if (h.kind === 'circle') openCircle(parseInt(h.id, 10))
              else if (h.kind === 'task') openTask(parseInt(h.id, 10))
              else if (h.kind === 'message' && h.chat_jid) {
                // Open the chat, then ask MessageThread to scroll to the
                // exact message id. The thread fires jumpToMessage once
                // the row lands in the loaded window — same flash as
                // tapping a quoted-reply chip.
                openChat(h.chat_jid)
                setPendingJumpId({ id: h.id, ts: h.ts })
              }
            }}
          />
        </div>

        {/* No tab row here: the left rail owns navigation, which is how
            WhatsApp does it. Contacts is reached through the compose button
            in the header ("New chat"). Focus is a switch on a circle page. */}

        {tab === 'chats' && <AutoReplyLog onOpenChat={(jid) => openChat(jid)} />}
        {tab === 'chats' && (
          <ChatList
            view={chatView}
            onView={setChatView}
            chats={chats}
            nameMap={nameMap}
            circles={circles}
            focus={focusInfo}
            chatCircles={chatCircleMap}
            selected={selected}
            onOpen={openChat}
            onRequestHide={(jid, title) => setHideTarget({ jid, title })}
            onChanged={() => {
              window.dispatchEvent(new CustomEvent('wa.unlock-changed'))
              reloadCircles()
            }}
          />
        )}
        {tab === 'contacts' && (
          <ContactsPanel
            contacts={contacts}
            activity={activity}
            allTags={tags}
            contactTags={contactTags}
            onTagsChanged={reloadTags}
            onOpen={openContactDM}
          />
        )}
        {tab === 'circles' && (
          <CirclesPanel
            circles={circles}
            counts={circleCounts}
            selected={recoOpen || unassignedOpen ? null : circleId}
            recoActive={recoOpen}
            unassignedActive={unassignedOpen}
            unassignedCount={unassignedCount}
            onOpen={openCircle}
            onOpenReco={openReco}
            onOpenUnassigned={openUnassigned}
            onChanged={reloadCircles}
            onCreated={(c) => {
              reloadCircles()
              openCircle(c.id)
            }}
          />
        )}
        {tab === 'tasks' && (
          <TasksSidebar
            tasks={shownTasks}
            counts={shownTaskCounts}
            circles={circles}
            scope={scope}
            selected={taskSelection}
            onSelect={(s) => {
              setTaskSelection(s)
              setSelectedTask(null) // back to the list when changing scope
            }}
          />
        )}
        {tab === 'calls' && (
          <CallsPanel
            nameMap={nameMap}
            onOpenChat={openChat}
          />
        )}
      </aside>

      <main
        className={
          'min-w-0 flex-1 flex-col ' + (showMainMobile ? 'flex' : 'hidden md:flex')
        }
      >
        {/* Mobile-only back bar: returns to the list pane. Hidden on md+.
            A circle page has its own "‹ Circles" button. */}
        {showMainMobile && !onCirclePage && (
          <button
            onClick={closeMobileDetail}
            className="flex shrink-0 items-center gap-1.5 border-b border-neutral-800 px-3 py-2.5 text-sm text-neutral-300 transition hover:text-neutral-100 md:hidden"
          >
            <svg viewBox="0 0 24 24" width="18" height="18" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
              <path d="M19 12H5M12 19l-7-7 7-7" />
            </svg>
            Back
          </button>
        )}
        <div className="min-h-0 flex-1">
        {recoOpen ? (
          <RecommendationsView onChanged={reloadCircles} onOpenCircle={openCircle} />
        ) : unassignedOpen ? (
          <UnassignedView
            circles={circles}
            onChanged={reloadCircles}
            onOpenCircle={openCircle}
            onOpenReco={openReco}
          />
        ) : tab === 'debug' ? (
          <DebugView />
        ) : tab === 'mentions' ? (
          <MentionsView
            nameMap={nameMap}
            mentionIndex={mentionIndex}
            selfDigits={selfDigits}
            focus={
              focusInfo
                ? {
                    name: focusInfo.name,
                    ready: chatMapLoaded,
                    inScope: (jid) => chatInScope(chatCircleMap[jid], focusInfo.scope),
                  }
                : null
            }
            onOpenChat={openChat}
            onNavigate={navigateToMention}
          />
        ) : tab === 'meetings' ? (
          <MeetingsView
            selectedId={selectedMeeting}
            nameMap={nameMap}
            onOpenCircle={openCircle}
            focus={focusInfo}
            onSelect={setSelectedMeeting}
            onOpenChat={(jid) => {
              setTab('chats')
              setSelected(jid)
            }}
          />
        ) : tab === 'tasks' ? (
          // Tasks tab always shows the tasks main view — never the chat/circle
          // that may still be "selected" from another tab. A selected task
          // (clicked from the list) renders detail with a Back button.
          <TasksView
            tasks={shownTasks}
            loaded={tasksLoaded}
            failed={tasksFailed && !tasksLoaded}
            counts={shownTaskCounts}
            focus={focusInfo}
            circles={circles}
            chats={chats}
            contacts={contacts}
            nameMap={nameMap}
            me={me}
            version={taskVersion}
            selection={taskSelection}
            chips
            selectedTask={selectedTask}
            onSelect={(s) => {
              setTaskSelection(s)
              setSelectedTask(null)
            }}
            onSelectTask={setSelectedTask}
            onChanged={bumpTasks}
            onRetry={loadTasks}
            onOpenChat={openChat}
            onOpenMessage={openTaskMessage}
          />
        ) : tab === 'circles' && circleId != null ? (
          <CircleHome
            circleId={circleId}
            tab={circleTab ?? 'home'}
            circles={circles}
            chats={chats}
            contacts={contacts}
            groups={groups}
            nameMap={nameMap}
            mentionIndex={mentionIndex}
            selfDigits={selfDigits}
            liveMsg={liveMsg}
            allTags={tags}
            contactTags={contactTags}
            allTasks={allTasks}
            me={me}
            taskVersion={taskVersion}
            focusOn={focusId === circleId}
            onFocus={(on) => setFocusId(on ? circleId : null)}
            onVisibleChat={setCircleChat}
            onCirclesChanged={reloadCircles}
            onTagsChanged={reloadTags}
            onTasksChanged={bumpTasks}
            onOpenCircleTasks={openCircleTasks}
            onOpenTasksPage={() => {
              setSelectedTask(null)
              setTaskSelection({ kind: 'view', view: 'unsorted' })
              setTab('tasks')
            }}
            onOpenMeeting={openMeeting}
            onOpenChatTasks={openChatTasks}
            onSent={(m) => setChats((prev) => bumpChat(prev, m, selectedRef.current))}
            onBack={() => navigate({ kind: 'circles' })}
            onDeleted={() => navigate({ kind: 'circles' }, { replace: true })}
          />
        ) : tab === 'circles' ? (
          <CirclesEmpty />
        ) : selected ? (
          <div className="@container/chat relative flex h-full min-h-0">
          <div className="min-w-0 flex-1">
          <MessageThread
            jid={selected}
            chats={extraChats[selected] ? [...chats, extraChats[selected]] : chats}
            nameMap={nameMap}
            mentionIndex={mentionIndex}
            selfDigits={selfDigits}
            liveMsg={liveMsg}
            circles={circles}
            allTags={tags}
            contactTags={contactTags}
            initialDraft={chatDrafts[selected] || ''}
            onDraftConsumed={() => consumeChatDraft(selected)}
            onCirclesChanged={reloadCircles}
            onTagsChanged={reloadTags}
            onOpenMeeting={meetingsOn ? openMeeting : undefined}
            onOpenTask={openTask}
            onTasksChanged={bumpTasks}
            onOpenChatTasks={openChatTasks}
            onOpenChat={openChat}
            onOpenCircle={openCircle}
            pendingJumpId={pendingJumpId}
            onJumpHandled={() => setPendingJumpId(null)}
            onSent={(m) => setChats((prev) => bumpChat(prev, m, selectedRef.current))}
            openTaskCount={chatTaskCount}
            tasksPanelOpen={chatTasksOpen}
            onToggleTasksPanel={() => setChatTasksOpen((v) => !v)}
          />
          </div>
          {chatTasksOpen && (
            <ChatTasksPanel
              key={selected}
              jid={selected}
              title={chatTitleFor(selected)}
              version={taskVersion}
              chats={chats}
              contacts={contacts}
              circles={circles}
              nameMap={nameMap}
              me={me}
              onClose={() => setChatTasksOpen(false)}
              onChanged={bumpTasks}
              onOpenChat={openChat}
              onOpenMessage={openTaskMessage}
            />
          )}
          </div>
        ) : (
          <EmptyState />
        )}
        </div>
      </main>
    </div>
    </div>
  )
}

// bumpChat moves a chat to the top with the new timestamp; increments unread if
// it is not the currently open chat. Adds the chat if unseen.
function bumpChat(chats: Chat[], m: Message, selected: string | null): Chat[] {
  const preview: ChatPreview = {
    chat_jid: m.chat_jid,
    sender: m.sender,
    sender_name: m.sender_name,
    push_name: m.push_name,
    content: m.content,
    media_type: m.media_type || '',
    media_caption: m.media_caption || '',
    is_from_me: m.is_from_me,
    is_group: m.is_group,
    is_deleted: !!m.is_deleted,
    timestamp: m.timestamp,
  }
  const idx = chats.findIndex((c) => c.jid === m.chat_jid)
  let next = [...chats]
  if (idx >= 0) {
    const c = { ...next[idx] }
    c.last_message_at = m.timestamp
    c.last_message = preview
    if (m.chat_jid !== selected && !m.is_from_me) c.unread_count = (c.unread_count || 0) + 1
    next.splice(idx, 1)
    next.unshift(c)
  } else {
    next.unshift({
      jid: m.chat_jid,
      name: m.chat_name || '',
      chat_type: '',
      last_message_at: m.timestamp,
      unread_count: m.chat_jid !== selected && !m.is_from_me ? 1 : 0,
      is_archived: false,
      is_pinned: false,
      is_muted: false,
      last_message: preview,
    })
  }
  return next
}

function IconButton({
  children,
  title,
  onClick,
}: {
  children: React.ReactNode
  title: string
  onClick: () => void
}) {
  return (
    <button
      title={title}
      onClick={onClick}
      className="flex h-8 w-8 items-center justify-center rounded-lg text-neutral-400 transition hover:bg-neutral-800 hover:text-neutral-100"
    >
      {children}
    </button>
  )
}

// MoreMenu is the kebab (⋮) overflow inside the sidebar header. Holds the
// less-frequently-tapped actions (Profile, Privacy, Settings, …) so the
// row fits in the 320 px sidebar without wrapping.
type MoreItem =
  | { divider: true }
  | {
      label: string
      icon: React.ReactNode
      onClick: () => void
      destructive?: boolean
      divider?: undefined
    }
function MoreMenu({ items }: { items: MoreItem[] }) {
  const [open, setOpen] = useState(false)
  return (
    <div className="relative">
      <button
        onClick={() => setOpen((v) => !v)}
        title="More"
        aria-label="More"
        aria-expanded={open}
        className={
          'flex h-8 w-8 items-center justify-center rounded-lg transition ' +
          (open
            ? 'bg-neutral-800 text-neutral-100'
            : 'text-neutral-400 hover:bg-neutral-800 hover:text-neutral-100')
        }
      >
        {/* Vertical 3-dot kebab */}
        <svg viewBox="0 0 24 24" width="16" height="16" fill="currentColor" aria-hidden="true">
          <circle cx="12" cy="5" r="1.6" />
          <circle cx="12" cy="12" r="1.6" />
          <circle cx="12" cy="19" r="1.6" />
        </svg>
      </button>
      {open && (
        <>
          {/* Click-away catcher dismisses on any outside click. */}
          <div
            onClick={() => setOpen(false)}
            className="fixed inset-0 z-30"
            aria-hidden="true"
          />
          <div className="absolute right-0 top-full z-40 mt-1 w-52 overflow-hidden rounded-lg border border-neutral-700 bg-neutral-900 shadow-2xl shadow-black/60">
            {items.map((it, i) =>
              it.divider ? (
                <div key={'d' + i} className="my-1 h-px bg-neutral-800" />
              ) : (
                <button
                  key={it.label}
                  onClick={() => {
                    it.onClick()
                    setOpen(false)
                  }}
                  className={
                    'flex w-full items-center gap-2.5 px-3 py-2 text-left text-xs transition hover:bg-neutral-800 ' +
                    (it.destructive ? 'text-red-300' : 'text-neutral-200')
                  }
                >
                  <span
                    className={
                      'flex h-5 w-5 shrink-0 items-center justify-center ' +
                      (it.destructive ? 'text-red-300' : 'text-neutral-400')
                    }
                  >
                    {it.icon}
                  </span>
                  {it.label}
                </button>
              ),
            )}
          </div>
        </>
      )}
    </div>
  )
}

// DndButton is the 🌙 Do Not Disturb toggle in the sidebar header. Tap to
// open a small popover of duration choices (1h / 8h / Until tomorrow);
// pick one and notifications + the audio ding both go silent until the
// deadline. While DND is on the icon swaps to amber + the title shows
// the time it ends so the user knows what they've committed to. Tapping
// it again while active turns DND off immediately.
function DndButton({
  dndUntil,
  setDndUntil,
  open,
  setOpen,
}: {
  dndUntil: number
  setDndUntil: (ts: number) => void
  open: boolean
  setOpen: (v: boolean) => void
}) {
  const ref = useRef<HTMLDivElement>(null)
  useEffect(() => {
    if (!open) return
    function onDown(e: MouseEvent) {
      if (!ref.current?.contains(e.target as Node)) setOpen(false)
    }
    function onKey(e: KeyboardEvent) {
      if (e.key === 'Escape') setOpen(false)
    }
    window.addEventListener('mousedown', onDown)
    window.addEventListener('keydown', onKey)
    return () => {
      window.removeEventListener('mousedown', onDown)
      window.removeEventListener('keydown', onKey)
    }
  }, [open, setOpen])

  const active = dndUntil > 0 && dndUntil > Math.floor(Date.now() / 1000)
  const title = active
    ? `Do Not Disturb · until ${new Date(dndUntil * 1000).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' })} — tap to turn off`
    : 'Do Not Disturb'

  function set(hours: number) {
    if (hours <= 0) {
      setDndUntil(0)
    } else {
      const end = Math.floor(Date.now() / 1000) + Math.round(hours * 3600)
      setDndUntil(end)
    }
    setOpen(false)
  }

  // "Until tomorrow" = end of today (23:59:59 local). If the user picks it
  // late at night they probably mean "until I wake up tomorrow" — close
  // enough; we'd need an explicit wake-time UI to do better.
  function untilTomorrow() {
    const d = new Date()
    d.setHours(23, 59, 59, 999)
    setDndUntil(Math.floor(d.getTime() / 1000))
    setOpen(false)
  }

  return (
    <div ref={ref} className="relative">
      <button
        title={title}
        onClick={() => {
          // Toggle off in one click if already active; otherwise open the
          // duration picker so the user sets a deadline.
          if (active) set(0)
          else setOpen(!open)
        }}
        className={
          'flex h-8 w-8 items-center justify-center rounded-lg transition ' +
          (active
            ? 'bg-amber-500/20 text-amber-300 hover:bg-amber-500/30'
            : 'text-neutral-400 hover:bg-neutral-800 hover:text-neutral-100')
        }
      >
        <svg viewBox="0 0 24 24" width="16" height="16" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
          <path d="M21 12.79A9 9 0 1 1 11.21 3 7 7 0 0 0 21 12.79z" />
        </svg>
      </button>
      {open && !active && (
        <div className="absolute right-0 top-full z-40 mt-1 w-44 rounded-xl border border-neutral-700 bg-neutral-900 py-1 text-sm shadow-2xl shadow-black/60">
          <button onClick={() => set(1)} className="block w-full px-3 py-1.5 text-left text-neutral-200 transition hover:bg-neutral-800">
            For 1 hour
          </button>
          <button onClick={() => set(8)} className="block w-full px-3 py-1.5 text-left text-neutral-200 transition hover:bg-neutral-800">
            For 8 hours
          </button>
          <button onClick={untilTomorrow} className="block w-full px-3 py-1.5 text-left text-neutral-200 transition hover:bg-neutral-800">
            Until tomorrow
          </button>
        </div>
      )}
    </div>
  )
}


function CirclesEmpty() {
  return (
    <div className="flex h-full flex-col items-center justify-center gap-2 px-6 text-center">
      <h2 className="text-base font-semibold text-neutral-200">Pick a circle</h2>
      <p className="mx-auto max-w-xs text-sm text-neutral-400">
        Each circle has its own page: what needs you, tasks, meetings, chats and people.
      </p>
    </div>
  )
}

function EmptyState() {
  return (
    <div className="flex h-full flex-col items-center justify-center gap-5 px-6 text-center">
      <div className="flex h-20 w-20 items-center justify-center rounded-full bg-neutral-900 text-neutral-600 ring-1 ring-neutral-800">
        <svg viewBox="0 0 24 24" width="36" height="36" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
          <path d="M21 11.5a8.38 8.38 0 0 1-.9 3.8 8.5 8.5 0 0 1-7.6 4.7 8.38 8.38 0 0 1-3.8-.9L3 21l1.9-5.7a8.38 8.38 0 0 1-.9-3.8 8.5 8.5 0 0 1 4.7-7.6 8.38 8.38 0 0 1 3.8-.9h.5a8.48 8.48 0 0 1 8 8v.5z" />
        </svg>
      </div>
      <div className="space-y-1.5">
        <h2 className="text-base font-semibold text-neutral-200">Your messages</h2>
        <p className="mx-auto max-w-xs text-sm leading-relaxed text-neutral-500">
          Select a chat to read and reply. Your conversations stay in sync with your phone.
        </p>
      </div>
    </div>
  )
}
