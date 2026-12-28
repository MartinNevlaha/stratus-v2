package mcp

import (
	"regexp"
	"strings"
	"testing"
	"unicode/utf16"

	"github.com/MartinNevlaha/stratus-v2/flow"
	"github.com/MartinNevlaha/stratus-v2/roles"
)

// instructionsLimit is below the 4 096 UTF-16 units after which Claude Code cuts server
// instructions off.
const instructionsLimit = 3800

func utf16Len(s string) int { return len(utf16.Encode([]rune(s))) }

func TestInstructions_FitTheLimit(t *testing.T) {
	for _, role := range []string{"", "lead", "coordinator"} {
		got := utf16Len(Instructions(role, roles.Default()))
		t.Logf("role %q: %d UTF-16 units", role, got)
		if got > instructionsLimit {
			t.Errorf("role %q: instructions are %d UTF-16 units, limit %d", role, got, instructionsLimit)
		}
	}
}

func TestInstructions_LeadGetsTheFlowGuideOnce(t *testing.T) {
	got := Instructions("lead", roles.Default())
	for _, want := range []string{"flow_start", "flow_approve", "coordinator: true", "superpowers:brainstorming", "retrieve", "**Náročnosť:** jednoduchá|bežná|náročná", "Claude Code asks the user to approve it", "### Task N:", "plan_path", "without asking"} {
		if !strings.Contains(got, want) {
			t.Errorf("lead instructions lack %q", want)
		}
	}
	if strings.Contains(got, "mcp__stratus__") {
		t.Error("lead instructions still prefix tool names with mcp__stratus__")
	}
	if m := regexp.MustCompile(`/(spec|bug)\b`).FindString(got); m != "" {
		t.Errorf("lead instructions still mention the removed workflow %q", m)
	}
	for _, once := range []string{"Agenti rolí Stratusu", "Tabuľka (rola"} {
		if n := strings.Count(got, once); n != 1 {
			t.Errorf("%q appears %d times, want once", once, n)
		}
	}
}

func TestInstructions_CoordinatorGetsNoFlowStart(t *testing.T) {
	got := Instructions("coordinator", roles.Default())
	for _, gone := range []string{"flow_start", "flow_approve"} {
		if strings.Contains(got, gone) {
			t.Errorf("coordinator instructions contain %q", gone)
		}
	}
	if !strings.Contains(got, "Agenti rolí Stratusu") {
		t.Error("coordinator instructions lack the role agents")
	}
}

func TestInstructions_UseTheGivenTable(t *testing.T) {
	table := roles.Default()
	table.Agents[roles.Implement][flow.Normal] = roles.Setting{Model: "opus", Effort: "low"}
	if want := "Implementácia: sonnet/low | opus/low | sonnet/high"; !strings.Contains(Instructions("lead", table), want) {
		t.Errorf("instructions lack %q", want)
	}
}

func TestInstructions_AreCalm(t *testing.T) {
	loud := regexp.MustCompile(`\b(MUST|NEVER|ALWAYS|IMPORTANT|FORBIDDEN|REQUIRED)\b`)
	for _, role := range []string{"", "lead", "coordinator"} {
		if m := loud.FindString(Instructions(role, roles.Default())); m != "" {
			t.Errorf("role %q: instructions contain %q", role, m)
		}
	}
}

func TestInstructions_AlwaysCarryComms(t *testing.T) {
	for _, role := range []string{"", "lead", "coordinator"} {
		if !strings.Contains(Instructions(role, roles.Default()), commsInstructions) {
			t.Errorf("role %q: instructions lack the comms line", role)
		}
	}
}
