package db

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"

	_ "github.com/mattn/go-sqlite3"
)

// Store wraps the SQLite database connection.
type Store struct {
	DB *sql.DB
}

// NewStore opens (or creates) the SQLite database at path,
// enables WAL mode and foreign keys, and runs the full schema.
func NewStore(path string) (*Store, error) {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return nil, fmt.Errorf("create db dir: %w", err)
	}

	dsn := fmt.Sprintf("file:%s?_journal_mode=WAL&_foreign_keys=on&_busy_timeout=5000", path)
	sqlDB, err := sql.Open("sqlite3", dsn)
	if err != nil {
		return nil, fmt.Errorf("open db: %w", err)
	}

	if _, err := sqlDB.Exec(Schema); err != nil {
		sqlDB.Close()
		return nil, fmt.Errorf("apply schema: %w", err)
	}

	// Idempotent column migrations for tables that predate a column.
	// Errors (e.g. "duplicate column name") are expected and ignored.
	for _, stmt := range []string{
		`ALTER TABLE circles ADD COLUMN keywords TEXT NOT NULL DEFAULT ''`,
		// archived_at: when the user archived the circle (0 = active). An
		// archived circle keeps its rows; it is only left out of the lists.
		`ALTER TABLE circles ADD COLUMN archived_at INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE tasks ADD COLUMN review_status TEXT NOT NULL DEFAULT 'accepted'`,
		`ALTER TABLE tasks ADD COLUMN parent_id INTEGER DEFAULT NULL REFERENCES tasks(id) ON DELETE SET NULL`,
		// "refined" tracks whether a transcript row went through the LLM
		// refinement pass. 0 = raw whisper output, 1 = refined (or N/A for
		// image descriptions which don't need refinement).
		`ALTER TABLE media_understanding ADD COLUMN refined INTEGER NOT NULL DEFAULT 0`,
		// "refine_attempts" bounds retries when the refiner returns nothing.
		// Without a cap the backfill loop re-selects a failing row every 15s
		// forever, spending an LLM call each cycle.
		`ALTER TABLE media_understanding ADD COLUMN refine_attempts INTEGER NOT NULL DEFAULT 0`,
		// "left_at" marks when we detected the local account is no longer a
		// member of a group (left, removed, or the group was deleted). Groups
		// sync only ever added/updated rows and never noticed a group drop out
		// of the authoritative GetJoinedGroups() list, so exits from another
		// device (phone, other companion) were never reflected locally.
		`ALTER TABLE groups ADD COLUMN left_at INTEGER NOT NULL DEFAULT 0`,
		// "deleted_at" marks a chat the user deleted outright (exit + delete a
		// group, or delete a conversation). WhatsApp removes such a chat from the
		// list completely — it does not show it full of deleted messages, which
		// is what we used to do because DeleteChat was handled like ClearChat.
		// The rows stay so history and media survive; the chat is just not shown
		// and the AI leaves it alone. A newer message clears the mark, the same
		// way WhatsApp brings a deleted conversation back.
		`ALTER TABLE chats ADD COLUMN deleted_at INTEGER NOT NULL DEFAULT 0`,
		// Offline meeting location. Added right after the meetings table shipped,
		// so existing databases need the columns bolted on.
		`ALTER TABLE meetings ADD COLUMN location_url TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE meetings ADD COLUMN location_lat REAL NOT NULL DEFAULT 0`,
		`ALTER TABLE meetings ADD COLUMN location_lng REAL NOT NULL DEFAULT 0`,
		// Your own notes on a person: the kunya they are actually called by, and
		// how you came to know them. Contact sync never touches either.
		`ALTER TABLE contacts ADD COLUMN kunya TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE contacts ADD COLUMN how_we_met TEXT NOT NULL DEFAULT ''`,
		// What the extraction engine found, and how sure it was. The evidence
		// quote is the reviewer's whole job made easy: it is the words that
		// caused the task, so accepting or rejecting takes two seconds.
		`ALTER TABLE tasks ADD COLUMN evidence TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE tasks ADD COLUMN engine TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE tasks ADD COLUMN confidence REAL NOT NULL DEFAULT 0`,
		// kind says who must act on a task: on_me | asked_by_me | team_client
		// ("" = unknown). Old rows get it once from backfillTaskKinds.
		`ALTER TABLE tasks ADD COLUMN kind TEXT NOT NULL DEFAULT ''`,
		// archived_at: when the sweep archived an old open task (0 = not
		// archived). revived_at: when the user brought it back; the task then
		// gets 90 new days from this moment (see task_archive.go).
		`ALTER TABLE tasks ADD COLUMN archived_at INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE tasks ADD COLUMN revived_at INTEGER NOT NULL DEFAULT 0`,
		// checked_ts is the live-meetings follow-up watermark: messages in the
		// meeting's chats up to this time were already read for changes. Added
		// after the meetings table shipped, so existing databases need it bolted
		// on the same way location_url was above.
		`ALTER TABLE meetings ADD COLUMN checked_ts INTEGER NOT NULL DEFAULT 0`,
		// media_sha256 is the hex SHA-256 of the media file (WhatsApp sends it
		// as FileSHA256). Many messages can share one file on disk: when a file
		// with the same hash is already saved, a new message points to it and
		// we do not download it again.
		`ALTER TABLE messages ADD COLUMN media_sha256 TEXT NOT NULL DEFAULT ''`,
		// Indexes after the columns they depend on exist (so re-runs are safe).
		`CREATE INDEX IF NOT EXISTS idx_messages_media_sha256 ON messages(media_sha256) WHERE media_sha256 != ''`,
		`CREATE INDEX IF NOT EXISTS idx_tasks_review ON tasks(review_status)`,
		`CREATE INDEX IF NOT EXISTS idx_tasks_parent ON tasks(parent_id)`,
		`CREATE INDEX IF NOT EXISTS idx_tasks_kind ON tasks(kind)`,
		`CREATE INDEX IF NOT EXISTS idx_tasks_origin ON tasks(origin_chat_jid)`,
		`CREATE INDEX IF NOT EXISTS idx_mu_refined ON media_understanding(kind, refined, status)`,
	} {
		sqlDB.Exec(stmt)
	}

	if err := MigrateUsernameColumns(sqlDB); err != nil {
		sqlDB.Close()
		return nil, fmt.Errorf("migrate username columns: %w", err)
	}

	if err := migrateCircleSources(sqlDB); err != nil {
		sqlDB.Close()
		return nil, fmt.Errorf("migrate circle sources: %w", err)
	}

	if err := seedClientChats(sqlDB); err != nil {
		sqlDB.Close()
		return nil, fmt.Errorf("seed client chats: %w", err)
	}

	// Model error text saved as a purpose or a briefing (older builds did
	// this). Runs every start; it changes nothing once the rows are clean.
	if p, d, err := ClearModelErrors(sqlDB); err != nil {
		sqlDB.Close()
		return nil, fmt.Errorf("clear model errors: %w", err)
	} else if p+d > 0 {
		fmt.Printf("db: cleared model error text from %d profiles and %d briefings\n", p, d)
	}

	st := &Store{DB: sqlDB}
	if err := st.backfillTaskKinds(); err != nil {
		sqlDB.Close()
		return nil, fmt.Errorf("backfill task kinds: %w", err)
	}
	return st, nil
}

// Close shuts down the database connection.
func (s *Store) Close() error {
	return s.DB.Close()
}
