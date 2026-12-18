package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/MartinNevlaha/stratus-v2/config"
	"github.com/MartinNevlaha/stratus-v2/orchestration"
	"github.com/MartinNevlaha/stratus-v2/vexor"
)

// removedRoutes lists the API routes of removed features. Each removal task appends
// its routes here; every one of them must answer 404 (or 405 when a sibling route
// shares the path).
var removedRoutes = []struct{ method, path string }{
	{"GET", "/api/guardian/alerts"}, // Guardian, removed in 9f4f9ce
	{"GET", "/api/decisions"},
	// Managed teams, removed in the cleanup of stage 1.
	{"GET", "/api/teams"},
	{"POST", "/api/teams"},
	{"GET", "/api/teams/preflight"},
	{"PUT", "/api/teams/profiles"},
	{"GET", "/api/team-context"},
	{"POST", "/api/team-delegate"},
	{"POST", "/api/team-message"},
	{"POST", "/api/team-request"},
	{"GET", "/api/workflows/x/design-review"}, // design review of managed teams
	// The swarm.
	{"GET", "/api/swarm/missions"},
	{"POST", "/api/swarm/missions"},
	// The Codex adapter: Codex keeps only messages between sessions.
	{"POST", "/api/integrations/codex/events"},
	{"GET", "/api/integrations/codex/agents/role"},
	{"GET", "/api/integrations/codex/workflows"},
	// The shared task board.
	{"GET", "/api/shared-tasks"},
	{"POST", "/api/shared-tasks"},
	{"PATCH", "/api/shared-tasks/1"},
	// Insight and its LLM connection test.
	{"GET", "/api/insight/config"},
	{"PUT", "/api/insight/config"},
	{"GET", "/api/insight/proposals"},
	{"POST", "/api/insight/proposals"},
	{"POST", "/api/insight/llm/test"},
	// Product intelligence.
	{"GET", "/api/pi/projects"},
	{"POST", "/api/pi/projects"},
	{"GET", "/api/pi/dashboard"},
	// The knowledge base.
	{"GET", "/api/kb/solutions"},
	{"GET", "/api/kb/stats"},
	// The GitHub CI panel.
	{"GET", "/api/integrations/github/ci/failure"},
	// Asset proposals of onboarding.
	{"POST", "/api/onboarding/propose-assets"},
	// Rule 3: release checks, window decisions, flow grants and deploy commands.
	{"POST", "/api/release/check"},
	{"POST", "/api/release/record"},
	{"POST", "/api/flows/f1/release-grant"},
	{"POST", "/api/waits/w1/decide"},
	{"GET", "/api/config/release"},
	{"PUT", "/api/config/release"},
}

const testIndexHTML = "<!doctype html><title>stratus</title>"

// newRoutedTestHandler builds the full server handler over a throwaway database and
// a one-file static FS. It skips the local-only guard that Serve adds, so requests
// need no special Host.
func newRoutedTestHandler(t *testing.T) http.Handler {
	t.Helper()
	database := setupTestDB(t)
	t.Cleanup(func() { database.Close() })
	root := t.TempDir()
	cfg := config.Default()
	cfg.ProjectRoot = root
	cfg.DataDir = root
	static := fstest.MapFS{"index.html": {Data: []byte(testIndexHTML)}}
	srv := NewServer(database, orchestration.NewCoordinator(database), vexor.New("stratus-no-vexor", "", 1, 1),
		NewHub(), newTestTerminal(t), root, "", "", static, "test", "test", nil, &cfg)
	return srv.Handler()
}

func TestRemovedRoutes_AreNotServed(t *testing.T) {
	h := newRoutedTestHandler(t)
	for _, rt := range removedRoutes {
		t.Run(rt.method+" "+rt.path, func(t *testing.T) {
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, httptest.NewRequest(rt.method, rt.path, nil))
			if rec.Code != http.StatusNotFound && rec.Code != http.StatusMethodNotAllowed {
				t.Errorf("%s %s answered %d, want 404 or 405", rt.method, rt.path, rec.Code)
			}
			// A handler may answer 404 too ("workflow not found" for an unknown ID), so a
			// 404 only proves the route is gone when it is the generic unknown-path answer.
			if body := strings.TrimSpace(rec.Body.String()); rec.Code == http.StatusNotFound && body != `{"error":"not found"}` {
				t.Errorf("%s %s answered 404 with %q, want the generic {\"error\":\"not found\"} of an unrouted path", rt.method, rt.path, body)
			}
		})
	}
}

func TestUnknownAPIPath_Returns404JSON(t *testing.T) {
	rec := httptest.NewRecorder()
	newRoutedTestHandler(t).ServeHTTP(rec, httptest.NewRequest("GET", "/api/no-such-thing", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Errorf("Content-Type = %q, want application/json", ct)
	}
	if body := strings.TrimSpace(rec.Body.String()); body != `{"error":"not found"}` {
		t.Errorf("body = %q, want {\"error\":\"not found\"}", body)
	}
}

func TestUnknownPagePath_ServesDashboard(t *testing.T) {
	rec := httptest.NewRecorder()
	newRoutedTestHandler(t).ServeHTTP(rec, httptest.NewRequest("GET", "/wiki", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "<title>stratus</title>") {
		t.Errorf("body = %q, want the index.html page", rec.Body.String())
	}
}
