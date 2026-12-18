package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/MartinNevlaha/stratus-v2/config"
	"github.com/MartinNevlaha/stratus-v2/hooks"
)

func denialLine(ts time.Time, hook, cwd string) string {
	rec := map[string]any{"ts": ts.UTC().Format(time.RFC3339), "hook": hook, "reason": "r"}
	if cwd != "" {
		rec["cwd"] = cwd
	}
	b, _ := json.Marshal(rec)
	return string(b)
}

func getRoleBlocks(t *testing.T, s *Server) (days int, counts map[string]int) {
	t.Helper()
	w := httptest.NewRecorder()
	s.handleGetRoleBlocks(w, httptest.NewRequest(http.MethodGet, "/api/roles/blocks", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("code = %d body = %s", w.Code, w.Body.String())
	}
	var body struct {
		Days   int            `json:"days"`
		Counts map[string]int `json:"counts"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode %s: %v", w.Body.String(), err)
	}
	return body.Days, body.Counts
}

func TestRoleBlocks_CountsLast30Days(t *testing.T) {
	dataDir, root := t.TempDir(), t.TempDir()
	now := time.Now()
	lines := []string{
		denialLine(now.Add(-time.Hour), "phase_guard", ""),
		denialLine(now.Add(-24*time.Hour), "phase_guard", root),
		denialLine(now.Add(-29*24*time.Hour), "agent_guard", filepath.Join(root, "sub")),
		denialLine(now.Add(-31*24*time.Hour), "agent_guard", ""),            // too old
		denialLine(now.Add(-time.Hour), "release_guard", "/somewhere/else"), // another project
		denialLine(now.Add(-time.Hour), "release_guard", root+"-sibling"),   // sibling, not under root
		"not json at all",
		`{"hook":"phase_guard"}`,                  // no timestamp
		`{"ts":"yesterday","hook":"phase_guard"}`, // unreadable timestamp
		"",
		denialLine(now.Add(-time.Hour), "release_guard", root),
	}
	path := filepath.Join(dataDir, hooks.DenialLogName)
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	s := &Server{projectRoot: root, cfg: &config.Config{DataDir: dataDir}}

	days, counts := getRoleBlocks(t, s)
	if days != 30 {
		t.Errorf("days = %d, want 30", days)
	}
	want := map[string]int{"phase_guard": 2, "agent_guard": 1, "release_guard": 1}
	if fmt.Sprint(counts) != fmt.Sprint(want) {
		t.Errorf("counts = %v, want %v", counts, want)
	}
}

func TestRoleBlocks_NoLogIsEmpty(t *testing.T) {
	s := &Server{projectRoot: t.TempDir(), cfg: &config.Config{DataDir: t.TempDir()}}
	days, counts := getRoleBlocks(t, s)
	if days != 30 || counts == nil || len(counts) != 0 {
		t.Errorf("days = %d counts = %#v, want 30 and an empty map", days, counts)
	}
}

func TestRoleBlocks_SkipsOversizedLine(t *testing.T) {
	dataDir, root := t.TempDir(), t.TempDir()
	now := time.Now()
	lines := []string{
		denialLine(now, "phase_guard", ""),
		strings.Repeat("x", 3<<20), // a corrupt region without a newline
		denialLine(now, "phase_guard", ""),
		denialLine(now, "agent_guard", ""),
	}
	if err := os.WriteFile(filepath.Join(dataDir, hooks.DenialLogName), []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	s := &Server{projectRoot: root, cfg: &config.Config{DataDir: dataDir}}
	_, counts := getRoleBlocks(t, s)
	if fmt.Sprint(counts) != fmt.Sprint(map[string]int{"phase_guard": 2, "agent_guard": 1}) {
		t.Errorf("counts = %v, want phase_guard 2 and agent_guard 1", counts)
	}
}
