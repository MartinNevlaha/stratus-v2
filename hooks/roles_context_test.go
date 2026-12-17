package hooks

import (
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/MartinNevlaha/stratus-v2/flow"
	"github.com/MartinNevlaha/stratus-v2/roles"
)

// startRolesAPI serves GET /api/roles with the given effective table and the flows.
func startRolesAPI(t *testing.T, table roles.Table) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/roles":
			_ = json.NewEncoder(w).Encode(map[string]any{"table": table, "catalog": []any{}})
		case r.URL.Path == "/api/flows":
			_ = json.NewEncoder(w).Encode(map[string]any{"flows": []any{}})
		default:
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	t.Cleanup(srv.Close)
	u, _ := url.Parse(srv.URL)
	_, port, _ := net.SplitHostPort(u.Host)
	t.Setenv("STRATUS_PORT", port)
}

func TestRolesContext_UsesEffectiveTableOfTheAPI(t *testing.T) {
	table := roles.Default()
	table.Agents[roles.Implement][flow.Hard] = roles.Setting{Model: "sonnet", Effort: "max"}
	startRolesAPI(t, table)

	got := rolesContext()

	if want := "Implementácia: sonnet/low | sonnet/medium | sonnet/max"; !strings.Contains(got, want) {
		t.Errorf("rolesContext lacks %q:\n%s", want, got)
	}
}

func TestRolesContext_FallsBackToDefaultTable(t *testing.T) {
	t.Setenv("STRATUS_PORT", "1")
	if got, want := rolesContext(), roles.Instruction(roles.Default()); got != want {
		t.Errorf("API down: rolesContext =\n%s\nwant the default table", got)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	}))
	t.Cleanup(srv.Close)
	u, _ := url.Parse(srv.URL)
	_, port, _ := net.SplitHostPort(u.Host)
	t.Setenv("STRATUS_PORT", port)
	if got, want := rolesContext(), roles.Instruction(roles.Default()); got != want {
		t.Errorf("API error: rolesContext =\n%s\nwant the default table", got)
	}
}

func TestSessionStart_IncludesRolesOnCompact(t *testing.T) {
	table := roles.Default()
	table.Agents[roles.Review][flow.Normal] = roles.Setting{Model: "opus", Effort: "xhigh"}
	startRolesAPI(t, table)

	for _, source := range []string{"startup", "resume", "clear", "compact"} {
		var event HookEvent
		raw := `{"hook_event_name":"SessionStart","source":"` + source + `","session_id":"s1","cwd":"` + t.TempDir() + `"}`
		if err := json.Unmarshal([]byte(raw), &event); err != nil {
			t.Fatal(err)
		}
		decision := SessionStart(event)
		for _, want := range []string{wantFlowInstruction, "Agenti rolí Stratusu: navrh-a-plan", "Kontrola: opus/low | opus/xhigh | opus/high"} {
			if !strings.Contains(decision.Context, want) {
				t.Errorf("source %s: context lacks %q", source, want)
			}
		}
	}
}
