package tray

import (
	"slices"
	"testing"

	"github.com/MartinNevlaha/stratus-v2/cmd/stratus-app/internal/watch"
)

func session(terminalID, state string) watch.Session {
	return watch.Session{SessionID: "s-" + terminalID, TerminalID: terminalID, State: state}
}

// project is a running project with its counts taken from sessions.
func project(name string, sessions ...watch.Session) watch.ProjectState {
	st := watch.ProjectState{Root: "/p/" + name, Name: name, Running: true, Sessions: sessions}
	for _, s := range sessions {
		switch s.State {
		case "working":
			st.Working++
		case "waiting":
			st.Waiting++
		case "failed":
			st.Failed++
		}
	}
	return st
}

func TestEntries_ListsWaitingProjectsWithFirstWaitingTerminal(t *testing.T) {
	states := []watch.ProjectState{
		project("blog", session("t1", "working")),
		project("e-shop",
			session("t2", "working"),
			session("t3", "waiting"),
			session("t4", "failed"),
			session("t5", "waiting"),
			session("t6", "waiting")),
		{Root: "/p/docs", Name: "docs"}, // stopped
		project("api", session("t7", "idle"), session("t8", "waiting")),
	}
	want := []Entry{
		{Label: "e-shop — čaká 3", Root: "/p/e-shop", TerminalID: "t3"},
		{Label: "api — čaká 1", Root: "/p/api", TerminalID: "t8"},
	}
	if got := Entries(states); !slices.Equal(got, want) {
		t.Errorf("Entries = %+v, want %+v", got, want)
	}
}

func TestEntries_NothingWaiting(t *testing.T) {
	states := []watch.ProjectState{project("blog", session("t1", "working"), session("t2", "failed"))}
	if got := Entries(states); len(got) != 0 {
		t.Errorf("Entries = %+v, want none", got)
	}
}

func TestTooltip_CountsWaiting(t *testing.T) {
	states := []watch.ProjectState{
		project("e-shop", session("t1", "waiting"), session("t2", "waiting"), session("t3", "waiting")),
		project("blog", session("t4", "working")),
		project("api", session("t5", "waiting")),
	}
	if got, want := Tooltip(states), "Stratus · čaká 4"; got != want {
		t.Errorf("Tooltip = %q, want %q", got, want)
	}
	idle := []watch.ProjectState{project("blog", session("t4", "working")), {Root: "/p/docs", Name: "docs"}}
	if got, want := Tooltip(idle), "Stratus"; got != want {
		t.Errorf("Tooltip with nothing waiting = %q, want %q", got, want)
	}
	if got, want := Tooltip(nil), "Stratus"; got != want {
		t.Errorf("Tooltip(nil) = %q, want %q", got, want)
	}
}
