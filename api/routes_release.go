package api

import (
	"fmt"
	"log"
	"net/http"
	"strings"

	"github.com/MartinNevlaha/stratus-v2/config"
	"github.com/MartinNevlaha/stratus-v2/flow"
	"github.com/MartinNevlaha/stratus-v2/release"
)

// releaseKinds are the kinds the release routes accept.
var releaseKinds = map[release.Kind]bool{release.Push: true, release.MergeMain: true, release.PRMerge: true, release.Deploy: true}

func (s *Server) registerReleaseRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/release/check", s.handleReleaseCheck)
	mux.HandleFunc("POST /api/release/record", s.handleReleaseRecord)
	mux.HandleFunc("POST /api/flows/{id}/release-grant", s.handleReleaseGrant)
}

// deployCommands reads release.deploy_commands while no config save is running.
func (s *Server) deployCommands() []string {
	var out []string
	_ = config.WithWriteLock(func() error {
		out = append([]string{}, s.cfg.Release.DeployCommands...)
		return nil
	})
	return out
}

// POST /api/release/check answers rule 3 for the release commands the release_guard hook
// found in one Bash command: allow when the session's running flow holds a grant for every
// kind, hold the command for the window in bypass mode (Claude Code would ask nothing
// there), else ask in the terminal.
func (s *Server) handleReleaseCheck(w http.ResponseWriter, r *http.Request) {
	var in struct {
		SessionID      string   `json:"session_id"`
		AgentID        string   `json:"agent_id"`
		TerminalID     string   `json:"terminal_id"`
		Command        string   `json:"command"`
		Kinds          []string `json:"kinds"`
		PermissionMode string   `json:"permission_mode"`
		// ReleaseSegments are the parts of the command that release, shown on the card.
		ReleaseSegments []string `json:"release_segments"`
	}
	if !decodeFlowBody(w, r, &in) {
		return
	}
	kinds := make([]release.Kind, len(in.Kinds))
	for i, k := range in.Kinds {
		kinds[i] = release.Kind(k)
		if !releaseKinds[kinds[i]] {
			jsonErr(w, http.StatusBadRequest, "kinds must list push, merge-main, pr-merge or deploy")
			return
		}
	}
	switch {
	case len(kinds) == 0:
		jsonErr(w, http.StatusBadRequest, "kinds is required")
		return
	case in.SessionID == "":
		jsonErr(w, http.StatusBadRequest, "session_id is required")
		return
	case strings.TrimSpace(in.Command) == "":
		jsonErr(w, http.StatusBadRequest, "command is required")
		return
	}
	var f *flow.Flow
	if s.flows != nil {
		var err error
		if f, err = s.flows.RunningForSession(in.SessionID); err != nil {
			log.Printf("release: check: %v", err)
			jsonErr(w, http.StatusInternalServerError, "load flow failed")
			return
		}
	}
	pending := pendingKinds(f, kinds)
	verdict := map[string]string{"decision": "ask", "reason": "", "wait_id": ""}
	switch {
	case len(pending) == 0:
		verdict["decision"] = "allow"
	case in.PermissionMode == "bypassPermissions":
		wait := s.waits.OpenRelease(in.SessionID, in.AgentID, in.TerminalID, pending[0], kinds, in.Command, in.ReleaseSegments)
		if f != nil {
			s.waits.Annotate(wait.ID, f.ID, f.Title)
		}
		verdict["decision"], verdict["wait_id"] = "hold", wait.ID
	default:
		verb := "potrebuje"
		if len(kinds) > 1 {
			verb = "potrebujú"
		}
		verdict["reason"] = fmt.Sprintf("Stratus, pravidlo 3: %s %s tvoj súhlas. Povoľ to tu v termináli alebo cez Remote Control.", labels(kinds), verb)
	}
	json200(w, verdict)
}

// labels names the kinds for the user: "push", "push a nasadenie", "push, zlúčenie PR a nasadenie".
func labels(kinds []release.Kind) string {
	names := make([]string, len(kinds))
	for i, k := range kinds {
		names[i] = k.Label()
	}
	if len(names) == 1 {
		return names[0]
	}
	return strings.Join(names[:len(names)-1], ", ") + " a " + names[len(names)-1]
}

// POST /api/release/record notes a release command that ran in the session's running flow.
func (s *Server) handleReleaseRecord(w http.ResponseWriter, r *http.Request) {
	var in struct {
		SessionID string `json:"session_id"`
		Command   string `json:"command"`
		Kind      string `json:"kind"`
	}
	if !decodeFlowBody(w, r, &in) {
		return
	}
	kind := release.Kind(in.Kind)
	switch {
	case !releaseKinds[kind]:
		jsonErr(w, http.StatusBadRequest, "kind must be push, merge-main, pr-merge or deploy")
		return
	case in.SessionID == "":
		jsonErr(w, http.StatusBadRequest, "session_id is required")
		return
	}
	if err := s.flows.RecordRelease(in.SessionID, kind, in.Command); err != nil {
		log.Printf("release: record: %v", err)
		jsonErr(w, http.StatusInternalServerError, "record release failed")
		return
	}
	json200(w, map[string]bool{"ok": true})
}

// hasGrant reports whether the user let the flow's release commands of kind through.
func hasGrant(f *flow.Flow, kind release.Kind) bool {
	_, ok := f.ReleaseGrants[kind]
	return ok
}

// pendingKinds returns the kinds the flow has not granted, in order; all of them without a flow.
func pendingKinds(f *flow.Flow, kinds []release.Kind) []release.Kind {
	var pending []release.Kind
	for _, k := range kinds {
		if f == nil || !hasGrant(f, k) {
			pending = append(pending, k)
		}
	}
	return pending
}

// POST /api/flows/{id}/release-grant lets the flow's release commands of one kind through
// until it ends. Body: {"kind":"push|merge-main|pr-merge|deploy"}.
func (s *Server) handleReleaseGrant(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Kind string `json:"kind"`
	}
	if !decodeFlowBody(w, r, &in) {
		return
	}
	kind := release.Kind(in.Kind)
	if !releaseKinds[kind] {
		jsonErr(w, http.StatusBadRequest, "kind must be push, merge-main, pr-merge or deploy")
		return
	}
	f, err := s.flows.GrantRelease(r.PathValue("id"), kind)
	if err != nil {
		flowError(w, "grant release", err)
		return
	}
	json200(w, f)
}
