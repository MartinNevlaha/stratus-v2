package api

import (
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
