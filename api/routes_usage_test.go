package api

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/MartinNevlaha/stratus-v2/config"
	"github.com/MartinNevlaha/stratus-v2/db"
	"github.com/MartinNevlaha/stratus-v2/mcp"
	"github.com/MartinNevlaha/stratus-v2/planusage"
)

// usageTestServer is a flow server that also serves GET /api/usage.
func usageTestServer(t *testing.T) (*Server, http.Handler) {
	t.Helper()
	s, _ := flowTestServer(t)
	mux := http.NewServeMux()
	s.registerFlowRoutes(mux)
	s.registerUsageRoutes(mux)
	return s, mux
}

func TestUsage_GroupsByFlowRoleDifficultyModel(t *testing.T) {
	s, h := usageTestServer(t)
	w := doFlow(h, "POST", "/api/flows", `{"title":"Add search","reason":"new feature","session_id":"s1","steps":["plan"]}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("start flow = %d %s", w.Code, w.Body.String())
	}
	f := decodeFlow(t, w)

	agent := func(id, wf, role, difficulty, model string, in, out int) {
		t.Helper()
		if err := s.db.StartWorkflowAgent(db.WorkflowAgent{ID: id, WorkflowID: wf, AgentType: "x", Role: role, Difficulty: difficulty, Model: model}); err != nil {
			t.Fatalf("start %s: %v", id, err)
		}
		if err := s.db.SetWorkflowAgentUsage(id, in, out); err != nil {
			t.Fatalf("usage %s: %v", id, err)
		}
	}
	agent("i1", f.ID, "implement", "normal", "claude-sonnet-4-6", 100, 10)
	agent("i2", f.ID, "implement", "normal", "claude-sonnet-4-6", 50, 5)
	agent("k1", f.ID, "review", "hard", "claude-opus-4-7", 1000, 100)
	agent("e1", "spec-x", "", "", "claude-haiku-4-5", 1, 1)
	agent("old", f.ID, "implement", "normal", "claude-sonnet-4-6", 9000, 900)
	old := time.Now().Add(-40 * 24 * time.Hour)
	if _, err := s.db.SQL().Exec(`UPDATE workflow_agents SET started_at = ? WHERE id = 'old'`, old.UTC().Format("2006-01-02T15:04:05.000Z")); err != nil {
		t.Fatal(err)
	}

	now := time.Now()
	for _, u := range []struct {
		row db.SessionUsageRow
		at  time.Time
	}{
		{db.SessionUsageRow{SessionID: "lead", Role: "lead", Model: "claude-opus-4-7", TokensIn: 500, TokensOut: 50}, now},
		{db.SessionUsageRow{SessionID: "c1", Role: "coordinator", Model: "claude-opus-4-7", FlowID: f.ID, TokensIn: 300, TokensOut: 30}, now},
		{db.SessionUsageRow{SessionID: "c2", Role: "coordinator", Model: "claude-opus-4-7", FlowID: f.ID, TokensIn: 100, TokensOut: 10}, now},
		{db.SessionUsageRow{SessionID: "gone", Role: "lead", Model: "claude-opus-4-7", TokensIn: 7000, TokensOut: 700}, old},
	} {
		if err := s.db.UpsertSessionUsage(u.row, u.at); err != nil {
			t.Fatalf("session usage: %v", err)
		}
	}

	w = doFlow(h, "GET", "/api/usage", "")
	if w.Code != http.StatusOK {
		t.Fatalf("usage = %d %s", w.Code, w.Body.String())
	}
	var got struct {
		Agents   []map[string]any `json:"agents"`
		Sessions []map[string]any `json:"sessions"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode %s: %v", w.Body.String(), err)
	}
	wantAgents := []map[string]any{
		{"flow_id": f.ID, "flow_title": "Add search", "role": "review", "difficulty": "hard", "model": "claude-opus-4-7", "count": 1.0, "tokens_in": 1000.0, "tokens_out": 100.0},
		{"flow_id": f.ID, "flow_title": "Add search", "role": "implement", "difficulty": "normal", "model": "claude-sonnet-4-6", "count": 2.0, "tokens_in": 150.0, "tokens_out": 15.0},
		{"flow_id": "spec-x", "flow_title": "", "role": "", "difficulty": "", "model": "claude-haiku-4-5", "count": 1.0, "tokens_in": 1.0, "tokens_out": 1.0},
	}
	if !reflect.DeepEqual(got.Agents, wantAgents) {
		t.Errorf("agents =\n%v\nwant\n%v", got.Agents, wantAgents)
	}
	wantSessions := []map[string]any{
		{"role": "lead", "model": "claude-opus-4-7", "flow_id": "", "tokens_in": 500.0, "tokens_out": 50.0, "cost_usd": 0.0},
		{"role": "coordinator", "model": "claude-opus-4-7", "flow_id": f.ID, "tokens_in": 400.0, "tokens_out": 40.0, "cost_usd": 0.0},
	}
	if !reflect.DeepEqual(got.Sessions, wantSessions) {
		t.Errorf("sessions =\n%v\nwant\n%v", got.Sessions, wantSessions)
	}
}

func TestUsage_EmptyListsAreArrays(t *testing.T) {
	_, h := usageTestServer(t)
	w := doFlow(h, "GET", "/api/usage?days=7", "")
	if w.Code != http.StatusOK || strings.TrimSpace(w.Body.String()) != `{"agents":[],"sessions":[]}` {
		t.Errorf("usage = %d %s", w.Code, w.Body.String())
	}
}

func TestUsage_DaysBounds400(t *testing.T) {
	_, h := usageTestServer(t)
	for _, days := range []string{"0", "366", "-1", "abc", "1.5"} {
		w := doFlow(h, "GET", "/api/usage?days="+days, "")
		if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "days must be a whole number from 1 to 365") {
			t.Errorf("days=%s = %d %s, want 400 naming the bounds", days, w.Code, w.Body.String())
		}
	}
	for _, days := range []string{"1", "365"} {
		if w := doFlow(h, "GET", "/api/usage?days="+days, ""); w.Code != http.StatusOK {
			t.Errorf("days=%s = %d %s, want 200", days, w.Code, w.Body.String())
		}
	}
}

// planUsageTestServer serves GET /api/plan-usage from a fresh data dir.
func planUsageTestServer(t *testing.T) (string, http.Handler) {
	t.Helper()
	s, _ := flowTestServer(t)
	s.cfg = &config.Config{DataDir: t.TempDir()}
	mux := http.NewServeMux()
	s.registerUsageRoutes(mux)
	return s.cfg.DataDir, mux
}

func TestPlanUsage_ReturnsSavedWindows(t *testing.T) {
	dir, h := planUsageTestServer(t)
	saved := planusage.Usage{
		FiveHour:  &planusage.Window{UsedPercentage: 42.5, ResetsAt: 1797590000},
		UpdatedAt: time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC),
	}
	if err := planusage.Save(dir, saved); err != nil {
		t.Fatal(err)
	}
	w := doFlow(h, "GET", "/api/plan-usage", "")
	want := `{"five_hour":{"used_percentage":42.5,"resets_at":1797590000},"seven_day":null,"updated_at":"2026-12-18T09:00:00Z"}`
	if w.Code != http.StatusOK || strings.TrimSpace(w.Body.String()) != want {
		t.Errorf("plan usage = %d %s, want %s", w.Code, w.Body.String(), want)
	}
}

func TestPlanUsage_NoFileIsNulls(t *testing.T) {
	_, h := planUsageTestServer(t)
	w := doFlow(h, "GET", "/api/plan-usage", "")
	if w.Code != http.StatusOK || strings.TrimSpace(w.Body.String()) != `{"five_hour":null,"seven_day":null,"updated_at":null}` {
		t.Errorf("plan usage without a file = %d %s", w.Code, w.Body.String())
	}
}

func TestPlanUsage_CorruptFile500(t *testing.T) {
	dir, h := planUsageTestServer(t)
	if err := os.WriteFile(filepath.Join(dir, planusage.FileName), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if w := doFlow(h, "GET", "/api/plan-usage", ""); w.Code != http.StatusInternalServerError {
		t.Errorf("plan usage with a corrupt file = %d %s, want 500", w.Code, w.Body.String())
	}
}

func TestUsage_SumsSessionCost(t *testing.T) {
	s, h := usageTestServer(t)
	now := time.Now()
	for _, row := range []db.SessionUsageRow{
		{SessionID: "a", Role: "lead", Model: "claude-opus-4-7", TokensIn: 10, CostUSD: 12.4},
		{SessionID: "b", Role: "lead", Model: "claude-opus-4-7", TokensIn: 10, CostUSD: 7.6},
		{SessionID: "c", Role: "coordinator", Model: "claude-opus-4-7", TokensIn: 5, CostUSD: 1.5},
	} {
		if err := s.db.UpsertSessionUsage(row, now); err != nil {
			t.Fatal(err)
		}
	}
	w := doFlow(h, "GET", "/api/usage", "")
	var got struct {
		Sessions []map[string]any `json:"sessions"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode %s: %v", w.Body.String(), err)
	}
	if len(got.Sessions) != 2 || got.Sessions[0]["cost_usd"] != 20.0 || got.Sessions[1]["cost_usd"] != 1.5 {
		t.Errorf("sessions = %v, want the lead's cost 20 and the coordinator's 1.5", got.Sessions)
	}
}

// toolUsageTestServer serves GET /api/usage/tools.
func toolUsageTestServer(t *testing.T) (*Server, http.Handler) {
	t.Helper()
	s, _ := flowTestServer(t)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/usage/tools", s.handleToolUsage)
	return s, mux
}

func TestToolUsage_ListsUncalledToolsWithZero(t *testing.T) {
	s, h := toolUsageTestServer(t)
	for i := 0; i < 3; i++ {
		if err := s.db.CountToolCall("search", time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.db.SaveEvent(db.SaveEventInput{Actor: "agent", Type: "decision", Text: "x"}); err != nil {
		t.Fatal(err)
	}
	w := doFlow(h, "GET", "/api/usage/tools", "")
	if w.Code != http.StatusOK {
		t.Fatalf("usage/tools = %d %s", w.Code, w.Body.String())
	}
	var out struct {
		Days  int `json:"days"`
		Tools []struct {
			Tool  string `json:"tool"`
			Calls int    `json:"calls"`
		} `json:"tools"`
		Events []db.EventCount `json:"events"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.Days != 30 {
		t.Errorf("days = %d, want 30", out.Days)
	}
	if len(out.Tools) != len(mcp.ToolNames()) {
		t.Errorf("%d tools listed, want %d", len(out.Tools), len(mcp.ToolNames()))
	}
	if len(out.Tools) == 0 || out.Tools[0].Tool != "search" || out.Tools[0].Calls != 3 {
		t.Errorf("first tool = %+v, want search with 3 calls", out.Tools)
	}
	byName := map[string]int{}
	for _, tl := range out.Tools {
		byName[tl.Tool] = tl.Calls
	}
	if calls, ok := byName["save_memory"]; !ok || calls != 0 {
		t.Errorf("save_memory = %d (listed %v), want listed with 0", calls, ok)
	}
	for i := 2; i < len(out.Tools); i++ { // the zero-call tail is ordered by name
		if out.Tools[i].Calls == 0 && out.Tools[i-1].Calls == 0 && out.Tools[i-1].Tool > out.Tools[i].Tool {
			t.Errorf("tools not sorted by name: %s before %s", out.Tools[i-1].Tool, out.Tools[i].Tool)
		}
	}
	if !reflect.DeepEqual(out.Events, []db.EventCount{{Actor: "agent", Type: "decision", Count: 1}}) {
		t.Errorf("events = %+v", out.Events)
	}
}

func TestToolUsage_RejectsBadDays(t *testing.T) {
	_, h := toolUsageTestServer(t)
	for _, days := range []string{"0", "366", "x"} {
		w := doFlow(h, "GET", "/api/usage/tools?days="+days, "")
		if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "days must be a whole number from 1 to 365") {
			t.Errorf("days=%s = %d %s, want 400 naming the bounds", days, w.Code, w.Body.String())
		}
	}
}
