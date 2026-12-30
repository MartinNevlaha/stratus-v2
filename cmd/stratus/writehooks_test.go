package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeSettings(t *testing.T, root, content string) {
	t.Helper()
	claudeDir := filepath.Join(root, ".claude")
	if err := os.MkdirAll(claudeDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(claudeDir, "settings.json"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// With agent teams on, every subagent Claude names launches as a teammate, so
// delivery agents stop returning results to the coordinator like subagents do.
func TestWriteHooks_DoesNotEnableAgentTeams(t *testing.T) {
	root := t.TempDir()
	if err := writeHooks(root); err != nil {
		t.Fatalf("writeHooks: %v", err)
	}
	env, _ := readSettings(t, root)["env"].(map[string]any)
	if v, ok := env["CLAUDE_CODE_EXPERIMENTAL_AGENT_TEAMS"]; ok {
		t.Fatalf("CLAUDE_CODE_EXPERIMENTAL_AGENT_TEAMS = %v, want unset", v)
	}
}

func TestWriteHooks_RemovesOldAgentTeamsDefault(t *testing.T) {
	root := t.TempDir()
	writeSettings(t, root, `{"env": {"CLAUDE_CODE_EXPERIMENTAL_AGENT_TEAMS": "1", "OTHER": "x"}}`)
	if err := writeHooks(root); err != nil {
		t.Fatalf("writeHooks: %v", err)
	}
	env, _ := readSettings(t, root)["env"].(map[string]any)
	if v, ok := env["CLAUDE_CODE_EXPERIMENTAL_AGENT_TEAMS"]; ok {
		t.Fatalf("CLAUDE_CODE_EXPERIMENTAL_AGENT_TEAMS = %v, want removed", v)
	}
	if env["OTHER"] != "x" {
		t.Fatalf("env[OTHER] = %v, want untouched", env["OTHER"])
	}
}

func TestWriteHooks_KeepsOtherAgentTeamsValue(t *testing.T) {
	root := t.TempDir()
	writeSettings(t, root, `{"env": {"CLAUDE_CODE_EXPERIMENTAL_AGENT_TEAMS": "0"}}`)
	if err := writeHooks(root); err != nil {
		t.Fatalf("writeHooks: %v", err)
	}
	env, _ := readSettings(t, root)["env"].(map[string]any)
	if env["CLAUDE_CODE_EXPERIMENTAL_AGENT_TEAMS"] != "0" {
		t.Fatalf("CLAUDE_CODE_EXPERIMENTAL_AGENT_TEAMS = %v, want user's 0 kept", env["CLAUDE_CODE_EXPERIMENTAL_AGENT_TEAMS"])
	}
}

// Hooks ship in the stratus plugin now: settings.json keeps a user's own hooks and loses
// every entry an earlier Stratus wrote, legacy matchers and dead hooks included.
func TestWriteHooks_RemovesStratusHooksKeepsUsers(t *testing.T) {
	root := t.TempDir()
	writeSettings(t, root, `{"hooks": {
		"PreToolUse": [
			{"matcher": "Write|Edit|Bash|NotebookEdit|MultiEdit", "hooks": [
				{"type": "command", "command": "stratus hook phase_guard"},
				{"type": "command", "command": "./my-lint.sh"}]},
			{"matcher": "Task", "hooks": [{"type": "command", "command": "stratus hook executor_routing_guard"}]}
		],
		"TeammateIdle": [{"matcher": "", "hooks": [{"type": "command", "command": "stratus hook teammate_idle"}]}]
	}}`)
	writePluginHooks(t, root)
	if err := writeHooks(root); err != nil {
		t.Fatalf("writeHooks: %v", err)
	}
	hooks, _ := readSettings(t, root)["hooks"].(map[string]any)
	if _, ok := hooks["TeammateIdle"]; ok {
		t.Errorf("an event left with no hooks should be dropped: %v", hooks["TeammateIdle"])
	}
	groups, _ := hooks["PreToolUse"].([]any)
	if len(groups) != 1 {
		t.Fatalf("PreToolUse groups = %v, want only the user's", groups)
	}
	if hasStratusHook(groups, "stratus hook phase_guard") || !hasStratusHook(groups, "./my-lint.sh") {
		t.Fatalf("PreToolUse = %v, want ./my-lint.sh and no Stratus hook", groups)
	}
}

func TestWriteHooks_FreshInstallHasNoHooks(t *testing.T) {
	root := t.TempDir()
	if err := writeHooks(root); err != nil {
		t.Fatalf("writeHooks: %v", err)
	}
	if hooks, ok := readSettings(t, root)["hooks"]; ok {
		t.Fatalf("hooks = %v, want none: the stratus plugin registers them", hooks)
	}
}

// The plugin's hooks.json and cmdHook must name the same hooks, so no handler ships
// unregistered and no hook points at a missing handler.
func TestPluginHooks_MatchHandlers(t *testing.T) {
	data, err := modsFS.ReadFile("mods/stratus/hooks/hooks.json")
	if err != nil {
		t.Fatalf("read plugin hooks.json: %v", err)
	}
	var file struct {
		Hooks map[string][]struct {
			Hooks []struct {
				Command string `json:"command"`
			} `json:"hooks"`
		} `json:"hooks"`
	}
	if err := json.Unmarshal(data, &file); err != nil {
		t.Fatalf("parse plugin hooks.json: %v", err)
	}
	registered := map[string]bool{}
	for _, groups := range file.Hooks {
		for _, g := range groups {
			for _, h := range g.Hooks {
				name, ok := strings.CutPrefix(h.Command, "stratus hook ")
				if !ok {
					t.Errorf("unexpected hook command %q", h.Command)
				}
				registered[name] = true
			}
		}
	}
	// These names stay handled for a project whose hooks.json `stratus refresh` has not rewritten
	// yet; the plugin's hooks.json uses the composites instead.
	legacy := map[string]bool{"watcher": true, "inbox": true, "voice_prompt": true, "coordinator_stop": true}
	for name := range hookHandlers {
		if !registered[name] && !legacy[name] {
			t.Errorf("handler %q is not registered in the plugin's hooks.json", name)
		}
		if registered[name] && legacy[name] {
			t.Errorf("hooks.json still registers the legacy handler %q", name)
		}
	}
	for name := range registered {
		if _, ok := hookHandlers[name]; !ok {
			t.Errorf("hooks.json registers %q, which cmdHook does not handle", name)
		}
	}
}

// STRATUS_EXECUTOR was written for every project but nothing ever read it.
func TestWriteHooks_DropsUnusedStratusExecutor(t *testing.T) {
	root := t.TempDir()
	writeSettings(t, root, `{"env": {"STRATUS_EXECUTOR": "cc"}}`)
	if err := writeHooks(root); err != nil {
		t.Fatalf("writeHooks: %v", err)
	}
	if env, ok := readSettings(t, root)["env"]; ok {
		t.Fatalf("env = %v, want no env left once STRATUS_EXECUTOR is gone", env)
	}
}

// hasStratusHook returns true when command is already present in the hook groups slice.
func hasStratusHook(groups []any, command string) bool {
	for _, g := range groups {
		group, ok := g.(map[string]any)
		if !ok {
			continue
		}
		hooks, _ := group["hooks"].([]any)
		for _, h := range hooks {
			entry, ok := h.(map[string]any)
			if !ok {
				continue
			}
			if cmd, _ := entry["command"].(string); cmd == command {
				return true
			}
		}
	}
	return false
}

func writePluginHooks(t *testing.T, root string) {
	t.Helper()
	path := filepath.Join(root, pluginDir, "hooks", "hooks.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(`{"hooks": {}}`), 0o644); err != nil {
		t.Fatal(err)
	}
}

// If the plugin could not be written, the settings hooks stay: the guards keep running.
func TestWriteHooks_KeepsSettingsHooksWithoutThePlugin(t *testing.T) {
	root := t.TempDir()
	writeSettings(t, root, `{"hooks": {"PreToolUse": [{"matcher": "Bash", "hooks": [{"type": "command", "command": "stratus hook bash_write_guard"}]}]}}`)
	if err := writeHooks(root); err != nil {
		t.Fatalf("writeHooks: %v", err)
	}
	hooks, _ := readSettings(t, root)["hooks"].(map[string]any)
	groups, _ := hooks["PreToolUse"].([]any)
	if !hasStratusHook(groups, "stratus hook bash_write_guard") {
		t.Fatalf("PreToolUse = %v; without the plugin's hooks.json the settings hooks must stay", groups)
	}
}

// The Agent Teams hooks were removed: neither the plugin nor the handler table may
// carry them. An installed hooks.json that still calls them gets an Allow from hooks.Run.
func TestPluginHooks_OmitAgentTeamsEvents(t *testing.T) {
	data, err := modsFS.ReadFile("mods/stratus/hooks/hooks.json")
	if err != nil {
		t.Fatalf("read plugin hooks.json: %v", err)
	}
	var file struct {
		Hooks map[string]json.RawMessage `json:"hooks"`
	}
	if err := json.Unmarshal(data, &file); err != nil {
		t.Fatalf("parse plugin hooks.json: %v", err)
	}
	for _, event := range []string{"TeammateIdle", "TaskCompleted"} {
		if _, ok := file.Hooks[event]; ok {
			t.Errorf("hooks.json still registers the %s event", event)
		}
	}
	for _, name := range []string{"teammate_idle", "task_completed"} {
		if _, ok := hookHandlers[name]; ok {
			t.Errorf("hookHandlers still handles %q", name)
		}
	}
}

// The workflow guards went with the spec/bug workflows: neither the plugin nor the
// handler table may carry them.
func TestPluginHooks_OmitWorkflowGuards(t *testing.T) {
	data, err := modsFS.ReadFile("mods/stratus/hooks/hooks.json")
	if err != nil {
		t.Fatalf("read plugin hooks.json: %v", err)
	}
	var file struct {
		Hooks map[string]json.RawMessage `json:"hooks"`
	}
	if err := json.Unmarshal(data, &file); err != nil {
		t.Fatalf("parse plugin hooks.json: %v", err)
	}
	for _, name := range []string{"workflow_existence_guard", "delegation_guard", "bash_write_guard", "workflow_stop_guard"} {
		if strings.Contains(string(data), "stratus hook "+name) {
			t.Errorf("hooks.json still runs %q", name)
		}
		if _, ok := hookHandlers[name]; ok {
			t.Errorf("hookHandlers still handles %q", name)
		}
	}
	if !strings.Contains(string(data), "stratus hook phase_guard") {
		t.Error("hooks.json lost phase_guard, which keeps architect agents to docs")
	}
}

// wait_message holds the wait of an idle session in the background and wakes it with exit 2
// (asyncRewake); its timeout keeps it for a day. stop stays in the foreground, where its block
// holds the session.
func TestPluginHooks_WaitMessageIsAsyncRewake(t *testing.T) {
	data, err := modsFS.ReadFile("mods/stratus/hooks/hooks.json")
	if err != nil {
		t.Fatalf("read plugin hooks.json: %v", err)
	}
	var file struct {
		Hooks map[string][]struct {
			Hooks []struct {
				Command     string `json:"command"`
				Timeout     int    `json:"timeout"`
				Async       bool   `json:"async"`
				AsyncRewake bool   `json:"asyncRewake"`
			} `json:"hooks"`
		} `json:"hooks"`
	}
	if err := json.Unmarshal(data, &file); err != nil {
		t.Fatalf("parse plugin hooks.json: %v", err)
	}
	found := map[string]int{}
	for _, g := range file.Hooks["Stop"] {
		for _, h := range g.Hooks {
			found[h.Command]++
			switch h.Command {
			case "stratus hook wait_message":
				if !h.AsyncRewake || h.Timeout != 86400 {
					t.Errorf("wait_message asyncRewake = %v, timeout = %d, want true and 86400", h.AsyncRewake, h.Timeout)
				}
			case "stratus hook stop":
				if h.Async || h.AsyncRewake {
					t.Errorf("stop async = %v, asyncRewake = %v, want a synchronous hook", h.Async, h.AsyncRewake)
				}
			}
		}
	}
	for _, command := range []string{"stratus hook stop", "stratus hook wait_message"} {
		if found[command] != 1 {
			t.Errorf("Stop runs %q %d times, want once", command, found[command])
		}
	}
}

// The session state (running, waiting, mode, StopFailure) reaches the server through
// agent_activity, which the composite hooks of the busy events call first; every event that
// changes the state has an entry that runs it. SessionStart is the exception, where
// session_start reports the session itself.
func TestPluginHooks_FeedSessionState(t *testing.T) {
	data, err := modsFS.ReadFile("mods/stratus/hooks/hooks.json")
	if err != nil {
		t.Fatalf("read plugin hooks.json: %v", err)
	}
	var file struct {
		Hooks map[string][]struct {
			Hooks []struct {
				Command string `json:"command"`
			} `json:"hooks"`
		} `json:"hooks"`
	}
	if err := json.Unmarshal(data, &file); err != nil {
		t.Fatalf("parse plugin hooks.json: %v", err)
	}
	for event, command := range map[string]string{
		"UserPromptSubmit":   "stratus hook prompt",
		"Stop":               "stratus hook stop",
		"SessionEnd":         "stratus hook session_end",
		"PostToolUse":        "stratus hook post_tool",
		"StopFailure":        "stratus hook agent_activity",
		"Notification":       "stratus hook agent_activity",
		"PostToolUseFailure": "stratus hook agent_activity",
	} {
		found := false
		for _, g := range file.Hooks[event] {
			for _, h := range g.Hooks {
				if h.Command == command {
					found = true
				}
			}
		}
		if !found {
			t.Errorf("%s has no entry running %q", event, command)
		}
	}
}

// Each event the plugin registers for the session runs one process: the handlers that used to
// be separate entries are composed in the binary (hooks/composite.go), so the event costs one
// start, and the order of their side effects is kept in code. An asyncRewake entry is not
// counted: it runs in the background and the event does not wait for it.
func TestHooksJSON_OneProcessPerEvent(t *testing.T) {
	data, err := modsFS.ReadFile("mods/stratus/hooks/hooks.json")
	if err != nil {
		t.Fatalf("read plugin hooks.json: %v", err)
	}
	var file struct {
		Hooks map[string][]struct {
			Matcher string `json:"matcher"`
			Hooks   []struct {
				Command     string `json:"command"`
				Timeout     int    `json:"timeout"`
				OnFailure   string `json:"onFailure"`
				AsyncRewake bool   `json:"asyncRewake"`
			} `json:"hooks"`
		} `json:"hooks"`
	}
	if err := json.Unmarshal(data, &file); err != nil {
		t.Fatalf("parse plugin hooks.json: %v", err)
	}
	for _, want := range []struct {
		event, command string
		timeout        int
	}{
		{"PostToolUse", "stratus hook post_tool", 0},
		{"UserPromptSubmit", "stratus hook prompt", 5},
		{"Stop", "stratus hook stop", 1860},
		{"SessionStart", "stratus hook session_start", 0},
		{"SessionEnd", "stratus hook session_end", 0},
	} {
		groups := file.Hooks[want.event]
		if len(groups) == 1 {
			hs := groups[0].Hooks[:0]
			for _, h := range groups[0].Hooks {
				if !h.AsyncRewake {
					hs = append(hs, h)
				}
			}
			groups[0].Hooks = hs
		}
		if len(groups) != 1 || len(groups[0].Hooks) != 1 {
			t.Errorf("%s = %+v, want exactly one command", want.event, groups)
			continue
		}
		h := groups[0].Hooks[0]
		if h.Command != want.command || h.Timeout != want.timeout || h.OnFailure != "" || groups[0].Matcher != "" {
			t.Errorf("%s = matcher %q %+v, want %q with timeout %d, no matcher, no onFailure",
				want.event, groups[0].Matcher, h, want.command, want.timeout)
		}
	}
}

// The question hook holds AskUserQuestion for up to the longest configurable wait, so its
// timeout must cover it (Claude Code's default would cut it off at 60 s).
func TestHooksJSON_AskQuestionTimeout(t *testing.T) {
	data, err := modsFS.ReadFile("mods/stratus/hooks/hooks.json")
	if err != nil {
		t.Fatalf("read plugin hooks.json: %v", err)
	}
	var file struct {
		Hooks map[string][]struct {
			Matcher string `json:"matcher"`
			Hooks   []struct {
				Command string `json:"command"`
				Timeout int    `json:"timeout"`
			} `json:"hooks"`
		} `json:"hooks"`
	}
	if err := json.Unmarshal(data, &file); err != nil {
		t.Fatalf("parse plugin hooks.json: %v", err)
	}
	found, activity := false, false
	for _, g := range file.Hooks["PreToolUse"] {
		if g.Matcher != "AskUserQuestion" {
			continue
		}
		for _, h := range g.Hooks {
			switch h.Command {
			case "stratus hook ask_question":
				found = true
				if h.Timeout != 660 {
					t.Errorf("ask_question timeout = %d, want 660", h.Timeout)
				}
			case "stratus hook agent_activity":
				activity = true
			}
		}
	}
	if !found || !activity {
		t.Errorf("AskUserQuestion matcher has ask_question %v, agent_activity %v, want both", found, activity)
	}
	reported := false
	for _, g := range file.Hooks["PermissionRequest"] {
		for _, h := range g.Hooks {
			if h.Command == "stratus hook agent_activity" {
				reported = true
			}
		}
	}
	if !reported {
		t.Error("PermissionRequest has no entry running stratus hook agent_activity")
	}
}

// Rule 3 is gone: no event of the plugin's hooks.json runs release_guard.
func TestHooksJSON_NoReleaseGuard(t *testing.T) {
	data, err := modsFS.ReadFile("mods/stratus/hooks/hooks.json")
	if err != nil {
		t.Fatalf("read plugin hooks.json: %v", err)
	}
	var file struct {
		Hooks map[string][]struct {
			Hooks []struct {
				Command string `json:"command"`
			} `json:"hooks"`
		} `json:"hooks"`
	}
	if err := json.Unmarshal(data, &file); err != nil {
		t.Fatalf("parse plugin hooks.json: %v", err)
	}
	for event, groups := range file.Hooks {
		for _, g := range groups {
			for _, h := range g.Hooks {
				if h.Command == "stratus hook release_guard" {
					t.Errorf("%s still runs stratus hook release_guard", event)
				}
			}
		}
	}
}

// phase_guard enforces rule 2; if the hook itself fails to run, the call must not go through.
func TestHooksJSON_StrictEntriesBlockOnFailure(t *testing.T) {
	data, err := modsFS.ReadFile("mods/stratus/hooks/hooks.json")
	if err != nil {
		t.Fatalf("read plugin hooks.json: %v", err)
	}
	var file struct {
		Hooks map[string][]struct {
			Hooks []struct {
				Command   string `json:"command"`
				OnFailure string `json:"onFailure"`
			} `json:"hooks"`
		} `json:"hooks"`
	}
	if err := json.Unmarshal(data, &file); err != nil {
		t.Fatalf("parse plugin hooks.json: %v", err)
	}
	found := false
	for _, groups := range file.Hooks {
		for _, g := range groups {
			for _, h := range g.Hooks {
				if h.Command == "stratus hook phase_guard" {
					found = true
					if h.OnFailure != "block" {
						t.Errorf("phase_guard onFailure = %q, want %q", h.OnFailure, "block")
					}
				}
			}
		}
	}
	if !found {
		t.Error("phase_guard is not registered in the plugin's hooks.json")
	}
}

// A coordinator is nudged when it stops: the plugin registers stop (agent_activity, then the
// nudge check) on Stop, and as a plain hook (no onFailure block) so an error lets the session stop.
func TestHooksJSON_CoordinatorStop(t *testing.T) {
	data, err := modsFS.ReadFile("mods/stratus/hooks/hooks.json")
	if err != nil {
		t.Fatalf("read plugin hooks.json: %v", err)
	}
	var file struct {
		Hooks map[string][]struct {
			Hooks []struct {
				Command   string `json:"command"`
				OnFailure string `json:"onFailure"`
			} `json:"hooks"`
		} `json:"hooks"`
	}
	if err := json.Unmarshal(data, &file); err != nil {
		t.Fatalf("parse plugin hooks.json: %v", err)
	}
	found := false
	for _, g := range file.Hooks["Stop"] {
		for _, h := range g.Hooks {
			if h.Command == "stratus hook stop" {
				found = true
				if h.OnFailure != "" {
					t.Errorf("stop onFailure = %q, want none: nudging is help, not a rule", h.OnFailure)
				}
			}
		}
	}
	if !found {
		t.Error("Stop does not run stratus hook stop")
	}
}

// A model switch inside a session (/model, the picker) reaches agent_activity, which
// records the session's new model.
func TestHooksJSON_PostModelSwitch(t *testing.T) {
	data, err := modsFS.ReadFile("mods/stratus/hooks/hooks.json")
	if err != nil {
		t.Fatalf("read plugin hooks.json: %v", err)
	}
	var file struct {
		Hooks map[string][]struct {
			Hooks []struct {
				Command string `json:"command"`
			} `json:"hooks"`
		} `json:"hooks"`
	}
	if err := json.Unmarshal(data, &file); err != nil {
		t.Fatalf("parse plugin hooks.json: %v", err)
	}
	for _, g := range file.Hooks["PostModelSwitch"] {
		for _, h := range g.Hooks {
			if h.Command == "stratus hook agent_activity" {
				return
			}
		}
	}
	t.Fatalf("PostModelSwitch = %+v, want stratus hook agent_activity", file.Hooks["PostModelSwitch"])
}

// A sentence the user spoke is answered briefly: the plugin registers prompt (inbox, agent_activity,
// voice_prompt) on UserPromptSubmit with a 5 s timeout, as a plain hook (it fails open).
func TestHooksJSON_VoicePrompt(t *testing.T) {
	data, err := modsFS.ReadFile("mods/stratus/hooks/hooks.json")
	if err != nil {
		t.Fatalf("read plugin hooks.json: %v", err)
	}
	var file struct {
		Hooks map[string][]struct {
			Hooks []struct {
				Command   string `json:"command"`
				Timeout   int    `json:"timeout"`
				OnFailure string `json:"onFailure"`
			} `json:"hooks"`
		} `json:"hooks"`
	}
	if err := json.Unmarshal(data, &file); err != nil {
		t.Fatalf("parse plugin hooks.json: %v", err)
	}
	found := false
	for _, g := range file.Hooks["UserPromptSubmit"] {
		for _, h := range g.Hooks {
			if h.Command == "stratus hook prompt" {
				found = true
				if h.Timeout != 5 {
					t.Errorf("prompt timeout = %d, want 5", h.Timeout)
				}
				if h.OnFailure != "" {
					t.Errorf("prompt onFailure = %q, want none", h.OnFailure)
				}
			}
		}
	}
	if !found {
		t.Error("UserPromptSubmit does not run stratus hook prompt")
	}
	if _, ok := hookHandlers["prompt"]; !ok {
		t.Error("prompt has no handler in hookHandlers")
	}
}

// The Stop hook runs the verify command, which can take up to 1800 s, so its timeout covers it
// (Claude Code's default would cut the command off).
func TestHooksJSON_StopTimeoutCoversVerify(t *testing.T) {
	data, err := modsFS.ReadFile("mods/stratus/hooks/hooks.json")
	if err != nil {
		t.Fatalf("read plugin hooks.json: %v", err)
	}
	var file struct {
		Hooks map[string][]struct {
			Hooks []struct {
				Command string `json:"command"`
				Timeout int    `json:"timeout"`
			} `json:"hooks"`
		} `json:"hooks"`
	}
	if err := json.Unmarshal(data, &file); err != nil {
		t.Fatalf("parse plugin hooks.json: %v", err)
	}
	found := false
	for _, g := range file.Hooks["Stop"] {
		for _, h := range g.Hooks {
			if h.Command == "stratus hook stop" {
				found = true
				if h.Timeout < 1860 {
					t.Errorf("stop timeout = %d, want at least 1860 (the longest verify limit 1800 s plus the calls)", h.Timeout)
				}
			}
		}
	}
	if !found {
		t.Error("Stop does not run stratus hook stop")
	}
}

func TestWriteHooks_UnparsableSettingsAreLeftUntouched(t *testing.T) {
	for name, content := range map[string]string{"broken json": "{\"env\": {", "null": "null", "array": "[1]"} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			writeSettings(t, root, content)
			path := filepath.Join(root, ".claude", "settings.json")
			err := writeHooks(root)
			if err == nil || !strings.Contains(err.Error(), path) {
				t.Errorf("writeHooks = %v, want an error naming %s", err, path)
			}
			if data, _ := os.ReadFile(path); string(data) != content {
				t.Errorf("settings.json = %q, want it untouched", data)
			}
		})
	}
}
