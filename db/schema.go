package db

const schema = `
PRAGMA journal_mode = WAL;
PRAGMA foreign_keys = ON;
PRAGMA synchronous = NORMAL;

CREATE TABLE IF NOT EXISTS schema_versions (
    version INTEGER PRIMARY KEY,
    applied TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))
);

-- Memory events
CREATE TABLE IF NOT EXISTS events (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    ts         TEXT    NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
    actor      TEXT    NOT NULL DEFAULT 'agent',
    scope      TEXT    NOT NULL DEFAULT 'repo',
    type       TEXT    NOT NULL DEFAULT 'discovery',
    text       TEXT    NOT NULL,
    title      TEXT    NOT NULL DEFAULT '',
    tags       TEXT    NOT NULL DEFAULT '[]',
    refs       TEXT    NOT NULL DEFAULT '{}',
    ttl        TEXT,
    importance REAL    NOT NULL DEFAULT 0.5,
    dedupe_key TEXT    UNIQUE,
    project    TEXT,
    session_id TEXT,
    created_ms INTEGER NOT NULL DEFAULT (CAST((julianday('now') - 2440587.5) * 86400000 AS INTEGER))
);

CREATE INDEX IF NOT EXISTS idx_events_type_id ON events(type, id DESC);

CREATE VIRTUAL TABLE IF NOT EXISTS events_fts USING fts5(
    title, text, tags,
    content='events', content_rowid='id',
    tokenize='porter unicode61'
);

CREATE TRIGGER IF NOT EXISTS events_ai AFTER INSERT ON events BEGIN
    INSERT INTO events_fts(rowid, title, text, tags) VALUES (new.id, new.title, new.text, new.tags);
END;
CREATE TRIGGER IF NOT EXISTS events_au AFTER UPDATE ON events BEGIN
    INSERT INTO events_fts(events_fts, rowid, title, text, tags) VALUES ('delete', old.id, old.title, old.text, old.tags);
    INSERT INTO events_fts(rowid, title, text, tags) VALUES (new.id, new.title, new.text, new.tags);
END;
CREATE TRIGGER IF NOT EXISTS events_ad AFTER DELETE ON events BEGIN
    INSERT INTO events_fts(events_fts, rowid, title, text, tags) VALUES ('delete', old.id, old.title, old.text, old.tags);
END;

-- Sessions
CREATE TABLE IF NOT EXISTS sessions (
    id                 INTEGER PRIMARY KEY AUTOINCREMENT,
    content_session_id TEXT    NOT NULL,
    project            TEXT    NOT NULL DEFAULT '',
    initial_prompt     TEXT,
    started_at         TEXT    NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))
);

-- Governance docs (markdown chunks)
CREATE TABLE IF NOT EXISTS docs (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    file_path   TEXT    NOT NULL,
    chunk_index INTEGER NOT NULL DEFAULT 0,
    title       TEXT    NOT NULL DEFAULT '',
    content     TEXT    NOT NULL,
    doc_type    TEXT    NOT NULL DEFAULT 'project',
    file_hash   TEXT    NOT NULL,
    project     TEXT    NOT NULL DEFAULT '',
    indexed_at  TEXT    NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
    UNIQUE(file_path, chunk_index)
);

CREATE VIRTUAL TABLE IF NOT EXISTS docs_fts USING fts5(
    title, content, doc_type,
    content='docs', content_rowid='id',
    tokenize='trigram'
);

CREATE TRIGGER IF NOT EXISTS docs_ai AFTER INSERT ON docs BEGIN
    INSERT INTO docs_fts(rowid, title, content, doc_type) VALUES (new.id, new.title, new.content, new.doc_type);
END;
CREATE TRIGGER IF NOT EXISTS docs_au AFTER UPDATE ON docs BEGIN
    INSERT INTO docs_fts(docs_fts, rowid, title, content, doc_type) VALUES ('delete', old.id, old.title, old.content, old.doc_type);
    INSERT INTO docs_fts(rowid, title, content, doc_type) VALUES (new.id, new.title, new.content, new.doc_type);
END;
CREATE TRIGGER IF NOT EXISTS docs_ad AFTER DELETE ON docs BEGIN
    INSERT INTO docs_fts(docs_fts, rowid, title, content, doc_type) VALUES ('delete', old.id, old.title, old.content, old.doc_type);
END;

-- Orchestration workflows (replaces spec-state.json + bug-state.json)
CREATE TABLE IF NOT EXISTS workflows (
    id         TEXT PRIMARY KEY,
    type       TEXT NOT NULL DEFAULT 'spec',
    phase      TEXT NOT NULL DEFAULT 'plan',
    complexity TEXT NOT NULL DEFAULT 'simple',
    state_json TEXT NOT NULL DEFAULT '{}',
    created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
    updated_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))
);

-- Codex no longer runs workflows: close the ones it left open. Their history stays.
UPDATE workflows SET state_json = json_set(state_json, '$.aborted', json('true'))
 WHERE json_extract(state_json, '$.runtime') = 'codex'
   AND COALESCE(json_extract(state_json, '$.aborted'), 0) = 0
   AND phase <> 'complete';

-- The Codex adapter logged its hook activity as memory events; nothing reads them now.
DELETE FROM events WHERE type = 'codex_activity';

-- Removed features: swarm and managed teams. Their data goes with them.
DROP TABLE IF EXISTS forge_entries;
DROP TABLE IF EXISTS file_reservations;
DROP TABLE IF EXISTS swarm_evidence;
DROP TABLE IF EXISTS swarm_guardrails;
DROP TABLE IF EXISTS swarm_checkpoints;
DROP TABLE IF EXISTS signals;
DROP TABLE IF EXISTS tickets;
DROP TABLE IF EXISTS workers;
DROP TABLE IF EXISTS missions;
DROP TABLE IF EXISTS team_workflow_evidence;
DROP TABLE IF EXISTS managed_teams;

-- The Codex adapter's tables. The role table is the child of workflows, so it goes first.
DROP TABLE IF EXISTS codex_agent_roles;
DROP TABLE IF EXISTS integration_event_receipts;

-- The shared task board. messages.task_id stays as a plain column for the history.
DROP TABLE IF EXISTS shared_tasks;

-- The removed Guardian monitor stored its alerts here.
DROP TABLE IF EXISTS guardian_alerts;

-- Key/value baselines (e.g. the wiki's wiki_last_head_sha). The table
-- keeps the name the removed Guardian gave it so existing databases keep their rows.
CREATE TABLE IF NOT EXISTS guardian_baselines (
    key        TEXT PRIMARY KEY,
    value      TEXT NOT NULL,
    updated_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))
);

-- Daily aggregated metrics
CREATE TABLE IF NOT EXISTS daily_metrics (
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
);

CREATE INDEX IF NOT EXISTS idx_daily_metrics_date ON daily_metrics(metric_date);
CREATE INDEX IF NOT EXISTS idx_daily_metrics_type ON daily_metrics(workflow_type);

-- Removed features: Insight and its family, and tables earlier removals left behind.
DROP TABLE IF EXISTS insight_experiment_results;
DROP TABLE IF EXISTS insight_workflow_experiments;
DROP TABLE IF EXISTS insight_workflow_candidates;
DROP TABLE IF EXISTS pi_feature_proposals;
DROP TABLE IF EXISTS pi_feature_gaps;
DROP TABLE IF EXISTS pi_market_features;
DROP TABLE IF EXISTS pi_project_features;
DROP TABLE IF EXISTS pi_projects;
DROP TABLE IF EXISTS insight_trajectory_patterns;
DROP TABLE IF EXISTS insight_trajectories;
DROP TABLE IF EXISTS insight_problem_stats;
DROP TABLE IF EXISTS insight_solution_patterns;
DROP TABLE IF EXISTS insight_artifacts;
DROP TABLE IF EXISTS insight_events;
DROP TABLE IF EXISTS insight_feedback;
DROP TABLE IF EXISTS insight_proposals;
DROP TABLE IF EXISTS insight_agent_experiment_results;
DROP TABLE IF EXISTS insight_agent_experiments;
DROP TABLE IF EXISTS insight_agent_candidates;
DROP TABLE IF EXISTS evolution_hypotheses;
DROP TABLE IF EXISTS evolution_runs;
DROP TABLE IF EXISTS insight_state;
DROP TABLE IF EXISTS insight_patterns;
DROP TABLE IF EXISTS insight_analyses;
DROP TABLE IF EXISTS insight_agent_scorecards;
DROP TABLE IF EXISTS insight_workflow_scorecards;
DROP TABLE IF EXISTS insight_routing_recommendations;
DROP TABLE IF EXISTS insight_workflow_metrics;
DROP TRIGGER IF EXISTS code_findings_ai;
DROP TRIGGER IF EXISTS code_findings_au;
DROP TRIGGER IF EXISTS code_findings_ad;
DROP TABLE IF EXISTS code_findings_fts;
DROP TABLE IF EXISTS code_findings;
DROP TABLE IF EXISTS code_analysis_runs;
DROP TABLE IF EXISTS code_quality_metrics;
DROP TABLE IF EXISTS code_file_cache;
DROP TABLE IF EXISTS openclaw_feedback;
DROP TABLE IF EXISTS openclaw_state;
DROP TABLE IF EXISTS openclaw_patterns;
DROP TABLE IF EXISTS openclaw_analyses;
DROP TABLE IF EXISTS proposals;
DROP TABLE IF EXISTS candidates;
DROP TABLE IF EXISTS workflow_metrics;

-- Wiki: Pages (LLM-generated knowledge pages)
CREATE TABLE IF NOT EXISTS wiki_pages (
    id               TEXT PRIMARY KEY,
    page_type        TEXT NOT NULL DEFAULT 'summary',
    title            TEXT NOT NULL,
    content          TEXT NOT NULL DEFAULT '',
    status           TEXT NOT NULL DEFAULT 'draft',
    staleness_score  REAL NOT NULL DEFAULT 0,
    source_hashes_json TEXT NOT NULL DEFAULT '[]',
    tags_json        TEXT NOT NULL DEFAULT '[]',
    metadata_json    TEXT NOT NULL DEFAULT '{}',
    generated_by     TEXT NOT NULL DEFAULT 'ingest',
    version          INTEGER NOT NULL DEFAULT 1,
    workflow_id      TEXT,
    feature_slug     TEXT,
    created_at       TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
    updated_at       TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))
);

CREATE INDEX IF NOT EXISTS idx_wiki_pages_type ON wiki_pages(page_type);
CREATE INDEX IF NOT EXISTS idx_wiki_pages_status ON wiki_pages(status);
CREATE INDEX IF NOT EXISTS idx_wiki_pages_staleness ON wiki_pages(staleness_score DESC);
CREATE INDEX IF NOT EXISTS idx_wiki_pages_updated ON wiki_pages(updated_at DESC);
CREATE UNIQUE INDEX IF NOT EXISTS wiki_pages_workflow_uniq ON wiki_pages(workflow_id, feature_slug) WHERE workflow_id IS NOT NULL;

CREATE VIRTUAL TABLE IF NOT EXISTS wiki_pages_fts USING fts5(
    title, content, tags_json,
    content='wiki_pages', content_rowid='rowid',
    tokenize='porter unicode61'
);

CREATE TRIGGER IF NOT EXISTS wiki_pages_ai AFTER INSERT ON wiki_pages BEGIN
    INSERT INTO wiki_pages_fts(rowid, title, content, tags_json)
    VALUES (new.rowid, new.title, new.content, new.tags_json);
END;
CREATE TRIGGER IF NOT EXISTS wiki_pages_au AFTER UPDATE ON wiki_pages BEGIN
    INSERT INTO wiki_pages_fts(wiki_pages_fts, rowid, title, content, tags_json)
    VALUES ('delete', old.rowid, old.title, old.content, old.tags_json);
    INSERT INTO wiki_pages_fts(rowid, title, content, tags_json)
    VALUES (new.rowid, new.title, new.content, new.tags_json);
END;
CREATE TRIGGER IF NOT EXISTS wiki_pages_ad AFTER DELETE ON wiki_pages BEGIN
    INSERT INTO wiki_pages_fts(wiki_pages_fts, rowid, title, content, tags_json)
    VALUES ('delete', old.rowid, old.title, old.content, old.tags_json);
END;

-- Wiki: Links (cross-references between pages)
CREATE TABLE IF NOT EXISTS wiki_links (
    id           TEXT PRIMARY KEY,
    from_page_id TEXT NOT NULL REFERENCES wiki_pages(id) ON DELETE CASCADE,
    to_page_id   TEXT NOT NULL REFERENCES wiki_pages(id) ON DELETE CASCADE,
    link_type    TEXT NOT NULL DEFAULT 'related',
    strength     REAL NOT NULL DEFAULT 0.5,
    created_at   TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
    UNIQUE(from_page_id, to_page_id, link_type)
);

CREATE INDEX IF NOT EXISTS idx_wiki_links_from ON wiki_links(from_page_id);
CREATE INDEX IF NOT EXISTS idx_wiki_links_to ON wiki_links(to_page_id);

-- Wiki: Page References (citations to raw sources)
CREATE TABLE IF NOT EXISTS wiki_page_refs (
    id          TEXT PRIMARY KEY,
    page_id     TEXT NOT NULL REFERENCES wiki_pages(id) ON DELETE CASCADE,
    source_type TEXT NOT NULL,
    source_id   TEXT NOT NULL,
    excerpt     TEXT NOT NULL DEFAULT '',
    created_at  TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
    UNIQUE(page_id, source_type, source_id)
);

CREATE INDEX IF NOT EXISTS idx_wiki_refs_page ON wiki_page_refs(page_id);
CREATE INDEX IF NOT EXISTS idx_wiki_refs_source ON wiki_page_refs(source_type, source_id);

-- LLM token usage tracking
CREATE TABLE IF NOT EXISTS llm_token_usage (
    id            INTEGER PRIMARY KEY AUTOINCREMENT,
    date          TEXT    NOT NULL,
    subsystem     TEXT    NOT NULL,
    input_tokens  INTEGER NOT NULL DEFAULT 0,
    output_tokens INTEGER NOT NULL DEFAULT 0,
    requests      INTEGER NOT NULL DEFAULT 0,
    created_at    TEXT    NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))
);

CREATE UNIQUE INDEX IF NOT EXISTS idx_llm_usage_date_sub
    ON llm_token_usage(date, subsystem);

-- Workflow agents: subagents observed by hooks inside spec/bug workflows
CREATE TABLE IF NOT EXISTS workflow_agents (
 review_generation INTEGER NOT NULL DEFAULT 0,
    native_agent_id TEXT NOT NULL DEFAULT '',
    turn_id TEXT NOT NULL DEFAULT '',
    id              TEXT PRIMARY KEY,
    workflow_id     TEXT NOT NULL,
    session_id      TEXT NOT NULL DEFAULT '',
    agent_type      TEXT NOT NULL DEFAULT '',
    phase           TEXT NOT NULL DEFAULT '',
    task_index      INTEGER,
    status          TEXT NOT NULL DEFAULT 'running',
    started_at      TEXT NOT NULL,
    ended_at        TEXT NOT NULL DEFAULT '',
    last_activity   TEXT NOT NULL,
    tool_calls      INTEGER NOT NULL DEFAULT 0,
    last_tool       TEXT NOT NULL DEFAULT '',
    files           TEXT NOT NULL DEFAULT '[]',
    transcript_path TEXT NOT NULL DEFAULT '',
    verdict         TEXT NOT NULL DEFAULT '',
    must_fix        INTEGER NOT NULL DEFAULT 0,
    should_fix      INTEGER NOT NULL DEFAULT 0,
    suggestion      INTEGER NOT NULL DEFAULT 0,
    tokens_in       INTEGER NOT NULL DEFAULT 0,
    tokens_out      INTEGER NOT NULL DEFAULT 0,
    role            TEXT NOT NULL DEFAULT '',
    difficulty      TEXT NOT NULL DEFAULT '',
    model           TEXT NOT NULL DEFAULT '',
    effort          TEXT NOT NULL DEFAULT '',
    tool_use_id     TEXT NOT NULL DEFAULT '',
    reported_effort TEXT NOT NULL DEFAULT '',
    findings        TEXT NOT NULL DEFAULT '[]'
);

CREATE INDEX IF NOT EXISTS idx_workflow_agents_workflow ON workflow_agents(workflow_id);
CREATE INDEX IF NOT EXISTS idx_workflow_agents_status ON workflow_agents(status);

-- Workflow logs: per-tool-call activity feed for a workflow
CREATE TABLE IF NOT EXISTS workflow_logs (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    workflow_id TEXT NOT NULL DEFAULT '',
    session_id  TEXT NOT NULL DEFAULT '',
    ts          TEXT NOT NULL,
    tool_name   TEXT NOT NULL,
    summary     TEXT NOT NULL DEFAULT '',
    created_ms  INTEGER NOT NULL DEFAULT 0
);

CREATE INDEX IF NOT EXISTS idx_workflow_logs_workflow ON workflow_logs(workflow_id, id);
CREATE INDEX IF NOT EXISTS idx_workflow_logs_session ON workflow_logs(session_id, id);
-- Comms: cross-runtime agent messaging (Claude Code, Codex)
CREATE TABLE IF NOT EXISTS peers (
    session_key  TEXT PRIMARY KEY,
    runtime      TEXT NOT NULL,
    handle       TEXT NOT NULL UNIQUE,
    project      TEXT NOT NULL DEFAULT '',
    started_at   TEXT NOT NULL,
    last_seen_at TEXT NOT NULL,
    ended_at     TEXT
);
-- OpenCode support was removed: forget its sessions.
DELETE FROM peers WHERE session_key LIKE 'opencode:%';

CREATE TABLE IF NOT EXISTS messages (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    from_key   TEXT NOT NULL,
    to_spec    TEXT NOT NULL,
    kind       TEXT NOT NULL DEFAULT 'text',
    body       TEXT NOT NULL,
    task_id    INTEGER,
    created_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS message_recipients (
    message_id   INTEGER NOT NULL REFERENCES messages(id) ON DELETE CASCADE,
    session_key  TEXT NOT NULL,
    delivered_at TEXT,
    PRIMARY KEY (message_id, session_key)
);

CREATE INDEX IF NOT EXISTS idx_message_recipients_inbox ON message_recipients(session_key, delivered_at);

CREATE TABLE IF NOT EXISTS claude_sessions (
    session_id      TEXT PRIMARY KEY,
    terminal_id     TEXT NOT NULL DEFAULT '',
    state           TEXT NOT NULL DEFAULT 'idle',
    waiting_type    TEXT NOT NULL DEFAULT '',
    message         TEXT NOT NULL DEFAULT '',
    error           TEXT NOT NULL DEFAULT '',
    permission_mode TEXT NOT NULL DEFAULT '',
    started_at      TEXT NOT NULL,
    updated_at      TEXT NOT NULL,
    model           TEXT NOT NULL DEFAULT '',
    role            TEXT NOT NULL DEFAULT '',
    overrides       TEXT NOT NULL DEFAULT '',
    tokens_in       INTEGER NOT NULL DEFAULT 0,
    tokens_out      INTEGER NOT NULL DEFAULT 0,
    effort          TEXT NOT NULL DEFAULT '',
    context_tokens  INTEGER NOT NULL DEFAULT 0,
    context_size    INTEGER NOT NULL DEFAULT 0,
    cost_usd        REAL NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_claude_sessions_terminal ON claude_sessions(terminal_id);

-- Token usage of each session as last read from its transcript; kept after the session ends.
CREATE TABLE IF NOT EXISTS session_usage (
    session_id TEXT PRIMARY KEY,
    role       TEXT NOT NULL DEFAULT '',
    model      TEXT NOT NULL DEFAULT '',
    flow_id    TEXT NOT NULL DEFAULT '',
    tokens_in  INTEGER NOT NULL DEFAULT 0,
    tokens_out INTEGER NOT NULL DEFAULT 0,
    updated_at TEXT NOT NULL,
    context_tokens INTEGER NOT NULL DEFAULT 0,
    cost_usd   REAL NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_session_usage_updated ON session_usage(updated_at);

-- Calls of Stratus's own MCP tools per UTC day, counted from the hook tool events.
CREATE TABLE IF NOT EXISTS tool_calls (
    day   TEXT NOT NULL,
    tool  TEXT NOT NULL,
    calls INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (day, tool)
);

CREATE TABLE IF NOT EXISTS flows (
    id           TEXT PRIMARY KEY,
    status       TEXT NOT NULL DEFAULT 'running',
    lead_session TEXT NOT NULL DEFAULT '',
    plan_rel     TEXT NOT NULL DEFAULT '',
    design_rel   TEXT NOT NULL DEFAULT '',
    state_json   TEXT NOT NULL DEFAULT '{}',
    created_at   TEXT NOT NULL,
    updated_at   TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_flows_status ON flows(status);

CREATE TABLE IF NOT EXISTS flow_sessions (
    flow_id     TEXT NOT NULL,
    session_id  TEXT NOT NULL,
    attached_at TEXT NOT NULL,
    PRIMARY KEY (flow_id, session_id)
);
CREATE INDEX IF NOT EXISTS idx_flow_sessions_session ON flow_sessions(session_id);
`
