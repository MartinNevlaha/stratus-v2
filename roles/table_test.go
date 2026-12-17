package roles

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/MartinNevlaha/stratus-v2/flow"
)

func TestDefault_MatchesSpecTable(t *testing.T) {
	want := map[Role]map[flow.Difficulty]Setting{
		Plan: {
			flow.Simple: {"fable", "low"}, flow.Normal: {"fable", "medium"}, flow.Hard: {"fable", "high"},
		},
		Diagnose: {
			flow.Simple: {"opus", "low"}, flow.Normal: {"opus", "medium"}, flow.Hard: {"fable", "high"},
		},
		Implement: {
			flow.Simple: {"sonnet", "low"}, flow.Normal: {"sonnet", "medium"}, flow.Hard: {"sonnet", "high"},
		},
		Review: {
			flow.Simple: {"opus", "low"}, flow.Normal: {"opus", "medium"}, flow.Hard: {"opus", "high"},
		},
	}
	got := Default()
	if !reflect.DeepEqual(got.Agents, want) {
		t.Errorf("default agents = %+v, want %+v", got.Agents, want)
	}
	if got.Lead == nil || *got.Lead != (Setting{"opus", "high"}) {
		t.Errorf("default lead = %+v, want opus high", got.Lead)
	}
	if got.Coordinator == nil || *got.Coordinator != (Setting{"opus", "medium"}) {
		t.Errorf("default coordinator = %+v, want opus medium", got.Coordinator)
	}
}

func TestDefault_ReturnsIndependentCopies(t *testing.T) {
	a := Default()
	a.Agents[Implement][flow.Hard] = Setting{"haiku", "low"}
	a.Lead.Model = "haiku"
	b := Default()
	if b.For(Implement, flow.Hard) != (Setting{"sonnet", "high"}) || b.Lead.Model != "opus" {
		t.Errorf("Default shares state between calls: %+v", b)
	}
}

func TestRole_LabelAndAgent(t *testing.T) {
	cases := []struct {
		r            Role
		label, agent string
	}{
		{Plan, "Návrh a plán", "navrh-a-plan"},
		{Diagnose, "Diagnostika", "diagnostika"},
		{Implement, "Implementácia", "implementacia"},
		{Review, "Kontrola", "kontrola"},
	}
	for _, c := range cases {
		if c.r.Label() != c.label || c.r.Agent() != c.agent {
			t.Errorf("%s: label %q agent %q, want %q %q", c.r, c.r.Label(), c.r.Agent(), c.label, c.agent)
		}
	}
	if len(AgentRoles) != 4 {
		t.Errorf("AgentRoles has %d entries, want 4", len(AgentRoles))
	}
}

func TestRoleForAgent(t *testing.T) {
	if r, ok := RoleForAgent("implementacia"); !ok || r != Implement {
		t.Errorf("implementacia = %q, %v; want implement, true", r, ok)
	}
	for _, name := range []string{"delivery-code-reviewer", "general-purpose", ""} {
		if r, ok := RoleForAgent(name); ok {
			t.Errorf("%q = %q, true; want false", name, r)
		}
	}
}

func TestEffective_ProjectOverGlobalOverDefault(t *testing.T) {
	global := Table{Agents: map[Role]map[flow.Difficulty]Setting{
		Implement: {flow.Hard: {"opus", "high"}},
	}}
	project := Table{
		Agents: map[Role]map[flow.Difficulty]Setting{
			Implement: {flow.Hard: {"sonnet", "max"}},
		},
		Lead: &Setting{"fable", "high"},
	}
	eff, src := Effective(global, project)

	if got := eff.For(Implement, flow.Hard); got != (Setting{"sonnet", "max"}) || src["implement.hard"] != "project" {
		t.Errorf("implement.hard = %+v from %q, want sonnet max from project", got, src["implement.hard"])
	}
	if got := eff.For(Implement, flow.Normal); got != (Setting{"sonnet", "medium"}) || src["implement.normal"] != "default" {
		t.Errorf("implement.normal = %+v from %q, want sonnet medium from default", got, src["implement.normal"])
	}
	if eff.Lead == nil || *eff.Lead != (Setting{"fable", "high"}) || src["lead"] != "project" {
		t.Errorf("lead = %+v from %q, want fable high from project", eff.Lead, src["lead"])
	}
	if eff.Coordinator == nil || *eff.Coordinator != (Setting{"opus", "medium"}) || src["coordinator"] != "default" {
		t.Errorf("coordinator = %+v from %q, want opus medium from default", eff.Coordinator, src["coordinator"])
	}
	if len(src) != 14 {
		t.Errorf("sources has %d keys, want 14 (12 cells, lead, coordinator)", len(src))
	}
}

func TestEffective_GlobalOverDefault(t *testing.T) {
	global := Table{Coordinator: &Setting{"sonnet", "low"}}
	eff, src := Effective(global, Table{})
	if *eff.Coordinator != (Setting{"sonnet", "low"}) || src["coordinator"] != "global" {
		t.Errorf("coordinator = %+v from %q, want sonnet low from global", eff.Coordinator, src["coordinator"])
	}
}

func TestEffective_DoesNotModifyInputs(t *testing.T) {
	global := Table{Agents: map[Role]map[flow.Difficulty]Setting{Plan: {flow.Simple: {"opus", "low"}}}}
	Effective(global, Table{})
	if len(global.Agents) != 1 || len(global.Agents[Plan]) != 1 {
		t.Errorf("Effective changed its input: %+v", global.Agents)
	}
}

func TestFor_MissingCellIsZero(t *testing.T) {
	if got := (Table{}).For(Plan, flow.Hard); got != (Setting{}) {
		t.Errorf("empty table For = %+v, want zero", got)
	}
}

func TestGlobalPath_UsesAbsoluteXDGConfigHome(t *testing.T) {
	xdg := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", xdg)
	want := filepath.Join(xdg, "stratus", "roles.json")
	if got := GlobalPath(); got != want {
		t.Errorf("GlobalPath = %q, want %q", got, want)
	}
}

func TestGlobalPath_IgnoresRelativeXDGConfigHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", "relative/config")
	want := filepath.Join(home, ".config", "stratus", "roles.json")
	if got := GlobalPath(); got != want {
		t.Errorf("GlobalPath = %q, want %q", got, want)
	}
}

func TestLoadGlobal_MissingFileIsEmpty(t *testing.T) {
	got, err := LoadGlobal(filepath.Join(t.TempDir(), "stratus", "roles.json"))
	if err != nil {
		t.Fatalf("LoadGlobal: %v", err)
	}
	if !reflect.DeepEqual(got, Table{}) {
		t.Errorf("got %+v, want empty table", got)
	}
}

func TestLoadGlobal_MalformedFileReturnsError(t *testing.T) {
	path := filepath.Join(t.TempDir(), "roles.json")
	if err := os.WriteFile(path, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadGlobal(path); err == nil || !strings.Contains(err.Error(), path) {
		t.Errorf("err = %v, want an error naming %s", err, path)
	}
}

func TestSaveGlobal_RoundTrip(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	path := GlobalPath()
	want := Table{
		Agents: map[Role]map[flow.Difficulty]Setting{Review: {flow.Hard: {"fable", "xhigh"}}},
		Lead:   &Setting{"sonnet", "low"},
	}
	if err := SaveGlobal(path, want); err != nil {
		t.Fatalf("SaveGlobal: %v", err)
	}
	got, err := LoadGlobal(path)
	if err != nil {
		t.Fatalf("LoadGlobal: %v", err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("round trip = %+v, want %+v", got, want)
	}
	entries, _ := os.ReadDir(filepath.Dir(path))
	if len(entries) != 1 {
		t.Errorf("directory holds %d entries after save, want only roles.json", len(entries))
	}
}

func TestSaveProject_KeepsOtherKeys(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".stratus.json")
	if err := os.WriteFile(path, []byte(`{"port": 41799, "stt": {"x": 1}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	want := Table{Agents: map[Role]map[flow.Difficulty]Setting{Plan: {flow.Normal: {"opus", "max"}}}}
	if err := SaveProject(path, want); err != nil {
		t.Fatalf("SaveProject: %v", err)
	}
	raw, _ := os.ReadFile(path)
	for _, key := range []string{`"port": 41799`, `"stt"`, `"roles"`} {
		if !strings.Contains(string(raw), key) {
			t.Errorf("%s missing after save:\n%s", key, raw)
		}
	}
	got, err := LoadProject(path)
	if err != nil {
		t.Fatalf("LoadProject: %v", err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("LoadProject = %+v, want %+v", got, want)
	}
}

func TestLoadProject_MissingFileOrKeyIsEmpty(t *testing.T) {
	dir := t.TempDir()
	if got, err := LoadProject(filepath.Join(dir, "none.json")); err != nil || !reflect.DeepEqual(got, Table{}) {
		t.Errorf("missing file: %+v, %v; want empty, nil", got, err)
	}
	path := filepath.Join(dir, ".stratus.json")
	if err := os.WriteFile(path, []byte(`{"port": 1}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := LoadProject(path); err != nil || !reflect.DeepEqual(got, Table{}) {
		t.Errorf("missing key: %+v, %v; want empty, nil", got, err)
	}
}

func TestSaveProject_EmptyTableRemovesKey(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".stratus.json")
	if err := os.WriteFile(path, []byte(`{"port": 1}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := SaveProject(path, Table{Lead: &Setting{"opus", "low"}}); err != nil {
		t.Fatal(err)
	}
	if err := SaveProject(path, Table{}); err != nil {
		t.Fatalf("SaveProject empty: %v", err)
	}
	raw, _ := os.ReadFile(path)
	if strings.Contains(string(raw), "roles") || !strings.Contains(string(raw), `"port"`) {
		t.Errorf("want roles gone and port kept:\n%s", raw)
	}
}

func TestEffective_EmptyModelCellFallsThrough(t *testing.T) {
	global := Table{
		Agents: map[Role]map[flow.Difficulty]Setting{Implement: {flow.Hard: {Model: "opus", Effort: "max"}}},
		Lead:   &Setting{Model: "", Effort: "low"},
	}
	project := Table{
		Agents:      map[Role]map[flow.Difficulty]Setting{Implement: {flow.Hard: {Model: "", Effort: "low"}}},
		Coordinator: &Setting{Model: "", Effort: "low"},
	}
	eff, sources := Effective(global, project)
	if got := eff.For(Implement, flow.Hard); got != (Setting{"opus", "max"}) || sources["implement.hard"] != SourceGlobal {
		t.Errorf("implement.hard = %+v from %s, want the global cell opus max", got, sources["implement.hard"])
	}
	if *eff.Lead != (Setting{"opus", "high"}) || sources["lead"] != SourceDefault {
		t.Errorf("lead = %+v from %s, want the default", *eff.Lead, sources["lead"])
	}
	if *eff.Coordinator != (Setting{"opus", "medium"}) || sources["coordinator"] != SourceDefault {
		t.Errorf("coordinator = %+v from %s, want the default", *eff.Coordinator, sources["coordinator"])
	}
}
