-- The shared task board as v0.25 created it (db/schema.go plus the project_id column
-- of the migration in db/db.go). Nothing references the table: messages.task_id is a
-- plain column kept for history.
CREATE TABLE IF NOT EXISTS shared_tasks (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    title       TEXT NOT NULL,
    description TEXT NOT NULL DEFAULT '',
    status      TEXT NOT NULL DEFAULT 'open',
    created_by  TEXT NOT NULL,
    assignee    TEXT,
    result      TEXT NOT NULL DEFAULT '',
    created_at  TEXT NOT NULL,
    updated_at  TEXT NOT NULL,
    project_id  TEXT NOT NULL DEFAULT ''
);

INSERT INTO shared_tasks (title, description, status, created_by, created_at, updated_at) VALUES ('Add index', '', 'open', 'user', '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z');
