package roles

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MartinNevlaha/stratus-v2/flow"
)

func TestParseInitialize_Fixture(t *testing.T) {
	raw, err := os.ReadFile("testdata/initialize.json")
	if err != nil {
		t.Fatal(err)
	}
	models, err := ParseInitialize(raw)
	if err != nil {
		t.Fatalf("ParseInitialize: %v", err)
	}
	byAlias := map[string]Model{}
	for _, m := range models {
		if _, dup := byAlias[m.Alias]; dup {
			t.Errorf("alias %s listed twice", m.Alias)
		}
		byAlias[m.Alias] = m
	}
	for _, alias := range []string{"opus", "sonnet"} {
		if len(byAlias[alias].Efforts) == 0 {
			t.Errorf("model %s = %+v, want efforts", alias, byAlias[alias])
		}
	}
	for alias := range byAlias {
		switch alias {
		case "fable", "opus", "sonnet", "haiku":
		default:
			t.Errorf("alias %q is none of the four", alias)
		}
	}
}

func TestParseInitialize_DropsUnknownModels(t *testing.T) {
	raw := `{"type":"control_response","response":{"subtype":"success","request_id":"1","response":{"models":[
		{"value":"default","resolvedModel":"claude-opus-5-5","supportedEffortLevels":["low"]},
		{"value":"sonnet","resolvedModel":"claude-sonnet-5-5","supportedEffortLevels":["low","high"]},
		{"value":"gpt-5","resolvedModel":"gpt-5","supportedEffortLevels":["low"]},
		{"value":"claude-haiku-4-5-20251001","resolvedModel":"claude-haiku-4-5-20251001"}]}}}`
	models, err := ParseInitialize([]byte(raw))
	if err != nil {
		t.Fatalf("ParseInitialize: %v", err)
	}
	got := map[string][]string{}
	for _, m := range models {
		got[m.Alias] = m.Efforts
	}
	if len(got) != 3 || len(got["opus"]) != 1 || len(got["sonnet"]) != 2 {
		t.Errorf("models = %+v, want opus (from the default entry), sonnet and haiku only", models)
	}
	if efforts, ok := got["haiku"]; !ok || len(efforts) != 0 {
		t.Errorf("haiku = %v, %v, want listed without efforts", efforts, ok)
	}
}

func TestParseInitialize_NoModels(t *testing.T) {
	for _, raw := range []string{`not json`, `{"response":{"response":{}}}`} {
		if _, err := ParseInitialize([]byte(raw)); err == nil {
			t.Errorf("ParseInitialize(%q) = nil error, want one", raw)
		}
	}
}

func TestStaticCatalog_Aliases(t *testing.T) {
	got := map[string]int{}
	for _, m := range StaticCatalog() {
		got[m.Alias] = len(m.Efforts)
	}
	want := map[string]int{"fable": 5, "opus": 5, "sonnet": 5, "haiku": 5}
	for alias, n := range want {
		if got[alias] != n {
			t.Errorf("static %s has %d efforts, want %d", alias, got[alias], n)
		}
	}
	if len(got) != len(want) {
		t.Errorf("static catalog = %v, want only %v", got, want)
	}
}

func TestValidate_RejectsEffortTheModelLacks(t *testing.T) {
	catalog := []Model{{Alias: "haiku"}, {Alias: "opus", Efforts: []string{"low", "high"}}}
	bad := Table{Agents: map[Role]map[flow.Difficulty]Setting{Implement: {flow.Hard: {Model: "haiku", Effort: "xhigh"}}}}
	err := Validate(bad, catalog)
	if err == nil || !strings.Contains(err.Error(), "implement.hard") {
		t.Fatalf("Validate = %v, want an error naming implement.hard", err)
	}
	ok := Table{Agents: map[Role]map[flow.Difficulty]Setting{Implement: {flow.Hard: {Model: "haiku", Effort: ""}}}}
	if err := Validate(ok, catalog); err != nil {
		t.Errorf("haiku with no effort: %v", err)
	}
}

func TestValidate_RejectsUnknownModel(t *testing.T) {
	catalog := StaticCatalog()
	bad := Table{Agents: map[Role]map[flow.Difficulty]Setting{Review: {flow.Simple: {Model: "gpt-5", Effort: "low"}}}}
	if err := Validate(bad, catalog); err == nil || !strings.Contains(err.Error(), "review.simple") {
		t.Errorf("Validate = %v, want an error naming review.simple", err)
	}
	if err := Validate(Table{Lead: &Setting{Model: "gpt-5"}}, catalog); err == nil || !strings.Contains(err.Error(), "lead") {
		t.Errorf("Validate lead = %v, want an error naming lead", err)
	}
	if err := Validate(Table{Coordinator: &Setting{Model: "opus", Effort: "turbo"}}, catalog); err == nil || !strings.Contains(err.Error(), "coordinator") {
		t.Errorf("Validate coordinator = %v, want an error naming coordinator", err)
	}
}

func TestValidate_RejectsUnknownDifficulty(t *testing.T) {
	bad := Table{Agents: map[Role]map[flow.Difficulty]Setting{Plan: {"extreme": {Model: "opus", Effort: "low"}}}}
	if err := Validate(bad, StaticCatalog()); err == nil || !strings.Contains(err.Error(), "extreme") {
		t.Errorf("Validate = %v, want an error naming extreme", err)
	}
}

func TestValidate_RejectsUnknownRole(t *testing.T) {
	bad := Table{Agents: map[Role]map[flow.Difficulty]Setting{"cook": {flow.Simple: {Model: "opus", Effort: "low"}}}}
	if err := Validate(bad, StaticCatalog()); err == nil || !strings.Contains(err.Error(), "cook") {
		t.Errorf("Validate = %v, want an error naming cook", err)
	}
}

func TestValidate_AcceptsDefault(t *testing.T) {
	if err := Validate(Default(), StaticCatalog()); err != nil {
		t.Errorf("Validate(Default) = %v", err)
	}
}

func fakeClaude(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "claude")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestFetchCatalog_ReadsTheInitializeAnswer(t *testing.T) {
	fixture, err := filepath.Abs("testdata/initialize.json")
	if err != nil {
		t.Fatal(err)
	}
	bin := fakeClaude(t, `read -r line
echo "not json"
echo '{"type":"system"}'
cat "`+fixture+`"
exec sleep 30
`)
	models, err := FetchCatalog(context.Background(), bin)
	if err != nil {
		t.Fatalf("FetchCatalog: %v", err)
	}
	if len(models) < 2 {
		t.Errorf("models = %+v, want the catalog of the fixture", models)
	}
}

func TestFetchCatalog_ClaudeExitsWithoutAnswer(t *testing.T) {
	bin := fakeClaude(t, "read -r line\nexit 1\n")
	if _, err := FetchCatalog(context.Background(), bin); err == nil {
		t.Error("FetchCatalog = nil error, want one")
	}
}

func TestFetchCatalog_MissingBinary(t *testing.T) {
	if _, err := FetchCatalog(context.Background(), filepath.Join(t.TempDir(), "nope")); err == nil {
		t.Error("FetchCatalog = nil error, want one")
	}
}

func TestFetchCatalog_RunsInAnEmptyScratchDirectoryThatIsRemoved(t *testing.T) {
	fixture, err := filepath.Abs("testdata/initialize.json")
	if err != nil {
		t.Fatal(err)
	}
	seen := filepath.Join(t.TempDir(), "cwd")
	bin := fakeClaude(t, `read -r line
pwd > "`+seen+`"
ls -A | wc -l >> "`+seen+`"
cat "`+fixture+`"
`)
	if _, err := FetchCatalog(context.Background(), bin); err != nil {
		t.Fatalf("FetchCatalog: %v", err)
	}
	raw, err := os.ReadFile(seen)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Fields(string(raw))
	if len(lines) != 2 || lines[1] != "0" {
		t.Fatalf("claude saw %q, want its directory and 0 entries", raw)
	}
	cwd, _ := os.Getwd()
	if lines[0] == cwd || strings.HasPrefix(cwd, lines[0]) {
		t.Errorf("claude ran in %s, want a scratch directory apart from the working directory %s", lines[0], cwd)
	}
	if _, err := os.Stat(lines[0]); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("scratch directory %s still exists: %v", lines[0], err)
	}
}

func TestValidate_ModeOnlyOnSessionRoles(t *testing.T) {
	catalog := StaticCatalog()
	for _, mode := range Modes {
		ok := Table{Lead: &Setting{Model: "opus", Mode: mode}, Coordinator: &Setting{Model: "opus", Mode: mode}}
		if err := Validate(ok, catalog); err != nil {
			t.Errorf("mode %q on lead and coordinator: %v", mode, err)
		}
	}
	want := "mode must be one of default, acceptEdits, plan, auto, bypassPermissions"
	for _, bad := range []Table{
		{Lead: &Setting{Model: "opus", Mode: "dontAsk"}},
		{Coordinator: &Setting{Model: "opus", Mode: "yolo"}},
	} {
		if err := Validate(bad, catalog); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("Validate(%+v) = %v, want %q", bad, err, want)
		}
	}
	onCell := Table{Agents: map[Role]map[flow.Difficulty]Setting{Implement: {flow.Hard: {Model: "opus", Effort: "low", Mode: "plan"}}}}
	if err := Validate(onCell, catalog); err == nil || !strings.Contains(err.Error(), "implement.hard") {
		t.Errorf("Validate mode on a role cell = %v, want an error naming implement.hard", err)
	}
}

func TestValidate_AllowBypassOnlyOnSessionCells(t *testing.T) {
	catalog := StaticCatalog()
	for _, allow := range []bool{false, true} {
		ok := Table{Lead: &Setting{Model: "opus", AllowBypass: boolPtr(allow)}, Coordinator: &Setting{Model: "opus", AllowBypass: boolPtr(allow)}}
		if err := Validate(ok, catalog); err != nil {
			t.Errorf("allow_bypass %v on lead and coordinator: %v", allow, err)
		}
		onCell := Table{Agents: map[Role]map[flow.Difficulty]Setting{Implement: {flow.Hard: {Model: "opus", Effort: "low", AllowBypass: boolPtr(allow)}}}}
		want := "implement.hard: allow_bypass is only for lead and coordinator"
		if err := Validate(onCell, catalog); err == nil || err.Error() != want {
			t.Errorf("Validate allow_bypass %v on a role cell = %v, want %q", allow, err, want)
		}
	}
}

func TestValidate_BypassModeNeedsAllowBypass(t *testing.T) {
	catalog := StaticCatalog()
	for _, tc := range []struct {
		name string
		t    Table
		want string
	}{
		{"lead", Table{Lead: &Setting{Model: "opus", Mode: "bypassPermissions", AllowBypass: boolPtr(false)}}, "lead: mode bypassPermissions needs allow_bypass"},
		{"coordinator", Table{Coordinator: &Setting{Model: "opus", Mode: "bypassPermissions", AllowBypass: boolPtr(false)}}, "coordinator: mode bypassPermissions needs allow_bypass"},
	} {
		if err := Validate(tc.t, catalog); err == nil || err.Error() != tc.want {
			t.Errorf("%s: Validate = %v, want %q", tc.name, err, tc.want)
		}
	}
	for _, allow := range []*bool{nil, boolPtr(true)} {
		allowed := Table{Lead: &Setting{Model: "opus", Mode: "bypassPermissions", AllowBypass: allow}}
		if err := Validate(allowed, catalog); err != nil {
			t.Errorf("bypass mode with allow_bypass %v: %v", allow, err)
		}
	}
}
