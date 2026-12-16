-- Tables that earlier removals (Evolution, the code analysis, OpenClaw, Insight's
-- scorecards and agent experiments) left behind in existing databases. Current
-- builds do not create them. DDL as the database of a v0.25 install holds it,
-- read from sqlite_master; the rows are made up. Parents come first.

CREATE TABLE IF NOT EXISTS candidates (
    id             TEXT PRIMARY KEY,
    detection_type TEXT    NOT NULL,
    count          INTEGER NOT NULL DEFAULT 1,
    confidence     REAL    NOT NULL DEFAULT 0.5,
    files          TEXT    NOT NULL DEFAULT '[]',
    description    TEXT    NOT NULL,
    status         TEXT    NOT NULL DEFAULT 'pending',
    detected_at    TEXT    NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))
);

CREATE TABLE IF NOT EXISTS proposals (
    id               TEXT PRIMARY KEY,
    candidate_id     TEXT    NOT NULL REFERENCES candidates(id),
    type             TEXT    NOT NULL DEFAULT 'rule',
    title            TEXT    NOT NULL,
    description      TEXT    NOT NULL,
    proposed_content TEXT    NOT NULL DEFAULT '',
    proposed_path    TEXT,
    confidence       REAL    NOT NULL DEFAULT 0.5,
    status           TEXT    NOT NULL DEFAULT 'pending',
    decision         TEXT,
    decided_at       TEXT,
    session_id       TEXT,
    created_at       TEXT    NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))
);

CREATE TABLE IF NOT EXISTS workflow_metrics (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    workflow_id TEXT NOT NULL,
    metric_type TEXT NOT NULL,
    metric_name TEXT NOT NULL,
    metric_value REAL NOT NULL,
    metadata TEXT,
    recorded_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
    FOREIGN KEY (workflow_id) REFERENCES workflows(id) ON DELETE CASCADE
);

CREATE TABLE IF NOT EXISTS openclaw_state (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    last_analysis TEXT NOT NULL,
    next_analysis TEXT NOT NULL,
    patterns_detected INTEGER DEFAULT 0,
    proposals_generated INTEGER DEFAULT 0,
    proposals_accepted INTEGER DEFAULT 0,
    acceptance_rate REAL DEFAULT 0,
    model_version TEXT NOT NULL DEFAULT 'v1',
    config_json TEXT,
    created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
    updated_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M-%fZ', 'now'))
);

CREATE TABLE IF NOT EXISTS openclaw_patterns (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    pattern_type TEXT NOT NULL,
    pattern_name TEXT NOT NULL,
    description TEXT NOT NULL,
    frequency INTEGER DEFAULT 1,
    confidence REAL NOT NULL,
    examples_json TEXT,
    metadata_json TEXT,
    last_seen TEXT NOT NULL,
    first_seen TEXT NOT NULL,
    created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))
);

CREATE TABLE IF NOT EXISTS openclaw_feedback (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    proposal_id TEXT NOT NULL,
    feedback_type TEXT NOT NULL,
    reason TEXT,
    impact_score REAL,
    measured_at TEXT,
    created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
    FOREIGN KEY (proposal_id) REFERENCES proposals(id)
);

CREATE TABLE IF NOT EXISTS openclaw_analyses (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    analysis_type TEXT NOT NULL,
    scope TEXT,
    findings_json TEXT NOT NULL,
    recommendations_json TEXT,
    patterns_found INTEGER DEFAULT 0,
    proposals_created INTEGER DEFAULT 0,
    execution_time_ms INTEGER,
    created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))
);

CREATE TABLE IF NOT EXISTS insight_state (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    last_analysis TEXT NOT NULL,
    next_analysis TEXT NOT NULL,
    patterns_detected INTEGER DEFAULT 0,
    proposals_generated INTEGER DEFAULT 0,
    proposals_accepted INTEGER DEFAULT 0,
    acceptance_rate REAL DEFAULT 0,
    model_version TEXT NOT NULL DEFAULT 'v1',
    config_json TEXT DEFAULT '{}',
    created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
    updated_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))
);

CREATE TABLE IF NOT EXISTS insight_patterns (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    pattern_type TEXT NOT NULL,
    pattern_name TEXT NOT NULL,
    description TEXT NOT NULL,
    frequency INTEGER DEFAULT 1,
    confidence REAL NOT NULL,
    examples_json TEXT DEFAULT '[]',
    metadata_json TEXT DEFAULT '{}',
    last_seen TEXT NOT NULL,
    first_seen TEXT NOT NULL,
    created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))
, severity TEXT NOT NULL DEFAULT 'medium', evidence_json TEXT NOT NULL DEFAULT '{}');

CREATE TABLE IF NOT EXISTS insight_analyses (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    analysis_type TEXT NOT NULL,
    scope TEXT,
    findings_json TEXT NOT NULL DEFAULT '{}',
    recommendations_json TEXT DEFAULT '{}',
    patterns_found INTEGER DEFAULT 0,
    proposals_created INTEGER DEFAULT 0,
    execution_time_ms INTEGER,
    created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))
);

CREATE TABLE IF NOT EXISTS insight_agent_scorecards (
    id TEXT PRIMARY KEY,
    agent_name TEXT NOT NULL,
    window TEXT NOT NULL,
    window_start TEXT NOT NULL,
    window_end TEXT NOT NULL,
    total_runs INTEGER DEFAULT 0,
    success_rate REAL DEFAULT 0,
    failure_rate REAL DEFAULT 0,
    review_pass_rate REAL DEFAULT 0,
    rework_rate REAL DEFAULT 0,
    avg_cycle_time_ms INTEGER DEFAULT 0,
    regression_rate REAL DEFAULT 0,
    confidence_score REAL DEFAULT 0,
    trend TEXT DEFAULT 'stable',
    created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
    updated_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
    UNIQUE(agent_name, window)
);

CREATE TABLE IF NOT EXISTS insight_workflow_scorecards (
    id TEXT PRIMARY KEY,
    workflow_type TEXT NOT NULL,
    window TEXT NOT NULL,
    window_start TEXT NOT NULL,
    window_end TEXT NOT NULL,
    total_runs INTEGER DEFAULT 0,
    completion_rate REAL DEFAULT 0,
    failure_rate REAL DEFAULT 0,
    review_rejection_rate REAL DEFAULT 0,
    rework_rate REAL DEFAULT 0,
    avg_duration_ms INTEGER DEFAULT 0,
    confidence_score REAL DEFAULT 0,
    trend TEXT DEFAULT 'stable',
    created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
    updated_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
    UNIQUE(workflow_type, window)
);

CREATE TABLE IF NOT EXISTS insight_routing_recommendations (
    id TEXT PRIMARY KEY,
    workflow_type TEXT NOT NULL,
    recommendation_type TEXT NOT NULL,
    recommended_agent TEXT,
    current_agent TEXT,
    confidence REAL NOT NULL,
    risk_level TEXT NOT NULL DEFAULT 'medium',
    reason TEXT NOT NULL,
    evidence TEXT NOT NULL DEFAULT '{}',
    observations INTEGER DEFAULT 0,
    created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))
);

CREATE TABLE IF NOT EXISTS insight_workflow_metrics (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    workflow_id TEXT NOT NULL,
    workflow_type TEXT NOT NULL,
    task_type TEXT,
    agents_used_json TEXT DEFAULT '[]',
    retry_count INTEGER DEFAULT 0,
    cycle_time_ms INTEGER DEFAULT 0,
    success_rate REAL DEFAULT 0,
    review_fail_rate REAL DEFAULT 0,
    analysis_window TEXT NOT NULL,
    computed_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
    UNIQUE(workflow_id, analysis_window)
);

CREATE TABLE IF NOT EXISTS insight_agent_candidates (
    id                TEXT PRIMARY KEY,
    agent_name        TEXT NOT NULL,
    base_agent        TEXT NOT NULL,
    specialization    TEXT NOT NULL,
    reason            TEXT NOT NULL,
    confidence        REAL NOT NULL DEFAULT 0,
    prompt_diff_json  TEXT NOT NULL DEFAULT '{}',
    status            TEXT NOT NULL DEFAULT 'pending',
    evidence_json     TEXT NOT NULL DEFAULT '{}',
    opportunity_type  TEXT NOT NULL DEFAULT '',
    created_at        TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
    updated_at        TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
    UNIQUE(agent_name)
);

CREATE TABLE IF NOT EXISTS insight_agent_experiments (
    id                TEXT PRIMARY KEY,
    candidate_id      TEXT NOT NULL REFERENCES insight_agent_candidates(id) ON DELETE CASCADE,
    candidate_agent   TEXT NOT NULL,
    baseline_agent    TEXT NOT NULL,
    traffic_percent   REAL NOT NULL DEFAULT 10,
    status            TEXT NOT NULL DEFAULT 'running',
    sample_size       INTEGER NOT NULL DEFAULT 100,
    runs_candidate    INTEGER NOT NULL DEFAULT 0,
    runs_baseline     INTEGER NOT NULL DEFAULT 0,
    bandit_state_json TEXT NOT NULL DEFAULT '{}',
    started_at        TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
    completed_at      TEXT,
    winner            TEXT,
    created_at        TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
    updated_at        TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))
);

CREATE TABLE IF NOT EXISTS insight_agent_experiment_results (
    id              INTEGER PRIMARY KEY AUTOINCREMENT,
    experiment_id   TEXT NOT NULL REFERENCES insight_agent_experiments(id) ON DELETE CASCADE,
    workflow_id     TEXT NOT NULL,
    task_type       TEXT NOT NULL DEFAULT '',
    used_candidate  INTEGER NOT NULL DEFAULT 0,
    success         INTEGER NOT NULL DEFAULT 0,
    cycle_time_ms   INTEGER NOT NULL DEFAULT 0,
    review_passed   INTEGER NOT NULL DEFAULT 0,
    rework_count    INTEGER NOT NULL DEFAULT 0,
    created_at      TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))
);

CREATE TABLE IF NOT EXISTS evolution_runs (
    id                 TEXT PRIMARY KEY,
    trigger_type       TEXT NOT NULL DEFAULT 'scheduled',
    status             TEXT NOT NULL DEFAULT 'running',
    hypotheses_count   INTEGER NOT NULL DEFAULT 0,
    experiments_run    INTEGER NOT NULL DEFAULT 0,
    auto_applied       INTEGER NOT NULL DEFAULT 0,
    proposals_created  INTEGER NOT NULL DEFAULT 0,
    wiki_pages_updated INTEGER NOT NULL DEFAULT 0,
    duration_ms        INTEGER NOT NULL DEFAULT 0,
    timeout_ms         INTEGER NOT NULL DEFAULT 0,
    error_message      TEXT NOT NULL DEFAULT '',
    metadata_json      TEXT NOT NULL DEFAULT '{}',
    started_at         TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
    completed_at       TEXT,
    created_at         TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))
);

CREATE TABLE IF NOT EXISTS evolution_hypotheses (
    id                TEXT PRIMARY KEY,
    run_id            TEXT NOT NULL REFERENCES evolution_runs(id) ON DELETE CASCADE,
    category          TEXT NOT NULL,
    description       TEXT NOT NULL,
    baseline_value    TEXT NOT NULL DEFAULT '{}',
    proposed_value    TEXT NOT NULL DEFAULT '{}',
    metric            TEXT NOT NULL DEFAULT '',
    baseline_metric   REAL NOT NULL DEFAULT 0,
    experiment_metric REAL NOT NULL DEFAULT 0,
    confidence        REAL NOT NULL DEFAULT 0,
    decision          TEXT NOT NULL DEFAULT 'inconclusive',
    decision_reason   TEXT NOT NULL DEFAULT '',
    wiki_page_id      TEXT,
    evidence_json     TEXT NOT NULL DEFAULT '{}',
    created_at        TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))
);

CREATE TABLE IF NOT EXISTS code_analysis_runs (
    id                 TEXT PRIMARY KEY,
    status             TEXT NOT NULL DEFAULT 'running',
    files_scanned      INTEGER NOT NULL DEFAULT 0,
    files_analyzed     INTEGER NOT NULL DEFAULT 0,
    findings_count     INTEGER NOT NULL DEFAULT 0,
    wiki_pages_created INTEGER NOT NULL DEFAULT 0,
    wiki_pages_updated INTEGER NOT NULL DEFAULT 0,
    duration_ms        INTEGER NOT NULL DEFAULT 0,
    tokens_used        INTEGER NOT NULL DEFAULT 0,
    git_commit_hash    TEXT NOT NULL DEFAULT '',
    error_message      TEXT NOT NULL DEFAULT '',
    metadata_json      TEXT NOT NULL DEFAULT '{}',
    started_at         TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
    completed_at       TEXT,
    created_at         TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))
);

CREATE TABLE IF NOT EXISTS code_findings (
    id            TEXT PRIMARY KEY,
    run_id        TEXT NOT NULL REFERENCES code_analysis_runs(id) ON DELETE CASCADE,
    file_path     TEXT NOT NULL,
    category      TEXT NOT NULL,
    severity      TEXT NOT NULL DEFAULT 'info',
    title         TEXT NOT NULL,
    description   TEXT NOT NULL DEFAULT '',
    line_start    INTEGER NOT NULL DEFAULT 0,
    line_end      INTEGER NOT NULL DEFAULT 0,
    confidence    REAL NOT NULL DEFAULT 0,
    suggestion    TEXT NOT NULL DEFAULT '',
    wiki_page_id  TEXT,
    evidence_json TEXT NOT NULL DEFAULT '{}',
    created_at    TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))
, status TEXT NOT NULL DEFAULT 'pending');

CREATE VIRTUAL TABLE IF NOT EXISTS code_findings_fts USING fts5(
    title, description, file_path, suggestion,
    content='code_findings', content_rowid='rowid',
    tokenize='porter unicode61'
);

CREATE TABLE IF NOT EXISTS code_quality_metrics (
    id                        TEXT PRIMARY KEY,
    metric_date               TEXT NOT NULL,
    total_files               INTEGER NOT NULL DEFAULT 0,
    files_analyzed            INTEGER NOT NULL DEFAULT 0,
    findings_total            INTEGER NOT NULL DEFAULT 0,
    findings_by_severity_json TEXT NOT NULL DEFAULT '{}',
    findings_by_category_json TEXT NOT NULL DEFAULT '{}',
    avg_churn_score           REAL NOT NULL DEFAULT 0,
    avg_coverage              REAL NOT NULL DEFAULT 0,
    created_at                TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
    UNIQUE(metric_date)
);

CREATE TABLE IF NOT EXISTS code_file_cache (
    file_path        TEXT PRIMARY KEY,
    git_hash         TEXT NOT NULL,
    last_analyzed_at TEXT NOT NULL,
    last_run_id      TEXT NOT NULL,
    composite_score  REAL NOT NULL DEFAULT 0,
    findings_count   INTEGER NOT NULL DEFAULT 0,
    updated_at       TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))
);

CREATE TRIGGER IF NOT EXISTS code_findings_ai AFTER INSERT ON code_findings BEGIN
    INSERT INTO code_findings_fts(rowid, title, description, file_path, suggestion)
    VALUES (new.rowid, new.title, new.description, new.file_path, new.suggestion);
END;

CREATE TRIGGER IF NOT EXISTS code_findings_au AFTER UPDATE ON code_findings BEGIN
    INSERT INTO code_findings_fts(code_findings_fts, rowid, title, description, file_path, suggestion)
    VALUES ('delete', old.rowid, old.title, old.description, old.file_path, old.suggestion);
    INSERT INTO code_findings_fts(rowid, title, description, file_path, suggestion)
    VALUES (new.rowid, new.title, new.description, new.file_path, new.suggestion);
END;

CREATE TRIGGER IF NOT EXISTS code_findings_ad AFTER DELETE ON code_findings BEGIN
    INSERT INTO code_findings_fts(code_findings_fts, rowid, title, description, file_path, suggestion)
    VALUES ('delete', old.rowid, old.title, old.description, old.file_path, old.suggestion);
END;


INSERT INTO workflows (id, type, phase, complexity) VALUES ('wf-legacy', 'spec', 'implement', 'simple');
INSERT INTO candidates (id, detection_type, description) VALUES ('cand1', 'repeated-edit', 'the same file is edited in every run');
INSERT INTO proposals (id, candidate_id, title, description) VALUES ('rp1', 'cand1', 'Add a rule', 'Add a rule about that file');
INSERT INTO workflow_metrics (workflow_id, metric_type, metric_name, metric_value) VALUES ('wf-legacy', 'duration', 'cycle_ms', 1200);
INSERT INTO openclaw_state (last_analysis, next_analysis) VALUES ('2026-01-01', '2026-01-02');
INSERT INTO openclaw_patterns (pattern_type, pattern_name, description, confidence, last_seen, first_seen) VALUES ('retry', 'retry-loop', 'agents retry the same call', 0.7, '2026-01-02', '2026-01-01');
INSERT INTO openclaw_feedback (proposal_id, feedback_type) VALUES ('rp1', 'accepted');
INSERT INTO openclaw_analyses (analysis_type, findings_json) VALUES ('patterns', '{}');
INSERT INTO insight_state (last_analysis, next_analysis) VALUES ('2026-01-01', '2026-01-02');
INSERT INTO insight_patterns (pattern_type, pattern_name, description, confidence, last_seen, first_seen) VALUES ('retry', 'retry-loop', 'agents retry the same call', 0.7, '2026-01-02', '2026-01-01');
INSERT INTO insight_analyses (analysis_type) VALUES ('patterns');
INSERT INTO insight_agent_scorecards (id, agent_name, window, window_start, window_end) VALUES ('sc1', 'delivery-debugger', '7d', '2026-01-01', '2026-01-08');
INSERT INTO insight_workflow_scorecards (id, workflow_type, window, window_start, window_end) VALUES ('wsc1', 'bug', '7d', '2026-01-01', '2026-01-08');
INSERT INTO insight_routing_recommendations (id, workflow_type, recommendation_type, confidence, reason) VALUES ('rr1', 'bug', 'agent', 0.6, 'fewer retries');
INSERT INTO insight_workflow_metrics (workflow_id, workflow_type, analysis_window) VALUES ('wf-legacy', 'spec', '7d');
INSERT INTO insight_agent_candidates (id, agent_name, base_agent, specialization, reason) VALUES ('ac1', 'delivery-go', 'delivery-backend-engineer', 'go', 'many Go tasks');
INSERT INTO insight_agent_experiments (id, candidate_id, candidate_agent, baseline_agent) VALUES ('ae1', 'ac1', 'delivery-go', 'delivery-backend-engineer');
INSERT INTO insight_agent_experiment_results (experiment_id, workflow_id) VALUES ('ae1', 'wf-legacy');
INSERT INTO evolution_runs (id) VALUES ('run1');
INSERT INTO evolution_hypotheses (id, run_id, category, description) VALUES ('hyp1', 'run1', 'threshold', 'raise the threshold');
INSERT INTO code_analysis_runs (id) VALUES ('car1');
INSERT INTO code_findings (id, run_id, file_path, category, title) VALUES ('cf1', 'car1', 'main.go', 'complexity', 'Long function');
INSERT INTO code_quality_metrics (id, metric_date) VALUES ('cqm1', '2026-01-01');
INSERT INTO code_file_cache (file_path, git_hash, last_analyzed_at, last_run_id) VALUES ('main.go', 'abc123', '2026-01-01', 'car1');
