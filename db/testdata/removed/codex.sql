-- The Codex adapter's tables as v0.25 created them (db/schema.go). The role table is
-- the child of workflows, so the parent row comes first.
INSERT INTO workflows (id, type, phase, complexity, state_json) VALUES ('wf-codex', 'spec', 'implement', 'simple', '{"runtime":"codex","session_id":"codex:s1"}');

CREATE TABLE IF NOT EXISTS integration_event_receipts (runtime TEXT NOT NULL,event_key TEXT NOT NULL,PRIMARY KEY(runtime,event_key));

CREATE TABLE IF NOT EXISTS codex_agent_roles (
 workflow_id TEXT NOT NULL,
 session_id TEXT NOT NULL,
 native_agent_id TEXT NOT NULL,
 delivery_role TEXT NOT NULL,
 PRIMARY KEY(workflow_id,session_id,native_agent_id),
    FOREIGN KEY(workflow_id) REFERENCES workflows(id) ON DELETE CASCADE
);

INSERT INTO integration_event_receipts (runtime, event_key) VALUES ('codex', 'receipt-1');
INSERT INTO codex_agent_roles (workflow_id, session_id, native_agent_id, delivery_role) VALUES ('wf-codex', 'codex:s1', 'worker-1', 'delivery-backend-engineer');
