package store

import (
	"context"
	cryptorand "crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/fastclaw-ai/fastclaw/internal/logx"
	_ "github.com/lib/pq"  // PostgreSQL driver
	_ "modernc.org/sqlite" // SQLite driver (pure Go)
)

// DBStore implements Store using a SQL database (PostgreSQL or SQLite).
type DBStore struct {
	db      *sql.DB
	dialect string // "postgres" or "sqlite"
	dsn     string
}

// NewDBStore creates a database-backed store.
func NewDBStore(dialect, dsn string) (*DBStore, error) {
	db, err := sql.Open(driverName(dialect), dsn)
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", dialect, err)
	}
	// SQLite serializes all writes through a single global lock; granting
	// 25 parallel connections makes the userland queue *deeper* without
	// adding throughput, and on a busy install (cron scheduler + web
	// traffic) it quickly stacks up SQLITE_BUSY past the busy_timeout.
	// Postgres handles real concurrency, so we keep the wider pool there.
	if dialect == "sqlite" {
		db.SetMaxOpenConns(1)
		db.SetMaxIdleConns(1)
	} else {
		db.SetMaxOpenConns(25)
		db.SetMaxIdleConns(5)
	}
	db.SetConnMaxLifetime(5 * time.Minute)
	if err := db.Ping(); err != nil {
		db.Close()
		return nil, fmt.Errorf("ping %s: %w", dialect, err)
	}
	return &DBStore{db: db, dialect: dialect, dsn: dsn}, nil
}

// DB returns the underlying *sql.DB so satellite packages (e.g.
// internal/usage) can run their own queries against the same
// connection pool without re-opening the DSN.
func (d *DBStore) DB() *sql.DB { return d.db }

// DSN returns the opened database DSN for auxiliary consumers such as
// listener/broadcast layers that need a raw connection string.
func (d *DBStore) DSN() string { return d.dsn }

// Dialect returns "postgres" or "sqlite" so satellite packages can pick
// the right placeholder syntax / upsert form for their queries.
func (d *DBStore) Dialect() string { return d.dialect }

func driverName(dialect string) string {
	switch dialect {
	case "postgres":
		return "postgres"
	case "sqlite":
		return "sqlite"
	default:
		return dialect
	}
}

// Migrate creates tables if they don't exist. The schema is the canonical
// shape — there are no in-place ALTERs because there is no installed base
// from before this rewrite.
func (d *DBStore) Migrate(ctx context.Context) error {
	// Pre-DDL renames have to run before migrationSQL — otherwise the
	// `CREATE TABLE IF NOT EXISTS <new_name>` lines below would create
	// an empty target ahead of the rename and trip the "both tables
	// exist" branch.
	if err := d.migrateRenameChatEventsToSessionEvents(ctx); err != nil {
		return fmt.Errorf("migrate chat_events → session_events: %w", err)
	}
	for _, stmt := range d.migrationSQL() {
		if _, err := d.db.ExecContext(ctx, stmt); err != nil {
			return fmt.Errorf("migrate: %w\nSQL: %s", err, stmt)
		}
	}
	if err := d.migrateAgentFilesUserID(ctx); err != nil {
		return fmt.Errorf("migrate agent_files.user_id: %w", err)
	}
	if err := d.migrateAgentsDropTemplateID(ctx); err != nil {
		return fmt.Errorf("migrate agents.template_id drop: %w", err)
	}
	if err := d.migrateAgentsDropModel(ctx); err != nil {
		return fmt.Errorf("migrate agents.model drop: %w", err)
	}
	if err := d.migrateSkillsAgentEntriesSplit(ctx); err != nil {
		return fmt.Errorf("migrate skills.agentEntries split: %w", err)
	}
	if err := d.migrateAgentFilesDropTemplate(ctx); err != nil {
		return fmt.Errorf("migrate agent_files drop template: %w", err)
	}
	if err := d.migrateUsersAppUserCols(ctx); err != nil {
		return fmt.Errorf("migrate users app_user cols: %w", err)
	}
	if err := d.migrateUsersAddAuthSource(ctx); err != nil {
		return fmt.Errorf("migrate users.auth_source: %w", err)
	}
	if err := d.migrateAPIKeysAddType(ctx); err != nil {
		return fmt.Errorf("migrate apikeys.type: %w", err)
	}
	if err := d.migrateUsersAvatarURL(ctx); err != nil {
		return fmt.Errorf("migrate users.avatar_url: %w", err)
	}
	if err := d.migrateCronJobsFailureCount(ctx); err != nil {
		return fmt.Errorf("migrate cron_jobs.failure_count: %w", err)
	}
	if err := d.migrateAgentsAddIsPublic(ctx); err != nil {
		return fmt.Errorf("migrate agents.is_public: %w", err)
	}
	if err := d.migrateAgentsAddVisibility(ctx); err != nil {
		return fmt.Errorf("migrate agents.visibility: %w", err)
	}
	if err := d.migrateAgentsAddSource(ctx); err != nil {
		return fmt.Errorf("migrate agents.source: %w", err)
	}
	if err := d.migrateDropAgentGrants(ctx); err != nil {
		return fmt.Errorf("migrate drop agent_grants: %w", err)
	}
	if err := d.migrateUsersAddAgentQuota(ctx); err != nil {
		return fmt.Errorf("migrate users.agent_quota: %w", err)
	}
	if err := d.migrateGroupsAddScope(ctx); err != nil {
		return fmt.Errorf("migrate groups.scope: %w", err)
	}
	if err := d.migrateSessionsAddChannelTriple(ctx); err != nil {
		return fmt.Errorf("migrate sessions channel triple: %w", err)
	}
	if err := d.migrateConfigsScopeToUserAgent(ctx); err != nil {
		return fmt.Errorf("migrate configs scope→(user_id,agent_id): %w", err)
	}
	if err := d.migrateCronJobsAddUserID(ctx); err != nil {
		return fmt.Errorf("migrate cron_jobs.user_id: %w", err)
	}
	if err := d.migrateConfigsAddScopeColumn(ctx); err != nil {
		return fmt.Errorf("migrate configs.scope: %w", err)
	}
	if err := d.migrateSessionsAddProjectID(ctx); err != nil {
		return fmt.Errorf("migrate sessions.project_id: %w", err)
	}
	if err := d.migrateProjectsAddWorkspaceMode(ctx); err != nil {
		return fmt.Errorf("migrate projects.workspace_mode: %w", err)
	}
	if err := d.migrateSessionMessagesAddOrigin(ctx); err != nil {
		return fmt.Errorf("migrate session_messages.origin: %w", err)
	}
	if err := d.migrateSessionTurnsAddTurnID(ctx); err != nil {
		return fmt.Errorf("migrate session turn_id columns: %w", err)
	}
	if err := d.migrateAgentGoalsAddRouting(ctx); err != nil {
		return fmt.Errorf("migrate agent_goals routing: %w", err)
	}
	if err := d.migrateTokenUsageAddProvider(ctx); err != nil {
		return fmt.Errorf("migrate token_usage_daily.provider: %w", err)
	}
	if err := d.migrateSessionsAddChatterUserID(ctx); err != nil {
		return fmt.Errorf("migrate sessions chatter_user_id: %w", err)
	}
	if err := d.migrateSessionArchiveIdentity(ctx); err != nil {
		return fmt.Errorf("migrate session_archive identity: %w", err)
	}
	if err := d.migrateWorkspaceFSQuotaHardLimit(ctx); err != nil {
		return fmt.Errorf("migrate workspace_fs_quota_user hard limit: %w", err)
	}
	if err := d.migrateSkillPacksToRelationTable(ctx); err != nil {
		return fmt.Errorf("migrate skill packs → agent_skill_packs: %w", err)
	}
	return nil
}

func (d *DBStore) migrateWorkspaceFSQuotaHardLimit(ctx context.Context) error {
	exists, err := d.tableExists(ctx, "workspace_fs_quota_user")
	if err != nil || !exists {
		return err
	}
	columns := []struct {
		name string
		def  string
	}{
		{"hard_limit_bytes", "BIGINT NOT NULL DEFAULT 0"},
		{"enforcement_mode", "TEXT NOT NULL DEFAULT 'off'"},
		{"has_override", "BOOLEAN NOT NULL DEFAULT FALSE"},
		{"state", "TEXT NOT NULL DEFAULT 'ok'"},
		{"last_evaluated_bytes", "BIGINT NOT NULL DEFAULT 0"},
		{"last_evaluated_at", "TIMESTAMP"},
		{"blocked_at", "TIMESTAMP"},
		{"blocked_reason", "TEXT NOT NULL DEFAULT ''"},
	}
	for _, col := range columns {
		has, err := d.tableHasColumn(ctx, "workspace_fs_quota_user", col.name)
		if err != nil {
			return err
		}
		if has {
			continue
		}
		if _, err := d.db.ExecContext(ctx,
			fmt.Sprintf(`ALTER TABLE workspace_fs_quota_user ADD COLUMN %s %s`, col.name, col.def)); err != nil {
			return fmt.Errorf("add %s: %w", col.name, err)
		}
	}
	return nil
}

func (d *DBStore) migrateSessionArchiveIdentity(ctx context.Context) error {
	exists, err := d.tableExists(ctx, "session_archive")
	if err != nil || !exists {
		return err
	}
	if d.dialect == "postgres" {
		var constraint string
		err := d.db.QueryRowContext(ctx, `
			SELECT tc.constraint_name
			FROM information_schema.table_constraints tc
			JOIN information_schema.key_column_usage kcu
			  ON tc.constraint_name = kcu.constraint_name AND tc.table_name = kcu.table_name
			WHERE tc.table_name = 'session_archive'
			  AND tc.constraint_type = 'PRIMARY KEY'
			GROUP BY tc.constraint_name
			HAVING COUNT(*) = 1 AND MAX(kcu.column_name) = 'session_id'
			LIMIT 1`).Scan(&constraint)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		for _, stmt := range []string{
			fmt.Sprintf(`ALTER TABLE session_archive DROP CONSTRAINT %s`, quoteSQLIdent(constraint)),
			`ALTER TABLE session_archive ADD PRIMARY KEY (user_id, agent_id, session_id)`,
		} {
			if _, err := d.db.ExecContext(ctx, stmt); err != nil {
				return err
			}
		}
		return nil
	}

	singleSessionPK, err := d.sqliteSingleColumnPrimaryKey(ctx, "session_archive", "session_id")
	if err != nil || !singleSessionPK {
		return err
	}
	stmts := []string{
		`DROP INDEX IF EXISTS idx_session_archive_status`,
		`DROP INDEX IF EXISTS idx_session_archive_agent`,
		`CREATE TABLE session_archive_new (
			session_id TEXT NOT NULL,
			agent_id TEXT NOT NULL,
			user_id TEXT NOT NULL,
			archive_status TEXT NOT NULL DEFAULT 'pending',
			archive_key TEXT NOT NULL DEFAULT '',
			archive_bucket TEXT NOT NULL DEFAULT '',
			archive_size_bytes INTEGER NOT NULL DEFAULT 0,
			archive_sha256 TEXT NOT NULL DEFAULT '',
			last_active_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
			archived_at TIMESTAMP,
			restored_at TIMESTAMP,
			error_message TEXT NOT NULL DEFAULT '',
			updated_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
			PRIMARY KEY (user_id, agent_id, session_id)
		)`,
		`INSERT OR REPLACE INTO session_archive_new
			(session_id, agent_id, user_id, archive_status, archive_key, archive_bucket,
			 archive_size_bytes, archive_sha256, last_active_at, archived_at, restored_at, error_message, updated_at)
		 SELECT session_id, agent_id, user_id, archive_status, archive_key, archive_bucket,
			archive_size_bytes, archive_sha256, last_active_at, archived_at, restored_at, error_message, updated_at
		 FROM session_archive`,
		`DROP TABLE session_archive`,
		`ALTER TABLE session_archive_new RENAME TO session_archive`,
		`CREATE INDEX IF NOT EXISTS idx_session_archive_status ON session_archive (archive_status, last_active_at)`,
		`CREATE INDEX IF NOT EXISTS idx_session_archive_agent ON session_archive (agent_id, user_id)`,
	}
	for _, stmt := range stmts {
		if _, err := d.db.ExecContext(ctx, stmt); err != nil {
			return fmt.Errorf("sqlite rebuild session_archive: %w\nSQL: %s", err, stmt)
		}
	}
	return nil
}

// migrateSessionsAddChatterUserID retrofits a chatter_user_id column
// onto sessions / session_messages / session_events. user_id continues
// to mean "UserSpace owner" (channel owner) so admin views that list
// "all sessions on my bots" keep working unchanged; chatter_user_id
// holds the actual conversation participant, which differs from
// user_id whenever an IM channel routes per-sender app_users into a
// single channel-owner UserSpace.
//
// Empty default + partial indexes preserve existing query plans for
// rows written before this column existed. Readers that want the
// chatter should COALESCE(NULLIF(chatter_user_id,”), user_id) — the
// fallback is exactly right for the web channel (user_id was already
// the chatter there) and matches the pre-fix behavior on IM (where
// every chatter was mis-attributed to the channel owner anyway).
func (d *DBStore) migrateSessionsAddChatterUserID(ctx context.Context) error {
	for _, t := range []string{"sessions", "session_messages", "session_events"} {
		exists, err := d.tableExists(ctx, t)
		if err != nil {
			return err
		}
		if !exists {
			continue
		}
		has, err := d.tableHasColumn(ctx, t, "chatter_user_id")
		if err != nil {
			return err
		}
		if !has {
			if _, err := d.db.ExecContext(ctx,
				fmt.Sprintf(`ALTER TABLE %s ADD COLUMN chatter_user_id TEXT NOT NULL DEFAULT ''`, t)); err != nil {
				return fmt.Errorf("add column on %s: %w", t, err)
			}
		}
	}
	// Partial indexes — only rows with a non-empty chatter populate the
	// index, so legacy rows don't bloat it.
	indexSQL := []string{
		`CREATE INDEX IF NOT EXISTS idx_sessions_by_chatter ON sessions (chatter_user_id, agent_id, updated_at DESC) WHERE chatter_user_id <> ''`,
		`CREATE INDEX IF NOT EXISTS idx_session_messages_by_chatter ON session_messages (chatter_user_id, agent_id, session_key, seq) WHERE chatter_user_id <> ''`,
		`CREATE INDEX IF NOT EXISTS idx_session_events_by_chatter ON session_events (chatter_user_id, agent_id, session_key, seq) WHERE chatter_user_id <> ''`,
	}
	for _, stmt := range indexSQL {
		if _, err := d.db.ExecContext(ctx, stmt); err != nil {
			return fmt.Errorf("create chatter index: %w (sql: %s)", err, stmt)
		}
	}
	return nil
}

// migrateAgentGoalsAddRouting retrofits channel/account_id/chat_id/
// project_id onto legacy agent_goals tables. All four default to ”
// — pre-existing rows had no continuation infrastructure attached
// anyway, so the empty value just means "no routing recorded; can't
// auto-continue this goal" and TryFireContinuation bails safely.
// Idempotent.
func (d *DBStore) migrateAgentGoalsAddRouting(ctx context.Context) error {
	for _, col := range []string{"channel", "account_id", "chat_id", "project_id"} {
		has, err := d.tableHasColumn(ctx, "agent_goals", col)
		if err != nil {
			return err
		}
		if has {
			continue
		}
		if _, err := d.db.ExecContext(ctx,
			fmt.Sprintf(`ALTER TABLE agent_goals ADD COLUMN %s TEXT NOT NULL DEFAULT ''`, col)); err != nil {
			return fmt.Errorf("add column %s: %w", col, err)
		}
	}
	return nil
}

// migrateSessionMessagesAddOrigin retrofits the origin column onto
// legacy session_messages tables. Empty default = pre-existing user /
// assistant messages keep working unchanged. Non-empty marks runtime-
// injected rows (currently only "goal_context") so the WebChatHistory
// reader can skip them. Idempotent.
func (d *DBStore) migrateSessionMessagesAddOrigin(ctx context.Context) error {
	has, err := d.tableHasColumn(ctx, "session_messages", "origin")
	if err != nil {
		return err
	}
	if has {
		return nil
	}
	if _, err := d.db.ExecContext(ctx,
		`ALTER TABLE session_messages ADD COLUMN origin TEXT NOT NULL DEFAULT ''`); err != nil {
		return fmt.Errorf("add column: %w", err)
	}
	return nil
}

func (d *DBStore) migrateSessionTurnsAddTurnID(ctx context.Context) error {
	for _, t := range []string{"session_messages", "session_events"} {
		exists, err := d.tableExists(ctx, t)
		if err != nil {
			return err
		}
		if !exists {
			continue
		}
		has, err := d.tableHasColumn(ctx, t, "turn_id")
		if err != nil {
			return err
		}
		if !has {
			if _, err := d.db.ExecContext(ctx,
				fmt.Sprintf(`ALTER TABLE %s ADD COLUMN turn_id TEXT NOT NULL DEFAULT ''`, t)); err != nil {
				return fmt.Errorf("add turn_id on %s: %w", t, err)
			}
		}
	}
	indexSQL := []string{
		`CREATE INDEX IF NOT EXISTS idx_session_messages_turn ON session_messages (user_id, agent_id, session_key, turn_id, seq)`,
		`CREATE INDEX IF NOT EXISTS idx_session_events_turn ON session_events (user_id, agent_id, session_key, turn_id, seq)`,
	}
	for _, stmt := range indexSQL {
		if _, err := d.db.ExecContext(ctx, stmt); err != nil {
			return fmt.Errorf("create turn_id index: %w (sql: %s)", err, stmt)
		}
	}
	return nil
}

// migrateTokenUsageAddProvider retrofits a `provider` column onto an
// older token_usage_daily that was created before per-provider
// breakdown shipped. Pre-release schemas only had (day, user, agent,
// session, model) in the PK, which made GROUP BY provider impossible
// (and let same-name models from different providers collide). Since
// the table only holds accrued counters that the dashboard re-reads
// every refresh, dropping it on the rare upgrade path is cheaper than
// rebuilding the PK with a SQLite "create new + copy + swap" dance.
// Idempotent: returns early if the column already exists, no-op if
// the table itself doesn't exist yet (fresh installs run the new
// CREATE TABLE in migrationSQL).
func (d *DBStore) migrateTokenUsageAddProvider(ctx context.Context) error {
	exists, err := d.tableExists(ctx, "token_usage_daily")
	if err != nil {
		return err
	}
	if !exists {
		return nil
	}
	has, err := d.tableHasColumn(ctx, "token_usage_daily", "provider")
	if err != nil {
		return err
	}
	if has {
		return nil
	}
	if _, err := d.db.ExecContext(ctx, `DROP TABLE token_usage_daily`); err != nil {
		return fmt.Errorf("drop old token_usage_daily: %w", err)
	}
	// migrationSQL's CREATE TABLE IF NOT EXISTS will recreate it with
	// the new schema on the next pass. We rely on the fact that this
	// migration step runs AFTER migrationSQL in the same Migrate()
	// call ordering — so the table comes back with the right shape
	// before any agent traffic hits it.
	if _, err := d.db.ExecContext(ctx, `CREATE TABLE token_usage_daily (
		day DATE NOT NULL,
		user_id TEXT NOT NULL DEFAULT '',
		agent_id TEXT NOT NULL DEFAULT '',
		session_key TEXT NOT NULL DEFAULT '',
		provider TEXT NOT NULL DEFAULT '',
		model TEXT NOT NULL DEFAULT '',
		input_tokens BIGINT NOT NULL DEFAULT 0,
		output_tokens BIGINT NOT NULL DEFAULT 0,
		cache_read_tokens BIGINT NOT NULL DEFAULT 0,
		cache_create_tokens BIGINT NOT NULL DEFAULT 0,
		request_count BIGINT NOT NULL DEFAULT 0,
		PRIMARY KEY (day, user_id, agent_id, session_key, provider, model)
	)`); err != nil {
		return fmt.Errorf("recreate token_usage_daily: %w", err)
	}
	if _, err := d.db.ExecContext(ctx,
		`CREATE INDEX IF NOT EXISTS idx_token_usage_agent ON token_usage_daily (agent_id, day)`); err != nil {
		return err
	}
	if _, err := d.db.ExecContext(ctx,
		`CREATE INDEX IF NOT EXISTS idx_token_usage_user ON token_usage_daily (user_id, day)`); err != nil {
		return err
	}
	return nil
}

// migrateSessionsAddProjectID adds the project_id column to legacy
// sessions tables. Empty default = "loose chat" (the existing behavior),
// non-empty = belongs to that project. Idempotent: returns early if
// the column already exists.
func (d *DBStore) migrateSessionsAddProjectID(ctx context.Context) error {
	has, err := d.tableHasColumn(ctx, "sessions", "project_id")
	if err != nil {
		return err
	}
	if has {
		return nil
	}
	if _, err := d.db.ExecContext(ctx,
		`ALTER TABLE sessions ADD COLUMN project_id TEXT NOT NULL DEFAULT ''`); err != nil {
		return fmt.Errorf("add column: %w", err)
	}
	return nil
}

// migrateProjectsAddWorkspaceMode adds the workspace_mode column to
// legacy projects tables. Existing rows default to "isolated_sessions",
// which matches pre-feature behavior (shared root + per-session
// subspace), so old projects keep their layout untouched.
//
// Idempotent: returns early if the column already exists.
func (d *DBStore) migrateProjectsAddWorkspaceMode(ctx context.Context) error {
	has, err := d.tableHasColumn(ctx, "projects", "workspace_mode")
	if err != nil {
		return err
	}
	if has {
		return nil
	}
	if _, err := d.db.ExecContext(ctx,
		`ALTER TABLE projects ADD COLUMN workspace_mode TEXT NOT NULL DEFAULT 'isolated_sessions'`); err != nil {
		return fmt.Errorf("add column: %w", err)
	}
	return nil
}

// migrateConfigsAddScopeColumn retrofits the denormalized scope label
// column. Pre-feature configs rows have the (user_id, agent_id) pair
// but no scope hint — this adds the column and backfills it once. New
// rows are written by SaveConfig, which is the only place that can
// emit a scope value.
//
// Idempotent: returns early if the column already exists.
func (d *DBStore) migrateConfigsAddScopeColumn(ctx context.Context) error {
	has, err := d.tableHasColumn(ctx, "configs", "scope")
	if err != nil {
		return err
	}
	if has {
		return nil
	}
	if _, err := d.db.ExecContext(ctx,
		`ALTER TABLE configs ADD COLUMN scope TEXT NOT NULL DEFAULT ''`); err != nil {
		return fmt.Errorf("add column: %w", err)
	}
	// Backfill in one UPDATE — same CASE expression that
	// computeConfigScope encodes in Go. Both dialects support the
	// CASE WHEN form unchanged.
	if _, err := d.db.ExecContext(ctx, `UPDATE configs SET scope = CASE
		WHEN user_id != '' AND agent_id != '' THEN 'user-agent'
		WHEN user_id != ''                     THEN 'user'
		WHEN agent_id != ''                    THEN 'agent'
		ELSE 'system'
	END WHERE scope = ''`); err != nil {
		return fmt.Errorf("backfill scope: %w", err)
	}
	return nil
}

// migrateRenameChatEventsToSessionEvents renames the streaming-event
// deltas table from `chat_events` to `session_events` so it shares the
// session_* prefix with `sessions` / `session_messages`. The "chat"
// label was misleading — the table also stores events for wechat /
// telegram / line / web sessions, not just web "chats".
//
// Idempotent: if the new name already exists OR the old name doesn't,
// the function is a no-op. On rename, the lookup index moves too.
func (d *DBStore) migrateRenameChatEventsToSessionEvents(ctx context.Context) error {
	hasNew, err := d.tableExists(ctx, "session_events")
	if err != nil {
		return err
	}
	if hasNew {
		return nil
	}
	hasOld, err := d.tableExists(ctx, "chat_events")
	if err != nil {
		return err
	}
	if !hasOld {
		// Defensive — fresh installs never have chat_events because
		// migrationSQL writes session_events directly. Older installs
		// that already ran this migration land on hasNew=true above.
		return nil
	}
	if _, err := d.db.ExecContext(ctx, `ALTER TABLE chat_events RENAME TO session_events`); err != nil {
		return fmt.Errorf("rename table: %w", err)
	}
	if d.dialect == "postgres" {
		_, _ = d.db.ExecContext(ctx,
			`ALTER INDEX IF EXISTS idx_chat_events_lookup RENAME TO idx_session_events_lookup`)
	} else {
		// SQLite has no ALTER INDEX RENAME on older versions; drop
		// and recreate with the new name. The DROP is best-effort —
		// it may already have been gone.
		_, _ = d.db.ExecContext(ctx, `DROP INDEX IF EXISTS idx_chat_events_lookup`)
	}
	if _, err := d.db.ExecContext(ctx,
		`CREATE INDEX IF NOT EXISTS idx_session_events_lookup ON session_events (user_id, agent_id, session_key, seq)`); err != nil {
		return fmt.Errorf("recreate index: %w", err)
	}
	return nil
}

// tableExists is a small helper used by table-rename migrations.
// SQLite reads sqlite_master; Postgres uses to_regclass.
func (d *DBStore) tableExists(ctx context.Context, table string) (bool, error) {
	if d.dialect == "postgres" {
		var name *string
		err := d.db.QueryRowContext(ctx, `SELECT to_regclass($1)::text`, table).Scan(&name)
		if err != nil {
			return false, err
		}
		return name != nil, nil
	}
	var name string
	err := d.db.QueryRowContext(ctx,
		`SELECT name FROM sqlite_master WHERE type='table' AND name = ?`, table).Scan(&name)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return name != "", nil
}

// migrateConfigsScopeToUserAgent rewrites the configs table from the
// historical (scope, scope_id) polymorphic pair into explicit
// (user_id, agent_id) columns.
//
// Backfill rules:
//
//	scope='system'           → user_id='',           agent_id=''
//	scope='user',  scope_id=X→ user_id=X,            agent_id=''
//	scope='agent', scope_id=Y→
//	  - kind='channel' or 'setting'/name='bindings':
//	      user_id = agents.user_id (the owner; channel routes to them
//	                anyway), agent_id = Y. This finally records WHO
//	                bound the channel inside the row itself.
//	  - other kinds (provider / setting):
//	      user_id = '',          agent_id = Y
//
// The kind='setting'/name='bindings' rows are migration-deleted at the
// end — channel rows now carry their agent_id directly, so the
// indirection layer is gone.
func (d *DBStore) migrateConfigsScopeToUserAgent(ctx context.Context) error {
	hasUserID, err := d.tableHasColumn(ctx, "configs", "user_id")
	if err != nil {
		return err
	}
	if !hasUserID {
		// Probe `scope_id` rather than `scope`: the post-refactor
		// schema reintroduces `scope` as a denormalized label, so its
		// presence no longer means "this is the legacy shape".
		hasScopeID, err := d.tableHasColumn(ctx, "configs", "scope_id")
		if err != nil {
			return err
		}
		if hasScopeID {
			if d.dialect == "postgres" {
				if err := d.migrateConfigsScopeToUserAgentPostgres(ctx); err != nil {
					return err
				}
			} else {
				if err := d.migrateConfigsScopeToUserAgentSQLite(ctx); err != nil {
					return err
				}
			}
		}
	}
	// Always assert the lookup index — both upgrade and fresh-install
	// paths flow through here. CREATE INDEX IF NOT EXISTS is idempotent.
	if _, err := d.db.ExecContext(ctx,
		`CREATE INDEX IF NOT EXISTS idx_configs_lookup ON configs (kind, user_id, agent_id)`); err != nil {
		return fmt.Errorf("create configs index: %w", err)
	}
	return nil
}

func (d *DBStore) migrateConfigsScopeToUserAgentPostgres(ctx context.Context) error {
	// Postgres can ALTER directly: add columns, backfill, drop index +
	// unique, drop scope columns, recreate index + unique.
	stmts := []string{
		`ALTER TABLE configs ADD COLUMN IF NOT EXISTS user_id TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE configs ADD COLUMN IF NOT EXISTS agent_id TEXT NOT NULL DEFAULT ''`,
		// scope=user: user_id = scope_id
		`UPDATE configs SET user_id = scope_id WHERE scope = 'user' AND user_id = ''`,
		// scope=agent + (channel or bindings): user_id = agents.user_id, agent_id = scope_id
		`UPDATE configs c SET user_id = a.user_id, agent_id = c.scope_id
		   FROM agents a
		   WHERE c.scope = 'agent' AND c.user_id = '' AND c.agent_id = ''
		     AND a.id = c.scope_id
		     AND (c.kind = 'channel' OR (c.kind = 'setting' AND c.name = 'bindings'))`,
		// scope=agent + other kinds: only set agent_id
		`UPDATE configs SET agent_id = scope_id
		   WHERE scope = 'agent' AND agent_id = ''`,
		// Drop kind=setting/name=bindings rows — bindings are now
		// implicit in channel rows' agent_id.
		`DELETE FROM configs WHERE kind = 'setting' AND name = 'bindings'`,
		`DROP INDEX IF EXISTS idx_configs_lookup`,
		`ALTER TABLE configs DROP CONSTRAINT IF EXISTS configs_kind_scope_scope_id_name_key`,
		`ALTER TABLE configs DROP COLUMN IF EXISTS scope`,
		`ALTER TABLE configs DROP COLUMN IF EXISTS scope_id`,
		`ALTER TABLE configs ADD CONSTRAINT configs_kind_user_agent_name_key UNIQUE (kind, user_id, agent_id, name)`,
		`CREATE INDEX IF NOT EXISTS idx_configs_lookup ON configs (kind, user_id, agent_id)`,
	}
	for _, s := range stmts {
		if _, err := d.db.ExecContext(ctx, s); err != nil {
			return fmt.Errorf("postgres migrate configs: %w\nSQL: %s", err, s)
		}
	}
	return nil
}

func (d *DBStore) migrateConfigsScopeToUserAgentSQLite(ctx context.Context) error {
	// SQLite can't drop / change columns in place reliably across all
	// versions in our supported range, so we copy-rename the table.
	stmts := []string{
		`CREATE TABLE configs_new (
			id TEXT PRIMARY KEY,
			kind TEXT NOT NULL,
			user_id TEXT NOT NULL DEFAULT '',
			agent_id TEXT NOT NULL DEFAULT '',
			name TEXT NOT NULL,
			enabled BOOLEAN NOT NULL DEFAULT TRUE,
			credential_key TEXT NOT NULL DEFAULT '',
			data TEXT NOT NULL DEFAULT '{}',
			created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
			updated_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
			UNIQUE (kind, user_id, agent_id, name)
		)`,
		// scope=system: both ids empty
		// scope=user:   user_id = scope_id, agent_id = ''
		// scope=agent + (channel | setting/name=bindings):
		//               user_id = agents.user_id, agent_id = scope_id
		// scope=agent + other:
		//               user_id = '', agent_id = scope_id
		// Skip kind='setting' AND name='bindings' rows — channel rows
		// now carry agent_id directly so this indirection table is
		// redundant.
		`INSERT INTO configs_new (id, kind, user_id, agent_id, name, enabled, credential_key, data, created_at, updated_at)
		   SELECT
		     c.id,
		     c.kind,
		     CASE
		       WHEN c.scope = 'user' THEN c.scope_id
		       WHEN c.scope = 'agent' AND (c.kind = 'channel' OR (c.kind = 'setting' AND c.name = 'bindings'))
		         THEN COALESCE((SELECT a.user_id FROM agents a WHERE a.id = c.scope_id), '')
		       ELSE ''
		     END AS user_id,
		     CASE
		       WHEN c.scope = 'agent' THEN c.scope_id
		       ELSE ''
		     END AS agent_id,
		     c.name, c.enabled, c.credential_key, c.data, c.created_at, c.updated_at
		   FROM configs c
		   WHERE NOT (c.kind = 'setting' AND c.name = 'bindings')`,
		`DROP TABLE configs`,
		`ALTER TABLE configs_new RENAME TO configs`,
		`DROP INDEX IF EXISTS idx_configs_lookup`,
		`CREATE INDEX IF NOT EXISTS idx_configs_lookup ON configs (kind, user_id, agent_id)`,
		`CREATE INDEX IF NOT EXISTS idx_configs_credential ON configs (kind, credential_key)`,
	}
	for _, s := range stmts {
		if _, err := d.db.ExecContext(ctx, s); err != nil {
			return fmt.Errorf("sqlite migrate configs: %w\nSQL: %s", err, s)
		}
	}
	return nil
}

// migrateCronJobsAddUserID retrofits user_id onto cron_jobs so each scheduled
// task has an explicit creator/owner. Historical rows are backfilled to the
// agent owner because they predate per-chatter ownership. New runtime rows
// should populate user_id with the current chatter.
func (d *DBStore) migrateCronJobsAddUserID(ctx context.Context) error {
	has, err := d.tableHasColumn(ctx, "cron_jobs", "user_id")
	if err != nil {
		return err
	}
	if !has {
		if _, err := d.db.ExecContext(ctx,
			`ALTER TABLE cron_jobs ADD COLUMN user_id TEXT NOT NULL DEFAULT ''`); err != nil {
			return fmt.Errorf("add cron_jobs.user_id: %w", err)
		}
		if _, err := d.db.ExecContext(ctx,
			`UPDATE cron_jobs SET user_id = COALESCE((SELECT a.user_id FROM agents a WHERE a.id = cron_jobs.agent_id), '')
			 WHERE user_id = ''`); err != nil {
			return fmt.Errorf("backfill cron_jobs.user_id: %w", err)
		}
	}
	// Always assert the lookup index — fresh installs flow through here too.
	if _, err := d.db.ExecContext(ctx,
		`CREATE INDEX IF NOT EXISTS idx_cron_jobs_user ON cron_jobs (user_id, agent_id)`); err != nil {
		return fmt.Errorf("index cron_jobs.user_id: %w", err)
	}
	return nil
}

// migrateSessionsAddChannelTriple retrofits channel / account_id / chat_id
// onto pre-feature sessions rows. Existing session_keys followed the
// `<channel>_<chatID>` convention (web_<sid>, wechat_<openid>, …), so the
// backfill splits on the first underscore. account_id has no historical
// source — pre-feature installs only ran one bot per channel anyway, so
// leaving it ” is correct for those rows. New sessions written after
// this migration always populate the full triple explicitly.
func (d *DBStore) migrateSessionsAddChannelTriple(ctx context.Context) error {
	has, err := d.tableHasColumn(ctx, "sessions", "channel")
	if err != nil {
		return err
	}
	if !has {
		for _, stmt := range []string{
			`ALTER TABLE sessions ADD COLUMN channel TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE sessions ADD COLUMN account_id TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE sessions ADD COLUMN chat_id TEXT NOT NULL DEFAULT ''`,
		} {
			if _, err := d.db.ExecContext(ctx, stmt); err != nil {
				return fmt.Errorf("add column: %w (sql: %s)", err, stmt)
			}
		}
		// Backfill from the legacy `<channel>_<chatID>` session_key shape.
		// SQLite and Postgres both expose substr / instr-style functions;
		// we pick the dialect-appropriate one. Rows with no underscore
		// (shouldn't happen in practice but defensive) get channel='' and
		// chat_id=key.
		var backfill string
		if d.dialect == "postgres" {
			backfill = `UPDATE sessions
				SET channel = COALESCE(NULLIF(SPLIT_PART(session_key, '_', 1), ''), ''),
				    chat_id = CASE
				        WHEN POSITION('_' IN session_key) > 0
				        THEN SUBSTRING(session_key FROM POSITION('_' IN session_key) + 1)
				        ELSE session_key
				    END
				WHERE channel = '' AND chat_id = ''`
		} else {
			backfill = `UPDATE sessions
				SET channel = CASE WHEN INSTR(session_key, '_') > 0 THEN SUBSTR(session_key, 1, INSTR(session_key, '_') - 1) ELSE '' END,
				    chat_id = CASE WHEN INSTR(session_key, '_') > 0 THEN SUBSTR(session_key, INSTR(session_key, '_') + 1) ELSE session_key END
				WHERE channel = '' AND chat_id = ''`
		}
		if _, err := d.db.ExecContext(ctx, backfill); err != nil {
			return fmt.Errorf("backfill: %w", err)
		}
	}
	// Always (re)assert the index — the CREATE INDEX in migrationSQL was
	// removed because it would fire before the columns existed on legacy
	// databases. IF NOT EXISTS makes it idempotent for fresh installs.
	if _, err := d.db.ExecContext(ctx,
		`CREATE INDEX IF NOT EXISTS idx_sessions_chat_active ON sessions (user_id, agent_id, channel, account_id, chat_id, updated_at DESC)`); err != nil {
		return fmt.Errorf("create index: %w", err)
	}
	return nil
}

// migrateUsersAddAgentQuota retrofits the agent_quota column onto
// pre-feature installs. Default -1 = unlimited, which preserves the
// existing "anyone can create as many agents as they want" behavior
// for users that existed before the quota was introduced.
func (d *DBStore) migrateUsersAddAgentQuota(ctx context.Context) error {
	has, err := d.tableHasColumn(ctx, "users", "agent_quota")
	if err != nil {
		return err
	}
	if has {
		return nil
	}
	if _, err := d.db.ExecContext(ctx,
		`ALTER TABLE users ADD COLUMN agent_quota INTEGER NOT NULL DEFAULT -1`); err != nil {
		return fmt.Errorf("add agent_quota: %w", err)
	}
	return nil
}

func (d *DBStore) migrateGroupsAddScope(ctx context.Context) error {
	exists, err := d.tableExists(ctx, "groups")
	if err != nil {
		return err
	}
	if !exists {
		return nil
	}
	has, err := d.tableHasColumn(ctx, "groups", "scope")
	if err != nil {
		return err
	}
	if !has {
		if _, err := d.db.ExecContext(ctx, `ALTER TABLE groups ADD COLUMN scope TEXT NOT NULL DEFAULT 'user'`); err != nil {
			return fmt.Errorf("add scope: %w", err)
		}
	}
	for _, stmt := range []string{
		`CREATE INDEX IF NOT EXISTS idx_groups_scope_user ON groups (scope, user_id, created_at)`,
		`CREATE INDEX IF NOT EXISTS idx_groups_scope_name ON groups (scope, name)`,
	} {
		if _, err := d.db.ExecContext(ctx, stmt); err != nil {
			return fmt.Errorf("create group scope index: %w", err)
		}
	}
	return nil
}

// migrateAgentsAddIsPublic retrofits the is_public column onto
// pre-feature installs. Default FALSE keeps every existing agent
// owner-only after the upgrade — opt-in via the Edit dialog.
func (d *DBStore) migrateAgentsAddIsPublic(ctx context.Context) error {
	has, err := d.tableHasColumn(ctx, "agents", "is_public")
	if err != nil {
		return err
	}
	if has {
		return nil
	}
	if _, err := d.db.ExecContext(ctx,
		`ALTER TABLE agents ADD COLUMN is_public BOOLEAN NOT NULL DEFAULT FALSE`); err != nil {
		return fmt.Errorf("add is_public: %w", err)
	}
	return nil
}

// migrateAgentsAddVisibility retrofits the visibility column onto
// installs that only had is_public. Existing public rows map to
// "public"; everything else stays "private".
func (d *DBStore) migrateAgentsAddVisibility(ctx context.Context) error {
	has, err := d.tableHasColumn(ctx, "agents", "visibility")
	if err != nil {
		return err
	}
	if !has {
		if _, err := d.db.ExecContext(ctx,
			`ALTER TABLE agents ADD COLUMN visibility TEXT NOT NULL DEFAULT 'private'`); err != nil {
			return fmt.Errorf("add visibility: %w", err)
		}
		if _, err := d.db.ExecContext(ctx,
			`UPDATE agents SET visibility = CASE WHEN is_public THEN 'public' ELSE 'private' END`); err != nil {
			return fmt.Errorf("backfill visibility: %w", err)
		}
	}
	_, err = d.db.ExecContext(ctx, `CREATE INDEX IF NOT EXISTS idx_agents_visibility_updated ON agents (visibility, updated_at, id)`)
	return err
}

func (d *DBStore) migrateAgentsAddSource(ctx context.Context) error {
	exists, err := d.tableExists(ctx, "agents")
	if err != nil || !exists {
		return err
	}
	for _, col := range []string{"source_type", "source_id"} {
		has, err := d.tableHasColumn(ctx, "agents", col)
		if err != nil {
			return err
		}
		if has {
			continue
		}
		if _, err := d.db.ExecContext(ctx,
			fmt.Sprintf(`ALTER TABLE agents ADD COLUMN %s TEXT NOT NULL DEFAULT ''`, col)); err != nil {
			return fmt.Errorf("add %s: %w", col, err)
		}
	}
	_, err = d.db.ExecContext(ctx, `CREATE INDEX IF NOT EXISTS idx_agents_source ON agents (source_type, source_id)`)
	return err
}

// migrateDropAgentGrants removes the legacy per-user share table.
// Sharing now lives on agents.is_public; existing per-user grants are
// not migrated forward (the prior model wasn't shipped to general
// users). DROP TABLE IF EXISTS is idempotent and a no-op on fresh
// installs that never created the table.
func (d *DBStore) migrateDropAgentGrants(ctx context.Context) error {
	if _, err := d.db.ExecContext(ctx, `DROP TABLE IF EXISTS agent_grants`); err != nil {
		return fmt.Errorf("drop agent_grants: %w", err)
	}
	return nil
}

// migrateCronJobsFailureCount retrofits the failure_count column onto
// pre-feature installs. Default 0 backfills existing rows as "healthy"
// so the auto-delete threshold doesn't fire on first tick after the
// upgrade.
func (d *DBStore) migrateCronJobsFailureCount(ctx context.Context) error {
	has, err := d.tableHasColumn(ctx, "cron_jobs", "failure_count")
	if err != nil {
		return err
	}
	if has {
		return nil
	}
	if _, err := d.db.ExecContext(ctx,
		`ALTER TABLE cron_jobs ADD COLUMN failure_count INTEGER NOT NULL DEFAULT 0`); err != nil {
		return fmt.Errorf("add failure_count: %w", err)
	}
	return nil
}

// migrateUsersAvatarURL retrofits the avatar_url column onto pre-feature
// installs. Stored as a data: URL so the file lives inline with the row
// — no separate blob store path or cleanup. Empty string means "no
// avatar"; the UI falls back to initials.
func (d *DBStore) migrateUsersAvatarURL(ctx context.Context) error {
	has, err := d.tableHasColumn(ctx, "users", "avatar_url")
	if err != nil {
		return err
	}
	if has {
		return nil
	}
	if _, err := d.db.ExecContext(ctx,
		`ALTER TABLE users ADD COLUMN avatar_url TEXT NOT NULL DEFAULT ''`); err != nil {
		return fmt.Errorf("add avatar_url: %w", err)
	}
	return nil
}

// migrateAPIKeysAddType retrofits the `type` column onto apikeys for
// pre-tier installs. Every legacy row was an explicit-agent-list key, so
// backfilling DEFAULT 'agent' preserves behavior — admin/user tiers can
// only be created from this point forward.
func (d *DBStore) migrateAPIKeysAddType(ctx context.Context) error {
	has, err := d.tableHasColumn(ctx, "apikeys", "type")
	if err != nil {
		return err
	}
	if has {
		return nil
	}
	if _, err := d.db.ExecContext(ctx,
		`ALTER TABLE apikeys ADD COLUMN type TEXT NOT NULL DEFAULT 'agent'`); err != nil {
		return fmt.Errorf("add type: %w", err)
	}
	return nil
}

// migrateUsersAppUserCols retrofits the apikey_id + external_id columns
// onto the users table for existing installs, and creates the partial
// unique index used for idempotent provisioning. CREATE TABLE only fires
// on a fresh DB; older databases reach this with the legacy 7-column
// users table and exit it with the new 9-column shape. Idempotent: each
// step probes for existing state before mutating.
func (d *DBStore) migrateUsersAppUserCols(ctx context.Context) error {
	hasAPIKey, err := d.tableHasColumn(ctx, "users", "apikey_id")
	if err != nil {
		return err
	}
	if !hasAPIKey {
		if _, err := d.db.ExecContext(ctx,
			`ALTER TABLE users ADD COLUMN apikey_id TEXT NOT NULL DEFAULT ''`); err != nil {
			return fmt.Errorf("add apikey_id: %w", err)
		}
	}
	hasExt, err := d.tableHasColumn(ctx, "users", "external_id")
	if err != nil {
		return err
	}
	if !hasExt {
		if _, err := d.db.ExecContext(ctx,
			`ALTER TABLE users ADD COLUMN external_id TEXT NOT NULL DEFAULT ''`); err != nil {
			return fmt.Errorf("add external_id: %w", err)
		}
	}
	// CREATE UNIQUE INDEX IF NOT EXISTS is supported by both backends.
	if _, err := d.db.ExecContext(ctx,
		`CREATE UNIQUE INDEX IF NOT EXISTS idx_users_apikey_external
			ON users (apikey_id, external_id)
			WHERE apikey_id <> '' AND external_id <> ''`); err != nil {
		return fmt.Errorf("create idx_users_apikey_external: %w", err)
	}

	// One-time, collision-safe re-key: app_users minted under the OLD scheme
	// stored the api_key id as their mint scope, which orphans the end-user
	// when the calling app rotates/replaces that key. Re-key them onto the
	// api_key's OWNER account so identity survives key rotation. Only rows
	// whose apikey_id still resolves to a real api_key are remapped; rows that
	// would collide with an already-owner-keyed sibling (same owner +
	// external_id) are skipped. Idempotent: once apikey_id holds a "u_…" owner
	// it no longer matches any apikeys.id ("k_…"), so reruns touch nothing.
	// Non-fatal: a rare unrecoverable collision (two legacy keys, same owner,
	// same external_id) is logged and left for manual reconciliation rather
	// than blocking startup.
	if _, err := d.db.ExecContext(ctx, `
		UPDATE users SET apikey_id = (SELECT a.user_id FROM apikeys a WHERE a.id = users.apikey_id)
		WHERE role = 'app_user'
		  AND apikey_id <> ''
		  AND apikey_id IN (SELECT id FROM apikeys)
		  AND NOT EXISTS (
		    SELECT 1 FROM users u2
		    WHERE u2.id <> users.id
		      AND u2.role = 'app_user'
		      AND u2.external_id = users.external_id
		      AND u2.apikey_id = (SELECT a.user_id FROM apikeys a WHERE a.id = users.apikey_id)
		  )`); err != nil {
		slog.Warn("migrate: backfill app_user owner scope failed (non-fatal)", "error", err)
	}
	return nil
}

func (d *DBStore) migrateUsersAddAuthSource(ctx context.Context) error {
	has, err := d.tableHasColumn(ctx, "users", "auth_source")
	if err != nil {
		return err
	}
	if has {
		return nil
	}
	if _, err := d.db.ExecContext(ctx,
		`ALTER TABLE users ADD COLUMN auth_source TEXT NOT NULL DEFAULT 'local'`); err != nil {
		return fmt.Errorf("add auth_source: %w", err)
	}
	return nil
}

// migrateAgentFilesDropTemplate clears the legacy user_id=” template
// rows from agent_files. Each row is reparented to the agent's owner
// when no per-user row already exists for that (agent_id, filename) —
// preserves existing content as the owner's personal copy. After this
// pass the table holds (agent_id, real_user_id, filename) tuples only;
// any "shared SOUL.md across all users" use case should live in a local
// FS file at <agent_home>/<name>, which the runtime falls back to.
// Idempotent: re-runs find no user_id=” rows and exit clean.
func (d *DBStore) migrateAgentFilesDropTemplate(ctx context.Context) error {
	rows, err := d.db.QueryContext(ctx,
		`SELECT agent_files.agent_id, agent_files.filename, agent_files.content, agents.user_id
			FROM agent_files
			LEFT JOIN agents ON agents.id = agent_files.agent_id
			WHERE agent_files.user_id = ''`)
	if err != nil {
		return fmt.Errorf("scan template rows: %w", err)
	}
	type tmpl struct {
		agentID, filename, content string
		ownerID                    sql.NullString
	}
	var pending []tmpl
	for rows.Next() {
		var t tmpl
		if err := rows.Scan(&t.agentID, &t.filename, &t.content, &t.ownerID); err != nil {
			rows.Close()
			return err
		}
		pending = append(pending, t)
	}
	rows.Close()
	now := time.Now().UTC()
	for _, t := range pending {
		if t.ownerID.Valid && t.ownerID.String != "" {
			// Reparent only when the owner has no row of their own
			// for this (agent_id, filename) — never clobber an
			// existing personal copy.
			var exists int
			row := d.db.QueryRowContext(ctx,
				fmt.Sprintf(`SELECT 1 FROM agent_files
					WHERE agent_id = %s AND user_id = %s AND filename = %s LIMIT 1`,
					d.ph(1), d.ph(2), d.ph(3)),
				t.agentID, t.ownerID.String, t.filename)
			if err := row.Scan(&exists); err != nil && !errors.Is(err, sql.ErrNoRows) {
				return fmt.Errorf("probe existing row: %w", err)
			}
			if exists != 1 {
				if d.dialect == "postgres" {
					if _, err := d.db.ExecContext(ctx,
						`INSERT INTO agent_files (agent_id, user_id, filename, content, updated_at)
							VALUES ($1, $2, $3, $4, $5)`,
						t.agentID, t.ownerID.String, t.filename, t.content, now); err != nil {
						return fmt.Errorf("reparent template row: %w", err)
					}
				} else {
					if _, err := d.db.ExecContext(ctx,
						`INSERT INTO agent_files (agent_id, user_id, filename, content, updated_at)
							VALUES (?, ?, ?, ?, ?)`,
						t.agentID, t.ownerID.String, t.filename, t.content, now); err != nil {
						return fmt.Errorf("reparent template row: %w", err)
					}
				}
			}
		}
	}
	if _, err := d.db.ExecContext(ctx,
		`DELETE FROM agent_files WHERE user_id = ''`); err != nil {
		return fmt.Errorf("delete template rows: %w", err)
	}
	return nil
}

// migrateSkillsAgentEntriesSplit relocates per-agent skill env overrides
// off the single user/system-scope skills.agentEntries row (a JSON blob
// keyed by agent_id, which grew unboundedly with each agent × skill)
// into one row per agent at scope=agent name=skills.entries — the same
// shape the runtime now reads via scope.GetConfigByName per agent.
// Idempotent: every legacy row found gets split + deleted in a single
// pass; subsequent runs find no legacy rows and exit clean.
func (d *DBStore) migrateSkillsAgentEntriesSplit(ctx context.Context) error {
	// Gate on `scope_id`, not `scope`: the new schema brings back a
	// `scope` column as a denormalized label, but `scope_id` is gone.
	// Probing `scope_id` reliably detects "this is a pre-feature
	// install" and avoids running the legacy SELECT against the new
	// shape.
	hasScopeID, err := d.tableHasColumn(ctx, "configs", "scope_id")
	if err != nil {
		return err
	}
	if !hasScopeID {
		return nil
	}
	rows, err := d.db.QueryContext(ctx,
		`SELECT id, scope, scope_id, data FROM configs WHERE kind='setting' AND name='skills.agentEntries'`)
	if err != nil {
		return fmt.Errorf("scan legacy: %w", err)
	}
	type legacy struct{ id, scopeID, dataJSON string }
	var legacyRows []legacy
	for rows.Next() {
		var l legacy
		var sc string
		if err := rows.Scan(&l.id, &sc, &l.scopeID, &l.dataJSON); err != nil {
			rows.Close()
			return err
		}
		_ = sc
		legacyRows = append(legacyRows, l)
	}
	rows.Close()
	now := time.Now().UTC()
	for _, l := range legacyRows {
		// data shape: { "<agent_id>": { "<skill_name>": { ...entry } } }
		var byAgent map[string]map[string]interface{}
		if err := json.Unmarshal([]byte(l.dataJSON), &byAgent); err != nil {
			// Malformed row — drop it; not worth aborting migration.
			if _, derr := d.db.ExecContext(ctx,
				fmt.Sprintf(`DELETE FROM configs WHERE id=%s`, d.ph(1)), l.id); derr != nil {
				return fmt.Errorf("drop malformed legacy row: %w", derr)
			}
			continue
		}
		for agentID, inner := range byAgent {
			if len(inner) == 0 {
				continue
			}
			cid := configRowID("setting", "agent", agentID, "skills.entries")
			innerBlob, _ := json.Marshal(inner)
			// Skip if a per-agent row already exists (manual edit, prior
			// partial migration, etc.) — don't clobber.
			var exists int
			err := d.db.QueryRowContext(ctx,
				fmt.Sprintf(`SELECT 1 FROM configs WHERE id=%s LIMIT 1`, d.ph(1)), cid).Scan(&exists)
			if err == nil {
				continue
			}
			if !errors.Is(err, sql.ErrNoRows) {
				return fmt.Errorf("check existing per-agent row: %w", err)
			}
			insert := fmt.Sprintf(`INSERT INTO configs (id, kind, scope, scope_id, name, enabled, credential_key, data, created_at, updated_at)
				VALUES (%s, 'setting', 'agent', %s, 'skills.entries', TRUE, '', %s, %s, %s)`,
				d.ph(1), d.ph(2), d.ph(3), d.ph(4), d.ph(5))
			if _, err := d.db.ExecContext(ctx, insert, cid, agentID, string(innerBlob), now, now); err != nil {
				return fmt.Errorf("insert per-agent row for %s: %w", agentID, err)
			}
		}
		if _, err := d.db.ExecContext(ctx,
			fmt.Sprintf(`DELETE FROM configs WHERE id=%s`, d.ph(1)), l.id); err != nil {
			return fmt.Errorf("drop legacy row: %w", err)
		}
	}
	return nil
}

// migrateAgentsDropModel relocates per-agent model overrides off the
// agents.model column into the configs table (kind=setting, scope=agent,
// scope_id=<aid>, name="agents.defaults", data={"model":"..."}). The
// configs path is what the runtime now reads via scope.SettingInto, so
// keeping the column would just duplicate state. Idempotent: silently
// no-ops once the column is gone.
func (d *DBStore) migrateAgentsDropModel(ctx context.Context) error {
	has, err := d.tableHasColumn(ctx, "agents", "model")
	if err != nil {
		return err
	}
	if !has {
		return nil
	}
	// The relocation INSERTs into configs using the legacy (scope,
	// scope_id) columns. Fresh installs that never had agents.model in
	// the first place don't reach this branch (the column-presence
	// check above already returned). But a legacy install that lost
	// the scope_id column out of order would — gate it. (scope still
	// exists post-refactor as a denormalized label, scope_id doesn't.)
	hasScopeID, err := d.tableHasColumn(ctx, "configs", "scope_id")
	if err != nil {
		return err
	}
	if !hasScopeID {
		// Legacy install in an unexpected state — drop the column so
		// the orchestrator can move on; the data was probably already
		// migrated by a prior run.
		stmt := `ALTER TABLE agents DROP COLUMN model`
		if d.dialect == "postgres" {
			stmt = `ALTER TABLE agents DROP COLUMN IF EXISTS model`
		}
		_, _ = d.db.ExecContext(ctx, stmt)
		return nil
	}
	rows, err := d.db.QueryContext(ctx, `SELECT id, model FROM agents WHERE model <> ''`)
	if err != nil {
		return fmt.Errorf("scan legacy models: %w", err)
	}
	type row struct{ id, model string }
	var legacy []row
	for rows.Next() {
		var r row
		if err := rows.Scan(&r.id, &r.model); err != nil {
			rows.Close()
			return err
		}
		legacy = append(legacy, r)
	}
	rows.Close()
	now := time.Now().UTC()
	for _, r := range legacy {
		// Don't overwrite an already-existing configs row — the runtime
		// has been writing there since this migration shipped, so an
		// existing row is the source of truth.
		var exists int
		err := d.db.QueryRowContext(ctx,
			fmt.Sprintf(`SELECT 1 FROM configs WHERE kind='setting' AND scope='agent' AND scope_id=%s AND name='agents.defaults' LIMIT 1`,
				d.ph(1)),
			r.id).Scan(&exists)
		if err == nil {
			continue
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("check existing setting: %w", err)
		}
		cid := configRowID("setting", "agent", r.id, "agents.defaults")
		blob, _ := json.Marshal(map[string]string{"model": r.model})
		insertSQL := fmt.Sprintf(`INSERT INTO configs (id, kind, scope, scope_id, name, enabled, credential_key, data, created_at, updated_at)
			VALUES (%s, 'setting', 'agent', %s, 'agents.defaults', TRUE, '', %s, %s, %s)`,
			d.ph(1), d.ph(2), d.ph(3), d.ph(4), d.ph(5))
		if _, err := d.db.ExecContext(ctx, insertSQL, cid, r.id, string(blob), now, now); err != nil {
			return fmt.Errorf("relocate model for agent %s: %w", r.id, err)
		}
	}
	stmt := `ALTER TABLE agents DROP COLUMN model`
	if d.dialect == "postgres" {
		stmt = `ALTER TABLE agents DROP COLUMN IF EXISTS model`
	}
	if _, err := d.db.ExecContext(ctx, stmt); err != nil {
		return fmt.Errorf("drop column: %w\nSQL: %s", err, stmt)
	}
	return nil
}

// migrateAgentsDropTemplateID removes the never-read template_id column
// from existing installs. Idempotent: silently no-ops when the column
// is already gone. SQLite needs 3.35+ for DROP COLUMN — every supported
// runtime here ships well above that, so we don't fall back to rebuild.
func (d *DBStore) migrateAgentsDropTemplateID(ctx context.Context) error {
	has, err := d.tableHasColumn(ctx, "agents", "template_id")
	if err != nil {
		return err
	}
	if !has {
		return nil
	}
	stmt := `ALTER TABLE agents DROP COLUMN template_id`
	if d.dialect == "postgres" {
		stmt = `ALTER TABLE agents DROP COLUMN IF EXISTS template_id`
	}
	if _, err := d.db.ExecContext(ctx, stmt); err != nil {
		return fmt.Errorf("drop column: %w\nSQL: %s", err, stmt)
	}
	return nil
}

// migrateAgentFilesUserID retrofits the per-user override column on
// pre-existing installs. CREATE TABLE IF NOT EXISTS only fires on a
// fresh DB, so legacy databases keep the old (agent_id, filename) PK
// until this runs. Idempotent: detects the missing column and rebuilds
// the table once. SQLite has no ALTER TABLE for changing PKs, so we
// copy-rename. Postgres can ALTER directly.
func (d *DBStore) migrateAgentFilesUserID(ctx context.Context) error {
	hasUserID, err := d.tableHasColumn(ctx, "agent_files", "user_id")
	if err != nil {
		return err
	}
	if hasUserID {
		return nil
	}
	if d.dialect == "postgres" {
		stmts := []string{
			`ALTER TABLE agent_files ADD COLUMN user_id TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE agent_files DROP CONSTRAINT IF EXISTS agent_files_pkey`,
			`ALTER TABLE agent_files ADD PRIMARY KEY (agent_id, user_id, filename)`,
		}
		for _, s := range stmts {
			if _, err := d.db.ExecContext(ctx, s); err != nil {
				return fmt.Errorf("postgres migrate: %w\nSQL: %s", err, s)
			}
		}
		return nil
	}
	// SQLite: rebuild the table to widen the PK.
	stmts := []string{
		`CREATE TABLE agent_files_new (
			agent_id TEXT NOT NULL,
			user_id TEXT NOT NULL DEFAULT '',
			filename TEXT NOT NULL,
			content TEXT NOT NULL DEFAULT '',
			updated_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
			PRIMARY KEY (agent_id, user_id, filename)
		)`,
		`INSERT INTO agent_files_new (agent_id, user_id, filename, content, updated_at)
			SELECT agent_id, '', filename, content, updated_at FROM agent_files`,
		`DROP TABLE agent_files`,
		`ALTER TABLE agent_files_new RENAME TO agent_files`,
	}
	for _, s := range stmts {
		if _, err := d.db.ExecContext(ctx, s); err != nil {
			return fmt.Errorf("sqlite rebuild: %w\nSQL: %s", err, s)
		}
	}
	return nil
}

// tableHasColumn returns true when the named column exists on the table.
// Backend-specific: Postgres reads information_schema; SQLite uses the
// PRAGMA table_info() pseudo-table.
func (d *DBStore) tableHasColumn(ctx context.Context, table, column string) (bool, error) {
	if d.dialect == "postgres" {
		row := d.db.QueryRowContext(ctx,
			`SELECT 1 FROM information_schema.columns
				WHERE table_name = $1 AND column_name = $2 LIMIT 1`,
			table, column)
		var x int
		if err := row.Scan(&x); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return false, nil
			}
			return false, err
		}
		return true, nil
	}
	rows, err := d.db.QueryContext(ctx, fmt.Sprintf(`PRAGMA table_info(%s)`, table))
	if err != nil {
		return false, err
	}
	defer rows.Close()
	for rows.Next() {
		var cid int
		var name, ctype string
		var notnull int
		var dflt sql.NullString
		var pk int
		if err := rows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk); err != nil {
			return false, err
		}
		if name == column {
			return true, nil
		}
	}
	return false, rows.Err()
}

func (d *DBStore) sqliteSingleColumnPrimaryKey(ctx context.Context, table, column string) (bool, error) {
	rows, err := d.db.QueryContext(ctx, fmt.Sprintf(`PRAGMA table_info(%s)`, table))
	if err != nil {
		return false, err
	}
	defer rows.Close()
	totalPK := 0
	matchesColumn := false
	for rows.Next() {
		var cid int
		var name, ctype string
		var notnull int
		var dflt sql.NullString
		var pk int
		if err := rows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk); err != nil {
			return false, err
		}
		if pk > 0 {
			totalPK++
			matchesColumn = name == column
		}
	}
	if err := rows.Err(); err != nil {
		return false, err
	}
	return totalPK == 1 && matchesColumn, nil
}

func quoteSQLIdent(s string) string {
	return `"` + strings.ReplaceAll(s, `"`, `""`) + `"`
}

// migrateSkillPacksToRelationTable moves per-agent skill-pack selections
// out of the generic configs table (kind='setting', agent-scope,
// name='skills.packs') into the dedicated agent_skill_packs relation
// table, dropping the reserved "global" id along the way (global now
// loads unconditionally). System/user-scope 'skills.packs' rows are the
// pack REGISTRY metadata (title/description) and are left untouched — this
// only claims rows with a non-empty agent_id. Idempotent: after the config
// rows are deleted, a re-run finds nothing to move.
func (d *DBStore) migrateSkillPacksToRelationTable(ctx context.Context) error {
	// configs uses (user_id, agent_id) columns post scope-refactor. If the
	// table predates that (still has scope_id), the older migrations in
	// Migrate() run first and rewrite it, so by here it's the new shape.
	rows, err := d.db.QueryContext(ctx,
		fmt.Sprintf(`SELECT id, agent_id, data FROM configs
			WHERE kind = %s AND name = %s AND agent_id <> %s`,
			d.ph(1), d.ph(2), d.ph(3)),
		KindSetting, "skills.packs", "")
	if err != nil {
		return err
	}
	type legacyRow struct {
		id      string
		agentID string
		data    string
	}
	var legacy []legacyRow
	for rows.Next() {
		var lr legacyRow
		if err := rows.Scan(&lr.id, &lr.agentID, &lr.data); err != nil {
			rows.Close()
			return err
		}
		legacy = append(legacy, lr)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	if len(legacy) == 0 {
		return nil
	}

	tx, err := d.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, lr := range legacy {
		var sel struct {
			Packs []string `json:"packs"`
		}
		_ = json.Unmarshal([]byte(lr.data), &sel)
		pos := 0
		for _, pid := range sel.Packs {
			pid = strings.TrimSpace(pid)
			if pid == "" || pid == "global" {
				continue
			}
			if _, err := tx.ExecContext(ctx,
				fmt.Sprintf(`INSERT INTO agent_skill_packs (agent_id, pack_id, position) VALUES (%s, %s, %s)`,
					d.ph(1), d.ph(2), d.ph(3)),
				lr.agentID, pid, pos); err != nil {
				return err
			}
			pos++
		}
		// Drop the migrated config row so a re-run is a no-op and the
		// selection has exactly one source of truth (the relation table).
		if _, err := tx.ExecContext(ctx,
			fmt.Sprintf(`DELETE FROM configs WHERE id = %s`, d.ph(1)), lr.id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (d *DBStore) migrationSQL() []string {
	return []string{
		// users holds first-party humans (role=super_admin/user) AND
		// app-provisioned end-users (role=app_user). The latter are
		// minted by an api_key on behalf of a downstream application;
		// they cannot log in (password_hash='' is rejected by the
		// password login path). apikey_id + external_id together
		// identify "which calling app, which of its end-users", and
		// the partial UNIQUE makes provisioning idempotent on that
		// pair so the same external user always resolves to the same
		// fastclaw user_id.
		`CREATE TABLE IF NOT EXISTS users (
			id TEXT PRIMARY KEY,
			username TEXT NOT NULL UNIQUE,
			email TEXT NOT NULL UNIQUE,
			password_hash TEXT NOT NULL DEFAULT '',
			display_name TEXT NOT NULL DEFAULT '',
			role TEXT NOT NULL DEFAULT 'user',
			status TEXT NOT NULL DEFAULT 'active',
			auth_source TEXT NOT NULL DEFAULT 'local',
			apikey_id TEXT NOT NULL DEFAULT '',
			external_id TEXT NOT NULL DEFAULT '',
			avatar_url TEXT NOT NULL DEFAULT '',
			agent_quota INTEGER NOT NULL DEFAULT -1,
			created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
			updated_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP
		)`,
		// Idempotency lookup for app_user provisioning lives in
		// migrateUsersAppUserCols, not here — on existing installs the
		// CREATE TABLE above is a no-op and the apikey_id column
		// doesn't exist yet, so the index has to wait until the
		// column-add step has run.
		`CREATE TABLE IF NOT EXISTS web_sessions (
			sid TEXT PRIMARY KEY,
			user_id TEXT NOT NULL,
			created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
			expires_at TIMESTAMP NOT NULL
		)`,
		`CREATE INDEX IF NOT EXISTS idx_web_sessions_user ON web_sessions (user_id)`,
		`CREATE INDEX IF NOT EXISTS idx_web_sessions_expires ON web_sessions (expires_at)`,
		// type values: "admin" | "user" | "agent". The default 'agent'
		// preserves the pre-tier behavior on existing rows — every legacy
		// key was implicitly an "agent-scoped" key (explicit list in
		// apikey_agents), so the migration can backfill blindly. See
		// migrateAPIKeysAddType for the ALTER on existing installs.
		`CREATE TABLE IF NOT EXISTS apikeys (
			id TEXT PRIMARY KEY,
			user_id TEXT NOT NULL,
			name TEXT NOT NULL DEFAULT '',
			key_hash TEXT NOT NULL,
			key_prefix TEXT NOT NULL DEFAULT '',
			type TEXT NOT NULL DEFAULT 'agent',
			created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP
		)`,
		`CREATE INDEX IF NOT EXISTS idx_apikeys_user ON apikeys (user_id)`,
		`CREATE INDEX IF NOT EXISTS idx_apikeys_key_hash ON apikeys (key_hash)`,
		`CREATE TABLE IF NOT EXISTS external_identities (
			provider TEXT NOT NULL,
			external_id TEXT NOT NULL,
			user_id TEXT NOT NULL,
			status TEXT NOT NULL DEFAULT '',
			profile_json TEXT NOT NULL DEFAULT '',
			last_synced_at TIMESTAMP,
			created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
			updated_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
			PRIMARY KEY (provider, external_id)
		)`,
		`CREATE UNIQUE INDEX IF NOT EXISTS idx_external_identities_user ON external_identities (provider, user_id)`,
		`CREATE INDEX IF NOT EXISTS idx_external_identities_lookup ON external_identities (user_id)`,
		`CREATE TABLE IF NOT EXISTS apikey_agents (
			apikey_id TEXT NOT NULL,
			agent_id TEXT NOT NULL,
			PRIMARY KEY (apikey_id, agent_id)
		)`,
		`CREATE INDEX IF NOT EXISTS idx_apikey_agents_agent ON apikey_agents (agent_id)`,
		`CREATE TABLE IF NOT EXISTS groups (
			id TEXT PRIMARY KEY,
			scope TEXT NOT NULL DEFAULT 'user',
			user_id TEXT NOT NULL,
			name TEXT NOT NULL,
			created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
			updated_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP
		)`,
		`CREATE INDEX IF NOT EXISTS idx_groups_user ON groups (user_id, created_at)`,
		`CREATE TABLE IF NOT EXISTS group_members (
			group_id TEXT NOT NULL,
			user_id TEXT NOT NULL,
			role TEXT NOT NULL DEFAULT 'member',
			PRIMARY KEY (group_id, user_id)
		)`,
		`CREATE INDEX IF NOT EXISTS idx_group_members_user ON group_members (user_id, group_id)`,
		`CREATE TABLE IF NOT EXISTS agent_acl (
			agent_id TEXT NOT NULL,
			principal_type TEXT NOT NULL,
			principal_id TEXT NOT NULL,
			permission TEXT NOT NULL DEFAULT 'chat',
			created_by_user_id TEXT NOT NULL DEFAULT '',
			created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
			PRIMARY KEY (agent_id, principal_type, principal_id, permission)
		)`,
		`CREATE INDEX IF NOT EXISTS idx_agent_acl_principal ON agent_acl (principal_type, principal_id, permission, agent_id)`,
		// agent_skill_packs is the M:N relation between an agent and the
		// extra skill packs it selects. The reserved "global" pack is NOT
		// stored here — it is loaded unconditionally by the skills loader,
		// so an empty row set means "global only" (the default every agent
		// had before packs existed). position preserves selection order,
		// which drives later-wins precedence at load time. Decoupled from
		// agents.config on purpose: pack selection is a relation, not an
		// agent attribute. See docs/skillhub/skill-pack-design.md.
		`CREATE TABLE IF NOT EXISTS agent_skill_packs (
			agent_id TEXT NOT NULL,
			pack_id TEXT NOT NULL,
			position INTEGER NOT NULL DEFAULT 0,
			PRIMARY KEY (agent_id, pack_id)
		)`,
		`CREATE INDEX IF NOT EXISTS idx_agent_skill_packs_pack ON agent_skill_packs (pack_id)`,
		// is_public flips the "anyone with the link can chat" gate.
		// Default 0 (private — owner-only). When 1, a non-owner who hits
		// the agent's chat URL gets the agent lazy-attached into their
		// own UserSpace; sessions/memory/agent_files stay keyed by the
		// chatter's user_id, so each chatter gets a private history
		// while the agent identity (SOUL.md, IDENTITY.md, skills) is
		// shared from the owner's row.
		`CREATE TABLE IF NOT EXISTS agents (
			id TEXT PRIMARY KEY,
			user_id TEXT NOT NULL,
			name TEXT NOT NULL DEFAULT '',
			config TEXT NOT NULL DEFAULT '{}',
			visibility TEXT NOT NULL DEFAULT 'private',
			is_public BOOLEAN NOT NULL DEFAULT FALSE,
			source_type TEXT NOT NULL DEFAULT '',
			source_id TEXT NOT NULL DEFAULT '',
			created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
			updated_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP
		)`,
		`CREATE INDEX IF NOT EXISTS idx_agents_user ON agents (user_id)`,
		// channel / account_id / chat_id together identify the
		// (channel-type, channel-instance, conversation) the session
		// belongs to. Multiple session_keys can share that triple — the
		// active one for IM routing is the row with the latest
		// updated_at, which is what `idx_sessions_chat_active` accelerates.
		// session_key is the per-session opaque id (PK), independent of
		// the triple, so a `/new` command in IM mints a fresh row under
		// the same (channel, account_id, chat_id).
		`CREATE TABLE IF NOT EXISTS sessions (
			user_id TEXT NOT NULL,
			agent_id TEXT NOT NULL,
			session_key TEXT NOT NULL,
			channel TEXT NOT NULL DEFAULT '',
			account_id TEXT NOT NULL DEFAULT '',
			chat_id TEXT NOT NULL DEFAULT '',
			project_id TEXT NOT NULL DEFAULT '',
			title TEXT NOT NULL DEFAULT '',
			messages TEXT NOT NULL DEFAULT '[]',
			message_count INTEGER NOT NULL DEFAULT 0,
			updated_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
			-- chatter_user_id is the actual conversation participant. For
			-- web / dashboard chats it equals user_id (= the logged-in
			-- user). For IM channels with per-sender app_users it's the
			-- minted chatter row; user_id remains the channel-owner /
			-- UserSpace owner for backward-compat with admin views that
			-- list "all sessions on my bots". Empty on rows written
			-- before this column existed — readers should COALESCE to
			-- user_id in that case.
			chatter_user_id TEXT NOT NULL DEFAULT '',
			PRIMARY KEY (user_id, agent_id, session_key)
		)`,
		`CREATE TABLE IF NOT EXISTS session_archive (
			session_id TEXT NOT NULL,
			agent_id TEXT NOT NULL,
			user_id TEXT NOT NULL,
			archive_status TEXT NOT NULL DEFAULT 'pending',
			archive_key TEXT NOT NULL DEFAULT '',
			archive_bucket TEXT NOT NULL DEFAULT '',
			archive_size_bytes INTEGER NOT NULL DEFAULT 0,
			archive_sha256 TEXT NOT NULL DEFAULT '',
			last_active_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
			archived_at TIMESTAMP,
			restored_at TIMESTAMP,
			error_message TEXT NOT NULL DEFAULT '',
			updated_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
			PRIMARY KEY (user_id, agent_id, session_id)
		)`,
		`CREATE INDEX IF NOT EXISTS idx_session_archive_status ON session_archive (archive_status, last_active_at)`,
		`CREATE INDEX IF NOT EXISTS idx_session_archive_agent ON session_archive (agent_id, user_id)`,
		// Index creation is moved to migrateSessionsAddChannelTriple so
		// it runs *after* the column-add ALTERs on legacy databases. If
		// it lived here, an upgrade install would try to create an index
		// referencing columns that the legacy table doesn't have yet.
		// session_messages is the append-only archive of every turn ever
		// written to a session. The sessions row above stores the
		// LLM-facing working set (post-compaction); session_messages
		// stores the original full history so UI / audit / multi-tenant
		// recovery has a source of truth that compaction never touches.
		// seq is a per-session monotonic counter assigned at INSERT time
		// via COALESCE(MAX(seq), -1)+1 so callers don't need a separate
		// SELECT round-trip. Composite PK doubles as the natural order.
		`CREATE TABLE IF NOT EXISTS session_messages (
			user_id TEXT NOT NULL,
			agent_id TEXT NOT NULL,
			session_key TEXT NOT NULL,
			seq INTEGER NOT NULL,
			role TEXT NOT NULL,
			content TEXT NOT NULL DEFAULT '',
			content_parts TEXT NOT NULL DEFAULT '',
			tool_calls TEXT NOT NULL DEFAULT '',
			tool_call_id TEXT NOT NULL DEFAULT '',
			name TEXT NOT NULL DEFAULT '',
			metadata TEXT NOT NULL DEFAULT '',
			thinking TEXT NOT NULL DEFAULT '',
			raw_assistant TEXT NOT NULL DEFAULT '',
			turn_id TEXT NOT NULL DEFAULT '',
			-- origin marks runtime-injected rows (currently only
			-- "goal_context"). Empty = real user / assistant exchange.
			-- WebChatHistory + FTS skip non-empty origin to keep
			-- synthetic prompts out of user-visible / searchable views.
			origin TEXT NOT NULL DEFAULT '',
			created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
			-- chatter_user_id mirrors sessions.chatter_user_id — see that
			-- comment for semantics. Stored per row so a per-chatter
			-- query doesn't have to join through sessions.
			chatter_user_id TEXT NOT NULL DEFAULT '',
			PRIMARY KEY (user_id, agent_id, session_key, seq)
		)`,
		`CREATE INDEX IF NOT EXISTS idx_session_messages_lookup ON session_messages (user_id, agent_id, session_key, seq)`,
		// session_events is the real-time event stream the agent emits
		// during a turn (content chunks, tool_call, error, done).
		// Persisted so that a client that refreshes / reconnects
		// mid-turn can resume from its last-seen seq instead of
		// missing the in-flight delta. seq is per-(user, agent,
		// session) and assigned on INSERT via COALESCE(MAX(seq),-1)+1
		// — same pattern as session_messages. Compaction never
		// touches this table; the row only goes away when the parent
		// session is deleted (DeleteSession cascade).
		`CREATE TABLE IF NOT EXISTS session_events (
				user_id TEXT NOT NULL,
				agent_id TEXT NOT NULL,
				session_key TEXT NOT NULL,
				seq INTEGER NOT NULL,
				type TEXT NOT NULL,
				data TEXT NOT NULL DEFAULT '',
				turn_id TEXT NOT NULL DEFAULT '',
				created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
				-- chatter_user_id mirrors sessions.chatter_user_id — see
				-- that comment for semantics.
				chatter_user_id TEXT NOT NULL DEFAULT '',
				PRIMARY KEY (user_id, agent_id, session_key, seq)
		)`,
		`CREATE INDEX IF NOT EXISTS idx_session_events_lookup ON session_events (user_id, agent_id, session_key, seq)`,
		// agent_files holds the agent's own files: SOUL.md, IDENTITY.md,
		// MEMORY.md, AGENTS.md, BOOTSTRAP.md, etc.
		//
		// user_id splits "agent template" from "per-user override":
		//   user_id='' — shared template, edited by the agent owner via
		//                the Customize page, visible to every chatter
		//                that didn't author their own override
		//   user_id=u_xxx — that user's personal copy (USER.md / MEMORY.md
		//                during chat, or a Personalize-for-me override)
		// Read path picks `user_id IN (chatter, '') ORDER BY user_id DESC
		// LIMIT 1`, so a user-specific row wins and missing rows fall
		// back to the template.
		`CREATE TABLE IF NOT EXISTS agent_files (
			agent_id TEXT NOT NULL,
			user_id TEXT NOT NULL DEFAULT '',
			filename TEXT NOT NULL,
			content TEXT NOT NULL DEFAULT '',
			updated_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
			PRIMARY KEY (agent_id, user_id, filename)
		)`,
		// configs uses (user_id, agent_id) as the ownership pair, matching
		// agent_files / sessions / session_messages / session_events. The
		// older (scope, scope_id) pair is gone — scope was redundant
		// because the (user_id, agent_id) combo already encodes it:
		//   ('', '')   = system / global
		//   (X, '')    = user X's private config
		//   ('', Y)    = agent Y's "official" config (anyone using Y inherits)
		//   (X, Y)     = user X's per-agent override on agent Y — the
		//                multi-tenant case; lets two users sharing a
		//                public agent each bind their own channel.
		`CREATE TABLE IF NOT EXISTS configs (
			id TEXT PRIMARY KEY,
			kind TEXT NOT NULL,
			-- scope is a denormalized 'system'|'user'|'agent'|'user-agent'
			-- label derived from (user_id, agent_id). SaveConfig writes it
			-- on every upsert; nothing else writes it. Kept for DB-dump
			-- readability and ad-hoc admin queries.
			scope TEXT NOT NULL DEFAULT '',
			user_id TEXT NOT NULL DEFAULT '',
			agent_id TEXT NOT NULL DEFAULT '',
			name TEXT NOT NULL,
			enabled BOOLEAN NOT NULL DEFAULT TRUE,
			credential_key TEXT NOT NULL DEFAULT '',
			data TEXT NOT NULL DEFAULT '{}',
			created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
			updated_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
			UNIQUE (kind, user_id, agent_id, name)
		)`,
		// idx_configs_lookup creation moved to
		// migrateConfigsScopeToUserAgent so it runs after the column-add
		// step on legacy databases (where the columns it references
		// don't exist yet at this point in migrationSQL). Fresh installs
		// hit the IF NOT EXISTS path inside the migrator and still get
		// the index.
		`CREATE INDEX IF NOT EXISTS idx_configs_credential ON configs (kind, credential_key)`,
		`CREATE TABLE IF NOT EXISTS channels (
			id TEXT PRIMARY KEY,
			user_id TEXT NOT NULL DEFAULT '',
			agent_id TEXT NOT NULL DEFAULT '',
			type TEXT NOT NULL,
			account_id TEXT NOT NULL,
			enabled INTEGER NOT NULL DEFAULT 1,
			bot_token TEXT NOT NULL DEFAULT '',
			app_token TEXT NOT NULL DEFAULT '',
			base_url TEXT NOT NULL DEFAULT '',
			platform_user_id TEXT NOT NULL DEFAULT '',
			encrypt_key TEXT NOT NULL DEFAULT '',
			use_long_conn INTEGER NOT NULL DEFAULT 0,
			shared_identity INTEGER NOT NULL DEFAULT 0,
			data TEXT NOT NULL DEFAULT '{}',
			created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
			updated_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
			UNIQUE (type, account_id)
		)`,
		`CREATE INDEX IF NOT EXISTS idx_channels_user ON channels (user_id, agent_id)`,
		`CREATE INDEX IF NOT EXISTS idx_channels_agent ON channels (agent_id)`,
		`CREATE TABLE IF NOT EXISTS cron_jobs (
			id TEXT PRIMARY KEY,
			user_id TEXT NOT NULL DEFAULT '',
			agent_id TEXT NOT NULL,
			name TEXT NOT NULL DEFAULT '',
			type TEXT NOT NULL DEFAULT 'cron',
			schedule TEXT NOT NULL,
			message TEXT NOT NULL,
			channel TEXT NOT NULL,
			chat_id TEXT NOT NULL,
			account_id TEXT NOT NULL DEFAULT '',
			timezone TEXT NOT NULL DEFAULT 'UTC',
			enabled BOOLEAN NOT NULL DEFAULT TRUE,
			last_run TIMESTAMP,
			next_run TIMESTAMP,
			locked_by TEXT,
			locked_at TIMESTAMP,
			-- failure_count tracks consecutive fire-attempts whose
			-- destination channel was missing/unreachable. The cron
			-- scheduler increments it on each miss and self-deletes the
			-- row once it crosses the threshold so a dead bot doesn't
			-- log forever.
			failure_count INTEGER NOT NULL DEFAULT 0,
			created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP
		)`,
		// idx_cron_jobs_user creation is moved to migrateCronJobsAddUserID
		// so legacy installs hit it after the column-add ALTER. Fresh
		// installs reach the same code path via Migrate's full sweep.
		`CREATE INDEX IF NOT EXISTS idx_cron_jobs_schedule ON cron_jobs (enabled, next_run)`,
		`CREATE INDEX IF NOT EXISTS idx_cron_jobs_agent ON cron_jobs (agent_id)`,
		// projects groups sessions that share a project-root workspace
		// view. PK matches sessions: a project is "user X's working
		// set on agent Y", same private-per-user ownership model. The
		// catalog/runtime layer materializes project_root files at the
		// project root and project_session files under each session's
		// subdirectory, so files persist across chats without losing
		// per-session isolation.
		`CREATE TABLE IF NOT EXISTS projects (
			user_id TEXT NOT NULL,
			agent_id TEXT NOT NULL,
			project_id TEXT NOT NULL,
			name TEXT NOT NULL DEFAULT '',
			description TEXT NOT NULL DEFAULT '',
			workspace_mode TEXT NOT NULL DEFAULT 'isolated_sessions',
			created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
			updated_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
			PRIMARY KEY (user_id, agent_id, project_id)
		)`,
		`CREATE INDEX IF NOT EXISTS idx_projects_listing ON projects (user_id, agent_id, updated_at DESC)`,
		// agent_goals backs the /goal feature: one persistent objective
		// per (agent, session). The UNIQUE (agent_id, session_key)
		// constraint is the source of truth for "this session already
		// has a goal" — CreateGoal translates the conflict into
		// ErrGoalAlreadyExists.
		`CREATE TABLE IF NOT EXISTS agent_goals (
			id TEXT PRIMARY KEY,
			agent_id TEXT NOT NULL,
			session_key TEXT NOT NULL,
			owner_user_id TEXT NOT NULL,
			-- Routing tuple, stamped at create time so a continuation
			-- can publish onto the same bus address the original turn
			-- arrived on. Mirrors cron_jobs' channel/chat_id columns.
			channel TEXT NOT NULL DEFAULT '',
			account_id TEXT NOT NULL DEFAULT '',
			chat_id TEXT NOT NULL DEFAULT '',
			project_id TEXT NOT NULL DEFAULT '',
			objective TEXT NOT NULL,
			status TEXT NOT NULL DEFAULT 'active',
			token_budget BIGINT,
			tokens_used BIGINT NOT NULL DEFAULT 0,
			created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
			updated_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP
		)`,
		`CREATE UNIQUE INDEX IF NOT EXISTS idx_agent_goals_session ON agent_goals (agent_id, session_key)`,
		// token_usage_daily is the per-(day, user, agent, session,
		// provider, model) counter behind the admin Usage dashboard.
		// Every successful LLM Chat / ChatStream lands one row via
		// UPSERT — see internal/usage.SQLMeter. Empty user_id is
		// preserved on write (admin-owned or cron-fired agents) and
		// rendered as "system" in the UI. Provider is the per-agent
		// override key (e.g. "anthropic-messages"); "" means the agent
		// used the shared provider with no override. The PK is the
		// six-tuple so GROUP BY any subset rolls up cleanly without
		// extra indexing.
		`CREATE TABLE IF NOT EXISTS token_usage_daily (
			day DATE NOT NULL,
			user_id TEXT NOT NULL DEFAULT '',
			agent_id TEXT NOT NULL DEFAULT '',
			session_key TEXT NOT NULL DEFAULT '',
			provider TEXT NOT NULL DEFAULT '',
			model TEXT NOT NULL DEFAULT '',
			input_tokens BIGINT NOT NULL DEFAULT 0,
			output_tokens BIGINT NOT NULL DEFAULT 0,
			cache_read_tokens BIGINT NOT NULL DEFAULT 0,
			cache_create_tokens BIGINT NOT NULL DEFAULT 0,
			request_count BIGINT NOT NULL DEFAULT 0,
			PRIMARY KEY (day, user_id, agent_id, session_key, provider, model)
		)`,
		// Range scans on day are the dominant query (24h/7d/30d filter)
		// — the PK starts with day so SQLite/Postgres both use it without
		// a secondary index. The extra indexes below speed up
		// non-time-prefixed lookups (e.g. "all rows for agent X across
		// all time") when the table grows.
		`CREATE INDEX IF NOT EXISTS idx_token_usage_agent ON token_usage_daily (agent_id, day)`,
		`CREATE INDEX IF NOT EXISTS idx_token_usage_user ON token_usage_daily (user_id, day)`,
		`CREATE TABLE IF NOT EXISTS workspace_fs_usage_session (
			user_id TEXT NOT NULL,
			agent_id TEXT NOT NULL,
			session_id TEXT NOT NULL,
			project_id TEXT NOT NULL DEFAULT '',
			state TEXT NOT NULL DEFAULT 'hot',
			hot_size_bytes BIGINT NOT NULL DEFAULT 0,
			file_count BIGINT NOT NULL DEFAULT 0,
			dir_count BIGINT NOT NULL DEFAULT 0,
			scanned_at TIMESTAMP NOT NULL,
			last_seen_at TIMESTAMP NOT NULL,
			error_message TEXT NOT NULL DEFAULT '',
			updated_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
			PRIMARY KEY (user_id, agent_id, session_id)
		)`,
		`CREATE INDEX IF NOT EXISTS idx_workspace_fs_usage_user ON workspace_fs_usage_session (user_id, hot_size_bytes DESC)`,
		`CREATE INDEX IF NOT EXISTS idx_workspace_fs_usage_agent ON workspace_fs_usage_session (agent_id, hot_size_bytes DESC)`,
		`CREATE INDEX IF NOT EXISTS idx_workspace_fs_usage_hot_size ON workspace_fs_usage_session (hot_size_bytes DESC)`,
		`CREATE INDEX IF NOT EXISTS idx_workspace_fs_usage_scanned ON workspace_fs_usage_session (scanned_at)`,
		`CREATE TABLE IF NOT EXISTS workspace_fs_quota_user (
			user_id TEXT PRIMARY KEY,
			soft_limit_bytes BIGINT NOT NULL,
			hard_limit_bytes BIGINT NOT NULL DEFAULT 0,
			enforcement_mode TEXT NOT NULL DEFAULT 'off',
			has_override BOOLEAN NOT NULL DEFAULT FALSE,
			state TEXT NOT NULL DEFAULT 'ok',
			last_evaluated_bytes BIGINT NOT NULL DEFAULT 0,
			last_evaluated_at TIMESTAMP,
			blocked_at TIMESTAMP,
			blocked_reason TEXT NOT NULL DEFAULT '',
			updated_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
			updated_by TEXT NOT NULL DEFAULT ''
		)`,
		`CREATE TABLE IF NOT EXISTS system_leases (
			name TEXT PRIMARY KEY,
			holder_id TEXT NOT NULL,
			expires_at TIMESTAMP NOT NULL
		)`,
		// channel_leases gates polling / persistent-connection channel
		// adapters (WeChat, Telegram, Discord, Slack, Feishu long-conn)
		// to one process at a time. Without it, two cloud replicas
		// sharing the same bot token would both long-poll the upstream
		// server and the user would receive every reply twice. The
		// leaseholder renews periodically; on crash the lease expires
		// and another instance takes over. See channels.Manager and
		// channels.runWithLease.
		`CREATE TABLE IF NOT EXISTS channel_leases (
			channel TEXT NOT NULL,
			account_id TEXT NOT NULL,
			holder_id TEXT NOT NULL,
			expires_at TIMESTAMP NOT NULL,
			PRIMARY KEY (channel, account_id)
		)`,
		`CREATE TABLE IF NOT EXISTS session_turn_leases (
			user_id TEXT NOT NULL,
			agent_id TEXT NOT NULL,
			session_key TEXT NOT NULL,
			turn_id TEXT NOT NULL,
			holder_id TEXT NOT NULL,
			status TEXT NOT NULL DEFAULT 'active',
			stop_requested INTEGER NOT NULL DEFAULT 0,
			stop_reason TEXT NOT NULL DEFAULT '',
			started_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
			updated_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
			expires_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
			PRIMARY KEY (user_id, agent_id, session_key)
		)`,
		`CREATE INDEX IF NOT EXISTS idx_session_turn_leases_turn ON session_turn_leases (turn_id, updated_at DESC)`,
		`CREATE TABLE IF NOT EXISTS workspace_files (
			id TEXT PRIMARY KEY,
			agent_id TEXT NOT NULL,
			scope_kind TEXT NOT NULL,
			project_id TEXT NOT NULL DEFAULT '',
			session_id TEXT NOT NULL DEFAULT '',
			logical_path TEXT NOT NULL,
			display_name TEXT NOT NULL,
			current_blob_id TEXT NOT NULL,
			created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
			updated_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
			deleted_at TIMESTAMP NULL
		)`,
		`CREATE INDEX IF NOT EXISTS idx_workspace_files_scope_path ON workspace_files (agent_id, scope_kind, project_id, session_id, logical_path)`,
		`CREATE INDEX IF NOT EXISTS idx_workspace_files_scope_updated ON workspace_files (agent_id, scope_kind, project_id, session_id, updated_at)`,
		`CREATE TABLE IF NOT EXISTS workspace_blobs (
			id TEXT PRIMARY KEY,
			storage_key TEXT NOT NULL,
			size_bytes BIGINT NOT NULL DEFAULT 0,
			content_type TEXT NOT NULL DEFAULT '',
			sha256 TEXT NOT NULL DEFAULT '',
			etag TEXT NOT NULL DEFAULT '',
			backend_version_id TEXT NOT NULL DEFAULT '',
			created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
			updated_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP
		)`,
		`CREATE INDEX IF NOT EXISTS idx_workspace_blobs_sha ON workspace_blobs (sha256)`,
		`CREATE TABLE IF NOT EXISTS workspace_scope_heads (
			scope_kind TEXT NOT NULL,
			agent_id TEXT NOT NULL,
			project_id TEXT NOT NULL DEFAULT '',
			session_id TEXT NOT NULL DEFAULT '',
			revision BIGINT NOT NULL DEFAULT 0,
			updated_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
			PRIMARY KEY (scope_kind, agent_id, project_id, session_id)
		)`,
		`CREATE TABLE IF NOT EXISTS workspace_scope_events (
			scope_kind TEXT NOT NULL,
			agent_id TEXT NOT NULL,
			project_id TEXT NOT NULL DEFAULT '',
			session_id TEXT NOT NULL DEFAULT '',
			revision BIGINT NOT NULL DEFAULT 0,
			file_id TEXT NOT NULL,
			event_type TEXT NOT NULL,
			occurred_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP
		)`,
		`CREATE INDEX IF NOT EXISTS idx_workspace_scope_events_scope_revision ON workspace_scope_events (scope_kind, agent_id, project_id, session_id, revision)`,
		`CREATE TABLE IF NOT EXISTS workspace_snapshots (
			view_kind TEXT NOT NULL,
			agent_id TEXT NOT NULL,
			project_id TEXT NOT NULL DEFAULT '',
			session_id TEXT NOT NULL DEFAULT '',
			revision BIGINT NOT NULL DEFAULT 0,
			storage_key TEXT NOT NULL,
			size_bytes BIGINT NOT NULL DEFAULT 0,
			created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
			PRIMARY KEY (view_kind, agent_id, project_id, session_id, revision)
		)`,
		`CREATE INDEX IF NOT EXISTS idx_workspace_snapshots_lookup ON workspace_snapshots (view_kind, agent_id, project_id, session_id, revision)`,
	}
}

func (d *DBStore) Close() error {
	return d.db.Close()
}

// ph returns the correct placeholder for the dialect.
func (d *DBStore) ph(n int) string {
	if d.dialect == "postgres" {
		return fmt.Sprintf("$%d", n)
	}
	return "?"
}

func normalizePaging(opts PagingOptions, defaultLimit int) PagingOptions {
	if defaultLimit <= 0 {
		defaultLimit = 50
	}
	if opts.Limit <= 0 {
		opts.Limit = defaultLimit
	}
	if opts.Offset < 0 {
		opts.Offset = 0
	}
	return opts
}

func queryPage[T any](ctx context.Context, db *sql.DB, ph func(int) string, baseSQL, orderSQL string, args []any, opts PagingOptions, scan func(*sql.Rows) (T, error)) ([]T, int, error) {
	var total int
	if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM ("+baseSQL+") AS page_count", args...).Scan(&total); err != nil {
		return nil, 0, err
	}

	limitParam := len(args) + 1
	offsetParam := len(args) + 2
	queryArgs := append(append([]any{}, args...), opts.Limit, opts.Offset)
	rows, err := db.QueryContext(ctx,
		fmt.Sprintf("%s %s LIMIT %s OFFSET %s", baseSQL, orderSQL, ph(limitParam), ph(offsetParam)),
		queryArgs...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	out := make([]T, 0, opts.Limit)
	for rows.Next() {
		rec, err := scan(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, rec)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	return out, total, nil
}

func normalizeAgentRecord(ag *AgentRecord) {
	if ag == nil {
		return
	}
	switch ag.Visibility {
	case AgentVisibilityPrivate, AgentVisibilityRestricted, AgentVisibilityPublic:
	default:
		if ag.IsPublic {
			ag.Visibility = AgentVisibilityPublic
		} else {
			ag.Visibility = AgentVisibilityPrivate
		}
	}
	ag.IsPublic = ag.Visibility == AgentVisibilityPublic
}

// scanErr wraps sql.ErrNoRows in our public ErrNotFound.
func scanErr(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	return err
}

// --- Users ---

// userColumns is the canonical select list — keep ordering aligned with
// the Scan calls below so adding a column means editing both lines.
const userColumns = `id, username, email, password_hash, display_name, role, status, auth_source, apikey_id, external_id, avatar_url, agent_quota, created_at, updated_at`

const externalIdentityColumns = `provider, external_id, user_id, status, profile_json, last_synced_at, created_at, updated_at`

func scanUser(scanner interface{ Scan(dest ...any) error }) (*UserRecord, error) {
	var u UserRecord
	if err := scanner.Scan(&u.ID, &u.Username, &u.Email, &u.PasswordHash, &u.DisplayName, &u.Role, &u.Status, &u.AuthSource, &u.APIKeyID, &u.ExternalID, &u.AvatarURL, &u.AgentQuota, &u.CreatedAt, &u.UpdatedAt); err != nil {
		return nil, err
	}
	return &u, nil
}

func scanExternalIdentity(scanner interface{ Scan(dest ...any) error }) (*ExternalIdentityRecord, error) {
	var rec ExternalIdentityRecord
	var lastSynced sql.NullTime
	if err := scanner.Scan(&rec.Provider, &rec.ExternalID, &rec.UserID, &rec.Status, &rec.ProfileJSON, &lastSynced, &rec.CreatedAt, &rec.UpdatedAt); err != nil {
		return nil, err
	}
	if lastSynced.Valid {
		rec.LastSyncedAt = lastSynced.Time
	}
	return &rec, nil
}

func (d *DBStore) CreateUser(ctx context.Context, u *UserRecord) error {
	now := time.Now().UTC()
	if u.CreatedAt.IsZero() {
		u.CreatedAt = now
	}
	u.UpdatedAt = now
	if u.AuthSource == "" {
		u.AuthSource = "local"
	}
	_, err := d.db.ExecContext(ctx,
		fmt.Sprintf(`INSERT INTO users (id, username, email, password_hash, display_name, role, status, auth_source, apikey_id, external_id, avatar_url, agent_quota, created_at, updated_at)
			VALUES (%s, %s, %s, %s, %s, %s, %s, %s, %s, %s, %s, %s, %s, %s)`,
			d.ph(1), d.ph(2), d.ph(3), d.ph(4), d.ph(5), d.ph(6), d.ph(7), d.ph(8), d.ph(9), d.ph(10), d.ph(11), d.ph(12), d.ph(13), d.ph(14)),
		u.ID, u.Username, u.Email, u.PasswordHash, u.DisplayName, u.Role, u.Status, u.AuthSource, u.APIKeyID, u.ExternalID, u.AvatarURL, u.AgentQuota, u.CreatedAt, u.UpdatedAt)
	return err
}

func (d *DBStore) GetUser(ctx context.Context, id string) (*UserRecord, error) {
	row := d.db.QueryRowContext(ctx,
		fmt.Sprintf(`SELECT `+userColumns+` FROM users WHERE id = %s`, d.ph(1)), id)
	u, err := scanUser(row)
	if err != nil {
		return nil, scanErr(err)
	}
	return u, nil
}

func (d *DBStore) GetUserByLogin(ctx context.Context, usernameOrEmail string) (*UserRecord, error) {
	row := d.db.QueryRowContext(ctx,
		fmt.Sprintf(`SELECT `+userColumns+` FROM users WHERE username = %s OR email = %s LIMIT 1`, d.ph(1), d.ph(2)),
		usernameOrEmail, usernameOrEmail)
	u, err := scanUser(row)
	if err != nil {
		return nil, scanErr(err)
	}
	return u, nil
}

// GetUserByExternal looks up an app_user by (apikey_id, external_id).
// Returns ErrNotFound when nothing matches — used by the lazy-mint
// flow on api_key chat calls and by the explicit provisioning endpoint
// to make creation idempotent on re-entry.
func (d *DBStore) GetUserByExternal(ctx context.Context, apikeyID, externalID string) (*UserRecord, error) {
	if apikeyID == "" || externalID == "" {
		return nil, ErrNotFound
	}
	row := d.db.QueryRowContext(ctx,
		fmt.Sprintf(`SELECT `+userColumns+` FROM users WHERE apikey_id = %s AND external_id = %s LIMIT 1`,
			d.ph(1), d.ph(2)),
		apikeyID, externalID)
	u, err := scanUser(row)
	if err != nil {
		return nil, scanErr(err)
	}
	return u, nil
}

func (d *DBStore) GetExternalIdentity(ctx context.Context, provider, externalID string) (*ExternalIdentityRecord, error) {
	if provider == "" || externalID == "" {
		return nil, ErrNotFound
	}
	row := d.db.QueryRowContext(ctx,
		fmt.Sprintf(`SELECT `+externalIdentityColumns+` FROM external_identities WHERE provider = %s AND external_id = %s LIMIT 1`,
			d.ph(1), d.ph(2)),
		provider, externalID)
	rec, err := scanExternalIdentity(row)
	if err != nil {
		return nil, scanErr(err)
	}
	return rec, nil
}

func (d *DBStore) GetExternalIdentityByUser(ctx context.Context, provider, userID string) (*ExternalIdentityRecord, error) {
	if provider == "" || userID == "" {
		return nil, ErrNotFound
	}
	row := d.db.QueryRowContext(ctx,
		fmt.Sprintf(`SELECT `+externalIdentityColumns+` FROM external_identities WHERE provider = %s AND user_id = %s LIMIT 1`,
			d.ph(1), d.ph(2)),
		provider, userID)
	rec, err := scanExternalIdentity(row)
	if err != nil {
		return nil, scanErr(err)
	}
	return rec, nil
}

func (d *DBStore) UpsertExternalIdentity(ctx context.Context, rec *ExternalIdentityRecord) error {
	if rec == nil {
		return errors.New("store.UpsertExternalIdentity: record is required")
	}
	now := time.Now().UTC()
	if rec.CreatedAt.IsZero() {
		rec.CreatedAt = now
	}
	rec.UpdatedAt = now
	var lastSynced any
	if rec.LastSyncedAt.IsZero() {
		lastSynced = nil
	} else {
		lastSynced = rec.LastSyncedAt
	}
	if d.dialect == "postgres" {
		_, err := d.db.ExecContext(ctx,
			`INSERT INTO external_identities (provider, external_id, user_id, status, profile_json, last_synced_at, created_at, updated_at)
			 VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
			 ON CONFLICT (provider, external_id) DO UPDATE SET
				user_id = EXCLUDED.user_id,
				status = EXCLUDED.status,
				profile_json = EXCLUDED.profile_json,
				last_synced_at = EXCLUDED.last_synced_at,
				updated_at = EXCLUDED.updated_at`,
			rec.Provider, rec.ExternalID, rec.UserID, rec.Status, rec.ProfileJSON, lastSynced, rec.CreatedAt, rec.UpdatedAt)
		return err
	}
	_, err := d.db.ExecContext(ctx,
		`INSERT INTO external_identities (provider, external_id, user_id, status, profile_json, last_synced_at, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT(provider, external_id) DO UPDATE SET
			user_id = excluded.user_id,
			status = excluded.status,
			profile_json = excluded.profile_json,
			last_synced_at = excluded.last_synced_at,
			updated_at = excluded.updated_at`,
		rec.Provider, rec.ExternalID, rec.UserID, rec.Status, rec.ProfileJSON, lastSynced, rec.CreatedAt, rec.UpdatedAt)
	return err
}

func (d *DBStore) ListUsers(ctx context.Context) ([]UserRecord, error) {
	rows, err := d.db.QueryContext(ctx,
		`SELECT `+userColumns+` FROM users ORDER BY created_at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []UserRecord
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *u)
	}
	return out, rows.Err()
}

func (d *DBStore) ListUsersByIDs(ctx context.Context, ids []string) ([]UserRecord, error) {
	if len(ids) == 0 {
		return []UserRecord{}, nil
	}
	uniq := make([]string, 0, len(ids))
	seen := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		uniq = append(uniq, id)
	}
	if len(uniq) == 0 {
		return []UserRecord{}, nil
	}

	placeholders := make([]string, 0, len(uniq))
	args := make([]any, 0, len(uniq))
	for i, id := range uniq {
		placeholders = append(placeholders, d.ph(i+1))
		args = append(args, id)
	}
	rows, err := d.db.QueryContext(ctx,
		fmt.Sprintf(`SELECT `+userColumns+` FROM users WHERE id IN (%s) ORDER BY created_at DESC, id DESC`,
			strings.Join(placeholders, ", ")),
		args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]UserRecord, 0, len(uniq))
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *u)
	}
	return out, rows.Err()
}

func (d *DBStore) ListUsersPage(ctx context.Context, opts ListUsersOptions) ([]UserRecord, int, error) {
	paging := normalizePaging(PagingOptions{Limit: opts.Limit, Offset: opts.Offset}, 50)

	where := ""
	args := []any{}
	if !opts.IncludeAppUsers {
		where = fmt.Sprintf(" WHERE role <> %s", d.ph(1))
		args = append(args, "app_user")
	}
	if q := strings.TrimSpace(opts.Query); q != "" {
		clause := fmt.Sprintf("(LOWER(username) LIKE %s OR LOWER(email) LIKE %s OR LOWER(display_name) LIKE %s OR id = %s)",
			d.ph(len(args)+1), d.ph(len(args)+2), d.ph(len(args)+3), d.ph(len(args)+4))
		if where == "" {
			where = " WHERE " + clause
		} else {
			where += " AND " + clause
		}
		needle := "%" + strings.ToLower(q) + "%"
		args = append(args, needle, needle, needle, q)
	}

	return queryPage(ctx, d.db, d.ph,
		`SELECT `+userColumns+` FROM users`+where,
		`ORDER BY created_at DESC, id DESC`,
		args, paging, func(rows *sql.Rows) (UserRecord, error) {
			u, err := scanUser(rows)
			if err != nil {
				return UserRecord{}, err
			}
			return *u, nil
		})
}

func (d *DBStore) UpdateUser(ctx context.Context, u *UserRecord) error {
	u.UpdatedAt = time.Now().UTC()
	if u.AuthSource == "" {
		u.AuthSource = "local"
	}
	_, err := d.db.ExecContext(ctx,
		fmt.Sprintf(`UPDATE users SET username = %s, email = %s, password_hash = %s, display_name = %s,
			role = %s, status = %s, auth_source = %s, avatar_url = %s, agent_quota = %s, updated_at = %s WHERE id = %s`,
			d.ph(1), d.ph(2), d.ph(3), d.ph(4), d.ph(5), d.ph(6), d.ph(7), d.ph(8), d.ph(9), d.ph(10), d.ph(11)),
		u.Username, u.Email, u.PasswordHash, u.DisplayName, u.Role, u.Status, u.AuthSource, u.AvatarURL, u.AgentQuota, u.UpdatedAt, u.ID)
	return err
}

func (d *DBStore) DeleteUser(ctx context.Context, id string) error {
	tx, err := d.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// First, find every agent owned by this user — we'll cascade through
	// per-agent state (cron, agent_files, sessions, configs) before
	// dropping the agents themselves.
	rows, err := tx.QueryContext(ctx,
		fmt.Sprintf("SELECT id FROM agents WHERE user_id = %s", d.ph(1)), id)
	if err != nil {
		return err
	}
	var ownedAgents []string
	for rows.Next() {
		var aid string
		if err := rows.Scan(&aid); err != nil {
			rows.Close()
			return err
		}
		ownedAgents = append(ownedAgents, aid)
	}
	rows.Close()
	for _, aid := range ownedAgents {
		for _, t := range []string{"agent_files", "sessions", "session_messages", "session_events", "cron_jobs"} {
			if _, err := tx.ExecContext(ctx,
				fmt.Sprintf("DELETE FROM %s WHERE agent_id = %s", t, d.ph(1)), aid); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx,
			fmt.Sprintf("DELETE FROM apikey_agents WHERE agent_id = %s", d.ph(1)), aid); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx,
			fmt.Sprintf("DELETE FROM configs WHERE agent_id = %s", d.ph(1)), aid); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx,
			fmt.Sprintf("DELETE FROM agent_acl WHERE agent_id = %s", d.ph(1)), aid); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx,
			fmt.Sprintf("DELETE FROM agent_skill_packs WHERE agent_id = %s", d.ph(1)), aid); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx,
		fmt.Sprintf("DELETE FROM agents WHERE user_id = %s", d.ph(1)), id); err != nil {
		return err
	}
	// Per-user state that's not agent-scoped (agent_files is now agent-only).
	for _, t := range []string{"web_sessions", "apikeys", "sessions", "session_messages", "session_events"} {
		if _, err := tx.ExecContext(ctx,
			fmt.Sprintf("DELETE FROM %s WHERE user_id = %s", t, d.ph(1)), id); err != nil {
			return err
		}
	}
	// Drop every config row owned by this user — both their own
	// ('user_id=X, agent_id="') and any per-agent overrides they
	// authored on someone else's agent ('user_id=X, agent_id=Y').
	if _, err := tx.ExecContext(ctx,
		fmt.Sprintf("DELETE FROM configs WHERE user_id = %s", d.ph(1)), id); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx,
		fmt.Sprintf("DELETE FROM group_members WHERE user_id = %s", d.ph(1)), id); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx,
		fmt.Sprintf(`DELETE FROM agent_acl WHERE principal_type = %s AND principal_id = %s`, d.ph(1), d.ph(2)),
		AgentACLPrincipalUser, id); err != nil {
		return err
	}
	groupRows, err := tx.QueryContext(ctx,
		fmt.Sprintf(`SELECT id FROM groups WHERE user_id = %s`, d.ph(1)), id)
	if err != nil {
		return err
	}
	var ownedGroups []string
	for groupRows.Next() {
		var gid string
		if err := groupRows.Scan(&gid); err != nil {
			groupRows.Close()
			return err
		}
		ownedGroups = append(ownedGroups, gid)
	}
	groupRows.Close()
	for _, gid := range ownedGroups {
		if _, err := tx.ExecContext(ctx,
			fmt.Sprintf(`DELETE FROM group_members WHERE group_id = %s`, d.ph(1)), gid); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx,
			fmt.Sprintf(`DELETE FROM agent_acl WHERE principal_type = %s AND principal_id = %s`, d.ph(1), d.ph(2)),
			AgentACLPrincipalGroup, gid); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx,
		fmt.Sprintf(`DELETE FROM groups WHERE user_id = %s`, d.ph(1)), id); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx,
		`DELETE FROM apikey_agents WHERE apikey_id NOT IN (SELECT id FROM apikeys)`); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx,
		fmt.Sprintf("DELETE FROM users WHERE id = %s", d.ph(1)), id); err != nil {
		return err
	}
	return tx.Commit()
}

func (d *DBStore) CountUsers(ctx context.Context) (int, error) {
	var n int
	err := d.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM users`).Scan(&n)
	return n, err
}

// --- Web sessions ---

func (d *DBStore) CreateWebSession(ctx context.Context, s *WebSessionRecord) error {
	if s.CreatedAt.IsZero() {
		s.CreatedAt = time.Now().UTC()
	}
	_, err := d.db.ExecContext(ctx,
		fmt.Sprintf(`INSERT INTO web_sessions (sid, user_id, created_at, expires_at) VALUES (%s, %s, %s, %s)`,
			d.ph(1), d.ph(2), d.ph(3), d.ph(4)),
		s.SID, s.UserID, s.CreatedAt, s.ExpiresAt)
	return err
}

func (d *DBStore) GetWebSession(ctx context.Context, sid string) (*WebSessionRecord, error) {
	row := d.db.QueryRowContext(ctx,
		fmt.Sprintf(`SELECT sid, user_id, created_at, expires_at FROM web_sessions WHERE sid = %s`, d.ph(1)), sid)
	var s WebSessionRecord
	if err := row.Scan(&s.SID, &s.UserID, &s.CreatedAt, &s.ExpiresAt); err != nil {
		return nil, scanErr(err)
	}
	return &s, nil
}

func (d *DBStore) DeleteWebSession(ctx context.Context, sid string) error {
	_, err := d.db.ExecContext(ctx,
		fmt.Sprintf(`DELETE FROM web_sessions WHERE sid = %s`, d.ph(1)), sid)
	return err
}

func (d *DBStore) DeleteExpiredWebSessions(ctx context.Context, before time.Time) error {
	_, err := d.db.ExecContext(ctx,
		fmt.Sprintf(`DELETE FROM web_sessions WHERE expires_at < %s`, d.ph(1)), before)
	return err
}

// --- API keys ---

func (d *DBStore) ListAPIKeys(ctx context.Context, userID string) ([]APIKeyRecord, error) {
	rows, err := d.db.QueryContext(ctx,
		fmt.Sprintf(`SELECT id, user_id, name, key_hash, key_prefix, type, created_at FROM apikeys WHERE user_id = %s ORDER BY created_at`, d.ph(1)),
		userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []APIKeyRecord
	for rows.Next() {
		var ak APIKeyRecord
		if err := rows.Scan(&ak.ID, &ak.UserID, &ak.Name, &ak.KeyHash, &ak.KeyPrefix, &ak.Type, &ak.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, ak)
	}
	return out, rows.Err()
}

func (d *DBStore) GetAPIKey(ctx context.Context, id string) (*APIKeyRecord, error) {
	row := d.db.QueryRowContext(ctx,
		fmt.Sprintf(`SELECT id, user_id, name, key_hash, key_prefix, type, created_at FROM apikeys WHERE id = %s`, d.ph(1)), id)
	var ak APIKeyRecord
	if err := row.Scan(&ak.ID, &ak.UserID, &ak.Name, &ak.KeyHash, &ak.KeyPrefix, &ak.Type, &ak.CreatedAt); err != nil {
		return nil, scanErr(err)
	}
	return &ak, nil
}

func (d *DBStore) CreateAPIKey(ctx context.Context, ak *APIKeyRecord) error {
	if ak.CreatedAt.IsZero() {
		ak.CreatedAt = time.Now().UTC()
	}
	if ak.Type == "" {
		ak.Type = "agent"
	}
	_, err := d.db.ExecContext(ctx,
		fmt.Sprintf(`INSERT INTO apikeys (id, user_id, name, key_hash, key_prefix, type, created_at) VALUES (%s, %s, %s, %s, %s, %s, %s)`,
			d.ph(1), d.ph(2), d.ph(3), d.ph(4), d.ph(5), d.ph(6), d.ph(7)),
		ak.ID, ak.UserID, ak.Name, ak.KeyHash, ak.KeyPrefix, ak.Type, ak.CreatedAt)
	return err
}

func (d *DBStore) DeleteAPIKey(ctx context.Context, id string) error {
	tx, err := d.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx,
		fmt.Sprintf(`DELETE FROM apikey_agents WHERE apikey_id = %s`, d.ph(1)), id); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx,
		fmt.Sprintf(`DELETE FROM apikeys WHERE id = %s`, d.ph(1)), id); err != nil {
		return err
	}
	return tx.Commit()
}

func (d *DBStore) RotateAPIKey(ctx context.Context, id, keyHash, keyPrefix string) error {
	_, err := d.db.ExecContext(ctx,
		fmt.Sprintf(`UPDATE apikeys SET key_hash = %s, key_prefix = %s WHERE id = %s`,
			d.ph(1), d.ph(2), d.ph(3)),
		keyHash, keyPrefix, id)
	return err
}

func (d *DBStore) LookupAPIKeyByHash(ctx context.Context, keyHash string) (*APIKeyRecord, error) {
	row := d.db.QueryRowContext(ctx,
		fmt.Sprintf(`SELECT id, user_id, name, key_hash, key_prefix, type, created_at FROM apikeys WHERE key_hash = %s`, d.ph(1)),
		keyHash)
	var ak APIKeyRecord
	if err := row.Scan(&ak.ID, &ak.UserID, &ak.Name, &ak.KeyHash, &ak.KeyPrefix, &ak.Type, &ak.CreatedAt); err != nil {
		return nil, scanErr(err)
	}
	return &ak, nil
}

// --- API key ↔ agent permissions ---

func (d *DBStore) SetAPIKeyAgents(ctx context.Context, apikeyID string, agentIDs []string) error {
	tx, err := d.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx,
		fmt.Sprintf(`DELETE FROM apikey_agents WHERE apikey_id = %s`, d.ph(1)), apikeyID); err != nil {
		return err
	}
	for _, aid := range agentIDs {
		if _, err := tx.ExecContext(ctx,
			fmt.Sprintf(`INSERT INTO apikey_agents (apikey_id, agent_id) VALUES (%s, %s)`, d.ph(1), d.ph(2)),
			apikeyID, aid); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (d *DBStore) ListAPIKeyAgents(ctx context.Context, apikeyID string) ([]string, error) {
	rows, err := d.db.QueryContext(ctx,
		fmt.Sprintf(`SELECT agent_id FROM apikey_agents WHERE apikey_id = %s ORDER BY agent_id`, d.ph(1)),
		apikeyID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var aid string
		if err := rows.Scan(&aid); err != nil {
			return nil, err
		}
		out = append(out, aid)
	}
	return out, rows.Err()
}

func (d *DBStore) APIKeyCanAccessAgent(ctx context.Context, apikeyID, agentID string) (bool, error) {
	var n int
	err := d.db.QueryRowContext(ctx,
		fmt.Sprintf(`SELECT COUNT(*) FROM apikey_agents WHERE apikey_id = %s AND agent_id = %s`, d.ph(1), d.ph(2)),
		apikeyID, agentID).Scan(&n)
	return n > 0, err
}

// --- Groups ---

func normalizeGroupRecord(g *GroupRecord) {
	if g.Scope == "" {
		g.Scope = GroupScopeUser
	}
}

func normalizeGroupScopeFilter(scope string) string {
	switch strings.TrimSpace(scope) {
	case "", "all":
		return "all"
	case GroupScopeUser:
		return GroupScopeUser
	case GroupScopeSystem:
		return GroupScopeSystem
	default:
		return ""
	}
}

func (d *DBStore) buildVisibleGroupsWhere(groupAlias, ownerUserID, scope, query string, startArg int) (string, []any) {
	args := make([]any, 0, 5)
	if strings.TrimSpace(groupAlias) == "" {
		groupAlias = "groups"
	}
	where := fmt.Sprintf(`((%s.scope = %s AND %s.user_id = %s) OR %s.scope = %s)`,
		groupAlias, d.ph(startArg), groupAlias, d.ph(startArg+1), groupAlias, d.ph(startArg+2))
	args = append(args, GroupScopeUser, ownerUserID, GroupScopeSystem)

	switch normalizeGroupScopeFilter(scope) {
	case GroupScopeUser:
		where += fmt.Sprintf(` AND %s.scope = %s`, groupAlias, d.ph(startArg+len(args)))
		args = append(args, GroupScopeUser)
	case GroupScopeSystem:
		where += fmt.Sprintf(` AND %s.scope = %s`, groupAlias, d.ph(startArg+len(args)))
		args = append(args, GroupScopeSystem)
	}

	if q := strings.TrimSpace(query); q != "" {
		needle := "%" + strings.ToLower(q) + "%"
		where += fmt.Sprintf(` AND (LOWER(%s.name) LIKE %s OR %s.id = %s)`,
			groupAlias, d.ph(startArg+len(args)), groupAlias, d.ph(startArg+len(args)+1))
		args = append(args, needle, q)
	}
	return where, args
}

func (d *DBStore) ListGroupsPage(ctx context.Context, ownerUserID string, query GroupListQuery) ([]GroupListItem, int, error) {
	paging := normalizePaging(PagingOptions{Limit: query.Limit, Offset: query.Offset}, 20)
	where, args := d.buildVisibleGroupsWhere("g", ownerUserID, query.Scope, query.Query, 1)
	baseSQL := `SELECT g.id, g.scope, g.user_id, g.name, COUNT(gm.user_id) AS member_count, g.created_at, g.updated_at
		FROM groups g
		LEFT JOIN group_members gm ON gm.group_id = g.id
		WHERE ` + where + `
		GROUP BY g.id, g.scope, g.user_id, g.name, g.created_at, g.updated_at`
	return queryPage(ctx, d.db, d.ph, baseSQL, `ORDER BY g.scope ASC, g.created_at DESC, g.id DESC`, args, paging, func(rows *sql.Rows) (GroupListItem, error) {
		var item GroupListItem
		if err := rows.Scan(&item.ID, &item.Scope, &item.UserID, &item.Name, &item.MemberCount, &item.CreatedAt, &item.UpdatedAt); err != nil {
			return GroupListItem{}, err
		}
		if item.Scope == "" {
			item.Scope = GroupScopeUser
		}
		return item, nil
	})
}

func (d *DBStore) SearchGroupOptions(ctx context.Context, ownerUserID string, query GroupOptionsQuery) ([]GroupOptionRecord, error) {
	limit := query.Limit
	if limit <= 0 {
		limit = 20
	}
	if limit > 100 {
		limit = 100
	}
	where, args := d.buildVisibleGroupsWhere("g", ownerUserID, query.Scope, query.Query, 1)
	args = append(args, limit)
	rows, err := d.db.QueryContext(ctx,
		fmt.Sprintf(`SELECT g.id, g.scope, g.name, COUNT(gm.user_id) AS member_count
			FROM groups g
			LEFT JOIN group_members gm ON gm.group_id = g.id
			WHERE %s
			GROUP BY g.id, g.scope, g.name
			ORDER BY g.scope ASC, g.name ASC, g.id ASC
			LIMIT %s`, where, d.ph(len(args))),
		args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]GroupOptionRecord, 0, limit)
	for rows.Next() {
		var item GroupOptionRecord
		if err := rows.Scan(&item.ID, &item.Scope, &item.Name, &item.MemberCount); err != nil {
			return nil, err
		}
		if item.Scope == "" {
			item.Scope = GroupScopeUser
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (d *DBStore) GetGroup(ctx context.Context, groupID string) (*GroupRecord, error) {
	row := d.db.QueryRowContext(ctx,
		fmt.Sprintf(`SELECT id, scope, user_id, name, created_at, updated_at FROM groups WHERE id = %s`, d.ph(1)),
		groupID)
	var g GroupRecord
	if err := row.Scan(&g.ID, &g.Scope, &g.UserID, &g.Name, &g.CreatedAt, &g.UpdatedAt); err != nil {
		return nil, scanErr(err)
	}
	normalizeGroupRecord(&g)
	return &g, nil
}

func (d *DBStore) GetGroupDetail(ctx context.Context, ownerUserID, groupID string) (*GroupDetailRecord, error) {
	row := d.db.QueryRowContext(ctx,
		fmt.Sprintf(`SELECT g.id, g.scope, g.user_id, g.name, COUNT(gm.user_id) AS member_count, g.created_at, g.updated_at
			FROM groups g
			LEFT JOIN group_members gm ON gm.group_id = g.id
			WHERE g.id = %s AND ((g.scope = %s AND g.user_id = %s) OR g.scope = %s)
			GROUP BY g.id, g.scope, g.user_id, g.name, g.created_at, g.updated_at`,
			d.ph(1), d.ph(2), d.ph(3), d.ph(4)),
		groupID, GroupScopeUser, ownerUserID, GroupScopeSystem)
	var detail GroupDetailRecord
	if err := row.Scan(&detail.ID, &detail.Scope, &detail.UserID, &detail.Name, &detail.MemberCount, &detail.CreatedAt, &detail.UpdatedAt); err != nil {
		return nil, scanErr(err)
	}
	if detail.Scope == "" {
		detail.Scope = GroupScopeUser
	}
	members, err := d.ListGroupMembers(ctx, groupID)
	if err != nil {
		return nil, err
	}
	detail.Members = make([]string, 0, len(members))
	for _, member := range members {
		detail.Members = append(detail.Members, member.UserID)
	}
	return &detail, nil
}

func (d *DBStore) SaveGroup(ctx context.Context, g *GroupRecord) error {
	if g.ID == "" {
		return errors.New("store: group.id is required")
	}
	normalizeGroupRecord(g)
	if g.Scope != GroupScopeUser && g.Scope != GroupScopeSystem {
		return errors.New("store: group.scope must be user or system")
	}
	if g.Scope == GroupScopeUser && g.UserID == "" {
		return errors.New("store: group.user_id is required")
	}
	if g.Scope == GroupScopeSystem {
		g.UserID = ""
	}
	now := time.Now().UTC()
	if g.CreatedAt.IsZero() {
		g.CreatedAt = now
	}
	g.UpdatedAt = now
	if d.dialect == "postgres" {
		_, err := d.db.ExecContext(ctx,
			`INSERT INTO groups (id, scope, user_id, name, created_at, updated_at)
				VALUES ($1, $2, $3, $4, $5, $6)
				ON CONFLICT (id) DO UPDATE
				SET scope=$2, user_id=$3, name=$4, updated_at=$6`,
			g.ID, g.Scope, g.UserID, g.Name, g.CreatedAt, g.UpdatedAt)
		return err
	}
	_, err := d.db.ExecContext(ctx,
		`INSERT INTO groups (id, scope, user_id, name, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, ?)
			ON CONFLICT (id) DO UPDATE SET
			  scope=excluded.scope, user_id=excluded.user_id,
			  name=excluded.name, updated_at=excluded.updated_at`,
		g.ID, g.Scope, g.UserID, g.Name, g.CreatedAt, g.UpdatedAt)
	return err
}

func (d *DBStore) DeleteGroup(ctx context.Context, groupID string) error {
	tx, err := d.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx,
		fmt.Sprintf(`DELETE FROM group_members WHERE group_id = %s`, d.ph(1)), groupID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx,
		fmt.Sprintf(`DELETE FROM agent_acl WHERE principal_type = %s AND principal_id = %s`, d.ph(1), d.ph(2)),
		AgentACLPrincipalGroup, groupID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx,
		fmt.Sprintf(`DELETE FROM groups WHERE id = %s`, d.ph(1)), groupID); err != nil {
		return err
	}
	return tx.Commit()
}

func (d *DBStore) ListGroupMembers(ctx context.Context, groupID string) ([]GroupMemberRecord, error) {
	rows, err := d.db.QueryContext(ctx,
		fmt.Sprintf(`SELECT group_id, user_id, role FROM group_members WHERE group_id = %s ORDER BY user_id`, d.ph(1)),
		groupID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []GroupMemberRecord
	for rows.Next() {
		var m GroupMemberRecord
		if err := rows.Scan(&m.GroupID, &m.UserID, &m.Role); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func (d *DBStore) SetGroupMembers(ctx context.Context, groupID string, members []GroupMemberRecord) error {
	tx, err := d.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx,
		fmt.Sprintf(`DELETE FROM group_members WHERE group_id = %s`, d.ph(1)), groupID); err != nil {
		return err
	}
	for _, m := range members {
		if m.UserID == "" {
			return errors.New("store: group member user_id is required")
		}
		role := strings.TrimSpace(m.Role)
		if role == "" {
			role = "member"
		}
		if _, err := tx.ExecContext(ctx,
			fmt.Sprintf(`INSERT INTO group_members (group_id, user_id, role) VALUES (%s, %s, %s)`,
				d.ph(1), d.ph(2), d.ph(3)),
			groupID, m.UserID, role); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (d *DBStore) UserInGroup(ctx context.Context, groupID, userID string) (bool, error) {
	var n int
	err := d.db.QueryRowContext(ctx,
		fmt.Sprintf(`SELECT COUNT(*) FROM group_members WHERE group_id = %s AND user_id = %s`, d.ph(1), d.ph(2)),
		groupID, userID).Scan(&n)
	return n > 0, err
}

// --- Agent ACL ---

func (d *DBStore) ListAgentACL(ctx context.Context, agentID string) ([]AgentACLRecord, error) {
	rows, err := d.db.QueryContext(ctx,
		fmt.Sprintf(`SELECT agent_id, principal_type, principal_id, permission, created_by_user_id, created_at
			FROM agent_acl WHERE agent_id = %s ORDER BY principal_type, principal_id, permission`, d.ph(1)),
		agentID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AgentACLRecord
	for rows.Next() {
		var rec AgentACLRecord
		if err := rows.Scan(&rec.AgentID, &rec.PrincipalType, &rec.PrincipalID, &rec.Permission, &rec.CreatedByUserID, &rec.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, rec)
	}
	return out, rows.Err()
}

func (d *DBStore) ReplaceAgentACL(ctx context.Context, agentID string, entries []AgentACLRecord) error {
	tx, err := d.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx,
		fmt.Sprintf(`DELETE FROM agent_acl WHERE agent_id = %s`, d.ph(1)), agentID); err != nil {
		return err
	}
	for _, rec := range entries {
		if rec.PrincipalType == "" || rec.PrincipalID == "" {
			return errors.New("store: agent ACL principal is required")
		}
		perm := strings.TrimSpace(rec.Permission)
		if perm == "" {
			perm = AgentACLPermissionChat
		}
		createdAt := rec.CreatedAt
		if createdAt.IsZero() {
			createdAt = time.Now().UTC()
		}
		if _, err := tx.ExecContext(ctx,
			fmt.Sprintf(`INSERT INTO agent_acl (agent_id, principal_type, principal_id, permission, created_by_user_id, created_at)
				VALUES (%s, %s, %s, %s, %s, %s)`,
				d.ph(1), d.ph(2), d.ph(3), d.ph(4), d.ph(5), d.ph(6)),
			agentID, rec.PrincipalType, rec.PrincipalID, perm, rec.CreatedByUserID, createdAt); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (d *DBStore) UserCanAccessAgentACL(ctx context.Context, agentID, userID string) (bool, error) {
	var direct int
	err := d.db.QueryRowContext(ctx,
		fmt.Sprintf(`SELECT COUNT(*) FROM agent_acl
			WHERE agent_id = %s AND principal_type = %s AND principal_id = %s AND permission = %s`,
			d.ph(1), d.ph(2), d.ph(3), d.ph(4)),
		agentID, AgentACLPrincipalUser, userID, AgentACLPermissionChat).Scan(&direct)
	if err != nil {
		return false, err
	}
	if direct > 0 {
		return true, nil
	}
	var viaGroup int
	err = d.db.QueryRowContext(ctx,
		fmt.Sprintf(`SELECT COUNT(*)
			FROM agent_acl acl
			JOIN group_members gm ON gm.group_id = acl.principal_id
			WHERE acl.agent_id = %s
			  AND acl.principal_type = %s
			  AND acl.permission = %s
			  AND gm.user_id = %s`,
			d.ph(1), d.ph(2), d.ph(3), d.ph(4)),
		agentID, AgentACLPrincipalGroup, AgentACLPermissionChat, userID).Scan(&viaGroup)
	if err != nil {
		return false, err
	}
	return viaGroup > 0, nil
}

// --- Agent skill packs ---

// ListAgentSkillPacks returns the extra pack ids an agent selected, in
// selection order (position ascending). The reserved "global" pack is
// never stored, so an empty slice means "global only".
func (d *DBStore) ListAgentSkillPacks(ctx context.Context, agentID string) ([]string, error) {
	rows, err := d.db.QueryContext(ctx,
		fmt.Sprintf(`SELECT pack_id FROM agent_skill_packs WHERE agent_id = %s ORDER BY position, pack_id`, d.ph(1)),
		agentID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var pid string
		if err := rows.Scan(&pid); err != nil {
			return nil, err
		}
		out = append(out, pid)
	}
	return out, rows.Err()
}

// ReplaceAgentSkillPacks sets an agent's extra pack selection atomically.
// packIDs is authoritative and ordered; passing an empty slice clears the
// selection (agent falls back to global only). Callers must strip the
// reserved "global" id before calling — it is never persisted here.
func (d *DBStore) ReplaceAgentSkillPacks(ctx context.Context, agentID string, packIDs []string) error {
	tx, err := d.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx,
		fmt.Sprintf(`DELETE FROM agent_skill_packs WHERE agent_id = %s`, d.ph(1)), agentID); err != nil {
		return err
	}
	for i, pid := range packIDs {
		pid = strings.TrimSpace(pid)
		if pid == "" || pid == "global" {
			continue
		}
		if _, err := tx.ExecContext(ctx,
			fmt.Sprintf(`INSERT INTO agent_skill_packs (agent_id, pack_id, position) VALUES (%s, %s, %s)`,
				d.ph(1), d.ph(2), d.ph(3)),
			agentID, pid, i); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// AgentsUsingSkillPack returns the ids of agents whose selection includes
// packID. Powers the admin delete-impact check before removing a pack.
func (d *DBStore) AgentsUsingSkillPack(ctx context.Context, packID string) ([]string, error) {
	rows, err := d.db.QueryContext(ctx,
		fmt.Sprintf(`SELECT agent_id FROM agent_skill_packs WHERE pack_id = %s ORDER BY agent_id`, d.ph(1)),
		packID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var aid string
		if err := rows.Scan(&aid); err != nil {
			return nil, err
		}
		out = append(out, aid)
	}
	return out, rows.Err()
}

// --- Agents ---

const agentSelectCols = `id, user_id, name, config, visibility, is_public, source_type, source_id, created_at, updated_at`

func (d *DBStore) ListAgents(ctx context.Context, ownerUserID string) ([]AgentRecord, error) {
	rows, err := d.db.QueryContext(ctx,
		fmt.Sprintf(`SELECT `+agentSelectCols+` FROM agents WHERE user_id = %s ORDER BY created_at`, d.ph(1)),
		ownerUserID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanAgents(rows)
}

func normalizeSharedAgentsQuery(q SharedAgentsQuery) SharedAgentsQuery {
	if q.Limit <= 0 {
		q.Limit = 20
	}
	if q.Limit > 100 {
		q.Limit = 100
	}
	if q.Offset < 0 {
		q.Offset = 0
	}
	return q
}

func (d *DBStore) ListPublicSharedAgents(ctx context.Context, query SharedAgentsQuery) ([]AgentRecord, bool, error) {
	query = normalizeSharedAgentsQuery(query)
	rows, err := d.db.QueryContext(ctx,
		fmt.Sprintf(`SELECT `+agentSelectCols+` FROM agents
			WHERE visibility = %s AND user_id <> %s
			ORDER BY updated_at DESC, id DESC
			LIMIT %s OFFSET %s`,
			d.ph(1), d.ph(2), d.ph(3), d.ph(4)),
		AgentVisibilityPublic, query.UserID, query.Limit+1, query.Offset)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	agents, err := scanAgents(rows)
	if err != nil {
		return nil, false, err
	}
	hasMore := len(agents) > query.Limit
	if hasMore {
		agents = agents[:query.Limit]
	}
	return agents, hasMore, nil
}

func (d *DBStore) ListRestrictedSharedAgents(ctx context.Context, query SharedAgentsQuery) ([]AgentRecord, bool, error) {
	query = normalizeSharedAgentsQuery(query)
	rows, err := d.db.QueryContext(ctx,
		fmt.Sprintf(`WITH shared_ids AS (
				SELECT agent_id
				FROM agent_acl
				WHERE principal_type = %s
				  AND principal_id = %s
				  AND permission = %s
				UNION ALL
				SELECT acl.agent_id
				FROM group_members gm
				JOIN agent_acl acl
				  ON acl.principal_type = %s
				 AND acl.principal_id = gm.group_id
				 AND acl.permission = %s
				WHERE gm.user_id = %s
			),
			dedup AS (
				SELECT DISTINCT agent_id FROM shared_ids
			)
			SELECT `+agentSelectCols+`
			FROM dedup d
			JOIN agents a ON a.id = d.agent_id
			WHERE a.visibility = %s AND a.user_id <> %s
			ORDER BY a.updated_at DESC, a.id DESC
			LIMIT %s OFFSET %s`,
			d.ph(1), d.ph(2), d.ph(3), d.ph(4), d.ph(5), d.ph(6), d.ph(7), d.ph(8), d.ph(9), d.ph(10)),
		AgentACLPrincipalUser, query.UserID, AgentACLPermissionChat,
		AgentACLPrincipalGroup, AgentACLPermissionChat, query.UserID,
		AgentVisibilityRestricted, query.UserID, query.Limit+1, query.Offset)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	agents, err := scanAgents(rows)
	if err != nil {
		return nil, false, err
	}
	hasMore := len(agents) > query.Limit
	if hasMore {
		agents = agents[:query.Limit]
	}
	return agents, hasMore, nil
}

func (d *DBStore) GetAgent(ctx context.Context, agentID string) (*AgentRecord, error) {
	row := d.db.QueryRowContext(ctx,
		fmt.Sprintf(`SELECT `+agentSelectCols+` FROM agents WHERE id = %s`, d.ph(1)), agentID)
	var ag AgentRecord
	var cfgStr string
	if err := row.Scan(&ag.ID, &ag.UserID, &ag.Name, &cfgStr, &ag.Visibility, &ag.IsPublic, &ag.SourceType, &ag.SourceID, &ag.CreatedAt, &ag.UpdatedAt); err != nil {
		return nil, scanErr(err)
	}
	normalizeAgentRecord(&ag)
	json.Unmarshal([]byte(cfgStr), &ag.Config)
	return &ag, nil
}

func (d *DBStore) SaveAgent(ctx context.Context, agent *AgentRecord) error {
	if agent.ID == "" {
		return errors.New("store: agent.id is required")
	}
	if agent.UserID == "" {
		return errors.New("store: agent.user_id is required")
	}
	normalizeAgentRecord(agent)
	cfgData, _ := json.Marshal(agent.Config)
	now := time.Now().UTC()
	if agent.CreatedAt.IsZero() {
		agent.CreatedAt = now
	}
	agent.UpdatedAt = now
	if d.dialect == "postgres" {
		_, err := d.db.ExecContext(ctx,
			`INSERT INTO agents (id, user_id, name, config, visibility, is_public, source_type, source_id, created_at, updated_at)
				VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
				ON CONFLICT (id) DO UPDATE
				SET user_id=$2, name=$3, config=$4, visibility=$5, is_public=$6, source_type=$7, source_id=$8, updated_at=$10`,
			agent.ID, agent.UserID, agent.Name, string(cfgData), agent.Visibility, agent.IsPublic, agent.SourceType, agent.SourceID, agent.CreatedAt, agent.UpdatedAt)
		return err
	}
	_, err := d.db.ExecContext(ctx,
		`INSERT INTO agents (id, user_id, name, config, visibility, is_public, source_type, source_id, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT (id) DO UPDATE SET
			  user_id=excluded.user_id, name=excluded.name,
			  config=excluded.config, visibility=excluded.visibility, is_public=excluded.is_public,
			  source_type=excluded.source_type, source_id=excluded.source_id,
			  updated_at=excluded.updated_at`,
		agent.ID, agent.UserID, agent.Name, string(cfgData), agent.Visibility, agent.IsPublic, agent.SourceType, agent.SourceID, agent.CreatedAt, agent.UpdatedAt)
	return err
}

func (d *DBStore) DeleteAgent(ctx context.Context, agentID string) error {
	tx, err := d.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, t := range []string{"agent_files", "sessions", "session_messages", "session_events", "cron_jobs", "workspace_fs_usage_session"} {
		if _, err := tx.ExecContext(ctx,
			fmt.Sprintf(`DELETE FROM %s WHERE agent_id = %s`, t, d.ph(1)), agentID); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx,
		fmt.Sprintf(`DELETE FROM apikey_agents WHERE agent_id = %s`, d.ph(1)), agentID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx,
		fmt.Sprintf(`DELETE FROM agent_acl WHERE agent_id = %s`, d.ph(1)), agentID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx,
		fmt.Sprintf(`DELETE FROM agent_skill_packs WHERE agent_id = %s`, d.ph(1)), agentID); err != nil {
		return err
	}
	// Drop every config row pointing at this agent — owner's official
	// rows (user_id='', agent_id=X), agent owner's per-agent overrides
	// (user_id=owner, agent_id=X), and any non-owner per-agent
	// overrides (user_id=other, agent_id=X).
	if _, err := tx.ExecContext(ctx,
		fmt.Sprintf(`DELETE FROM configs WHERE agent_id = %s`, d.ph(1)), agentID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx,
		fmt.Sprintf(`DELETE FROM agents WHERE id = %s`, d.ph(1)), agentID); err != nil {
		return err
	}
	return tx.Commit()
}

func (d *DBStore) ListAllAgents(ctx context.Context) ([]AgentRecord, error) {
	rows, err := d.db.QueryContext(ctx,
		`SELECT `+agentSelectCols+` FROM agents ORDER BY user_id, created_at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanAgents(rows)
}

func scanAgents(rows *sql.Rows) ([]AgentRecord, error) {
	var out []AgentRecord
	for rows.Next() {
		var ag AgentRecord
		var cfgStr string
		if err := rows.Scan(&ag.ID, &ag.UserID, &ag.Name, &cfgStr, &ag.Visibility, &ag.IsPublic, &ag.SourceType, &ag.SourceID, &ag.CreatedAt, &ag.UpdatedAt); err != nil {
			return nil, err
		}
		normalizeAgentRecord(&ag)
		json.Unmarshal([]byte(cfgStr), &ag.Config)
		out = append(out, ag)
	}
	return out, rows.Err()
}

// --- Sessions ---

func (d *DBStore) GetSession(ctx context.Context, userID, agentID, sessionKey string) (*SessionRecord, error) {
	row := d.db.QueryRowContext(ctx,
		fmt.Sprintf(`SELECT messages, channel, account_id, chat_id, project_id, updated_at FROM sessions WHERE user_id = %s AND agent_id = %s AND session_key = %s`,
			d.ph(1), d.ph(2), d.ph(3)),
		userID, agentID, sessionKey)
	var msgsStr string
	var rec SessionRecord
	if err := row.Scan(&msgsStr, &rec.Channel, &rec.AccountID, &rec.ChatID, &rec.ProjectID, &rec.UpdatedAt); err != nil {
		return nil, scanErr(err)
	}
	json.Unmarshal([]byte(msgsStr), &rec.Messages)
	return &rec, nil
}

// SaveSession upserts the session row. Channel / AccountID / ChatID /
// ProjectID are written on INSERT only; the ON CONFLICT branch
// deliberately preserves the existing values so a callback that didn't
// know the triple (e.g. compaction calling ReplaceMessages) can't
// accidentally clear it.
func (d *DBStore) SaveSession(ctx context.Context, userID, agentID, sessionKey string, session *SessionRecord) error {
	if userID == "" {
		return errors.New("store: SaveSession requires user_id")
	}
	msgsData, _ := json.Marshal(session.Messages)
	now := time.Now().UTC()
	count := len(session.Messages)
	// Per-turn chatter (= the actual conversation participant) is plumbed
	// via ctx so this signature stays backward compatible. Empty when no
	// upstream caller tagged ctx — readers fall back to user_id.
	chatterID := ChatterUserIDFromContext(ctx)
	if d.dialect == "postgres" {
		_, err := d.db.ExecContext(ctx,
			`INSERT INTO sessions (user_id, agent_id, session_key, channel, account_id, chat_id, project_id, messages, message_count, updated_at, chatter_user_id)
				VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
				ON CONFLICT (user_id, agent_id, session_key) DO UPDATE
				SET messages=$8, message_count=$9, updated_at=$10,
				    chatter_user_id = CASE WHEN $11 <> '' THEN $11 ELSE sessions.chatter_user_id END`,
			userID, agentID, sessionKey, session.Channel, session.AccountID, session.ChatID, session.ProjectID,
			string(msgsData), count, now, chatterID)
		return err
	}
	_, err := d.db.ExecContext(ctx,
		`INSERT INTO sessions (user_id, agent_id, session_key, channel, account_id, chat_id, project_id, messages, message_count, updated_at, chatter_user_id)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT (user_id, agent_id, session_key) DO UPDATE SET
			  messages=excluded.messages, message_count=excluded.message_count, updated_at=excluded.updated_at,
			  chatter_user_id = CASE WHEN excluded.chatter_user_id <> '' THEN excluded.chatter_user_id ELSE sessions.chatter_user_id END`,
		userID, agentID, sessionKey, session.Channel, session.AccountID, session.ChatID, session.ProjectID,
		string(msgsData), count, now, chatterID)
	return err
}

func (d *DBStore) ListSessions(ctx context.Context, userID, agentID string) ([]SessionMeta, error) {
	rows, err := d.db.QueryContext(ctx,
		fmt.Sprintf(`SELECT session_key, channel, account_id, chat_id, project_id, title, message_count, updated_at FROM sessions
			WHERE user_id = %s AND agent_id = %s ORDER BY updated_at DESC`, d.ph(1), d.ph(2)),
		userID, agentID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var metas []SessionMeta
	for rows.Next() {
		var m SessionMeta
		if err := rows.Scan(&m.Key, &m.Channel, &m.AccountID, &m.ChatID, &m.ProjectID, &m.Title, &m.MessageCount, &m.UpdatedAt); err != nil {
			return nil, err
		}
		metas = append(metas, m)
	}
	return metas, rows.Err()
}

// ListSessionOwnerPairs enumerates every distinct (user_id, agent_id)
// tuple in the sessions table. The admin Chats page calls this to find
// all conversation owners (chatters/binders) across all agents — the
// per-(owner, agent) ListSessions would miss sessions where a non-owner
// user chats with a public agent or binds an IM bot to it, because
// those rows live under the chatter's user_id, not the agent owner's.
func (d *DBStore) ListSessionOwnerPairs(ctx context.Context) ([]SessionOwnerPair, error) {
	rows, err := d.db.QueryContext(ctx,
		`SELECT DISTINCT user_id, agent_id FROM sessions
			WHERE user_id <> '' AND agent_id <> ''`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var pairs []SessionOwnerPair
	for rows.Next() {
		var p SessionOwnerPair
		if err := rows.Scan(&p.UserID, &p.AgentID); err != nil {
			return nil, err
		}
		pairs = append(pairs, p)
	}
	return pairs, rows.Err()
}

func (d *DBStore) ListAdminChatSessionsPage(ctx context.Context, opts PagingOptions) ([]AdminChatSessionRecord, int, error) {
	paging := normalizePaging(opts, 50)
	baseSQL := `SELECT
		s.session_key, s.channel, s.account_id, s.chat_id, s.project_id, s.title, s.message_count, s.updated_at,
		s.user_id, s.agent_id, a.name,
		COALESCE(u.external_id, ''), COALESCE(u.username, ''), COALESCE(u.display_name, ''), COALESCE(u.email, ''),
		COALESCE(s.chatter_user_id, ''), COALESCE(cu.external_id, ''), COALESCE(cu.display_name, '')
		FROM sessions s
		JOIN agents a ON a.id = s.agent_id
		LEFT JOIN users u ON u.id = s.user_id
		LEFT JOIN users cu ON cu.id = s.chatter_user_id
		WHERE s.user_id <> '' AND s.agent_id <> ''`

	return queryPage(ctx, d.db, d.ph, baseSQL,
		`ORDER BY s.updated_at DESC, s.session_key DESC`,
		nil, paging, func(rows *sql.Rows) (AdminChatSessionRecord, error) {
			var rec AdminChatSessionRecord
			if err := rows.Scan(
				&rec.Key, &rec.Channel, &rec.AccountID, &rec.ChatID, &rec.ProjectID, &rec.Title, &rec.MessageCount, &rec.UpdatedAt,
				&rec.UserID, &rec.AgentID, &rec.AgentName,
				&rec.OwnerExternalID, &rec.OwnerUsername, &rec.OwnerDisplayName, &rec.OwnerEmail,
				&rec.ChatterUserID, &rec.ChatterExternalID, &rec.ChatterDisplayName,
			); err != nil {
				return AdminChatSessionRecord{}, err
			}
			return rec, nil
		})
}

func (d *DBStore) LookupSessionOwner(ctx context.Context, agentID, sessionKey string) (string, error) {
	row := d.db.QueryRowContext(ctx,
		fmt.Sprintf(`SELECT user_id FROM sessions WHERE agent_id = %s AND session_key = %s LIMIT 1`,
			d.ph(1), d.ph(2)),
		agentID, sessionKey)
	var userID string
	if err := row.Scan(&userID); err != nil {
		return "", scanErr(err)
	}
	return userID, nil
}

// LookupSessionTriple is ResolveActiveSessionKey's inverse: given a
// session_key (the canonical row id), return the (channel, accountID,
// chatID) it belongs to. Used by handlers that take a session_key from
// a URL and need the original chat_id — e.g. to keep workspace files
// namespaced by the conversation rather than the session.
func (d *DBStore) LookupSessionTriple(ctx context.Context, userID, agentID, sessionKey string) (string, string, string, error) {
	row := d.db.QueryRowContext(ctx,
		fmt.Sprintf(`SELECT channel, account_id, chat_id FROM sessions
			WHERE user_id = %s AND agent_id = %s AND session_key = %s`,
			d.ph(1), d.ph(2), d.ph(3)),
		userID, agentID, sessionKey)
	var ch, acc, ci string
	if err := row.Scan(&ch, &acc, &ci); err != nil {
		return "", "", "", scanErr(err)
	}
	return ch, acc, ci, nil
}

// LookupSessionProject returns the project_id of a session_key (or "")
// — the workspace path resolver consults this to decide between
// projects/<id>/ and sessions/<chat>/ for the sandbox mount.
func (d *DBStore) LookupSessionProject(ctx context.Context, userID, agentID, sessionKey string) (string, error) {
	row := d.db.QueryRowContext(ctx,
		fmt.Sprintf(`SELECT project_id FROM sessions
			WHERE user_id = %s AND agent_id = %s AND session_key = %s`,
			d.ph(1), d.ph(2), d.ph(3)),
		userID, agentID, sessionKey)
	var pid string
	if err := row.Scan(&pid); err != nil {
		return "", scanErr(err)
	}
	return pid, nil
}

// ResolveActiveSessionKey returns the most recently updated session_key
// for the (channel, account_id, chat_id) triple within (user, agent), or
// ErrNotFound. The triple is the natural address for IM routing — IM
// adapters carry no session id of their own, so the gateway picks the
// freshest thread when a message arrives. `/new` mints a fresh row that
// then wins the ORDER BY on subsequent resolves.
func (d *DBStore) ResolveActiveSessionKey(ctx context.Context, userID, agentID, channel, accountID, chatID string) (string, error) {
	row := d.db.QueryRowContext(ctx,
		fmt.Sprintf(`SELECT session_key FROM sessions
			WHERE user_id = %s AND agent_id = %s
			  AND channel = %s AND account_id = %s AND chat_id = %s
			ORDER BY updated_at DESC LIMIT 1`,
			d.ph(1), d.ph(2), d.ph(3), d.ph(4), d.ph(5)),
		userID, agentID, channel, accountID, chatID)
	var key string
	if err := row.Scan(&key); err != nil {
		return "", scanErr(err)
	}
	return key, nil
}

func (d *DBStore) GetSessionArchive(ctx context.Context, userID, agentID, sessionID string) (*SessionArchiveRecord, error) {
	row := d.db.QueryRowContext(ctx,
		fmt.Sprintf(`SELECT session_id, agent_id, user_id, archive_status, archive_key, archive_bucket,
			archive_size_bytes, archive_sha256, last_active_at, archived_at, restored_at, error_message, updated_at
			FROM session_archive WHERE user_id = %s AND agent_id = %s AND session_id = %s`, d.ph(1), d.ph(2), d.ph(3)),
		userID, agentID, sessionID)
	return scanSessionArchive(row)
}

func (d *DBStore) SaveSessionArchive(ctx context.Context, rec *SessionArchiveRecord) error {
	if rec == nil {
		return errors.New("store: SaveSessionArchive requires record")
	}
	if rec.SessionID == "" || rec.AgentID == "" || rec.UserID == "" {
		return errors.New("store: SaveSessionArchive requires session_id, agent_id, user_id")
	}
	if rec.ArchiveStatus == "" {
		rec.ArchiveStatus = SessionArchiveStatusPending
	}
	now := time.Now().UTC()
	if rec.LastActiveAt.IsZero() {
		rec.LastActiveAt = now
	}
	if d.dialect == "postgres" {
		_, err := d.db.ExecContext(ctx,
			`INSERT INTO session_archive
					(session_id, agent_id, user_id, archive_status, archive_key, archive_bucket,
					 archive_size_bytes, archive_sha256, last_active_at, archived_at, restored_at, error_message, updated_at)
				 VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13)
				 ON CONFLICT (user_id, agent_id, session_id) DO UPDATE SET
					agent_id=$2, user_id=$3, archive_status=$4, archive_key=$5, archive_bucket=$6,
					archive_size_bytes=$7, archive_sha256=$8, last_active_at=$9, archived_at=$10,
					restored_at=$11, error_message=$12, updated_at=$13`,
			rec.SessionID, rec.AgentID, rec.UserID, rec.ArchiveStatus, rec.ArchiveKey, rec.ArchiveBucket,
			rec.ArchiveSizeBytes, rec.ArchiveSHA256, rec.LastActiveAt, rec.ArchivedAt, rec.RestoredAt, rec.ErrorMessage, now)
		return err
	}
	_, err := d.db.ExecContext(ctx,
		`INSERT INTO session_archive
				(session_id, agent_id, user_id, archive_status, archive_key, archive_bucket,
				 archive_size_bytes, archive_sha256, last_active_at, archived_at, restored_at, error_message, updated_at)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			 ON CONFLICT (user_id, agent_id, session_id) DO UPDATE SET
				agent_id=excluded.agent_id, user_id=excluded.user_id, archive_status=excluded.archive_status,
				archive_key=excluded.archive_key, archive_bucket=excluded.archive_bucket,
			archive_size_bytes=excluded.archive_size_bytes, archive_sha256=excluded.archive_sha256,
			last_active_at=excluded.last_active_at, archived_at=excluded.archived_at,
			restored_at=excluded.restored_at, error_message=excluded.error_message,
			updated_at=excluded.updated_at`,
		rec.SessionID, rec.AgentID, rec.UserID, rec.ArchiveStatus, rec.ArchiveKey, rec.ArchiveBucket,
		rec.ArchiveSizeBytes, rec.ArchiveSHA256, rec.LastActiveAt, rec.ArchivedAt, rec.RestoredAt, rec.ErrorMessage, now)
	return err
}

func (d *DBStore) ListSessionArchiveCandidates(ctx context.Context, before time.Time, limit int) ([]SessionArchiveCandidate, error) {
	if limit <= 0 {
		limit = 100
	}
	rows, err := d.db.QueryContext(ctx,
		fmt.Sprintf(`SELECT s.user_id, s.agent_id, s.session_key, s.project_id, s.updated_at
				FROM sessions s
				LEFT JOIN session_archive a
				  ON a.user_id = s.user_id AND a.agent_id = s.agent_id AND a.session_id = s.session_key
				WHERE s.updated_at < %s
				  AND (
				    a.archive_status IS NULL
				    OR a.archive_status NOT IN (%s, %s, %s, %s)
				    OR (a.archive_status IN (%s, %s) AND a.updated_at < %s)
				  )
				ORDER BY s.updated_at ASC
				LIMIT %d`, d.ph(1), d.ph(2), d.ph(3), d.ph(4), d.ph(5), d.ph(6), d.ph(7), d.ph(8), limit),
		before, SessionArchiveStatusArchived, SessionArchiveStatusActive, SessionArchiveStatusArchiving, SessionArchiveStatusRestoring,
		SessionArchiveStatusArchiving, SessionArchiveStatusRestoring, time.Now().UTC().Add(-1*time.Hour))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SessionArchiveCandidate
	for rows.Next() {
		var c SessionArchiveCandidate
		if err := rows.Scan(&c.UserID, &c.AgentID, &c.SessionID, &c.ProjectID, &c.LastActiveAt); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func scanSessionArchive(scanner interface{ Scan(dest ...any) error }) (*SessionArchiveRecord, error) {
	var rec SessionArchiveRecord
	var archivedAt, restoredAt sql.NullTime
	err := scanner.Scan(
		&rec.SessionID,
		&rec.AgentID,
		&rec.UserID,
		&rec.ArchiveStatus,
		&rec.ArchiveKey,
		&rec.ArchiveBucket,
		&rec.ArchiveSizeBytes,
		&rec.ArchiveSHA256,
		&rec.LastActiveAt,
		&archivedAt,
		&restoredAt,
		&rec.ErrorMessage,
		&rec.UpdatedAt,
	)
	if err != nil {
		return nil, scanErr(err)
	}
	if archivedAt.Valid {
		t := archivedAt.Time
		rec.ArchivedAt = &t
	}
	if restoredAt.Valid {
		t := restoredAt.Time
		rec.RestoredAt = &t
	}
	return &rec, nil
}

func (d *DBStore) DeleteSession(ctx context.Context, userID, agentID, sessionKey string) error {
	for _, t := range []string{"session_messages", "session_events"} {
		if _, err := d.db.ExecContext(ctx,
			fmt.Sprintf(`DELETE FROM %s WHERE user_id = %s AND agent_id = %s AND session_key = %s`,
				t, d.ph(1), d.ph(2), d.ph(3)),
			userID, agentID, sessionKey); err != nil {
			return err
		}
	}
	if _, err := d.db.ExecContext(ctx,
		fmt.Sprintf(`DELETE FROM workspace_fs_usage_session WHERE user_id = %s AND agent_id = %s AND session_id = %s`,
			d.ph(1), d.ph(2), d.ph(3)),
		userID, agentID, sessionKey); err != nil {
		return err
	}
	_, err := d.db.ExecContext(ctx,
		fmt.Sprintf(`DELETE FROM sessions WHERE user_id = %s AND agent_id = %s AND session_key = %s`,
			d.ph(1), d.ph(2), d.ph(3)),
		userID, agentID, sessionKey)
	return err
}

// AppendSessionMessage writes one message to the per-session archive.
// seq is computed atomically inside the INSERT via
// `COALESCE(MAX(seq), -1) + 1`, so two concurrent appenders racing on
// the same session can't collide on the unique key — the second insert
// reads MAX after the first commits. Multi-pod safety relies on the
// engine's write serialization (sqlite global, postgres MVCC + the
// composite PK uniqueness check on commit).
func (d *DBStore) AppendSessionMessage(ctx context.Context, userID, agentID, sessionKey string, msg SessionMessage) error {
	if userID == "" {
		return errors.New("store: AppendSessionMessage requires user_id")
	}
	contentParts, _ := json.Marshal(msg.ContentParts)
	toolCalls, _ := json.Marshal(msg.ToolCalls)
	metadata, _ := json.Marshal(msg.Metadata)
	rawAssistant := string(msg.RawAssistant)
	ts := msg.Timestamp
	if ts.IsZero() {
		ts = time.Now().UTC()
	}
	chatterID := ChatterUserIDFromContext(ctx)
	turnID := TurnIDFromContext(ctx)
	terminated := sessionMessageHasTerminationMetadata(msg.Metadata)
	if terminated {
		logx.Info(ctx, "session archive append requested",
			"agent", agentID,
			"session", sessionKey,
			"role", msg.Role,
			"origin", msg.Origin,
			"turn_id", turnID,
			"termination_reason", sessionMessageTerminationReason(msg.Metadata))
	}
	if d.dialect == "postgres" {
		_, err := d.db.ExecContext(ctx,
			`INSERT INTO session_messages
				(user_id, agent_id, session_key, seq, role, content, content_parts, tool_calls, tool_call_id, name, metadata, thinking, raw_assistant, origin, created_at, chatter_user_id, turn_id)
			SELECT $1, $2, $3, COALESCE(MAX(seq), -1) + 1, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16
				FROM session_messages
				WHERE user_id = $1 AND agent_id = $2 AND session_key = $3`,
			userID, agentID, sessionKey,
			msg.Role, msg.Content, string(contentParts), string(toolCalls),
			msg.ToolCallID, msg.Name, string(metadata), msg.Thinking, rawAssistant, msg.Origin, ts, chatterID, turnID)
		if err != nil {
			return err
		}
		if terminated {
			logx.Info(ctx, "session archive append persisted",
				"agent", agentID,
				"session", sessionKey,
				"role", msg.Role,
				"turn_id", turnID,
				"termination_reason", sessionMessageTerminationReason(msg.Metadata))
		}
		return nil
	}
	_, err := d.db.ExecContext(ctx,
		`INSERT INTO session_messages
			(user_id, agent_id, session_key, seq, role, content, content_parts, tool_calls, tool_call_id, name, metadata, thinking, raw_assistant, origin, created_at, chatter_user_id, turn_id)
		SELECT ?, ?, ?, COALESCE(MAX(seq), -1) + 1, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?
			FROM session_messages
			WHERE user_id = ? AND agent_id = ? AND session_key = ?`,
		userID, agentID, sessionKey,
		msg.Role, msg.Content, string(contentParts), string(toolCalls),
		msg.ToolCallID, msg.Name, string(metadata), msg.Thinking, rawAssistant, msg.Origin, ts, chatterID, turnID,
		userID, agentID, sessionKey)
	if err != nil {
		return err
	}
	if terminated {
		logx.Info(ctx, "session archive append persisted",
			"agent", agentID,
			"session", sessionKey,
			"role", msg.Role,
			"turn_id", turnID,
			"termination_reason", sessionMessageTerminationReason(msg.Metadata))
	}
	return nil
}

func sessionMessageHasTerminationMetadata(meta map[string]interface{}) bool {
	if len(meta) == 0 {
		return false
	}
	terminated, _ := meta["turnTerminated"].(bool)
	return terminated
}

func sessionMessageTerminationReason(meta map[string]interface{}) string {
	if len(meta) == 0 {
		return ""
	}
	reason, _ := meta["terminationReason"].(string)
	return reason
}

// AppendSessionEvent persists one streaming-event delta and returns the
// assigned seq. seq is per-(user, agent, session) — same pattern as
// session_messages — and is allocated atomically inside a transaction
// so concurrent appenders (e.g. fan-out + replay) can't collide on the
// PK. Used by reconnecting clients to skip past events they've
// already rendered.
func (d *DBStore) AppendSessionEvent(ctx context.Context, userID, agentID, sessionKey, eventType string, data []byte) (int64, error) {
	if userID == "" || agentID == "" || sessionKey == "" {
		return 0, errors.New("store: AppendSessionEvent requires user_id, agent_id, session_key")
	}
	tx, err := d.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	var seq int64
	chatterID := ChatterUserIDFromContext(ctx)
	turnID := TurnIDFromContext(ctx)
	if d.dialect == "postgres" {
		if err := tx.QueryRowContext(ctx,
			`SELECT COALESCE(MAX(seq), -1) + 1 FROM session_events
				WHERE user_id = $1 AND agent_id = $2 AND session_key = $3`,
			userID, agentID, sessionKey).Scan(&seq); err != nil {
			return 0, err
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO session_events (user_id, agent_id, session_key, seq, type, data, created_at, chatter_user_id, turn_id)
				VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)`,
			userID, agentID, sessionKey, seq, eventType, string(data), time.Now().UTC(), chatterID, turnID); err != nil {
			return 0, err
		}
	} else {
		if err := tx.QueryRowContext(ctx,
			`SELECT COALESCE(MAX(seq), -1) + 1 FROM session_events
				WHERE user_id = ? AND agent_id = ? AND session_key = ?`,
			userID, agentID, sessionKey).Scan(&seq); err != nil {
			return 0, err
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO session_events (user_id, agent_id, session_key, seq, type, data, created_at, chatter_user_id, turn_id)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			userID, agentID, sessionKey, seq, eventType, string(data), time.Now().UTC(), chatterID, turnID); err != nil {
			return 0, err
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return seq, nil
}

// ListSessionEventsSince returns every chat event with seq strictly
// greater than sinceSeq, ascending. Pass sinceSeq=-1 to get all.
func (d *DBStore) ListSessionEventsSince(ctx context.Context, userID, agentID, sessionKey string, sinceSeq int64) ([]SessionEventRecord, error) {
	rows, err := d.db.QueryContext(ctx,
		fmt.Sprintf(`SELECT seq, type, data, created_at, turn_id FROM session_events
			WHERE user_id = %s AND agent_id = %s AND session_key = %s AND seq > %s
			ORDER BY seq ASC`,
			d.ph(1), d.ph(2), d.ph(3), d.ph(4)),
		userID, agentID, sessionKey, sinceSeq)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SessionEventRecord
	for rows.Next() {
		var rec SessionEventRecord
		var dataStr string
		if err := rows.Scan(&rec.Seq, &rec.Type, &dataStr, &rec.CreatedAt, &rec.TurnID); err != nil {
			return nil, err
		}
		rec.UserID = userID
		rec.AgentID = agentID
		rec.SessionKey = sessionKey
		if dataStr != "" {
			rec.Data = []byte(dataStr)
		}
		out = append(out, rec)
	}
	return out, rows.Err()
}

// LatestSessionEventSeq returns the highest seq for the session, or -1 if
// none. Surfaced to clients via the chat history response so they
// know where to subscribe from on a fresh page load.
func (d *DBStore) LatestSessionEventSeq(ctx context.Context, userID, agentID, sessionKey string) (int64, error) {
	var seq sql.NullInt64
	err := d.db.QueryRowContext(ctx,
		fmt.Sprintf(`SELECT MAX(seq) FROM session_events
			WHERE user_id = %s AND agent_id = %s AND session_key = %s`,
			d.ph(1), d.ph(2), d.ph(3)),
		userID, agentID, sessionKey).Scan(&seq)
	if err != nil {
		return -1, err
	}
	if !seq.Valid {
		return -1, nil
	}
	return seq.Int64, nil
}

// ListSessionMessages returns every archived turn for one session in
// ascending seq order. Empty slice on a session that has no archive
// yet (e.g. rows pre-dating the table). Callers that want a fallback
// to sessions.messages should check len() and decide.
func (d *DBStore) ListSessionMessages(ctx context.Context, userID, agentID, sessionKey string) ([]SessionMessage, error) {
	rows, err := d.db.QueryContext(ctx,
		fmt.Sprintf(`SELECT role, content, content_parts, tool_calls, tool_call_id, name, metadata, thinking, raw_assistant, origin, created_at, turn_id
			FROM session_messages
			WHERE user_id = %s AND agent_id = %s AND session_key = %s
			ORDER BY seq ASC`, d.ph(1), d.ph(2), d.ph(3)),
		userID, agentID, sessionKey)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SessionMessage
	for rows.Next() {
		var m SessionMessage
		var contentParts, toolCalls, metadata, rawAssistant string
		if err := rows.Scan(&m.Role, &m.Content, &contentParts, &toolCalls, &m.ToolCallID, &m.Name, &metadata, &m.Thinking, &rawAssistant, &m.Origin, &m.Timestamp, &m.TurnID); err != nil {
			return nil, err
		}
		if contentParts != "" && contentParts != "null" {
			var v interface{}
			if json.Unmarshal([]byte(contentParts), &v) == nil {
				m.ContentParts = v
			}
		}
		if toolCalls != "" && toolCalls != "null" {
			var v interface{}
			if json.Unmarshal([]byte(toolCalls), &v) == nil {
				m.ToolCalls = v
			}
		}
		if metadata != "" && metadata != "null" {
			_ = json.Unmarshal([]byte(metadata), &m.Metadata)
		}
		if rawAssistant != "" && rawAssistant != "null" {
			m.RawAssistant = json.RawMessage(rawAssistant)
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func (d *DBStore) ListSessionMessagesPage(ctx context.Context, q SessionMessagesPageQuery) ([]SessionMessageRecord, error) {
	if q.UserID == "" || q.AgentID == "" || q.SessionKey == "" {
		return nil, errors.New("store: ListSessionMessagesPage requires user_id, agent_id, session_key")
	}
	limit := q.Limit
	if limit <= 0 {
		limit = 50
	} else if limit > 201 {
		limit = 201
	}
	order := "ASC"
	op := ">"
	if q.Desc {
		order = "DESC"
		op = "<"
	}
	args := []any{q.UserID, q.AgentID, q.SessionKey}
	where := fmt.Sprintf(`WHERE user_id = %s AND agent_id = %s AND session_key = %s`, d.ph(1), d.ph(2), d.ph(3))
	if q.AfterSeq != nil {
		args = append(args, *q.AfterSeq)
		where += fmt.Sprintf(` AND seq %s %s`, op, d.ph(len(args)))
	}
	if !q.IncludeInternal {
		where += ` AND origin = ''`
	}
	args = append(args, limit)
	rows, err := d.db.QueryContext(ctx,
		fmt.Sprintf(`SELECT seq, role, content, content_parts, tool_calls, tool_call_id, name, metadata, thinking, raw_assistant, origin, created_at, turn_id
			FROM session_messages
			%s
			ORDER BY seq %s
			LIMIT %s`, where, order, d.ph(len(args))),
		args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SessionMessageRecord
	for rows.Next() {
		rec, err := scanSessionMessageRecord(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, rec)
	}
	return out, rows.Err()
}

func scanSessionMessageRecord(scanner interface{ Scan(dest ...any) error }) (SessionMessageRecord, error) {
	var rec SessionMessageRecord
	var contentParts, toolCalls, metadata, rawAssistant string
	if err := scanner.Scan(&rec.Seq, &rec.Role, &rec.Content, &contentParts, &toolCalls, &rec.ToolCallID, &rec.Name, &metadata, &rec.Thinking, &rawAssistant, &rec.Origin, &rec.Timestamp, &rec.TurnID); err != nil {
		return rec, err
	}
	if contentParts != "" && contentParts != "null" {
		var v interface{}
		if json.Unmarshal([]byte(contentParts), &v) == nil {
			rec.ContentParts = v
		}
	}
	if toolCalls != "" && toolCalls != "null" {
		var v interface{}
		if json.Unmarshal([]byte(toolCalls), &v) == nil {
			rec.ToolCalls = v
		}
	}
	if metadata != "" && metadata != "null" {
		_ = json.Unmarshal([]byte(metadata), &rec.Metadata)
	}
	if rawAssistant != "" && rawAssistant != "null" {
		rec.RawAssistant = json.RawMessage(rawAssistant)
	}
	return rec, nil
}

// CountChatterUserMessages returns the count of user-role messages
// this chatter has accumulated under the agent across all sessions.
// Used by the autoPersist cadence gate as a durable counter — see the
// interface doc on Store for why we don't reuse the in-memory turnCount.
//
// Filter is strictly on chatter_user_id (no fallback to user_id). Old
// rows written before the chatter_user_id column existed have it set
// to ” and are not counted; those predate per-chatter resolution and
// folding them in would over-count (they're keyed by channel owner,
// not the actual chatter). New conversations write chatter_user_id
// correctly so this is only a concern for sessions migrated from
// pre-fix daemon runs.
func (d *DBStore) CountChatterUserMessages(ctx context.Context, agentID, chatterUserID string) (int, error) {
	if chatterUserID == "" {
		return 0, nil
	}
	var n int
	err := d.db.QueryRowContext(ctx,
		fmt.Sprintf(`SELECT COUNT(*) FROM session_messages
			WHERE agent_id = %s AND chatter_user_id = %s AND role = 'user'`,
			d.ph(1), d.ph(2)),
		agentID, chatterUserID).Scan(&n)
	if err != nil {
		return 0, err
	}
	return n, nil
}

func (d *DBStore) RenameSession(ctx context.Context, userID, agentID, sessionKey, title string) error {
	_, err := d.db.ExecContext(ctx,
		fmt.Sprintf(`UPDATE sessions SET title = %s WHERE user_id = %s AND agent_id = %s AND session_key = %s`,
			d.ph(1), d.ph(2), d.ph(3), d.ph(4)),
		title, userID, agentID, sessionKey)
	return err
}

// MoveSession flips a session's project_id. Empty string detaches the
// session from its current project (drag-out to "Chats"). The caller
// must have already migrated the workspace files and validated that
// projectID, when non-empty, is a real project the user owns under
// this agent — this method only touches the sessions row.
func (d *DBStore) MoveSession(ctx context.Context, userID, agentID, sessionKey, projectID string) error {
	_, err := d.db.ExecContext(ctx,
		fmt.Sprintf(`UPDATE sessions SET project_id = %s WHERE user_id = %s AND agent_id = %s AND session_key = %s`,
			d.ph(1), d.ph(2), d.ph(3), d.ph(4)),
		projectID, userID, agentID, sessionKey)
	return err
}

// --- Agent files ---
//
// SOUL.md / IDENTITY.md / MEMORY.md / AGENTS.md / BOOTSTRAP.md / etc.
// Keyed on (agent_id, user_id, filename). Every row carries a real
// user_id — there is no shared template row.
//
// Read path: prefer the caller's own row; fall back to the agent
// owner's row when the caller has no override. This lets non-owner
// callers (other humans the agent is shared with, or app_user accounts
// minted on behalf of a downstream app's end-users) inherit the
// owner's customized SOUL.md / IDENTITY.md while still being able to
// fork their own MEMORY.md / USER.md by saving — saves always go to
// the caller's exact row, never the owner's. The runtime additionally
// falls through to a local FS file at <agent_home>/<name> for installs
// that want a global default for an agent.

// GetAgentFile returns the file for (agent_id, filename), preferring
// the caller's own row and falling back to the agent owner's row.
// userID is required.
func (d *DBStore) GetAgentFile(ctx context.Context, agentID, userID, filename string) ([]byte, error) {
	if agentID == "" {
		return nil, errors.New("store: GetAgentFile requires agent_id")
	}
	if userID == "" {
		return nil, errors.New("store: GetAgentFile requires user_id")
	}
	// Single round-trip: pick caller's row if present (sort key 0),
	// else owner's (sort key 1). LIMIT 1 returns the winning row.
	// The subselect resolves the agent's owner; if the agent is gone
	// it just produces NULL and the IN ignores it — caller's row is
	// still returned when present, otherwise NoRows.
	row := d.db.QueryRowContext(ctx,
		fmt.Sprintf(`SELECT content FROM agent_files
			WHERE agent_id = %s AND filename = %s
			  AND user_id IN (%s, COALESCE((SELECT user_id FROM agents WHERE id = %s), ''))
			ORDER BY CASE WHEN user_id = %s THEN 0 ELSE 1 END
			LIMIT 1`,
			d.ph(1), d.ph(2), d.ph(3), d.ph(4), d.ph(5)),
		agentID, filename, userID, agentID, userID)
	var content string
	if err := row.Scan(&content); err != nil {
		return nil, scanErr(err)
	}
	return []byte(content), nil
}

// GetAgentFileExact bypasses the owner-fallback overlay and returns
// only the (agent_id, user_id, filename) row, or ErrNotFound. Used
// when a caller explicitly needs to know whether *their own* override
// row exists (e.g. a Customize page that distinguishes "you've
// authored an override" from "you're seeing the owner's content").
func (d *DBStore) GetAgentFileExact(ctx context.Context, agentID, userID, filename string) ([]byte, error) {
	if agentID == "" {
		return nil, errors.New("store: GetAgentFileExact requires agent_id")
	}
	if userID == "" {
		return nil, errors.New("store: GetAgentFileExact requires user_id")
	}
	row := d.db.QueryRowContext(ctx,
		fmt.Sprintf(`SELECT content FROM agent_files
			WHERE agent_id = %s AND user_id = %s AND filename = %s`,
			d.ph(1), d.ph(2), d.ph(3)),
		agentID, userID, filename)
	var content string
	if err := row.Scan(&content); err != nil {
		return nil, scanErr(err)
	}
	return []byte(content), nil
}

// SaveAgentFile writes to the (agent_id, user_id, filename) row exactly.
// userID is required — every write is per-user. Use a local FS file
// at <agent_home>/<name> if you want one shared default for the agent.
func (d *DBStore) SaveAgentFile(ctx context.Context, agentID, userID, filename string, data []byte) error {
	if agentID == "" {
		return errors.New("store: SaveAgentFile requires agent_id")
	}
	if userID == "" {
		return errors.New("store: SaveAgentFile requires user_id")
	}
	now := time.Now().UTC()
	if d.dialect == "postgres" {
		_, err := d.db.ExecContext(ctx,
			`INSERT INTO agent_files (agent_id, user_id, filename, content, updated_at)
				VALUES ($1, $2, $3, $4, $5)
				ON CONFLICT (agent_id, user_id, filename) DO UPDATE SET content=$4, updated_at=$5`,
			agentID, userID, filename, string(data), now)
		return err
	}
	_, err := d.db.ExecContext(ctx,
		`INSERT INTO agent_files (agent_id, user_id, filename, content, updated_at)
			VALUES (?, ?, ?, ?, ?)
			ON CONFLICT (agent_id, user_id, filename) DO UPDATE SET
			  content=excluded.content, updated_at=excluded.updated_at`,
		agentID, userID, filename, string(data), now)
	return err
}

func (d *DBStore) DeleteAgentFile(ctx context.Context, agentID, userID, filename string) error {
	if agentID == "" {
		return errors.New("store: DeleteAgentFile requires agent_id")
	}
	if userID == "" {
		return errors.New("store: DeleteAgentFile requires user_id")
	}
	_, err := d.db.ExecContext(ctx,
		fmt.Sprintf(`DELETE FROM agent_files WHERE agent_id = %s AND user_id = %s AND filename = %s`,
			d.ph(1), d.ph(2), d.ph(3)),
		agentID, userID, filename)
	return err
}

// ListAgentFiles returns the filenames stored for (agent_id, user_id).
// userID is required — there is no shared template fallback.
func (d *DBStore) ListAgentFiles(ctx context.Context, agentID, userID string) ([]string, error) {
	if agentID == "" {
		return nil, errors.New("store: ListAgentFiles requires agent_id")
	}
	if userID == "" {
		return nil, errors.New("store: ListAgentFiles requires user_id")
	}
	rows, err := d.db.QueryContext(ctx,
		fmt.Sprintf(`SELECT filename FROM agent_files
			WHERE agent_id = %s AND user_id = %s ORDER BY filename`,
			d.ph(1), d.ph(2)),
		agentID, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var files []string
	for rows.Next() {
		var f string
		if err := rows.Scan(&f); err != nil {
			return nil, err
		}
		files = append(files, f)
	}
	return files, rows.Err()
}

const channelSelectCols = `id, user_id, agent_id, type, account_id, enabled, bot_token, app_token, base_url, platform_user_id, encrypt_key, use_long_conn, shared_identity, data, created_at, updated_at`

func (d *DBStore) ListChannels(ctx context.Context, userID, agentID string) ([]ChannelRecord, error) {
	rows, err := d.db.QueryContext(ctx,
		fmt.Sprintf(`SELECT `+channelSelectCols+`
			FROM channels WHERE user_id = %s AND agent_id = %s ORDER BY type, account_id`,
			d.ph(1), d.ph(2)),
		userID, agentID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanChannels(rows)
}

func (d *DBStore) ListAllChannels(ctx context.Context) ([]ChannelRecord, error) {
	rows, err := d.db.QueryContext(ctx,
		`SELECT `+channelSelectCols+` FROM channels ORDER BY user_id, agent_id, type, account_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanChannels(rows)
}

func (d *DBStore) ListChannelsByUser(ctx context.Context, userID string) ([]ChannelRecord, error) {
	rows, err := d.db.QueryContext(ctx,
		fmt.Sprintf(`SELECT `+channelSelectCols+`
			FROM channels WHERE user_id = %s ORDER BY agent_id, type, account_id`,
			d.ph(1)),
		userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanChannels(rows)
}

func (d *DBStore) GetChannel(ctx context.Context, id string) (*ChannelRecord, error) {
	row := d.db.QueryRowContext(ctx,
		fmt.Sprintf(`SELECT `+channelSelectCols+` FROM channels WHERE id = %s`, d.ph(1)), id)
	return scanChannelRow(row)
}

func (d *DBStore) SaveChannel(ctx context.Context, ch *ChannelRecord) error {
	if ch == nil {
		return errors.New("store: SaveChannel requires record")
	}
	if ch.Type == "" || ch.AccountID == "" {
		return errors.New("store: SaveChannel requires type and account_id")
	}
	now := time.Now().UTC()
	if ch.CreatedAt.IsZero() {
		ch.CreatedAt = now
	}
	ch.UpdatedAt = now
	if ch.ID == "" {
		ch.ID = randomChannelID()
	}
	dataBytes, _ := json.Marshal(ch.Data)
	enabled := boolToInt(ch.Enabled)
	useLongConn := boolToInt(ch.UseLongConn)
	sharedIdentity := boolToInt(ch.SharedIdentity)
	if d.dialect == "postgres" {
		_, err := d.db.ExecContext(ctx,
			`INSERT INTO channels (id, user_id, agent_id, type, account_id, enabled, bot_token, app_token, base_url,
				platform_user_id, encrypt_key, use_long_conn, shared_identity, data, created_at, updated_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16)
			ON CONFLICT (type, account_id) DO UPDATE SET
				user_id=$2, agent_id=$3, enabled=$6, bot_token=$7, app_token=$8, base_url=$9,
				platform_user_id=$10, encrypt_key=$11, use_long_conn=$12, shared_identity=$13,
				data=$14, updated_at=$16`,
			ch.ID, ch.UserID, ch.AgentID, ch.Type, ch.AccountID, enabled, ch.BotToken, ch.AppToken, ch.BaseURL,
			ch.PlatformUserID, ch.EncryptKey, useLongConn, sharedIdentity, string(dataBytes), ch.CreatedAt, ch.UpdatedAt)
		return err
	}
	_, err := d.db.ExecContext(ctx,
		`INSERT INTO channels (id, user_id, agent_id, type, account_id, enabled, bot_token, app_token, base_url,
			platform_user_id, encrypt_key, use_long_conn, shared_identity, data, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (type, account_id) DO UPDATE SET
			user_id=excluded.user_id, agent_id=excluded.agent_id, enabled=excluded.enabled,
			bot_token=excluded.bot_token, app_token=excluded.app_token, base_url=excluded.base_url,
			platform_user_id=excluded.platform_user_id, encrypt_key=excluded.encrypt_key,
			use_long_conn=excluded.use_long_conn, shared_identity=excluded.shared_identity,
			data=excluded.data, updated_at=excluded.updated_at`,
		ch.ID, ch.UserID, ch.AgentID, ch.Type, ch.AccountID, enabled, ch.BotToken, ch.AppToken, ch.BaseURL,
		ch.PlatformUserID, ch.EncryptKey, useLongConn, sharedIdentity, string(dataBytes), ch.CreatedAt, ch.UpdatedAt)
	return err
}

func (d *DBStore) DeleteChannel(ctx context.Context, id string) error {
	_, err := d.db.ExecContext(ctx,
		fmt.Sprintf(`DELETE FROM channels WHERE id = %s`, d.ph(1)), id)
	return err
}

func (d *DBStore) LookupChannel(ctx context.Context, channelType, accountID string) (*ChannelRecord, error) {
	row := d.db.QueryRowContext(ctx,
		fmt.Sprintf(`SELECT `+channelSelectCols+`
			FROM channels WHERE type = %s AND account_id = %s LIMIT 1`,
			d.ph(1), d.ph(2)),
		channelType, accountID)
	return scanChannelRow(row)
}

// --- Scoped configs (providers + channels + settings) ---

// ListConfigs returns all rows of the given (kind, scope) tuple. When
// scopeID is empty, it matches any scope_id within the scope — used by
// boot-time enumeration paths (registerChannelsFromStore) that want
// "every agent's channels" across all users without enumerating users
// first. Existing callers that pass a real scopeID continue to get
// exact-match semantics. System rows have scope_id="" anyway so
// system-scope queries are unaffected by this widening.
const configSelectCols = `id, kind, scope, user_id, agent_id, name, enabled, credential_key, data, created_at, updated_at`

func (d *DBStore) ListConfigs(ctx context.Context, kind, userID, agentID string) ([]ConfigRecord, error) {
	rows, err := d.db.QueryContext(ctx,
		fmt.Sprintf(`SELECT `+configSelectCols+`
			FROM configs WHERE kind = %s AND user_id = %s AND agent_id = %s ORDER BY name`,
			d.ph(1), d.ph(2), d.ph(3)),
		kind, userID, agentID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanConfigs(rows)
}

func (d *DBStore) ListConfigsByUser(ctx context.Context, kind, userID string) ([]ConfigRecord, error) {
	rows, err := d.db.QueryContext(ctx,
		fmt.Sprintf(`SELECT `+configSelectCols+`
			FROM configs WHERE kind = %s AND user_id = %s ORDER BY agent_id, name`,
			d.ph(1), d.ph(2)),
		kind, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanConfigs(rows)
}

func (d *DBStore) QueryAllConfigs(ctx context.Context, kind string) ([]ConfigRecord, error) {
	rows, err := d.db.QueryContext(ctx,
		fmt.Sprintf(`SELECT `+configSelectCols+`
			FROM configs WHERE kind = %s ORDER BY user_id, agent_id, name`,
			d.ph(1)),
		kind)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanConfigs(rows)
}

func (d *DBStore) GetConfig(ctx context.Context, id string) (*ConfigRecord, error) {
	row := d.db.QueryRowContext(ctx,
		fmt.Sprintf(`SELECT `+configSelectCols+` FROM configs WHERE id = %s`, d.ph(1)), id)
	return scanConfigRow(row)
}

func (d *DBStore) GetConfigByName(ctx context.Context, kind, userID, agentID, name string) (*ConfigRecord, error) {
	row := d.db.QueryRowContext(ctx,
		fmt.Sprintf(`SELECT `+configSelectCols+`
			FROM configs WHERE kind = %s AND user_id = %s AND agent_id = %s AND name = %s`,
			d.ph(1), d.ph(2), d.ph(3), d.ph(4)),
		kind, userID, agentID, name)
	return scanConfigRow(row)
}

func (d *DBStore) SaveConfig(ctx context.Context, c *ConfigRecord) error {
	if c.Kind == "" || c.Name == "" {
		return errors.New("store: SaveConfig requires kind and name")
	}
	// scope is denormalized from (user_id, agent_id). SaveConfig is the
	// only writer — recompute on every upsert so a caller-supplied
	// stale value can't corrupt the column. The DB-dump readability
	// promise depends on this invariant.
	c.Scope = computeConfigScope(c.UserID, c.AgentID)
	now := time.Now().UTC()
	if c.CreatedAt.IsZero() {
		c.CreatedAt = now
	}
	c.UpdatedAt = now
	if c.ID == "" {
		// Random id; the (kind, user_id, agent_id, name) unique index is
		// what guarantees idempotency below. We used to derive id from a
		// hash of those columns, but the column rename (scope/scope_id →
		// user_id/agent_id) changed the hash for the same logical row,
		// making the legacy and new ids drift apart. Upserting on the
		// natural key sidesteps that mess entirely.
		c.ID = randomConfigID()
	}
	dataBytes, _ := json.Marshal(c.Data)
	if d.dialect == "postgres" {
		_, err := d.db.ExecContext(ctx,
			`INSERT INTO configs (id, kind, scope, user_id, agent_id, name, enabled, credential_key, data, created_at, updated_at)
				VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
				ON CONFLICT (kind, user_id, agent_id, name) DO UPDATE SET
				  scope=$3, enabled=$7, credential_key=$8, data=$9, updated_at=$11`,
			c.ID, c.Kind, c.Scope, c.UserID, c.AgentID, c.Name, c.Enabled, c.CredentialKey, string(dataBytes), c.CreatedAt, c.UpdatedAt)
		return err
	}
	_, err := d.db.ExecContext(ctx,
		`INSERT INTO configs (id, kind, scope, user_id, agent_id, name, enabled, credential_key, data, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT (kind, user_id, agent_id, name) DO UPDATE SET
			  scope=excluded.scope, enabled=excluded.enabled, credential_key=excluded.credential_key,
			  data=excluded.data, updated_at=excluded.updated_at`,
		c.ID, c.Kind, c.Scope, c.UserID, c.AgentID, c.Name, c.Enabled, c.CredentialKey, string(dataBytes), c.CreatedAt, c.UpdatedAt)
	return err
}

// randomConfigID generates an opaque id for a new configs row. Format
// matches the historical hex-derived shape so anything keying off the
// `sc_` prefix in logs / dashboards keeps recognizing it.
func randomConfigID() string {
	var b [10]byte
	if _, err := cryptorand.Read(b[:]); err != nil {
		// fall back to time-derived bytes — collision is fine here, the
		// natural-key upsert is what enforces uniqueness.
		now := time.Now().UnixNano()
		for i := range b {
			b[i] = byte(now >> (i * 8))
		}
	}
	return "sc_" + hex.EncodeToString(b[:])
}

func randomChannelID() string {
	var b [10]byte
	if _, err := cryptorand.Read(b[:]); err != nil {
		now := time.Now().UnixNano()
		for i := range b {
			b[i] = byte(now >> (i * 8))
		}
	}
	return "ch_" + hex.EncodeToString(b[:])
}

func boolToInt(v bool) int {
	if v {
		return 1
	}
	return 0
}

func (d *DBStore) DeleteConfig(ctx context.Context, id string) error {
	_, err := d.db.ExecContext(ctx,
		fmt.Sprintf(`DELETE FROM configs WHERE id = %s`, d.ph(1)), id)
	return err
}

func (d *DBStore) LookupChannelByCredential(ctx context.Context, channelType, credKey string) (*ConfigRecord, error) {
	ch, err := d.LookupChannel(ctx, channelType, credKey)
	if err == nil && ch != nil {
		rec := channelRecordToLegacyConfig(*ch)
		return &rec, nil
	}
	if err != nil && !errors.Is(err, ErrNotFound) {
		return nil, err
	}
	row := d.db.QueryRowContext(ctx,
		fmt.Sprintf(`SELECT `+configSelectCols+`
			FROM configs WHERE kind = 'channel' AND name = %s AND credential_key = %s LIMIT 1`,
			d.ph(1), d.ph(2)),
		channelType, credKey)
	return scanConfigRow(row)
}

// configRowID produces a stable id for a (kind, scope, scope_id,
// name) tuple. Used by legacy migrations (migrateAgentsDropModel,
// migrateSkillsAgentEntriesSplit) that wrote rows under the OLD column
// layout — those callers compute IDs from the legacy 4-tuple and we
// preserve the function so the historical ids stay reproducible. New
// callers go through SaveConfig + the natural-key upsert instead.
func configRowID(kind, scope, scopeID, name string) string {
	h := sha256.New()
	h.Write([]byte(kind))
	h.Write([]byte{0})
	h.Write([]byte(scope))
	h.Write([]byte{0})
	h.Write([]byte(scopeID))
	h.Write([]byte{0})
	h.Write([]byte(name))
	return "sc_" + hex.EncodeToString(h.Sum(nil)[:10])
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanConfigRow(row rowScanner) (*ConfigRecord, error) {
	var c ConfigRecord
	var dataStr string
	if err := row.Scan(&c.ID, &c.Kind, &c.Scope, &c.UserID, &c.AgentID, &c.Name, &c.Enabled, &c.CredentialKey, &dataStr, &c.CreatedAt, &c.UpdatedAt); err != nil {
		return nil, scanErr(err)
	}
	json.Unmarshal([]byte(dataStr), &c.Data)
	return &c, nil
}

func scanChannelRow(row rowScanner) (*ChannelRecord, error) {
	var ch ChannelRecord
	var enabled, useLongConn, sharedIdentity int
	var dataStr string
	if err := row.Scan(&ch.ID, &ch.UserID, &ch.AgentID, &ch.Type, &ch.AccountID,
		&enabled, &ch.BotToken, &ch.AppToken, &ch.BaseURL, &ch.PlatformUserID,
		&ch.EncryptKey, &useLongConn, &sharedIdentity, &dataStr, &ch.CreatedAt, &ch.UpdatedAt); err != nil {
		return nil, scanErr(err)
	}
	ch.Enabled = enabled != 0
	ch.UseLongConn = useLongConn != 0
	ch.SharedIdentity = sharedIdentity != 0
	json.Unmarshal([]byte(dataStr), &ch.Data)
	return &ch, nil
}

func scanConfigs(rows *sql.Rows) ([]ConfigRecord, error) {
	var out []ConfigRecord
	for rows.Next() {
		var c ConfigRecord
		var dataStr string
		if err := rows.Scan(&c.ID, &c.Kind, &c.Scope, &c.UserID, &c.AgentID, &c.Name, &c.Enabled, &c.CredentialKey, &dataStr, &c.CreatedAt, &c.UpdatedAt); err != nil {
			return nil, err
		}
		json.Unmarshal([]byte(dataStr), &c.Data)
		out = append(out, c)
	}
	return out, rows.Err()
}

func scanChannels(rows *sql.Rows) ([]ChannelRecord, error) {
	var out []ChannelRecord
	for rows.Next() {
		var ch ChannelRecord
		var enabled, useLongConn, sharedIdentity int
		var dataStr string
		if err := rows.Scan(&ch.ID, &ch.UserID, &ch.AgentID, &ch.Type, &ch.AccountID,
			&enabled, &ch.BotToken, &ch.AppToken, &ch.BaseURL, &ch.PlatformUserID,
			&ch.EncryptKey, &useLongConn, &sharedIdentity, &dataStr, &ch.CreatedAt, &ch.UpdatedAt); err != nil {
			return nil, err
		}
		ch.Enabled = enabled != 0
		ch.UseLongConn = useLongConn != 0
		ch.SharedIdentity = sharedIdentity != 0
		json.Unmarshal([]byte(dataStr), &ch.Data)
		out = append(out, ch)
	}
	return out, rows.Err()
}

func channelRecordToLegacyConfig(ch ChannelRecord) ConfigRecord {
	data := map[string]interface{}{}
	if len(ch.Data) > 0 {
		blob, _ := json.Marshal(ch.Data)
		_ = json.Unmarshal(blob, &data)
	}
	if data == nil {
		data = map[string]interface{}{}
	}
	if ch.BotToken != "" {
		data["botToken"] = ch.BotToken
	}
	if ch.AppToken != "" {
		data["appToken"] = ch.AppToken
	}
	accounts := map[string]interface{}{
		ch.AccountID: map[string]interface{}{
			"botToken":    ch.BotToken,
			"baseUrl":     ch.BaseURL,
			"userId":      ch.PlatformUserID,
			"encryptKey":  ch.EncryptKey,
			"useLongConn": ch.UseLongConn,
		},
	}
	data["accounts"] = accounts
	return ConfigRecord{
		ID:            ch.ID,
		Kind:          KindChannel,
		Scope:         computeConfigScope(ch.UserID, ch.AgentID),
		UserID:        ch.UserID,
		AgentID:       ch.AgentID,
		Name:          ch.Type,
		Enabled:       ch.Enabled,
		CredentialKey: ch.AccountID,
		Data:          data,
		CreatedAt:     ch.CreatedAt,
		UpdatedAt:     ch.UpdatedAt,
	}
}

// --- Cron jobs ---

const (
	cronSelectCols    = `id, user_id, agent_id, name, type, schedule, message, channel, chat_id, account_id, timezone, enabled, last_run, next_run, failure_count, created_at`
	cronReturningCols = `j.id, j.user_id, j.agent_id, j.name, j.type, j.schedule, j.message, j.channel, j.chat_id, j.account_id, j.timezone, j.enabled, j.last_run, j.next_run, j.failure_count, j.created_at`
)

func (d *DBStore) ListCronJobsByOwner(ctx context.Context, ownerUserID string) ([]CronJobRecord, error) {
	// user_id is denormalized onto cron_jobs; the JOIN against agents
	// is gone now. Cheaper, and lets us list crons for a user even if
	// the agent row got deleted out from under us (orphan rows can be
	// cleaned up by a separate sweep).
	rows, err := d.db.QueryContext(ctx,
		fmt.Sprintf(`SELECT `+cronSelectCols+` FROM cron_jobs WHERE user_id = %s ORDER BY created_at`, d.ph(1)),
		ownerUserID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanCronJobs(rows)
}

func (d *DBStore) ListCronJobsByAgent(ctx context.Context, agentID string) ([]CronJobRecord, error) {
	rows, err := d.db.QueryContext(ctx,
		fmt.Sprintf(`SELECT `+cronSelectCols+` FROM cron_jobs WHERE agent_id = %s ORDER BY created_at`, d.ph(1)),
		agentID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanCronJobs(rows)
}

func (d *DBStore) GetCronJob(ctx context.Context, jobID string) (*CronJobRecord, error) {
	row := d.db.QueryRowContext(ctx,
		fmt.Sprintf(`SELECT `+cronSelectCols+` FROM cron_jobs WHERE id = %s`, d.ph(1)), jobID)
	var j CronJobRecord
	var lastRun, nextRun sql.NullTime
	if err := row.Scan(&j.ID, &j.UserID, &j.AgentID, &j.Name, &j.Type, &j.Schedule, &j.Message, &j.Channel, &j.ChatID, &j.AccountID, &j.Timezone, &j.Enabled, &lastRun, &nextRun, &j.FailureCount, &j.CreatedAt); err != nil {
		return nil, scanErr(err)
	}
	if lastRun.Valid {
		j.LastRun = &lastRun.Time
	}
	if nextRun.Valid {
		j.NextRun = &nextRun.Time
	}
	return &j, nil
}

func (d *DBStore) SaveCronJob(ctx context.Context, job *CronJobRecord) error {
	if job.AgentID == "" {
		return errors.New("store: cron job.agent_id is required")
	}
	// user_id identifies the chatter/user who owns the task. Fall back
	// to the agent owner for legacy/internal callers that have no
	// per-turn chatter context.
	if job.UserID == "" {
		var uid sql.NullString
		row := d.db.QueryRowContext(ctx,
			fmt.Sprintf(`SELECT user_id FROM agents WHERE id = %s`, d.ph(1)), job.AgentID)
		if err := row.Scan(&uid); err == nil && uid.Valid {
			job.UserID = uid.String
		}
	}
	if job.CreatedAt.IsZero() {
		job.CreatedAt = time.Now().UTC()
	}
	// 修改：TIMESTAMP WITHOUT TIME ZONE 列会被驱动按 wall-clock 写入，但 Go 端读回时按 UTC
	// 解析，导致 next_run/last_run 的绝对时刻错位。写入前统一转换为 UTC，保证读回时刻正确。
	job.CreatedAt = job.CreatedAt.UTC()
	if job.LastRun != nil {
		*job.LastRun = job.LastRun.UTC()
	}
	if job.NextRun != nil {
		*job.NextRun = job.NextRun.UTC()
	}
	if d.dialect == "postgres" {
		_, err := d.db.ExecContext(ctx,
			`INSERT INTO cron_jobs (id, user_id, agent_id, name, type, schedule, message, channel, chat_id, account_id, timezone, enabled, last_run, next_run, created_at)
				VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15)
				ON CONFLICT (id) DO UPDATE SET
				  user_id=$2, agent_id=$3, name=$4, type=$5, schedule=$6, message=$7, channel=$8,
				  chat_id=$9, account_id=$10, timezone=$11, enabled=$12, last_run=$13, next_run=$14`,
			job.ID, job.UserID, job.AgentID, job.Name, job.Type, job.Schedule, job.Message, job.Channel, job.ChatID, job.AccountID, job.Timezone, job.Enabled, job.LastRun, job.NextRun, job.CreatedAt)
		return err
	}
	_, err := d.db.ExecContext(ctx,
		`INSERT INTO cron_jobs (id, user_id, agent_id, name, type, schedule, message, channel, chat_id, account_id, timezone, enabled, last_run, next_run, created_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT (id) DO UPDATE SET
			  user_id=excluded.user_id, agent_id=excluded.agent_id, name=excluded.name, type=excluded.type,
			  schedule=excluded.schedule, message=excluded.message, channel=excluded.channel,
			  chat_id=excluded.chat_id, account_id=excluded.account_id, timezone=excluded.timezone,
			  enabled=excluded.enabled, last_run=excluded.last_run, next_run=excluded.next_run`,
		job.ID, job.UserID, job.AgentID, job.Name, job.Type, job.Schedule, job.Message, job.Channel, job.ChatID, job.AccountID, job.Timezone, job.Enabled, job.LastRun, job.NextRun, job.CreatedAt)
	return err
}

func (d *DBStore) DeleteCronJob(ctx context.Context, jobID string) error {
	_, err := d.db.ExecContext(ctx,
		fmt.Sprintf(`DELETE FROM cron_jobs WHERE id = %s`, d.ph(1)), jobID)
	return err
}

func (d *DBStore) GetDueCronJobs(ctx context.Context, now time.Time) ([]CronJobRecord, error) {
	// 修改：next_run 已统一按 UTC 存储，查询时也用 UTC 比较，避免服务器本地时区干扰。
	now = now.UTC()
	var rows *sql.Rows
	var err error
	if d.dialect == "postgres" {
		rows, err = d.db.QueryContext(ctx,
			`SELECT `+cronSelectCols+` FROM cron_jobs WHERE enabled = true AND next_run <= $1 ORDER BY next_run`, now)
	} else {
		rows, err = d.db.QueryContext(ctx,
			`SELECT `+cronSelectCols+` FROM cron_jobs WHERE enabled = 1 AND next_run <= ? ORDER BY next_run`, now)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanCronJobs(rows)
}

func (d *DBStore) ClaimDueCronJobs(ctx context.Context, now time.Time, instanceID string, limit int) ([]CronJobRecord, error) {
	// 修改：与 GetDueCronJobs 保持一致，用 UTC 时间比较 next_run/locked_at。
	now = now.UTC()
	if limit <= 0 {
		return nil, errors.New("store: cron claim limit must be positive")
	}
	lockCutoff := now.Add(-5 * time.Minute)
	if d.dialect == "postgres" {
		rows, err := d.db.QueryContext(ctx,
			`WITH due AS (
				SELECT id
				FROM cron_jobs
				WHERE enabled = true
				  AND next_run <= $1
				  AND (locked_by IS NULL OR locked_at < $2)
				ORDER BY next_run
				LIMIT $3
				FOR UPDATE SKIP LOCKED
			)
			UPDATE cron_jobs j
			SET locked_by = $4, locked_at = $1
			FROM due
			WHERE j.id = due.id
			RETURNING `+cronReturningCols,
			now, lockCutoff, limit, instanceID)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		return scanCronJobs(rows)
	}
	due, err := d.getDueCronJobsLimit(ctx, now, limit)
	if err != nil {
		return nil, err
	}
	claimed := make([]CronJobRecord, 0, len(due))
	for _, job := range due {
		locked, err := d.LockCronJob(ctx, job.ID, instanceID)
		if err != nil {
			return claimed, err
		}
		if locked {
			claimed = append(claimed, job)
		}
	}
	return claimed, nil
}

func (d *DBStore) getDueCronJobsLimit(ctx context.Context, now time.Time, limit int) ([]CronJobRecord, error) {
	if limit <= 0 {
		return nil, errors.New("store: cron due job limit must be positive")
	}
	lockCutoff := now.Add(-5 * time.Minute)
	var rows *sql.Rows
	var err error
	if d.dialect == "postgres" {
		rows, err = d.db.QueryContext(ctx,
			`SELECT `+cronSelectCols+` FROM cron_jobs
			 WHERE enabled = true
			   AND next_run <= $1
			   AND (locked_by IS NULL OR locked_at < $2)
			 ORDER BY next_run LIMIT $3`, now, lockCutoff, limit)
	} else {
		rows, err = d.db.QueryContext(ctx,
			`SELECT `+cronSelectCols+` FROM cron_jobs
			 WHERE enabled = 1
			   AND next_run <= ?
			   AND (locked_by IS NULL OR locked_at < ?)
			 ORDER BY next_run LIMIT ?`, now, lockCutoff, limit)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanCronJobs(rows)
}

func (d *DBStore) LockCronJob(ctx context.Context, jobID, instanceID string) (bool, error) {
	// 修改：locked_at 也统一按 UTC 写入，与 next_run 的存储语义保持一致。
	now := time.Now().UTC()
	fiveMinAgo := now.Add(-5 * time.Minute)
	var res sql.Result
	var err error
	if d.dialect == "postgres" {
		res, err = d.db.ExecContext(ctx,
			`UPDATE cron_jobs SET locked_by=$1, locked_at=$2 WHERE id=$3 AND (locked_by IS NULL OR locked_at < $4)`,
			instanceID, now, jobID, fiveMinAgo)
	} else {
		res, err = d.db.ExecContext(ctx,
			`UPDATE cron_jobs SET locked_by=?, locked_at=? WHERE id=? AND (locked_by IS NULL OR locked_at < ?)`,
			instanceID, now, jobID, fiveMinAgo)
	}
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

func (d *DBStore) UpdateCronJobRun(ctx context.Context, jobID string, lastRun, nextRun time.Time) error {
	// 修改：与 SaveCronJob 保持一致，将 last_run/next_run 按 UTC 写入，避免 wall-clock 错位。
	lastRun = lastRun.UTC()
	nextRun = nextRun.UTC()
	// A successful tick clears failure_count too — the row only
	// auto-deletes on a *consecutive* run of misses.
	if d.dialect == "postgres" {
		_, err := d.db.ExecContext(ctx,
			`UPDATE cron_jobs SET last_run=$1, next_run=$2, failure_count=0, locked_by=NULL, locked_at=NULL WHERE id=$3`,
			lastRun, nextRun, jobID)
		return err
	}
	_, err := d.db.ExecContext(ctx,
		`UPDATE cron_jobs SET last_run=?, next_run=?, failure_count=0, locked_by=NULL, locked_at=NULL WHERE id=?`,
		lastRun, nextRun, jobID)
	return err
}

// IncrementCronJobFailure atomically bumps failure_count and returns
// the new total. Also clears the lock so the next tick is free to
// retry (or, if the caller decides to delete the row at threshold,
// the row goes away cleanly without a stuck lock).
func (d *DBStore) IncrementCronJobFailure(ctx context.Context, jobID string) (int, error) {
	if d.dialect == "postgres" {
		var n int
		err := d.db.QueryRowContext(ctx,
			`UPDATE cron_jobs SET failure_count = failure_count + 1, locked_by=NULL, locked_at=NULL
				WHERE id = $1 RETURNING failure_count`, jobID).Scan(&n)
		if err != nil {
			return 0, scanErr(err)
		}
		return n, nil
	}
	if _, err := d.db.ExecContext(ctx,
		`UPDATE cron_jobs SET failure_count = failure_count + 1, locked_by=NULL, locked_at=NULL WHERE id=?`,
		jobID); err != nil {
		return 0, err
	}
	var n int
	if err := d.db.QueryRowContext(ctx, `SELECT failure_count FROM cron_jobs WHERE id = ?`, jobID).Scan(&n); err != nil {
		return 0, scanErr(err)
	}
	return n, nil
}

func (d *DBStore) GetNextDueTime(ctx context.Context) (time.Time, error) {
	var q string
	if d.dialect == "postgres" {
		// Postgres returns a proper timestamp — sql.NullTime works.
		q = `SELECT MIN(next_run) FROM cron_jobs WHERE enabled = true AND next_run IS NOT NULL`
		var t sql.NullTime
		if err := d.db.QueryRowContext(ctx, q).Scan(&t); err != nil {
			return time.Time{}, err
		}
		if !t.Valid {
			return time.Time{}, nil
		}
		return t.Time, nil
	}
	// SQLite returns MIN() as a string — scan into NullString, then parse.
	q = `SELECT MIN(next_run) FROM cron_jobs WHERE enabled = 1 AND next_run IS NOT NULL`
	var s sql.NullString
	if err := d.db.QueryRowContext(ctx, q).Scan(&s); err != nil {
		return time.Time{}, err
	}
	if !s.Valid || s.String == "" {
		return time.Time{}, nil
	}
	return parseTimeString(s.String), nil
}

// --- Channel leases ---
//
// Cross-process singleton gate for polling / persistent-connection
// channel adapters. The pattern is one row per (channel, account_id);
// the holder writes its instanceID into holder_id and renews
// expires_at on a periodic tick. A peer wanting to take over has to
// wait until expires_at has passed — at that point the same upsert
// query atomically rotates the row to the new holder.

// AcquireChannelLease attempts to take the (channel, accountID) lease
// for `ttl`. Returns true only when the row was either absent, already
// held by holderID (renew), or expired (steal). A concurrent acquirer
// that loses the race gets (false, nil) — not an error.
func (d *DBStore) AcquireChannelLease(ctx context.Context, channel, accountID, holderID string, ttl time.Duration) (bool, error) {
	now := time.Now()
	expires := now.Add(ttl)
	if d.dialect == "postgres" {
		// ON CONFLICT updates the row only when the previous holder's
		// lease has expired OR we already hold it (renew). The WHERE
		// clause is essential — without it, a second instance would
		// steal the lease the moment its INSERT collided.
		res, err := d.db.ExecContext(ctx,
			`INSERT INTO channel_leases (channel, account_id, holder_id, expires_at)
				VALUES ($1, $2, $3, $4)
				ON CONFLICT (channel, account_id) DO UPDATE
				SET holder_id = EXCLUDED.holder_id, expires_at = EXCLUDED.expires_at
				WHERE channel_leases.expires_at < $5 OR channel_leases.holder_id = $3`,
			channel, accountID, holderID, expires, now)
		if err != nil {
			return false, err
		}
		n, _ := res.RowsAffected()
		return n > 0, nil
	}
	// SQLite path: ON CONFLICT DO UPDATE ... WHERE is supported in
	// modernc.org/sqlite (SQLite 3.24+). Same semantics as the PG
	// branch above; placeholder syntax differs.
	res, err := d.db.ExecContext(ctx,
		`INSERT INTO channel_leases (channel, account_id, holder_id, expires_at)
			VALUES (?, ?, ?, ?)
			ON CONFLICT (channel, account_id) DO UPDATE
			SET holder_id = excluded.holder_id, expires_at = excluded.expires_at
			WHERE channel_leases.expires_at < ? OR channel_leases.holder_id = ?`,
		channel, accountID, holderID, expires, now, holderID)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// RenewChannelLease extends an already-held lease. Returns false (not
// an error) when the row's holder_id no longer matches — meaning the
// previous holder's TTL elapsed and a peer took over while we were
// off-cpu. Callers MUST treat false as "stop polling immediately": the
// peer is now driving inbound for this (channel, account_id) pair.
func (d *DBStore) RenewChannelLease(ctx context.Context, channel, accountID, holderID string, ttl time.Duration) (bool, error) {
	expires := time.Now().Add(ttl)
	var res sql.Result
	var err error
	if d.dialect == "postgres" {
		res, err = d.db.ExecContext(ctx,
			`UPDATE channel_leases SET expires_at = $1
				WHERE channel = $2 AND account_id = $3 AND holder_id = $4`,
			expires, channel, accountID, holderID)
	} else {
		res, err = d.db.ExecContext(ctx,
			`UPDATE channel_leases SET expires_at = ?
				WHERE channel = ? AND account_id = ? AND holder_id = ?`,
			expires, channel, accountID, holderID)
	}
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// ReleaseChannelLease voluntarily drops the lease so a peer can pick
// it up on its next acquire attempt without waiting for TTL. Bounded
// by holder_id so a stale Release from an evicted instance can't
// accidentally invalidate the current holder's row.
func (d *DBStore) ReleaseChannelLease(ctx context.Context, channel, accountID, holderID string) error {
	var err error
	if d.dialect == "postgres" {
		_, err = d.db.ExecContext(ctx,
			`DELETE FROM channel_leases WHERE channel = $1 AND account_id = $2 AND holder_id = $3`,
			channel, accountID, holderID)
	} else {
		_, err = d.db.ExecContext(ctx,
			`DELETE FROM channel_leases WHERE channel = ? AND account_id = ? AND holder_id = ?`,
			channel, accountID, holderID)
	}
	return err
}

// --- Projects ---

func (d *DBStore) ListProjects(ctx context.Context, userID, agentID string) ([]ProjectRecord, error) {
	rows, err := d.db.QueryContext(ctx,
		fmt.Sprintf(`SELECT project_id, name, description, workspace_mode, created_at, updated_at FROM projects
			WHERE user_id = %s AND agent_id = %s ORDER BY updated_at DESC`,
			d.ph(1), d.ph(2)),
		userID, agentID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ProjectRecord
	for rows.Next() {
		p := ProjectRecord{UserID: userID, AgentID: agentID}
		if err := rows.Scan(&p.ID, &p.Name, &p.Description, &p.WorkspaceMode, &p.CreatedAt, &p.UpdatedAt); err != nil {
			return nil, err
		}
		if p.WorkspaceMode == "" {
			p.WorkspaceMode = ProjectWorkspaceModeIsolatedSessions
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (d *DBStore) GetProject(ctx context.Context, userID, agentID, projectID string) (*ProjectRecord, error) {
	row := d.db.QueryRowContext(ctx,
		fmt.Sprintf(`SELECT name, description, workspace_mode, created_at, updated_at FROM projects
			WHERE user_id = %s AND agent_id = %s AND project_id = %s`,
			d.ph(1), d.ph(2), d.ph(3)),
		userID, agentID, projectID)
	p := ProjectRecord{UserID: userID, AgentID: agentID, ID: projectID}
	if err := row.Scan(&p.Name, &p.Description, &p.WorkspaceMode, &p.CreatedAt, &p.UpdatedAt); err != nil {
		return nil, scanErr(err)
	}
	if p.WorkspaceMode == "" {
		p.WorkspaceMode = ProjectWorkspaceModeIsolatedSessions
	}
	return &p, nil
}

// SaveProject upserts. created_at is preserved on update; updated_at
// is bumped every write. Empty name is allowed at the row level — the
// HTTP handler enforces non-empty so we don't double-validate here.
func (d *DBStore) SaveProject(ctx context.Context, p *ProjectRecord) error {
	if p.UserID == "" || p.AgentID == "" || p.ID == "" {
		return errors.New("store: SaveProject requires user_id, agent_id, project_id")
	}
	mode := p.WorkspaceMode
	if mode == "" {
		mode = ProjectWorkspaceModeIsolatedSessions
	}
	now := time.Now().UTC()
	// workspace_mode is set once on insert and never overwritten by the
	// conflict path — the mode is immutable after creation, so a
	// name/description edit must not silently flip an existing project's
	// layout.
	if d.dialect == "postgres" {
		_, err := d.db.ExecContext(ctx,
			`INSERT INTO projects (user_id, agent_id, project_id, name, description, workspace_mode, created_at, updated_at)
				VALUES ($1, $2, $3, $4, $5, $6, $7, $7)
				ON CONFLICT (user_id, agent_id, project_id) DO UPDATE
				SET name=$4, description=$5, updated_at=$7`,
			p.UserID, p.AgentID, p.ID, p.Name, p.Description, mode, now)
		return err
	}
	_, err := d.db.ExecContext(ctx,
		`INSERT INTO projects (user_id, agent_id, project_id, name, description, workspace_mode, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT (user_id, agent_id, project_id) DO UPDATE SET
			  name=excluded.name, description=excluded.description, updated_at=excluded.updated_at`,
		p.UserID, p.AgentID, p.ID, p.Name, p.Description, mode, now, now)
	return err
}

// DeleteProject removes the row. Caller must ensure no sessions still
// reference it (via CountProjectSessions); this method does not check
// because the handler decides the policy (block vs cascade) — the
// store stays mechanical.
func (d *DBStore) DeleteProject(ctx context.Context, userID, agentID, projectID string) error {
	_, err := d.db.ExecContext(ctx,
		fmt.Sprintf(`DELETE FROM projects WHERE user_id = %s AND agent_id = %s AND project_id = %s`,
			d.ph(1), d.ph(2), d.ph(3)),
		userID, agentID, projectID)
	return err
}

func (d *DBStore) CountProjectSessions(ctx context.Context, userID, agentID, projectID string) (int, error) {
	row := d.db.QueryRowContext(ctx,
		fmt.Sprintf(`SELECT COUNT(*) FROM sessions WHERE user_id = %s AND agent_id = %s AND project_id = %s`,
			d.ph(1), d.ph(2), d.ph(3)),
		userID, agentID, projectID)
	var n int
	if err := row.Scan(&n); err != nil {
		return 0, err
	}
	return n, nil
}

// parseTimeString tries common time formats that modernc.org/sqlite may
// produce for TIMESTAMP columns (RFC3339, RFC3339Nano, and the Go default
// format that older code paths wrote).
func parseTimeString(s string) time.Time {
	for _, layout := range []string{
		time.RFC3339Nano,
		time.RFC3339,
		"2006-01-02 15:04:05.999999999 -0700 MST",
		"2006-01-02 15:04:05 -0700 MST",
		"2006-01-02T15:04:05",
		"2006-01-02 15:04:05-07:00",
		"2006-01-02 15:04:05",
	} {
		if t, err := time.Parse(layout, s); err == nil {
			return t
		}
	}
	return time.Time{}
}

func scanCronJobs(rows *sql.Rows) ([]CronJobRecord, error) {
	var jobs []CronJobRecord
	for rows.Next() {
		var j CronJobRecord
		var lastRun, nextRun sql.NullTime
		if err := rows.Scan(&j.ID, &j.UserID, &j.AgentID, &j.Name, &j.Type, &j.Schedule, &j.Message, &j.Channel, &j.ChatID, &j.AccountID, &j.Timezone, &j.Enabled, &lastRun, &nextRun, &j.FailureCount, &j.CreatedAt); err != nil {
			return nil, err
		}
		if lastRun.Valid {
			j.LastRun = &lastRun.Time
		}
		if nextRun.Valid {
			j.NextRun = &nextRun.Time
		}
		jobs = append(jobs, j)
	}
	return jobs, rows.Err()
}

// --- Agent goals ---
//
// All goal columns ride together on every CRUD path — mutations happen
// via "read, mutate domain object, write back" rather than partial
// updates. Keeps the per-turn accounting logic in Go rather than
// scattered across UPDATE … SET fragments.
//
// Legacy columns (last_accounted_token_usage / time_used_seconds /
// last_accounted_at / safety_max_iterations / iterations) still exist
// on old SQLite databases — they're not in the current CREATE TABLE
// and the SQL below neither reads nor writes them.
const goalSelectCols = `id, agent_id, session_key, owner_user_id, channel, account_id, chat_id, project_id, objective, status, token_budget, tokens_used, created_at, updated_at`

func (d *DBStore) CreateGoal(ctx context.Context, g *GoalRecord) error {
	if g.AgentID == "" || g.SessionKey == "" {
		return errors.New("store: goal.agent_id and session_key are required")
	}
	if g.OwnerUserID == "" {
		return errors.New("store: goal.owner_user_id is required")
	}
	now := time.Now().UTC()
	if g.CreatedAt.IsZero() {
		g.CreatedAt = now
	}
	if g.UpdatedAt.IsZero() {
		g.UpdatedAt = now
	}
	if g.Status == "" {
		g.Status = "active"
	}
	_, err := d.db.ExecContext(ctx,
		fmt.Sprintf(`INSERT INTO agent_goals (id, agent_id, session_key, owner_user_id, channel, account_id, chat_id, project_id, objective, status, token_budget, tokens_used, created_at, updated_at)
			VALUES (%s, %s, %s, %s, %s, %s, %s, %s, %s, %s, %s, %s, %s, %s)`,
			d.ph(1), d.ph(2), d.ph(3), d.ph(4), d.ph(5), d.ph(6), d.ph(7), d.ph(8), d.ph(9), d.ph(10), d.ph(11), d.ph(12), d.ph(13), d.ph(14)),
		g.ID, g.AgentID, g.SessionKey, g.OwnerUserID,
		g.Channel, g.AccountID, g.ChatID, g.ProjectID,
		g.Objective, g.Status,
		g.TokenBudget, g.TokensUsed, g.CreatedAt, g.UpdatedAt)
	if err != nil {
		if isUniqueViolation(err) {
			return ErrGoalAlreadyExists
		}
		return err
	}
	return nil
}

func (d *DBStore) GetGoalBySession(ctx context.Context, agentID, sessionKey string) (*GoalRecord, error) {
	row := d.db.QueryRowContext(ctx,
		fmt.Sprintf(`SELECT `+goalSelectCols+` FROM agent_goals WHERE agent_id = %s AND session_key = %s`,
			d.ph(1), d.ph(2)),
		agentID, sessionKey)
	return scanGoal(row)
}

func (d *DBStore) UpdateGoal(ctx context.Context, g *GoalRecord) error {
	if g.ID == "" {
		return errors.New("store: goal.id is required for UpdateGoal")
	}
	g.UpdatedAt = time.Now().UTC()
	res, err := d.db.ExecContext(ctx,
		fmt.Sprintf(`UPDATE agent_goals
			SET status = %s, token_budget = %s, tokens_used = %s, updated_at = %s
			WHERE id = %s`,
			d.ph(1), d.ph(2), d.ph(3), d.ph(4), d.ph(5)),
		g.Status, g.TokenBudget, g.TokensUsed, g.UpdatedAt, g.ID)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func (d *DBStore) DeleteGoal(ctx context.Context, goalID string) error {
	_, err := d.db.ExecContext(ctx,
		fmt.Sprintf(`DELETE FROM agent_goals WHERE id = %s`, d.ph(1)), goalID)
	return err
}

// scanGoal reads one row (from QueryRow) into a GoalRecord. Returns
// ErrNotFound (via scanErr) when the query matched nothing.
func scanGoal(row *sql.Row) (*GoalRecord, error) {
	var g GoalRecord
	var tokenBudget sql.NullInt64
	if err := row.Scan(&g.ID, &g.AgentID, &g.SessionKey, &g.OwnerUserID,
		&g.Channel, &g.AccountID, &g.ChatID, &g.ProjectID,
		&g.Objective, &g.Status,
		&tokenBudget, &g.TokensUsed, &g.CreatedAt, &g.UpdatedAt); err != nil {
		return nil, scanErr(err)
	}
	if tokenBudget.Valid {
		g.TokenBudget = &tokenBudget.Int64
	}
	return &g, nil
}

// isUniqueViolation reports whether err is a UNIQUE-constraint
// violation in either Postgres (SQLSTATE 23505) or SQLite (substring
// "UNIQUE constraint failed"). Both drivers expose enough detail in
// the error text to identify this without importing driver packages.
func isUniqueViolation(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	// Postgres lib/pq surfaces "pq: duplicate key value violates unique constraint"
	if strings.Contains(msg, "duplicate key value") {
		return true
	}
	// modernc.org/sqlite reports "UNIQUE constraint failed: <table>.<col>"
	if strings.Contains(msg, "UNIQUE constraint failed") {
		return true
	}
	return false
}

var _ Store = (*DBStore)(nil)
