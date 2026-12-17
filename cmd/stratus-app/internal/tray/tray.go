// Package tray says what the system tray shows about the projects: which of
// them wait for the user, and the tooltip.
package tray

import (
	"fmt"
	"slices"

	"github.com/MartinNevlaha/stratus-v2/cmd/stratus-app/internal/watch"
)

// Entry is a tray menu item for a project with waiting sessions; clicking it
// shows TerminalID of the project at Root.
type Entry struct{ Label, Root, TerminalID string }

// Entries lists the projects with Waiting > 0 in the order of states, each
// labeled "<name> — čaká <n>" and pointing at its first waiting session's
// terminal.
func Entries(states []watch.ProjectState) []Entry {
	var out []Entry
	for _, st := range states {
		if st.Waiting <= 0 {
			continue
		}
		e := Entry{Label: fmt.Sprintf("%s — čaká %d", st.Name, st.Waiting), Root: st.Root}
		for _, s := range st.Sessions {
			if s.State == "waiting" {
				e.TerminalID = s.TerminalID
				break
			}
		}
		out = append(out, e)
	}
	return out
}

// Tooltip is "Stratus", or "Stratus · čaká <total>" when any session waits.
func Tooltip(states []watch.ProjectState) string {
	total := 0
	for _, st := range states {
		total += st.Waiting
	}
	if total == 0 {
		return "Stratus"
	}
	return fmt.Sprintf("Stratus · čaká %d", total)
}

// Shown is what the tray shows: its menu entries and its tooltip.
type Shown struct {
	Entries []Entry
	Tooltip string
}

// Attention reports whether the icon asks for attention: some project waits.
func (s Shown) Attention() bool { return len(s.Entries) > 0 }

// Changes says which parts of the tray to update: the icon, the tooltip and
// the menu.
type Changes struct{ Icon, Tooltip, Menu bool }

// Next returns what the tray shows for states and which of its parts differ
// from prev, so that only those are applied.
func Next(prev Shown, states []watch.ProjectState) (Shown, Changes) {
	next := Shown{Entries: Entries(states), Tooltip: Tooltip(states)}
	return next, Changes{
		Icon:    next.Attention() != prev.Attention(),
		Tooltip: next.Tooltip != prev.Tooltip,
		Menu:    !slices.Equal(next.Entries, prev.Entries),
	}
}
