package db

import (
	"database/sql"
	"path/filepath"
	"testing"
)

const oldBaselinesDDL = `CREATE TABLE guardian_baselines (
	key        TEXT PRIMARY KEY,
	value      TEXT NOT NULL,
	updated_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))
)`

// seedOldDatabase creates a database file that holds only the old table with
// the given rows (key, value, updated_at) and optionally a wiki_state table.
func seedOldDatabase(t *testing.T, path string, withWikiState bool, stmts ...string) {
	t.Helper()
	conn, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatalf("open raw sqlite: %v", err)
	}
	defer conn.Close()
	all := []string{oldBaselinesDDL}
	if withWikiState {
		all = append(all, `CREATE TABLE wiki_state (
			key TEXT PRIMARY KEY, value TEXT NOT NULL,
			updated_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')))`)
	}
	all = append(all, stmts...)
	for _, s := range all {
		if _, err := conn.Exec(s); err != nil {
			t.Fatalf("seed %q: %v", s, err)
		}
	}
}

func tableExists(t *testing.T, d *DB, name string) bool {
	t.Helper()
	var n int
	if err := d.sql.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name=?`, name).Scan(&n); err != nil {
		t.Fatalf("sqlite_master: %v", err)
	}
	return n > 0
}

func TestMigrate_MovesGuardianBaselinesToWikiState(t *testing.T) {
	path := filepath.Join(t.TempDir(), "stratus.db")
	seedOldDatabase(t, path, false,
		`INSERT INTO guardian_baselines (key, value, updated_at) VALUES ('wiki_last_head_sha', 'abc', '2026-01-02T03:04:05.000Z')`)

	d, err := Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer d.Close()

	got, err := d.GetWikiState("wiki_last_head_sha")
	if err != nil {
		t.Fatalf("GetWikiState: %v", err)
	}
	if got != "abc" {
		t.Errorf("wiki_last_head_sha = %q, want abc", got)
	}
	var updatedAt string
	if err := d.sql.QueryRow(`SELECT updated_at FROM wiki_state WHERE key='wiki_last_head_sha'`).Scan(&updatedAt); err != nil {
		t.Fatalf("read updated_at: %v", err)
	}
	if updatedAt != "2026-01-02T03:04:05.000Z" {
		t.Errorf("updated_at = %q, want the old row's", updatedAt)
	}
	if tableExists(t, d, "guardian_baselines") {
		t.Error("guardian_baselines still exists after migration")
	}
}

func TestMigrate_KeepsTheNewerWikiState(t *testing.T) {
	path := filepath.Join(t.TempDir(), "stratus.db")
	seedOldDatabase(t, path, true,
		`INSERT INTO guardian_baselines (key, value) VALUES ('wiki_last_head_sha', 'abc')`,
		`INSERT INTO guardian_baselines (key, value) VALUES ('other', 'x')`,
		`INSERT INTO wiki_state (key, value) VALUES ('wiki_last_head_sha', 'new')`)

	d, err := Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer d.Close()

	if got, _ := d.GetWikiState("wiki_last_head_sha"); got != "new" {
		t.Errorf("wiki_last_head_sha = %q, want new", got)
	}
	if got, _ := d.GetWikiState("other"); got != "x" {
		t.Errorf("other = %q, want x (rows missing from wiki_state are copied)", got)
	}
	if tableExists(t, d, "guardian_baselines") {
		t.Error("guardian_baselines still exists after migration")
	}
}

func TestMigrate_FreshDatabaseHasNoGuardianTable(t *testing.T) {
	d, err := Open(filepath.Join(t.TempDir(), "stratus.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer d.Close()
	if tableExists(t, d, "guardian_baselines") {
		t.Error("fresh database has guardian_baselines")
	}
	if !tableExists(t, d, "wiki_state") {
		t.Error("fresh database has no wiki_state")
	}
}

func TestMigrate_SecondOpenIsNoOp(t *testing.T) {
	path := filepath.Join(t.TempDir(), "stratus.db")
	seedOldDatabase(t, path, false,
		`INSERT INTO guardian_baselines (key, value) VALUES ('wiki_last_head_sha', 'abc')`)

	d, err := Open(path)
	if err != nil {
		t.Fatalf("first Open: %v", err)
	}
	if err := d.SetWikiState("wiki_last_head_sha", "newer"); err != nil {
		t.Fatalf("SetWikiState: %v", err)
	}
	d.Close()

	d, err = Open(path)
	if err != nil {
		t.Fatalf("second Open: %v", err)
	}
	defer d.Close()
	if got, _ := d.GetWikiState("wiki_last_head_sha"); got != "newer" {
		t.Errorf("wiki_last_head_sha = %q after second Open, want newer", got)
	}
}

func TestWikiState_SetThenGet(t *testing.T) {
	d := openTestDB(t)
	got, err := d.GetWikiState("missing")
	if err != nil || got != "" {
		t.Fatalf("GetWikiState(missing) = %q, %v; want \"\", nil", got, err)
	}
	if err := d.SetWikiState("k", "v1"); err != nil {
		t.Fatalf("SetWikiState: %v", err)
	}
	if err := d.SetWikiState("k", "v2"); err != nil {
		t.Fatalf("SetWikiState overwrite: %v", err)
	}
	if got, _ := d.GetWikiState("k"); got != "v2" {
		t.Errorf("k = %q, want v2", got)
	}
}

// Two processes (serve and refresh) can open the same old database together: the one that loses
// the race finds the table already moved and must not fail.
func TestMigrate_TableMovedByAnotherProcessIsNoError(t *testing.T) {
	d := openTestDB(t)
	if _, err := d.sql.Exec(oldBaselinesDDL); err != nil {
		t.Fatalf("create old table: %v", err)
	}
	// The other process finishes between this one's look-up and its copy.
	beforeBaselinesMove = func() {
		if _, err := d.sql.Exec(`DROP TABLE guardian_baselines`); err != nil {
			t.Errorf("drop old table: %v", err)
		}
	}
	t.Cleanup(func() { beforeBaselinesMove = func() {} })

	if err := d.migrateGuardianBaselines(); err != nil {
		t.Errorf("migrateGuardianBaselines = %v, want nil: the table is gone because it was moved", err)
	}
}

func TestMigrate_CopyErrorWithTheTableStillThereIsReported(t *testing.T) {
	d := openTestDB(t)
	if _, err := d.sql.Exec(oldBaselinesDDL); err != nil {
		t.Fatalf("create old table: %v", err)
	}
	if _, err := d.sql.Exec(`DROP TABLE wiki_state`); err != nil {
		t.Fatalf("drop wiki_state: %v", err)
	}
	if err := d.migrateGuardianBaselines(); err == nil {
		t.Error("migrateGuardianBaselines = nil, want the copy error: the old table still exists")
	}
}
