package api

import (
	"testing"

	"github.com/MartinNevlaha/stratus-v2/db"
)

func setupTestDB(t *testing.T) *db.DB {
	database, err := db.Open(":memory:")
	if err != nil {
		t.Fatalf("Failed to open test database: %v", err)
	}
	return database
}
