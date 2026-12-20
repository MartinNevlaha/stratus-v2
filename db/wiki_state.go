package db

import (
	"database/sql"
	"errors"
	"fmt"
)

// GetWikiState returns a stored wiki state value by key, or "" when none is stored.
func (d *DB) GetWikiState(key string) (string, error) {
	var value string
	err := d.sql.QueryRow(`SELECT value FROM wiki_state WHERE key = ?`, key).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("get wiki state %q: %w", key, err)
	}
	return value, nil
}

// SetWikiState upserts a wiki state value.
func (d *DB) SetWikiState(key, value string) error {
	_, err := d.sql.Exec(`
		INSERT INTO wiki_state (key, value, updated_at)
		VALUES (?, ?, strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))
		ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`,
		key, value,
	)
	if err != nil {
		return fmt.Errorf("set wiki state %q: %w", key, err)
	}
	return nil
}

// migrateGuardianBaselines moves the rows of the removed Guardian's
// guardian_baselines table into wiki_state and drops the old table. Rows
// already in wiki_state win. Copy and drop share one transaction, so a failed
// copy never loses the old table. It must run after the schema created wiki_state.
func (d *DB) migrateGuardianBaselines() error {
	var count int
	if err := d.sql.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='guardian_baselines'`).Scan(&count); err != nil {
		return fmt.Errorf("look up guardian_baselines: %w", err)
	}
	if count == 0 {
		return nil
	}
	beforeBaselinesMove()
	err := d.moveGuardianBaselines()
	if err == nil {
		return nil
	}
	// Another process (serve and refresh open the file together) may have moved the rows between
	// the look-up and the copy: with the old table gone there is nothing left to do.
	if cerr := d.sql.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='guardian_baselines'`).Scan(&count); cerr == nil && count == 0 {
		return nil
	}
	return err
}

// beforeBaselinesMove runs between the look-up of the old table and the move; a test uses it to
// let another process win.
var beforeBaselinesMove = func() {}

// moveGuardianBaselines copies the old table's rows and drops it in one transaction.
func (d *DB) moveGuardianBaselines() error {
	tx, err := d.sql.Begin()
	if err != nil {
		return fmt.Errorf("begin: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck // no-op after a successful commit
	if _, err := tx.Exec(`INSERT OR IGNORE INTO wiki_state (key, value, updated_at)
		SELECT key, value, updated_at FROM guardian_baselines`); err != nil {
		return fmt.Errorf("copy rows: %w", err)
	}
	if _, err := tx.Exec(`DROP TABLE guardian_baselines`); err != nil {
		return fmt.Errorf("drop table: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit: %w", err)
	}
	return nil
}
