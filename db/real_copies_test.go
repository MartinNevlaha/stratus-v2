package db

import (
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// keptTables are the tables of kept features whose rows the migration must keep. The
// schema const deletes two kinds of rows of removed features on purpose; deletedWhere
// repeats its predicate so the test expects exactly those rows to go.
var keptTables = []struct{ name, deletedWhere string }{
	{"workflows", ""},
	{"wiki_pages", ""},
	{"events", "type = 'codex_activity'"},      // the Codex adapter's activity log
	{"peers", "session_key LIKE 'opencode:%'"}, // OpenCode sessions
	{"messages", ""},
}

// TestMigrate_RealDatabaseCopies runs the migration on copies of real databases: every
// *.db in the folder STRATUS_DB_COPIES names. Each copy is copied again into a temporary
// folder first, so the test never changes the files it is given. After two Opens no table
// of a testdata/removed fixture may be left, and the kept tables must hold the same rows.
func TestMigrate_RealDatabaseCopies(t *testing.T) {
	dir := os.Getenv("STRATUS_DB_COPIES")
	if dir == "" {
		t.Skip("STRATUS_DB_COPIES does not name a folder of database copies")
	}
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		t.Skipf("STRATUS_DB_COPIES=%q is not a folder", dir)
	}
	copies, err := filepath.Glob(filepath.Join(dir, "*.db"))
	if err != nil {
		t.Fatalf("list copies: %v", err)
	}
	if len(copies) == 0 {
		t.Fatalf("no *.db in %s", dir)
	}

	fixtures, err := filepath.Glob(filepath.Join("testdata", "removed", "*.sql"))
	if err != nil {
		t.Fatalf("list fixtures: %v", err)
	}
	var removed []string
	for _, fixture := range fixtures {
		script, err := os.ReadFile(fixture)
		if err != nil {
			t.Fatalf("read fixture: %v", err)
		}
		for _, m := range createTableRe.FindAllStringSubmatch(string(script), -1) {
			removed = append(removed, m[1])
		}
	}
	if len(removed) == 0 {
		t.Fatal("the fixtures in testdata/removed name no table")
	}

	for _, src := range copies {
		t.Run(filepath.Base(src), func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "stratus.db")
			copyFile(t, src, path)

			raw, err := sql.Open("sqlite", path)
			if err != nil {
				t.Fatalf("open copy: %v", err)
			}
			before := make([]tableCount, len(keptTables))
			for i, table := range keptTables {
				before[i] = countRows(t, raw, table.name, table.deletedWhere)
			}
			if err := raw.Close(); err != nil {
				t.Fatalf("close copy: %v", err)
			}

			first, err := Open(path)
			if err != nil {
				t.Fatalf("first open: %v", err)
			}
			if err := first.Close(); err != nil {
				t.Fatalf("close first: %v", err)
			}
			second, err := Open(path)
			if err != nil {
				t.Fatalf("second open: %v", err)
			}
			defer second.Close()

			for _, name := range removed {
				var found string
				err := second.sql.QueryRow(`SELECT name FROM sqlite_master WHERE type = 'table' AND name = ?`, name).Scan(&found)
				if err == nil {
					t.Errorf("table %s survived the migration", name)
				} else if !errors.Is(err, sql.ErrNoRows) {
					t.Errorf("look up table %s: %v", name, err)
				}
			}

			var summary []string
			for i, table := range keptTables {
				after := countRows(t, second.sql, table.name, "")
				want := before[i].rows - before[i].deleted
				if after.rows != want {
					t.Errorf("%s has %d rows after the migration, want %d (%d before, %d deleted on purpose)",
						table.name, after.rows, want, before[i].rows, before[i].deleted)
				}
				line := fmt.Sprintf("%s %d->%d", table.name, before[i].rows, after.rows)
				if before[i].deleted > 0 {
					line += fmt.Sprintf(" (%d deleted on purpose)", before[i].deleted)
				}
				if !before[i].existed {
					line += " (created)"
				}
				summary = append(summary, line)
			}
			t.Log(strings.Join(summary, ", "))
		})
	}
}

// tableCount is a table's row count and how many of those rows the migration deletes.
type tableCount struct {
	existed       bool
	rows, deleted int
}

// countRows counts a table's rows, and those matching deletedWhere when it is set.
// A table the database does not have yet counts as empty.
func countRows(t *testing.T, conn *sql.DB, name, deletedWhere string) tableCount {
	t.Helper()
	var n int
	if err := conn.QueryRow(`SELECT count(*) FROM sqlite_master WHERE type = 'table' AND name = ?`, name).Scan(&n); err != nil {
		t.Fatalf("look up table %s: %v", name, err)
	}
	if n == 0 {
		return tableCount{}
	}
	c := tableCount{existed: true}
	if err := conn.QueryRow(`SELECT count(*) FROM ` + name).Scan(&c.rows); err != nil {
		t.Fatalf("count rows of %s: %v", name, err)
	}
	if deletedWhere != "" {
		if err := conn.QueryRow(`SELECT count(*) FROM ` + name + ` WHERE ` + deletedWhere).Scan(&c.deleted); err != nil {
			t.Fatalf("count rows of %s the migration deletes: %v", name, err)
		}
	}
	return c
}

// copyFile copies src to dst.
func copyFile(t *testing.T, src, dst string) {
	t.Helper()
	in, err := os.Open(src)
	if err != nil {
		t.Fatalf("open %s: %v", src, err)
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		t.Fatalf("create %s: %v", dst, err)
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		t.Fatalf("copy %s: %v", src, err)
	}
	if err := out.Close(); err != nil {
		t.Fatalf("close %s: %v", dst, err)
	}
}
