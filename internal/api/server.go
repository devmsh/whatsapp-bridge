package api

import (
	"context"
	"fmt"
	"io/fs"
	"net/http"

	"whatsapp-bridge-v2/internal/config"
	"whatsapp-bridge-v2/internal/db"
	"whatsapp-bridge-v2/internal/extract"
	"whatsapp-bridge-v2/internal/llmlog"
	"whatsapp-bridge-v2/internal/wa"
)

// Server holds the HTTP server state.
type Server struct {
	store              *db.Store
	client             *wa.Client
	mediaDir           string
	port               int
	mux                *http.ServeMux
	cfg                *config.Config
	webFS              fs.FS
	fileServer         http.Handler
	profiles           *ProfileManager
	runs               *RunManager
	autoExtract        *AutoExtractor
	mediaUnderstanding *MediaUnderstandingManager
	meetingScan        *MeetingScanner
	meetingRefresh     *MeetingRefresher
	// meetingModel is the one shared "may I call the model" slot for meeting
	// work. The finder and the refresher both claim it before they start,
	// and release it when they finish, so the two never overlap. See
	// meetingModelSlot in meeting_refresh.go.
	meetingModel   *meetingModelSlot
	hiddenUnlocker *HiddenUnlocker
	// embedder gives messages vectors and keeps the meeting classifier, the
	// scanner's second signal next to the keyword rule. See embed_worker.go.
	embedder *EmbedWorker
	// testExtractor, when set, is the engine every extraction uses. Tests
	// only.
	testExtractor extract.Extractor
	// draftAgent, when set, runs in place of the draft-reply.mjs sidecar.
	// Tests only.
	draftAgent func(ctx context.Context, stdin string) (string, error)
	// voiceAgent, when set, runs in place of the voice-tts.mjs sidecar.
	// Tests only.
	voiceAgent func(ctx context.Context, stdin string) (string, error)
	// voiceHTTP, when set, is the HTTP client for voice downloads and the
	// ElevenLabs voice list. Tests only.
	voiceHTTP *http.Client
}

// StartProfiler starts the background entity-profiling worker and daily refresh.
// Also starts the continuous-extraction scheduler and media-understanding
// workers (all idle unless enabled).
func (s *Server) StartProfiler() {
	// Runs left "running" by a crash can never finish. Close them out before
	// anything new starts, so the debug screen shows the truth.
	if n := s.store.MarkStaleRunsInterrupted(); n > 0 {
		fmt.Printf("Marked %d run(s) interrupted by the last restart\n", n)
	}
	s.profiles.Start()
	s.autoExtract.Start()
	s.mediaUnderstanding.Start()
	s.meetingScan.Start()
	s.embedder.Start()
	s.startDebugHousekeeping()
	s.startTaskArchiver()
	s.startAutoReplier()
}

// NewServer creates a new API server. webFS is the embedded web UI (may be nil).
func NewServer(store *db.Store, client *wa.Client, mediaDir string, port int, cfg *config.Config, webFS fs.FS) *Server {
	s := &Server{
		store:    store,
		client:   client,
		mediaDir: mediaDir,
		port:     port,
		mux:      http.NewServeMux(),
		cfg:      cfg,
		webFS:    webFS,
	}
	if webFS != nil {
		s.fileServer = http.FileServerFS(webFS)
	}
	s.profiles = newProfileManager(s)
	s.runs = newRunManager(store)
	s.autoExtract = newAutoExtractor(s)
	s.mediaUnderstanding = newMediaManager(s)
	s.meetingModel = &meetingModelSlot{}
	s.meetingScan = newMeetingScanner(s)
	s.meetingRefresh = newMeetingRefresher(s)
	s.hiddenUnlocker = newHiddenUnlocker()
	embedOn, embedDir := true, "store/models/multilingual-e5-small"
	if cfg != nil {
		embedOn, embedDir = cfg.EmbedEnabled, cfg.EmbedModelDir
	}
	s.embedder = newEmbedWorker(s, embedOn, embedDir)

	// From here on, every model call is recorded. Set before any worker
	// starts, so nothing is missed at boot.
	llmlog.SetSink(store)
	s.registerRoutes()
	return s
}

func (s *Server) registerRoutes() {
	// Health
	s.mux.HandleFunc("/api/v2/health", s.handleHealth)
	s.mux.HandleFunc("/api/v2/capabilities", s.handleCapabilities)
	s.mux.HandleFunc("/api/v2/features", s.handleFeatures)

	// Debugging: what the background services did, and every model call.
	s.mux.HandleFunc("/api/v2/debug/overview", s.handleDebugOverview)
	s.mux.HandleFunc("/api/v2/debug/runs", s.handleDebugRuns)
	s.mux.HandleFunc("/api/v2/debug/runs/", s.handleDebugRun)
	s.mux.HandleFunc("/api/v2/debug/llm", s.handleDebugLLM)
	s.mux.HandleFunc("/api/v2/debug/llm/", s.handleDebugLLMCall)
	s.mux.HandleFunc("/api/v2/debug/logs", s.handleDebugLogs)

	// Auth / onboarding
	s.mux.HandleFunc("/api/v2/auth/status", s.handleAuthStatus)
	s.mux.HandleFunc("/api/v2/auth/stream", s.handleAuthStream)
	s.mux.HandleFunc("/api/v2/auth/login", s.handleAuthLogin)
	s.mux.HandleFunc("/api/v2/auth/logout", s.handleAuthLogout)

	// Send operations
	s.mux.HandleFunc("/api/v2/send", s.handleSend)
	s.mux.HandleFunc("/api/v2/send-location", s.handleSendLocation)
	s.mux.HandleFunc("/api/v2/send-contact", s.handleSendContact)
	// Recent stickers list — dedup of every sticker the bridge has seen,
	// newest-first. The composer's sticker tray feeds off this.
	s.mux.HandleFunc("/api/v2/stickers/recent", s.handleRecentStickers)
	s.mux.HandleFunc("/api/v2/reply", s.handleReply)
	s.mux.HandleFunc("/api/v2/react", s.handleReact)
	s.mux.HandleFunc("/api/v2/tts-send", s.handleTTSSend)
	s.mux.HandleFunc("/api/v2/voice-preview", s.handleVoicePreview)
	s.mux.HandleFunc("/api/v2/voice-preview/", s.handleVoicePreview)
	s.mux.HandleFunc("/api/v2/auto-replies", s.handleAutoReplies)
	s.mux.HandleFunc("/api/v2/auto-replies/", s.handleAutoReplies)
	s.mux.HandleFunc("/api/v2/mention", s.handleMention)
	s.mux.HandleFunc("/api/v2/forward", s.handleForward)
	s.mux.HandleFunc("/api/v2/uploads", s.handleUpload)

	// Messages
	s.mux.HandleFunc("/api/v2/messages", s.handleMessages)
	s.mux.HandleFunc("/api/v2/messages/mark-read", s.handleMarkRead)
	s.mux.HandleFunc("/api/v2/messages/", s.handleMessageByID)
	s.mux.HandleFunc("/api/v2/unread", s.handleUnread)
	s.mux.HandleFunc("/api/v2/starred", s.handleStarredList)
	s.mux.HandleFunc("/api/v2/mentions", s.handleMentionsList)
	s.mux.HandleFunc("/api/v2/mentions/dismiss", s.handleMentionDismiss)

	// Chats
	s.mux.HandleFunc("/api/v2/chats", s.handleChats)
	s.mux.HandleFunc("/api/v2/chats/", s.handleChatByJID)

	// Reply in my style: global settings, corrections, draft check
	s.mux.HandleFunc("/api/v2/style", s.handleStyle)
	s.mux.HandleFunc("/api/v2/style/", s.handleStyle)

	// Contacts
	s.mux.HandleFunc("/api/v2/contacts", s.handleContacts)
	s.mux.HandleFunc("/api/v2/contacts/check", s.handleContactsCheck)
	s.mux.HandleFunc("/api/v2/contacts/lookup-username", s.handleLookupUsername)
	s.mux.HandleFunc("/api/v2/contacts/fetch-usernames", s.handleFetchUsernames)
	s.mux.HandleFunc("/api/v2/contacts/by-username/", s.handleContactByUsername)
	s.mux.HandleFunc("/api/v2/contacts/tags", s.handleContactTagsMap)
	s.mux.HandleFunc("/api/v2/contacts/intros", s.handleIntroChats)
	s.mux.HandleFunc("/api/v2/contacts/intros/labelled", s.handleIntroLabelled)
	s.mux.HandleFunc("/api/v2/contacts/intros/config", s.handleIntroConfig)
	s.mux.HandleFunc("/api/v2/contacts/", s.handleContactByJID)

	// Tags
	s.mux.HandleFunc("/api/v2/tags", s.handleTags)
	s.mux.HandleFunc("/api/v2/tags/", s.handleTagByID)

	// Groups
	s.mux.HandleFunc("/api/v2/groups", s.handleGroups)
	s.mux.HandleFunc("/api/v2/groups/discover", s.handleGroupsDiscover)
	s.mux.HandleFunc("/api/v2/groups/join", s.handleGroupJoin)
	s.mux.HandleFunc("/api/v2/groups/", s.handleGroupByJID)

	// Presence
	s.mux.HandleFunc("/api/v2/presence", s.handlePresenceSet)
	s.mux.HandleFunc("/api/v2/presence/typing", s.handlePresenceTyping)
	s.mux.HandleFunc("/api/v2/presence/subscribe", s.handlePresenceSubscribe)
	s.mux.HandleFunc("/api/v2/presence/subscribe-bulk", s.handlePresenceSubscribeBulk)
	s.mux.HandleFunc("/api/v2/presence/", s.handlePresenceGet)
	// Single-shot typing snapshot for the chat list — every chat with a
	// fresh 'composing' beacon, returned in one call. See handler doc.
	s.mux.HandleFunc("/api/v2/typing", s.handleTypingSnapshot)
	// Self linked-devices list (WA Settings → Linked devices). Resolved via
	// GetUserInfo against the connected device's own JID.
	s.mux.HandleFunc("/api/v2/devices", s.handleLinkedDevices)

	// Newsletters
	s.mux.HandleFunc("/api/v2/newsletters", s.handleNewsletters)
	s.mux.HandleFunc("/api/v2/newsletters/", s.handleNewsletterByJID)

	// Polls
	s.mux.HandleFunc("/api/v2/polls", s.handlePollCreate)
	s.mux.HandleFunc("/api/v2/polls/", s.handlePollByID)

	// Privacy
	s.mux.HandleFunc("/api/v2/privacy", s.handlePrivacy)
	s.mux.HandleFunc("/api/v2/blocklist", s.handleBlocklist)

	// Status
	s.mux.HandleFunc("/api/v2/status/about", s.handleStatusAbout)
	s.mux.HandleFunc("/api/v2/status/privacy", s.handleStatusPrivacy)

	// Calls
	s.mux.HandleFunc("/api/v2/calls", s.handleCallsList)
	s.mux.HandleFunc("/api/v2/calls/", s.handleCallByID)

	// Media
	s.mux.HandleFunc("/api/v2/media/", s.handleMedia)
	s.mux.HandleFunc("/api/v2/avatars/", s.handleAvatar)

	// Scan (CSV endpoints for HQ intelligence)
	s.mux.HandleFunc("/api/v2/scan/messages", s.handleScanMessages)
	s.mux.HandleFunc("/api/v2/scan/groups", s.handleScanGroups)

	// Stream (SSE real-time message push)
	s.mux.HandleFunc("/api/v2/stream", s.handleStream)

	// Circles (clusters of groups/contacts/circles)
	s.mux.HandleFunc("/api/v2/circles", s.handleCircles)
	s.mux.HandleFunc("/api/v2/circles/recommendations", s.handleCircleRecommendations)
	s.mux.HandleFunc("/api/v2/circles/recommendations/dismiss", s.handleRecDismiss)
	s.mux.HandleFunc("/api/v2/circles/recommendations/restore", s.handleRecRestore)
	s.mux.HandleFunc("/api/v2/circles/recommendations/apply", s.handleRecApply)
	s.mux.HandleFunc("/api/v2/circles/recommendations/skip", s.handleRecSkip)
	s.mux.HandleFunc("/api/v2/circles/for-member", s.handleCircleForMember)
	s.mux.HandleFunc("/api/v2/circles/unassigned", s.handleCircleUnassigned)
	s.mux.HandleFunc("/api/v2/circles/recent", s.handleCircleRecent)
	s.mux.HandleFunc("/api/v2/circles/chat-map", s.handleCircleChatMap)
	s.mux.HandleFunc("/api/v2/circles/counts", s.handleCircleCounts)
	s.mux.HandleFunc("/api/v2/circles/", s.handleCircleByID)

	// Meetings (prepared meetings: agenda, requirements, cross-chat trail)
	s.mux.HandleFunc("/api/v2/meetings", s.requireFeature(db.FeatureMeetings, s.handleMeetings))
	s.mux.HandleFunc("/api/v2/meetings/extract", s.requireFeature(db.FeatureMeetings, s.handleMeetingExtract))
	s.mux.HandleFunc("/api/v2/meetings/scan", s.requireFeature(db.FeatureMeetings, s.handleMeetingScan))
	s.mux.HandleFunc("/api/v2/meetings/chats", s.requireFeature(db.FeatureMeetings, s.handleMeetingChats))
	s.mux.HandleFunc("/api/v2/meetings/resync-circles", s.requireFeature(db.FeatureMeetings, s.handleMeetingsResyncCircles))
	s.mux.HandleFunc("/api/v2/meetings/refresh", s.requireFeature(db.FeatureMeetings, s.handleMeetingRefresh))
	s.mux.HandleFunc("/api/v2/meetings/", s.requireFeature(db.FeatureMeetings, s.handleMeetingByID))

	// Embedding filter (message vectors + meeting classifier)
	s.mux.HandleFunc("/api/v2/embeddings/status", s.handleEmbeddingsStatus)

	// Tasks (work items on top of WhatsApp content)
	s.mux.HandleFunc("/api/v2/tasks", s.handleTasks)
	s.mux.HandleFunc("/api/v2/tasks/extract", s.handleTaskExtract)
	s.mux.HandleFunc("/api/v2/tasks/cluster", s.handleClusterTasks)
	s.mux.HandleFunc("/api/v2/tasks/counts", s.handleTaskCounts)
	s.mux.HandleFunc("/api/v2/me", s.handleMe)
	s.mux.HandleFunc("/api/v2/tasks/", s.handleTaskByID)

	// Extraction history (read straight from the Agent SDK session store, no DB)
	s.mux.HandleFunc("/api/v2/extractions", s.handleExtractions)
	s.mux.HandleFunc("/api/v2/extractions/transcript", s.handleExtractionTranscript)
	s.mux.HandleFunc("/api/v2/extractions/mark", s.handleExtractionMark)
	s.mux.HandleFunc("/api/v2/extractions/runs", s.handleRunsRoot)
	s.mux.HandleFunc("/api/v2/extractions/runs/", s.handleRunsRoot)

	// Daily briefings (AI digest of tasks + signal chats + awaiting-reply)
	s.mux.HandleFunc("/api/v2/briefings", s.handleBriefingsRoot)
	s.mux.HandleFunc("/api/v2/briefings/", s.handleBriefingsRoot)

	// Auto / continuous extraction
	s.mux.HandleFunc("/api/v2/extractions/auto", s.handleAutoExtract)
	s.mux.HandleFunc("/api/v2/extractions/backfill", s.handleExtractionBackfill)
	s.mux.HandleFunc("/api/v2/extractions/stats", s.handleExtractionStats)
	s.mux.HandleFunc("/api/v2/extractions/models", s.handleExtractionModels)
	s.mux.HandleFunc("/api/v2/extractions/engine", s.handleExtractionEngine)

	// Universal search (contacts + groups + circles + tasks + messages)
	s.mux.HandleFunc("/api/v2/search", s.handleSearch)

	// Media understanding (voice transcription + image description)
	s.mux.HandleFunc("/api/v2/media/understanding", s.handleMediaUnderstanding)

	// Hidden chats — lock / unlock with PIN + Touch ID.
	s.mux.HandleFunc("/api/v2/hidden/status", s.handleHiddenStatus)
	s.mux.HandleFunc("/api/v2/hidden/list", s.handleHiddenList)
	s.mux.HandleFunc("/api/v2/hidden/pin/setup", s.handleHiddenPinSetup)
	s.mux.HandleFunc("/api/v2/hidden/unlock/pin", s.handleHiddenUnlockPin)
	// macOS app second factor — see handler_hidden_native.go for why the
	// browser's WebAuthn path cannot work inside a WKWebView.
	s.mux.HandleFunc("/api/v2/hidden/unlock/native", s.handleHiddenUnlockNative)
	s.mux.HandleFunc("/api/v2/hidden/native/key-path", s.handleHiddenNativeKeyPath)
	s.mux.HandleFunc("/api/v2/hidden/webauthn/register/options", s.handleHiddenWARegisterOptions)
	s.mux.HandleFunc("/api/v2/hidden/webauthn/register/verify", s.handleHiddenWARegisterVerify)
	s.mux.HandleFunc("/api/v2/hidden/webauthn/auth/options", s.handleHiddenWAAuthOptions)
	s.mux.HandleFunc("/api/v2/hidden/webauthn/auth/verify", s.handleHiddenWAAuthVerify)
	s.mux.HandleFunc("/api/v2/hidden/webauthn/chat/options", s.handleHiddenWAChatOptions)
	s.mux.HandleFunc("/api/v2/hidden/webauthn/chat/verify", s.handleHiddenWAChatVerify)
	s.mux.HandleFunc("/api/v2/hidden/lock", s.handleHiddenLock)

	// Entity profiles (AI-written purpose descriptions; background-refreshed)
	s.mux.HandleFunc("/api/v2/profiles", s.handleProfile)
	s.mux.HandleFunc("/api/v2/profiles/regenerate", s.handleProfileRegenerate)
	s.mux.HandleFunc("/api/v2/profiles/status", s.handleProfilesStatus)

	// Stats
	s.mux.HandleFunc("/api/v2/stats/messages", s.handleStatsMessages)

	// Working hours (auto-mute outside business hours)
	s.mux.HandleFunc("/api/v2/working-hours", s.handleWorkingHours)

	// Settings
	s.mux.HandleFunc("/api/v2/settings/media", s.handleSettingsMedia)
	s.mux.HandleFunc("/api/v2/settings/hidden-storage", s.handleSettingsHiddenStorage)
	s.mux.HandleFunc("/api/v2/settings/history", s.handleSettingsHistory)

	// Sync
	s.mux.HandleFunc("/api/v2/sync/progress", s.handleSyncProgress)
	s.mux.HandleFunc("/api/v2/sync/contacts", s.handleSyncContacts)
	s.mux.HandleFunc("/api/v2/sync/history", s.handleSyncHistory)
	s.mux.HandleFunc("/api/v2/sync/app-state-replay", s.handleSyncAppStateReplay)
	s.mux.HandleFunc("/api/v2/sync/app-state-recover", s.handleSyncAppStateRecover)
	s.mux.HandleFunc("/api/v2/sync/migrate-lid", s.handleSyncMigrateLID)
	s.mux.HandleFunc("/api/v2/sync/state/", s.handleSyncState)

	// Embedded web UI (catch-all — least specific, matched last).
	if s.fileServer != nil {
		s.mux.HandleFunc("/", s.handleSPA)
	}
}

// Start begins listening on the configured bind address and port.
func (s *Server) Start() error {
	bind := s.cfg.BindAddr
	if bind == "" {
		bind = "127.0.0.1"
	}
	addr := fmt.Sprintf("%s:%d", bind, s.port)
	fmt.Printf("Server listening on http://%s\n", addr)
	return http.ListenAndServe(addr, s.mux)
}
