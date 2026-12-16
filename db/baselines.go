package db

import "database/sql"

// GetBaseline returns a stored baseline value by key, or "" when none is stored.
func (d *DB) GetBaseline(key string) (string, error) {
	var value string
	err := d.sql.QueryRow(`SELECT value FROM guardian_baselines WHERE key = ?`, key).Scan(&value)
	if err == sql.ErrNoRows {
		return "", nil
	}
	return value, err
}

// SetBaseline upserts a baseline value.
func (d *DB) SetBaseline(key, value string) error {
	_, err := d.sql.Exec(`
		INSERT INTO guardian_baselines (key, value, updated_at)
		VALUES (?, ?, strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))
		ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`,
		key, value,
	)
	return err
}
