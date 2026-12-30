package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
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

// fakeTerminals is a terminalControl that starts nothing and records the options.
type fakeTerminals struct {
	infos     []terminal.Info
	created   []terminal.CreateOptions
	createdID []string
	closed    []string
	// diesAtOnce makes a created terminal be gone before anyone lists it.
	diesAtOnce bool

	// writeMu guards writes: a handler writes from its own goroutine. onWrite, when set, runs
	// after each write with the number of writes so far and the data.
	writeMu sync.Mutex
	writes  []string
	onWrite func(n int, data string)
}

func (f *fakeTerminals) Write(id string, data []byte) error {
	f.writeMu.Lock()
	f.writes = append(f.writes, string(data))
	n, hook := len(f.writes), f.onWrite
	f.writeMu.Unlock()
	if hook != nil {
		hook(n, string(data))
	}
	return nil
}

// written returns the data written to terminals so far, in order.
func (f *fakeTerminals) written() []string {
	f.writeMu.Lock()
	defer f.writeMu.Unlock()
	return slices.Clone(f.writes)
}

func (f *fakeTerminals) CreateWith(id string, opts terminal.CreateOptions) (*terminal.Session, error) {
	f.createdID = append(f.createdID, id)
	f.created = append(f.created, opts)
	if f.diesAtOnce {
		return nil, nil
	}
	f.infos = append(f.infos, terminal.Info{ID: id, Kind: opts.Kind, Label: opts.Label, PermissionMode: opts.PermissionMode,
		FlowID: opts.FlowID, Model: opts.Model, Effort: opts.Effort})
	return nil, nil
}

func (f *fakeTerminals) List() []terminal.Info { return f.infos }

func (f *fakeTerminals) LiveForFlow(flowID string) (terminal.Info, bool) {
	for _, in := range f.infos {
		if flowID != "" && in.Kind == terminal.KindCoordinator && in.FlowID == flowID {
			return in, true
		}
	}
	return terminal.Info{}, false
}

func (f *fakeTerminals) Close(id string) error {
	for i, in := range f.infos {
		if in.ID == id {
			f.closed = append(f.closed, id)
			f.infos = slices.Delete(f.infos, i, i+1)
			return nil
		}
	}
	return fmt.Errorf("close terminal %s: %w", id, terminal.ErrNotFound)
}

func newTerminalsServer(t *testing.T, root string) (*Server, *fakeTerminals) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	fake := &fakeTerminals{}
	cfg := config.Default()
	s := &Server{
		db: setupTestDB(t), hub: NewHub(), terminals: fake, projectRoot: root, cfg: &cfg,
		lookClaude:   func() (string, error) { return "/fake/claude", nil },
		lookOpenCode: func() (string, error) { return "/fake/opencode", nil },
		now:          func() time.Time { return time.Date(2026, 12, 20, 14, 5, 0, 0, time.Local) },
	}
	return s, fake
}

func newTestServerWithTerminals(t *testing.T, database *db.DB, mgr *terminal.Manager) *Server {
	t.Helper()
	root := t.TempDir()
	cfg := config.Default()
	cfg.ProjectRoot = root
	cfg.DataDir = root
	static := fstest.MapFS{"index.html": {Data: []byte(testIndexHTML)}}
	return NewServer(database, orchestration.NewCoordinator(database), vexor.New("stratus-no-vexor", "", 1, 1),
		NewHub(), mgr, root, "", "", static, "test", "test", nil, &cfg)
}

func doCreateTerminal(s *Server, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/api/terminals", strings.NewReader(body))
	w := httptest.NewRecorder()
	s.handleCreateTerminal(w, req)
	return w
}

func drainHub(ch chan Message) []Message {
	var msgs []Message
	for {
		select {
		case m := <-ch:
			msgs = append(msgs, m)
		default:
			return msgs
		}
	}
}

func TestLeadCommand_VedenieModelEffortModeAndRemoteControl(t *testing.T) {
	got := leadCommand("/u/.local/bin/claude", "Vedenie · shop · 20.12. 14:05", "plan", roles.Setting{Model: "opus", Effort: "high"})
	want := []string{"/u/.local/bin/claude", "--model", "opus", "--effort", "high", "--permission-mode", "plan",
		"--allow-dangerously-skip-permissions", "--remote-control", "Vedenie · shop · 20.12. 14:05", "--name", "Vedenie · shop · 20.12. 14:05"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("leadCommand = %q, want %q", got, want)
	}
}

// boolPtr is a *bool for a cell's allow_bypass.
func boolPtr(b bool) *bool { return &b }

func TestLeadCommand_BypassFlagByDefault(t *testing.T) {
	want := []string{"/c", "--model", "opus", "--effort", "high", "--permission-mode", "default",
		"--allow-dangerously-skip-permissions", "--remote-control", "rc", "--name", "rc"}
	for _, allow := range []*bool{nil, boolPtr(true)} {
		got := leadCommand("/c", "rc", "default", roles.Setting{Model: "opus", Effort: "high", AllowBypass: allow})
		if !reflect.DeepEqual(got, want) {
			t.Errorf("allow_bypass %v: leadCommand = %q, want %q", allow, got, want)
		}
	}
}

func TestLeadCommand_NoBypassFlagWhenForbidden(t *testing.T) {
	got := leadCommand("/c", "rc", "default", roles.Setting{Model: "opus", Effort: "high", AllowBypass: boolPtr(false)})
	if slices.Contains(got, "--allow-dangerously-skip-permissions") {
		t.Errorf("leadCommand = %q, want no --allow-dangerously-skip-permissions", got)
	}
}

// saveLeadCell stores the lead cell in the project's .stratus.json.
func saveLeadCell(t *testing.T, root string, lead roles.Setting) {
	t.Helper()
	if err := roles.SaveProject(filepath.Join(root, ".stratus.json"), roles.Table{Lead: &lead}); err != nil {
		t.Fatal(err)
	}
}

func TestHandleCreateTerminal_BypassModeRefusedWhenForbidden(t *testing.T) {
	root := t.TempDir()
	s, fake := newTerminalsServer(t, root)
	saveLeadCell(t, root, roles.Setting{Model: "opus", Effort: "high", AllowBypass: boolPtr(false)})
	w := doCreateTerminal(s, `{"kind":"lead","permission_mode":"bypassPermissions"}`)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("code = %d body = %s, want 400", w.Code, w.Body.String())
	}
	var body struct {
		Error string `json:"error"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if want := "Režim bez povolení treba najprv povoliť v tabuľke rolí (Tím → Vedenie)."; body.Error != want {
		t.Errorf("error = %q, want %q", body.Error, want)
	}
	if len(fake.created) != 0 {
		t.Errorf("created %d terminals, want none", len(fake.created))
	}
}

func TestHandleCreateTerminal_BypassModeStartsByDefault(t *testing.T) {
	s, fake := newTerminalsServer(t, t.TempDir())
	if w := doCreateTerminal(s, `{"kind":"lead","permission_mode":"bypassPermissions"}`); w.Code != http.StatusCreated {
		t.Fatalf("code = %d body = %s", w.Code, w.Body.String())
	}
	cmd := fake.created[0].Command
	if i := slices.Index(cmd, "--permission-mode"); i < 0 || cmd[i+1] != "bypassPermissions" || !slices.Contains(cmd, "--allow-dangerously-skip-permissions") {
		t.Errorf("command = %q, want --permission-mode bypassPermissions and the allow flag", cmd)
	}
}

func TestHandleCreateTerminal_StoresNoBypass(t *testing.T) {
	for _, tc := range []struct {
		allow *bool
		want  bool // the command carries the allow flag
	}{{nil, true}, {boolPtr(false), false}, {boolPtr(true), true}} {
		root := t.TempDir()
		s, fake := newTerminalsServer(t, root)
		saveLeadCell(t, root, roles.Setting{Model: "opus", Effort: "high", AllowBypass: tc.allow})
		if w := doCreateTerminal(s, `{"kind":"lead"}`); w.Code != http.StatusCreated {
			t.Fatalf("allow %v: code = %d body = %s", tc.allow, w.Code, w.Body.String())
		}
		o := fake.created[0]
		if o.NoBypass == tc.want {
			t.Errorf("allow_bypass %v: NoBypass = %v, want %v", tc.allow, o.NoBypass, !tc.want)
		}
		if got := slices.Contains(o.Command, "--allow-dangerously-skip-permissions"); got != tc.want {
			t.Errorf("allow_bypass %v: command has the allow flag = %v, want %v", tc.allow, got, tc.want)
		}
	}
}

func TestLeadOptions_StoredBypassWithoutAllowFallsBack(t *testing.T) {
	root := t.TempDir()
	s, _ := newTerminalsServer(t, root)
	saveLeadCell(t, root, roles.Setting{Model: "opus", Effort: "high", Mode: "bypassPermissions", AllowBypass: boolPtr(false)})

	opts, warnings, err := s.leadOptions("/fake/claude", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if opts.PermissionMode != "default" {
		t.Errorf("PermissionMode = %q, want default", opts.PermissionMode)
	}
	if i := slices.Index(opts.Command, "--permission-mode"); i < 0 || opts.Command[i+1] != "default" ||
		slices.Contains(opts.Command, "--allow-dangerously-skip-permissions") || !opts.NoBypass {
		t.Errorf("command = %q, NoBypass = %v, want default without the allow flag", opts.Command, opts.NoBypass)
	}
	want := "Režim bez povolení nie je v tabuľke rolí povolený, Vedenie beží v režime default."
	if !slices.Contains(warnings, want) {
		t.Errorf("warnings = %q, want %q", warnings, want)
	}
}

func TestLeadOptions_InheritedBypassModeKeepsTheMode(t *testing.T) {
	root := t.TempDir()
	s, _ := newTerminalsServer(t, root)
	global := roles.Table{Lead: &roles.Setting{Model: "sonnet", Effort: "low", Mode: "bypassPermissions"}}
	if err := roles.SaveGlobal(roles.GlobalPath(), global); err != nil {
		t.Fatal(err)
	}
	saveLeadCell(t, root, roles.Setting{Model: "opus", Effort: "high"})

	opts, warnings, err := s.leadOptions("/fake/claude", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if opts.PermissionMode != "bypassPermissions" || opts.NoBypass || len(warnings) != 0 ||
		!slices.Contains(opts.Command, "--allow-dangerously-skip-permissions") {
		t.Errorf("mode = %q, NoBypass = %v, warnings = %q, command = %q, want the inherited bypass mode with the allow flag",
			opts.PermissionMode, opts.NoBypass, warnings, opts.Command)
	}
}

func TestLeadOptions_StoredBypassWithAllowKeepsTheMode(t *testing.T) {
	root := t.TempDir()
	s, _ := newTerminalsServer(t, root)
	saveLeadCell(t, root, roles.Setting{Model: "opus", Effort: "high", Mode: "bypassPermissions"})

	opts, warnings, err := s.leadOptions("/fake/claude", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if opts.PermissionMode != "bypassPermissions" || opts.NoBypass || len(warnings) != 0 {
		t.Errorf("mode = %q, NoBypass = %v, warnings = %q, want bypass kept without a warning", opts.PermissionMode, opts.NoBypass, warnings)
	}
}

func TestLeadCommand_UsesTable(t *testing.T) {
	got := leadCommand("/c", "rc", "plan", roles.Setting{Model: "fable", Effort: "high"})
	if got[1] != "--model" || got[2] != "fable" || got[3] != "--effort" || got[4] != "high" {
		t.Errorf("leadCommand = %q, want --model fable --effort high", got)
	}
	got = leadCommand("/c", "rc", "plan", roles.Setting{Model: "haiku"})
	if slices.Contains(got, "--effort") || got[2] != "haiku" {
		t.Errorf("leadCommand = %q, want --model haiku and no --effort", got)
	}
}

func TestHandleCreateTerminal_LeadReadsTheRolesTable(t *testing.T) {
	root := t.TempDir()
	s, fake := newTerminalsServer(t, root)
	table := roles.Table{Lead: &roles.Setting{Model: "fable", Effort: "max"}}
	if err := roles.SaveProject(filepath.Join(root, ".stratus.json"), table); err != nil {
		t.Fatal(err)
	}
	if w := doCreateTerminal(s, `{"kind":"lead","permission_mode":"plan"}`); w.Code != http.StatusCreated {
		t.Fatalf("code = %d body = %s", w.Code, w.Body.String())
	}
	cmd := fake.created[0].Command
	if i := slices.Index(cmd, "--model"); i < 0 || cmd[i+1] != "fable" {
		t.Errorf("Command = %q, want --model fable", cmd)
	}
	if i := slices.Index(cmd, "--effort"); i < 0 || cmd[i+1] != "max" {
		t.Errorf("Command = %q, want --effort max", cmd)
	}
	// The terminal keeps what it asked for, so the session check can show the launched effort.
	if o := fake.created[0]; o.Model != "fable" || o.Effort != "max" {
		t.Errorf("options model/effort = %q/%q, want fable/max", o.Model, o.Effort)
	}
}

func TestLeadUnset_DropsRemoteControlBlockers(t *testing.T) {
	env := []string{
		"ANTHROPIC_API_KEY=k", "CLAUDECODE=1", "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1",
		"ANTHROPIC_BASE_URL=http://localhost:4000", "PATH=/usr/bin",
	}
	got := leadUnset(env)
	for _, name := range []string{"ANTHROPIC_API_KEY", "CLAUDECODE", "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC", "ANTHROPIC_BASE_URL"} {
		if !slices.Contains(got, name) {
			t.Errorf("leadUnset = %q, want it to contain %s", got, name)
		}
	}
	if slices.Contains(got, "PATH") {
		t.Errorf("leadUnset = %q, must not contain PATH", got)
	}
}

func TestLeadUnset_KeepsAnthropicBaseURL(t *testing.T) {
	got := leadUnset([]string{"ANTHROPIC_BASE_URL=https://api.anthropic.com"})
	if len(got) != 0 {
		t.Fatalf("leadUnset = %q, want nothing", got)
	}
}

func TestRemoteControlWarnings_NamesSettingsFileAndVar(t *testing.T) {
	home := t.TempDir()
	root := t.TempDir()
	writeFile := func(path, body string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	userFile := filepath.Join(home, ".claude", "settings.json")
	localFile := filepath.Join(root, ".claude", "settings.local.json")
	writeFile(userFile, `{"env":{"ANTHROPIC_BASE_URL":"http://localhost:8080"}}`)
	writeFile(localFile, `{"env":{"ANTHROPIC_BASE_URL":"https://api.anthropic.com","CLAUDE_CODE_USE_BEDROCK":"1","CLAUDECODE":"1"}}`)

	got := remoteControlWarnings(nil, home, root)
	want := []string{
		"Remote Control nebude fungovať: " + userFile + " nastavuje ANTHROPIC_BASE_URL.",
		"Remote Control nebude fungovať: " + localFile + " nastavuje CLAUDE_CODE_USE_BEDROCK.",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("remoteControlWarnings = %q, want %q", got, want)
	}
}

func TestRemoteControlWarnings_WarnsAboutDroppedEnvExceptCLAUDECODE(t *testing.T) {
	env := []string{"CLAUDECODE=1", "ANTHROPIC_API_KEY=k", "PATH=/usr/bin"}
	got := remoteControlWarnings(env, t.TempDir(), t.TempDir())
	want := []string{"Z prostredia relácie sa vynechá ANTHROPIC_API_KEY, lebo Remote Control s ním nefunguje."}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("remoteControlWarnings = %q, want %q", got, want)
	}
}

func TestNextLabel_SkipsLiveLabels(t *testing.T) {
	live := func(labels ...string) []terminal.Info {
		var out []terminal.Info
		for _, l := range labels {
			out = append(out, terminal.Info{Label: l})
		}
		return out
	}
	cases := []struct {
		name string
		live []terminal.Info
		want string
	}{
		{"none", nil, "Vedenie"},
		{"first and second live", live("Vedenie", "Vedenie 2"), "Vedenie 3"},
		{"only second live", live("Vedenie 2"), "Vedenie"},
		{"gap is reused", live("Vedenie", "Vedenie 3"), "Vedenie 2"},
	}
	for _, c := range cases {
		if got := nextLabel("Vedenie", c.live); got != c.want {
			t.Errorf("%s: nextLabel = %q, want %q", c.name, got, c.want)
		}
	}
}

func TestFindClaude_FallsBackToLocalBin(t *testing.T) {
	home := t.TempDir()
	bin := filepath.Join(home, ".local", "bin", "claude")
	if err := os.MkdirAll(filepath.Dir(bin), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bin, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	missing := func(string) (string, error) { return "", errors.New("not found") }

	got, err := findClaude(missing, home)
	if err != nil || got != bin {
		t.Fatalf("findClaude = %q, %v; want %q", got, err, bin)
	}
	onPath := func(string) (string, error) { return "/usr/bin/claude", nil }
	if got, err := findClaude(onPath, home); err != nil || got != "/usr/bin/claude" {
		t.Fatalf("findClaude on PATH = %q, %v", got, err)
	}
}

func TestFindClaude_NotFound(t *testing.T) {
	missing := func(string) (string, error) { return "", errors.New("not found") }
	if got, err := findClaude(missing, t.TempDir()); err == nil {
		t.Fatalf("findClaude = %q, want an error", got)
	}
}

func TestNewTerminalID_HasKindTimeAndSuffix(t *testing.T) {
	id := newTerminalID("lead")
	parts := strings.Split(id, "-")
	if len(parts) != 3 || parts[0] != "lead" || len(parts[2]) != 4 {
		t.Fatalf("newTerminalID = %q, want lead-<unix ms>-<4 hex>", id)
	}
	if !terminal.ValidSessionID(id) {
		t.Fatalf("newTerminalID = %q is not a valid terminal id", id)
	}
}

func TestHandleCreateTerminal_RejectsUnknownKind(t *testing.T) {
	s, fake := newTerminalsServer(t, "/p/shop")
	w := doCreateTerminal(s, `{"kind":"other"}`)
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "kind must be lead, shell or opencode") {
		t.Fatalf("code = %d body = %s", w.Code, w.Body.String())
	}
	if len(fake.created) != 0 {
		t.Fatalf("created %d terminals", len(fake.created))
	}
}

func TestHandleCreateTerminal_RejectsInvalidLeadMode(t *testing.T) {
	s, fake := newTerminalsServer(t, "/p/shop")
	w := doCreateTerminal(s, `{"kind":"lead","permission_mode":"dontAsk"}`)
	want := "permission_mode must be one of default, acceptEdits, plan, auto, bypassPermissions"
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), want) {
		t.Fatalf("code = %d body = %s", w.Code, w.Body.String())
	}
	if len(fake.created) != 0 {
		t.Fatalf("created %d terminals", len(fake.created))
	}
}

func TestHandleCreateTerminal_LeadEnvNamesRolePortAndRoot(t *testing.T) {
	s, fake := newTerminalsServer(t, "/p/shop")
	s.cfg.Port = 41888
	if w := doCreateTerminal(s, `{"kind":"lead"}`); w.Code != http.StatusCreated {
		t.Fatalf("code = %d body = %s", w.Code, w.Body.String())
	}
	want := []string{"STRATUS_ROLE=lead", "STRATUS_PORT=41888", "STRATUS_PROJECT_ROOT=/p/shop"}
	if !reflect.DeepEqual(fake.created[0].Env, want) {
		t.Errorf("lead env = %q, want %q", fake.created[0].Env, want)
	}
	if w := doCreateTerminal(s, `{"kind":"shell"}`); w.Code != http.StatusCreated {
		t.Fatalf("code = %d body = %s", w.Code, w.Body.String())
	}
	if env := fake.created[1].Env; len(env) != 0 {
		t.Errorf("shell env = %q, want none", env)
	}
}

func TestHandleCreateTerminal_LeadWithoutClaudeIs500(t *testing.T) {
	s, _ := newTerminalsServer(t, "/p/shop")
	s.lookClaude = func() (string, error) { return "", errors.New("nope") }
	w := doCreateTerminal(s, `{"kind":"lead","permission_mode":"plan"}`)
	if w.Code != http.StatusInternalServerError || !strings.Contains(w.Body.String(), "claude not found: install Claude Code or put it on PATH") {
		t.Fatalf("code = %d body = %s", w.Code, w.Body.String())
	}
}

func TestHandleCreateTerminal_LeadPassesCommandUnsetAndMeta(t *testing.T) {
	t.Setenv("ANTHROPIC_API_KEY", "x")
	s, fake := newTerminalsServer(t, "/p/shop")
	ch := listenHub(s.hub)

	w := doCreateTerminal(s, `{"kind":"lead","permission_mode":"plan"}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("code = %d body = %s", w.Code, w.Body.String())
	}
	if len(fake.created) != 1 {
		t.Fatalf("created %d terminals", len(fake.created))
	}
	opts := fake.created[0]
	if opts.Kind != terminal.KindLead || opts.Label != "Vedenie" || opts.PermissionMode != "plan" {
		t.Errorf("opts = %+v", opts)
	}
	if len(opts.Command) == 0 || opts.Command[0] != "/fake/claude" || !slices.Contains(opts.Command, "Vedenie · shop · 20.12. 14:05") {
		t.Errorf("Command = %q", opts.Command)
	}
	if !slices.Contains(opts.Unset, "ANTHROPIC_API_KEY") {
		t.Errorf("Unset = %q, want ANTHROPIC_API_KEY", opts.Unset)
	}
	var out struct {
		ID       string   `json:"id"`
		Label    string   `json:"label"`
		Warnings []string `json:"warnings"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.ID != fake.createdID[0] || out.Label != "Vedenie" {
		t.Errorf("response = %+v, created id %s", out, fake.createdID[0])
	}
	if !strings.HasPrefix(out.ID, "lead-") {
		t.Errorf("id = %q, want lead- prefix", out.ID)
	}
	wantWarn := "Z prostredia relácie sa vynechá ANTHROPIC_API_KEY, lebo Remote Control s ním nefunguje."
	if !slices.Contains(out.Warnings, wantWarn) {
		t.Errorf("warnings = %q, want %q", out.Warnings, wantWarn)
	}
	msgs := drainHub(ch)
	if len(msgs) != 1 || msgs[0].Type != "terminals_changed" {
		t.Errorf("hub messages = %+v, want one terminals_changed", msgs)
	}
}

func TestLeadName_HasLabelProjectAndStartTime(t *testing.T) {
	s, _ := newTerminalsServer(t, "/p/shop")
	got := s.leadName("Vedenie 2", time.Date(2026, 12, 20, 14, 5, 0, 0, time.Local))
	if want := "Vedenie 2 · shop · 20.12. 14:05"; got != want {
		t.Errorf("leadName = %q, want %q", got, want)
	}
}

func TestHandleCreateTerminal_LeadStoresItsSessionName(t *testing.T) {
	s, fake := newTerminalsServer(t, "/p/shop")
	if w := doCreateTerminal(s, `{"kind":"lead","permission_mode":"plan"}`); w.Code != http.StatusCreated {
		t.Fatalf("code = %d body = %s", w.Code, w.Body.String())
	}
	opts := fake.created[0]
	const want = "Vedenie · shop · 20.12. 14:05"
	if opts.SessionName != want {
		t.Errorf("SessionName = %q, want %q", opts.SessionName, want)
	}
	for _, flag := range []string{"--name", "--remote-control"} {
		i := slices.Index(opts.Command, flag)
		if i < 0 || i+1 >= len(opts.Command) || opts.Command[i+1] != want {
			t.Errorf("%s is not followed by %q in %q", flag, want, opts.Command)
		}
	}
}

func TestHandleCreateTerminal_SecondLeadGetsNextLabel(t *testing.T) {
	s, fake := newTerminalsServer(t, "/p/shop")
	doCreateTerminal(s, `{"kind":"lead","permission_mode":"default"}`)
	doCreateTerminal(s, `{"kind":"lead","permission_mode":"default"}`)
	if len(fake.created) != 2 || fake.created[1].Label != "Vedenie 2" {
		t.Fatalf("created = %+v", fake.created)
	}
	if !slices.Contains(fake.created[1].Command, "Vedenie 2 · shop · 20.12. 14:05") {
		t.Errorf("Command = %q", fake.created[1].Command)
	}
}

func TestHandleCreateTerminal_ShellHasNoCommand(t *testing.T) {
	t.Setenv("ANTHROPIC_API_KEY", "x")
	s, fake := newTerminalsServer(t, "/p/shop")
	w := doCreateTerminal(s, `{"kind":"shell"}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("code = %d body = %s", w.Code, w.Body.String())
	}
	opts := fake.created[0]
	if opts.Kind != terminal.KindShell || opts.Label != "Terminál" || opts.Command != nil || opts.Unset != nil {
		t.Errorf("opts = %+v", opts)
	}
	if !strings.HasPrefix(fake.createdID[0], "shell-") {
		t.Errorf("id = %q, want shell- prefix", fake.createdID[0])
	}
}

func TestHandleListTerminals_JoinsLatestSession(t *testing.T) {
	s, fake := newTerminalsServer(t, "/p/shop")
	fake.infos = []terminal.Info{
		{ID: "t1", Kind: terminal.KindLead, Label: "Vedenie", PermissionMode: "plan"},
		{ID: "t2", Kind: terminal.KindShell, Label: "Terminál"},
	}
	now := time.Now()
	for i, ev := range []db.SessionEvent{
		{Event: db.SessionEventPrompt, SessionID: "old", TerminalID: "t1"},
		{Event: db.SessionEventPrompt, SessionID: "new", TerminalID: "t1"},
	} {
		if _, _, err := s.db.ApplySessionEvent(ev, now.Add(time.Duration(i)*time.Minute)); err != nil {
			t.Fatal(err)
		}
	}

	w := httptest.NewRecorder()
	s.handleListTerminals(w, httptest.NewRequest(http.MethodGet, "/api/terminals", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("code = %d", w.Code)
	}
	var out struct {
		Terminals []struct {
			ID             string            `json:"id"`
			Kind           string            `json:"kind"`
			Label          string            `json:"label"`
			PermissionMode string            `json:"permission_mode"`
			Session        *db.ClaudeSession `json:"session"`
		} `json:"terminals"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Terminals) != 2 {
		t.Fatalf("terminals = %+v", out.Terminals)
	}
	lead, shell := out.Terminals[0], out.Terminals[1]
	if lead.Label != "Vedenie" || lead.PermissionMode != "plan" || lead.Session == nil || lead.Session.SessionID != "new" {
		t.Errorf("lead = %+v session = %+v", lead, lead.Session)
	}
	if shell.Session != nil {
		t.Errorf("shell session = %+v, want null", shell.Session)
	}
	if !strings.Contains(w.Body.String(), `"session":null`) {
		t.Errorf("body = %s, want an explicit null session", w.Body.String())
	}
}

func TestHandleListTerminals_EmptyIsArray(t *testing.T) {
	s, _ := newTerminalsServer(t, "/p/shop")
	w := httptest.NewRecorder()
	s.handleListTerminals(w, httptest.NewRequest(http.MethodGet, "/api/terminals", nil))
	if got := strings.TrimSpace(w.Body.String()); got != `{"terminals":[]}` {
		t.Fatalf("body = %s", got)
	}
}

func TestHandleDeleteTerminal_ClosesAndBroadcasts(t *testing.T) {
	s, fake := newTerminalsServer(t, "/p/shop")
	fake.infos = []terminal.Info{{ID: "t1"}}
	ch := listenHub(s.hub)
	req := httptest.NewRequest(http.MethodDelete, "/api/terminals/t1", nil)
	req.SetPathValue("id", "t1")
	w := httptest.NewRecorder()
	s.handleDeleteTerminal(w, req)
	if w.Code != http.StatusNoContent || !slices.Equal(fake.closed, []string{"t1"}) {
		t.Fatalf("code = %d closed = %v", w.Code, fake.closed)
	}
	if msgs := drainHub(ch); len(msgs) != 1 || msgs[0].Type != "terminals_changed" {
		t.Errorf("hub messages = %+v", msgs)
	}
}

func TestHandleDeleteTerminal_Unknown404(t *testing.T) {
	s, _ := newTerminalsServer(t, "/p/shop")
	req := httptest.NewRequest(http.MethodDelete, "/api/terminals/nope", nil)
	req.SetPathValue("id", "nope")
	w := httptest.NewRecorder()
	s.handleDeleteTerminal(w, req)
	if w.Code != http.StatusNotFound {
		t.Fatalf("code = %d body = %s", w.Code, w.Body.String())
	}
}

func TestHandleTerminalPreflight_NamesNextLeadAndWarnings(t *testing.T) {
	t.Setenv("ANTHROPIC_AUTH_TOKEN", "x")
	s, fake := newTerminalsServer(t, "/p/shop")
	fake.infos = []terminal.Info{{ID: "t1", Kind: terminal.KindLead, Label: "Vedenie"}}
	w := httptest.NewRecorder()
	s.handleTerminalPreflight(w, httptest.NewRequest(http.MethodGet, "/api/terminals/preflight", nil))
	var out struct {
		Warnings     []string `json:"warnings"`
		NextLeadName string   `json:"next_lead_name"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.NextLeadName != "Vedenie 2 · shop · 20.12. 14:05" {
		t.Errorf("next_lead_name = %q", out.NextLeadName)
	}
	want := "Z prostredia relácie sa vynechá ANTHROPIC_AUTH_TOKEN, lebo Remote Control s ním nefunguje."
	if !slices.Contains(out.Warnings, want) {
		t.Errorf("warnings = %q, want %q", out.Warnings, want)
	}
}

func TestHandleListClaudeSessions_AddsTerminalLabel(t *testing.T) {
	s, fake := newTerminalsServer(t, "/p/shop")
	fake.infos = []terminal.Info{{ID: "t1", Kind: terminal.KindLead, Label: "Vedenie 2"}}
	now := time.Now()
	for _, ev := range []db.SessionEvent{
		{Event: db.SessionEventPrompt, SessionID: "bound", TerminalID: "t1"},
		{Event: db.SessionEventPrompt, SessionID: "free"},
	} {
		if _, _, err := s.db.ApplySessionEvent(ev, now); err != nil {
			t.Fatal(err)
		}
	}
	w := httptest.NewRecorder()
	s.handleListClaudeSessions(w, httptest.NewRequest(http.MethodGet, "/api/claude-sessions", nil))
	var out struct {
		Sessions []db.ClaudeSession `json:"sessions"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	labels := map[string]string{}
	for _, se := range out.Sessions {
		labels[se.SessionID] = se.TerminalLabel
	}
	if labels["bound"] != "Vedenie 2" || labels["free"] != "" {
		t.Fatalf("labels = %v", labels)
	}
}

func TestOnTerminalExit_EndsItsSessions(t *testing.T) {
	s, _ := newTerminalsServer(t, "/p/shop")
	now := time.Now()
	if _, _, err := s.db.ApplySessionEvent(db.SessionEvent{Event: db.SessionEventPrompt, SessionID: "s1", TerminalID: "t1"}, now); err != nil {
		t.Fatal(err)
	}
	ch := listenHub(s.hub)

	s.onTerminalExit("t1")

	left, err := s.db.ListClaudeSessions(now.Add(-time.Hour))
	if err != nil || len(left) != 0 {
		t.Fatalf("sessions = %+v, %v; want none", left, err)
	}
	var ended, changed bool
	for _, m := range drainHub(ch) {
		switch m.Type {
		case "session_state":
			raw, _ := json.Marshal(m.Payload)
			ended = strings.Contains(string(raw), `"state":"ended"`) && strings.Contains(string(raw), `"session_id":"s1"`)
		case "terminals_changed":
			changed = true
		}
	}
	if !ended || !changed {
		t.Fatalf("ended = %v, terminals_changed = %v", ended, changed)
	}
}

func TestNewServer_ReconcilesSessionsWithLiveTerminals(t *testing.T) {
	database := setupTestDB(t)
	now := time.Now()
	for _, ev := range []db.SessionEvent{
		{Event: db.SessionEventPrompt, SessionID: "gone", TerminalID: "dead"},
		{Event: db.SessionEventPrompt, SessionID: "free"},
	} {
		if _, _, err := database.ApplySessionEvent(ev, now); err != nil {
			t.Fatal(err)
		}
	}
	mgr := newTestTerminal(t)
	s := newTestServerWithTerminals(t, database, mgr)
	if s.terminals == nil {
		t.Fatal("terminals not wired")
	}
	left, err := database.ListClaudeSessions(now.Add(-time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if len(left) != 1 || left[0].SessionID != "free" {
		t.Fatalf("sessions = %+v, want only the unbound one", left)
	}
}

// A coordinator whose terminal ended while no server ran (a reboot, a restart for an update)
// is forgotten at startup, so its flow card offers a new start.
func TestNewServer_ForgetsCoordinatorsOfGoneTerminals(t *testing.T) {
	database := setupTestDB(t)
	tracker := flow.NewTracker(database)
	f, err := tracker.Start(flow.StartInput{Title: "Po reštarte", Reason: "test", SessionID: "s1", Steps: []string{"plan", "implement"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tracker.SetCoordinator(f.ID, flow.CoordinatorInfo{TerminalID: "dead", Label: "Koordinátor", SessionID: "c1"}); err != nil {
		t.Fatal(err)
	}

	s := newTestServerWithTerminals(t, database, newTestTerminal(t))

	got, err := s.flows.Get(f.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Coordinator == nil || got.Coordinator.TerminalID != "" || got.Coordinator.Label != "" || got.Coordinator.SessionID != "c1" {
		t.Fatalf("coordinator = %+v, want the tab forgotten and the rest kept", got.Coordinator)
	}
	if last := got.History[len(got.History)-1]; last.Change != "Koordinátor skončil: záložka „Koordinátor“ sa zavrela." {
		t.Errorf("last history = %+v", last)
	}
}

func TestForgetGoneCoordinators_KeepsLiveOnes(t *testing.T) {
	s, _ := newTerminalsServer(t, t.TempDir())
	s.initFlows()
	start := func(title, terminalID string) string {
		f, err := s.flows.Start(flow.StartInput{Title: title, Reason: "test", SessionID: "s-" + terminalID, Steps: []string{"plan", "implement"}})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.flows.SetCoordinator(f.ID, flow.CoordinatorInfo{TerminalID: terminalID, Label: "Koordinátor " + terminalID}); err != nil {
			t.Fatal(err)
		}
		return f.ID
	}
	live, gone := start("Beží", "t-live"), start("Skončil", "t-gone")

	s.forgetGoneCoordinators([]terminal.Info{{ID: "t-live"}, {ID: "shell-1"}})

	if f, _ := s.flows.Get(live); f.Coordinator.TerminalID != "t-live" {
		t.Errorf("live coordinator = %+v, want it kept", f.Coordinator)
	}
	if f, _ := s.flows.Get(gone); f.Coordinator.TerminalID != "" || f.Coordinator.Label != "" {
		t.Errorf("gone coordinator = %+v, want the tab forgotten", f.Coordinator)
	}
}

func TestOnTerminalExit_ClosesItsWaits(t *testing.T) {
	s, _ := newTerminalsServer(t, "/p/shop")
	s.waits = waits.NewStore(time.Now)
	now := time.Now()
	for _, ev := range []db.SessionEvent{
		{Event: db.SessionEventPrompt, SessionID: "s1", TerminalID: "t1"},
		{Event: db.SessionEventPrompt, SessionID: "s2", TerminalID: "t2"},
	} {
		if _, _, err := s.db.ApplySessionEvent(ev, now); err != nil {
			t.Fatal(err)
		}
	}
	s.waits.OpenPermission("s1", "", "t1", "Bash", "ls")        // by session and terminal
	s.waits.OpenPermission("gone", "ag", "t1", "Bash", "pwd")   // by terminal only
	keep := s.waits.OpenPermission("s2", "", "t2", "Bash", "x") // another terminal

	s.onTerminalExit("t1")

	list := s.waits.List()
	if len(list) != 1 || list[0].ID != keep.ID {
		t.Fatalf("waits after terminal exit = %+v, want only the other terminal's", list)
	}
}

func TestHandleCreateTerminal_LeadModeFromTheRolesTable(t *testing.T) {
	root := t.TempDir()
	s, fake := newTerminalsServer(t, root)
	table := roles.Table{Lead: &roles.Setting{Model: "opus", Effort: "high", Mode: "acceptEdits"}}
	if err := roles.SaveProject(filepath.Join(root, ".stratus.json"), table); err != nil {
		t.Fatal(err)
	}
	if w := doCreateTerminal(s, `{"kind":"lead"}`); w.Code != http.StatusCreated {
		t.Fatalf("code = %d body = %s", w.Code, w.Body.String())
	}
	opts := fake.created[0]
	if opts.PermissionMode != "acceptEdits" {
		t.Errorf("PermissionMode = %q, want the table's acceptEdits", opts.PermissionMode)
	}
	if i := slices.Index(opts.Command, "--permission-mode"); i < 0 || opts.Command[i+1] != "acceptEdits" {
		t.Errorf("Command = %q, want --permission-mode acceptEdits", opts.Command)
	}
}

func TestHandleCreateTerminal_ExplicitModeBeatsTheTable(t *testing.T) {
	root := t.TempDir()
	s, fake := newTerminalsServer(t, root)
	table := roles.Table{Lead: &roles.Setting{Model: "opus", Effort: "high", Mode: "acceptEdits"}}
	if err := roles.SaveProject(filepath.Join(root, ".stratus.json"), table); err != nil {
		t.Fatal(err)
	}
	if w := doCreateTerminal(s, `{"kind":"lead","permission_mode":"plan"}`); w.Code != http.StatusCreated {
		t.Fatalf("code = %d body = %s", w.Code, w.Body.String())
	}
	opts := fake.created[0]
	if i := slices.Index(opts.Command, "--permission-mode"); opts.PermissionMode != "plan" || i < 0 || opts.Command[i+1] != "plan" {
		t.Errorf("PermissionMode = %q, Command = %q, want plan", opts.PermissionMode, opts.Command)
	}
}

func TestHandleCreateTerminal_LeadWithoutModeUsesTheDefaultTable(t *testing.T) {
	s, fake := newTerminalsServer(t, t.TempDir())
	if w := doCreateTerminal(s, `{"kind":"lead"}`); w.Code != http.StatusCreated {
		t.Fatalf("code = %d body = %s", w.Code, w.Body.String())
	}
	if got := fake.created[0].PermissionMode; got != "default" {
		t.Errorf("PermissionMode = %q, want default", got)
	}
}

const (
	openCodeNoPlugin   = "Správy medzi reláciami nebudú fungovať: v projekte chýba plugin pre OpenCode. Spusti stratus refresh."
	openCodeNoRegister = "Reláciu OpenCode sa nepodarilo prihlásiť do správ."
)

// openCodeProject is a project root with the Stratus plugin for OpenCode.
func openCodeProject(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	plugin := filepath.Join(root, ".opencode", "plugins", "stratus", "index.ts")
	if err := os.MkdirAll(filepath.Dir(plugin), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(plugin, []byte("// plugin\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return root
}

type createdTerminal struct {
	ID       string   `json:"id"`
	Label    string   `json:"label"`
	Warnings []string `json:"warnings"`
}

func createOpenCode(t *testing.T, s *Server) createdTerminal {
	t.Helper()
	w := doCreateTerminal(s, `{"kind":"opencode"}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("code = %d body = %s", w.Code, w.Body.String())
	}
	var out createdTerminal
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestOpenCodeSessionID_DerivesFromTerminalID(t *testing.T) {
	if got, want := openCodeSessionID("opencode-1798625521004-a1b2"), "ses_stratus1798625521004a1b2"; got != want {
		t.Fatalf("openCodeSessionID = %q, want %q", got, want)
	}
}

func TestCreateTerminal_OpenCode(t *testing.T) {
	root := openCodeProject(t)
	s, fake := newTerminalsServer(t, root)
	ch := listenHub(s.hub)

	out := createOpenCode(t, s)

	if out.ID != fake.createdID[0] || !strings.HasPrefix(out.ID, "opencode-") || out.Label != "OpenCode" || len(out.Warnings) != 0 {
		t.Fatalf("response = %+v, terminal id %q", out, fake.createdID[0])
	}
	opts := fake.created[0]
	want := []string{"/fake/opencode", "--session", openCodeSessionID(out.ID)}
	if opts.Kind != terminal.KindOpenCode || !reflect.DeepEqual(opts.Command, want) {
		t.Errorf("opts = %+v, want command %q", opts, want)
	}
	if opts.Env != nil || opts.Unset != nil || opts.PermissionMode != "" {
		t.Errorf("opts = %+v, want no env, unset or mode", opts)
	}
	key := db.OpenCodeKeyPrefix + openCodeSessionID(out.ID)
	p, err := s.db.GetPeerBySession(key)
	if err != nil {
		t.Fatal(err)
	}
	canonical, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	if !p.Active || p.Runtime != "opencode" || p.Project != filepath.Base(root) || p.ProjectRoot != canonical {
		t.Errorf("peer = %+v", p)
	}
	var updated bool
	for _, m := range drainHub(ch) {
		updated = updated || m.Type == "peer_updated"
	}
	if !updated {
		t.Error("no peer_updated broadcast")
	}

	if second := createOpenCode(t, s); second.Label != "OpenCode 2" {
		t.Errorf("second label = %q, want OpenCode 2", second.Label)
	}
}

func TestCreateTerminal_OpenCodeNotFound(t *testing.T) {
	s, fake := newTerminalsServer(t, openCodeProject(t))
	s.lookOpenCode = func() (string, error) { return "", errors.New("nope") }

	w := doCreateTerminal(s, `{"kind":"opencode"}`)

	if w.Code != http.StatusInternalServerError || !strings.Contains(w.Body.String(), "opencode not found: install OpenCode or put it on PATH") {
		t.Fatalf("code = %d body = %s", w.Code, w.Body.String())
	}
	if len(fake.created) != 0 {
		t.Fatalf("created %d terminals", len(fake.created))
	}
	peers, err := s.db.ListPeers(false)
	if err != nil || len(peers) != 0 {
		t.Fatalf("peers = %+v, %v; want none", peers, err)
	}
}

func TestCreateTerminal_OpenCodeWithoutPlugin(t *testing.T) {
	s, _ := newTerminalsServer(t, t.TempDir())

	out := createOpenCode(t, s)

	if want := []string{openCodeNoPlugin}; !reflect.DeepEqual(out.Warnings, want) {
		t.Fatalf("warnings = %q, want %q", out.Warnings, want)
	}
}

func TestCreateTerminal_OpenCodeRegistrationFailedKeepsTheTab(t *testing.T) {
	s, fake := newTerminalsServer(t, filepath.Join(t.TempDir(), "gone")) // no such folder: no project identity

	out := createOpenCode(t, s)

	if want := []string{openCodeNoPlugin, openCodeNoRegister}; !reflect.DeepEqual(out.Warnings, want) {
		t.Fatalf("warnings = %q, want %q", out.Warnings, want)
	}
	if len(fake.created) != 1 {
		t.Fatalf("created %d terminals", len(fake.created))
	}
}

func TestOnTerminalExit_EndsOpenCodePeer(t *testing.T) {
	s, _ := newTerminalsServer(t, openCodeProject(t))
	first, second := createOpenCode(t, s), createOpenCode(t, s)
	active := func(id string) bool {
		t.Helper()
		p, err := s.db.GetPeerBySession(db.OpenCodeKeyPrefix + openCodeSessionID(id))
		if err != nil {
			t.Fatal(err)
		}
		return p.Active
	}
	ch := listenHub(s.hub)
	peerUpdates := func() int {
		n := 0
		for _, m := range drainHub(ch) {
			if m.Type == "peer_updated" {
				n++
			}
		}
		return n
	}

	s.onTerminalExit("shell-1798625521004-a1b2")
	if n := peerUpdates(); n != 0 || !active(first.ID) || !active(second.ID) {
		t.Fatalf("after a shell exit: %d peer updates, active = %v %v", n, active(first.ID), active(second.ID))
	}
	s.onTerminalExit(first.ID)
	if n := peerUpdates(); n != 1 || active(first.ID) || !active(second.ID) {
		t.Fatalf("after the exit: %d peer updates, active = %v %v", n, active(first.ID), active(second.ID))
	}
	s.onTerminalExit("opencode-1798625521004-ffff") // a tab whose registration failed has no peer
	if n := peerUpdates(); n != 0 {
		t.Fatalf("exit without a peer: %d peer updates", n)
	}
}

// The exit of a terminal is handled in its own goroutine: it may have run before the peer of
// the tab was registered, so the handler looks whether the terminal is still there.
func TestCreateTerminal_OpenCodeGoneAtOnceEndsItsPeer(t *testing.T) {
	s, fake := newTerminalsServer(t, openCodeProject(t))
	fake.diesAtOnce = true

	out := createOpenCode(t, s)

	p, err := s.db.GetPeerBySession(db.OpenCodeKeyPrefix + openCodeSessionID(out.ID))
	if err != nil {
		t.Fatal(err)
	}
	if p.Active || p.EndedAt == nil {
		t.Fatalf("peer of a tab that is gone: active = %v, ended = %v", p.Active, p.EndedAt)
	}
}
