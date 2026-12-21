package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/MartinNevlaha/stratus-v2/flow"
	"github.com/MartinNevlaha/stratus-v2/roles"
)

type rolesBody struct {
	Table        roles.Table       `json:"table"`
	Global       roles.Table       `json:"global"`
	Project      roles.Table       `json:"project"`
	Sources      map[string]string `json:"sources"`
	Catalog      []roles.Model     `json:"catalog"`
	CatalogError string            `json:"catalog_error"`
	Labels       map[string]string `json:"labels"`
	Default      roles.Table       `json:"default"`
}

// newRolesServer is a server whose roles layers live in temp directories and whose
// catalog is fixed, so no test runs claude.
func newRolesServer(t *testing.T) (*Server, string) {
	t.Helper()
	root := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	s := &Server{projectRoot: root}
	s.rolesCatalog = func(context.Context) ([]roles.Model, error) {
		return []roles.Model{
			{Alias: "opus", Efforts: []string{"low", "medium", "high"}},
			{Alias: "sonnet", Efforts: []string{"low", "medium", "high"}},
			{Alias: "haiku", Efforts: []string{}},
		}, nil
	}
	return s, root
}

func doRoles(s *Server, method, query, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, "/api/roles"+query, strings.NewReader(body))
	w := httptest.NewRecorder()
	if method == http.MethodGet {
		s.handleGetRoles(w, req)
	} else {
		s.handlePutRoles(w, req)
	}
	return w
}

func decodeRoles(t *testing.T, w *httptest.ResponseRecorder) rolesBody {
	t.Helper()
	if w.Code != http.StatusOK {
		t.Fatalf("code = %d body = %s", w.Code, w.Body.String())
	}
	var out rolesBody
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode %s: %v", w.Body.String(), err)
	}
	return out
}

func TestRolesGet_ReportsSources(t *testing.T) {
	s, root := newRolesServer(t)
	global := roles.Table{Agents: map[roles.Role]map[flow.Difficulty]roles.Setting{
		roles.Implement: {flow.Hard: {Model: "opus", Effort: "high"}, flow.Simple: {Model: "haiku"}},
	}}
	if err := roles.SaveGlobal(roles.GlobalPath(), global); err != nil {
		t.Fatal(err)
	}
	project := roles.Table{
		Agents: map[roles.Role]map[flow.Difficulty]roles.Setting{roles.Implement: {flow.Hard: {Model: "sonnet", Effort: "low"}}},
		Lead:   &roles.Setting{Model: "sonnet", Effort: "medium"},
	}
	if err := roles.SaveProject(filepath.Join(root, ".stratus.json"), project); err != nil {
		t.Fatal(err)
	}

	out := decodeRoles(t, doRoles(s, http.MethodGet, "", ""))
	if got := out.Table.For(roles.Implement, flow.Hard); got != (roles.Setting{Model: "sonnet", Effort: "low"}) {
		t.Errorf("implement.hard = %+v, want the project cell", got)
	}
	if got := out.Table.For(roles.Implement, flow.Simple); got != (roles.Setting{Model: "haiku"}) {
		t.Errorf("implement.simple = %+v, want the global cell", got)
	}
	if got := out.Table.For(roles.Plan, flow.Hard); got != (roles.Setting{Model: "fable", Effort: "high"}) {
		t.Errorf("plan.hard = %+v, want the default", got)
	}
	want := map[string]string{"implement.hard": "project", "implement.simple": "global", "plan.hard": "default", "lead": "project", "coordinator": "default"}
	for key, src := range want {
		if out.Sources[key] != src {
			t.Errorf("sources[%s] = %q, want %q", key, out.Sources[key], src)
		}
	}
	if len(out.Global.Agents) != 1 || out.Project.Lead == nil {
		t.Errorf("layers = %+v / %+v, want each as saved", out.Global, out.Project)
	}
	if len(out.Catalog) != 3 || out.CatalogError != "" {
		t.Errorf("catalog = %+v, error %q", out.Catalog, out.CatalogError)
	}
	if out.Labels["plan"] != "Návrh a plán" || len(out.Labels) != 4 {
		t.Errorf("labels = %v", out.Labels)
	}
	if got := out.Default.For(roles.Implement, flow.Hard); got != (roles.Setting{Model: "sonnet", Effort: "high"}) {
		t.Errorf("default implement.hard = %+v, want the built-in cell, not a layer's", got)
	}
	if out.Default.Lead == nil || out.Default.Lead.Model != "opus" {
		t.Errorf("default lead = %+v, want the built-in lead", out.Default.Lead)
	}
}

func TestRolesGet_CatalogErrorFallsBackToStatic(t *testing.T) {
	s, _ := newRolesServer(t)
	s.rolesCatalog = func(context.Context) ([]roles.Model, error) { return nil, errors.New("claude is gone") }
	out := decodeRoles(t, doRoles(s, http.MethodGet, "", ""))
	if out.CatalogError != "claude is gone" {
		t.Errorf("catalog_error = %q", out.CatalogError)
	}
	if len(out.Catalog) != len(roles.StaticCatalog()) {
		t.Errorf("catalog = %+v, want the static one", out.Catalog)
	}
}

func TestRolesGet_CachesASuccessfulCatalog(t *testing.T) {
	s, _ := newRolesServer(t)
	calls := 0
	fetch := s.rolesCatalog
	s.rolesCatalog = func(ctx context.Context) ([]roles.Model, error) { calls++; return fetch(ctx) }
	doRoles(s, http.MethodGet, "", "")
	doRoles(s, http.MethodGet, "", "")
	if calls != 1 {
		t.Errorf("catalog read %d times, want once", calls)
	}
}

func TestRolesGet_CachesAFailedCatalogForAMinute(t *testing.T) {
	s, _ := newRolesServer(t)
	calls := 0
	s.rolesCatalog = func(context.Context) ([]roles.Model, error) { calls++; return nil, errors.New("claude is gone") }
	first := decodeRoles(t, doRoles(s, http.MethodGet, "", ""))
	second := decodeRoles(t, doRoles(s, http.MethodGet, "", ""))
	if calls != 1 {
		t.Errorf("catalog read %d times within the minute, want once", calls)
	}
	if second.CatalogError != "claude is gone" || len(second.Catalog) != len(roles.StaticCatalog()) || first.CatalogError != second.CatalogError {
		t.Errorf("second GET = %q / %+v, want the static fallback with the error", second.CatalogError, second.Catalog)
	}
	s.rolesFailedAt = time.Now().Add(-2 * time.Minute)
	doRoles(s, http.MethodGet, "", "")
	if calls != 2 {
		t.Errorf("catalog read %d times after the minute, want a retry", calls)
	}
}

func TestRolesGet_CanceledRequestDoesNotCacheAFailure(t *testing.T) {
	s, _ := newRolesServer(t)
	calls := 0
	s.rolesCatalog = func(ctx context.Context) ([]roles.Model, error) {
		calls++
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		return roles.StaticCatalog(), nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	w := httptest.NewRecorder()
	s.handleGetRoles(w, httptest.NewRequest(http.MethodGet, "/api/roles", nil).WithContext(ctx))
	if out := decodeRoles(t, w); out.CatalogError != "" {
		t.Errorf("catalog_error = %q after a canceled request, want none", out.CatalogError)
	}
	if out := decodeRoles(t, doRoles(s, http.MethodGet, "", "")); out.CatalogError != "" {
		t.Errorf("next GET catalog_error = %q, want none", out.CatalogError)
	}
	if calls != 1 {
		t.Errorf("catalog read %d times, want once (the success is cached)", calls)
	}
}

func TestRolesPut_InvalidScope400(t *testing.T) {
	s, _ := newRolesServer(t)
	for _, q := range []string{"", "?scope=team"} {
		if w := doRoles(s, http.MethodPut, q, `{}`); w.Code != http.StatusBadRequest {
			t.Errorf("PUT %q = %d, want 400", q, w.Code)
		}
	}
}

func TestRolesPut_UnknownField400(t *testing.T) {
	s, _ := newRolesServer(t)
	for _, body := range []string{`{"lead":{"model":"opus"},"boss":1}`, `{"lead":{"model":"opus","speed":1}}`, `not json`} {
		if w := doRoles(s, http.MethodPut, "?scope=global", body); w.Code != http.StatusBadRequest {
			t.Errorf("PUT %s = %d, want 400", body, w.Code)
		}
	}
	if _, err := os.Stat(roles.GlobalPath()); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a rejected body wrote the global file: %v", err)
	}
}

func TestRolesPut_BadEffort400(t *testing.T) {
	s, _ := newRolesServer(t)
	w := doRoles(s, http.MethodPut, "?scope=project", `{"agents":{"implement":{"hard":{"model":"haiku","effort":"xhigh"}}}}`)
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "implement.hard") {
		t.Errorf("PUT = %d %s, want 400 naming implement.hard", w.Code, w.Body.String())
	}
	if w := doRoles(s, http.MethodPut, "?scope=project", `{"lead":{"model":"gpt-5"}}`); w.Code != http.StatusBadRequest {
		t.Errorf("unknown model = %d, want 400", w.Code)
	}
}

func TestRolesPut_BadMode400(t *testing.T) {
	s, _ := newRolesServer(t)
	w := doRoles(s, http.MethodPut, "?scope=project", `{"coordinator":{"model":"opus","effort":"low","mode":"dontAsk"}}`)
	want := "mode must be one of default, acceptEdits, plan, auto, bypassPermissions"
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), want) {
		t.Errorf("PUT = %d %s, want 400 %q", w.Code, w.Body.String(), want)
	}
	w = doRoles(s, http.MethodPut, "?scope=project", `{"agents":{"review":{"hard":{"model":"opus","effort":"low","mode":"plan"}}}}`)
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "review.hard") {
		t.Errorf("mode on a role cell = %d %s, want 400 naming review.hard", w.Code, w.Body.String())
	}
	w = doRoles(s, http.MethodPut, "?scope=project", `{"lead":{"model":"opus","effort":"low","mode":"plan"}}`)
	if out := decodeRoles(t, w); out.Table.Lead.Mode != "plan" {
		t.Errorf("saved lead mode = %q, want plan", out.Table.Lead.Mode)
	}
}

func TestRolesPut_GlobalSavesAndAnswersLikeGet(t *testing.T) {
	s, _ := newRolesServer(t)
	w := doRoles(s, http.MethodPut, "?scope=global", `{"coordinator":{"model":"sonnet","effort":"low"}}`)
	out := decodeRoles(t, w)
	if out.Table.Coordinator == nil || *out.Table.Coordinator != (roles.Setting{Model: "sonnet", Effort: "low", Mode: "auto"}) || out.Sources["coordinator"] != "global" {
		t.Errorf("answer = %+v / %v, want the saved global coordinator", out.Table.Coordinator, out.Sources)
	}
	saved, err := roles.LoadGlobal(roles.GlobalPath())
	if err != nil || saved.Coordinator == nil || saved.Coordinator.Model != "sonnet" {
		t.Errorf("saved = %+v, %v", saved, err)
	}
}

func TestRolesPut_ProjectEmptyClears(t *testing.T) {
	s, root := newRolesServer(t)
	path := filepath.Join(root, ".stratus.json")
	if err := os.WriteFile(path, []byte(`{"port":1234}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if w := doRoles(s, http.MethodPut, "?scope=project", `{"lead":{"model":"sonnet","effort":"low"}}`); w.Code != http.StatusOK {
		t.Fatalf("PUT = %d %s", w.Code, w.Body.String())
	}
	out := decodeRoles(t, doRoles(s, http.MethodPut, "?scope=project", `{}`))
	if out.Project.Lead != nil || out.Sources["lead"] != "default" {
		t.Errorf("after clearing: project = %+v, lead source %q", out.Project, out.Sources["lead"])
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "roles") || !strings.Contains(string(raw), "1234") {
		t.Errorf(".stratus.json = %s, want the roles key gone and port kept", raw)
	}
}

func TestRolesGet_CatalogZeroSkipsTheCatalog(t *testing.T) {
	s, root := newRolesServer(t)
	s.rolesCatalog = func(context.Context) ([]roles.Model, error) {
		t.Error("catalog=0 must not consult the model catalog")
		return nil, errors.New("must not be called")
	}
	project := roles.Table{Agents: map[roles.Role]map[flow.Difficulty]roles.Setting{roles.Implement: {flow.Hard: {Model: "sonnet", Effort: "low"}}}}
	if err := roles.SaveProject(filepath.Join(root, ".stratus.json"), project); err != nil {
		t.Fatal(err)
	}

	w := doRoles(s, http.MethodGet, "?catalog=0", "")

	var out map[string]json.RawMessage
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || w.Code != http.StatusOK {
		t.Fatalf("code = %d body = %s err = %v", w.Code, w.Body.String(), err)
	}
	if len(out) != 1 || out["table"] == nil {
		t.Fatalf("body keys = %v, want only table", out)
	}
	var table roles.Table
	if err := json.Unmarshal(out["table"], &table); err != nil {
		t.Fatal(err)
	}
	if got := table.For(roles.Implement, flow.Hard); got != (roles.Setting{Model: "sonnet", Effort: "low"}) {
		t.Errorf("implement.hard = %+v, want the project cell", got)
	}
}

func TestRolesGet_UnknownCatalogValue400(t *testing.T) {
	s, _ := newRolesServer(t)
	w := doRoles(s, http.MethodGet, "?catalog=1", "")
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "catalog must be 0") {
		t.Errorf("code = %d body = %s, want 400 naming the allowed value", w.Code, w.Body.String())
	}
}

func TestRolesPut_BypassModeNeedsAllowBypass(t *testing.T) {
	s, _ := newRolesServer(t)
	w := doRoles(s, http.MethodPut, "?scope=project", `{"lead":{"model":"opus","effort":"low","mode":"bypassPermissions","allow_bypass":false}}`)
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "lead: mode bypassPermissions needs allow_bypass") {
		t.Errorf("PUT = %d %s, want 400 naming the missing allow_bypass", w.Code, w.Body.String())
	}
	w = doRoles(s, http.MethodPut, "?scope=project", `{"agents":{"review":{"hard":{"model":"opus","effort":"low","allow_bypass":true}}}}`)
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "review.hard: allow_bypass is only for lead and coordinator") {
		t.Errorf("allow_bypass on a role cell = %d %s, want 400", w.Code, w.Body.String())
	}
	for _, body := range []string{
		`{"lead":{"model":"opus","effort":"low","mode":"bypassPermissions","allow_bypass":true}}`,
		`{"lead":{"model":"opus","effort":"low","mode":"bypassPermissions"}}`,
	} {
		w = doRoles(s, http.MethodPut, "?scope=project", body)
		if out := decodeRoles(t, w); out.Table.Lead.Mode != "bypassPermissions" || !out.Table.Lead.BypassAllowed() {
			t.Errorf("%s: saved lead = %+v, want the bypass mode with bypass allowed", body, out.Table.Lead)
		}
	}
}

// A stored bypass mode with allow_bypass false still loads and is served; only a PUT is refused.
func TestRolesGet_StoredBypassModeWithoutAllowStillLoads(t *testing.T) {
	s, root := newRolesServer(t)
	stored := `{"roles":{"lead":{"model":"opus","effort":"high","mode":"bypassPermissions","allow_bypass":false}}}`
	if err := os.WriteFile(filepath.Join(root, ".stratus.json"), []byte(stored), 0o644); err != nil {
		t.Fatal(err)
	}
	out := decodeRoles(t, doRoles(s, http.MethodGet, "", ""))
	if out.Table.Lead.Mode != "bypassPermissions" || out.Table.Lead.BypassAllowed() {
		t.Errorf("lead = %+v, want the stored cell as it is", out.Table.Lead)
	}
}
