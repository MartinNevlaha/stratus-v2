package hooks

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/MartinNevlaha/stratus-v2/flow"
	"github.com/MartinNevlaha/stratus-v2/roles"
)

// flowInstruction tells a session when to start a flow and which Superpowers skills
// drive its steps.
const flowInstruction = `Stratus flow: make small changes (a fix you can show whole in one message) directly, without a flow. For a larger change, start a flow with mcp__stratus__flow_start: a short title, the steps you chose and one sentence on why; pass session_id from the Stratus comms line. The steps and their Superpowers skills:
- clarify: superpowers:brainstorming (design in docs/superpowers/specs/)
- diagnose: superpowers:systematic-debugging
- plan: superpowers:writing-plans (plan in docs/superpowers/plans/)
- implement: superpowers:subagent-driven-development or superpowers:executing-plans
- finish: superpowers:finishing-a-development-branch
A new feature usually goes clarify → plan → implement → finish, a bug diagnose → plan → implement → finish. When you change the steps, call mcp__stratus__flow_steps with the reason. Stratus records the progress from the skills and files by itself; the old /spec and /bug workflows and their tools are gone.

In the plan, give each task a line ` + "`**Náročnosť:** jednoduchá|bežná|náročná — <reason in one line>`" + ` (simple: 1–2 files with exact steps; normal: several files fitting into existing code; hard: design decisions, concurrency, security or data migration). When the plan is written, call mcp__stratus__flow_approve with the flow id (or your session_id) and a one-sentence summary before implementing; Claude Code asks the user to approve it. After the approval you carry out the plan yourself with superpowers:subagent-driven-development. Only when the user asks for the Koordinátor (the plan carried out in its own tab), pass coordinator: true to mcp__stratus__flow_approve; the Koordinátor then carries out the plan, not you.`

// flowContext is the flow instruction plus, when the session takes part in a running
// flow, a line with that flow's steps and plan progress. Fail-open: when the API cannot
// tell, the session gets the instruction alone.
func flowContext(e HookEvent) string {
	if e.SessionID == "" {
		return flowInstruction
	}
	f, err := runningFlowOf(e.SessionID)
	if err != nil || f == nil {
		return flowInstruction
	}
	return flowInstruction + "\n" + runningFlowLine(f)
}

// coordinatorFlowContext is the flow line of a Koordinátor session in place of the flow
// instruction: the flow it carries out (STRATUS_FLOW_ID) with its plan and progress. Its plan
// is approved already, so the line holds nothing about starting or approving a flow. It reads
// the flow by id, because the session may not have joined it yet. Fail-open: when the API
// cannot tell, the line names the flow id alone.
func coordinatorFlowContext() string {
	const tail = " Postup Stratus číta zo záznamu SDD."
	id := os.Getenv("STRATUS_FLOW_ID")
	if id == "" {
		return "Stratus flow: realizuješ schválený plán." + tail
	}
	f, err := flowByID(id)
	if err != nil {
		return "Stratus flow: realizuješ schválený plán flow " + id + "." + tail
	}
	line := fmt.Sprintf("Stratus flow: realizuješ schválený plán flow „%s“ (%s)", f.Title, f.ID)
	var plan []string
	if f.PlanRel != "" {
		plan = append(plan, f.PlanRel)
	}
	if len(f.Tasks) > 0 {
		plan = append(plan, fmt.Sprintf("hotové úlohy %d/%d", f.DoneTasks(), len(f.Tasks)))
	}
	if len(plan) > 0 {
		line += ": " + strings.Join(plan, ", ")
	}
	return line + "." + tail
}

// flowByID reads one flow from the API.
func flowByID(id string) (*flow.Flow, error) {
	client := &http.Client{Timeout: time.Second}
	resp, err := client.Get("http://localhost:" + getPort() + "/api/flows/" + url.PathEscape(id))
	if err != nil {
		return nil, fmt.Errorf("get flow %s: %w", id, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("get flow %s: status %d", id, resp.StatusCode)
	}
	var f flow.Flow
	if err := json.NewDecoder(resp.Body).Decode(&f); err != nil {
		return nil, fmt.Errorf("decode flow %s: %w", id, err)
	}
	return &f, nil
}

// rolesFetchTimeout is longer than the flow lookup: the first GET /api/roles of a server
// may have to ask claude for its model catalog.
const rolesFetchTimeout = 3 * time.Second

// rolesContext is the role instruction with the effective roles table of the API. Fail-open:
// when the API cannot tell, the session gets the instruction with the default table.
func rolesContext() string {
	table, err := effectiveRoles()
	if err != nil {
		table = roles.Default()
	}
	return roles.Instruction(table)
}

// effectiveRoles reads the table the API runs the role agents with.
func effectiveRoles() (roles.Table, error) {
	client := &http.Client{Timeout: rolesFetchTimeout}
	resp, err := client.Get("http://localhost:" + getPort() + "/api/roles")
	if err != nil {
		return roles.Table{}, fmt.Errorf("get roles: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return roles.Table{}, fmt.Errorf("get roles: status %d", resp.StatusCode)
	}
	var out struct {
		Table roles.Table `json:"table"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return roles.Table{}, fmt.Errorf("decode roles: %w", err)
	}
	return out.Table, nil
}

// runningFlowOf returns the running flow the session takes part in, or nil.
func runningFlowOf(sessionID string) (*flow.Flow, error) {
	client := &http.Client{Timeout: time.Second}
	resp, err := client.Get("http://localhost:" + getPort() + "/api/flows?status=running")
	if err != nil {
		return nil, fmt.Errorf("list running flows: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("list running flows: status %d", resp.StatusCode)
	}
	var out struct {
		Flows []flow.Flow `json:"flows"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, fmt.Errorf("decode running flows: %w", err)
	}
	for i := range out.Flows {
		if slices.Contains(out.Flows[i].Sessions, sessionID) {
			return &out.Flows[i], nil
		}
	}
	return nil, nil
}

// runningFlowLine describes a flow: its title and id, then the steps and the plan when
// it has them.
func runningFlowLine(f *flow.Flow) string {
	line := fmt.Sprintf("Your running flow: %s (%s).", f.Title, f.ID)
	if len(f.Steps) > 0 {
		steps := make([]string, len(f.Steps))
		for i, s := range f.Steps {
			steps[i] = stepText(s)
		}
		line += " Steps: " + strings.Join(steps, ", ") + "."
	}
	var plan []string
	if f.PlanRel != "" {
		plan = append(plan, f.PlanRel)
	}
	if len(f.Tasks) > 0 {
		plan = append(plan, fmt.Sprintf("%d/%d tasks done", f.DoneTasks(), len(f.Tasks)))
	}
	if len(plan) > 0 {
		line += " Plan: " + strings.Join(plan, ", ") + "."
	}
	if f.PlanRel != "" {
		if f.Approval != nil && !f.Approval.Stale {
			line += " Plan approved."
		} else {
			line += " Plan not approved yet."
		}
	}
	return line
}

// stepText is a step's label with its status: done ✓, running (beží), skipped
// (preskočený), pending bare.
func stepText(s flow.Step) string {
	label := s.Key.Label()
	if label == "" {
		label = string(s.Key)
	}
	switch s.Status {
	case "done":
		return label + " ✓"
	case "running":
		return label + " (beží)"
	case "skipped":
		return label + " (preskočený)"
	}
	return label
}
