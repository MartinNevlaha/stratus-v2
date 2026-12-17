package hooks

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func readDenialLog(t *testing.T, dir string) []map[string]any {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, denialLogName))
	if err != nil {
		t.Fatalf("read denial log: %v", err)
	}
	var out []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		var rec map[string]any
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			t.Fatalf("decode denial line %q: %v", line, err)
		}
		out = append(out, rec)
	}
	return out
}

func TestAuditDenialWritesJSONL(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("STRATUS_DATA_DIR", dir)
	root := t.TempDir()
	t.Setenv("CLAUDE_PROJECT_DIR", root)
	setDashboardState(t, dashboardState{})

	decision := PhaseGuard(HookEvent{
		ToolName:  "Bash",
		SessionID: "session-a",
		AgentType: "delivery-system-architect",
		Cwd:       root,
		ToolInput: map[string]any{"command": "rm -rf build"},
	})
	if decision.Continue {
		t.Fatalf("expected the write command to be blocked")
	}

	records := readDenialLog(t, dir)
	if len(records) != 1 {
		t.Fatalf("expected exactly one denial record, got %d", len(records))
	}
	rec := records[0]
	for key, want := range map[string]string{
		"hook":       "phase_guard",
		"tool_name":  "Bash",
		"session_id": "session-a",
		"agent_type": "delivery-system-architect",
		"command":    "rm -rf build",
	} {
		if got, _ := rec[key].(string); got != want {
			t.Errorf("denial record %s = %q, want %q", key, got, want)
		}
	}
	if reason, _ := rec["reason"].(string); reason == "" {
		t.Error("denial record is missing the reason text")
	}
	if ts, _ := rec["ts"].(string); ts == "" {
		t.Error("denial record is missing a timestamp")
	}
}
