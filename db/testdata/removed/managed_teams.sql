-- The managed teams' tables as v0.25 created them (teams/manager.go and
-- api/team_workflow.go, at runtime and not in db/schema.go).
CREATE TABLE IF NOT EXISTS managed_teams (id TEXT PRIMARY KEY, project_id TEXT NOT NULL, revision INTEGER NOT NULL, payload TEXT NOT NULL);

CREATE TABLE IF NOT EXISTS team_workflow_evidence (
 agent_id TEXT PRIMARY KEY, team_id TEXT NOT NULL, task_id TEXT NOT NULL,
 workflow_id TEXT NOT NULL, scope_json TEXT NOT NULL, runtime TEXT NOT NULL,
 native_session_id TEXT NOT NULL, model TEXT NOT NULL, effort TEXT NOT NULL,
 usage_known INTEGER NOT NULL DEFAULT 0, revision TEXT NOT NULL, receipt_hash TEXT NOT NULL,
 terminal INTEGER NOT NULL DEFAULT 0, stale INTEGER NOT NULL DEFAULT 0,
 state TEXT NOT NULL, result TEXT NOT NULL, error TEXT NOT NULL);

INSERT INTO managed_teams (id, project_id, revision, payload) VALUES ('team-1', 'proj-1', 1, '{"name":"squad"}');
INSERT INTO team_workflow_evidence (agent_id, team_id, task_id, workflow_id, scope_json, runtime, native_session_id, model, effort, revision, receipt_hash, state, result, error)
VALUES ('agent-1', 'team-1', 'task-1', 'wf-1', '{}', 'codex', 'sess-1', 'gpt', 'high', 'abc', 'hash', 'done', 'ok', '');
