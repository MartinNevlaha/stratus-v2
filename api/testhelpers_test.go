package api

import (
	"path/filepath"
	"testing"

	"github.com/MartinNevlaha/stratus-v2/db"
	"github.com/MartinNevlaha/stratus-v2/terminal"
)

func setupTestDB(t *testing.T) *db.DB {
	database, err := db.Open(":memory:")
	if err != nil {
		t.Fatalf("Failed to open test database: %v", err)
	}
	return database
}

// setupFileTestDB opens a file-backed database in a temp folder. A test that sends concurrent
// requests needs it: every pooled connection of ":memory:" is a separate, empty database.
func setupFileTestDB(t *testing.T) *db.DB {
	t.Helper()
	database, err := db.Open(filepath.Join(t.TempDir(), "stratus.db"))
	if err != nil {
		t.Fatalf("Failed to open test database: %v", err)
	}
	t.Cleanup(func() { _ = database.Close() })
	return database
}

// newTestTerminal returns a terminal manager whose holder sockets go to a new
// temp folder.
func newTestTerminal(t *testing.T) *terminal.Manager {
	t.Helper()
	m, err := terminal.NewManager(t.TempDir())
	if err != nil {
		t.Fatalf("terminal manager: %v", err)
	}
	return m
}
