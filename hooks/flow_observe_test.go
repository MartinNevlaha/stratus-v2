package hooks

import (
	"reflect"
	"strings"
	"testing"
)

func TestFlowObservation_SkillCall(t *testing.T) {
	got, ok := flowObservation(HookEvent{
		HookEventName: "PostToolUse", SessionID: "s1", Cwd: "/repo", ToolName: "Skill",
		ToolInput: map[string]any{"skill": "superpowers:brainstorming", "args": "add dark mode"},
	})
	want := map[string]any{
		"session_id": "s1", "cwd": "/repo", "kind": "skill",
		"skill": "superpowers:brainstorming", "args": "add dark mode",
	}
	if !ok || !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v ok=%v, want %v", got, ok, want)
	}

	got, ok = flowObservation(HookEvent{
		HookEventName: "PostToolUse", SessionID: "s1", Cwd: "/repo", ToolName: "Skill",
		ToolInput: map[string]any{"skill": "superpowers:writing-plans", "args": []any{"x"}},
	})
	if !ok || got["args"] != "" {
		t.Errorf("args that are not a string: got %v ok=%v, want args \"\"", got, ok)
	}

	for _, ev := range []HookEvent{
		{HookEventName: "PostToolUse", SessionID: "s1", ToolName: "Skill", ToolInput: map[string]any{"skill": "brainstorming"}},
		{HookEventName: "PostToolUse", SessionID: "s1", ToolName: "Skill", ToolInput: map[string]any{"skill": "code-review"}},
		{HookEventName: "PostToolUse", SessionID: "s1", ToolName: "Skill", ToolInput: map[string]any{}},
		{HookEventName: "PostToolUse", ToolName: "Skill", ToolInput: map[string]any{"skill": "superpowers:brainstorming"}},
	} {
		if got, ok := flowObservation(ev); ok {
			t.Errorf("%v: got %v, want no observation", ev.ToolInput, got)
		}
	}
}

func TestFlowObservation_SlashCommandPrompt(t *testing.T) {
	got, ok := flowObservation(HookEvent{
		HookEventName: "UserPromptSubmit", SessionID: "s1", Cwd: "/repo",
		Prompt: "  /superpowers:writing-plans  docs/superpowers/specs/x-design.md \nand keep it short",
	})
	want := map[string]any{
		"session_id": "s1", "cwd": "/repo", "kind": "skill",
		"skill": "superpowers:writing-plans", "args": "docs/superpowers/specs/x-design.md",
	}
	if !ok || !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v ok=%v, want %v", got, ok, want)
	}

	got, ok = flowObservation(HookEvent{HookEventName: "UserPromptSubmit", SessionID: "s1", Prompt: "/superpowers:brainstorming"})
	if !ok || got["skill"] != "superpowers:brainstorming" || got["args"] != "" {
		t.Errorf("bare command: got %v ok=%v", got, ok)
	}

	for _, prompt := range []string{
		"please run /superpowers:brainstorming",
		"/superpowers:",
		"/review this",
		"",
	} {
		if got, ok := flowObservation(HookEvent{HookEventName: "UserPromptSubmit", SessionID: "s1", Prompt: prompt}); ok {
			t.Errorf("prompt %q: got %v, want no observation", prompt, got)
		}
	}
}

func TestFlowObservation_WriteUnderSuperpowers(t *testing.T) {
	cases := []struct {
		tool  string
		input map[string]any
		want  string
	}{
		{"Write", map[string]any{"file_path": "docs/superpowers/specs/2026-12-17-x-design.md"}, "/repo/docs/superpowers/specs/2026-12-17-x-design.md"},
		{"Edit", map[string]any{"file_path": "/other/docs/superpowers/plans/x.md"}, "/other/docs/superpowers/plans/x.md"},
		{"MultiEdit", map[string]any{"file_path": ".superpowers/sdd/x/progress.md"}, "/repo/.superpowers/sdd/x/progress.md"},
	}
	for _, c := range cases {
		got, ok := flowObservation(HookEvent{
			HookEventName: "PostToolUse", SessionID: "s1", Cwd: "/repo", ToolName: c.tool, ToolInput: c.input,
		})
		want := map[string]any{"session_id": "s1", "cwd": "/repo", "kind": "file", "paths": []string{c.want}}
		if !ok || !reflect.DeepEqual(got, want) {
			t.Errorf("%s %v: got %v ok=%v, want %v", c.tool, c.input, got, ok, want)
		}
	}
}

func TestFlowObservation_IgnoresOtherWrites(t *testing.T) {
	for _, ev := range []HookEvent{
		{HookEventName: "PostToolUse", SessionID: "s1", Cwd: "/repo", ToolName: "Write", ToolInput: map[string]any{"file_path": "/repo/hooks/x.go"}},
		{HookEventName: "PostToolUse", SessionID: "s1", Cwd: "/repo", ToolName: "Write", ToolInput: map[string]any{"file_path": "docs/plans/x.md"}},
		{HookEventName: "PostToolUse", SessionID: "s1", Cwd: "/repo", ToolName: "Edit", ToolInput: map[string]any{"file_path": "docs/superpowers/specs/old/x.md"}},
		{HookEventName: "PostToolUse", SessionID: "s1", Cwd: "/repo", ToolName: "Read", ToolInput: map[string]any{"file_path": "docs/superpowers/specs/x.md"}},
		{HookEventName: "PreToolUse", SessionID: "s1", Cwd: "/repo", ToolName: "Write", ToolInput: map[string]any{"file_path": "docs/superpowers/specs/x.md"}},
		{HookEventName: "PostToolUse", SessionID: "s1", Cwd: "/repo", ToolName: "Bash", ToolInput: map[string]any{"command": "go test ./... > /tmp/out.txt"}},
		{HookEventName: "PostToolUse", SessionID: "s1", Cwd: "/repo", ToolName: "Bash", ToolInput: map[string]any{"command": "git status"}},
	} {
		if got, ok := flowObservation(ev); ok {
			t.Errorf("%s %s %v: got %v, want no observation", ev.HookEventName, ev.ToolName, ev.ToolInput, got)
		}
	}
}

func TestFlowObservation_BashLedgerAndFinish(t *testing.T) {
	bash := func(command string) (map[string]any, bool) {
		return flowObservation(HookEvent{
			HookEventName: "PostToolUse", SessionID: "s1", Cwd: "/repo", ToolName: "Bash",
			ToolInput: map[string]any{"command": command},
		})
	}
	for _, command := range []string{"rm -rf /p/.superpowers/sdd/x", "gh pr create --title x --body y"} {
		got, ok := bash(command)
		want := map[string]any{"session_id": "s1", "cwd": "/repo", "kind": "bash", "command": command, "paths": []string{}}
		if !ok || !reflect.DeepEqual(got, want) {
			t.Errorf("%q: got %v ok=%v, want %v", command, got, ok, want)
		}
	}

	got, ok := bash("echo '- [x] done' >> docs/superpowers/plans/p.md")
	if !ok || got["kind"] != "bash" || !reflect.DeepEqual(got["paths"], []string{"/repo/docs/superpowers/plans/p.md"}) {
		t.Errorf("redirect into a plan: got %v ok=%v", got, ok)
	}

	// A finish after a long commit message must reach the server whole, or it misses the finish.
	finish := "git commit -m \"" + strings.Repeat("x", 2048) + "\" && gh pr create --fill"
	got, ok = bash(finish)
	if !ok || got["kind"] != "bash" || got["command"] != finish {
		t.Errorf("finish after a 2 KiB prefix: ok=%v kind=%v, command posted whole=%v", ok, got["kind"], got["command"] == finish)
	}

	long := "gh pr create --body \"" + strings.Repeat("ž", 9000) + "\""
	got, ok = bash(long)
	command, _ := got["command"].(string)
	if !ok || len(command) > 16384 || len(command) < 16380 || !strings.HasPrefix(long, command) {
		t.Fatalf("long command: ok=%v, len=%d, want a prefix of at most 16384 bytes", ok, len(command))
	}
	if !strings.HasPrefix(command, "gh pr create") || strings.ToValidUTF8(command, "?") != command {
		t.Errorf("long command was not cut on a character boundary: %q", command[len(command)-4:])
	}
}
