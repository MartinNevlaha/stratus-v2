package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/MartinNevlaha/stratus-v2/orchestration"
)

// TestHandleTransitionPhase_CaseInsensitive verifies that an agent-supplied
// phase with non-canonical casing (e.g. "Plan" from a skill heading) is
// normalized to the lowercase state-machine constant instead of failing with
// "invalid transition". This guards the complex spec flow's governance → plan step.
func TestHandleTransitionPhase_CaseInsensitive(t *testing.T) {
	database := setupTestDB(t)
	defer database.Close()

	coord := orchestration.NewCoordinator(database)
	server := &Server{db: database, coordinator: coord, hub: NewHub()}

	const id = "spec-case-test"
	if _, err := coord.Start(id, orchestration.WorkflowSpec, orchestration.ComplexityComplex, "Case Test"); err != nil {
		t.Fatalf("Start: %v", err)
	}
	// Advance plan → discovery → design → governance.
	for _, p := range []orchestration.Phase{orchestration.PhaseDiscovery, orchestration.PhaseDesign, orchestration.PhaseGovernance} {
		if _, err := coord.Transition(id, p); err != nil {
			t.Fatalf("Transition to %s: %v", p, err)
		}
	}

	// Governance → "Plan" (capitalized, as written in the spec-complex skill).
	req := httptest.NewRequest(http.MethodPut, "/api/workflows/"+id+"/phase", strings.NewReader(`{"phase":"Plan"}`))
	req.SetPathValue("id", id)
	w := httptest.NewRecorder()

	server.handleTransitionPhase(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d (body: %s)", w.Code, w.Body.String())
	}

	var resp map[string]any
	if err := json.NewDecoder(w.Body).Decode(&resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if resp["phase"] != "plan" {
		t.Errorf("phase = %v, want plan", resp["phase"])
	}
}

// TestAbortWorkflowRoute verifies POST /api/workflows/{id}/abort marks the
// workflow aborted and keeps it, instead of deleting it as DELETE does.
func TestAbortWorkflowRoute(t *testing.T) {
	database := setupTestDB(t)
	defer database.Close()

	coord := orchestration.NewCoordinator(database)
	server := &Server{db: database, coordinator: coord, hub: NewHub()}

	const id = "spec-abort-test"
	if _, err := coord.Start(id, orchestration.WorkflowSpec, orchestration.ComplexitySimple, "Abort Test"); err != nil {
		t.Fatalf("Start: %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, "/api/workflows/"+id+"/abort", nil)
	w := httptest.NewRecorder()
	server.Handler().ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d (body: %s)", w.Code, w.Body.String())
	}
	state, err := coord.Get(id)
	if err != nil {
		t.Fatalf("Get after abort: %v", err)
	}
	if !state.Aborted {
		t.Errorf("Aborted = false, want true")
	}
}

func TestHandleStartWorkflow_RejectsUnknownType(t *testing.T) {
	database := setupTestDB(t)
	defer database.Close()
	server := &Server{db: database, coordinator: orchestration.NewCoordinator(database), hub: NewHub()}

	start := func(id, typ string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/workflows", strings.NewReader(`{"id":"`+id+`","type":"`+typ+`"}`))
		w := httptest.NewRecorder()
		server.handleStartWorkflow(w, req)
		return w
	}

	w := start("e2e-login", "e2e")
	if w.Code != http.StatusBadRequest {
		t.Fatalf("e2e: status = %d, want 400 (body: %s)", w.Code, w.Body.String())
	}
	var errBody struct {
		Error string `json:"error"`
	}
	if err := json.NewDecoder(w.Body).Decode(&errBody); err != nil {
		t.Fatalf("decode error body: %v", err)
	}
	if want := `unknown workflow type "e2e"`; errBody.Error != want {
		t.Errorf("e2e: error = %q, want %q", errBody.Error, want)
	}
	if _, err := server.coordinator.Get("e2e-login"); err == nil {
		t.Error("a rejected e2e workflow must not be stored")
	}

	if w := start("bug-crash", "bug"); w.Code != http.StatusOK {
		t.Errorf("bug: status = %d, want 200 (body: %s)", w.Code, w.Body.String())
	}
}
