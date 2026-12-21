package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MartinNevlaha/stratus-v2/config"
	"github.com/MartinNevlaha/stratus-v2/db"
	"github.com/MartinNevlaha/stratus-v2/flow"
	"github.com/MartinNevlaha/stratus-v2/orchestration"
	"github.com/MartinNevlaha/stratus-v2/roles"
	"github.com/MartinNevlaha/stratus-v2/terminal"
	"github.com/MartinNevlaha/stratus-v2/vexor"
	"github.com/MartinNevlaha/stratus-v2/waits"
)

// coordinatorTestServer is a server with the flow routes, a fake terminal manager, a fake
// claude and a fake stratus binary.
func coordinatorTestServer(t *testing.T) (*Server, *fakeTerminals, http.Handler) {
	t.Helper()
	return newCoordinatorTestServer(t, false)
}

// coordinatorTestServerFileDB is coordinatorTestServer on a file-backed database, for tests
// that send concurrent requests.
func coordinatorTestServerFileDB(t *testing.T) (*Server, *fakeTerminals, http.Handler) {
	t.Helper()
	return newCoordinatorTestServer(t, true)
}

func newCoordinatorTestServer(t *testing.T, fileDB bool) (*Server, *fakeTerminals, http.Handler) {
	t.Helper()
	s, fake := newTerminalsServer(t, t.TempDir())
	if fileDB {
		s.db = setupFileTestDB(t)
	}
	s.coordinator = orchestration.NewCoordinator(s.db)
	s.vexor = vexor.New("__nonexistent_vexor_binary__", "", 1, 1)
	s.executable = func() (string, error) { return "/opt/stratus/stratus", nil }
	s.initFlows()
	mux := http.NewServeMux()
	s.registerFlowRoutes(mux)
	return s, fake, mux
}

// approveResponse is the body of POST /api/flows/{id}/approve.
type approveResponse struct {
	ID          string             `json:"id"`
	Approval    *flow.Approval     `json:"approval"`
	Coordinator coordinatorOutcome `json:"coordinator"`
}

func approve(t *testing.T, h http.Handler, id string) approveResponse {
	t.Helper()
	// The coordinator tests ask for the Koordinátor; a plain approval starts none.
	w := doFlow(h, "POST", "/api/flows/"+id+"/approve", `{"summary":"Adds search in two tasks","coordinator":true}`)
	if w.Code != http.StatusOK {
		t.Fatalf("approve = %d %s", w.Code, w.Body.String())
	}
	var out approveResponse
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode approve: %v (%s)", err, w.Body.String())
	}
	return out
}

func lastHistory(f flow.Flow) string {
	if len(f.History) == 0 {
		return ""
	}
	return f.History[len(f.History)-1].Change
}

func TestApprove_StartsCoordinator(t *testing.T) {
	t.Setenv("ANTHROPIC_API_KEY", "k")
	s, fake, h := coordinatorTestServer(t)
	s.cfg.Port = 41999
	f := startFlowWithPlan(t, h)

	out := approve(t, h, f.ID)

	if out.Approval == nil || out.ID != f.ID {
		t.Fatalf("approve lost the flow: %+v", out)
	}
	if !out.Coordinator.Requested || !out.Coordinator.Started || out.Coordinator.Label != "Koordinátor" || out.Coordinator.Reason != "" {
		t.Errorf("coordinator = %+v, want asked for and started in Koordinátor", out.Coordinator)
	}
	if len(fake.created) != 1 {
		t.Fatalf("created %d terminals, want 1", len(fake.created))
	}
	opts := fake.created[0]
	if opts.Kind != terminal.KindCoordinator || opts.Label != "Koordinátor" || opts.FlowID != f.ID || opts.PermissionMode != "auto" {
		t.Errorf("options = %+v", opts)
	}
	if opts.Model != "opus" || opts.Effort != "medium" {
		t.Errorf("options model/effort = %q/%q, want the coordinator's opus/medium", opts.Model, opts.Effort)
	}
	name := "Koordinátor · Add search"
	prompt := "Zrealizuj schválený plán " + f.PlanPath + " skillom superpowers:subagent-driven-development. Flow: " + f.ID +
		". Keď Realizácia skončí, pošli výsledok relácii Vedenia tohto projektu; nájdeš ju cez ListAgents."
	want := []string{"/opt/stratus/stratus", "coordinator-run", "--flow", f.ID, "--",
		"/fake/claude", "--agent", "koordinator", "--model", "opus", "--effort", "medium", "--permission-mode", "auto",
		"--allow-dangerously-skip-permissions", "--remote-control", name, "--name", name, prompt}
	if !reflect.DeepEqual(opts.Command, want) {
		t.Errorf("command =\n%q\nwant\n%q", opts.Command, want)
	}
	for _, kv := range []string{"STRATUS_ROLE=coordinator", "STRATUS_FLOW_ID=" + f.ID, "STRATUS_PORT=41999",
		"STRATUS_PROJECT_ROOT=" + s.projectRoot, "CLAUDE_CODE_DISABLE_WORKFLOWS=1", "CLAUDE_CODE_DISABLE_FAST_MODE=1"} {
		if !slices.Contains(opts.Env, kv) {
			t.Errorf("env %q lacks %s", opts.Env, kv)
		}
	}
	if !slices.Contains(opts.Unset, "ANTHROPIC_API_KEY") {
		t.Errorf("unset = %q, want the Remote Control blockers dropped", opts.Unset)
	}

	got, err := s.flows.Get(f.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Coordinator == nil || got.Coordinator.TerminalID != fake.createdID[0] || got.Coordinator.Label != "Koordinátor" {
		t.Errorf("flow coordinator = %+v", got.Coordinator)
	}
	if h := lastHistory(*got); h != "Koordinátor spustený v záložke „Koordinátor“" {
		t.Errorf("last history = %q", h)
	}
}

func TestStartCoordinator_SecondStart409(t *testing.T) {
	_, fake, h := coordinatorTestServer(t)
	f := startFlowWithPlan(t, h)
	approve(t, h, f.ID)

	w := doFlow(h, "POST", "/api/flows/"+f.ID+"/coordinator", "")
	if w.Code != http.StatusConflict {
		t.Fatalf("second start = %d %s, want 409", w.Code, w.Body.String())
	}
	if msg := errorOf(t, w.Body.Bytes()); msg != "Koordinátor už beží v záložke „Koordinátor“" {
		t.Errorf("message = %q", msg)
	}
	if len(fake.created) != 1 {
		t.Errorf("created %d terminals, want 1", len(fake.created))
	}
}

func TestStartCoordinator_RouteStartsWithNextLabel(t *testing.T) {
	s, fake, h := coordinatorTestServer(t)
	s.lookClaude = func() (string, error) { return "", errors.New("no claude") }
	f := startFlowWithPlan(t, h)
	approve(t, h, f.ID) // claude missing: approved, no coordinator
	s.lookClaude = func() (string, error) { return "/fake/claude", nil }
	fake.infos = append(fake.infos, terminal.Info{ID: "coordinator-old", Kind: terminal.KindCoordinator, Label: "Koordinátor", FlowID: "flow-other"})

	w := doFlow(h, "POST", "/api/flows/"+f.ID+"/coordinator", "")
	if w.Code != http.StatusCreated {
		t.Fatalf("start = %d %s, want 201", w.Code, w.Body.String())
	}
	var out struct {
		TerminalID string `json:"terminal_id"`
		Label      string `json:"label"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.Label != "Koordinátor 2" || out.TerminalID == "" || out.TerminalID != fake.createdID[0] {
		t.Errorf("response = %+v, want Koordinátor 2 and the new terminal", out)
	}
	got, _ := s.flows.Get(f.ID)
	if got.Coordinator == nil || got.Coordinator.Error != "" || got.Coordinator.Label != "Koordinátor 2" {
		t.Errorf("flow coordinator = %+v, want the new one without the old error", got.Coordinator)
	}
}

func TestStartCoordinator_ConcurrentStartsOnlyOne(t *testing.T) {
	s, fake, h := coordinatorTestServer(t)
	s.lookClaude = func() (string, error) { return "", errors.New("no claude") }
	f := startFlowWithPlan(t, h)
	approve(t, h, f.ID)
	s.lookClaude = func() (string, error) { return "/fake/claude", nil }
	stored, _ := s.flows.Get(f.ID)

	var wg sync.WaitGroup
	var started atomic.Int32
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := s.startCoordinator(stored); err == nil {
				started.Add(1)
			}
		}()
	}
	wg.Wait()
	if started.Load() != 1 || len(fake.created) != 1 {
		t.Errorf("started %d, created %d terminals, want 1 and 1", started.Load(), len(fake.created))
	}
}

func TestStartCoordinator_StaleApproval409(t *testing.T) {
	s, fake, h := coordinatorTestServer(t)
	f := startFlowWithPlan(t, h)
	approve(t, h, f.ID)
	fake.infos = nil // the coordinator has gone

	// The plan changes after the approval.
	if err := os.WriteFile(f.PlanPath, []byte(approvalPlanMD+"\n### Task 3: Three\n\nz\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(map[string]any{"session_id": "s1", "kind": "file", "paths": []string{f.PlanPath}})
	if w := doFlow(h, "POST", "/api/flows/observe", string(body)); w.Code != http.StatusOK {
		t.Fatalf("observe = %d %s", w.Code, w.Body.String())
	}

	w := doFlow(h, "POST", "/api/flows/"+f.ID+"/coordinator", "")
	if w.Code != http.StatusConflict {
		t.Fatalf("start = %d %s, want 409", w.Code, w.Body.String())
	}
	if msg := errorOf(t, w.Body.Bytes()); msg != "plán nie je schválený alebo sa po schválení zmenil" {
		t.Errorf("message = %q", msg)
	}
	if len(fake.created) != 1 {
		t.Errorf("created %d terminals, want only the first", len(fake.created))
	}
	got, _ := s.flows.Get(f.ID)
	if got.Coordinator.Error != "" {
		t.Errorf("a refused start was recorded as a failure: %+v", got.Coordinator)
	}
}

func TestStartCoordinator_UnapprovedAndUnknown(t *testing.T) {
	_, _, h := coordinatorTestServer(t)
	f := startFlowWithPlan(t, h)
	if w := doFlow(h, "POST", "/api/flows/"+f.ID+"/coordinator", ""); w.Code != http.StatusConflict {
		t.Errorf("unapproved start = %d %s, want 409", w.Code, w.Body.String())
	}
	if w := doFlow(h, "POST", "/api/flows/nope/coordinator", ""); w.Code != http.StatusNotFound {
		t.Errorf("unknown flow = %d %s, want 404", w.Code, w.Body.String())
	}
}

// plainApprove approves the flow's plan without asking for the Koordinátor.
func plainApprove(t *testing.T, h http.Handler, id string) approveResponse {
	t.Helper()
	w := doFlow(h, "POST", "/api/flows/"+id+"/approve", `{"summary":"Adds search in two tasks"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("approve = %d %s", w.Code, w.Body.String())
	}
	var out approveResponse
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode approve: %v (%s)", err, w.Body.String())
	}
	return out
}

func TestApprove_WithoutCoordinatorStartsNothing(t *testing.T) {
	s, fake, h := coordinatorTestServer(t)
	f := startFlowWithPlan(t, h)

	out := plainApprove(t, h, f.ID)

	if out.Approval == nil {
		t.Fatalf("approve = %+v, want the plan approved", out)
	}
	if out.Coordinator != (coordinatorOutcome{}) {
		t.Errorf("coordinator = %+v, want none asked for and none started", out.Coordinator)
	}
	if len(fake.created) != 0 {
		t.Errorf("created %d terminals, want none: Vedenie carries out the plan", len(fake.created))
	}
	if got, _ := s.flows.Get(f.ID); got.Coordinator != nil {
		t.Errorf("flow coordinator = %+v, want none", got.Coordinator)
	}
}

func TestApprove_WithoutCoordinatorNamesTheOneRunning(t *testing.T) {
	_, fake, h := coordinatorTestServer(t)
	f := startFlowWithPlan(t, h)
	approve(t, h, f.ID)
	// The plan changes and is approved again, without asking, while the Koordinátor runs.
	if err := os.WriteFile(f.PlanPath, []byte(approvalPlanMD+"\n### Task 3: Three\n\nz\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(map[string]any{"session_id": "s1", "kind": "file", "paths": []string{f.PlanPath}})
	doFlow(h, "POST", "/api/flows/observe", string(body))

	out := plainApprove(t, h, f.ID)

	if want := (coordinatorOutcome{Started: true, Label: "Koordinátor"}); out.Coordinator != want {
		t.Errorf("coordinator = %+v, want %+v", out.Coordinator, want)
	}
	if len(fake.created) != 1 {
		t.Errorf("created %d terminals, want 1", len(fake.created))
	}
}

func TestApprove_CoordinatorFailureStillApproves(t *testing.T) {
	s, fake, h := coordinatorTestServer(t)
	s.lookClaude = func() (string, error) { return "", errors.New("claude is neither on PATH nor in /home/u/.local/bin") }
	f := startFlowWithPlan(t, h)

	out := approve(t, h, f.ID)

	reason := "claude sa nenašiel na PATH ani v ~/.local/bin"
	if out.Approval == nil || out.Coordinator.Started || out.Coordinator.Reason != reason {
		t.Fatalf("approve = %+v, want approved and the coordinator not started", out)
	}
	if len(fake.created) != 0 {
		t.Errorf("created %d terminals, want none", len(fake.created))
	}
	got, _ := s.flows.Get(f.ID)
	if got.Approval == nil || got.Coordinator == nil || got.Coordinator.Error != reason {
		t.Errorf("flow approval = %+v coordinator = %+v", got.Approval, got.Coordinator)
	}
	if h := lastHistory(*got); h != "Koordinátor sa nespustil: "+reason {
		t.Errorf("last history = %q", h)
	}
}

func TestApprove_CoordinatorAlreadyRunningCountsAsStarted(t *testing.T) {
	s, fake, h := coordinatorTestServer(t)
	f := startFlowWithPlan(t, h)
	approve(t, h, f.ID)
	// The plan changes and is approved again while the coordinator runs.
	if err := os.WriteFile(f.PlanPath, []byte(approvalPlanMD+"\n### Task 3: Three\n\nz\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(map[string]any{"session_id": "s1", "kind": "file", "paths": []string{f.PlanPath}})
	doFlow(h, "POST", "/api/flows/observe", string(body))

	out := approve(t, h, f.ID)

	if !out.Coordinator.Started || out.Coordinator.Label != "Koordinátor" {
		t.Errorf("coordinator = %+v, want the running one", out.Coordinator)
	}
	if len(fake.created) != 1 {
		t.Errorf("created %d terminals, want 1", len(fake.created))
	}
	got, _ := s.flows.Get(f.ID)
	if got.Coordinator.Error != "" || got.Coordinator.Label != "Koordinátor" {
		t.Errorf("flow coordinator = %+v", got.Coordinator)
	}
}

func TestCoordinatorReady_RecordsWorktree(t *testing.T) {
	s, _, h := coordinatorTestServer(t)
	f := startFlowWithPlan(t, h)
	ch := make(chan Message, 8)
	s.hub.mu.Lock()
	s.hub.clients[&wsClient{send: ch}] = struct{}{}
	s.hub.mu.Unlock()

	dir := filepath.Join(s.projectRoot, ".stratus", "worktrees", f.ID)
	body, _ := json.Marshal(map[string]string{"worktree": dir, "branch": "flow/" + f.ID})
	w := doFlow(h, "POST", "/api/flows/"+f.ID+"/coordinator/ready", string(body))
	if w.Code != http.StatusOK {
		t.Fatalf("ready = %d %s", w.Code, w.Body.String())
	}
	got, _ := s.flows.Get(f.ID)
	if got.Worktree != dir || got.Branch != "flow/"+f.ID {
		t.Errorf("worktree = %q branch = %q", got.Worktree, got.Branch)
	}
	if h := lastHistory(*got); h != "Worktree pripravený: "+dir+" (vetva flow/"+f.ID+")" {
		t.Errorf("last history = %q", h)
	}
	if msgs := drainHub(ch); len(msgs) == 0 || msgs[len(msgs)-1].Type != "flow_updated" {
		t.Errorf("broadcasts = %+v, want flow_updated", msgs)
	}
}

func TestCoordinatorReady_RecordsFailure(t *testing.T) {
	s, _, h := coordinatorTestServer(t)
	f := startFlowWithPlan(t, h)
	approve(t, h, f.ID)

	w := doFlow(h, "POST", "/api/flows/"+f.ID+"/coordinator/ready", `{"error":"git worktree add: exit status 128"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("ready = %d %s", w.Code, w.Body.String())
	}
	got, _ := s.flows.Get(f.ID)
	if got.Coordinator == nil || got.Coordinator.Error != "git worktree add: exit status 128" || got.Coordinator.Label != "" {
		t.Errorf("coordinator = %+v, want the error alone", got.Coordinator)
	}
	if h := lastHistory(*got); h != "Koordinátor sa nespustil: git worktree add: exit status 128" {
		t.Errorf("last history = %q", h)
	}
}

func TestCoordinatorReady_RejectsInvalid(t *testing.T) {
	_, _, h := coordinatorTestServer(t)
	f := startFlowWithPlan(t, h)
	for _, body := range []string{`{}`, `{"worktree":"rel/dir","branch":"b"}`, `{"worktree":"/abs"}`, `not json`} {
		if w := doFlow(h, "POST", "/api/flows/"+f.ID+"/coordinator/ready", body); w.Code != http.StatusBadRequest {
			t.Errorf("body %s = %d %s, want 400", body, w.Code, w.Body.String())
		}
	}
	if w := doFlow(h, "POST", "/api/flows/nope/coordinator/ready", `{"worktree":"/abs","branch":"b"}`); w.Code != http.StatusNotFound {
		t.Errorf("unknown flow = %d, want 404", w.Code)
	}
}

func TestCoordinatorPrompt_LeadNameUnknown(t *testing.T) {
	got := coordinatorPrompt("/p/docs/superpowers/plans/x.md", "flow-x", "")
	want := "Zrealizuj schválený plán /p/docs/superpowers/plans/x.md skillom superpowers:subagent-driven-development. Flow: flow-x. " +
		"Keď Realizácia skončí, pošli výsledok relácii Vedenia tohto projektu; nájdeš ju cez ListAgents."
	if got != want {
		t.Errorf("prompt =\n%s\nwant\n%s", got, want)
	}
}

func TestStartCoordinator_NamesTheLeadSession(t *testing.T) {
	s, fake, h := coordinatorTestServer(t)
	fake.infos = append(fake.infos, terminal.Info{ID: "lead-1", Kind: terminal.KindLead, Label: "Vedenie 2"})
	if _, _, err := s.db.ApplySessionEvent(db.SessionEvent{Event: db.SessionEventStart, SessionID: "s1", TerminalID: "lead-1"}, time.Now()); err != nil {
		t.Fatal(err)
	}
	f := startFlowWithPlan(t, h)
	approve(t, h, f.ID)

	cmd := fake.created[0].Command
	want := "Keď Realizácia skončí, pošli výsledok relácii „Vedenie 2 · " + filepath.Base(s.projectRoot) + "“ správou cez SendMessage."
	if prompt := cmd[len(cmd)-1]; !strings.HasSuffix(prompt, want) {
		t.Errorf("prompt = %q, want it to end with %q", prompt, want)
	}
}

// leadSessionOnTerminal stores a session that ran in the lead terminal and returns its id.
func leadSessionOnTerminal(t *testing.T, s *Server, terminalID string) string {
	t.Helper()
	if _, _, err := s.db.ApplySessionEvent(db.SessionEvent{Event: db.SessionEventStart, SessionID: "s1", TerminalID: terminalID}, time.Now()); err != nil {
		t.Fatal(err)
	}
	return "s1"
}

func TestLeadSessionName_UsesTheStoredName(t *testing.T) {
	s, fake, _ := coordinatorTestServer(t)
	fake.infos = append(fake.infos, terminal.Info{ID: "lead-1", Kind: terminal.KindLead, Label: "Vedenie",
		SessionName: "Vedenie · shop · 20.12. 14:05"})
	id := leadSessionOnTerminal(t, s, "lead-1")
	if got, want := s.leadSessionName(id), "Vedenie · shop · 20.12. 14:05"; got != want {
		t.Errorf("leadSessionName = %q, want %q", got, want)
	}
}

func TestLeadSessionName_FallsBackForTerminalsWithoutAName(t *testing.T) {
	s, fake, _ := coordinatorTestServer(t)
	s.projectRoot = "/p/shop"
	fake.infos = append(fake.infos, terminal.Info{ID: "lead-1", Kind: terminal.KindLead, Label: "Vedenie"})
	id := leadSessionOnTerminal(t, s, "lead-1")
	if got, want := s.leadSessionName(id), "Vedenie · shop"; got != want {
		t.Errorf("leadSessionName = %q, want %q", got, want)
	}
}

func TestStartCoordinator_PlanPathFromRel(t *testing.T) {
	s, fake, h := coordinatorTestServer(t)
	f := startFlowWithPlan(t, h)
	approve(t, h, f.ID)
	fake.infos = nil
	stored, _ := s.flows.Get(f.ID)
	stored.PlanPath = ""
	if _, err := s.startCoordinator(stored); err != nil {
		t.Fatal(err)
	}
	cmd := fake.created[len(fake.created)-1].Command
	want := "Zrealizuj schválený plán " + filepath.Join(s.projectRoot, f.PlanRel) + " skillom"
	if prompt := cmd[len(cmd)-1]; !strings.HasPrefix(prompt, want) {
		t.Errorf("prompt = %q, want it to start with %q", prompt, want)
	}

	fake.infos = nil
	stored.PlanRel = ""
	if _, err := s.startCoordinator(stored); !errors.Is(err, errNoPlan) {
		t.Errorf("no plan err = %v, want errNoPlan", err)
	}
}

func TestStartCoordinator_InvalidModeFallsBackToDefault(t *testing.T) {
	s, fake, h := coordinatorTestServer(t)
	if err := os.WriteFile(filepath.Join(s.projectRoot, ".stratus.json"),
		[]byte(`{"roles":{"coordinator":{"model":"sonnet","effort":"","mode":"yolo"}}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	f := startFlowWithPlan(t, h)
	approve(t, h, f.ID)

	cmd := fake.created[0].Command
	if i := slices.Index(cmd, "--model"); i < 0 || cmd[i+1] != "sonnet" {
		t.Errorf("command = %q, want --model sonnet", cmd)
	}
	if slices.Contains(cmd, "--effort") {
		t.Errorf("command = %q, want no --effort", cmd)
	}
	if i := slices.Index(cmd, "--permission-mode"); i < 0 || cmd[i+1] != "auto" {
		t.Errorf("command = %q, want --permission-mode auto", cmd)
	}
	if fake.created[0].PermissionMode != "auto" {
		t.Errorf("permission mode = %q, want auto", fake.created[0].PermissionMode)
	}
}

func TestCoordinatorName_CutTo60Runes(t *testing.T) {
	got := coordinatorName(strings.Repeat("š", 80))
	if n := len([]rune(got)); n != 60 || !strings.HasPrefix(got, "Koordinátor · ") {
		t.Errorf("name = %q (%d runes), want 60 runes starting with Koordinátor · ", got, n)
	}
}

func errorOf(t *testing.T, body []byte) string {
	t.Helper()
	var out struct {
		Error string `json:"error"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("decode error body: %v (%s)", err, body)
	}
	return out.Error
}

func TestOnTerminalExit_ForgetsTheCoordinatorTab(t *testing.T) {
	s, fake, h := coordinatorTestServer(t)
	f := startFlowWithPlan(t, h)
	approve(t, h, f.ID)
	id := fake.createdID[0]
	fake.infos = nil // the terminal has left the list
	ch := listenHub(s.hub)

	s.onTerminalExit(id)

	got, _ := s.flows.Get(f.ID)
	if got.Coordinator == nil || got.Coordinator.TerminalID != "" || got.Coordinator.Label != "" || got.Coordinator.StartedAt == "" {
		t.Errorf("coordinator = %+v, want the tab forgotten and the start kept", got.Coordinator)
	}
	if h := lastHistory(*got); h != "Koordinátor skončil: záložka „Koordinátor“ sa zavrela." {
		t.Errorf("last history = %q", h)
	}
	updated := false
	for _, m := range drainHub(ch) {
		updated = updated || m.Type == "flow_updated"
	}
	if !updated {
		t.Error("no flow_updated broadcast")
	}
	// The card offers the start again, and the route starts a new one.
	if w := doFlow(h, "POST", "/api/flows/"+f.ID+"/coordinator", ""); w.Code != http.StatusCreated {
		t.Errorf("restart = %d %s, want 201", w.Code, w.Body.String())
	}
}

func TestOnTerminalExit_LeadTerminalChangesNoFlow(t *testing.T) {
	s, fake, h := coordinatorTestServer(t)
	f := startFlowWithPlan(t, h)
	approve(t, h, f.ID)
	before, _ := s.flows.Get(f.ID)
	fake.infos = append(fake.infos, terminal.Info{ID: "lead-1", Kind: terminal.KindLead, Label: "Vedenie"})

	s.onTerminalExit("lead-1")

	got, _ := s.flows.Get(f.ID)
	if got.UpdatedAt != before.UpdatedAt || len(got.History) != len(before.History) || got.Coordinator.Label != "Koordinátor" {
		t.Errorf("flow changed on a lead exit: coordinator %+v, history %d → %d", got.Coordinator, len(before.History), len(got.History))
	}
}

func TestOnTerminalExit_ClosedFlowUnchanged(t *testing.T) {
	s, fake, h := coordinatorTestServer(t)
	f := startFlowWithPlan(t, h)
	approve(t, h, f.ID)
	if w := doFlow(h, "POST", "/api/flows/"+f.ID+"/close", ""); w.Code != http.StatusOK {
		t.Fatalf("close = %d %s", w.Code, w.Body.String())
	}
	before, _ := s.flows.Get(f.ID)

	s.onTerminalExit(fake.createdID[0])

	got, _ := s.flows.Get(f.ID)
	if got.UpdatedAt != before.UpdatedAt || len(got.History) != len(before.History) || got.Coordinator.Label != "Koordinátor" {
		t.Errorf("closed flow changed: coordinator %+v, history %d → %d", got.Coordinator, len(before.History), len(got.History))
	}
}

// coordinatorSessionEvent posts the SessionStart event of a session running as role in flowID.
func coordinatorSessionEvent(s *Server, session, role, flowID string) *httptest.ResponseRecorder {
	body, _ := json.Marshal(map[string]string{"event": "session_start", "session_id": session, "role": role, "flow_id": flowID})
	return postSessionEvent(s, string(body))
}

func TestSessionStart_CoordinatorAttachesToFlow(t *testing.T) {
	s, _, h := coordinatorTestServer(t)
	f := startFlowWithPlan(t, h)
	approve(t, h, f.ID)
	before, _ := s.flows.Get(f.ID)

	if w := coordinatorSessionEvent(s, "coord-1", "coordinator", f.ID); w.Code != http.StatusOK {
		t.Fatalf("session event = %d %s", w.Code, w.Body.String())
	}
	got, _ := s.flows.Get(f.ID)
	if got.Coordinator == nil || got.Coordinator.SessionID != "coord-1" ||
		got.Coordinator.TerminalID != before.Coordinator.TerminalID || got.Coordinator.StartedAt != before.Coordinator.StartedAt {
		t.Errorf("coordinator = %+v, want the session set on %+v", got.Coordinator, before.Coordinator)
	}
	if running, err := s.flows.RunningForSession("coord-1"); err != nil || running == nil || running.ID != f.ID {
		t.Errorf("RunningForSession = %+v %v, want the flow", running, err)
	}
}

func TestSessionStart_OtherRolesAndFlowsLeaveFlowsAlone(t *testing.T) {
	s, _, h := coordinatorTestServer(t)
	f := startFlowWithPlan(t, h)
	approve(t, h, f.ID)
	before, _ := s.flows.Get(f.ID)

	for _, c := range []struct{ name, role, flowID string }{
		{"lead role", "lead", f.ID},
		{"no role", "", f.ID},
		{"no flow id", "coordinator", ""},
		{"unknown flow", "coordinator", "nope"},
	} {
		if w := coordinatorSessionEvent(s, "other", c.role, c.flowID); w.Code != http.StatusOK {
			t.Errorf("%s: session event = %d, want 200", c.name, w.Code)
		}
	}
	got, _ := s.flows.Get(f.ID)
	if !reflect.DeepEqual(got.Coordinator, before.Coordinator) || slices.Contains(got.Sessions, "other") {
		t.Errorf("flow changed: coordinator %+v sessions %v", got.Coordinator, got.Sessions)
	}

	if w := doFlow(h, "POST", "/api/flows/"+f.ID+"/close", ``); w.Code != http.StatusOK {
		t.Fatalf("close = %d %s", w.Code, w.Body.String())
	}
	if w := coordinatorSessionEvent(s, "late", "coordinator", f.ID); w.Code != http.StatusOK {
		t.Errorf("ended flow: session event = %d, want 200", w.Code)
	}
}

// ledgerFor writes the SDD ledger of the flow's plan next to the plan's checkout, listing the
// first task complete, and lets session s1 report it.
func ledgerFor(t *testing.T, h http.Handler, f flow.Flow) {
	t.Helper()
	root := strings.TrimSuffix(f.PlanPath, f.PlanRel)
	ledger := filepath.Join(root, ".superpowers/sdd/p/progress.md")
	if err := os.MkdirAll(filepath.Dir(ledger), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ledger, []byte("# SDD ledger — plan: docs/superpowers/plans/p.md\n\nTask 1: complete (commits a..b)\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(map[string]any{"session_id": "s1", "kind": "file", "paths": []string{ledger}})
	if w := doFlow(h, "POST", "/api/flows/observe", string(body)); w.Code != http.StatusOK {
		t.Fatalf("observe ledger = %d %s", w.Code, w.Body.String())
	}
}

// approvedLeadFlow is a flow whose plan the user approved for Vedenie (session s1) to carry out, with
// a ledger that lists the first of two tasks.
func approvedLeadFlow(t *testing.T, h http.Handler) flow.Flow {
	t.Helper()
	f := startFlowWithPlan(t, h)
	if w := doFlow(h, "POST", "/api/flows/"+f.ID+"/approve", `{"summary":"Adds search in two tasks"}`); w.Code != http.StatusOK {
		t.Fatalf("approve = %d %s", w.Code, w.Body.String())
	}
	ledgerFor(t, h, f)
	return decodeFlow(t, doFlow(h, "GET", "/api/flows/"+f.ID, ""))
}

// nudgeFlow is an approved flow with a coordinator whose ledger lists the first of two tasks.
func nudgeFlow(t *testing.T, s *Server, h http.Handler) flow.Flow {
	t.Helper()
	f := startFlowWithPlan(t, h)
	approve(t, h, f.ID)
	// coordinator-run reports its worktree before claude starts and writes the ledger there.
	worktree := t.TempDir()
	if w := doFlow(h, "POST", "/api/flows/"+f.ID+"/coordinator/ready", `{"worktree":"`+worktree+`","branch":"flow/`+f.ID+`"}`); w.Code != http.StatusOK {
		t.Fatalf("ready = %d %s", w.Code, w.Body.String())
	}
	ledger := filepath.Join(worktree, ".superpowers/sdd/p/progress.md")
	if err := os.MkdirAll(filepath.Dir(ledger), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ledger, []byte("# SDD ledger — plan: docs/superpowers/plans/p.md\n\nTask 1: complete (commits a..b)\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(map[string]any{"session_id": "s1", "kind": "file", "paths": []string{ledger}})
	if w := doFlow(h, "POST", "/api/flows/observe", string(body)); w.Code != http.StatusOK {
		t.Fatalf("observe ledger = %d %s", w.Code, w.Body.String())
	}
	if w := coordinatorSessionEvent(s, "coord-1", "coordinator", f.ID); w.Code != http.StatusOK {
		t.Fatalf("session start = %d %s", w.Code, w.Body.String())
	}
	return f
}

type nudgeAnswer struct {
	Block  bool   `json:"block"`
	Reason string `json:"reason"`
	Verify *struct {
		FlowID string `json:"flow_id"`
	} `json:"verify"`
}

// stopOf asks whether the stop of session may be blocked, as the Stop hook does.
func stopOf(t *testing.T, s *Server, session string) nudgeAnswer {
	t.Helper()
	return postNudge(t, s, `{"session_id":"`+session+`"}`, http.StatusOK)
}

func postNudge(t *testing.T, s *Server, body string, wantCode int) nudgeAnswer {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/api/flows/nudge", strings.NewReader(body))
	w := httptest.NewRecorder()
	s.handleNudge(w, req)
	if w.Code != wantCode {
		t.Fatalf("nudge %s = %d %s, want %d", body, w.Code, w.Body.String(), wantCode)
	}
	var out nudgeAnswer
	if wantCode == http.StatusOK {
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatalf("decode nudge: %v (%s)", err, w.Body.String())
		}
	}
	return out
}

// toolEvent posts a tool event of the session's main thread (agent "") or of an agent.
func toolEvent(t *testing.T, s *Server, session, agent string) {
	t.Helper()
	body, _ := json.Marshal(map[string]string{"event": "tool", "session_id": session, "agent_id": agent, "tool_name": "Bash"})
	if w := postSessionEvent(s, string(body)); w.Code != http.StatusOK {
		t.Fatalf("tool event = %d %s", w.Code, w.Body.String())
	}
}

func TestNudge_LeadWithApprovedPlanIsReminded(t *testing.T) {
	s, _, h := coordinatorTestServer(t)
	f := approvedLeadFlow(t, h)

	got := stopOf(t, s, "s1")
	if !got.Block || !strings.HasPrefix(got.Reason, "Realizácia ešte nie je hotová: chýbajú úlohy 2.") {
		t.Errorf("answer = %+v, want a block naming task 2", got)
	}
	stored, _ := s.flows.Get(f.ID)
	if stored.Reminders == nil || stored.Reminders.Count != 1 || lastHistory(*stored) != "Pripomienka Vedeniu (1/3)" {
		t.Errorf("reminders = %+v, last history %q", stored.Reminders, lastHistory(*stored))
	}
}

func TestNudge_SecondStopWithoutAToolCallPasses(t *testing.T) {
	s, _, h := coordinatorTestServer(t)
	f := approvedLeadFlow(t, h)

	if got := stopOf(t, s, "s1"); !got.Block {
		t.Fatalf("1st stop = %+v, want a block", got)
	}
	// The user asked Vedenie to stop: no tool call, so the next stops pass, however many come.
	for i := 2; i <= 3; i++ {
		if got := stopOf(t, s, "s1"); got.Block {
			t.Fatalf("stop %d without a tool call = %+v, want it to pass", i, got)
		}
	}
	if stored, _ := s.flows.Get(f.ID); stored.Reminders.Count != 1 {
		t.Errorf("count = %d, want 1: a passed stop sends no reminder", stored.Reminders.Count)
	}
	toolEvent(t, s, "s1", "")
	if got := stopOf(t, s, "s1"); !got.Block {
		t.Fatalf("stop after a tool call = %+v, want a block", got)
	}
	if stored, _ := s.flows.Get(f.ID); lastHistory(*stored) != "Pripomienka Vedeniu (2/3)" {
		t.Errorf("last history = %q, want the 2nd reminder", lastHistory(*stored))
	}
}

func TestNudge_SubagentToolCallDoesNotCount(t *testing.T) {
	s, _, h := coordinatorTestServer(t)
	approvedLeadFlow(t, h)

	if got := stopOf(t, s, "s1"); !got.Block {
		t.Fatalf("1st stop = %+v, want a block", got)
	}
	toolEvent(t, s, "s1", "a1")
	if got := stopOf(t, s, "s1"); got.Block {
		t.Errorf("stop after an agent's tool call = %+v, want it to pass", got)
	}
}

func TestNudge_LeadPassesWhen(t *testing.T) {
	cases := []struct {
		name  string
		setup func(t *testing.T, s *Server, h http.Handler) (session string)
	}{
		{"the plan is not approved", func(t *testing.T, s *Server, h http.Handler) string {
			f := startFlowWithPlan(t, h)
			ledgerFor(t, h, f)
			return "s1"
		}},
		{"the approval is stale", func(t *testing.T, s *Server, h http.Handler) string {
			f := approvedLeadFlow(t, h)
			if err := os.WriteFile(f.PlanPath, []byte(approvalPlanMD+"\nA new line.\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			body, _ := json.Marshal(map[string]any{"session_id": "s1", "kind": "file", "paths": []string{f.PlanPath}})
			if w := doFlow(h, "POST", "/api/flows/observe", string(body)); w.Code != http.StatusOK {
				t.Fatalf("observe = %d", w.Code)
			}
			if got, _ := s.flows.Get(f.ID); got.Approval == nil || !got.Approval.Stale {
				t.Fatalf("approval = %+v, want it stale", got.Approval)
			}
			return "s1"
		}},
		{"a live Koordinátor carries out the plan", func(t *testing.T, s *Server, h http.Handler) string {
			nudgeFlow(t, s, h)
			return "s1"
		}},
		{"the reminders are off", func(t *testing.T, s *Server, h http.Handler) string {
			f := approvedLeadFlow(t, h)
			if w := doFlow(h, "PUT", "/api/flows/"+f.ID+"/reminders", `{"off":true}`); w.Code != http.StatusOK {
				t.Fatalf("reminders = %d %s", w.Code, w.Body.String())
			}
			return "s1"
		}},
		{"the session has an open wait", func(t *testing.T, s *Server, h http.Handler) string {
			approvedLeadFlow(t, h)
			s.waits = waits.NewStore(time.Now)
			s.waits.OpenPermission("s1", "", "", "Bash", "ls")
			return "s1"
		}},
		{"an agent of the session runs", func(t *testing.T, s *Server, h http.Handler) string {
			f := approvedLeadFlow(t, h)
			if err := s.db.StartWorkflowAgent(db.WorkflowAgent{ID: "a1", WorkflowID: f.ID, SessionID: "s1", AgentType: "implementacia"}); err != nil {
				t.Fatal(err)
			}
			return "s1"
		}},
		{"another session of the flow stops", func(t *testing.T, s *Server, h http.Handler) string {
			f := approvedLeadFlow(t, h)
			body, _ := json.Marshal(map[string]any{"session_id": "s2", "kind": "file", "paths": []string{f.PlanPath}})
			if w := doFlow(h, "POST", "/api/flows/observe", string(body)); w.Code != http.StatusOK {
				t.Fatalf("observe = %d", w.Code)
			}
			return "s2"
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s, _, h := coordinatorTestServer(t)
			session := c.setup(t, s, h)
			if got := stopOf(t, s, session); got.Block || got.Reason != "" {
				t.Errorf("answer = %+v, want the stop to pass", got)
			}
		})
	}
}

func TestNudge_AnAgentSilentForAnHourNoLongerHoldsIt(t *testing.T) {
	s, _, h := coordinatorTestServer(t)
	f := nudgeFlow(t, s, h)
	// Its SubagentStop never came (the agent was stopped, the server restarted): the row
	// still says running, with no activity for longer than coordinatorWaitLimit.
	if err := s.db.StartWorkflowAgent(db.WorkflowAgent{ID: "a1", WorkflowID: f.ID, SessionID: "coord-1", AgentType: "implementacia"}); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-coordinatorWaitLimit - time.Minute).UTC().Format("2006-01-02T15:04:05.000Z")
	if _, err := s.db.SQL().Exec(`UPDATE workflow_agents SET last_activity = ? WHERE id = 'a1'`, old); err != nil {
		t.Fatal(err)
	}
	if got := stopOf(t, s, "coord-1"); !got.Block {
		t.Errorf("answer = %+v, want a block: an agent silent that long is taken as gone", got)
	}
}

func TestNudge_CoordinatorIsStillReminded(t *testing.T) {
	s, _, h := coordinatorTestServer(t)
	f := nudgeFlow(t, s, h)

	got := stopOf(t, s, "coord-1")
	if !got.Block || !strings.HasPrefix(got.Reason, "Realizácia ešte nie je hotová: chýbajú úlohy 2.") {
		t.Errorf("answer = %+v, want a block naming task 2", got)
	}
	if stored, _ := s.flows.Get(f.ID); lastHistory(*stored) != "Pripomienka Koordinátorovi (1/3)" {
		t.Errorf("last history = %q", lastHistory(*stored))
	}
}

func TestNudge_CoordinatorWaitsWhileItsAgentRuns(t *testing.T) {
	s, _, h := coordinatorTestServer(t)
	f := nudgeFlow(t, s, h)
	// The coordinator ends its turn to wait for a background agent's result.
	if err := s.db.StartWorkflowAgent(db.WorkflowAgent{ID: "a1", WorkflowID: f.ID, SessionID: "coord-1", AgentType: "implementacia"}); err != nil {
		t.Fatal(err)
	}
	if got := stopOf(t, s, "coord-1"); got.Block {
		t.Errorf("answer = %+v, want no block while the coordinator's agent runs", got)
	}
	if stored, _ := s.flows.Get(f.ID); stored.Reminders != nil && stored.Reminders.Count != 0 {
		t.Errorf("reminders = %+v, want 0: a wait does not use up a reminder", stored.Reminders)
	}
	if err := s.db.StopWorkflowAgent("a1", "done", db.ReviewVerdict{}); err != nil {
		t.Fatal(err)
	}
	if got := stopOf(t, s, "coord-1"); !got.Block {
		t.Errorf("answer = %+v, want a block once the agent has stopped", got)
	}
}

func TestNudge_UnknownSessionPasses(t *testing.T) {
	s, _, h := coordinatorTestServer(t)
	approvedLeadFlow(t, h)
	if got := stopOf(t, s, "nobody"); got.Block || got.Reason != "" {
		t.Errorf("answer = %+v, want the stop to pass", got)
	}
}

func TestNudge_ValidatesTheRequest(t *testing.T) {
	s, _, _ := coordinatorTestServer(t)
	for _, body := range []string{`{}`, `{"session_id":""}`, `not json`, `{"session_id":"` + strings.Repeat("x", sessionIDMaxBytes+1) + `"}`} {
		postNudge(t, s, body, http.StatusBadRequest)
	}
}

func TestNudge_RouteIsRegistered(t *testing.T) {
	_, _, h := coordinatorTestServer(t)
	approvedLeadFlow(t, h)
	w := doFlow(h, "POST", "/api/flows/nudge", `{"session_id":"s1"}`)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"block":true`) {
		t.Errorf("POST /api/flows/nudge = %d %s, want 200 with block true", w.Code, w.Body.String())
	}
}

func TestSetReminders_TogglesAndRecordsHistory(t *testing.T) {
	s, _, h := coordinatorTestServer(t)
	f := approvedLeadFlow(t, h)

	w := doFlow(h, "PUT", "/api/flows/"+f.ID+"/reminders", `{"off":true}`)
	if w.Code != http.StatusOK {
		t.Fatalf("off = %d %s", w.Code, w.Body.String())
	}
	got := decodeFlow(t, w)
	if got.Reminders == nil || !got.Reminders.Off || lastHistory(got) != "Pripomienky vypnuté." {
		t.Errorf("flow = %+v, last history %q", got.Reminders, lastHistory(got))
	}
	w = doFlow(h, "PUT", "/api/flows/"+f.ID+"/reminders", `{"off":false}`)
	if got = decodeFlow(t, w); got.Reminders.Off || lastHistory(got) != "Pripomienky zapnuté." {
		t.Errorf("flow = %+v, last history %q", got.Reminders, lastHistory(got))
	}
	if !stopOf(t, s, "s1").Block {
		t.Error("no reminder after switching them on")
	}
	if w := doFlow(h, "PUT", "/api/flows/nope/reminders", `{"off":true}`); w.Code != http.StatusNotFound {
		t.Errorf("unknown flow = %d, want 404", w.Code)
	}
}

func TestSetReminders_MissingOffIs400(t *testing.T) {
	_, _, h := coordinatorTestServer(t)
	f := approvedLeadFlow(t, h)
	for _, body := range []string{`{}`, `{"off":null}`, `{"off":"yes"}`, `not json`} {
		if w := doFlow(h, "PUT", "/api/flows/"+f.ID+"/reminders", body); w.Code != http.StatusBadRequest {
			t.Errorf("body %s = %d %s, want 400", body, w.Code, w.Body.String())
		}
	}
}

// finishAllTasks rewrites the flow's ledger so both plan tasks are complete.
func finishAllTasks(t *testing.T, s *Server, id string) {
	t.Helper()
	f, err := s.flows.Get(id)
	if err != nil || f.LedgerPath == "" {
		t.Fatalf("flow %s has no ledger (%v)", id, err)
	}
	body := "# SDD ledger — plan: docs/superpowers/plans/p.md\n\nTask 1: complete (commits a..b)\nTask 2: complete (commits b..c)\n"
	if err := os.WriteFile(f.LedgerPath, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	later := time.Now().Add(time.Minute)
	if err := os.Chtimes(f.LedgerPath, later, later); err != nil {
		t.Fatal(err)
	}
}

func postVerify(h http.Handler, id, body string) *httptest.ResponseRecorder {
	return doFlow(h, "POST", "/api/flows/"+id+"/verify", body)
}

func TestNudge_AllDoneOffersVerifyOnce(t *testing.T) {
	s, _, h := coordinatorTestServer(t)
	f := approvedLeadFlow(t, h)
	s.cfg.Verify = config.VerifyConfig{Command: "go test ./..."}
	finishAllTasks(t, s, f.ID)

	got := stopOf(t, s, "s1")
	if got.Block || got.Verify == nil || got.Verify.FlowID != f.ID {
		t.Fatalf("answer = %+v, want no block and a verify offer for the flow", got)
	}
	if got := stopOf(t, s, "s1"); got.Verify != nil {
		t.Errorf("second stop without a tool call = %+v, want no new offer", got)
	}
	toolEvent(t, s, "s1", "") // a tool call lifts that
	if got := stopOf(t, s, "s1"); got.Verify == nil {
		t.Errorf("stop after a tool call = %+v, want the offer again", got)
	}
	if w := postVerify(h, f.ID, `{"session_id":"s1","ok":true,"exit_code":0,"output_tail":""}`); w.Code != http.StatusOK {
		t.Fatalf("verify = %d %s", w.Code, w.Body.String())
	}
	if got := stopOf(t, s, "s1"); got.Verify != nil || got.Block {
		t.Errorf("answer after a pass = %+v, want the stop to pass", got)
	}
	if stored, _ := s.flows.Get(f.ID); stored.Verify == nil || stored.Verify.Status != "passed" || lastHistory(*stored) != "Overenie prešlo." {
		t.Errorf("stored verify = %+v, last history %q", stored.Verify, lastHistory(*stored))
	}
}

func TestNudge_VerifyOfferDoesNotCarryTheCommand(t *testing.T) {
	s, _, h := coordinatorTestServer(t)
	f := approvedLeadFlow(t, h)
	s.cfg.Verify = config.VerifyConfig{Command: "make check", TimeoutSeconds: 45}
	finishAllTasks(t, s, f.ID)
	req := httptest.NewRequest(http.MethodPost, "/api/flows/nudge", strings.NewReader(`{"session_id":"s1"}`))
	w := httptest.NewRecorder()
	s.handleNudge(w, req)
	if body := w.Body.String(); !strings.Contains(body, f.ID) || strings.Contains(body, "make check") || strings.Contains(body, "command") {
		t.Errorf("answer %s: want the flow id and no command: the hook runs only the local one", body)
	}
}

func TestNudge_RemindersOffMeansNoVerifyOffer(t *testing.T) {
	s, _, h := coordinatorTestServer(t)
	f := approvedLeadFlow(t, h)
	s.cfg.Verify = config.VerifyConfig{Command: "go test ./..."}
	finishAllTasks(t, s, f.ID)
	if w := doFlow(h, "PUT", "/api/flows/"+f.ID+"/reminders", `{"off":true}`); w.Code != http.StatusOK {
		t.Fatalf("reminders = %d %s", w.Code, w.Body.String())
	}
	if got := stopOf(t, s, "s1"); got.Verify != nil || got.Block {
		t.Errorf("answer = %+v, want the stop to pass: the reminders switch covers the verify", got)
	}
	if w := doFlow(h, "PUT", "/api/flows/"+f.ID+"/reminders", `{"off":false}`); w.Code != http.StatusOK {
		t.Fatalf("reminders = %d %s", w.Code, w.Body.String())
	}
	if got := stopOf(t, s, "s1"); got.Verify == nil {
		t.Errorf("answer = %+v, want the offer back once the reminders are on", got)
	}
}

func TestNudge_VerifyStopsAfterThreeFailures(t *testing.T) {
	s, _, h := coordinatorTestServer(t)
	f := approvedLeadFlow(t, h)
	s.cfg.Verify = config.VerifyConfig{Command: "go test ./..."}
	finishAllTasks(t, s, f.ID)

	for n := 1; n <= flow.MaxVerifyFailures; n++ {
		toolEvent(t, s, "s1", "") // the session works between two blocks
		if got := stopOf(t, s, "s1"); got.Verify == nil {
			t.Fatalf("stop %d: answer = %+v, want the verify command", n, got)
		}
		if w := postVerify(h, f.ID, `{"session_id":"s1","ok":false,"exit_code":1,"output_tail":"boom"}`); w.Code != http.StatusOK {
			t.Fatalf("verify %d = %d %s", n, w.Code, w.Body.String())
		}
	}
	if got := stopOf(t, s, "s1"); got.Verify != nil || got.Block {
		t.Errorf("stop after 3 failures = %+v, want it to pass", got)
	}
	if stored, _ := s.flows.Get(f.ID); stored.Verify.Failures != 3 || lastHistory(*stored) != "Overenie zlyhalo (3/3)." {
		t.Errorf("stored verify = %+v, last history %q", stored.Verify, lastHistory(*stored))
	}
}

func TestNudge_NoCommandNoVerify(t *testing.T) {
	s, _, h := coordinatorTestServer(t)
	f := approvedLeadFlow(t, h)
	finishAllTasks(t, s, f.ID)
	if got := stopOf(t, s, "s1"); got.Verify != nil || got.Block {
		t.Errorf("answer = %+v, want the stop to pass with no verify", got)
	}
}

func TestNudge_VerifyWaitsForTheTasks(t *testing.T) {
	s, _, h := coordinatorTestServer(t)
	approvedLeadFlow(t, h)
	s.cfg.Verify = config.VerifyConfig{Command: "go test ./..."}
	got := stopOf(t, s, "s1")
	if !got.Block || got.Verify != nil {
		t.Errorf("answer = %+v, want the reminder and no verify while a task is open", got)
	}
}

func TestNudge_CoordinatorIsOfferedVerify(t *testing.T) {
	s, _, h := coordinatorTestServer(t)
	f := nudgeFlow(t, s, h)
	s.cfg.Verify = config.VerifyConfig{Command: "go test ./..."}
	finishAllTasks(t, s, f.ID)
	if got := stopOf(t, s, "coord-1"); got.Verify == nil || got.Block {
		t.Errorf("answer = %+v, want the verify command", got)
	}
	if got := stopOf(t, s, "nobody"); got.Verify != nil {
		t.Errorf("a foreign session was offered verify: %+v", got)
	}
}

func TestRecordVerify_ForeignSessionIs409(t *testing.T) {
	s, _, h := coordinatorTestServer(t)
	f := approvedLeadFlow(t, h)
	finishAllTasks(t, s, f.ID)
	if w := postVerify(h, f.ID, `{"session_id":"nobody","ok":true}`); w.Code != http.StatusConflict {
		t.Errorf("foreign session = %d %s, want 409", w.Code, w.Body.String())
	}
	if stored, _ := s.flows.Get(f.ID); stored.Verify != nil {
		t.Errorf("verify = %+v, want nothing recorded", stored.Verify)
	}
	for _, c := range []struct{ id, body string }{
		{f.ID, `{"ok":true}`},
		{f.ID, `{"session_id":"s1"}`},
		{f.ID, `not json`},
	} {
		if w := postVerify(h, c.id, c.body); w.Code != http.StatusBadRequest {
			t.Errorf("body %s = %d %s, want 400", c.body, w.Code, w.Body.String())
		}
	}
	if w := postVerify(h, "nope", `{"session_id":"s1","ok":true}`); w.Code != http.StatusNotFound {
		t.Errorf("unknown flow = %d, want 404", w.Code)
	}
}

func TestRecordVerify_KeepsTheTailAndCounts(t *testing.T) {
	s, _, h := coordinatorTestServer(t)
	f := approvedLeadFlow(t, h)
	finishAllTasks(t, s, f.ID)
	postVerify(h, f.ID, `{"session_id":"s1","ok":false,"exit_code":1,"output_tail":"first"}`)
	body, _ := json.Marshal(map[string]any{"session_id": "s1", "ok": false, "exit_code": 2, "output_tail": strings.Repeat("x", 3000) + "END"})
	w := postVerify(h, f.ID, string(body))
	if w.Code != http.StatusOK {
		t.Fatalf("verify = %d %s", w.Code, w.Body.String())
	}
	got := decodeFlow(t, w)
	if got.Verify == nil || got.Verify.Failures != 2 || len([]rune(got.Verify.Tail)) != flow.MaxVerifyTail || !strings.HasSuffix(got.Verify.Tail, "END") {
		t.Errorf("verify = %+v, want 2 failures and a tail of %d characters ending in END", got.Verify, flow.MaxVerifyTail)
	}
	if lastHistory(got) != "Overenie zlyhalo (2/3)." {
		t.Errorf("last history = %q", lastHistory(got))
	}
}

// saveCoordinatorCell stores the coordinator cell in the project's .stratus.json.
func saveCoordinatorCell(t *testing.T, root string, c roles.Setting) {
	t.Helper()
	if err := roles.SaveProject(filepath.Join(root, ".stratus.json"), roles.Table{Coordinator: &c}); err != nil {
		t.Fatal(err)
	}
}

func TestLaunchCoordinator_BypassFlagFollowsTheCell(t *testing.T) {
	for _, tc := range []struct {
		allow *bool
		want  bool // the command carries the allow flag
	}{{nil, true}, {boolPtr(false), false}, {boolPtr(true), true}} {
		s, fake, h := coordinatorTestServer(t)
		saveCoordinatorCell(t, s.projectRoot, roles.Setting{Model: "opus", Effort: "medium", Mode: "auto", AllowBypass: tc.allow})
		f := startFlowWithPlan(t, h)
		approve(t, h, f.ID)

		o := fake.created[0]
		if got := slices.Contains(o.Command, "--allow-dangerously-skip-permissions"); got != tc.want {
			t.Errorf("allow_bypass %v: command has the allow flag = %v, want %v: %q", tc.allow, got, tc.want, o.Command)
		}
		if o.NoBypass == tc.want {
			t.Errorf("allow_bypass %v: NoBypass = %v, want %v", tc.allow, o.NoBypass, !tc.want)
		}
	}
}

func TestLaunchCoordinator_BypassModeWithoutAllowStartsInDefault(t *testing.T) {
	s, fake, h := coordinatorTestServer(t)
	saveCoordinatorCell(t, s.projectRoot, roles.Setting{Model: "opus", Effort: "medium", Mode: "bypassPermissions", AllowBypass: boolPtr(false)})
	f := startFlowWithPlan(t, h)
	approve(t, h, f.ID)
	fake.infos = nil // the approval started one; the manual start below starts another

	w := doFlow(h, "POST", "/api/flows/"+f.ID+"/coordinator", "")
	if w.Code != http.StatusCreated {
		t.Fatalf("start = %d %s", w.Code, w.Body.String())
	}
	var out struct {
		Warnings []string `json:"warnings"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	want := "Režim bez povolení nie je v tabuľke rolí povolený, Koordinátor beží v režime default."
	if !slices.Contains(out.Warnings, want) {
		t.Errorf("warnings = %q, want %q", out.Warnings, want)
	}
	for i, o := range fake.created {
		cmd := o.Command
		if j := slices.Index(cmd, "--permission-mode"); j < 0 || cmd[j+1] != "default" || o.PermissionMode != "default" ||
			slices.Contains(cmd, "--allow-dangerously-skip-permissions") || !o.NoBypass {
			t.Errorf("start %d: mode %q, command %q, NoBypass %v, want default without the allow flag", i, o.PermissionMode, cmd, o.NoBypass)
		}
	}
}

func TestApproveFlow_BypassModeWithoutAllowCarriesTheWarning(t *testing.T) {
	s, fake, h := coordinatorTestServer(t)
	saveCoordinatorCell(t, s.projectRoot, roles.Setting{Model: "opus", Effort: "medium", Mode: "bypassPermissions", AllowBypass: boolPtr(false)})
	f := startFlowWithPlan(t, h)

	out := approve(t, h, f.ID)

	want := "Režim bez povolení nie je v tabuľke rolí povolený, Koordinátor beží v režime default."
	if !out.Coordinator.Started || out.Coordinator.Warning != want {
		t.Errorf("coordinator outcome = %+v, want it started with the warning %q", out.Coordinator, want)
	}
	if o := fake.created[0]; o.PermissionMode != "default" {
		t.Errorf("permission mode = %q, want default", o.PermissionMode)
	}
	// An allowed or plain start carries no warning.
	s2, _, h2 := coordinatorTestServer(t)
	saveCoordinatorCell(t, s2.projectRoot, roles.Setting{Model: "opus", Effort: "medium", Mode: "auto"})
	if out := approve(t, h2, startFlowWithPlan(t, h2).ID); out.Coordinator.Warning != "" {
		t.Errorf("warning = %q, want none", out.Coordinator.Warning)
	}
}
