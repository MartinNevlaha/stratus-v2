package db

import (
	"database/sql"
	"os"
	"path/filepath"
	"regexp"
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
