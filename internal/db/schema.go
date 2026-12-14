package db

import (
	"database/sql"
	"fmt"
)

// Schema is the complete DDL for the bridge database.
// Every table maps to a whatsmeow type. Column names are snake_case
// versions of the Go struct field names.
const Schema = `
CREATE TABLE IF NOT EXISTS messages (
    id                TEXT    NOT NULL,
    chat_jid          TEXT    NOT NULL,
    sender            TEXT    NOT NULL,
    sender_name       TEXT    NOT NULL DEFAULT '',
    push_name         TEXT    NOT NULL DEFAULT '',
    content           TEXT    NOT NULL DEFAULT '',
    timestamp         INTEGER NOT NULL,
    is_from_me        INTEGER NOT NULL DEFAULT 0,
    is_group          INTEGER NOT NULL DEFAULT 0,
    message_type      TEXT    NOT NULL DEFAULT '',
    device_id         TEXT    NOT NULL DEFAULT '',
    is_ephemeral      INTEGER NOT NULL DEFAULT 0,
    is_view_once      INTEGER NOT NULL DEFAULT 0,
    is_forwarded      INTEGER NOT NULL DEFAULT 0,
    forward_score     INTEGER NOT NULL DEFAULT 0,
    is_edit           INTEGER NOT NULL DEFAULT 0,
    edit_timestamp    INTEGER NOT NULL DEFAULT 0,
    original_id       TEXT    NOT NULL DEFAULT '',
    is_deleted        INTEGER NOT NULL DEFAULT 0,
    deleted_at        INTEGER NOT NULL DEFAULT 0,
    deleted_by        TEXT    NOT NULL DEFAULT '',
    media_type        TEXT    NOT NULL DEFAULT '',
    media_path        TEXT    NOT NULL DEFAULT '',
    media_mime        TEXT    NOT NULL DEFAULT '',
    media_size        INTEGER NOT NULL DEFAULT 0,
    media_caption     TEXT    NOT NULL DEFAULT '',
    media_filename    TEXT    NOT NULL DEFAULT '',
    thumbnail_path    TEXT    NOT NULL DEFAULT '',
    media_sha256      TEXT    NOT NULL DEFAULT '',
    reply_to_id       TEXT    NOT NULL DEFAULT '',
    reply_to_sender   TEXT    NOT NULL DEFAULT '',
    reply_to_content  TEXT    NOT NULL DEFAULT '',
    mentions          TEXT    NOT NULL DEFAULT '',
    latitude          REAL    NOT NULL DEFAULT 0,
    longitude         REAL    NOT NULL DEFAULT 0,
    location_name     TEXT    NOT NULL DEFAULT '',
    location_address  TEXT    NOT NULL DEFAULT '',
    vcard_name        TEXT    NOT NULL DEFAULT '',
    vcard_data        TEXT    NOT NULL DEFAULT '',
    poll_id           TEXT    NOT NULL DEFAULT '',
    sticker_pack      TEXT    NOT NULL DEFAULT '',
    broadcast_list_jid TEXT   NOT NULL DEFAULT '',
    PRIMARY KEY (id, chat_jid)
);
CREATE INDEX IF NOT EXISTS idx_messages_chat_ts ON messages(chat_jid, timestamp);
CREATE INDEX IF NOT EXISTS idx_messages_sender ON messages(sender);
CREATE INDEX IF NOT EXISTS idx_messages_timestamp ON messages(timestamp);

CREATE TABLE IF NOT EXISTS chats (
    jid                TEXT    PRIMARY KEY,
    name               TEXT    NOT NULL DEFAULT '',
    chat_type          TEXT    NOT NULL DEFAULT '',
    last_message_at    INTEGER NOT NULL DEFAULT 0,
    unread_count       INTEGER NOT NULL DEFAULT 0,
    is_archived        INTEGER NOT NULL DEFAULT 0,
    is_pinned          INTEGER NOT NULL DEFAULT 0,
    is_muted           INTEGER NOT NULL DEFAULT 0,
    muted_until        INTEGER NOT NULL DEFAULT 0,
    disappearing_timer INTEGER NOT NULL DEFAULT 0,
    deleted_at         INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_chats_last_msg ON chats(last_message_at);

CREATE TABLE IF NOT EXISTS contacts (
    jid            TEXT    PRIMARY KEY,
    lid            TEXT    NOT NULL DEFAULT '',
    phone          TEXT    NOT NULL DEFAULT '',
    name           TEXT    NOT NULL DEFAULT '',
    push_name      TEXT    NOT NULL DEFAULT '',
    business_name  TEXT    NOT NULL DEFAULT '',
    verified_name  TEXT    NOT NULL DEFAULT '',
    is_business    INTEGER NOT NULL DEFAULT 0,
    status_text    TEXT    NOT NULL DEFAULT '',
    status_set_at  INTEGER NOT NULL DEFAULT 0,
    picture_id     TEXT    NOT NULL DEFAULT '',
    picture_url    TEXT    NOT NULL DEFAULT '',
    first_seen     INTEGER NOT NULL DEFAULT 0,
    last_seen      INTEGER NOT NULL DEFAULT 0,
    -- Two things only you know, which no sync can supply.
    --
    -- kunya is the Arabic teknonym ("أبو فلان") — often how someone is really
    -- addressed, and rarely what WhatsApp carries in the name field.
    --
    -- how_we_met is where the person came from: who introduced you, when and
    -- why. It is context the AI has no other way to learn, and it is the
    -- difference between "a contact" and "the person Abdullah sent me to about
    -- the QRT file".
    --
    -- Both survive contact sync: every writer names its columns, so a refresh
    -- from WhatsApp cannot overwrite them.
    kunya          TEXT    NOT NULL DEFAULT '',
    how_we_met     TEXT    NOT NULL DEFAULT '',
    -- WhatsApp username (@handle). Written when WhatsApp has sent it
    -- (contact app-state, history-sync inline contacts) or after a live
    -- usync username lookup. Empty means we do not know it, not that they
    -- have none.
    username       TEXT    NOT NULL DEFAULT '',
    updated_at     INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_contacts_lid ON contacts(lid);
CREATE INDEX IF NOT EXISTS idx_contacts_phone ON contacts(phone);

CREATE TABLE IF NOT EXISTS groups (
    jid                            TEXT    PRIMARY KEY,
    owner_jid                      TEXT    NOT NULL DEFAULT '',
    name                           TEXT    NOT NULL DEFAULT '',
    name_set_at                    INTEGER NOT NULL DEFAULT 0,
    name_set_by                    TEXT    NOT NULL DEFAULT '',
    topic                          TEXT    NOT NULL DEFAULT '',
    topic_id                       TEXT    NOT NULL DEFAULT '',
    topic_set_at                   INTEGER NOT NULL DEFAULT 0,
    topic_set_by                   TEXT    NOT NULL DEFAULT '',
    topic_deleted                  INTEGER NOT NULL DEFAULT 0,
    is_locked                      INTEGER NOT NULL DEFAULT 0,
    is_announce                    INTEGER NOT NULL DEFAULT 0,
    announce_version_id            TEXT    NOT NULL DEFAULT '',
    is_ephemeral                   INTEGER NOT NULL DEFAULT 0,
    disappearing_timer             INTEGER NOT NULL DEFAULT 0,
    is_incognito                   INTEGER NOT NULL DEFAULT 0,
    is_parent                      INTEGER NOT NULL DEFAULT 0,
    default_membership_approval_mode TEXT  NOT NULL DEFAULT '',
    linked_parent_jid              TEXT    NOT NULL DEFAULT '',
    is_default_sub                 INTEGER NOT NULL DEFAULT 0,
    member_add_mode                TEXT    NOT NULL DEFAULT '',
    join_approval_required         INTEGER NOT NULL DEFAULT 0,
    group_created                  INTEGER NOT NULL DEFAULT 0,
    creator_country_code           TEXT    NOT NULL DEFAULT '',
    participant_count              INTEGER NOT NULL DEFAULT 0,
    suspended                      INTEGER NOT NULL DEFAULT 0,
    left_at                        INTEGER NOT NULL DEFAULT 0,
    updated_at                     INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS group_participants (
    group_jid      TEXT    NOT NULL,
    jid            TEXT    NOT NULL,
    phone          TEXT    NOT NULL DEFAULT '',
    lid            TEXT    NOT NULL DEFAULT '',
    is_admin       INTEGER NOT NULL DEFAULT 0,
    is_super_admin INTEGER NOT NULL DEFAULT 0,
    display_name   TEXT    NOT NULL DEFAULT '',
    username       TEXT    NOT NULL DEFAULT '',
    error_code     INTEGER NOT NULL DEFAULT 0,
    updated_at     INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (group_jid, jid)
);
CREATE INDEX IF NOT EXISTS idx_gp_group ON group_participants(group_jid);

CREATE TABLE IF NOT EXISTS reactions (
    message_id  TEXT    NOT NULL,
    chat_jid    TEXT    NOT NULL,
    sender      TEXT    NOT NULL,
    sender_name TEXT    NOT NULL DEFAULT '',
    emoji       TEXT    NOT NULL DEFAULT '',
    timestamp   INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (message_id, chat_jid, sender)
);
CREATE INDEX IF NOT EXISTS idx_reactions_msg ON reactions(message_id, chat_jid);

CREATE TABLE IF NOT EXISTS receipts (
    message_id   TEXT    NOT NULL,
    chat_jid     TEXT    NOT NULL,
    sender_jid   TEXT    NOT NULL,
    receipt_type TEXT    NOT NULL DEFAULT '',
    timestamp    INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (message_id, chat_jid, sender_jid, receipt_type)
);
CREATE INDEX IF NOT EXISTS idx_receipts_msg ON receipts(message_id, chat_jid);

CREATE TABLE IF NOT EXISTS calls (
    call_id         TEXT    PRIMARY KEY,
    from_jid        TEXT    NOT NULL DEFAULT '',
    timestamp       INTEGER NOT NULL DEFAULT 0,
    call_creator    TEXT    NOT NULL DEFAULT '',
    group_jid       TEXT    NOT NULL DEFAULT '',
    event_type      TEXT    NOT NULL DEFAULT '',
    remote_platform TEXT    NOT NULL DEFAULT '',
    remote_version  TEXT    NOT NULL DEFAULT '',
    data            TEXT    NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_calls_ts ON calls(timestamp);

CREATE TABLE IF NOT EXISTS newsletters (
    jid                TEXT    PRIMARY KEY,
    name               TEXT    NOT NULL DEFAULT '',
    description        TEXT    NOT NULL DEFAULT '',
    subscriber_count   INTEGER NOT NULL DEFAULT 0,
    verification_state TEXT    NOT NULL DEFAULT '',
    picture_id         TEXT    NOT NULL DEFAULT '',
    picture_url        TEXT    NOT NULL DEFAULT '',
    invite_code        TEXT    NOT NULL DEFAULT '',
    role               TEXT    NOT NULL DEFAULT '',
    muted              TEXT    NOT NULL DEFAULT '',
    state              TEXT    NOT NULL DEFAULT '',
    creation_time      INTEGER NOT NULL DEFAULT 0,
    updated_at         INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS polls (
    message_id     TEXT    NOT NULL,
    chat_jid       TEXT    NOT NULL,
    question       TEXT    NOT NULL DEFAULT '',
    options        TEXT    NOT NULL DEFAULT '',
    max_selections INTEGER NOT NULL DEFAULT 0,
    created_at     INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (message_id, chat_jid)
);

CREATE TABLE IF NOT EXISTS poll_votes (
    poll_message_id  TEXT    NOT NULL,
    poll_chat_jid    TEXT    NOT NULL,
    voter_jid        TEXT    NOT NULL,
    selected_options TEXT    NOT NULL DEFAULT '',
    timestamp        INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (poll_message_id, poll_chat_jid, voter_jid)
);

CREATE TABLE IF NOT EXISTS events_log (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    event_type TEXT    NOT NULL DEFAULT '',
    jid        TEXT    NOT NULL DEFAULT '',
    actor_jid  TEXT    NOT NULL DEFAULT '',
    data       TEXT    NOT NULL DEFAULT '',
    timestamp  INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_events_ts ON events_log(timestamp);
CREATE INDEX IF NOT EXISTS idx_events_jid ON events_log(jid);

-- Starred (bookmarked) messages. Local state only — WhatsApp's own star sync
-- isn't reliable across devices, so we maintain our own list. starred_at lets
-- the Starred panel show the most-recently-flagged messages first.
CREATE TABLE IF NOT EXISTS starred_messages (
    chat_jid   TEXT    NOT NULL,
    message_id TEXT    NOT NULL,
    starred_at INTEGER NOT NULL,
    PRIMARY KEY (chat_jid, message_id)
);
CREATE INDEX IF NOT EXISTS idx_starred_at ON starred_messages(starred_at);

-- Mentions the user has dismissed from the Mentions page, without replying.
-- Local state only, like starred_messages — WhatsApp has no "dismiss" concept.
CREATE TABLE IF NOT EXISTS dismissed_mentions (
    chat_jid      TEXT    NOT NULL,
    message_id    TEXT    NOT NULL,
    dismissed_at  INTEGER NOT NULL,
    PRIMARY KEY (chat_jid, message_id)
);

CREATE TABLE IF NOT EXISTS presence_cache (
    jid        TEXT    PRIMARY KEY,
    status     TEXT    NOT NULL DEFAULT '',
    last_seen  INTEGER NOT NULL DEFAULT 0,
    updated_at INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS sync_state (
    key        TEXT    PRIMARY KEY,
    value      TEXT    NOT NULL DEFAULT '',
    updated_at INTEGER NOT NULL DEFAULT 0
);

-- Circles: user-defined clusters of groups, contacts, and other circles.
-- Membership is many-to-many and circles may nest (cycles are rejected in code).
CREATE TABLE IF NOT EXISTS circles (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    name       TEXT    NOT NULL,
    color      TEXT    NOT NULL DEFAULT '',
    notes      TEXT    NOT NULL DEFAULT '',
    keywords   TEXT    NOT NULL DEFAULT '',
    created_at INTEGER NOT NULL DEFAULT 0,
    updated_at INTEGER NOT NULL DEFAULT 0,
    archived_at INTEGER NOT NULL DEFAULT 0  -- 0 = active; see circle_archive.go
);

CREATE TABLE IF NOT EXISTS circle_members (
    circle_id   INTEGER NOT NULL,
    member_type TEXT    NOT NULL,            -- 'group' | 'contact' | 'circle'
    member_ref  TEXT    NOT NULL,            -- JID for group/contact; circle id for circle
    added_at    INTEGER NOT NULL DEFAULT 0,
    -- contacts only: 'manual' (added by hand) | 'auto' (came with a group,
    -- old rule; the cleanup tool removes these)
    source      TEXT    NOT NULL DEFAULT 'manual',
    PRIMARY KEY (circle_id, member_type, member_ref),
    FOREIGN KEY (circle_id) REFERENCES circles(id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS idx_circle_members_ref ON circle_members(member_type, member_ref);

-- Tags: user-defined labels (company, position, anything) for contacts.
CREATE TABLE IF NOT EXISTS tags (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    name       TEXT    NOT NULL UNIQUE,
    color      TEXT    NOT NULL DEFAULT '',
    created_at INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS contact_tags (
    contact_jid TEXT    NOT NULL,
    tag_id      INTEGER NOT NULL,
    added_at    INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (contact_jid, tag_id),
    FOREIGN KEY (tag_id) REFERENCES tags(id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS idx_contact_tags_jid ON contact_tags(contact_jid);

-- Tasks: work items built on top of WhatsApp content. A task can span multiple
-- chats/groups (origin in one, completion in another) via task_messages.
CREATE TABLE IF NOT EXISTS tasks (
    id                INTEGER PRIMARY KEY AUTOINCREMENT,
    title             TEXT    NOT NULL,
    description       TEXT    NOT NULL DEFAULT '',
    status            TEXT    NOT NULL DEFAULT 'open',   -- open | in_progress | done | cancelled | archived
    priority          TEXT    NOT NULL DEFAULT 'normal', -- low | normal | high
    assignee_jid      TEXT    NOT NULL DEFAULT '',
    creator_jid       TEXT    NOT NULL DEFAULT '',
    due_at            INTEGER NOT NULL DEFAULT 0,
    completed_at      INTEGER NOT NULL DEFAULT 0,
    origin_chat_jid   TEXT    NOT NULL DEFAULT '',
    origin_message_id TEXT    NOT NULL DEFAULT '',
    review_status     TEXT    NOT NULL DEFAULT 'accepted', -- pending_review | accepted | rejected
    parent_id         INTEGER DEFAULT NULL REFERENCES tasks(id) ON DELETE SET NULL,
    created_at        INTEGER NOT NULL DEFAULT 0,
    updated_at        INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_tasks_status ON tasks(status);
CREATE INDEX IF NOT EXISTS idx_tasks_assignee ON tasks(assignee_jid);
-- review_status index is created by the migration in db.go after the ALTER.

-- task_messages links a task to messages across any chats (cross-chat tasks).
CREATE TABLE IF NOT EXISTS task_messages (
    task_id    INTEGER NOT NULL,
    chat_jid   TEXT    NOT NULL,
    message_id TEXT    NOT NULL DEFAULT '',
    role       TEXT    NOT NULL DEFAULT 'related', -- origin | completion | comment | attachment | related
    added_at   INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (task_id, chat_jid, message_id, role),
    FOREIGN KEY (task_id) REFERENCES tasks(id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS idx_task_messages_task ON task_messages(task_id);
CREATE INDEX IF NOT EXISTS idx_task_messages_chat ON task_messages(chat_jid);
CREATE INDEX IF NOT EXISTS idx_task_messages_msg ON task_messages(message_id, chat_jid);

-- task_suggestions are guesses the user settles with one click. Today only
-- kind 'maybe_done': the completion check found proof it was not sure of
-- (confidence 0.5 to 0.8), so the task stays open and waits for a yes or no.
-- A dismissed row stays: the same message never suggests it again.
CREATE TABLE IF NOT EXISTS task_suggestions (
    task_id    INTEGER NOT NULL,
    chat_jid   TEXT    NOT NULL,
    message_id TEXT    NOT NULL,
    kind       TEXT    NOT NULL DEFAULT 'maybe_done',
    confidence REAL    NOT NULL DEFAULT 0,
    evidence   TEXT    NOT NULL DEFAULT '',
    status     TEXT    NOT NULL DEFAULT 'pending', -- pending | confirmed | dismissed
    created_at INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (task_id, chat_jid, message_id, kind),
    FOREIGN KEY (task_id) REFERENCES tasks(id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS idx_task_suggestions_status ON task_suggestions(kind, status);

-- task_circles pins a task to circles. source says how the link was made:
-- chat | person | ai | manual | legacy (old rule). Parents are rolled up at
-- read time, never stored.
CREATE TABLE IF NOT EXISTS task_circles (
    task_id    INTEGER NOT NULL,
    circle_id  INTEGER NOT NULL,
    added_at   INTEGER NOT NULL DEFAULT 0,
    source     TEXT    NOT NULL DEFAULT 'legacy', -- never 'manual': old code must not pin by mistake
    confidence REAL    NOT NULL DEFAULT 0,
    PRIMARY KEY (task_id, circle_id),
    FOREIGN KEY (task_id) REFERENCES tasks(id) ON DELETE CASCADE,
    FOREIGN KEY (circle_id) REFERENCES circles(id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS idx_task_circles_circle ON task_circles(circle_id);

-- entity_profiles: an AI-written (and user-editable) "purpose" description for
-- each circle, group, and contact/DM. Used as context for task extraction.
-- Refreshed on a 7-working-day cadence; a manual edit pins source='manual'.
CREATE TABLE IF NOT EXISTS entity_profiles (
    entity_type        TEXT    NOT NULL,            -- 'circle' | 'group' | 'contact'
    entity_ref         TEXT    NOT NULL,            -- JID for group/contact; circle id for circle
    description        TEXT    NOT NULL DEFAULT '',
    source             TEXT    NOT NULL DEFAULT 'auto', -- 'auto' | 'manual'
    msg_count_at_gen   INTEGER NOT NULL DEFAULT 0,   -- message count when last generated (staleness by activity)
    status             TEXT    NOT NULL DEFAULT 'pending', -- 'pending' | 'ok' | 'empty' | 'error'
    error              TEXT    NOT NULL DEFAULT '',
    generated_at       INTEGER NOT NULL DEFAULT 0,
    updated_at         INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (entity_type, entity_ref)
);
CREATE INDEX IF NOT EXISTS idx_profiles_generated ON entity_profiles(generated_at);
CREATE INDEX IF NOT EXISTS idx_profiles_status ON entity_profiles(status);

-- hidden_chats: chats the user has explicitly hidden. They are FILTERED OUT
-- of every AI feature unconditionally (extraction, profiling, briefing, draft
-- replies, search, dashboards) and from UI lists unless the request carries a
-- valid unlock token. AI never processes hidden chats — not even when unlocked.
CREATE TABLE IF NOT EXISTS hidden_chats (
    chat_jid TEXT    PRIMARY KEY,
    added_at INTEGER NOT NULL DEFAULT 0
);

-- media_understanding: AI-derived text for media messages.
-- One row per (message, kind). Used to enrich extractions and the UI:
--   kind='transcript'  — voice notes / audio, via whisper-cli (local).
--   kind='description' — images, via Claude vision.
CREATE TABLE IF NOT EXISTS media_understanding (
    chat_jid     TEXT    NOT NULL,
    message_id   TEXT    NOT NULL,
    kind         TEXT    NOT NULL,            -- 'transcript' | 'description'
    content      TEXT    NOT NULL DEFAULT '',
    status       TEXT    NOT NULL DEFAULT 'pending', -- 'pending' | 'ok' | 'error' | 'skipped'
    error        TEXT    NOT NULL DEFAULT '',
    generated_at INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (chat_jid, message_id, kind),
    FOREIGN KEY (chat_jid, message_id) REFERENCES messages(chat_jid, id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS idx_mu_status ON media_understanding(status);

-- briefings: AI-written daily digests (today / overdue / signal chats /
-- awaiting reply). One row per generated briefing. The data column is the
-- full JSON blob that the UI renders directly.
CREATE TABLE IF NOT EXISTS briefings (
    id            INTEGER PRIMARY KEY AUTOINCREMENT,
    for_date      TEXT    NOT NULL,            -- YYYY-MM-DD (local)
    data          TEXT    NOT NULL DEFAULT '', -- JSON
    generated_at  INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_briefings_date ON briefings(for_date);

-- chat_extraction_state: per-chat watermark for INCREMENTAL task extraction.
-- After a successful extraction sweep, last_msg_ts is set to the chat's max
-- message timestamp at that moment. The next run starts at last_msg_ts and
-- only sees new messages.
CREATE TABLE IF NOT EXISTS chat_extraction_state (
    chat_jid        TEXT    PRIMARY KEY,
    last_msg_ts     INTEGER NOT NULL DEFAULT 0,
    last_session_id TEXT    NOT NULL DEFAULT '',
    updated_at      INTEGER NOT NULL DEFAULT 0
);

-- client_chats: chats the user marked as a CLIENT chat. In such a chat, a
-- client's request to the user's team becomes a task of kind team_client.
-- In every other chat only work on the user or asked by the user counts.
CREATE TABLE IF NOT EXISTS client_chats (
    chat_jid TEXT    PRIMARY KEY,
    added_at INTEGER NOT NULL DEFAULT 0
);

-- circle_digests: AI-written incremental digest for one circle (overdue /
-- today / signal chats / awaiting reply, scoped to the circle's flattened
-- chats). One row per circle, upserted on regenerate (not append-only, unlike
-- briefings). last_msg_ts is the watermark: the newest message timestamp seen
-- across the circle's chats at generation time, used to decide when enough
-- new activity has accrued to warrant a refresh.
CREATE TABLE IF NOT EXISTS circle_digests (
    circle_id     INTEGER PRIMARY KEY,
    summary       TEXT    NOT NULL DEFAULT '',
    data          TEXT    NOT NULL DEFAULT '', -- full briefingPayload-shaped JSON
    last_msg_ts   INTEGER NOT NULL DEFAULT 0,
    generated_at  INTEGER NOT NULL DEFAULT 0
);

-- Meetings -------------------------------------------------------------------
--
-- A meeting is NOT a task with a date. The difference came out of reading how
-- meetings actually get arranged over WhatsApp:
--
--   * They are negotiated, not set. "هل من ٥-٧ او ٥:٣٠-٧:٣٠ او ٦-٨" — so a
--     meeting holds proposed options and a status, not just one timestamp.
--   * They live across several chats at once. The same invite goes out in three
--     separate DMs with no group anywhere; meeting_messages is what ties those
--     together, the same way task_messages does for tasks.
--   * They have a life before and after: requirements that decide whether the
--     meeting happens at all, an agenda, then notes and next steps.
--   * Place is often physical ("في مكتبنا بجاده ٣٠"), not a link.
--
-- WhatsApp is the first source, not the only one: the source and external_id
-- leave room for a calendar to be linked later without reshaping the table.
CREATE TABLE IF NOT EXISTS meetings (
    id                  INTEGER PRIMARY KEY AUTOINCREMENT,
    title               TEXT    NOT NULL DEFAULT '',
    purpose             TEXT    NOT NULL DEFAULT '',
    -- proposed | confirmed | held | cancelled
    status              TEXT    NOT NULL DEFAULT 'proposed',
    -- 0 when no time is agreed yet, which is the normal state while a meeting
    -- is still being negotiated.
    starts_at           INTEGER NOT NULL DEFAULT 0,
    ends_at             INTEGER NOT NULL DEFAULT 0,
    tz                  TEXT    NOT NULL DEFAULT '',
    -- JSON array of slots still on the table, e.g. ["Sat 17:00","Sun 20:30"].
    time_options        TEXT    NOT NULL DEFAULT '',
    -- online | in_person | hybrid
    mode                TEXT    NOT NULL DEFAULT '',
    -- Offline place, in the three shapes it actually arrives in: free text
    -- ("مكتبنا بجاده ٣٠"), a Google Maps link (nearly always a maps.app.goo.gl
    -- short link — there are no long-form maps URLs in the real chats), and a
    -- native WhatsApp location pin, which carries coordinates and no URL.
    location            TEXT    NOT NULL DEFAULT '',
    location_url        TEXT    NOT NULL DEFAULT '',
    location_lat        REAL    NOT NULL DEFAULT 0,
    location_lng        REAL    NOT NULL DEFAULT 0,
    link                TEXT    NOT NULL DEFAULT '',
    -- Normalised join code (e.g. a Meet code). This is the key that proves two
    -- chats are talking about ONE meeting, so it is indexed.
    link_code           TEXT    NOT NULL DEFAULT '',
    notes               TEXT    NOT NULL DEFAULT '',
    -- A meeting held to prepare another one: "نجلس الأحد قبل اجتماع orbit".
    prepares_meeting_id INTEGER REFERENCES meetings(id) ON DELETE SET NULL,
    -- Free text for now: "اجتماعنا الاسبوعي السبت، ويستثنى السبت القادم".
    recurrence          TEXT    NOT NULL DEFAULT '',
    source              TEXT    NOT NULL DEFAULT 'whatsapp',
    external_id         TEXT    NOT NULL DEFAULT '',
    origin_chat_jid     TEXT    NOT NULL DEFAULT '',
    origin_message_id   TEXT    NOT NULL DEFAULT '',
    confidence          REAL    NOT NULL DEFAULT 0,
    -- pending | accepted | rejected — AI-found meetings land as pending.
    review_status       TEXT    NOT NULL DEFAULT 'accepted',
    created_at          INTEGER NOT NULL DEFAULT 0,
    updated_at          INTEGER NOT NULL DEFAULT 0,
    -- Follow-up watermark: messages in the meeting's chats up to this time
    -- were already read for changes. A new message after checked_ts is what
    -- makes a meeting worth reading again.
    checked_ts          INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_meetings_starts ON meetings(starts_at);
CREATE INDEX IF NOT EXISTS idx_meetings_status ON meetings(status, review_status);
CREATE INDEX IF NOT EXISTS idx_meetings_code   ON meetings(link_code);

-- Who is in the meeting. People come from different chats, so this is keyed by
-- JID and carries the name as seen, for someone with no contact row yet.
CREATE TABLE IF NOT EXISTS meeting_participants (
    meeting_id INTEGER NOT NULL REFERENCES meetings(id) ON DELETE CASCADE,
    jid        TEXT    NOT NULL,
    name       TEXT    NOT NULL DEFAULT '',
    -- organizer | required | optional | external
    role       TEXT    NOT NULL DEFAULT 'required',
    -- unknown | yes | no | maybe  ("العمور مش هيقدر بكره")
    rsvp       TEXT    NOT NULL DEFAULT 'unknown',
    note       TEXT    NOT NULL DEFAULT '',
    added_at   INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (meeting_id, jid)
);

-- The cross-chat trail. Every message that arranged, prepared or followed up
-- the meeting, wherever it was said. This is the part a calendar cannot hold.
CREATE TABLE IF NOT EXISTS meeting_messages (
    meeting_id INTEGER NOT NULL REFERENCES meetings(id) ON DELETE CASCADE,
    chat_jid   TEXT    NOT NULL,
    message_id TEXT    NOT NULL,
    -- origin | scheduling | agenda | requirement | prep | invite | note | next_step | related
    role       TEXT    NOT NULL DEFAULT 'related',
    added_at   INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (meeting_id, chat_jid, message_id)
);
CREATE INDEX IF NOT EXISTS idx_meeting_msgs_chat ON meeting_messages(chat_jid, message_id);

-- Agenda points, entry requirements and next steps share one shape: a line of
-- text, someone who owns it, and whether it is done. Keeping them in one table
-- means "turn this next step into a task" and "tick this requirement" are the
-- same code path.
CREATE TABLE IF NOT EXISTS meeting_items (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    meeting_id INTEGER NOT NULL REFERENCES meetings(id) ON DELETE CASCADE,
    -- agenda | requirement | next_step
    kind       TEXT    NOT NULL,
    text       TEXT    NOT NULL,
    done       INTEGER NOT NULL DEFAULT 0,
    owner_jid  TEXT    NOT NULL DEFAULT '',
    -- set when a next step has been promoted into the tasks module
    task_id    INTEGER REFERENCES tasks(id) ON DELETE SET NULL,
    position   INTEGER NOT NULL DEFAULT 0,
    created_at INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_meeting_items ON meeting_items(meeting_id, kind, position);

CREATE TABLE IF NOT EXISTS meeting_circles (
    meeting_id INTEGER NOT NULL REFERENCES meetings(id) ON DELETE CASCADE,
    circle_id  INTEGER NOT NULL REFERENCES circles(id) ON DELETE CASCADE,
    added_at   INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (meeting_id, circle_id)
);

-- meeting_changes: the history of a meeting after it was first found. Every
-- automatic edit (the model reading a new message, or a rule closing a dead
-- meeting) and every manual edit lands here, one row per changed field, so
-- any change can be traced back to the one message or rule that caused it.
CREATE TABLE IF NOT EXISTS meeting_changes (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    meeting_id INTEGER NOT NULL REFERENCES meetings(id) ON DELETE CASCADE,
    -- status, starts_at, time_options, mode, location, link, agenda, title, purpose
    field      TEXT    NOT NULL,
    old_value  TEXT    NOT NULL DEFAULT '',
    new_value  TEXT    NOT NULL DEFAULT '',
    -- One short sentence: what happened, for a human reading the history.
    note       TEXT    NOT NULL DEFAULT '',
    -- model | rule | user — who made this change.
    source     TEXT    NOT NULL DEFAULT 'model',
    chat_jid   TEXT    NOT NULL DEFAULT '',
    message_id TEXT    NOT NULL DEFAULT '',
    run_id     TEXT    NOT NULL DEFAULT '',
    created_at INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_meeting_changes ON meeting_changes(meeting_id, created_at);

-- What the extraction engine did, and why.
--
-- Quality is invisible without these. A precision problem shows up here as a
-- rising rejection count with a reason attached, rather than as a vague sense
-- that the task list has gone noisy.
CREATE TABLE IF NOT EXISTS extraction_calls (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    run_id      TEXT    NOT NULL DEFAULT '',
    chat_jid    TEXT    NOT NULL DEFAULT '',
    chunk_index INTEGER NOT NULL DEFAULT 0,
    engine      TEXT    NOT NULL DEFAULT '',
    kind        TEXT    NOT NULL DEFAULT 'extract',   -- extract | completion
    messages    INTEGER NOT NULL DEFAULT 0,
    chars       INTEGER NOT NULL DEFAULT 0,
    latency_ms  INTEGER NOT NULL DEFAULT 0,
    proposed    INTEGER NOT NULL DEFAULT 0,
    verified    INTEGER NOT NULL DEFAULT 0,
    rejected    INTEGER NOT NULL DEFAULT 0,
    created_at  INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_extraction_calls_run ON extraction_calls(run_id, created_at);

-- Every proposal that did not survive checking, with the reason. This is the
-- eval signal: a model that starts fabricating shows up as bad_quote climbing.
CREATE TABLE IF NOT EXISTS extraction_rejections (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    run_id      TEXT    NOT NULL DEFAULT '',
    chat_jid    TEXT    NOT NULL DEFAULT '',
    evidence_id TEXT    NOT NULL DEFAULT '',
    title       TEXT    NOT NULL DEFAULT '',
    reason      TEXT    NOT NULL DEFAULT '',
    created_at  INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_extraction_rejections ON extraction_rejections(reason, created_at);

-- Debugging ------------------------------------------------------------------
--
-- Three tables that exist only so the system can be watched from the outside.
-- Nothing here changes what the bridge does; it records what it did.

-- llm_calls: every single call to a model, whatever made it.
--
-- The old extraction_calls table counts calls. This one keeps the words: the
-- exact prompt sent and the exact answer that came back. When a model starts
-- returning nonsense, the counts say "something is wrong" and this says what.
--
-- Text is capped at 64KB per side and rows are deleted after 14 days, so the
-- table stays a debugging window, not an archive.
CREATE TABLE IF NOT EXISTS llm_calls (
    id            INTEGER PRIMARY KEY AUTOINCREMENT,
    run_id        TEXT    NOT NULL DEFAULT '',
    service       TEXT    NOT NULL DEFAULT '',   -- tasks | meetings | media | profiles | ...
    engine        TEXT    NOT NULL DEFAULT '',   -- ollama | claude | codex
    model         TEXT    NOT NULL DEFAULT '',
    kind          TEXT    NOT NULL DEFAULT '',   -- extract | judge | completion | meetings | describe | ...
    chat_jid      TEXT    NOT NULL DEFAULT '',
    system_prompt TEXT    NOT NULL DEFAULT '',
    prompt        TEXT    NOT NULL DEFAULT '',
    response      TEXT    NOT NULL DEFAULT '',
    prompt_chars  INTEGER NOT NULL DEFAULT 0,
    reply_chars   INTEGER NOT NULL DEFAULT 0,
    latency_ms    INTEGER NOT NULL DEFAULT 0,
    attempt       INTEGER NOT NULL DEFAULT 1,
    ok            INTEGER NOT NULL DEFAULT 1,
    error         TEXT    NOT NULL DEFAULT '',
    created_at    INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_llm_calls_time ON llm_calls(created_at DESC);
CREATE INDEX IF NOT EXISTS idx_llm_calls_run  ON llm_calls(run_id, created_at);

-- service_runs: run history that survives a restart.
--
-- RunManager keeps live runs in memory and forgets them thirty minutes after
-- they end, which is fine for a progress bar and useless for "why did the
-- nightly sweep stop last Tuesday". Every run is mirrored here when it starts
-- and again when it ends, events included.
CREATE TABLE IF NOT EXISTS service_runs (
    id          TEXT    PRIMARY KEY,             -- the RunManager id
    service     TEXT    NOT NULL DEFAULT '',     -- tasks | meetings | profiles | digest | ...
    kind        TEXT    NOT NULL DEFAULT '',     -- chat | circle | meetings
    subject     TEXT    NOT NULL DEFAULT '',     -- chat jid or circle id
    label       TEXT    NOT NULL DEFAULT '',
    trigger     TEXT    NOT NULL DEFAULT 'manual', -- manual | auto | startup
    status      TEXT    NOT NULL DEFAULT '',
    started_at  INTEGER NOT NULL DEFAULT 0,
    ended_at    INTEGER NOT NULL DEFAULT 0,
    created     INTEGER NOT NULL DEFAULT 0,      -- how many things it made
    summary     TEXT    NOT NULL DEFAULT '',
    error       TEXT    NOT NULL DEFAULT '',
    session_id  TEXT    NOT NULL DEFAULT '',
    events      TEXT    NOT NULL DEFAULT ''      -- JSON array, capped
);
CREATE INDEX IF NOT EXISTS idx_service_runs_time ON service_runs(started_at DESC);
CREATE INDEX IF NOT EXISTS idx_service_runs_svc  ON service_runs(service, started_at DESC);

-- meeting_scan_state: the per-chat watermark for MEETING extraction.
--
-- The twin of chat_extraction_state, kept apart on purpose: tasks and meetings
-- are found by different passes that move at different speeds, and sharing one
-- watermark would mean whichever ran first hid the messages from the other.
--
-- hits counts messages since the watermark that read like meeting talk. It is
-- what decides whether a chat is worth a model call at all.
CREATE TABLE IF NOT EXISTS meeting_scan_state (
    chat_jid     TEXT    PRIMARY KEY,
    last_msg_ts  INTEGER NOT NULL DEFAULT 0,  -- watermark: scanned up to here
    last_run_at  INTEGER NOT NULL DEFAULT 0,  -- when a model last read this chat
    last_run_id  TEXT    NOT NULL DEFAULT '',
    hits         INTEGER NOT NULL DEFAULT 0,  -- meeting-ish messages waiting
    last_hit_ts  INTEGER NOT NULL DEFAULT 0,
    found        INTEGER NOT NULL DEFAULT 0,  -- meetings created from this chat
    updated_at   INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_meeting_scan_hits ON meeting_scan_state(hits DESC, last_run_at);

-- message_embeddings: one vector per message, made by a small local model
-- (see internal/embed). vec is float32 little-endian. A classifier scores the
-- vectors to help the meeting scanner. Hidden chats never get a vector.
CREATE TABLE IF NOT EXISTS message_embeddings (
    message_id TEXT    NOT NULL,
    chat_jid   TEXT    NOT NULL,
    model      TEXT    NOT NULL,
    vec        BLOB    NOT NULL,
    created_at INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (message_id, chat_jid)
);
CREATE INDEX IF NOT EXISTS idx_message_embeddings_chat ON message_embeddings(chat_jid);

-- chat_style: facts the user gives about the person in one chat, for
-- "reply in my style". private keeps the chat out of batch work.
-- auto_reply is this chat's own auto reply switch. ai_question_at is when
-- someone here asked if the replies are AI (0 = never).
CREATE TABLE IF NOT EXISTS chat_style (
    chat_jid       TEXT PRIMARY KEY,
    gender         TEXT    NOT NULL DEFAULT '',
    nickname       TEXT    NOT NULL DEFAULT '',
    relation       TEXT    NOT NULL DEFAULT '',
    private        INTEGER NOT NULL DEFAULT 0,
    auto_reply     INTEGER NOT NULL DEFAULT 0,
    ai_question_at INTEGER NOT NULL DEFAULT 0,
    updated_at     INTEGER NOT NULL DEFAULT 0
);

-- style_corrections: dated notes on how the user writes ("too long",
-- "I never say that"). chat_jid '' = for every chat.
CREATE TABLE IF NOT EXISTS style_corrections (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    chat_jid   TEXT    NOT NULL DEFAULT '',
    text       TEXT    NOT NULL,
    created_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_style_corrections_chat ON style_corrections(chat_jid);

-- auto_replies: the log of every auto reply: sent, left for the user, or
-- failed. One row per trigger message, so a message is never answered twice.
CREATE TABLE IF NOT EXISTS auto_replies (
    id              INTEGER PRIMARY KEY AUTOINCREMENT,
    chat_jid        TEXT    NOT NULL,
    trigger_msg_id  TEXT    NOT NULL DEFAULT '',
    trigger_preview TEXT    NOT NULL DEFAULT '',
    status          TEXT    NOT NULL,
    reason          TEXT    NOT NULL DEFAULT '',
    text            TEXT    NOT NULL DEFAULT '',
    options         TEXT    NOT NULL DEFAULT '[]',
    sent_msg_id     TEXT    NOT NULL DEFAULT '',
    created_at      INTEGER NOT NULL,
    seen            INTEGER NOT NULL DEFAULT 0,
    UNIQUE(chat_jid, trigger_msg_id)
);
CREATE INDEX IF NOT EXISTS idx_auto_replies_seen ON auto_replies(seen, created_at);
`

// MigrateUsernameColumns adds username TEXT to contacts and group_participants
// on databases created before those columns existed. It is idempotent: it
// checks PRAGMA table_info and only ALTER TABLEs when the column is missing,
// so running it twice (or after Schema already created the column) is a no-op.
func MigrateUsernameColumns(sqlDB *sql.DB) error {
	if err := addColumnIfMissing(sqlDB, "contacts", "username", "TEXT NOT NULL DEFAULT ''"); err != nil {
		return err
	}
	if err := addColumnIfMissing(sqlDB, "group_participants", "username", "TEXT NOT NULL DEFAULT ''"); err != nil {
		return err
	}
	if _, err := sqlDB.Exec(`CREATE INDEX IF NOT EXISTS idx_contacts_username ON contacts(username) WHERE username != ''`); err != nil {
		return fmt.Errorf("index contacts.username: %w", err)
	}
	return nil
}

func addColumnIfMissing(sqlDB *sql.DB, table, column, decl string) error {
	has, err := tableHasColumn(sqlDB, table, column)
	if err != nil {
		return err
	}
	if has {
		return nil
	}
	stmt := fmt.Sprintf("ALTER TABLE %s ADD COLUMN %s %s", table, column, decl)
	if _, err := sqlDB.Exec(stmt); err != nil {
		return fmt.Errorf("add %s.%s: %w", table, column, err)
	}
	return nil
}

func tableHasColumn(sqlDB *sql.DB, table, column string) (bool, error) {
	rows, err := sqlDB.Query("PRAGMA table_info(" + table + ")")
	if err != nil {
		return false, fmt.Errorf("PRAGMA table_info(%s): %w", table, err)
	}
	defer rows.Close()
	for rows.Next() {
		var cid, notnull, pk int
		var name, ctype string
		var dflt sql.NullString
		if err := rows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk); err != nil {
			return false, err
		}
		if name == column {
			return true, nil
		}
	}
	return false, rows.Err()
}
