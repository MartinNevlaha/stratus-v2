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

	"github.com/MartinNevlaha/stratus-v2/db"
	"github.com/MartinNevlaha/stratus-v2/flow"
	"github.com/MartinNevlaha/stratus-v2/orchestration"
	"github.com/MartinNevlaha/stratus-v2/terminal"
	"github.com/MartinNevlaha/stratus-v2/vexor"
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
	Nudge  bool   `json:"nudge"`
	Reason string `json:"reason"`
}

func postNudge(t *testing.T, h http.Handler, id, body string, wantCode int) nudgeAnswer {
	t.Helper()
	w := doFlow(h, "POST", "/api/flows/"+id+"/nudge", body)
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

func TestNudgeRoute_RemindsTheCoordinatorSession(t *testing.T) {
	s, _, h := coordinatorTestServer(t)
	f := nudgeFlow(t, s, h)

	got := postNudge(t, h, f.ID, `{"session_id":"coord-1"}`, http.StatusOK)
	if !got.Nudge || !strings.HasPrefix(got.Reason, "Realizácia ešte nie je hotová: chýbajú úlohy 2.") {
		t.Errorf("answer = %+v, want a nudge naming task 2", got)
	}
	stored, _ := s.flows.Get(f.ID)
	if stored.Coordinator.Nudges != 1 {
		t.Errorf("nudges = %d, want 1", stored.Coordinator.Nudges)
	}
}

func TestNudgeRoute_WaitsWhileTheCoordinatorsAgentRuns(t *testing.T) {
	s, _, h := coordinatorTestServer(t)
	f := nudgeFlow(t, s, h)
	// The coordinator ends its turn to wait for a background agent's result.
	if err := s.db.StartWorkflowAgent(db.WorkflowAgent{ID: "a1", WorkflowID: f.ID, SessionID: "coord-1", AgentType: "implementacia"}); err != nil {
		t.Fatal(err)
	}
	// An agent another session runs in the flow is not the coordinator's wait.
	if err := s.db.StartWorkflowAgent(db.WorkflowAgent{ID: "b1", WorkflowID: f.ID, SessionID: "lead", AgentType: "Explore"}); err != nil {
		t.Fatal(err)
	}

	if got := postNudge(t, h, f.ID, `{"session_id":"coord-1"}`, http.StatusOK); got.Nudge {
		t.Errorf("answer = %+v, want no nudge while the coordinator's agent runs", got)
	}
	if stored, _ := s.flows.Get(f.ID); stored.Coordinator.Nudges != 0 {
		t.Errorf("nudges = %d, want 0: a wait does not use up a reminder", stored.Coordinator.Nudges)
	}

	if err := s.db.StopWorkflowAgent("a1", "done", db.ReviewVerdict{}); err != nil {
		t.Fatal(err)
	}
	if got := postNudge(t, h, f.ID, `{"session_id":"coord-1"}`, http.StatusOK); !got.Nudge {
		t.Errorf("answer = %+v, want a nudge once the agent has stopped", got)
	}
}

func TestNudgeRoute_AnAgentSilentForAnHourNoLongerHoldsIt(t *testing.T) {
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
	if got := postNudge(t, h, f.ID, `{"session_id":"coord-1"}`, http.StatusOK); !got.Nudge {
		t.Errorf("answer = %+v, want a nudge: an agent silent that long is taken as gone", got)
	}
}

func TestNudgeRoute_OtherSessionIsNotNudged(t *testing.T) {
	s, _, h := coordinatorTestServer(t)
	f := nudgeFlow(t, s, h)

	if got := postNudge(t, h, f.ID, `{"session_id":"someone-else"}`, http.StatusOK); got.Nudge {
		t.Errorf("answer = %+v, want no nudge for a session that is not the coordinator", got)
	}
	if stored, _ := s.flows.Get(f.ID); stored.Coordinator.Nudges != 0 {
		t.Errorf("nudges = %d, want 0", stored.Coordinator.Nudges)
	}
}

func TestNudgeRoute_ValidatesTheRequest(t *testing.T) {
	_, _, h := coordinatorTestServer(t)
	f := startFlowWithPlan(t, h)
	for _, body := range []string{`{}`, `{"session_id":""}`, `not json`, `{"session_id":"` + strings.Repeat("x", sessionIDMaxBytes+1) + `"}`} {
		postNudge(t, h, f.ID, body, http.StatusBadRequest)
	}
	postNudge(t, h, "nope", `{"session_id":"s"}`, http.StatusNotFound)
}
