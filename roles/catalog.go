package roles

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/MartinNevlaha/stratus-v2/flow"
)

// Model is a model alias Claude Code accepts and the effort levels it supports.
type Model struct {
	Alias   string   `json:"model"`
	Efforts []string `json:"efforts"`
}

// aliases are the models the table may use, in the order the UI lists them.
var aliases = []string{"fable", "opus", "sonnet", "haiku"}

// fetchTimeout bounds how long FetchCatalog waits for claude to answer.
const fetchTimeout = 15 * time.Second

// StaticCatalog is the catalog used when claude cannot be asked; it lists the
// models and effort levels claude reports.
func StaticCatalog() []Model {
	all := []string{"low", "medium", "high", "xhigh", "max"}
	return []Model{
		{Alias: "fable", Efforts: slices.Clone(all)},
		{Alias: "opus", Efforts: slices.Clone(all)},
		{Alias: "sonnet", Efforts: slices.Clone(all)},
		{Alias: "haiku", Efforts: slices.Clone(all)},
	}
}

// initializeResponse is the control_response line claude answers "initialize" with.
type initializeResponse struct {
	Response struct {
		Response struct {
			Models []struct {
				Value                 string   `json:"value"`
				ResolvedModel         string   `json:"resolvedModel"`
				SupportedEffortLevels []string `json:"supportedEffortLevels"`
			} `json:"models"`
		} `json:"response"`
	} `json:"response"`
}

// ParseInitialize reads the models out of the control_response line of the
// "initialize" request. It keeps one entry per alias of the four; an entry whose
// value is the alias wins over one whose resolvedModel merely contains
// "-<alias>-" (such as the "default" entry), and the rest are dropped.
func ParseInitialize(raw []byte) ([]Model, error) {
	var msg initializeResponse
	if err := json.Unmarshal(raw, &msg); err != nil {
		return nil, fmt.Errorf("parse initialize response: %w", err)
	}
	entries := msg.Response.Response.Models
	if len(entries) == 0 {
		return nil, errors.New("parse initialize response: no models")
	}
	var out []Model
	for _, alias := range aliases {
		found := -1
		for i, e := range entries {
			if e.Value == alias {
				found = i
				break
			}
			if found < 0 && strings.Contains(e.ResolvedModel, "-"+alias+"-") {
				found = i
			}
		}
		if found < 0 {
			continue
		}
		efforts := entries[found].SupportedEffortLevels
		if efforts == nil {
			efforts = []string{}
		}
		out = append(out, Model{Alias: alias, Efforts: efforts})
	}
	if len(out) == 0 {
		return nil, errors.New("parse initialize response: no known model")
	}
	return out, nil
}

// FetchCatalog asks claude for its models: it starts claude headless in a fresh
// empty directory (never in a project, whose plugin hooks would run), sends the
// initialize control request and reads the answer. No user message is sent, so
// no model turn runs.
func FetchCatalog(ctx context.Context, claudeBin string) ([]Model, error) {
	dir, err := os.MkdirTemp("", "stratus-catalog-")
	if err != nil {
		return nil, fmt.Errorf("fetch model catalog: create scratch directory: %w", err)
	}
	defer os.RemoveAll(dir)
	ctx, cancel := context.WithTimeout(ctx, fetchTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, claudeBin, "-p", "--input-format", "stream-json",
		"--output-format", "stream-json", "--verbose", "--setting-sources", "user,project,local")
	cmd.Dir = dir
	cmd.Env = withoutEnv(os.Environ(), "CLAUDECODE")
	cmd.WaitDelay = time.Second
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, fmt.Errorf("fetch model catalog: stdin: %w", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, fmt.Errorf("fetch model catalog: stdout: %w", err)
	}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("fetch model catalog: start %s: %w", claudeBin, err)
	}
	defer func() {
		_ = stdin.Close()
		cancel() // kills claude if it is still running
		_ = cmd.Wait()
	}()
	if _, err := io.WriteString(stdin, `{"type":"control_request","request_id":"1","request":{"subtype":"initialize","hooks":null}}`+"\n"); err != nil {
		return nil, fmt.Errorf("fetch model catalog: send initialize: %w", err)
	}
	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 64<<10), 8<<20)
	for scanner.Scan() {
		var head struct {
			Type     string `json:"type"`
			Response struct {
				RequestID string `json:"request_id"`
				Subtype   string `json:"subtype"`
				Error     string `json:"error"`
			} `json:"response"`
		}
		line := scanner.Bytes()
		if json.Unmarshal(line, &head) != nil || head.Type != "control_response" || head.Response.RequestID != "1" {
			continue
		}
		if head.Response.Subtype != "success" {
			return nil, fmt.Errorf("fetch model catalog: claude answered %q: %s", head.Response.Subtype, head.Response.Error)
		}
		models, err := ParseInitialize(line)
		if err != nil {
			return nil, fmt.Errorf("fetch model catalog: %w", err)
		}
		return models, nil
	}
	if ctx.Err() != nil {
		return nil, fmt.Errorf("fetch model catalog: no answer within %s: %w", fetchTimeout, ctx.Err())
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("fetch model catalog: read: %w", err)
	}
	return nil, errors.New("fetch model catalog: claude closed its output without answering")
}

// withoutEnv returns env without the variable name.
func withoutEnv(env []string, name string) []string {
	out := make([]string, 0, len(env))
	for _, kv := range env {
		if k, _, _ := strings.Cut(kv, "="); k != name {
			out = append(out, kv)
		}
	}
	return out
}

// Validate checks every cell of the table against the catalog and names the
// first bad cell ("implement.hard", "lead", "coordinator") in the error. It runs on what the
// user submits; loading a stored table does not call it, so a file whose cell has the
// bypass mode with allow_bypass false still loads.
func Validate(t Table, catalog []Model) error {
	check := func(cell string, s Setting) error {
		i := slices.IndexFunc(catalog, func(m Model) bool { return m.Alias == s.Model })
		if i < 0 {
			return fmt.Errorf("%s: unknown model %q", cell, s.Model)
		}
		if s.Effort != "" && !slices.Contains(catalog[i].Efforts, s.Effort) {
			return fmt.Errorf("%s: model %s has no effort %q", cell, s.Model, s.Effort)
		}
		return nil
	}
	checkSession := func(cell string, s Setting) error {
		if err := check(cell, s); err != nil {
			return err
		}
		if s.Mode != "" && !slices.Contains(Modes, s.Mode) {
			return fmt.Errorf("%s: mode must be one of %s", cell, strings.Join(Modes, ", "))
		}
		if s.Mode == BypassMode && !s.BypassAllowed() {
			return fmt.Errorf("%s: mode %s needs allow_bypass", cell, BypassMode)
		}
		return nil
	}
	roleNames := make([]string, 0, len(t.Agents))
	for r := range t.Agents {
		roleNames = append(roleNames, string(r))
	}
	sort.Strings(roleNames)
	for _, name := range roleNames {
		if !slices.Contains(AgentRoles, Role(name)) {
			return fmt.Errorf("unknown role %q", name)
		}
		row := t.Agents[Role(name)]
		diffNames := make([]string, 0, len(row))
		for d := range row {
			diffNames = append(diffNames, string(d))
		}
		sort.Strings(diffNames)
		for _, d := range diffNames {
			if !slices.Contains(difficulties, flow.Difficulty(d)) {
				return fmt.Errorf("%s: unknown difficulty %q", name, d)
			}
			cell := row[flow.Difficulty(d)]
			if cell.Mode != "" {
				return fmt.Errorf("%s.%s: mode applies only to lead and coordinator", name, d)
			}
			if cell.AllowBypass != nil {
				return fmt.Errorf("%s.%s: allow_bypass is only for lead and coordinator", name, d)
			}
			if err := check(name+"."+d, cell); err != nil {
				return err
			}
		}
	}
	if t.Lead != nil {
		if err := checkSession("lead", *t.Lead); err != nil {
			return err
		}
	}
	if t.Coordinator != nil {
		if err := checkSession("coordinator", *t.Coordinator); err != nil {
			return err
		}
	}
	return nil
}
