package db

import (
	"reflect"
	"sort"
	"testing"
	"time"
)

func TestWorkflowAgent_StartAndList(t *testing.T) {
	d := openTestDB(t)
	task := 2
	if err := d.StartWorkflowAgent(WorkflowAgent{
		ID: "ag-1", WorkflowID: "wf-1", SessionID: "s1", AgentType: "delivery-backend-engineer",
		Phase: "implement", TaskIndex: &task, TranscriptPath: "/tmp/t.jsonl",
	}); err != nil {
		t.Fatalf("start: %v", err)
	}
	list, err := d.ListWorkflowAgents("wf-1")
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(list) != 1 {
		t.Fatalf("len = %d, want 1", len(list))
	}
	a := list[0]
	if a.Status != "running" || a.AgentType != "delivery-backend-engineer" || a.Phase != "implement" {
		t.Errorf("unexpected agent: %+v", a)
	}
	if a.TaskIndex == nil || *a.TaskIndex != 2 {
		t.Errorf("task index = %v, want 2", a.TaskIndex)
	}
	if a.StartedAt == "" || a.LastActivity == "" {
		t.Errorf("timestamps not set: %+v", a)
	}
}

func TestWorkflowAgent_StartTwiceKeepsOneRow(t *testing.T) {
	d := openTestDB(t)
	for i := 0; i < 2; i++ {
		if err := d.StartWorkflowAgent(WorkflowAgent{ID: "ag-1", WorkflowID: "wf-1", AgentType: "x"}); err != nil {
			t.Fatalf("start: %v", err)
		}
	}
	list, _ := d.ListWorkflowAgents("wf-1")
	if len(list) != 1 {
		t.Fatalf("len = %d, want 1", len(list))
	}
}

func TestWorkflowAgent_TouchCountsToolsAndMergesFiles(t *testing.T) {
	d := openTestDB(t)
	_ = d.StartWorkflowAgent(WorkflowAgent{ID: "ag-1", WorkflowID: "wf-1", AgentType: "x"})
	if err := d.TouchWorkflowAgent("ag-1", "Edit", []string{"a.go", "b.go"}); err != nil {
		t.Fatalf("touch: %v", err)
	}
	if err := d.TouchWorkflowAgent("ag-1", "Write", []string{"b.go", "c.go"}); err != nil {
		t.Fatalf("touch: %v", err)
	}
	list, _ := d.ListWorkflowAgents("wf-1")
	a := list[0]
	if a.ToolCalls != 2 || a.LastTool != "Write" {
		t.Errorf("tool_calls=%d last_tool=%q", a.ToolCalls, a.LastTool)
	}
	if want := []string{"a.go", "b.go", "c.go"}; !reflect.DeepEqual(a.Files, want) {
		t.Errorf("files = %v, want %v", a.Files, want)
	}
}

func TestWorkflowAgent_TouchUnknownAgentIsNoop(t *testing.T) {
	d := openTestDB(t)
	if err := d.TouchWorkflowAgent("missing", "Edit", nil); err != nil {
		t.Fatalf("touch unknown: %v", err)
	}
}

func TestWorkflowAgent_StopSetsVerdictAndEnd(t *testing.T) {
	d := openTestDB(t)
	_ = d.StartWorkflowAgent(WorkflowAgent{ID: "ag-1", WorkflowID: "wf-1", AgentType: "delivery-code-reviewer"})
	if err := d.StopWorkflowAgent("ag-1", "done", ReviewVerdict{Verdict: "FAIL", MustFix: 2, ShouldFix: 1}); err != nil {
		t.Fatalf("stop: %v", err)
	}
	a, _ := d.ListWorkflowAgents("wf-1")
	if a[0].Status != "done" || a[0].EndedAt == "" {
		t.Errorf("not stopped: %+v", a[0])
	}
	if a[0].Verdict != "FAIL" || a[0].MustFix != 2 || a[0].ShouldFix != 1 {
		t.Errorf("verdict not stored: %+v", a[0])
	}
}

func TestFlowFindings_CollectsTheFindingsOfAFlowsAgents(t *testing.T) {
	d := openTestDB(t)
	for _, id := range []string{"a1", "a2", "a3"} {
		wf := "wf-1"
		if id == "a3" {
			wf = "wf-other"
		}
		if err := d.StartWorkflowAgent(WorkflowAgent{ID: id, WorkflowID: wf, AgentType: "kontrola"}); err != nil {
			t.Fatal(err)
		}
	}
	_ = d.StopWorkflowAgent("a1", "done", ReviewVerdict{Verdict: "FAIL", Findings: []string{"[must_fix] a", "[should_fix] b"}})
	_ = d.StopWorkflowAgent("a2", "done", ReviewVerdict{Verdict: "PASS", Findings: []string{"[should_fix] c"}})
	_ = d.StopWorkflowAgent("a3", "done", ReviewVerdict{Verdict: "FAIL", Findings: []string{"[must_fix] foreign"}})

	got, err := d.FlowFindings("wf-1")
	if err != nil {
		t.Fatalf("FlowFindings: %v", err)
	}
	sort.Strings(got)
	if want := []string{"[must_fix] a", "[should_fix] b", "[should_fix] c"}; !reflect.DeepEqual(got, want) {
		t.Errorf("findings = %q, want %q", got, want)
	}
	if got, err = d.FlowFindings("none"); err != nil || len(got) != 0 {
		t.Errorf("unknown flow: %q, %v", got, err)
	}
}

func TestWorkflowLog_SaveAndGet(t *testing.T) {
	d := openTestDB(t)
	if _, err := d.SaveWorkflowLog("wf-1", "s1", "Edit", "a.go"); err != nil {
		t.Fatalf("save: %v", err)
	}
	logs, err := d.GetWorkflowLogs("wf-1", 10)
	if err != nil || len(logs) != 1 || logs[0].ToolName != "Edit" {
		t.Fatalf("logs = %+v err=%v", logs, err)
	}
}

// A DB created by an earlier build has workflow_agents without the token columns;
// reopening it must add them instead of failing every agent query.
func TestWorkflowAgent_MigratesTableWithoutTokenColumns(t *testing.T) {
	path := t.TempDir() + "/old.db"
	d, err := Open(path)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	for _, stmt := range []string{
		`DROP TABLE workflow_agents`,
		`CREATE TABLE workflow_agents (id TEXT PRIMARY KEY, workflow_id TEXT NOT NULL, session_id TEXT NOT NULL DEFAULT '',
		 agent_type TEXT NOT NULL DEFAULT '', phase TEXT NOT NULL DEFAULT '', task_index INTEGER, status TEXT NOT NULL DEFAULT 'running',
		 started_at TEXT NOT NULL, ended_at TEXT NOT NULL DEFAULT '', last_activity TEXT NOT NULL, tool_calls INTEGER NOT NULL DEFAULT 0,
		 last_tool TEXT NOT NULL DEFAULT '', files TEXT NOT NULL DEFAULT '[]', transcript_path TEXT NOT NULL DEFAULT '',
		 verdict TEXT NOT NULL DEFAULT '', must_fix INTEGER NOT NULL DEFAULT 0, should_fix INTEGER NOT NULL DEFAULT 0, suggestion INTEGER NOT NULL DEFAULT 0)`,
	} {
		if _, err := d.SQL().Exec(stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}
	d.Close()

	d2, err := Open(path)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer d2.Close()
	if err := d2.StartWorkflowAgent(WorkflowAgent{ID: "a", WorkflowID: "w", AgentType: "x"}); err != nil {
		t.Fatalf("start: %v", err)
	}
	if err := d2.SetWorkflowAgentUsage("a", 5, 2); err != nil {
		t.Fatalf("usage: %v", err)
	}
	if err := d2.SetWorkflowAgentReportedEffort("a", "high"); err != nil {
		t.Fatalf("reported effort: %v", err)
	}
	if err := d2.StopWorkflowAgent("a", "done", ReviewVerdict{Findings: []string{"[must_fix] x"}}); err != nil {
		t.Fatalf("stop with findings: %v", err)
	}
	if f, err := d2.FlowFindings("w"); err != nil || len(f) != 1 {
		t.Fatalf("findings = %q, %v", f, err)
	}
	list, err := d2.ListWorkflowAgents("w")
	if err != nil || len(list) != 1 || list[0].TokensIn != 5 || list[0].TokensOut != 2 || list[0].ReportedEffort != "high" {
		t.Fatalf("list = %+v err=%v", list, err)
	}
}

func TestWorkflowAgent_StoresAndClearsRoleFields(t *testing.T) {
	d := openTestDB(t)
	if err := d.StartWorkflowAgent(WorkflowAgent{ID: "ag-1", WorkflowID: "wf-1", AgentType: "implementacia",
		Role: "implement", Difficulty: "hard", Model: "sonnet", Effort: "high", ToolUseID: "tu1"}); err != nil {
		t.Fatalf("start: %v", err)
	}
	a, _, _ := d.FindWorkflowAgent("ag-1")
	if a.Role != "implement" || a.Difficulty != "hard" || a.Model != "sonnet" || a.Effort != "high" || a.ToolUseID != "tu1" {
		t.Fatalf("started agent = %+v", a)
	}
	if err := d.SetWorkflowAgentModel("ag-1", "claude-sonnet-4-6"); err != nil {
		t.Fatalf("set model: %v", err)
	}
	if a, _, _ = d.FindWorkflowAgent("ag-1"); a.Model != "claude-sonnet-4-6" || a.Role != "implement" {
		t.Errorf("after model = %+v", a)
	}
	if err := d.SetWorkflowAgentRole("ag-1", AgentRole{}); err != nil {
		t.Fatalf("clear role: %v", err)
	}
	if a, _, _ = d.FindWorkflowAgent("ag-1"); a.Role != "" || a.Difficulty != "" || a.Model != "" || a.Effort != "" || a.ToolUseID != "" {
		t.Errorf("cleared agent = %+v", a)
	}
	r := AgentRole{Role: "review", Difficulty: "normal", Model: "opus", Effort: "medium", ToolUseID: "tu2"}
	if err := d.SetWorkflowAgentRole("ag-1", r); err != nil {
		t.Fatalf("set role: %v", err)
	}
	if a, _, _ = d.FindWorkflowAgent("ag-1"); a.Role != "review" || a.Difficulty != "normal" || a.Model != "opus" || a.Effort != "medium" || a.ToolUseID != "tu2" {
		t.Errorf("set agent = %+v", a)
	}
}

// The level an agent reports is kept beside the effort its launch requested.
func TestWorkflowAgent_StoresReportedEffort(t *testing.T) {
	d := openTestDB(t)
	if err := d.StartWorkflowAgent(WorkflowAgent{ID: "ag-1", WorkflowID: "wf-1", AgentType: "implementacia", Effort: "high"}); err != nil {
		t.Fatalf("start: %v", err)
	}
	if err := d.SetWorkflowAgentReportedEffort("ag-1", "medium"); err != nil {
		t.Fatalf("set reported effort: %v", err)
	}
	if a, _, _ := d.FindWorkflowAgent("ag-1"); a.ReportedEffort != "medium" || a.Effort != "high" {
		t.Errorf("agent = %+v, want reported medium beside requested high", a)
	}
	if list, err := d.ListWorkflowAgents("wf-1"); err != nil || len(list) != 1 || list[0].ReportedEffort != "medium" {
		t.Errorf("list = %+v err=%v", list, err)
	}
	if err := d.SetWorkflowAgentReportedEffort("nope", "low"); err != nil {
		t.Errorf("an unknown agent: %v, want a no-op", err)
	}
}

func TestSumWorkflowAgentUsage_GroupsAgentsStartedSince(t *testing.T) {
	d := openTestDB(t)
	add := func(id, wf, role, difficulty, model string, in, out int) {
		t.Helper()
		if err := d.StartWorkflowAgent(WorkflowAgent{ID: id, WorkflowID: wf, AgentType: "x", Role: role, Difficulty: difficulty, Model: model}); err != nil {
			t.Fatalf("start %s: %v", id, err)
		}
		if err := d.SetWorkflowAgentUsage(id, in, out); err != nil {
			t.Fatalf("usage %s: %v", id, err)
		}
	}
	add("i1", "f1", "implement", "normal", "claude-sonnet-4-6", 100, 10)
	add("i2", "f1", "implement", "normal", "claude-sonnet-4-6", 50, 5)
	add("k1", "f1", "review", "hard", "claude-opus-4-7", 1000, 100)
	add("e1", "wf-2", "", "", "claude-haiku-4-5", 1, 1)
	add("old", "f1", "implement", "normal", "claude-sonnet-4-6", 9000, 900)
	old := time.Now().Add(-40 * 24 * time.Hour).UTC().Format("2006-01-02T15:04:05.000Z")
	if _, err := d.SQL().Exec(`UPDATE workflow_agents SET started_at = ? WHERE id = 'old'`, old); err != nil {
		t.Fatal(err)
	}

	got, err := d.SumWorkflowAgentUsage(time.Now().Add(-30 * 24 * time.Hour))
	if err != nil {
		t.Fatalf("sum: %v", err)
	}
	want := []AgentUsage{
		{FlowID: "f1", Role: "review", Difficulty: "hard", Model: "claude-opus-4-7", Count: 1, TokensIn: 1000, TokensOut: 100},
		{FlowID: "f1", Role: "implement", Difficulty: "normal", Model: "claude-sonnet-4-6", Count: 2, TokensIn: 150, TokensOut: 15},
		{FlowID: "wf-2", Model: "claude-haiku-4-5", Count: 1, TokensIn: 1, TokensOut: 1},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("usage =\n%+v\nwant\n%+v", got, want)
	}
}
