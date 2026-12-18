package hooks

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/MartinNevlaha/stratus-v2/voice"
)

func voicePromptServer(t *testing.T, answer string) (*httptest.Server, *map[string]string) {
	t.Helper()
	got := map[string]string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got["path"] = r.URL.Path
		raw, _ := io.ReadAll(r.Body)
		var in map[string]string
		_ = json.Unmarshal(raw, &in)
		got["session_id"], got["prompt"] = in["session_id"], in["prompt"]
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(answer))
	}))
	t.Cleanup(srv.Close)
	return srv, &got
}

func TestVoicePromptHook_AddsBriefInstruction(t *testing.T) {
	srv, got := voicePromptServer(t, `{"voice":true}`)
	d := voicePrompt(HookEvent{HookEventName: "UserPromptSubmit", SessionID: "s1", Prompt: "Čo robia agenti?"}, srv.URL, &http.Client{})
	if !d.Continue || d.Context != voice.BriefInstruction {
		t.Errorf("decision = %+v, want allow with the brief instruction", d)
	}
	if (*got)["path"] != "/api/voice/prompt" || (*got)["session_id"] != "s1" || (*got)["prompt"] != "Čo robia agenti?" {
		t.Errorf("request = %v", *got)
	}
}

func TestVoicePromptHook_NotVoiceAddsNothing(t *testing.T) {
	srv, _ := voicePromptServer(t, `{"voice":false}`)
	d := voicePrompt(HookEvent{SessionID: "s1", Prompt: "napísané"}, srv.URL, &http.Client{})
	if !d.Continue || d.Context != "" {
		t.Errorf("decision = %+v, want allow without context", d)
	}
}

func TestVoicePromptHook_ServerDownAllows(t *testing.T) {
	srv, _ := voicePromptServer(t, `{"voice":true}`)
	srv.Close()
	d := voicePrompt(HookEvent{SessionID: "s1", Prompt: "Ahoj"}, srv.URL, &http.Client{})
	if !d.Continue || d.Context != "" {
		t.Errorf("decision = %+v, want allow without context", d)
	}
}

func TestVoicePromptHook_NoRequestWithoutSessionPromptOrForSubagent(t *testing.T) {
	srv, got := voicePromptServer(t, `{"voice":true}`)
	for _, e := range []HookEvent{
		{Prompt: "Ahoj"},
		{SessionID: "s1"},
		{SessionID: "s1", Prompt: "Ahoj", AgentID: "agent-1"},
	} {
		d := voicePrompt(e, srv.URL, &http.Client{})
		if !d.Continue || d.Context != "" {
			t.Errorf("event %+v: decision = %+v, want plain allow", e, d)
		}
	}
	if len(*got) != 0 {
		t.Errorf("a request was made: %v", *got)
	}
}

func TestVoicePromptHook_IsNotStrict(t *testing.T) {
	if strictHooks["voice_prompt"] {
		t.Error("voice_prompt is strict; it must fail open")
	}
}
