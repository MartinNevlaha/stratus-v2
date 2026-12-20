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

// flowContext is the line of the running flow the session takes part in, with that flow's
// steps and plan progress, or "" when it takes part in none. The guidance on how to start
// and approve flows comes with the MCP server instructions. Fail-open: when the API cannot
// tell, the result is "".
func flowContext(e HookEvent) string {
	if e.SessionID == "" {
		return ""
	}
	f, err := runningFlowOf(e.SessionID)
	if err != nil || f == nil {
		return ""
	}
	return runningFlowLine(f)
}

// coordinatorFlowContext is the flow line of a Koordinátor session: the flow it carries out
// (STRATUS_FLOW_ID) with its plan and progress. Its plan is approved already, so the line
// holds nothing about starting or approving a flow. It reads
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
