-- The swarm's tables as v0.25 created them (db/schema.go plus the db/db.go migrations
-- that added strategy, strategy_outcome, verifying_since, files, revision_count,
-- rejection_count and revision). Parents come first.
INSERT INTO workflows (id, type, phase, complexity) VALUES ('wf-swarm', 'spec', 'implement', 'complex');

CREATE TABLE IF NOT EXISTS missions (
    id               TEXT PRIMARY KEY,
    workflow_id      TEXT NOT NULL REFERENCES workflows(id) ON DELETE CASCADE,
    title            TEXT NOT NULL,
    status           TEXT NOT NULL DEFAULT 'planning',
    base_branch      TEXT NOT NULL DEFAULT 'main',
    merge_branch     TEXT NOT NULL DEFAULT '',
    strategy         TEXT NOT NULL DEFAULT '',
    strategy_outcome TEXT NOT NULL DEFAULT '{}',
    verifying_since  TEXT NOT NULL DEFAULT '',
    created_at       TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
    updated_at       TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))
);

CREATE TABLE IF NOT EXISTS workers (
    id             TEXT PRIMARY KEY,
    mission_id     TEXT NOT NULL REFERENCES missions(id) ON DELETE CASCADE,
    agent_type     TEXT NOT NULL,
    worktree_path  TEXT NOT NULL DEFAULT '',
    branch_name    TEXT NOT NULL DEFAULT '',
    status         TEXT NOT NULL DEFAULT 'pending',
    session_id     TEXT,
    last_heartbeat TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
    created_at     TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
    updated_at     TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))
);

CREATE INDEX IF NOT EXISTS idx_workers_mission ON workers(mission_id);

CREATE TABLE IF NOT EXISTS tickets (
    id              TEXT PRIMARY KEY,
    mission_id      TEXT NOT NULL REFERENCES missions(id) ON DELETE CASCADE,
    title           TEXT NOT NULL,
    description     TEXT NOT NULL DEFAULT '',
    domain          TEXT NOT NULL DEFAULT 'general',
    priority        INTEGER NOT NULL DEFAULT 100,
    status          TEXT NOT NULL DEFAULT 'pending',
    worker_id       TEXT REFERENCES workers(id),
    depends_on      TEXT NOT NULL DEFAULT '[]',
    result          TEXT NOT NULL DEFAULT '',
    revision_count  INTEGER NOT NULL DEFAULT 0,
    rejection_count INTEGER NOT NULL DEFAULT 0,
    files           TEXT NOT NULL DEFAULT '[]',
    created_at      TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
    updated_at      TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))
);

CREATE INDEX IF NOT EXISTS idx_tickets_mission ON tickets(mission_id);

CREATE TABLE IF NOT EXISTS signals (
    id          TEXT PRIMARY KEY,
    mission_id  TEXT NOT NULL REFERENCES missions(id) ON DELETE CASCADE,
    from_worker TEXT NOT NULL,
    to_worker   TEXT NOT NULL DEFAULT '*',
    type        TEXT NOT NULL,
    payload     TEXT NOT NULL DEFAULT '{}',
    read        INTEGER NOT NULL DEFAULT 0,
    created_at  TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))
);

CREATE INDEX IF NOT EXISTS idx_signals_to      ON signals(to_worker, read);
CREATE INDEX IF NOT EXISTS idx_signals_mission  ON signals(mission_id);

CREATE TABLE IF NOT EXISTS file_reservations (
    id          TEXT PRIMARY KEY,
    mission_id  TEXT NOT NULL REFERENCES missions(id) ON DELETE CASCADE,
    worker_id   TEXT NOT NULL REFERENCES workers(id) ON DELETE CASCADE,
    patterns    TEXT NOT NULL DEFAULT '[]',
    reason      TEXT NOT NULL DEFAULT '',
    created_at  TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))
);

CREATE INDEX IF NOT EXISTS idx_file_reservations_mission ON file_reservations(mission_id);

CREATE TABLE IF NOT EXISTS swarm_checkpoints (
    id          TEXT PRIMARY KEY,
    mission_id  TEXT NOT NULL REFERENCES missions(id) ON DELETE CASCADE,
    progress    INTEGER NOT NULL DEFAULT 0,
    state_json  TEXT NOT NULL DEFAULT '{}',
    created_at  TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))
);

CREATE INDEX IF NOT EXISTS idx_swarm_checkpoints_mission ON swarm_checkpoints(mission_id);

CREATE TABLE IF NOT EXISTS forge_entries (
    id             TEXT PRIMARY KEY,
    mission_id     TEXT NOT NULL REFERENCES missions(id) ON DELETE CASCADE,
    worker_id      TEXT NOT NULL REFERENCES workers(id),
    branch_name    TEXT NOT NULL,
    status         TEXT NOT NULL DEFAULT 'pending',
    conflict_files TEXT NOT NULL DEFAULT '[]',
    merged_at      TEXT,
    created_at     TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))
);

CREATE TABLE IF NOT EXISTS swarm_evidence (
    id          TEXT PRIMARY KEY,
    ticket_id   TEXT NOT NULL,
    mission_id  TEXT NOT NULL,
    type        TEXT NOT NULL,
    content     TEXT NOT NULL DEFAULT '',
    agent       TEXT NOT NULL DEFAULT '',
    verdict     TEXT NOT NULL DEFAULT '',
    revision    TEXT,
    created_at  TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))
);

CREATE INDEX IF NOT EXISTS idx_swarm_evidence_ticket ON swarm_evidence(ticket_id);
CREATE INDEX IF NOT EXISTS idx_swarm_evidence_mission ON swarm_evidence(mission_id);

CREATE TABLE IF NOT EXISTS swarm_guardrails (
    worker_id        TEXT PRIMARY KEY,
    mission_id       TEXT NOT NULL,
    tool_calls       INTEGER NOT NULL DEFAULT 0,
    last_tool        TEXT NOT NULL DEFAULT '',
    repetition_count INTEGER NOT NULL DEFAULT 0,
    started_at       TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
    updated_at       TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))
);

INSERT INTO missions (id, workflow_id, title) VALUES ('m1', 'wf-swarm', 'ship the feature');
INSERT INTO workers (id, mission_id, agent_type) VALUES ('w1', 'm1', 'delivery-backend-engineer');
INSERT INTO tickets (id, mission_id, title, worker_id) VALUES ('t1', 'm1', 'write the handler', 'w1');
INSERT INTO forge_entries (id, mission_id, worker_id, branch_name) VALUES ('f1', 'm1', 'w1', 'swarm/w1');
INSERT INTO signals (id, mission_id, from_worker, type) VALUES ('s1', 'm1', 'w1', 'done');
INSERT INTO file_reservations (id, mission_id, worker_id, patterns) VALUES ('r1', 'm1', 'w1', '["api/*.go"]');
INSERT INTO swarm_checkpoints (id, mission_id, progress) VALUES ('c1', 'm1', 50);
INSERT INTO swarm_evidence (id, ticket_id, mission_id, type, revision) VALUES ('e1', 't1', 'm1', 'test', 'abc123');
INSERT INTO swarm_guardrails (worker_id, mission_id, tool_calls) VALUES ('w1', 'm1', 3);
