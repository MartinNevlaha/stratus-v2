-- Guardian's alert table as v0.24 created it (git show 9f4f9ce^:db/schema.go).
CREATE TABLE IF NOT EXISTS guardian_alerts (
    id           INTEGER PRIMARY KEY AUTOINCREMENT,
    type         TEXT NOT NULL,
    severity     TEXT NOT NULL DEFAULT 'info',
    message      TEXT NOT NULL,
    metadata     TEXT NOT NULL DEFAULT '{}',
    dismissed_at TEXT,
    created_at   TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))
);

INSERT INTO guardian_alerts (type, severity, message) VALUES ('coverage_drift', 'warning', 'coverage fell below the baseline');
