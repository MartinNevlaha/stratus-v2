// Package planusage keeps the latest subscription limits Claude Code reported to the status line.
// The limits belong to the account, so one file in the shared data dir serves every project.
package planusage

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

// FileName is the file in the data dir that holds the latest Usage.
const FileName = "plan_usage.json"

// Window is one limit window: the percent used (0–100) and when it resets, in Unix seconds.
type Window struct {
	UsedPercentage float64 `json:"used_percentage"`
	ResetsAt       float64 `json:"resets_at"`
}

// Usage is the five-hour and the weekly window; either is nil when Claude Code did not report it.
type Usage struct {
	FiveHour  *Window   `json:"five_hour"`
	SevenDay  *Window   `json:"seven_day"`
	UpdatedAt time.Time `json:"updated_at"`
}

// Save writes u to dir through a temporary file, so a reader never sees half of it.
func Save(dir string, u Usage) error {
	data, err := json.Marshal(u)
	if err != nil {
		return fmt.Errorf("encode plan usage: %w", err)
	}
	tmp, err := os.CreateTemp(dir, FileName+".*")
	if err != nil {
		return fmt.Errorf("create plan usage temp file: %w", err)
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return fmt.Errorf("write plan usage: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close plan usage temp file: %w", err)
	}
	if err := os.Rename(tmp.Name(), filepath.Join(dir, FileName)); err != nil {
		return fmt.Errorf("replace plan usage: %w", err)
	}
	return nil
}

// Load reads the Usage saved in dir; without a file it returns the zero Usage.
func Load(dir string) (Usage, error) {
	data, err := os.ReadFile(filepath.Join(dir, FileName))
	if errors.Is(err, fs.ErrNotExist) {
		return Usage{}, nil
	}
	if err != nil {
		return Usage{}, fmt.Errorf("read plan usage: %w", err)
	}
	var u Usage
	if err := json.Unmarshal(data, &u); err != nil {
		return Usage{}, fmt.Errorf("decode plan usage: %w", err)
	}
	return u, nil
}
