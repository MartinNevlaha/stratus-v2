package db

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	_ "modernc.org/sqlite"
)

// DB wraps the SQLite connection with helper methods.
type DB struct {
	sql *sql.DB
}

// Open opens (or creates) the stratus SQLite database at the given path.
func Open(path string) (*DB, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, fmt.Errorf("create data dir: %w", err)
	}
	conn, err := sql.Open("sqlite", path+"?_pragma=journal_mode(WAL)&_pragma=foreign_keys(ON)&_pragma=synchronous(NORMAL)&_pragma=busy_timeout(5000)")
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	// WAL mode supports concurrent readers; allow a small pool so long-running
	// operations (e.g. IndexGovernance on startup) don't starve HTTP handlers.
	// busy_timeout above ensures writers retry instead of returning SQLITE_BUSY.
	conn.SetMaxOpenConns(4)
	db := &DB{sql: conn}
	if err := db.migrate(); err != nil {
		conn.Close()
		return nil, fmt.Errorf("migrate: %w", err)
	}
	return db, nil
}

// Close closes the underlying SQL connection.
func (d *DB) Close() error { return d.sql.Close() }

// SQL returns the raw *sql.DB for advanced usage.
func (d *DB) SQL() *sql.DB { return d.sql }

func (d *DB) migrate() error {
	// Pre-migration: fix daily_metrics schema if the table exists but lacks the
	// workflow_type column. This must run BEFORE d.sql.Exec(schema) because the
	// schema creates an index on daily_metrics(workflow_type); that index creation
	// fails if the column is absent in an existing table.
	if err := d.migrateDailyMetrics(); err != nil {
		return fmt.Errorf("migrate daily_metrics: %w", err)
	}
	if err := d.migrateWikiPagesWorkflowColumns(); err != nil {
		return fmt.Errorf("migrate wiki_pages workflow cols: %w", err)
	}
	if _, err := d.sql.Exec(schema); err != nil {
		return fmt.Errorf("apply schema: %w", err)
	}
	// The schema created wiki_state; move the rows of the old table into it.
	if err := d.migrateGuardianBaselines(); err != nil {
		return fmt.Errorf("migrate guardian_baselines: %w", err)
	}
	// Add columns that may be missing on existing databases.
	// SQLite doesn't support ADD COLUMN IF NOT EXISTS, so we ignore
	// "duplicate column" errors from ALTER TABLE.
	for _, stmt := range migrations {
		if _, err := d.sql.Exec(stmt); err != nil {
			if !isMigrationError(err) {
				return fmt.Errorf("migration: %w", err)
			}
		}
	}
	return nil
}

// migrateDailyMetrics checks whether daily_metrics has the workflow_type column.
// If not, it recreates the table with the new composite unique constraint.
// On fresh installs where the table does not yet exist this is a no-op; the
// schema CREATE TABLE statement will build it correctly.
func (d *DB) migrateDailyMetrics() error {
	var count int
	if err := d.sql.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='daily_metrics'`).Scan(&count); err != nil {
		return err
	}
	if count == 0 {
		return nil // table not yet created; schema will handle it
	}
	var hasColumn bool
	rows, err := d.sql.Query(`PRAGMA table_info(daily_metrics)`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var cid int
		var name, typ string
		var notnull int
		var dflt *string
		var pk int
		if err := rows.Scan(&cid, &name, &typ, &notnull, &dflt, &pk); err != nil {
			return err
		}
		if name == "workflow_type" {
			hasColumn = true
			break
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if hasColumn {
		return nil
	}
	// Recreate table with composite unique key
	stmts := []string{
		`CREATE TABLE IF NOT EXISTS daily_metrics_new (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			metric_date TEXT NOT NULL,
			workflow_type TEXT NOT NULL DEFAULT 'all',
			total_workflows INTEGER DEFAULT 0,
			completed_workflows INTEGER DEFAULT 0,
			avg_workflow_duration_ms INTEGER DEFAULT 0,
			total_tasks INTEGER DEFAULT 0,
			completed_tasks INTEGER DEFAULT 0,
			success_rate REAL DEFAULT 0,
			computed_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
			created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
			UNIQUE(metric_date, workflow_type)
		)`,
		`INSERT OR IGNORE INTO daily_metrics_new (metric_date, workflow_type, total_workflows, completed_workflows, avg_workflow_duration_ms, total_tasks, completed_tasks, success_rate, computed_at)
			SELECT metric_date, 'all', total_workflows, completed_workflows, avg_workflow_duration_ms, total_tasks, completed_tasks, success_rate, computed_at FROM daily_metrics`,
		`DROP TABLE daily_metrics`,
		`ALTER TABLE daily_metrics_new RENAME TO daily_metrics`,
		`CREATE INDEX IF NOT EXISTS idx_daily_metrics_date ON daily_metrics(metric_date)`,
		`CREATE INDEX IF NOT EXISTS idx_daily_metrics_type ON daily_metrics(workflow_type)`,
	}
	for _, stmt := range stmts {
		if _, err := d.sql.Exec(stmt); err != nil {
			return fmt.Errorf("migrate daily_metrics: %w", err)
		}
	}
	return nil
}

// migrateWikiPagesWorkflowColumns adds workflow_id/feature_slug on existing
// wiki_pages tables before the embedded schema runs, since the schema creates
// an index referencing those columns and would fail on pre-existing databases.
func (d *DB) migrateWikiPagesWorkflowColumns() error {
	var count int
	if err := d.sql.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='wiki_pages'`).Scan(&count); err != nil {
		return err
	}
	if count == 0 {
		return nil
	}
	have := map[string]bool{}
	rows, err := d.sql.Query(`PRAGMA table_info(wiki_pages)`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var cid int
		var name, typ string
		var notnull int
		var dflt *string
		var pk int
		if err := rows.Scan(&cid, &name, &typ, &notnull, &dflt, &pk); err != nil {
			return err
		}
		have[name] = true
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if !have["workflow_id"] {
		if _, err := d.sql.Exec(`ALTER TABLE wiki_pages ADD COLUMN workflow_id TEXT`); err != nil {
			return fmt.Errorf("add workflow_id: %w", err)
		}
	}
	if !have["feature_slug"] {
		if _, err := d.sql.Exec(`ALTER TABLE wiki_pages ADD COLUMN feature_slug TEXT`); err != nil {
			return fmt.Errorf("add feature_slug: %w", err)
		}
	}
	return nil
}

// migrations contains ALTER TABLE statements for columns added after the initial schema.
// Each runs on every startup; duplicate-column errors are silently ignored.
var migrations = []string{
	`ALTER TABLE peers ADD COLUMN project_id TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE peers ADD COLUMN project_root TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE messages ADD COLUMN project_id TEXT NOT NULL DEFAULT ''`,
	`CREATE INDEX IF NOT EXISTS idx_peers_project ON peers(project_id)`,
	`ALTER TABLE workflow_agents ADD COLUMN native_agent_id TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE workflow_agents ADD COLUMN turn_id TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE workflow_agents ADD COLUMN review_generation INTEGER NOT NULL DEFAULT 0`,
	`
-- Rebuild FTS5 index with trigram tokenizer
DROP TABLE IF EXISTS docs_fts;
CREATE VIRTUAL TABLE docs_fts USING fts5(
    title, content, doc_type,
    content='docs', content_rowid='id',
    tokenize='trigram'
);
INSERT INTO docs_fts(rowid, title, content, doc_type)
SELECT id, title, content, doc_type FROM docs;
`,
	// wiki second-brain: workflow-scoped pages
	`ALTER TABLE wiki_pages ADD COLUMN workflow_id TEXT`,
	`ALTER TABLE wiki_pages ADD COLUMN feature_slug TEXT`,
	// workflow agents: token totals added after the table first shipped in dev builds
	`ALTER TABLE workflow_agents ADD COLUMN tokens_in INTEGER NOT NULL DEFAULT 0`,
	`ALTER TABLE workflow_agents ADD COLUMN tokens_out INTEGER NOT NULL DEFAULT 0`,
	`CREATE UNIQUE INDEX IF NOT EXISTS wiki_pages_workflow_uniq ON wiki_pages(workflow_id, feature_slug) WHERE workflow_id IS NOT NULL`,
	// claude sessions: the reported model, the Stratus role, overriding variables and usage
	`ALTER TABLE claude_sessions ADD COLUMN model TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE claude_sessions ADD COLUMN role TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE claude_sessions ADD COLUMN overrides TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE claude_sessions ADD COLUMN tokens_in INTEGER NOT NULL DEFAULT 0`,
	`ALTER TABLE claude_sessions ADD COLUMN tokens_out INTEGER NOT NULL DEFAULT 0`,
	// workflow agents: the role launch linked to the agent and the model it ran on
	`ALTER TABLE workflow_agents ADD COLUMN role TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE workflow_agents ADD COLUMN difficulty TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE workflow_agents ADD COLUMN model TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE workflow_agents ADD COLUMN effort TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE workflow_agents ADD COLUMN tool_use_id TEXT NOT NULL DEFAULT ''`,
	// the effort level Claude Code reports (effort.level) for a session's main thread and an agent
	`ALTER TABLE claude_sessions ADD COLUMN effort TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE workflow_agents ADD COLUMN reported_effort TEXT NOT NULL DEFAULT ''`,
	// the context size and cost the status line reports for a session, kept in session_usage when it ends
	`ALTER TABLE claude_sessions ADD COLUMN context_tokens INTEGER NOT NULL DEFAULT 0`,
	`ALTER TABLE claude_sessions ADD COLUMN context_size INTEGER NOT NULL DEFAULT 0`,
	`ALTER TABLE claude_sessions ADD COLUMN cost_usd REAL NOT NULL DEFAULT 0`,
	`ALTER TABLE session_usage ADD COLUMN context_tokens INTEGER NOT NULL DEFAULT 0`,
	`ALTER TABLE session_usage ADD COLUMN cost_usd REAL NOT NULL DEFAULT 0`,
	// the must_fix and should_fix lines of a review agent's verdict (a JSON array), read when its flow ends
	`ALTER TABLE workflow_agents ADD COLUMN findings TEXT NOT NULL DEFAULT '[]'`,
}

func isMigrationError(err error) bool {
	msg := err.Error()
	return strings.Contains(msg, "duplicate column") ||
		strings.Contains(msg, "already exists") ||
		strings.Contains(msg, "no such table") ||
		strings.Contains(msg, "docs_fts")
}
