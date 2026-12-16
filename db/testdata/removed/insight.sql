-- Insight and its family as v0.25 created them (db/schema.go before this removal).
-- insight_feedback belongs to the same family but only older databases had it; it sits
-- here because its parent, insight_proposals, must exist for the row to hold under
-- foreign keys. Parents come first.

CREATE TABLE IF NOT EXISTS insight_events (
    id         TEXT PRIMARY KEY,
    type       TEXT NOT NULL,
    timestamp  TEXT NOT NULL,
    source     TEXT NOT NULL,
    payload    TEXT NOT NULL DEFAULT '{}',
    created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))
);

CREATE TABLE IF NOT EXISTS insight_proposals (
    id                TEXT PRIMARY KEY,
    type              TEXT NOT NULL,
    status            TEXT NOT NULL DEFAULT 'detected',
    title             TEXT NOT NULL,
    description       TEXT NOT NULL,
    confidence        REAL NOT NULL,
    risk_level        TEXT NOT NULL DEFAULT 'medium',
    source_pattern_id TEXT NOT NULL,
    evidence          TEXT NOT NULL DEFAULT '{}',
    recommendation    TEXT NOT NULL DEFAULT '{}',
    decision_reason   TEXT,
    created_at        TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
    updated_at        TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
    -- Evolution-loop dual-write columns (additive, nullable for backward compat):
    wiki_page_id      TEXT NULL REFERENCES wiki_pages(id),
    idempotency_hash  TEXT NULL,   -- sha256 hex (64 chars): sha256(category+"\n"+normalize(title)+"\n"+sorted signal_refs)
    last_seen_at      INTEGER NULL, -- unix seconds; updated instead of re-inserting when hash matches
    signal_refs       TEXT NOT NULL DEFAULT '[]' -- JSON array: file paths, symbol names, commit hashes
);

CREATE TABLE IF NOT EXISTS insight_feedback (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    proposal_id TEXT NOT NULL,
    feedback_type TEXT NOT NULL,
    reason TEXT,
    impact_score REAL,
    measured_at TEXT,
    created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
    FOREIGN KEY (proposal_id) REFERENCES insight_proposals(id)
);

CREATE TABLE IF NOT EXISTS insight_artifacts (
    id                 TEXT PRIMARY KEY,
    workflow_id        TEXT NOT NULL,
    task_type          TEXT NOT NULL DEFAULT '',
    workflow_type      TEXT NOT NULL DEFAULT '',
    repo_type          TEXT NOT NULL DEFAULT '',
    problem_class      TEXT NOT NULL DEFAULT '',
    agents_used_json   TEXT NOT NULL DEFAULT '[]',
    root_cause         TEXT NOT NULL DEFAULT '',
    solution_pattern   TEXT NOT NULL DEFAULT '',
    files_changed_json TEXT NOT NULL DEFAULT '[]',
    review_result      TEXT NOT NULL DEFAULT '',
    cycle_time_minutes INTEGER DEFAULT 0,
    success            INTEGER DEFAULT 0,
    metadata_json      TEXT NOT NULL DEFAULT '{}',
    created_at         TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))
);

CREATE TABLE IF NOT EXISTS insight_solution_patterns (
    id                      TEXT PRIMARY KEY,
    problem_class           TEXT NOT NULL,
    solution_pattern        TEXT NOT NULL,
    repo_type               TEXT NOT NULL DEFAULT '',
    success_rate            REAL DEFAULT 0,
    occurrence_count        INTEGER DEFAULT 0,
    example_artifacts_json  TEXT NOT NULL DEFAULT '[]',
    confidence              REAL DEFAULT 0,
    first_seen              TEXT NOT NULL,
    last_seen               TEXT NOT NULL,
    created_at              TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
    updated_at              TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
    UNIQUE(problem_class, solution_pattern, repo_type)
);

CREATE TABLE IF NOT EXISTS insight_problem_stats (
    id                  TEXT PRIMARY KEY,
    problem_class       TEXT NOT NULL,
    repo_type           TEXT NOT NULL DEFAULT '',
    best_agent          TEXT NOT NULL DEFAULT '',
    best_workflow       TEXT NOT NULL DEFAULT '',
    success_rate        REAL DEFAULT 0,
    occurrence_count    INTEGER DEFAULT 0,
    avg_cycle_time      INTEGER DEFAULT 0,
    agents_success_json TEXT NOT NULL DEFAULT '{}',
    created_at          TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
    updated_at          TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
    UNIQUE(problem_class, repo_type)
);

CREATE TABLE IF NOT EXISTS insight_trajectories (
    id                  TEXT PRIMARY KEY,
    workflow_id         TEXT NOT NULL,
    task_type           TEXT NOT NULL DEFAULT '',
    repo_type           TEXT NOT NULL DEFAULT '',
    workflow_type       TEXT NOT NULL DEFAULT '',
    steps_json          TEXT NOT NULL DEFAULT '[]',
    step_count          INTEGER NOT NULL DEFAULT 0,
    final_result        TEXT NOT NULL DEFAULT '',
    cycle_time_minutes  INTEGER DEFAULT 0,
    started_at          TEXT NOT NULL,
    completed_at        TEXT,
    created_at          TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))
);

CREATE TABLE IF NOT EXISTS insight_trajectory_patterns (
    id                       TEXT PRIMARY KEY,
    problem_type             TEXT NOT NULL,
    repo_type                TEXT NOT NULL DEFAULT '',
    optimal_agent_sequence_json TEXT NOT NULL DEFAULT '[]',
    success_rate             REAL NOT NULL DEFAULT 0,
    occurrence_count         INTEGER NOT NULL DEFAULT 1,
    avg_cycle_time_minutes   INTEGER DEFAULT 0,
    example_trajectory_ids_json TEXT NOT NULL DEFAULT '[]',
    confidence               REAL NOT NULL DEFAULT 0,
    created_at               TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
    updated_at               TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
    UNIQUE(problem_type, repo_type)
);

CREATE TABLE IF NOT EXISTS insight_workflow_candidates (
    id                      TEXT PRIMARY KEY,
    workflow_name           TEXT NOT NULL,
    task_type               TEXT NOT NULL,
    repo_type               TEXT NOT NULL DEFAULT '',
    base_workflow           TEXT NOT NULL,
    steps_json              TEXT NOT NULL DEFAULT '[]',
    phase_transitions_json  TEXT NOT NULL DEFAULT '{}',
    confidence              REAL NOT NULL DEFAULT 0,
    status                  TEXT NOT NULL DEFAULT 'candidate',
    source_pattern_id       TEXT,
    created_at              TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
    updated_at              TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))
);

CREATE TABLE IF NOT EXISTS insight_workflow_experiments (
    id                TEXT PRIMARY KEY,
    candidate_id      TEXT NOT NULL REFERENCES insight_workflow_candidates(id) ON DELETE CASCADE,
    baseline_workflow TEXT NOT NULL,
    traffic_percent   REAL NOT NULL DEFAULT 10,
    status            TEXT NOT NULL DEFAULT 'running',
    sample_size       INTEGER NOT NULL DEFAULT 100,
    runs_candidate    INTEGER NOT NULL DEFAULT 0,
    runs_baseline     INTEGER NOT NULL DEFAULT 0,
    bandit_state_json TEXT NOT NULL DEFAULT '{}',
    started_at        TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
    completed_at      TEXT,
    created_at        TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
    updated_at        TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))
);

CREATE TABLE IF NOT EXISTS insight_experiment_results (
    id              INTEGER PRIMARY KEY AUTOINCREMENT,
    experiment_id   TEXT NOT NULL REFERENCES insight_workflow_experiments(id) ON DELETE CASCADE,
    workflow_id     TEXT NOT NULL,
    used_candidate  INTEGER NOT NULL DEFAULT 0,
    success         INTEGER NOT NULL DEFAULT 0,
    cycle_time_min  INTEGER NOT NULL DEFAULT 0,
    retry_count     INTEGER NOT NULL DEFAULT 0,
    review_passes   INTEGER NOT NULL DEFAULT 0,
    created_at      TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))
);

CREATE TABLE IF NOT EXISTS pi_projects (
    id              TEXT PRIMARY KEY,
    name            TEXT NOT NULL,
    path            TEXT NOT NULL,
    domain          TEXT NOT NULL DEFAULT '',
    domain_confidence REAL DEFAULT 0,
    readme_hash     TEXT,
    last_analyzed   TEXT,
    created_at      TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
    updated_at      TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))
);

CREATE TABLE IF NOT EXISTS pi_project_features (
    id              TEXT PRIMARY KEY,
    project_id      TEXT NOT NULL REFERENCES pi_projects(id) ON DELETE CASCADE,
    feature_name    TEXT NOT NULL,
    feature_type    TEXT NOT NULL DEFAULT 'capability',
    description     TEXT NOT NULL DEFAULT '',
    evidence_json   TEXT NOT NULL DEFAULT '{}',
    confidence      REAL DEFAULT 0.5,
    source          TEXT NOT NULL DEFAULT 'code_analysis',
    detected_at     TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
    UNIQUE(project_id, feature_name)
);

CREATE TABLE IF NOT EXISTS pi_market_features (
    id              TEXT PRIMARY KEY,
    domain          TEXT NOT NULL,
    feature_name    TEXT NOT NULL,
    feature_type    TEXT NOT NULL DEFAULT 'capability',
    prevalence      REAL DEFAULT 0,
    importance      REAL DEFAULT 0.5,
    sources_json    TEXT NOT NULL DEFAULT '[]',
    discovered_at   TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
    UNIQUE(domain, feature_name)
);

CREATE TABLE IF NOT EXISTS pi_feature_gaps (
    id              TEXT PRIMARY KEY,
    project_id      TEXT NOT NULL REFERENCES pi_projects(id) ON DELETE CASCADE,
    feature_name    TEXT NOT NULL,
    gap_type        TEXT NOT NULL DEFAULT 'missing',
    impact_score    REAL DEFAULT 0,
    complexity_score REAL DEFAULT 0,
    strategic_fit   REAL DEFAULT 0,
    confidence      REAL DEFAULT 0,
    reasoning       TEXT NOT NULL DEFAULT '',
    status          TEXT NOT NULL DEFAULT 'identified',
    created_at      TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))
);

CREATE TABLE IF NOT EXISTS pi_feature_proposals (
    id                      TEXT PRIMARY KEY,
    project_id              TEXT NOT NULL REFERENCES pi_projects(id) ON DELETE CASCADE,
    gap_id                  TEXT REFERENCES pi_feature_gaps(id),
    feature_name            TEXT NOT NULL,
    title                   TEXT NOT NULL,
    description             TEXT NOT NULL,
    rationale               TEXT NOT NULL,
    impact_score            INTEGER NOT NULL DEFAULT 5,
    complexity_score        INTEGER NOT NULL DEFAULT 5,
    strategic_fit           REAL DEFAULT 0.5,
    confidence              REAL DEFAULT 0,
    evidence_json           TEXT NOT NULL DEFAULT '{}',
    implementation_hints_json TEXT NOT NULL DEFAULT '[]',
    status                  TEXT NOT NULL DEFAULT 'proposed',
    workflow_id             TEXT,
    created_at              TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
    updated_at              TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))
);

INSERT INTO insight_events (id, type, timestamp, source) VALUES ('ev1', 'workflow.completed', '2026-01-01T00:00:00Z', 'orchestration');
INSERT INTO insight_proposals (id, type, title, description, confidence, source_pattern_id) VALUES ('prop1', 'workflow_routing', 'Route bugs to the debugger', 'Bugs go faster with the debugger first', 0.8, 'pat1');
INSERT INTO insight_feedback (proposal_id, feedback_type, reason) VALUES ('prop1', 'accepted', 'looks right');
INSERT INTO insight_artifacts (id, workflow_id) VALUES ('art1', 'wf-1');
INSERT INTO insight_solution_patterns (id, problem_class, solution_pattern, first_seen, last_seen) VALUES ('sp1', 'null-deref', 'guard the pointer', '2026-01-01', '2026-01-02');
INSERT INTO insight_problem_stats (id, problem_class) VALUES ('ps1', 'null-deref');
INSERT INTO insight_trajectories (id, workflow_id, started_at) VALUES ('tr1', 'wf-1', '2026-01-01T00:00:00Z');
INSERT INTO insight_trajectory_patterns (id, problem_type) VALUES ('tp1', 'null-deref');
INSERT INTO insight_workflow_candidates (id, workflow_name, task_type, base_workflow) VALUES ('wc1', 'fast-bug', 'bug', 'bug');
INSERT INTO insight_workflow_experiments (id, candidate_id, baseline_workflow) VALUES ('we1', 'wc1', 'bug');
INSERT INTO insight_experiment_results (experiment_id, workflow_id) VALUES ('we1', 'wf-1');
INSERT INTO pi_projects (id, name, path) VALUES ('pp1', 'demo', '/tmp/demo');
INSERT INTO pi_project_features (id, project_id, feature_name) VALUES ('pf1', 'pp1', 'login');
INSERT INTO pi_market_features (id, domain, feature_name) VALUES ('pm1', 'saas', 'sso');
INSERT INTO pi_feature_gaps (id, project_id, feature_name) VALUES ('pg1', 'pp1', 'sso');
INSERT INTO pi_feature_proposals (id, project_id, gap_id, feature_name, title, description, rationale) VALUES ('pr1', 'pp1', 'pg1', 'sso', 'Add SSO', 'Single sign-on', 'customers ask for it');
