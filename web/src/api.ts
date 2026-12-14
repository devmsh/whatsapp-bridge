// REST + SSE client for the WhatsApp Bridge API.
// In dev, Vite proxies /api to the Go bridge on :8082.
// In production, the SPA is served by the bridge itself (same origin).

export type AuthStateName =
  | 'connecting'
  | 'logged_out'
  | 'qr'
  | 'pairing'
  | 'connected'
  | 'error'

export interface DeviceInfo {
  jid: string
  lid?: string
  push_name?: string
  platform?: string
  business_name?: string
}

export interface AuthState {
  state: AuthStateName
  qr_code?: string
  error?: string
  device?: DeviceInfo
  updated_at: number
}

export interface SyncProgress {
  history_batches: number
  last_sync_type?: string
  last_batch_at: number
  offline_total: number
  offline_done: number
  initial_sync_done: boolean
  updated_at: number
}

export type SyncPhase = 'starting' | 'receiving' | 'idle' | 'offline'

export interface SyncStatus {
  connected: boolean
  receiving: boolean
  phase: SyncPhase
  progress: SyncProgress
  counts: { messages: number; chats: number; contacts: number }
}

// AIEngine is which engine does the AI work (tasks, meetings) and the model
// each engine uses. ready is false when the engine cannot answer now.
export interface AIEngine {
  engine: string
  model: string
  engines: string[]
  ollama_model: string
  claude_model: string
  claude_models: string[]
  ready: boolean
  ready_error?: string
}

// HiddenStorage is the "don't save hidden chats" switch. purged is only set
// right after the switch was turned on.
export interface HiddenStorage {
  no_save: boolean
  hidden_count: number
  purged?: { chats: number; messages: number; other_rows: number; files_deleted: number; bytes_freed: number }
}

export interface MediaPolicy {
  images: boolean
  video: boolean
  audio: boolean
  documents: boolean
  stickers: boolean
  max_size_mb: number
}

export interface HistorySettings {
  period: string
  options: string[]
  note?: string
}

// ChatEvent mirrors the bridge's db.EventLog row — one structured
// protocol-level event scoped to a chat. event_type today is one of:
//   "ephemeral_setting" — disappearing-messages timer changed; `data` is
//                         JSON like `{"timer": 604800}` (seconds).
// More event types (group_added, group_left, etc) are planned upstream.
export interface ChatEvent {
  id: number
  event_type: string
  jid: string
  actor_jid?: string
  data?: string
  timestamp: number
}

// RecentSticker is one row in the composer's sticker tray — a bridge
// path + MIME + when it was last seen. Path is store-relative (e.g.
// "store/stickers/abc.webp"); mediaURL() turns it into a real URL.
export interface RecentSticker {
  path: string
  mime: string
  timestamp: number
}

// Newsletter mirrors the bridge's db.Newsletter row — one WA "channel"
// the user follows. JID ends in @newsletter; VerificationState is
// "VERIFIED" on the green-check ones, "" otherwise.
export interface Newsletter {
  jid: string
  name: string
  description?: string
  subscriber_count: number
  verification_state?: string
  picture_id?: string
  picture_url?: string
  invite_code?: string
  role?: string
  muted?: string
  state?: string
  creation_time?: number
  updated_at: number
}

// LinkedDevice is one row in the WA Settings → Linked devices list — a
// JID with the bare booleans the UI needs to render a "this is the
// primary phone" / "this is the current session" badge.
export interface LinkedDevice {
  jid: string
  is_primary: boolean
  is_current: boolean
}
export interface LinkedDevicesResponse {
  current: string
  devices: LinkedDevice[]
}

// PrivacySettings mirrors whatsmeow's types.PrivacySettings — every field is
// one of a small string enum. Empty string = WA hasn't synced it yet (we
// surface as "Default" in the UI). See api.privacy() for the value set per
// field.
export interface PrivacySettings {
  GroupAdd: string
  LastSeen: string
  Status: string
  Profile: string
  ReadReceipts: string
  CallAdd: string
  Online: string
  Messages: string
}

export interface ChatPreview {
  chat_jid: string
  sender: string
  sender_name: string
  push_name: string
  content: string
  media_type: string
  media_caption: string
  is_from_me: boolean
  is_group: boolean
  is_deleted: boolean
  timestamp: number
}

export interface Chat {
  jid: string
  name: string
  chat_type: string
  last_message_at: number
  unread_count: number
  is_archived: boolean
  is_pinned: boolean
  is_muted: boolean
  is_hidden?: boolean // only true when returned in unlocked "private mode"
  last_message?: ChatPreview
  // Count of @-mentions of the current user inside this chat's unread
  // window. Used by the chat list to render the small '@' badge next to
  // the unread count, so a ping in a busy chat is obvious before opening
  // it. Absent (or 0) means no pending mentions.
  unread_mentions?: number
  // Mute end-time as a Unix second; 0 / absent = unmuted or muted "Always"
  // (no expiry). Bridge returns it on every chat row but most UIs only
  // need is_muted — kept here for the rare countdown surface.
  muted_until?: number
  // Disappearing-messages timer in seconds: 0 = off, 86400 = 24h,
  // 604800 = 7d, 7776000 = 90d. WA only accepts those four values; the
  // bridge round-trips them via PUT /chats/{jid}/disappearing.
  disappearing_timer?: number
}

export interface Reaction {
  message_id: string
  chat_jid: string
  sender: string
  sender_name: string
  emoji: string
  timestamp: number
}

export interface Message {
  id: string
  chat_jid: string
  sender: string
  sender_name: string
  push_name: string
  content: string
  timestamp: number
  is_from_me: boolean
  is_group: boolean
  message_type: string
  is_deleted?: boolean
  is_edit?: boolean
  is_forwarded?: boolean
  // Hop count for forwarded messages. WA's misinformation-warning surface
  // bumps the "Forwarded" chip to "Forwarded many times" once this hits 4
  // (or higher) — i.e. the message has been forwarded through 4+ hops since
  // it was originally composed. Absent / 0 for non-forwarded messages.
  forward_score?: number
  // True when WA flagged this message with the ephemeral bit — i.e. it was
  // sent inside a chat with disappearing-messages on. Cosmetic only on the
  // client (WA mobile shows a small clock badge under the bubble).
  is_ephemeral?: boolean
  // True when this is a view-once media message — the recipient can open
  // the photo / video once and then it self-destructs. The bridge captures
  // the media before that happens; we still render the "🔥 View once"
  // badge so the user knows the sender intended one-time viewing.
  is_view_once?: boolean
  media_type?: string
  media_path?: string
  media_mime?: string
  media_size?: number
  media_caption?: string
  media_filename?: string
  thumbnail_path?: string
  reply_to_id?: string
  reply_to_sender?: string
  reply_to_content?: string
  reactions?: Reaction[]
  chat_name?: string
  // When non-empty, this message is a WA poll. The full poll body
  // (question, options, votes) lives on /api/v2/polls/{id}; the bubble
  // fetches it lazily and renders the vote UI inline.
  poll_id?: string

  // AI-derived (only present when the media-understanding worker has run):
  transcript?: string         // voice-note transcript via whisper
  media_description?: string  // image caption via vision

  // Delivery state for our own outgoing messages (is_from_me=true). Absent on
  // received messages. Maps to WhatsApp's tick UX:
  //   sent      — accepted by server, no receipt yet (single grey ✓)
  //   delivered — receipt arrived from recipient device (double grey ✓✓)
  //   read      — recipient (or a group participant) opened the chat (blue ✓✓)
  //   played    — voice / video media playback receipt observed (blue ✓✓)
  status?: 'sent' | 'delivered' | 'read' | 'played'

  // True when the user has bookmarked this message via the Star action.
  // Returned by /messages (per-chat) and /starred (global).
  is_starred?: boolean
  // Unix seconds — only populated on the /starred global list.
  starred_at?: number

  // WA LocationMessage payload. Present whenever message_type is "location"
  // — both for our own /send-location echoes and for messages received via
  // the SSE stream. (lat, lng) are mandatory at the protocol level so they
  // come together; name / address are the "title / subtitle" lines WA
  // renders inside the location bubble.
  latitude?: number
  longitude?: number
  location_name?: string
  location_address?: string

  // WA ContactMessage payload (vCard share). The bridge stashes the
  // displayed name and the raw vCard body so the bubble can render a
  // "Contact card" chip with download / open / save actions.
  vcard_name?: string
  vcard_data?: string
}

// Mention is one @-mention of the current user, with a little context: the
// message right before and right after it in that chat (or two before, when
// the mention is the last message in the chat — there's nothing after it
// yet). Returned by GET /api/v2/mentions.
export interface Mention extends Message {
  chat_name?: string
  context_before?: Message[]
  context_after?: Message[]
}

// One row per (message, recipient, receipt-type) — what GET
// /api/v2/messages/{id}/receipts returns. receipt_type maps to WA's
// receipt state: "" (delivered), "read", "played" (audio/video).
export interface MessageReceipt {
  message_id: string
  chat_jid: string
  sender_jid: string
  receipt_type: '' | 'read' | 'played' | string
  timestamp: number
}

// One row per whatsmeow call event the bridge has observed (offer /
// accept / reject / terminate / timeout). A single real-world call usually
// shows up as several rows sharing call_id; the UI groups them by call_id
// to summarise "answered", "declined", or "missed".
export interface CallEvent {
  call_id: string
  from_jid: string
  timestamp: number
  call_creator?: string
  group_jid?: string
  event_type: string
  remote_platform?: string
  remote_version?: string
  data?: string
}

// Poll body — fetched on demand for any Message whose poll_id is set.
// `options` is a JSON-encoded array of strings (the bridge stores it as a
// blob, callers parse). `max_selections` = 1 → single-choice, > 1 →
// multi-choice up to that many.
export interface Poll {
  message_id: string
  chat_jid: string
  question: string
  options: string
  max_selections: number
  created_at: number
}

// One row per voter — selected_options is a JSON-encoded string[]. The
// bridge upserts so the latest vote per voter replaces older ones.
export interface PollVote {
  poll_message_id: string
  poll_chat_jid: string
  voter_jid: string
  selected_options: string
  timestamp: number
}

export interface PollDetail {
  poll: Poll
  votes: PollVote[] | null
}

export interface Contact {
  jid: string
  lid?: string
  phone?: string
  name: string
  push_name?: string
  business_name?: string
  /** WA-verified business name (green-check). Same field as the one on the
   *  ContactFull return — surfaced here too so the contact-list rendering can
   *  prefer it ahead of business_name / push_name when picking a label. */
  verified_name?: string
  is_business?: boolean
  // True when this contact's DM is in hidden_chats. The UI uses this to
  // trigger a per-chat fingerprint unlock when the user clicks a mention chip
  // for a hidden contact, without flipping the whole UI into private mode.
  is_hidden?: boolean
}

export interface Group {
  jid: string
  name: string
}

// GroupJoinRequest mirrors whatsmeow's types.GroupParticipantRequest — one
// user who tapped an invite link and is waiting for an admin to approve or
// reject. JID is the requester (phone-form), RequestedAt is the ISO time
// the request landed (so the UI can show "asked 2h ago").
export interface GroupJoinRequest {
  JID: string
  RequestedAt: string
}

// GroupFull is the richer object behind GET /api/v2/groups/{jid} — pulled
// from the bridge's local db.Group row. Exposes the admin-managed flags
// (is_announce, is_locked) so the Group info modal can render them.
export interface GroupFull {
  jid: string
  name: string
  topic?: string
  is_announce?: boolean
  is_locked?: boolean
  disappearing_timer?: number
  participants?: GroupParticipant[]
}

// GroupParticipant mirrors the bridge's GroupParticipant row, surfaced via
// GET /api/v2/groups/{jid}/participants. Used by the composer's @-picker.
export interface GroupParticipant {
  jid: string
  lid?: string
  phone?: string
  is_admin: boolean
  is_super_admin: boolean
  display_name?: string
}

// PresenceEntry mirrors the presence_cache row the bridge stores from
// whatsmeow's events.Presence / events.ChatPresence streams.
//   status = 'available' | 'unavailable' | 'composing' | 'paused'
//   last_seen — Unix seconds when the contact was last seen online.
//     0 when the contact has hidden last-seen via WhatsApp's privacy
//     settings (the UI should render nothing rather than 'last seen never').
//   updated_at — Unix seconds the bridge last refreshed this entry.
//     Used to age out stale 'composing' / 'available' (presence beacons
//     stop arriving when the contact closes WhatsApp; without freshness
//     we'd keep showing 'online' forever).
export interface PresenceEntry {
  jid: string
  status: 'available' | 'unavailable' | 'composing' | 'paused' | string
  last_seen?: number
  updated_at: number
}

export interface ChatStat {
  chat_jid: string
  count: number
  last_message_at: number
}

export type MemberType = 'group' | 'contact' | 'circle'

export interface Circle {
  id: number
  name: string
  color: string
  notes?: string
  created_at: number
  updated_at: number
  member_count: number
  keywords?: string[]
  child_circles?: number[]
  parent_ids?: number[] // direct parent-circle ids; empty for top-level
  /** Unix seconds when the circle was archived; 0 or missing = active. */
  archived_at?: number
  /** Per-row counts for the circle tree. Not sent yet: the circle home API adds them. */
  counts?: { needs_you?: number; open_tasks?: number }
  /** Unix seconds of the next meeting, when the API sends it. */
  next_meeting_at?: number | null
}

// --- The circle home page: GET /api/v2/circles/{id}/home?subs=1|0 ---
// See internal/db/circle_home.go for the source of each field.

export interface HomeRef {
  id: number
  name: string
  color: string
}

export interface HomeTaskCounts {
  total: number
  on_me: number
  asked_by_me: number
  team_client: number
}

export interface HomeCounts {
  needs_you: number
  open_tasks: HomeTaskCounts
  maybe_done: number
  meetings_next_14d: number
  active_chats_30d: number
}

export interface HomeChild extends HomeRef {
  counts: HomeCounts
}

export type NeedKind = 'overdue' | 'awaiting_reply' | 'due_today' | 'maybe_done' | 'mention'

export interface NeedItem {
  kind: NeedKind
  score: number
  task_id?: number
  title: string
  chat_jid?: string
  chat_name?: string
  ts: number
  count?: number
}

export interface HomeMeeting {
  id: number
  title: string
  status: string
  review_status: string
  starts_at: number
  origin_chat_jid: string
}

export interface HomeChat {
  jid: string
  name: string
  kind: 'group' | 'dm'
  via: 'group' | 'manual' | 'computed'
  last_message_at: number
  unread_count: number
  archived: boolean
  awaiting_reply?: boolean
}

export interface HomePerson {
  jid: string
  name: string
  circle_id?: number
  manual?: boolean
  other_circles: string[]
}

export interface CircleHome {
  circle: Circle
  subs: boolean
  breadcrumb: HomeRef[]
  children: HomeChild[]
  counts: HomeCounts
  needs_you: NeedItem[]
  tasks: Task[]
  meetings: { upcoming: HomeMeeting[]; recent: HomeMeeting[]; no_time: HomeMeeting[] }
  chats: { active: HomeChat[]; quiet: HomeChat[] }
  people: { fully_in: HomePerson[]; shared: HomePerson[] }
  digest: { date: number; age_days: number } | null
  stale: boolean
  last_activity: number
}

export interface MemberSuggestion {
  type: 'group' | 'contact'
  ref: string
  label: string
  keyword: string
}

// UnassignedChat is one row of the virtual "Unassigned" circle: a live group or
// person not sorted into a circle yet. `kind` doubles as the member_type to
// send when filing it. `recent_count` is messages in the last 30 days, which is
// what the list is ranked by.
export interface UnassignedChat {
  kind: 'group' | 'contact'
  jid: string
  name: string
  message_count: number
  recent_count: number
  last_message_at?: number
  participants: number
}

export interface UnassignedResponse {
  count: number
  groups: UnassignedChat[]
  people: UnassignedChat[]
}

// A meeting: something arranged in advance, with people, a purpose, and a life
// before and after it. Not a task with a date — see internal/db/schema.go.
export interface MeetingParticipant {
  jid: string
  name?: string
  role: string
  rsvp: string
  note?: string
}

export interface MeetingItem {
  id: number
  meeting_id: number
  kind: 'agenda' | 'requirement' | 'next_step'
  text: string
  done: boolean
  owner_jid?: string
  task_id?: number
  position: number
}

export interface MeetingMessage {
  chat_jid: string
  message_id: string
  role: string
}

export interface Meeting {
  id: number
  title: string
  purpose?: string
  status: 'proposed' | 'confirmed' | 'held' | 'cancelled' | 'lapsed' | 'resolved'
  starts_at?: number
  ends_at?: number
  /** JSON array of slots still being argued over, when no time is agreed. */
  time_options?: string
  mode?: 'online' | 'in_person' | 'hybrid'
  location?: string
  location_url?: string
  location_lat?: number
  location_lng?: number
  link?: string
  link_code?: string
  notes?: string
  prepares_meeting_id?: number
  recurrence?: string
  source: string
  origin_chat_jid?: string
  confidence?: number
  review_status: string
  created_at: number
  updated_at: number
  participants?: MeetingParticipant[]
  items?: MeetingItem[]
  messages?: MeetingMessage[]
  /** Derived, never set by hand: the circles of the chats and people involved. */
  circles?: Circle[]
  /** Messages in this meeting's chats up to this time were already read for
      changes. 0 means never checked. */
  checked_ts?: number
  /** When the message that caused this meeting was SENT (not when the engine
      found it). Falls back to created_at on the server when unknown. */
  origin_ts?: number
  /** Every change made to this meeting since it was found, newest first. */
  changes?: MeetingChange[]
}

// One change to a meeting: what field, old and new value, why, and where it
// came from. Written by the "what changed?" pass, a status rule, or a person.
export interface MeetingChange {
  id: number
  meeting_id: number
  field: string
  old_value: string
  new_value: string
  note: string
  source: 'model' | 'rule' | 'user'
  chat_jid: string
  message_id: string
  run_id: string
  created_at: number
}

// Status of the background pass that re-reads chats for meeting changes.
export interface MeetingsRefreshStatus {
  running: boolean
  run_id: string
  waiting_chats: number
  last?: {
    chats: number
    calls: number
    changes: number
    lapsed: number
    finished_at: number
  }
}

// A recently-started chat that reads like an introduction — someone you just
// met, before the relationship has a shape. A different axis from circles.
export interface IntroChat {
  jid: string
  name: string
  message_count: number
  first_message_at: number
  last_message_at?: number
  score: number
  signals: string[]
  tagged: boolean
}

export interface CircleSuggestions {
  context: string
  suggestions: MemberSuggestion[]
}

export interface Tag {
  id: number
  name: string
  color: string
  created_at: number
}

// archived: an open task with no action for 90 days. The server's daily
// sweep sets it. The normal task list leaves archived tasks out.
export type TaskStatus = 'open' | 'in_progress' | 'done' | 'cancelled' | 'archived'
export type TaskReviewStatus = 'pending_review' | 'accepted' | 'rejected'

export interface Task {
  id: number
  title: string
  description: string
  status: TaskStatus
  priority: string
  assignee_jid: string
  creator_jid: string
  due_at: number
  completed_at: number
  origin_chat_jid: string
  origin_message_id: string
  review_status: TaskReviewStatus
  parent_id?: number | null
  created_at: number
  updated_at: number
  archived_at?: number // when the sweep archived it (0 = not archived)
  revived_at?: number // when the user brought it back (0 = never)
  requested_at?: number // when the work was asked (origin message time)
  message_count: number
  circle_ids?: number[]
  /** circle_ids plus every circle above them (a sub-circle's task also
      belongs to its parents). Circle filters and counts use this. */
  circle_ids_all?: number[]
  /** The same circles as circle_ids, with how each link was made. */
  circle_links?: TaskCircleLink[]
  // Who must act ('' = unknown, e.g. an old manual task).
  kind: TaskKind
  owner_name: string // the assignee's name ('' when nobody)
  requester_name: string // the creator's name
  chat_name: string // the origin chat's name
  items: string[] // the "- " lines of the description
  evidence: string // the words that caused an extracted task
  engine: string
  confidence: number
  // Proof the task may be finished, waiting for a yes or no. null when none.
  maybe_done?: MaybeDone | null
}

// MaybeDone: the completion check found proof it was not sure of (0.5 to
// 0.8). The task stays open until the user says yes or no.
export interface MaybeDone {
  chat_jid: string
  message_id: string
  confidence: number
  evidence: string
  ts: number // the message time (0 when not stored)
  sender_name: string
  is_from_me: boolean
}

// TaskCircleLink is one task-to-circle link. Only 'manual' links (pinned by
// the user) can be unpinned; the others come back on the next recompute.
export interface TaskCircleLink {
  circle_id: number
  source: 'chat' | 'person' | 'ai' | 'manual' | 'legacy' | string
  confidence?: number
}

// ChatCirclesInfo: the circles of one chat. A group: the circles that hold
// it. A DM: the circle its person is fully in. A shared DM (the person is in
// several circles) belongs to none: shared is true and circle_ids lists the
// circles the person appears in.
export interface ChatCirclesInfo {
  jid: string
  kind: 'group' | 'dm'
  shared: boolean
  circle_ids: number[]
}

export type TaskKind = 'on_me' | 'asked_by_me' | 'team_client' | ''

// GET /api/v2/tasks/counts — numbers for the Tasks sidebar. Open tasks only
// for the three kinds; due_soon is the next 3 days.
export interface TaskCounts {
  on_me: number
  asked_by_me: number
  team_client: number
  done: number
  not_a_task: number
  archived: number // tasks the 90-day sweep archived
  overdue: number
  due_soon: number
  maybe_done: number // open tasks with proof waiting for a yes or no
}

// GET /api/v2/me — the account owner in both forms.
export interface Me {
  own_jid: string
  own_lid: string
}

export interface TaskMessageLink {
  task_id: number
  chat_jid: string
  message_id: string
  role: string
  added_at: number
  sender?: string
  sender_name?: string
  push_name?: string
  content?: string
  timestamp?: number
  is_from_me?: boolean
  is_group?: boolean
  media_type?: string
  media_path?: string
}

export interface TaskDetail {
  task: Task
  messages: TaskMessageLink[]
}

// One past extraction run, read from the Agent SDK session store (no DB).
export interface ExtractionRun {
  session_id: string
  title: string
  first_prompt: string
  last_modified: number
  created_at: number
}

// A live extraction-run event (parsed from the sidecar's stderr).
export interface ExtractionRunEvent {
  ts: number
  seq: number
  kind: 'tool' | 'text' | 'info' | 'result' | 'error'
  name?: string
  text?: string
}

export type ExtractionRunStatus = 'starting' | 'running' | 'done' | 'failed' | 'cancelled'

// Live run state from GET /api/v2/extractions/runs/{id}.
export interface ExtractionRunState {
  id: string
  kind: 'chat' | 'circle'
  subject: string
  label: string
  status: ExtractionRunStatus
  started_at: number
  ended_at?: number
  session_id?: string
  created?: number
  summary?: string
  error?: string
  events?: ExtractionRunEvent[]
}

// One step in a run's transcript: agent reasoning, a tool call, or its result.
export interface ExtractionStep {
  type: 'assistant_text' | 'text' | 'tool_use' | 'tool_result'
  text?: string
  name?: string
  input?: unknown
  is_error?: boolean
  content?: string
}

export type ProfileEntityType = 'circle' | 'group' | 'contact'

// An AI-written (and user-editable) purpose description for an entity.
export interface EntityProfile {
  entity_type: ProfileEntityType
  entity_ref: string
  description: string
  source: 'auto' | 'manual'
  msg_count_at_gen: number
  status: 'pending' | 'ok' | 'empty' | 'error'
  error?: string
  generated_at: number
  updated_at: number
}

export interface ProfileStats {
  total: number
  ok: number
  empty: number
  error: number
  pending: number
  manual: number
  stale: number
  queue_size: number
}

export interface ProfilesStatus {
  stats: ProfileStats
  active: string[]
  enabled: boolean
}

// Daily briefing — AI-written digest of tasks + recent signal + awaiting-reply.
export interface BriefingTask {
  id: number
  title: string
  priority: string
  status: string
  assignee?: string
  assignee_jid?: string
  due_at?: number
  circle_name?: string
}

export interface BriefingChat {
  jid: string
  name: string
  last_active_at: number
  new_messages: number
  narrative?: string
}

export interface BriefingAwaiting {
  jid: string
  name: string
  last_message_at: number
  last_from_name: string
  preview?: string
}

export interface BriefingPayload {
  for_date: string
  generated_at: number
  summary: string
  today: BriefingTask[]
  overdue: BriefingTask[]
  signal_chats: BriefingChat[]
  awaiting_reply: BriefingAwaiting[]
  stats_tasks_open: number
}

// Stored briefing row (the "data" field is BriefingPayload JSON).
export interface BriefingRow {
  id: number
  for_date: string
  data: string
  generated_at: number
}

export interface DashRecent {
  timestamp: number
  is_from_me: boolean
  sender_jid?: string
  from: string
  content: string
}

export interface DashContact {
  jid: string
  name: string
  phone?: string
  business_name?: string
  is_business?: boolean
  /** WA-verified business name. Non-empty only on accounts that have
   *  passed WhatsApp's official business verification (the green check
   *  mark). Drives the "✓ Verified" hero badge in Contact info. */
  verified_name?: string
  profile: EntityProfile | null
  tags: Tag[]
  circles: Circle[]
  tasks_open: Task[]
  tasks_done_count: number
  last_active: number
  message_count: number
  recent: DashRecent[]
}

export interface DashContributor {
  jid: string
  name: string
  messages: number
  is_admin?: boolean
}

// Universal search hit (any kind).
export interface SearchHit {
  kind: 'contact' | 'group' | 'circle' | 'task' | 'message'
  id: string
  title: string
  subtitle?: string
  snippet?: string
  chat_jid?: string
  ts?: number
}

// Voice + image understanding status.
export interface MediaUnderstandingStats {
  audio_total: number
  audio_transcribed: number
  audio_pending: number
  audio_error: number
  image_total: number
  image_described: number
  image_pending: number
  image_error: number
}

// Hidden / locked chats.
export interface HiddenStatus {
  pin_set: boolean
  webauthn_registered: boolean
  unlocked: boolean
  hidden_count: number
}

export interface HideChatPreview {
  jid: string
  is_group: boolean
  tasks_originated_here: number
  tasks_linked: number
  task_message_links: number
  profile_exists: boolean
  media_understanding_rows: number
  extraction_watermark_set: boolean
  circle_membership_count: number
}

export interface HideChatResult extends HideChatPreview {
  tasks_deleted: number
  task_links_deleted: number
  profile_deleted: boolean
  media_rows_deleted: number
  briefings_deleted: number
  circle_edges_deleted: number
  watermark_deleted: boolean
}

export interface MediaUnderstandingStatus {
  // True when the feature is parked behind the rate-limit guard (server-side
  // kill switch). When set, the per-kind toggles are forced OFF and disabled.
  disabled?: boolean
  audio_enabled: boolean
  image_enabled: boolean
  whisper_detected: boolean
  whisper_binary?: string
  stats: MediaUnderstandingStats
}

// Auto-extract scheduler status.
export interface AutoExtractStatus {
  enabled: boolean
  interval_hours: number
  running: boolean
  last_run_id?: string
  last_ticked_at?: number
}

export interface DashGroup {
  jid: string
  name: string
  topic?: string
  participant_count: number
  profile: EntityProfile | null
  circles: Circle[]
  tasks_open: Task[]
  tasks_done_count: number
  last_active: number
  message_count: number
  top_contributors: DashContributor[]
  recent: DashRecent[]
}

export interface CircleContact {
  jid: string
  group_count: number
  is_admin: boolean
  tags: Tag[]
}

export interface CircleMember {
  circle_id: number
  member_type: MemberType
  member_ref: string
  added_at: number
}

export interface CircleDetail {
  circle: Circle
  members: CircleMember[]
}

export interface RecMember {
  type: 'group' | 'contact'
  ref: string
  label: string
  why?: string // short reason for this one item
}

export interface Recommendation {
  id: string
  type: 'new_circle' | 'add_to_circle'
  kind?: 'activity' // made from a chat you used in the last 30 days
  title: string
  reason: string
  score: number
  name?: string
  color?: string
  circle_id?: number
  members: RecMember[]
}

export interface RecsResponse {
  active: Recommendation[]
  hidden: Recommendation[]
  uncovered?: { count: number; chats: UncoveredChat[] }
}

// UncoveredChat is a chat used in the last 30 days that is in no circle.
// circle_id is the best fit, when there is one.
export interface UncoveredChat {
  kind: 'group' | 'contact'
  jid: string
  name: string
  recent_count: number
  last_message_at: number
  circle_id?: number
  circle_name?: string
  reason?: string
  shared?: number
}

// MergeResult says what merging one circle into another moves.
export interface MergeResult {
  source_id: number
  source_name: string
  target_id: number
  target_name: string
  members: number
  sub_circles: number
  parents: number // other parents that now hold the target
  dropped_links: string[] // parents that cannot hold the target (a loop)
  tasks: number
  meetings: number
  keywords: number
  was_sub_circle: boolean
  dry_run: boolean
}

// WorkingHoursConfig is the working-hours auto-mute feature configuration.
// start/end are "HH:MM" 24-hour strings. working_days is a list of weekday
// numbers (0=Sunday … 6=Saturday). chat_jids is the explicit opt-in list of
// chats to auto-mute when outside working hours. feature_muted is read-only —
// it lists JIDs the feature has muted itself (do NOT send it on PUT).
export interface WorkingHoursConfig {
  enabled: boolean
  start: string
  end: string
  working_days: number[]
  chat_jids: string[]
  feature_muted: string[]
}

// ---- Reply in my style (see docs/plans/2026-12-14-reply-in-my-style.md) ----

export interface StyleWarning {
  code: string
  message: string
}

// StyleStats is how the user writes in one chat.
export interface StyleStats {
  my_count: number
  their_count: number
  median_words: number
  p90_words: number
  their_median_words: number
  multiline_pct: number
  max_lines: number
  emoji_pct: number
  top_emojis: { emoji: string; count: number }[] | null
  laugh_pct: number
  punctuation: Record<string, number> | null
  full_stop_rare: boolean
  frequent_words: string[] | null
  latest: string[] | null
  longest: string[] | null
  script: 'arabic' | 'latin' | 'mixed' | ''
  summary: string
}

// StylePerson is what the user told us about the other side of one chat.
export interface StylePerson {
  chat_jid: string
  gender: '' | 'male' | 'female'
  nickname: string
  relation: string
  private: boolean
  auto_reply: boolean
  ai_question_at: number
  updated_at: number
}

export type PersonPatch = Partial<
  Pick<StylePerson, 'gender' | 'nickname' | 'relation' | 'private' | 'auto_reply'>
>

export interface StyleCorrection {
  id: number
  chat_jid: string
  chat_name: string
  text: string
  created_at: number
}

export interface ChatStyle {
  stats: StyleStats
  person: StylePerson
  corrections: StyleCorrection[] | null
}

export interface StyleDraft {
  text: string
  style?: string
  reason?: string
  quote_msg_id: string
  quote_preview: string
  warnings: StyleWarning[] | null
}

export interface NeedsYou {
  reason_code: 'secret_request' | 'decision' | 'unknown' | 'ai_question'
  reason: string
  message_id: string
  message_preview: string
  options: string[] | null
}

export interface DraftRequest {
  instruction?: string
  remember?: boolean
}

export interface DraftRepliesResult {
  drafts: StyleDraft[] | null
  needs_you: NeedsYou | null
  stats_summary: string
  newest_ts: number
}

export interface GlobalStyle {
  about: string
  auto_enabled: boolean
  tts_ready: boolean
  voice_id: string
  voice_model: string
  // "api" = ELEVENLABS_API_KEY is set; "connector" = the ElevenLabs connector.
  voice_engine: 'api' | 'connector'
  // How the voice sounds, sent as [tag] to eleven_v3 / eleven_v4.
  voice_tag: string
  // Add a fatha before a final ة, so the voice says "-a" not "-e".
  voice_fatha_ta: boolean
  corrections: StyleCorrection[] | null
  auto_chats: { jid: string; name: string }[] | null
}

export interface VoiceOption {
  voice_id: string
  name: string
  category: string
}

export interface VoicePreview {
  id: string
  url: string
  duration_s: number
  heard: string
}

export interface AutoReply {
  id: number
  chat_jid: string
  chat_name: string
  trigger_msg_id: string
  trigger_preview: string
  status: 'sent' | 'left' | 'failed'
  reason: string
  text: string
  options: string[] | null
  sent_msg_id: string
  created_at: number
  seen: boolean
}

async function postJSON(path: string): Promise<void> {
  const res = await fetch(path, { method: 'POST' })
  if (!res.ok) {
    const body = await res.json().catch(() => ({}))
    throw new Error(body.error || `${res.status} ${res.statusText}`)
  }
}

async function putJSON<T>(path: string, body: unknown): Promise<T> {
  const res = await fetch(path, {
    method: 'PUT',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(body),
  })
  const data = await res.json().catch(() => ({}))
  if (!res.ok) throw new Error((data as { error?: string }).error || `${res.status}`)
  return data as T
}

async function postBody<T>(path: string, body: unknown): Promise<T> {
  const res = await fetch(path, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(body),
  })
  const data = await res.json().catch(() => ({}))
  if (!res.ok) throw new Error((data as { error?: string }).error || `${res.status}`)
  return data as T
}

async function del(path: string, body?: unknown): Promise<void> {
  const res = await fetch(path, {
    method: 'DELETE',
    headers: body !== undefined ? { 'Content-Type': 'application/json' } : undefined,
    body: body !== undefined ? JSON.stringify(body) : undefined,
  })
  if (!res.ok) {
    const b = await res.json().catch(() => ({}))
    throw new Error((b as { error?: string }).error || `${res.status}`)
  }
}

export const api = {
  authStatus: async (): Promise<AuthState> => {
    const res = await fetch('/api/v2/auth/status')
    return res.json()
  },
  login: () => postJSON('/api/v2/auth/login'),
  logout: () => postJSON('/api/v2/auth/logout'),
  syncProgress: async (): Promise<SyncStatus> => {
    const res = await fetch('/api/v2/sync/progress')
    return res.json()
  },
  mediaSettings: async (): Promise<MediaPolicy> => {
    const res = await fetch('/api/v2/settings/media')
    return res.json()
  },
  setMediaSettings: (p: MediaPolicy) => putJSON<MediaPolicy>('/api/v2/settings/media', p),
  aiEngine: async (): Promise<AIEngine> => {
    const res = await fetch('/api/v2/extractions/engine')
    return res.json()
  },
  setAIEngine: (engine: string, model?: string) =>
    putJSON<AIEngine>('/api/v2/extractions/engine', { engine, model }),
  ollamaModels: async (): Promise<{ models: string[]; error?: string }> => {
    const res = await fetch('/api/v2/extractions/models')
    return res.json()
  },
  hiddenStorage: async (): Promise<HiddenStorage> => {
    const res = await fetch('/api/v2/settings/hidden-storage')
    return res.json()
  },
  setHiddenStorage: (noSave: boolean) =>
    putJSON<HiddenStorage>('/api/v2/settings/hidden-storage', { no_save: noSave }),
  workingHours: async (): Promise<WorkingHoursConfig> => {
    const res = await fetch('/api/v2/working-hours')
    return res.json()
  },
  setWorkingHours: (cfg: WorkingHoursConfig) =>
    putJSON<WorkingHoursConfig>('/api/v2/working-hours', {
      enabled: cfg.enabled,
      start: cfg.start,
      end: cfg.end,
      working_days: cfg.working_days,
      chat_jids: cfg.chat_jids,
    }),
  historySettings: async (): Promise<HistorySettings> => {
    const res = await fetch('/api/v2/settings/history')
    return res.json()
  },
  setHistory: (period: string) =>
    putJSON<{ period: string; applied_now: boolean }>('/api/v2/settings/history', { period }),
  chats: async (): Promise<Chat[]> => {
    const res = await fetch('/api/v2/chats')
    return res.json()
  },
  chat: async (jid: string): Promise<Chat> => {
    const res = await fetch('/api/v2/chats/' + encodeURIComponent(jid))
    if (!res.ok) throw new Error('chat ' + res.status)
    return res.json()
  },
  // includeTs: when landing on one specific old message (e.g. from the
  // Mentions page), pass its timestamp so the bridge loads far back enough
  // to include it, instead of just the newest `limit` messages.
  messages: async (jid: string, limit = 100, includeTs?: number): Promise<Message[]> => {
    const q = `/api/v2/messages?chat_jid=${encodeURIComponent(jid)}&limit=${limit}`
    const res = await fetch(includeTs ? `${q}&include_ts=${includeTs}` : q)
    return res.json()
  },
  send: (
    jid: string,
    message: string,
    opts?: {
      mediaPath?: string
      mentionedJIDs?: string[]
      viewOnce?: boolean
      /** When true, a .webp attachment is sent as a WA sticker (no caption,
       *  no compression) instead of a plain image. Bridge's /send already
       *  handles the wire-shape switch. */
      sticker?: boolean
    },
  ) =>
    postBody<{ success: boolean; message_id: string; timestamp: number }>('/api/v2/send', {
      jid,
      message,
      media_path: opts?.mediaPath,
      mentioned_jids: opts?.mentionedJIDs,
      view_once: opts?.viewOnce,
      sticker: opts?.sticker,
    }),
  // groupParticipants returns the full participant list of a group — used by
  // the composer's @-picker to suggest who you might be tagging.
  groupParticipants: async (jid: string): Promise<GroupParticipant[]> => {
    const res = await fetch(`/api/v2/groups/${encodeURIComponent(jid)}/participants`)
    if (!res.ok) return []
    return res.json()
  },
  // groupInviteLink returns the chat.whatsapp.com URL anyone with this group's
  // invite code can use to join. When `reset` is true the bridge asks
  // whatsmeow to revoke the old code and mint a new one — the previous link
  // immediately stops working, matching WA's "Reset link" action.
  // Admin-only on most groups; non-admins get a 500 from the bridge here.
  groupInviteLink: async (jid: string, reset = false): Promise<string> => {
    const q = reset ? '?reset=true' : ''
    // Bridge route is `/invite-link`, not `/invite` — cycle-59 typo fix.
    const res = await fetch(`/api/v2/groups/${encodeURIComponent(jid)}/invite-link${q}`)
    if (!res.ok) throw new Error('Failed to load invite link')
    const body = (await res.json()) as { link?: string }
    return body.link || ''
  },
  // groupRequests returns the pending join-requests for a group — admins
  // see this list in WA mobile under "Pending requests". Each entry is one
  // user who tapped a stale invite link or requested join when the group
  // doesn't auto-add. Empty array (not an error) when there's nothing
  // pending. Non-admin callers are rejected by whatsmeow with a 500.
  groupRequests: async (jid: string): Promise<GroupJoinRequest[]> => {
    const res = await fetch(`/api/v2/groups/${encodeURIComponent(jid)}/requests`)
    if (!res.ok) return []
    return res.json()
  },
  // groupRequestsUpdate approves or rejects pending join requests in batch.
  // Mirror of groupParticipantsUpdate's add/remove but routes through the
  // request-only endpoint so whatsmeow can decline cleanly.
  groupRequestsUpdate: (
    jid: string,
    jids: string[],
    action: 'approve' | 'reject',
  ) =>
    postBody<{ success: boolean }>(
      `/api/v2/groups/${encodeURIComponent(jid)}/requests`,
      { jids, action },
    ),
  // groupRename sets the visible group title. Admin-only; non-admins or
  // groups with is_locked=true (admins-only-can-edit-info) get a 500 from
  // whatsmeow that we surface up to the caller. The change propagates to
  // every member's WA client immediately.
  groupRename: (jid: string, name: string) =>
    fetch(`/api/v2/groups/${encodeURIComponent(jid)}/name`, {
      method: 'PUT',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ name }),
    }).then((r) => {
      if (!r.ok) throw new Error('Failed to rename group')
      return r.json() as Promise<{ success: boolean }>
    }),
  // groupSetDescription sets the group's "Description" block (called "Topic"
  // upstream). Same admin/locked gating as rename. Pass '' to clear.
  groupSetDescription: (jid: string, description: string) =>
    fetch(`/api/v2/groups/${encodeURIComponent(jid)}/description`, {
      method: 'PUT',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ description }),
    }).then((r) => {
      if (!r.ok) throw new Error('Failed to update description')
      return r.json() as Promise<{ success: boolean }>
    }),
  // groupParticipantsUpdate adds, removes, promotes, or demotes participants
  // in one group. WhatsApp's underlying call is batched, so the bridge accepts
  // a list of JIDs and one action — pass [jid] for the per-row WA gestures
  // (promote / demote / remove from the group info member row).
  //
  // Non-admin callers are rejected upstream by whatsmeow; we surface the
  // error so the caller knows nothing changed. On success the returned set
  // shape (`{success: true}`) means every JID applied — partial successes
  // would come back as bridge errors via 5xx.
  groupParticipantsUpdate: (
    jid: string,
    jids: string[],
    action: 'add' | 'remove' | 'promote' | 'demote',
  ) =>
    postBody<{ success: boolean }>(
      `/api/v2/groups/${encodeURIComponent(jid)}/participants`,
      { jids, action },
    ),
  // groupGet returns the full group row + participants from the bridge —
  // /api/v2/groups/{jid}. Used by the admin settings section to read the
  // current Announce / Locked / Disappearing state so the pills show what's
  // actually applied instead of "unknown". Includes the participants list
  // (same shape groupParticipants() hands back).
  groupGet: async (jid: string): Promise<GroupFull> => {
    const res = await fetch(`/api/v2/groups/${encodeURIComponent(jid)}`)
    if (!res.ok) throw new Error('Failed to load group')
    return res.json()
  },
  // groupSettings flips the two binary group toggles WA exposes:
  //   announce: true  → only admins can send messages ("announcement" group)
  //   locked:   true  → only admins can change group name / photo / description
  // Bridge accepts either field individually so we can change one without
  // touching the other. Non-admins are rejected upstream by whatsmeow.
  groupSettings: (jid: string, settings: { announce?: boolean; locked?: boolean }) =>
    fetch(`/api/v2/groups/${encodeURIComponent(jid)}/settings`, {
      method: 'PUT',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(settings),
    }).then((r) => {
      if (!r.ok) throw new Error('Failed to save group settings')
      return r.json() as Promise<{ success: boolean }>
    }),
  // upload posts a single file as multipart/form-data, the bridge writes it
  // under <MediaDir>/uploads/<yyyymm>/, and returns an absolute path that
  // /send and /reply can consume in media_path.
  upload: async (file: File): Promise<{ path: string; size: number; mime: string; filename: string }> => {
    const fd = new FormData()
    fd.append('file', file, file.name)
    const res = await fetch('/api/v2/uploads', { method: 'POST', body: fd })
    if (!res.ok) {
      const t = await res.text().catch(() => '')
      throw new Error(`upload failed: ${res.status} ${t || res.statusText}`)
    }
    return res.json()
  },
  // reply quotes the message at `quotedID` and posts the new text into the same
  // chat. The bridge resolves the quoted body server-side, so callers only need
  // to send the ID — same shape as official WA's "reply" composer. Pass
  // opts.mediaPath (returned by api.upload) to reply with a photo/file.
  reply: (
    jid: string,
    quotedID: string,
    message: string,
    opts?: { mediaPath?: string; mentionedJIDs?: string[] },
  ) =>
    postBody<{ success: boolean; message_id: string; timestamp: number }>('/api/v2/reply', {
      chat_jid: jid,
      message_id: quotedID,
      message,
      media_path: opts?.mediaPath,
      mentioned_jids: opts?.mentionedJIDs,
    }),
  // Presence: subscribe asks the bridge to push presence updates for this
  // contact (whatsmeow only delivers them after the first subscribe). get
  // reads the cached entry; we poll it while the chat is open so the header
  // can show 'online' / 'typing…' / 'last seen X', the way official WA does.
  presenceSubscribe: (jid: string) =>
    postBody<{ success: boolean }>('/api/v2/presence/subscribe', { jid }),
  presenceGet: async (jid: string): Promise<PresenceEntry | null> => {
    const res = await fetch('/api/v2/presence/' + encodeURIComponent(jid))
    if (!res.ok) return null
    return res.json()
  },
  // chatCalls returns the call events scoped to this chat — used to render
  // WA-style inline "📞 Voice call" pills in the timeline. The bridge logs
  // every event_type row (offer / accept / terminate / etc); the client
  // coalesces them into one pill per call_id before rendering.
  chatCalls: async (jid: string, limit = 200): Promise<CallEvent[]> => {
    const res = await fetch(
      `/api/v2/chats/${encodeURIComponent(jid)}/calls?limit=${limit}`,
    )
    if (!res.ok) return []
    return res.json()
  },
  // chatEvents returns the protocol-level events scoped to this chat — the
  // small grey "Disappearing messages set to 7 days" / "X joined" pills WA
  // renders inline. Today only ephemeral_setting (disappearing-timer
  // changes) gets logged; the bridge will grow more event types over time.
  // Sorted newest-first; the timeline merges by timestamp on the client.
  chatEvents: async (jid: string, limit = 200): Promise<ChatEvent[]> => {
    const res = await fetch(
      `/api/v2/chats/${encodeURIComponent(jid)}/events?limit=${limit}`,
    )
    if (!res.ok) return []
    return res.json()
  },
  // chatTyping returns the sender JIDs currently typing in this chat (group
  // header polls it for "X is typing…"). The bridge keeps an ephemeral
  // in-memory cache fed by events.ChatPresence — entries auto-expire after
  // ~10s without a refresh.
  chatTyping: async (jid: string): Promise<string[]> => {
    const res = await fetch('/api/v2/chats/' + encodeURIComponent(jid) + '/typing')
    if (!res.ok) return []
    return res.json()
  },
  // typingSnapshot returns every chat with at least one fresh 'composing'
  // beacon — groups + DMs in one response, keyed by chat JID. Used by the
  // chat list to render "typing…" previews without per-row polling.
  // `audio` marks the chats where someone is recording a voice note rather
  // than typing — WhatsApp shows those as "recording audio…".
  typingSnapshot: async (): Promise<{
    chats: Record<string, string[]>
    audio: Record<string, string[]>
  }> => {
    const res = await fetch('/api/v2/typing')
    if (!res.ok) return { chats: {}, audio: {} }
    const body = (await res.json()) as {
      chats?: Record<string, string[]>
      audio?: Record<string, string[]>
    }
    return { chats: body.chats || {}, audio: body.audio || {} }
  },
  // Subscribe to presence for many chats at once. WhatsApp only pushes
  // typing/online for peers you have subscribed to, so the chat list has to
  // ask for the rows it is showing — subscribing only to the open chat is
  // why the list could never show "typing…" for an unopened chat.
  presenceSubscribeBulk: (jids: string[]) =>
    postBody<{ subscribed: number; failed: number }>(
      '/api/v2/presence/subscribe-bulk',
      { jids },
    ),
  // calls returns the most recent call events the bridge has seen, newest
  // first. limit caps the row count (default 100 server-side). One real
  // call shows up as several rows (offer/accept/terminate/...); the UI
  // groups by call_id to render one row per call.
  calls: async (limit = 100): Promise<CallEvent[]> => {
    const res = await fetch('/api/v2/calls?limit=' + limit)
    if (!res.ok) return []
    return res.json()
  },
  // createPoll posts a fresh poll into a chat. Backend uses whatsmeow's
  // BuildPollCreation (which adds the MessageSecret) and persists the poll
  // body locally so the bubble can render it immediately. Returns the new
  // poll's message_id so the caller can echo a bubble.
  createPoll: (
    jid: string,
    question: string,
    options: string[],
    maxSelections = 1,
  ) =>
    postBody<{ success: boolean; message_id: string }>('/api/v2/polls', {
      chat_jid: jid,
      question,
      options,
      max_selections: maxSelections,
    }),
  // getPoll fetches the poll body + every recorded vote for a poll message.
  // Bridge endpoint: GET /api/v2/polls/{id}?chat_jid=... → {poll, votes}.
  // Useful for rendering the poll bubble with live tallies.
  getPoll: async (jid: string, messageID: string): Promise<PollDetail | null> => {
    const res = await fetch(
      `/api/v2/polls/${encodeURIComponent(messageID)}?chat_jid=${encodeURIComponent(jid)}`,
    )
    if (!res.ok) return null
    return res.json()
  },
  // votePoll casts the current user's selection. The bridge re-encrypts the
  // vote against the poll's metadata + ships it via whatsmeow.BuildPollVote.
  // `options` is the raw option strings the user picked.
  votePoll: (jid: string, messageID: string, options: string[]) =>
    postBody<{ success: boolean }>(`/api/v2/polls/${encodeURIComponent(messageID)}/vote`, {
      chat_jid: jid,
      options,
    }),
  // messageReceipts returns one row per recipient × receipt-type for an
  // outgoing message. Empty receipt_type = delivered; "read" + "played"
  // are the upgraded states. Drives the Message Info screen — caller
  // typically buckets into Read vs Delivered for display.
  messageReceipts: async (jid: string, messageID: string): Promise<MessageReceipt[]> => {
    const res = await fetch(
      `/api/v2/messages/${encodeURIComponent(messageID)}/receipts?chat_jid=${encodeURIComponent(jid)}`,
    )
    if (!res.ok) return []
    return res.json()
  },
  // revoke ("delete for everyone") retracts a sent message. Bridge endpoint
  // POST /messages/{id}/revoke uses whatsmeow.RevokeMessage; the bubble's
  // is_deleted flag flips immediately on the local DB row, and the UI
  // re-renders as "🚫 This message was deleted". WA enforces a server-side
  // window for this; past that the call fails and the local bubble stays
  // intact — same behaviour as the official client.
  revoke: (jid: string, messageID: string) =>
    postBody<{ success: boolean }>(`/api/v2/messages/${encodeURIComponent(messageID)}/revoke`, {
      chat_jid: jid,
    }),
  // edit replaces the text body of a sent message. WhatsApp's edit window is
  // ~15 minutes server-side — past that the bridge call will fail; the UI
  // already hides the Edit action after 15 min to avoid that surprise.
  // Only text messages are editable (the bridge wraps new_text in
  // Conversation, not media captions).
  edit: (jid: string, messageID: string, newText: string) =>
    postBody<{ success: boolean }>(`/api/v2/messages/${encodeURIComponent(messageID)}/edit`, {
      chat_jid: jid,
      new_text: newText,
    }),
  // star / unstar a message — local bookmark only, like WhatsApp's
  // "Starred messages" list. listStarred returns the full message bodies
  // with their chat name attached.
  star: (jid: string, messageID: string) =>
    postBody<{ success: boolean }>(`/api/v2/messages/${encodeURIComponent(messageID)}/star`, {
      chat_jid: jid,
    }),
  unstar: (jid: string, messageID: string) =>
    postBody<{ success: boolean }>(`/api/v2/messages/${encodeURIComponent(messageID)}/unstar`, {
      chat_jid: jid,
    }),
  listStarred: async (): Promise<Message[]> => {
    const res = await fetch('/api/v2/starred')
    if (!res.ok) return []
    return res.json()
  },
  // mentions returns every message where the user was @-mentioned, newest
  // first, each with a little surrounding context. See the Mention type.
  mentions: async (): Promise<Mention[]> => {
    const res = await fetch('/api/v2/mentions')
    if (!res.ok) return []
    return res.json()
  },
  // dismissMention hides a mention from the page without replying to it.
  // Pass dismissed: false to undo.
  dismissMention: (jid: string, messageID: string, dismissed = true) =>
    postBody<{ success: boolean; dismissed: boolean }>('/api/v2/mentions/dismiss', {
      chat_jid: jid,
      message_id: messageID,
      dismissed,
    }),
  // refreshContactProfile asks the bridge to re-fetch this contact's WA-side
  // identity (verified business name, plain business name, push name, is_business)
  // via GetUserInfo + GetBusinessProfile and upsert it locally. The bridge
  // has a per-JID hourly cooldown so calling on every chat open is cheap.
  // Returns null when the JID has no business identity (404).
  refreshContactProfile: async (jid: string): Promise<Contact | null> => {
    const res = await fetch(
      `/api/v2/contacts/${encodeURIComponent(jid)}/refresh-profile`,
      { method: 'POST' },
    )
    if (res.status === 404) return null
    if (!res.ok) throw new Error(`refresh-profile: ${res.status}`)
    return res.json()
  },
  // forward reposts the message at (fromChat, messageID) into a different
  // chat. Backend currently re-sends the text body with the WA "Forwarded"
  // badge (ContextInfo.IsForwarded=true). Call once per target chat for
  // multi-forward — the UI's share-sheet does exactly that.
  forward: (fromChat: string, messageID: string, toChat: string) =>
    postBody<{ success: boolean; message_id: string }>('/api/v2/forward', {
      from_chat: fromChat,
      message_id: messageID,
      to_chat: toChat,
    }),
  // react adds (or removes, when emoji is "") a reaction to a message — the
  // same /react endpoint the agents already use. WhatsApp treats reactions as
  // self-replacing: posting any emoji clears your previous one on that
  // message, posting "" clears it entirely.
  react: (jid: string, messageID: string, emoji: string) =>
    postBody<{ success: boolean }>('/api/v2/react', {
      chat_jid: jid,
      message_id: messageID,
      emoji,
    }),
  contacts: async (q = ''): Promise<Contact[]> => {
    const res = await fetch('/api/v2/contacts' + (q ? `?q=${encodeURIComponent(q)}` : ''))
    return res.json()
  },
  groups: async (): Promise<Group[]> => {
    const res = await fetch('/api/v2/groups')
    return res.json()
  },
  chatStats: async (): Promise<ChatStat[]> => {
    const res = await fetch('/api/v2/stats/messages')
    return res.json()
  },
  // circles throws on a bad answer, so a failed load is never taken for
  // "you have no circles" (that would turn Focus off and drop ?focus=).
  circles: async (): Promise<Circle[]> => {
    const res = await fetch('/api/v2/circles')
    if (!res.ok) throw new Error(`circles: ${res.status}`)
    const data = await res.json()
    if (!Array.isArray(data)) throw new Error('circles: not a list')
    return data
  },
  // recentCircles is the "Recent" list of the circle tree. It lives on the
  // server, so the mac app and the web app agree. Newest first, at most 5.
  recentCircles: async (): Promise<number[]> => {
    const res = await fetch('/api/v2/circles/recent')
    if (!res.ok) throw new Error(`${res.status}`)
    const data = (await res.json()) as { ids?: number[] }
    return data.ids || []
  },
  pushRecentCircle: (id: number) =>
    postBody<{ ids: number[] }>('/api/v2/circles/recent', { id }).then((d) => d.ids || []),
  // circleHome is everything the circle home page shows. subs=false shows the
  // circle alone, without its sub-circles.
  circleHome: async (id: number, subs = true): Promise<CircleHome> => {
    const res = await fetch(`/api/v2/circles/${id}/home?subs=${subs ? 1 : 0}`)
    if (!res.ok) throw new Error(`${res.status}`)
    return res.json()
  },
  createCircle: (name: string, color: string) =>
    postBody<Circle>('/api/v2/circles', { name, color }),
  getCircle: async (id: number): Promise<CircleDetail> => {
    const res = await fetch(`/api/v2/circles/${id}`)
    return res.json()
  },
  updateCircle: (
    id: number,
    body: { name: string; color: string; notes?: string; keywords?: string[] },
  ) => putJSON<Circle>(`/api/v2/circles/${id}`, body),
  circleSuggestions: async (id: number): Promise<CircleSuggestions> => {
    const res = await fetch(`/api/v2/circles/${id}/suggestions`)
    return res.json()
  },
  circleContacts: async (id: number): Promise<CircleContact[]> => {
    const res = await fetch(`/api/v2/circles/${id}/contacts`)
    return res.json()
  },
  // circleChats returns the flattened set of chat JIDs belonging to a
  // circle (including its sub-circles), used by Focus Mode's chat-list
  // panel to filter the global chats list down to this circle.
  chatCirclesInfo: async (jid: string): Promise<ChatCirclesInfo> => {
    const res = await fetch(`/api/v2/chats/${encodeURIComponent(jid)}/circles-info`)
    if (!res.ok) throw new Error(`${res.status}`)
    return res.json()
  },
  // circleChatMap: the circles of every chat that has any (hidden chats left
  // out). Drives the circle dots in the chat list.
  circleChatMap: async (): Promise<Record<string, ChatCirclesInfo>> => {
    const res = await fetch('/api/v2/circles/chat-map')
    if (!res.ok) throw new Error(`${res.status}`)
    const data = (await res.json()) as { chats?: Record<string, ChatCirclesInfo> }
    return data.chats || {}
  },
  circleChats: async (id: number): Promise<string[]> => {
    const res = await fetch(`/api/v2/circles/${id}/chats`)
    const data = await res.json()
    return data.chat_jids ?? []
  },
  // exportCircle downloads a .zip of every chat in the circle as plain-text
  // transcripts. Fetched as a blob so the caller can show a progress state.
  exportCircle: async (id: number, filename: string): Promise<void> => {
    const res = await fetch(`/api/v2/circles/${id}/export`)
    if (!res.ok) throw new Error(`Export failed (${res.status})`)
    const blob = await res.blob()
    const url = URL.createObjectURL(blob)
    const a = document.createElement('a')
    a.href = url
    a.download = filename
    document.body.appendChild(a)
    a.click()
    a.remove()
    URL.revokeObjectURL(url)
  },
  tags: async (): Promise<Tag[]> => {
    const res = await fetch('/api/v2/tags')
    return res.json()
  },
  deleteTag: (id: number) => del(`/api/v2/tags/${id}`),
  contactTagsMap: async (): Promise<Record<string, Tag[]>> => {
    const res = await fetch('/api/v2/contacts/tags')
    return res.json()
  },
  assignTag: (jid: string, body: { tag_id?: number; name?: string; color?: string }) =>
    postBody<Tag[]>(`/api/v2/contacts/${encodeURIComponent(jid)}/tags`, body),
  unassignTag: (jid: string, tagId: number) =>
    del(`/api/v2/contacts/${encodeURIComponent(jid)}/tags`, { tag_id: tagId }),

  // --- tasks ---
  tasks: async (
    params: {
      status?: string
      chat?: string
      circle?: number
      review?: TaskReviewStatus
      kind?: Exclude<TaskKind, ''>
    } = {},
  ): Promise<Task[]> => {
    const q = new URLSearchParams()
    if (params.status) q.set('status', params.status)
    if (params.kind) q.set('kind', params.kind)
    if (params.chat) q.set('chat', params.chat)
    if (params.circle) q.set('circle', String(params.circle))
    if (params.review) q.set('review', params.review)
    const res = await fetch('/api/v2/tasks' + (q.toString() ? `?${q}` : ''))
    return res.json()
  },
  taskCounts: async (chat?: string): Promise<TaskCounts> => {
    const res = await fetch('/api/v2/tasks/counts' + (chat ? `?chat=${encodeURIComponent(chat)}` : ''))
    return res.json()
  },
  me: async (): Promise<Me> => {
    const res = await fetch('/api/v2/me')
    return res.json()
  },
  // Settle a "Maybe done": confirm closes the task with the proof as its
  // completion; dismiss removes the mark for good.
  settleMaybeDone: (id: number, action: 'confirm' | 'dismiss') =>
    postBody<Task>(`/api/v2/tasks/${id}/maybe-done`, { action }),
  // Bring an archived task back to open. It gets 90 new days.
  bringBackTask: (id: number) => postBody<Task>(`/api/v2/tasks/${id}/bring-back`, {}),
  reviewTask: (id: number, review: TaskReviewStatus) =>
    postBody<Task>(`/api/v2/tasks/${id}/review`, { review_status: review }),
  createTask: (body: {
    title: string
    assignee_jid?: string
    due_at?: number
    origin_chat_jid?: string
    origin_message_id?: string
    circle_id?: number
  }) => postBody<Task>('/api/v2/tasks', body),
  getTask: async (id: number): Promise<TaskDetail> => {
    const res = await fetch(`/api/v2/tasks/${id}`)
    return res.json()
  },
  updateTask: (
    id: number,
    body: Partial<{
      title: string
      description: string
      status: TaskStatus
      priority: string
      assignee_jid: string
      due_at: number
    }>,
  ) => putJSON<Task>(`/api/v2/tasks/${id}`, body),
  deleteTask: (id: number) => del(`/api/v2/tasks/${id}`),
  linkTaskMessage: (id: number, body: { chat_jid: string; message_id: string; role: string }) =>
    postBody<{ success: boolean }>(`/api/v2/tasks/${id}/messages`, body),
  unlinkTaskMessage: (id: number, body: { chat_jid: string; message_id: string; role: string }) =>
    del(`/api/v2/tasks/${id}/messages`, body),
  addTaskCircle: (id: number, circleId: number) =>
    postBody<{ success: boolean }>(`/api/v2/tasks/${id}/circles`, { circle_id: circleId }),
  extractTasks: (chatJid: string, groupName?: string) =>
    postBody<{ run_id: string }>('/api/v2/tasks/extract', { chat_jid: chatJid, group_name: groupName }),
  cancelRun: (runId: string) => postBody<{ cancelled: boolean }>(`/api/v2/extractions/runs/${runId}/cancel`, {}),
  getRun: async (runId: string): Promise<ExtractionRunState> => {
    const res = await fetch(`/api/v2/extractions/runs/${runId}`)
    return res.json()
  },
  // SSE URL (open with `new EventSource(...)`).
  runStreamURL: (runId: string) => `/api/v2/extractions/runs/${runId}/stream`,
  listExtractions: async (chatJid: string): Promise<ExtractionRun[]> => {
    const res = await fetch('/api/v2/extractions?chat=' + encodeURIComponent(chatJid))
    const data = await res.json()
    return data.runs || []
  },
  listCircleExtractions: async (circleId: number): Promise<ExtractionRun[]> => {
    const res = await fetch('/api/v2/extractions?circle=' + circleId)
    const data = await res.json()
    return data.runs || []
  },
  extractCircleTasks: (circleId: number, name?: string) =>
    postBody<{ run_id: string }>(`/api/v2/circles/${circleId}/extract`, { name }),
  extractionTranscript: async (sessionId: string): Promise<ExtractionStep[]> => {
    const res = await fetch('/api/v2/extractions/transcript?session=' + encodeURIComponent(sessionId))
    const data = await res.json()
    return data.steps || []
  },

  // Entity profiles (purpose descriptions).
  getProfile: async (type: ProfileEntityType, ref: string): Promise<EntityProfile | null> => {
    const q = `type=${type}&ref=${encodeURIComponent(ref)}`
    const res = await fetch('/api/v2/profiles?' + q)
    return res.json()
  },
  saveProfile: (type: ProfileEntityType, ref: string, description: string) =>
    putJSON<EntityProfile>('/api/v2/profiles', { type, ref, description }),
  regenerateProfile: (type: ProfileEntityType, ref: string) =>
    postBody<{ queued: boolean }>('/api/v2/profiles/regenerate', { type, ref }),
  profilesStatus: async (): Promise<ProfilesStatus> => {
    const res = await fetch('/api/v2/profiles/status')
    return res.json()
  },
  startProfiling: () => postBody<{ enabled: boolean }>('/api/v2/profiles/status', {}),
  stopProfiling: () =>
    postBody<{ enabled: boolean }>('/api/v2/profiles/status', { enabled: false }),

  // Briefings.
  briefingToday: async (): Promise<BriefingRow | null> => {
    const res = await fetch('/api/v2/briefings/today')
    return res.json()
  },
  generateBriefing: () => postBody<BriefingRow>('/api/v2/briefings/generate', {}),
  listBriefings: async (): Promise<BriefingRow[]> => {
    const res = await fetch('/api/v2/briefings')
    return res.json()
  },
  circleDigest: async (
    id: number,
  ): Promise<{ digest: BriefingPayload | null; refreshing: boolean }> => {
    const res = await fetch(`/api/v2/circles/${id}/digest`)
    return res.json()
  },

  // draftReplies asks for replies in the user's own style. body.instruction
  // asks for a change ("shorter"); body.remember saves it as a correction.
  draftReplies: (jid: string, body?: DraftRequest) =>
    postBody<DraftRepliesResult>(
      `/api/v2/chats/${encodeURIComponent(jid)}/draft-replies`,
      body ?? {},
    ),
  chatStyle: async (jid: string): Promise<ChatStyle> => {
    const res = await fetch(`/api/v2/chats/${encodeURIComponent(jid)}/style`)
    if (!res.ok) throw new Error(`${res.status}`)
    return res.json()
  },
  setChatStyle: (jid: string, patch: PersonPatch) =>
    putJSON<{ person: StylePerson }>(`/api/v2/chats/${encodeURIComponent(jid)}/style`, patch),
  checkStyle: (chat_jid: string, text: string, howto?: boolean) =>
    postBody<{ warnings: StyleWarning[] }>('/api/v2/style/check', { chat_jid, text, howto }),
  globalStyle: async (): Promise<GlobalStyle> => {
    const res = await fetch('/api/v2/style')
    if (!res.ok) throw new Error(`${res.status}`)
    return res.json()
  },
  setGlobalStyle: (patch: {
    about?: string
    auto_enabled?: boolean
    voice_id?: string
    voice_model?: string
    voice_tag?: string
    voice_fatha_ta?: boolean
  }) => putJSON<GlobalStyle>('/api/v2/style', patch),
  styleVoices: async (): Promise<VoiceOption[]> => {
    const res = await fetch('/api/v2/style/voices')
    const body = await res.json().catch(() => ({}))
    if (!res.ok) throw new Error(body.error || `${res.status}`)
    return body.voices || []
  },
  addStyleCorrection: (text: string, chat_jid?: string) =>
    postBody<StyleCorrection>('/api/v2/style/corrections', { chat_jid, text }),
  deleteStyleCorrection: (id: number) => del(`/api/v2/style/corrections/${id}`),
  makeVoicePreview: (jid: string, text: string) =>
    postBody<VoicePreview>('/api/v2/voice-preview', { jid, text }),
  sendVoicePreview: (id: string, jid: string, quote_msg_id?: string) =>
    postBody<{ success: boolean; message_id: string }>(
      `/api/v2/voice-preview/${encodeURIComponent(id)}/send`,
      { jid, quote_msg_id: quote_msg_id || undefined },
    ),
  deleteVoicePreview: (id: string) => del(`/api/v2/voice-preview/${encodeURIComponent(id)}`),
  autoReplies: async (unseenOnly = true): Promise<{ items: AutoReply[]; unseen: number }> => {
    const res = await fetch('/api/v2/auto-replies' + (unseenOnly ? '?unseen=1' : ''))
    if (!res.ok) throw new Error(`${res.status}`)
    return res.json()
  },
  // id 'all' marks every item seen.
  markAutoReplySeen: (id: number | 'all') =>
    postBody<{ ok: boolean }>(`/api/v2/auto-replies/${id}/seen`, {}),

  contactDashboard: async (jid: string): Promise<DashContact> => {
    const res = await fetch(`/api/v2/contacts/${encodeURIComponent(jid)}/dashboard`)
    return res.json()
  },
  groupDashboard: async (jid: string): Promise<DashGroup> => {
    const res = await fetch(`/api/v2/groups/${encodeURIComponent(jid)}/dashboard`)
    return res.json()
  },

  search: async (q: string): Promise<{ q: string; hits: SearchHit[] }> => {
    const res = await fetch('/api/v2/search?q=' + encodeURIComponent(q))
    return res.json()
  },

  autoExtractStatus: async (): Promise<AutoExtractStatus> => {
    const res = await fetch('/api/v2/extractions/auto')
    return res.json()
  },
  autoExtractSet: (enabled?: boolean, intervalHours?: number) =>
    postBody<AutoExtractStatus>('/api/v2/extractions/auto', {
      enabled,
      interval_hours: intervalHours,
    }),

  mediaUnderstandingStatus: async (): Promise<MediaUnderstandingStatus> => {
    const res = await fetch('/api/v2/media/understanding')
    return res.json()
  },
  mediaUnderstandingSet: (audio?: boolean, image?: boolean) =>
    postBody<MediaUnderstandingStatus>('/api/v2/media/understanding', {
      audio_enabled: audio,
      image_enabled: image,
    }),

  // Hidden chats / lock.
  hiddenStatus: async (): Promise<HiddenStatus> => {
    const res = await fetch('/api/v2/hidden/status')
    return res.json()
  },
  hiddenPinSetup: (pin: string, currentPin?: string) =>
    postBody<{ pin_set: boolean }>('/api/v2/hidden/pin/setup', {
      pin,
      current_pin: currentPin,
    }),
  // Returns a pin_passed_token used for the subsequent WebAuthn assertion/registration.
  hiddenUnlockPin: (pin: string) =>
    postBody<{ pin_passed_token: string; webauthn_registered: boolean }>(
      '/api/v2/hidden/unlock/pin',
      { pin },
    ),
  // Lock the session.
  hiddenLock: () => postBody<{ locked: boolean }>('/api/v2/hidden/lock', {}),
  // Per-chat unlock: returns a WebAuthn challenge for ONE hidden chat (no
  // PIN required). The follow-up verify mints a chat-scoped token.
  hiddenChatOptions: (chatJID: string) =>
    postBody<{ publicKey: any; session_id: string }>(
      '/api/v2/hidden/webauthn/chat/options',
      { chat_jid: chatJID },
    ),
  hiddenChatVerify: (sessionID: string, credential: any) =>
    postBody<{ unlock_token: string; chat_jid: string; ttl_seconds: number }>(
      '/api/v2/hidden/webauthn/chat/verify',
      { session_id: sessionID, credential },
    ),
  hideChatPreview: async (jid: string): Promise<HideChatPreview> => {
    const res = await fetch(`/api/v2/chats/${encodeURIComponent(jid)}/hide-preview`)
    return res.json()
  },
  hideChat: (jid: string) =>
    postBody<HideChatResult>(`/api/v2/chats/${encodeURIComponent(jid)}/hide`, {}),
  unhideChat: (jid: string) =>
    postBody<{ jid: string; hidden: boolean }>(`/api/v2/chats/${encodeURIComponent(jid)}/unhide`, {}),

  // Backend handler accepts action: archive|unarchive|pin|unpin|mute|unmute|read|unread
  chatAction: (jid: string, action: string, duration?: number) =>
    postBody<{ success: boolean }>(`/api/v2/chats/${encodeURIComponent(jid)}/action`, {
      action,
      duration,
    }),
  // chatDisappearing sets (or clears) the disappearing-messages timer for this
  // chat. timer is in seconds — WA only accepts 0 (off), 86400 (24h),
  // 604800 (7 days), 7776000 (90 days); any other value is rejected by
  // whatsmeow upstream. Round-trip both writes via PUT to the bridge.
  chatDisappearing: (jid: string, timer: number) =>
    fetch(`/api/v2/chats/${encodeURIComponent(jid)}/disappearing`, {
      method: 'PUT',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ timer }),
    }).then((r) => {
      if (!r.ok) throw new Error('Failed to set disappearing timer')
      return r.json() as Promise<{ success: boolean }>
    }),
  // clientChat reads the "client chat" mark. In a client chat the task
  // extractor also keeps a client's request to the team.
  clientChat: (jid: string) =>
    fetch(`/api/v2/chats/${encodeURIComponent(jid)}/client`).then(async (r) => {
      const data = await r.json().catch(() => ({}))
      if (!r.ok) throw new Error((data as { error?: string }).error || `${r.status}`)
      return data as { jid: string; client: boolean }
    }),
  // setClientChat marks or unmarks a chat as a client chat.
  setClientChat: (jid: string, client: boolean) =>
    putJSON<{ jid: string; client: boolean }>(`/api/v2/chats/${encodeURIComponent(jid)}/client`, {
      client,
    }),
  // sendContact ships one of the user's contacts as a WA ContactMessage
  // (vCard share). Bridge looks up the contact in its local DB to build the
  // vCard body — caller only passes the contact's JID, no name plumbing.
  sendContact: (jid: string, contactJID: string) =>
    postBody<{ success: boolean; message_id: string; timestamp: number; display_name: string }>(
      '/api/v2/send-contact',
      { jid, contact_jid: contactJID },
    ),
  // sendLocation fires a WA LocationMessage — the "📍" share-where-I-am
  // gesture every WA user knows. name + address are optional (render as the
  // location bubble's title + subtitle in WA); coordinates are required.
  sendLocation: (jid: string, lat: number, lng: number, name?: string, address?: string) =>
    postBody<{ success: boolean; message_id: string; timestamp: number }>(
      '/api/v2/send-location',
      { jid, latitude: lat, longitude: lng, name, address },
    ),
  // recentStickers returns the most-recent unique sticker paths the bridge
  // has stored — drives the composer's sticker tray. Each row is a
  // bridge-relative path the tray can render with mediaURL() and pipe
  // straight back into /send with sticker:true to re-send.
  recentStickers: async (limit = 60): Promise<RecentSticker[]> => {
    const res = await fetch('/api/v2/stickers/recent?limit=' + limit)
    if (!res.ok) return []
    return res.json()
  },
  // newsletters returns every WA "channel" (newsletter) the current user
  // follows. Each row carries the verification badge (VERIFIED accounts get
  // a green check), subscriber count, and the user's role (admin/subscriber).
  newsletters: async (): Promise<Newsletter[]> => {
    const res = await fetch('/api/v2/newsletters')
    if (!res.ok) return []
    return res.json()
  },
  // newsletterFollow / newsletterUnfollow add or drop a subscription. The
  // bridge wires both to whatsmeow's Follow / UnfollowNewsletter, then
  // updates the local mirror so the list reflects state immediately.
  newsletterFollow: (jid: string) =>
    postBody<{ success: boolean }>(`/api/v2/newsletters/${encodeURIComponent(jid)}/follow`, {}),
  newsletterUnfollow: (jid: string) =>
    postBody<{ success: boolean }>(`/api/v2/newsletters/${encodeURIComponent(jid)}/unfollow`, {}),
  // newsletterMute toggles do-not-disturb on one channel — same shape as
  // chat mute but lives on the newsletter handler.
  newsletterMute: (jid: string, mute: boolean) =>
    postBody<{ success: boolean }>(`/api/v2/newsletters/${encodeURIComponent(jid)}/mute`, { mute }),
  // linkedDevices returns every device JID currently paired to this account
  // (WA Settings → Linked devices). Resolved upstream via GetUserInfo.
  // Includes a `current` JID so the UI can flag which row is *this* session.
  linkedDevices: async (): Promise<LinkedDevicesResponse> => {
    const res = await fetch('/api/v2/devices')
    if (!res.ok) return { current: '', devices: [] }
    return res.json()
  },
  // selfAbout reads / writes the current user's "About" line — the short bio
  // (e.g. "Available", "At work, ping me later") shown under your name in
  // profile cards. Bridge resolves it via GetUserInfo against the connected
  // device's own JID.
  selfAbout: async (): Promise<string> => {
    const res = await fetch('/api/v2/status/about')
    if (!res.ok) return ''
    const body = (await res.json()) as { text?: string }
    return body.text || ''
  },
  setSelfAbout: (text: string) =>
    fetch('/api/v2/status/about', {
      method: 'PUT',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ text }),
    }).then((r) => {
      if (!r.ok) throw new Error('Failed to save About')
      return r.json() as Promise<{ success: boolean }>
    }),
  // privacy returns the user's current privacy settings — exactly what WA's
  // "Settings → Privacy" panel shows. Whatsmeow's `PrivacySettings` struct
  // is serialised with PascalCase fields, so we expose the same shape here.
  // Every field is one of a small enum of strings — see the canonical list:
  //
  //   LastSeen / Status / Profile / GroupAdd:
  //     "all" | "contacts" | "contact_blacklist" | "none"
  //   ReadReceipts:  "all" | "none"
  //   Online:        "all" | "match_last_seen"
  //   CallAdd:       "all" | "known"
  //   Messages:      "all" | "contacts"
  //
  // The bridge falls back to "" for any setting WA hasn't yet synced — the
  // UI renders those as a neutral "Default" so we don't lie about what's
  // actually applied server-side.
  privacy: async (): Promise<PrivacySettings> => {
    const res = await fetch('/api/v2/privacy')
    if (!res.ok) throw new Error('Failed to load privacy settings')
    return res.json()
  },
  // setPrivacy writes one setting. setting names are the whatsmeow keys
  // (last / online / status / profile / readreceipts / groupadd / calladd /
  // messages / stickers / defense); value is one of the enums above.
  setPrivacy: (setting: string, value: string) =>
    fetch('/api/v2/privacy', {
      method: 'PUT',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ setting, value }),
    }).then((r) => {
      if (!r.ok) throw new Error('Failed to save privacy setting')
      return r.json() as Promise<{ success: boolean }>
    }),
  // blocklist returns the set of JIDs the current user has blocked. The
  // bridge wraps whatsmeow's GetBlocklist which returns `{ DHash, JIDs }`;
  // we just hand back the JID list — DHash is only useful for diffing on
  // the server. Used by Contact info to decide Block / Unblock label.
  blocklist: async (): Promise<string[]> => {
    const res = await fetch('/api/v2/blocklist')
    if (!res.ok) return []
    const body = (await res.json()) as { JIDs?: string[] }
    return body.JIDs || []
  },
  // blockContact blocks or unblocks `jid`. WA hides everything in both
  // directions while blocked (status, presence, profile photo, messages).
  // The bridge POSTs to /blocklist with action 'block' | 'unblock'.
  blockContact: (jid: string, action: 'block' | 'unblock') =>
    postBody<{ success: boolean }>('/api/v2/blocklist', { jid, action }),
  removeTaskCircle: (id: number, circleId: number) =>
    del(`/api/v2/tasks/${id}/circles`, { circle_id: circleId }),
  deleteCircle: (id: number) => del(`/api/v2/circles/${id}`),
  // archiveCircle hides a circle from the lists. Nothing is deleted. Its
  // sub-circles move up to its parents; moved_up lists them.
  archiveCircle: (id: number) =>
    postBody<{ archived_at: number; moved_up: number[] }>(`/api/v2/circles/${id}/archive`, {}),
  unarchiveCircle: (id: number) => postBody<{ archived_at: number }>(`/api/v2/circles/${id}/unarchive`, {}),
  addCircleMember: (id: number, member_type: MemberType, member_ref: string) =>
    postBody<{ success: boolean }>(`/api/v2/circles/${id}/members`, { member_type, member_ref }),
  removeCircleMember: (id: number, member_type: MemberType, member_ref: string) =>
    del(`/api/v2/circles/${id}/members`, { member_type, member_ref }),
  meetings: async (params: { status?: string; review?: string; upcoming?: boolean; limit?: number } = {}): Promise<Meeting[]> => {
    const q = new URLSearchParams()
    if (params.status) q.set('status', params.status)
    if (params.review) q.set('review', params.review)
    if (params.upcoming) q.set('upcoming', '1')
    if (params.limit) q.set('limit', String(params.limit))
    const res = await fetch('/api/v2/meetings' + (q.toString() ? '?' + q : ''))
    return res.json()
  },
  // Meetings touching one chat, for the bar above the composer.
  meetingsForChat: async (chatJID: string, withinDays = 7): Promise<Meeting[]> => {
    const res = await fetch(
      `/api/v2/meetings?chat_jid=${encodeURIComponent(chatJID)}&within=${withinDays}`,
    )
    return res.json()
  },
  // Chats that have a meeting still ahead — one call for the whole list,
  // rather than asking per chat.
  // The two things only you know about a person. Kept apart from the synced
  // contact fields, so a refresh from WhatsApp can never overwrite them.
  contactNotes: async (jid: string): Promise<{ kunya: string; how_we_met: string }> => {
    const res = await fetch(`/api/v2/contacts/${encodeURIComponent(jid)}/notes`)
    return res.json()
  },
  saveContactNotes: async (jid: string, kunya: string, how_we_met: string) => {
    const res = await fetch(`/api/v2/contacts/${encodeURIComponent(jid)}/notes`, {
      method: 'PUT',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ kunya, how_we_met }),
    })
    if (!res.ok) throw new Error(await res.text())
    return res.json()
  },
  // Chats carrying the intro label — what the filter shows. Both your own
  // decisions and the classifier's land here; removing the label removes the
  // chat from the filter. The call also classifies anything newly started.
  introLabelled: async (): Promise<string[]> => {
    const res = await fetch('/api/v2/contacts/intros/labelled')
    const d = await res.json()
    return d?.chat_jids || []
  },
  introChats: async (opts: { days?: number; tagId?: number } = {}): Promise<IntroChat[]> => {
    const q = new URLSearchParams()
    q.set('days', String(opts.days ?? 90))
    if (opts.tagId) q.set('tag_id', String(opts.tagId))
    const res = await fetch('/api/v2/contacts/intros?' + q)
    const d = await res.json()
    return d?.chats || []
  },
  meetingChats: async (): Promise<string[]> => {
    const res = await fetch('/api/v2/meetings/chats')
    const d = await res.json()
    return d?.chat_jids || []
  },
  meeting: async (id: number): Promise<Meeting> => {
    const res = await fetch(`/api/v2/meetings/${id}`)
    return res.json()
  },
  createMeeting: (m: Partial<Meeting>) => postBody<Meeting>('/api/v2/meetings', m),
  updateMeeting: async (id: number, patch: Partial<Meeting>): Promise<Meeting> => {
    const res = await fetch(`/api/v2/meetings/${id}`, {
      method: 'PUT',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(patch),
    })
    if (!res.ok) throw new Error(await res.text())
    return res.json()
  },
  deleteMeeting: (id: number) => del(`/api/v2/meetings/${id}`),
  reviewMeeting: (id: number, status: 'accepted' | 'rejected') =>
    postBody<{ id: number; review_status: string }>(`/api/v2/meetings/${id}/review`, { status }),
  addMeetingItem: (id: number, kind: MeetingItem['kind'], text: string) =>
    postBody<MeetingItem>(`/api/v2/meetings/${id}/items`, { kind, text }),
  updateMeetingItem: async (id: number, itemID: number, patch: Partial<MeetingItem>) => {
    const res = await fetch(`/api/v2/meetings/${id}/items/${itemID}`, {
      method: 'PUT',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(patch),
    })
    if (!res.ok) throw new Error(await res.text())
    return res.json()
  },
  deleteMeetingItem: (id: number, itemID: number) =>
    del(`/api/v2/meetings/${id}/items/${itemID}`),
  extractMeetings: (chat_jid: string, chat_name?: string, since?: number) =>
    postBody<{ run_id: string }>('/api/v2/meetings/extract', { chat_jid, chat_name, since }),
  meetingsRefreshStatus: async (): Promise<MeetingsRefreshStatus> => {
    const res = await fetch('/api/v2/meetings/refresh')
    if (!res.ok) throw new Error(await res.text())
    return res.json()
  },
  // Starts a background pass that re-reads chats for meeting changes. On
  // failure the thrown Error carries `status` (the HTTP code), so a caller
  // can tell "one is already running" (409) from a real failure.
  meetingsRefresh: async (
    body: { all?: boolean; chat_jid?: string; meeting_id?: number },
  ): Promise<{ run_id: string; chats: number }> => {
    const res = await fetch('/api/v2/meetings/refresh', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(body),
    })
    const data = await res.json().catch(() => ({}))
    if (!res.ok) {
      const err = new Error((data as { error?: string }).error || `${res.status}`) as Error & {
        status?: number
      }
      err.status = res.status
      throw err
    }
    return data as { run_id: string; chats: number }
  },

  // ── Debugging ──────────────────────────────────────────────────────────────
  debugOverview: async (): Promise<DebugOverview> => {
    const res = await fetch('/api/v2/debug/overview')
    if (!res.ok) throw new Error(await res.text())
    return res.json()
  },
  debugRuns: async (opts: { service?: string; status?: string; limit?: number } = {}) => {
    const q = new URLSearchParams()
    if (opts.service) q.set('service', opts.service)
    if (opts.status) q.set('status', opts.status)
    if (opts.limit) q.set('limit', String(opts.limit))
    const res = await fetch(`/api/v2/debug/runs?${q}`)
    if (!res.ok) throw new Error(await res.text())
    const body = (await res.json()) as { runs: ServiceRun[] | null }
    return body.runs ?? []
  },
  debugRun: async (id: string): Promise<{ run: ServiceRun; calls: LLMCall[] }> => {
    const res = await fetch(`/api/v2/debug/runs/${encodeURIComponent(id)}`)
    if (!res.ok) throw new Error(await res.text())
    const body = await res.json()
    return { run: body.run, calls: body.calls ?? [] }
  },
  debugLLM: async (
    opts: { service?: string; engine?: string; chat?: string; failed?: boolean; limit?: number } = {},
  ) => {
    const q = new URLSearchParams()
    if (opts.service) q.set('service', opts.service)
    if (opts.engine) q.set('engine', opts.engine)
    if (opts.chat) q.set('chat', opts.chat)
    if (opts.failed) q.set('failed', '1')
    if (opts.limit) q.set('limit', String(opts.limit))
    const res = await fetch(`/api/v2/debug/llm?${q}`)
    if (!res.ok) throw new Error(await res.text())
    const body = await res.json()
    return { calls: (body.calls ?? []) as LLMCall[], usage: body.usage }
  },
  debugLLMCall: async (id: number): Promise<LLMCall> => {
    const res = await fetch(`/api/v2/debug/llm/${id}`)
    if (!res.ok) throw new Error(await res.text())
    return res.json()
  },
  debugLogs: async (lines = 200): Promise<{ path: string; lines: string[]; note?: string }> => {
    const res = await fetch(`/api/v2/debug/logs?lines=${lines}`)
    if (!res.ok) throw new Error(await res.text())
    const body = await res.json()
    return { path: body.path, lines: body.lines ?? [], note: body.note }
  },

  // ── Meeting scanner ────────────────────────────────────────────────────────
  meetingScan: async (): Promise<{ status: MeetingScanStatus; queue: MeetingScanRow[] }> => {
    const res = await fetch('/api/v2/meetings/scan')
    if (!res.ok) throw new Error(await res.text())
    const body = await res.json()
    return { status: body.status, queue: body.queue ?? [] }
  },
  setMeetingScan: (patch: {
    enabled?: boolean
    cooldown_hours?: number
    run_now?: boolean
    chat_jid?: string
  }) =>
    postBody<{ status: MeetingScanStatus; run_id?: string }>('/api/v2/meetings/scan', patch),
  unassignedGroups: async (): Promise<UnassignedResponse> => {
    const res = await fetch('/api/v2/circles/unassigned')
    return res.json()
  },
  recommendations: async (limit = 5): Promise<RecsResponse> => {
    const res = await fetch(`/api/v2/circles/recommendations?limit=${limit}`)
    return res.json()
  },
  dismissRecommendation: (id: string) =>
    postBody<{ success: boolean }>('/api/v2/circles/recommendations/dismiss', { id }),
  // skipRecommendationMember rejects one item of a suggestion. Undo it with
  // restoreRecommendation(key).
  skipRecommendationMember: (id: string, circleId: number | undefined, ref: string) =>
    postBody<{ success: boolean; key: string }>('/api/v2/circles/recommendations/skip', {
      id,
      circle_id: circleId || 0,
      ref,
    }),
  restoreRecommendation: (id: string) =>
    postBody<{ success: boolean }>('/api/v2/circles/recommendations/restore', { id }),
  // applyRecommendation adds members to a circle (the suggested one or any
  // other) and hides the suggestion. Pass id '' for a plain add.
  applyRecommendation: (id: string, circleId: number, members: RecMember[]) =>
    postBody<{ success: boolean; added: number }>('/api/v2/circles/recommendations/apply', {
      id,
      circle_id: circleId,
      members,
    }),
  mergePreview: async (id: number, into: number): Promise<MergeResult> => {
    const res = await fetch(`/api/v2/circles/${id}/merge?into=${into}`)
    const data = await res.json().catch(() => ({}))
    if (!res.ok) throw new Error((data as { error?: string }).error || `${res.status}`)
    return data as MergeResult
  },
  mergeCircle: (id: number, into: number) =>
    postBody<MergeResult>(`/api/v2/circles/${id}/merge`, { into }),
  circlesForMember: async (type: 'group' | 'contact', ref: string): Promise<Circle[]> => {
    const res = await fetch(
      `/api/v2/circles/for-member?type=${type}&ref=${encodeURIComponent(ref)}`,
    )
    return res.json()
  },
}


// ── Debugging ────────────────────────────────────────────────────────────────
// One shape per background worker, so the screen renders one card each with no
// special cases. See internal/api/handler_debug.go.

export type ServiceHealth = 'ok' | 'idle' | 'off' | 'broken'

export type DebugService = {
  name: string
  does: string
  enabled: boolean
  running: boolean
  health: ServiceHealth
  schedule: string
  tick_seconds: number
  last_ticked_at?: number
  next_tick_at?: number
  last_run_id?: string
  detail?: Record<string, unknown>
  note?: string
}

export type DebugDependency = {
  name: string
  what: string
  ok: boolean
  path?: string
  url?: string
  models?: number
  error?: string
}

export type DebugOverview = {
  now: number
  services: DebugService[]
  dependencies: DebugDependency[]
  engine: {
    engine: string
    model: string
    meetings_supported: boolean
    meetings_error?: string
  }
  llm_log: { rows: number; bytes: number; oldest_at?: number; failed: number }
  process: {
    pid: number
    host: string
    go: string
    goroutines: number
    heap_mb: number
    started_at: number
    uptime_s: number
    workdir: string
  }
  database: Record<string, number | string>
  active_runs: ExtractionRunState[] | null
}

export type ServiceRun = {
  id: string
  service: string
  kind: string
  subject?: string
  label: string
  trigger: string
  status: string
  started_at: number
  ended_at?: number
  created: number
  summary?: string
  error?: string
  session_id?: string
  events?: { ts: number; seq: number; kind: string; name?: string; text?: string }[]
}

export type LLMCall = {
  id: number
  run_id?: string
  service: string
  engine: string
  model: string
  kind: string
  chat_jid?: string
  system_prompt?: string
  prompt?: string
  response?: string
  prompt_chars: number
  reply_chars: number
  latency_ms: number
  attempt: number
  ok: boolean
  error?: string
  created_at: number
}

export type MeetingScanStatus = {
  enabled: boolean
  cooldown_hours: number
  tick_seconds: number
  running: boolean
  last_run_id?: string
  last_ticked_at?: number
  next_tick_at?: number
  last_scanned: number
  last_flagged: number
  waiting: number
}

export type MeetingScanRow = {
  chat_jid: string
  chat_name: string
  last_msg_ts: number
  last_run_at: number
  last_run_id?: string
  hits: number
  last_hit_ts: number
  found: number
  updated_at: number
}

// Human labels for the history-period presets.
export const HISTORY_LABELS: Record<string, string> = {
  '3months': '3 months',
  '1year': '1 year',
  everything: 'Everything',
}
