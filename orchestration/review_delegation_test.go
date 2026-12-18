package orchestration

import (
	"strings"
	"testing"
)

func hasReviewWarning(warnings []string) bool {
	for _, w := range warnings {
		if strings.Contains(w, "without code review delegation") {
			return true
		}
	}
	return false
}

func TestValidateSpecPhaseReadiness_ReviewerDelegation(t *testing.T) {
	cases := []struct {
		agent    string
		wantWarn bool
	}{
		{"kontrola", false},
		{"delivery-code-reviewer", false}, // a workflow started before the role agents
		{"implementacia", true},
		{"", true},
	}
	for _, tc := range cases {
		t.Run(tc.agent, func(t *testing.T) {
			state := &WorkflowState{Phase: PhaseVerify, Delegated: map[string][]string{}}
			if tc.agent != "" {
				state.Delegated["verify"] = []string{tc.agent}
			}
			if got := hasReviewWarning(validateSpecPhaseReadiness(state, PhaseLearn)); got != tc.wantWarn {
				t.Errorf("warning = %v, want %v", got, tc.wantWarn)
			}
		})
	}
}

func TestValidateBugPhaseReadiness_ReviewerDelegation(t *testing.T) {
	cases := []struct {
		agent    string
		wantWarn bool
	}{
		{"kontrola", false},
		{"delivery-code-reviewer", false},
		{"diagnostika", true},
	}
	for _, tc := range cases {
		t.Run(tc.agent, func(t *testing.T) {
			state := &WorkflowState{Phase: PhaseReview, Delegated: map[string][]string{"review": {tc.agent}}}
			if got := hasReviewWarning(validateBugPhaseReadiness(state, PhaseComplete)); got != tc.wantWarn {
				t.Errorf("warning = %v, want %v", got, tc.wantWarn)
			}
		})
	}
}
