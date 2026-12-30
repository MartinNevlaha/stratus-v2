package db

import (
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"testing"
)

// createTableRe finds the table names a fixture creates. It also matches virtual tables.
var createTableRe = regexp.MustCompile(`(?i)CREATE\s+(?:VIRTUAL\s+)?TABLE\s+(?:IF\s+NOT\s+EXISTS\s+)?["\x60\[]?(\w+)`)

// TestMigrate_DropsRemovedFeatureTables replays every fixture in testdata/removed
// (the old CREATE TABLE statements plus rows) into a database that was already
// opened once, and requires that the next Open drops those tables without error.
// Each removal task adds one fixture; parents come first so that foreign keys hold.
func TestMigrate_DropsRemovedFeatureTables(t *testing.T) {
	fixtures, err := filepath.Glob(filepath.Join("testdata", "removed", "*.sql"))
	if err != nil {
		t.Fatalf("list fixtures: %v", err)
	}
	if len(fixtures) == 0 {
		t.Fatal("no fixtures in testdata/removed")
	}
	for _, fixture := range fixtures {
		t.Run(filepath.Base(fixture), func(t *testing.T) {
			script, err := os.ReadFile(fixture)
			if err != nil {
				t.Fatalf("read fixture: %v", err)
			}
			var tables []string
			for _, m := range createTableRe.FindAllStringSubmatch(string(script), -1) {
				tables = append(tables, m[1])
			}
			if len(tables) == 0 {
				t.Fatalf("fixture %s creates no table", fixture)
			}

			path := filepath.Join(t.TempDir(), "state.db")
			first, err := Open(path)
			if err != nil {
				t.Fatalf("first open: %v", err)
			}
			if err := first.Close(); err != nil {
				t.Fatalf("close first: %v", err)
			}

			// Same DSN as Open, including foreign_keys(ON), so the fixture's rows
			// are bound by the same constraints as production data.
			raw, err := sql.Open("sqlite", path+"?_pragma=journal_mode(WAL)&_pragma=foreign_keys(ON)&_pragma=synchronous(NORMAL)&_pragma=busy_timeout(5000)")
			if err != nil {
				t.Fatalf("open fixture connection: %v", err)
			}
			if _, err := raw.Exec(string(script)); err != nil {
				raw.Close()
				t.Fatalf("run fixture: %v", err)
			}
			if err := raw.Close(); err != nil {
				t.Fatalf("close fixture connection: %v", err)
			}

			second, err := Open(path)
			if err != nil {
				t.Fatalf("open after fixture: %v", err)
			}
			for _, name := range tables {
				var found string
				err := second.sql.QueryRow(`SELECT name FROM sqlite_master WHERE type = 'table' AND name = ?`, name).Scan(&found)
				if err == nil {
					t.Errorf("table %s survived the migration", name)
				} else if err != sql.ErrNoRows {
					t.Errorf("look up table %s: %v", name, err)
				}
			}
			if err := second.Close(); err != nil {
				t.Fatalf("close second: %v", err)
			}

			third, err := Open(path)
			if err != nil {
				t.Fatalf("third open: %v", err)
			}
			third.Close()
		})
	}
}

// TestMigrate_KeepsOpenCodePeers requires that the next Open keeps the peers of
// OpenCode sessions ("opencode:<id>"): the schema runs at every start, and they are live.
func TestMigrate_KeepsOpenCodePeers(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.db")
	first, err := Open(path)
	if err != nil {
		t.Fatalf("first open: %v", err)
	}
	if _, err := first.sql.Exec(`INSERT INTO peers (session_key, runtime, handle, started_at, last_seen_at) VALUES
		('opencode:a', 'opencode', 'opencode-aaaa', '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z'),
		('0b7c1f52-claude-session', 'claude-code', 'claude-bbbb', '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z')`); err != nil {
		t.Fatalf("insert peers: %v", err)
	}
	if err := first.Close(); err != nil {
		t.Fatalf("close first: %v", err)
	}

	second, err := Open(path)
	if err != nil {
		t.Fatalf("second open: %v", err)
	}
	defer second.Close()
	rows, err := second.sql.Query(`SELECT session_key FROM peers ORDER BY session_key`)
	if err != nil {
		t.Fatalf("list peers: %v", err)
	}
	defer rows.Close()
	var keys []string
	for rows.Next() {
		var key string
		if err := rows.Scan(&key); err != nil {
			t.Fatalf("scan peer: %v", err)
		}
		keys = append(keys, key)
	}
	if want := []string{"0b7c1f52-claude-session", "opencode:a"}; !slices.Equal(keys, want) {
		t.Errorf("peers after migration = %v, want %v", keys, want)
	}
}

// TestMigrate_AbortsOpenCodexWorkflows requires that the next Open aborts the open
// workflows Codex owned, and leaves everything else as it was: the history of Codex
// workflows that already ended and the workflows of Claude Code.
func TestMigrate_AbortsOpenCodexWorkflows(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.db")
	first, err := Open(path)
	if err != nil {
		t.Fatalf("first open: %v", err)
	}
	rows := []struct{ id, phase, state string }{
		{"codex-open", "implement", `{"runtime":"codex","session_id":"codex:s1","title":"open"}`},
		{"codex-aborted", "implement", `{"runtime":"codex","aborted":true,"title":"aborted"}`},
		{"codex-complete", "complete", `{"runtime":"codex","title":"complete"}`},
		{"claude-open", "implement", `{"session_id":"s2","title":"claude"}`},
	}
	for _, r := range rows {
		if _, err := first.sql.Exec(`INSERT INTO workflows (id, type, phase, complexity, state_json) VALUES (?, 'spec', ?, 'simple', ?)`, r.id, r.phase, r.state); err != nil {
			t.Fatalf("insert %s: %v", r.id, err)
		}
	}
	if err := first.Close(); err != nil {
		t.Fatalf("close first: %v", err)
	}

	second, err := Open(path)
	if err != nil {
		t.Fatalf("second open: %v", err)
	}
	defer second.Close()
	for _, r := range rows {
		var got string
		if err := second.sql.QueryRow(`SELECT state_json FROM workflows WHERE id = ?`, r.id).Scan(&got); err != nil {
			t.Fatalf("read %s: %v", r.id, err)
		}
		if r.id != "codex-open" {
			if got != r.state {
				t.Errorf("%s changed: %s, want %s", r.id, got, r.state)
			}
			continue
		}
		var state map[string]any
		if err := json.Unmarshal([]byte(got), &state); err != nil {
			t.Fatalf("decode %s: %v (%s)", r.id, err, got)
		}
		if state["aborted"] != true || state["title"] != "open" || state["session_id"] != "codex:s1" {
			t.Errorf("codex-open = %s, want aborted with its other fields kept", got)
		}
	}
	third, err := Open(path)
	if err != nil {
		t.Fatalf("third open: %v", err)
	}
	third.Close()
}

// TestMigrate_DeletesCodexActivityEvents requires that the next Open deletes the
// "codex_activity" memory events the Codex adapter wrote, from the full-text index too,
// and keeps every other event.
func TestMigrate_DeletesCodexActivityEvents(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.db")
	first, err := Open(path)
	if err != nil {
		t.Fatalf("first open: %v", err)
	}
	if _, err := first.sql.Exec(`INSERT INTO events (actor, scope, type, text, title, tags, refs, importance) VALUES
		('hook', 'repo', 'codex_activity', '{"kind":"tool","summary":"zebrafinch"}', 'tool', '[]', '{"runtime":"codex"}', 0.1),
		('agent', 'repo', 'decision', 'zebrafinch decision kept', 'Decision', '[]', '{}', 0.5)`); err != nil {
		t.Fatalf("insert events: %v", err)
	}
	if err := first.Close(); err != nil {
		t.Fatalf("close first: %v", err)
	}

	second, err := Open(path)
	if err != nil {
		t.Fatalf("second open: %v", err)
	}
	defer second.Close()
	for query, want := range map[string]string{
		`SELECT group_concat(type) FROM events`: "decision",
		`SELECT group_concat(e.type) FROM events_fts f JOIN events e ON e.id = f.rowid WHERE events_fts MATCH 'zebrafinch'`: "decision",
	} {
		var got sql.NullString
		if err := second.sql.QueryRow(query).Scan(&got); err != nil {
			t.Fatalf("%s: %v", query, err)
		}
		if got.String != want {
			t.Errorf("%s = %q, want %q", query, got.String, want)
		}
	}
	// events_fts is an external-content index: a stale row would still match by rowid.
	var hits int
	if err := second.sql.QueryRow(`SELECT count(*) FROM events_fts WHERE events_fts MATCH 'zebrafinch'`).Scan(&hits); err != nil {
		t.Fatalf("count fts hits: %v", err)
	}
	if hits != 1 {
		t.Errorf("events_fts has %d rows for the term, want 1", hits)
	}
}
