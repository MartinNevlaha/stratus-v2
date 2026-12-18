package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MartinNevlaha/stratus-v2/config"
)

func putWorktreeConfig(s *Server, body string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	s.handlePutWorktreeConfig(w, httptest.NewRequest(http.MethodPut, "/api/config/worktree", strings.NewReader(body)))
	return w
}

func TestConfigWorktree_Validation(t *testing.T) {
	s := newConfigTestServer(t)
	w := httptest.NewRecorder()
	s.handleGetWorktreeConfig(w, httptest.NewRequest(http.MethodGet, "/api/config/worktree", nil))
	if w.Code != http.StatusOK || strings.TrimSpace(w.Body.String()) != `{"setup_commands":[]}` {
		t.Fatalf("get default = %d %s", w.Code, w.Body.String())
	}

	entries := make([]string, 11)
	for i := range entries {
		entries[i] = `"npm ci"`
	}
	for name, body := range map[string]string{
		"11 entries":   `{"setup_commands":[` + strings.Join(entries, ",") + `]}`,
		"301 chars":    `{"setup_commands":["` + strings.Repeat("a", 301) + `"]}`,
		"newline":      `{"setup_commands":["npm\nci"]}`,
		"blank":        `{"setup_commands":["  "]}`,
		"missing":      `{}`,
		"null":         `{"setup_commands":null}`,
		"not a list":   `{"setup_commands":"npm ci"}`,
		"invalid json": `{`,
	} {
		w := putWorktreeConfig(s, body)
		if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "error") {
			t.Errorf("%s = %d %s, want 400 with a message", name, w.Code, w.Body.String())
		}
		if len(s.cfg.Worktree.SetupCommands) != 0 {
			t.Fatalf("%s changed setup_commands to %v", name, s.cfg.Worktree.SetupCommands)
		}
	}
	if w := putWorktreeConfig(s, `{}`); !strings.Contains(w.Body.String(), "setup_commands is required") {
		t.Errorf("missing field message = %s", w.Body.String())
	}

	w = putWorktreeConfig(s, `{"setup_commands":["make deps","npm ci"]}`)
	if w.Code != http.StatusOK || strings.TrimSpace(w.Body.String()) != `{"setup_commands":["make deps","npm ci"]}` {
		t.Fatalf("put = %d %s", w.Code, w.Body.String())
	}
	saved, err := os.ReadFile(filepath.Join(s.projectRoot, ".stratus.json"))
	if err != nil {
		t.Fatalf("read saved config: %v", err)
	}
	var onDisk config.Config
	if err := json.Unmarshal(saved, &onDisk); err != nil || len(onDisk.Worktree.SetupCommands) != 2 {
		t.Errorf("saved setup_commands = %v (%v), want 2", onDisk.Worktree.SetupCommands, err)
	}
	if w := putWorktreeConfig(s, `{"setup_commands":[]}`); w.Code != http.StatusOK || len(s.cfg.Worktree.SetupCommands) != 0 {
		t.Errorf("clear = %d %s, in memory %v", w.Code, w.Body.String(), s.cfg.Worktree.SetupCommands)
	}
}
