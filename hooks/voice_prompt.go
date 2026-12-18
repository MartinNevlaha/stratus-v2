package hooks

import (
	"encoding/json"
	"net/http"
	"time"

	"github.com/MartinNevlaha/stratus-v2/voice"
)

// voicePromptTimeout bounds the call that asks the server whether the prompt was spoken.
const voicePromptTimeout = 2 * time.Second

// VoicePrompt adds the brief-answer instruction to a prompt the user spoke into the window:
// the server recorded the sentence, and the hook asks whether this prompt is one of them.
// Best effort: a server that is down and any error add nothing.
func VoicePrompt(event HookEvent) Decision {
	return voicePrompt(event, "http://localhost:"+getPort(), &http.Client{})
}

// voicePrompt talks to the API at base; client must have no Timeout (the request has its own).
func voicePrompt(event HookEvent, base string, client *http.Client) Decision {
	allow := Decision{Continue: true}
	if event.SessionID == "" || event.Prompt == "" || event.AgentID != "" {
		return allow
	}
	body, err := json.Marshal(map[string]string{"session_id": event.SessionID, "prompt": event.Prompt})
	if err != nil {
		return allow
	}
	var answer struct {
		Voice bool `json:"voice"`
	}
	if err := askDo(client, voicePromptTimeout, http.MethodPost, base+"/api/voice/prompt", body, &answer); err != nil {
		return allow
	}
	if !answer.Voice {
		return allow
	}
	return Decision{Continue: true, Context: voice.BriefInstruction}
}
