package hooks

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func agentEvent(tool, subagent string) HookEvent {
	return HookEvent{
		HookEventName: "PreToolUse", SessionID: "s1", ToolUseID: "tu1", ToolName: tool,
		ToolInput: map[string]any{"subagent_type": subagent, "prompt": "Úloha 2", "model": "sonnet", "effort": "high"},
	}
}

// checkServer fakes POST /api/roles/check with the given status and body.
func checkServer(t *testing.T, status int, body string, posted *map[string]any, calls *int32) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls != nil {
			atomic.AddInt32(calls, 1)
		}
		if r.Method != http.MethodPost || r.URL.Path != "/api/roles/check" {
			http.NotFound(w, r)
			return
		}
		raw, _ := io.ReadAll(r.Body)
		if posted != nil {
			_ = json.Unmarshal(raw, posted)
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestAgentGuard_AllowPassesThrough(t *testing.T) {
	var posted map[string]any
	srv := checkServer(t, 200, `{"allow":true,"reason":""}`, &posted, nil)

	got := agentGuard(agentEvent("Agent", "implementacia"), srv.URL, &http.Client{})

	if !got.Continue {
		t.Fatalf("decision = %+v, want allow", got)
	}
	want := map[string]any{"session_id": "s1", "tool_use_id": "tu1", "subagent_type": "implementacia",
		"model": "sonnet", "effort": "high", "prompt": "Úloha 2"}
	for k, v := range want {
		if posted[k] != v {
			t.Errorf("posted[%q] = %v, want %v", k, posted[k], v)
		}
	}
}

func TestAgentGuard_LegacyTaskToolIsChecked(t *testing.T) {
	t.Setenv("STRATUS_PORT", "1") // the denial audit must not reach a real server
	var calls int32
	srv := checkServer(t, 200, `{"allow":false,"reason":"nie"}`, nil, &calls)

	got := agentGuard(agentEvent("Task", "kontrola"), srv.URL, &http.Client{})

	if got.Continue || calls != 1 {
		t.Fatalf("decision = %+v after %d calls, want a block after one", got, calls)
	}
}

func TestAgentGuard_DenyBlocksWithServerReason(t *testing.T) {
	t.Setenv("STRATUS_PORT", "1") // the denial audit must not reach a real server
	srv := checkServer(t, 200, `{"allow":false,"reason":"Model musí byť opus."}`, nil, nil)

	got := agentGuard(agentEvent("Agent", "implementacia"), srv.URL, &http.Client{})

	if got.Continue || got.Reason != "Model musí byť opus." {
		t.Fatalf("decision = %+v, want a block with the server's reason", got)
	}
	recs := readDenialLog(t, stratusDataDir())
	if last := recs[len(recs)-1]; last["hook"] != "agent_guard" || last["reason"] != "Model musí byť opus." {
		t.Fatalf("denial record = %v, want agent_guard with the reason", last)
	}
}

func TestAgentGuard_ServerDownBlocks(t *testing.T) {
	t.Setenv("STRATUS_PORT", "1") // the denial audit must not reach a real server
	srv := httptest.NewServer(http.NotFoundHandler())
	url := srv.URL
	srv.Close()

	got := agentGuard(agentEvent("Agent", "implementacia"), url, &http.Client{})

	if got.Continue || got.Reason != agentGuardDownText {
		t.Fatalf("decision = %+v, want a block with the server-down text", got)
	}
}

func TestAgentGuard_ErrorStatusBlocksWithServerError(t *testing.T) {
	t.Setenv("STRATUS_PORT", "1") // the denial audit must not reach a real server
	const broken = "roles file /home/u/.config/stratus/roles.json: invalid character 'x' looking for beginning of value"
	for _, status := range []int{400, 500} {
		srv := checkServer(t, status, `{"error":"`+broken+`"}`, nil, nil)

		got := agentGuard(agentEvent("Agent", "implementacia"), srv.URL, &http.Client{})

		if want := agentGuardDownText + " (" + broken + ")"; got.Continue || got.Reason != want {
			t.Errorf("status %d: decision = %+v, want a block with the server-down text and the error", status, got)
		}
	}
	for _, body := range []string{"Internal Server Error", `{"error":""}`, `{"error":`} {
		srv := checkServer(t, 500, body, nil, nil)

		got := agentGuard(agentEvent("Agent", "implementacia"), srv.URL, &http.Client{})

		if got.Continue || got.Reason != agentGuardDownText {
			t.Errorf("500 %q: decision = %+v, want a block with the plain server-down text", body, got)
		}
	}
}

func TestAgentGuard_NonRoleAgentMakesNoRequest(t *testing.T) {
	var calls int32
	srv := checkServer(t, 200, `{"allow":false,"reason":"x"}`, nil, &calls)

	for _, ev := range []HookEvent{
		agentEvent("Agent", "general-purpose"),
		agentEvent("Agent", ""),
		agentEvent("Bash", "implementacia"),
		{ToolName: "Agent"},
	} {
		if got := agentGuard(ev, srv.URL, &http.Client{}); !got.Continue {
			t.Errorf("event %+v: decision = %+v, want allow", ev, got)
		}
	}
	if calls != 0 {
		t.Fatalf("%d requests, want none", calls)
	}
}

func TestAgentGuard_DenyWithEmptyReasonBlocksWithText(t *testing.T) {
	t.Setenv("STRATUS_PORT", "1") // the denial audit must not reach a real server
	srv := checkServer(t, 200, `{"allow":false,"reason":""}`, nil, nil)

	got := agentGuard(agentEvent("Agent", "implementacia"), srv.URL, &http.Client{})

	if got.Continue || got.Reason != agentGuardDownText {
		t.Fatalf("decision = %+v, want a block with the fallback text", got)
	}
}

// The verbatim reason of the brief, kept apart from the production constant on purpose.
const wantCoordinatorDeny = "V relácii Koordinátora bežia len agenti rolí a Explore. Namiesto %s použi implementacia (úlohy), kontrola (kontroly), navrh-a-plan (plán) alebo diagnostika (príčina)."

func TestAgentGuard_CoordinatorDeniesGeneralPurpose(t *testing.T) {
	t.Setenv("STRATUS_ROLE", "coordinator")
	t.Setenv("STRATUS_PORT", "1") // the denial audit must not reach a real server
	var calls int32
	srv := checkServer(t, 200, `{"allow":true}`, nil, &calls)

	for subagent, shown := range map[string]string{
		"general-purpose":           "general-purpose",
		"":                          "general-purpose",
		"delivery-code-reviewer":    "delivery-code-reviewer",
		"superpowers:code-reviewer": "superpowers:code-reviewer",
	} {
		got := agentGuard(agentEvent("Agent", subagent), srv.URL, &http.Client{})
		if got.Continue || got.Reason != fmt.Sprintf(wantCoordinatorDeny, shown) {
			t.Errorf("subagent %q: decision = %+v, want a block naming %q", subagent, got, shown)
		}
	}
	if got := agentGuard(agentEvent("Task", "general-purpose"), srv.URL, &http.Client{}); got.Continue {
		t.Errorf("legacy Task tool: decision = %+v, want a block", got)
	}
	if calls != 0 {
		t.Fatalf("%d requests, want none: the coordinator restriction needs no server", calls)
	}
}

func TestAgentGuard_CoordinatorAllowsExploreWithoutCheck(t *testing.T) {
	t.Setenv("STRATUS_ROLE", "coordinator")
	var calls int32
	srv := checkServer(t, 200, `{"allow":false,"reason":"x"}`, nil, &calls)

	if got := agentGuard(agentEvent("Agent", "Explore"), srv.URL, &http.Client{}); !got.Continue {
		t.Fatalf("decision = %+v, want allow", got)
	}
	if calls != 0 {
		t.Fatalf("%d requests, want none for Explore", calls)
	}
}

func TestAgentGuard_CoordinatorRoleAgentsStillGoThroughTheServerCheck(t *testing.T) {
	t.Setenv("STRATUS_ROLE", "coordinator")
	var calls int32
	srv := checkServer(t, 200, `{"allow":true}`, nil, &calls)

	for _, name := range []string{"implementacia", "kontrola", "navrh-a-plan", "diagnostika"} {
		if got := agentGuard(agentEvent("Agent", name), srv.URL, &http.Client{}); !got.Continue {
			t.Errorf("%s: decision = %+v, want allow", name, got)
		}
	}
	if calls != 4 {
		t.Fatalf("%d requests, want 4: every role agent is checked", calls)
	}
}

func TestAgentGuard_LeadUnchanged(t *testing.T) {
	var calls int32
	srv := checkServer(t, 200, `{"allow":true}`, nil, &calls)

	for _, role := range []string{"", "lead"} {
		t.Setenv("STRATUS_ROLE", role)
		for _, subagent := range []string{"general-purpose", "", "Explore"} {
			if got := agentGuard(agentEvent("Agent", subagent), srv.URL, &http.Client{}); !got.Continue {
				t.Errorf("STRATUS_ROLE=%q subagent %q: decision = %+v, want allow", role, subagent, got)
			}
		}
	}
	if calls != 0 {
		t.Fatalf("%d requests, want none", calls)
	}
}
