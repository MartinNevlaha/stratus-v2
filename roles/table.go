// Package roles holds the table that says which model and effort each role
// agent, the lead and the coordinator run with. Three layers fill it, cell by
// cell: the built-in default, the user's global file and the project's
// .stratus.json.
package roles

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/MartinNevlaha/stratus-v2/config"
	"github.com/MartinNevlaha/stratus-v2/flow"
)

// Role is a kind of work a role agent does.
type Role string

const (
	Plan      Role = "plan"
	Diagnose  Role = "diagnose"
	Implement Role = "implement"
	Review    Role = "review"
)

// AgentRoles lists the roles that have an agent, in the order the UI shows them.
var AgentRoles = []Role{Plan, Diagnose, Implement, Review}

var roleLabels = map[Role]string{
	Plan:      "Návrh a plán",
	Diagnose:  "Diagnostika",
	Implement: "Implementácia",
	Review:    "Kontrola",
}

var roleAgents = map[Role]string{
	Plan:      "navrh-a-plan",
	Diagnose:  "diagnostika",
	Implement: "implementacia",
	Review:    "kontrola",
}

// Label is the Slovak name of the role shown in the UI.
func (r Role) Label() string {
	return roleLabels[r]
}

// Agent is the subagent type of the role's agent.
func (r Role) Agent() string {
	return roleAgents[r]
}

// RoleForAgent finds the role whose agent has the given subagent type.
func RoleForAgent(subagentType string) (Role, bool) {
	for _, r := range AgentRoles {
		if r.Agent() == subagentType {
			return r, true
		}
	}
	return "", false
}

// Setting is the model alias and effort level one cell runs with. Mode is the
// permission mode a session starts in and AllowBypass whether it may switch to the bypass mode
// (--allow-dangerously-skip-permissions); only the lead and the coordinator have them. An unset
// AllowBypass allows it: only an explicit false turns the switch off.
type Setting struct {
	Model       string `json:"model"`
	Effort      string `json:"effort"`
	Mode        string `json:"mode,omitempty"`
	AllowBypass *bool  `json:"allow_bypass,omitempty"`
}

// BypassAllowed reports whether the session gets --allow-dangerously-skip-permissions: yes
// unless the cell sets allow_bypass to false.
func (s Setting) BypassAllowed() bool {
	return s.AllowBypass == nil || *s.AllowBypass
}

// Modes are the permission modes a session may start in.
var Modes = []string{"default", "acceptEdits", "plan", "auto", BypassMode}

// BypassMode is the permission mode that asks for nothing; a session starts in it only when
// its cell allows bypass (BypassAllowed).
const BypassMode = "bypassPermissions"

// Table holds a setting for each role and difficulty, and one each for the
// lead and the coordinator. A layer may fill only some of the cells.
type Table struct {
	Agents      map[Role]map[flow.Difficulty]Setting `json:"agents,omitempty"`
	Lead        *Setting                             `json:"lead,omitempty"`
	Coordinator *Setting                             `json:"coordinator,omitempty"`
}

var difficulties = []flow.Difficulty{flow.Simple, flow.Normal, flow.Hard}

// Default is the built-in table.
func Default() Table {
	cell := func(model string, efforts ...string) map[flow.Difficulty]Setting {
		row := make(map[flow.Difficulty]Setting, len(difficulties))
		for i, d := range difficulties {
			row[d] = Setting{Model: model, Effort: efforts[i]}
		}
		return row
	}
	diagnose := cell("opus", "low", "medium", "high")
	diagnose[flow.Hard] = Setting{Model: "fable", Effort: "high"}
	return Table{
		Agents: map[Role]map[flow.Difficulty]Setting{
			Plan:      cell("fable", "low", "medium", "high"),
			Diagnose:  diagnose,
			Implement: cell("sonnet", "low", "medium", "high"),
			Review:    cell("opus", "low", "medium", "high"),
		},
		Lead:        &Setting{Model: "opus", Effort: "high", Mode: "default"},
		Coordinator: &Setting{Model: "opus", Effort: "medium", Mode: "auto"},
	}
}

// For is the setting of a cell; a cell the table does not fill is the zero Setting.
func (t Table) For(r Role, d flow.Difficulty) Setting {
	return t.Agents[r][d]
}

// GlobalPath is the user's roles file: $XDG_CONFIG_HOME/stratus/roles.json when
// XDG_CONFIG_HOME is an absolute path, else ~/.config/stratus/roles.json. It is
// empty when the home directory is unknown.
func GlobalPath() string {
	if dir := os.Getenv("XDG_CONFIG_HOME"); filepath.IsAbs(dir) {
		return filepath.Join(dir, "stratus", "roles.json")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".config", "stratus", "roles.json")
}

// LoadGlobal reads the roles file at path. A missing file is an empty table.
func LoadGlobal(path string) (Table, error) {
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return Table{}, nil
	}
	if err != nil {
		return Table{}, fmt.Errorf("read roles file %s: %w", path, err)
	}
	var t Table
	if err := json.Unmarshal(raw, &t); err != nil {
		return Table{}, fmt.Errorf("parse roles file %s: %w", path, err)
	}
	return t, nil
}

// SaveGlobal writes the table to path atomically, creating its directory.
func SaveGlobal(path string, t Table) error {
	data, err := json.MarshalIndent(t, "", "  ")
	if err != nil {
		return fmt.Errorf("encode roles file %s: %w", path, err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("create directory of roles file %s: %w", path, err)
	}
	return config.WithWriteLock(func() error {
		if err := config.WriteFileAtomic(path, append(data, '\n')); err != nil {
			return fmt.Errorf("write roles file: %w", err)
		}
		return nil
	})
}

// LoadProject reads the "roles" key of the project's .stratus.json. A missing
// file or key is an empty table.
func LoadProject(stratusJSON string) (Table, error) {
	raw, err := os.ReadFile(stratusJSON)
	if errors.Is(err, os.ErrNotExist) {
		return Table{}, nil
	}
	if err != nil {
		return Table{}, fmt.Errorf("read %s: %w", stratusJSON, err)
	}
	var file struct {
		Roles *Table `json:"roles"`
	}
	if err := json.Unmarshal(raw, &file); err != nil {
		return Table{}, fmt.Errorf("parse %s: %w", stratusJSON, err)
	}
	if file.Roles == nil {
		return Table{}, nil
	}
	return *file.Roles, nil
}

// SaveProject writes the table to the "roles" key of the project's
// .stratus.json and keeps every other key. An empty table removes the key.
func SaveProject(stratusJSON string, t Table) error {
	var value json.RawMessage
	if len(t.Agents) > 0 || t.Lead != nil || t.Coordinator != nil {
		data, err := json.Marshal(t)
		if err != nil {
			return fmt.Errorf("encode roles of %s: %w", stratusJSON, err)
		}
		value = data
	}
	if err := config.SaveSection(stratusJSON, "roles", value); err != nil {
		return fmt.Errorf("save roles of %s: %w", stratusJSON, err)
	}
	return nil
}

// Source names the layer a cell of the effective table comes from.
type Source string

const (
	SourceDefault Source = "default"
	SourceGlobal  Source = "global"
	SourceProject Source = "project"
)

// Effective merges the layers cell by cell: the project's cell, else the
// global one, else the default. A cell without a model counts as unset. It returns a full table and the layer of each
// cell, keyed "implement.hard", "lead" and "coordinator".
func Effective(global, project Table) (Table, map[string]Source) {
	eff := Default()
	sources := map[string]Source{}
	for _, r := range AgentRoles {
		for _, d := range difficulties {
			key := string(r) + "." + string(d)
			sources[key] = SourceDefault
			for _, layer := range []struct {
				t   Table
				src Source
			}{{global, SourceGlobal}, {project, SourceProject}} {
				if s, ok := layer.t.Agents[r][d]; ok && s.Model != "" {
					eff.Agents[r][d] = s
					sources[key] = layer.src
				}
			}
		}
	}
	// The mode is layered too: a layer that sets the model but not the mode leaves the
	// mode of the layer below.
	single := func(key string, dst **Setting, g, p *Setting) {
		sources[key] = SourceDefault
		for _, layer := range []struct {
			s   *Setting
			src Source
		}{{g, SourceGlobal}, {p, SourceProject}} {
			if layer.s == nil || layer.s.Model == "" {
				continue
			}
			s := *layer.s
			if s.Mode == "" {
				s.Mode = (*dst).Mode
			}
			*dst, sources[key] = &s, layer.src
		}
	}
	single("lead", &eff.Lead, global.Lead, project.Lead)
	single("coordinator", &eff.Coordinator, global.Coordinator, project.Coordinator)
	return eff, sources
}
