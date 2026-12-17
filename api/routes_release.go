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

// POST /api/release/check answers rule 3 for a release command the release_guard hook
// found: allow when the session's running flow holds a grant for its kind, hold it for the window in
// bypass mode (Claude Code would ask nothing there), else ask in the terminal.
func (s *Server) handleReleaseCheck(w http.ResponseWriter, r *http.Request) {
	var in struct {
		SessionID      string `json:"session_id"`
		AgentID        string `json:"agent_id"`
		TerminalID     string `json:"terminal_id"`
		Command        string `json:"command"`
		Kind           string `json:"kind"`
		PermissionMode string `json:"permission_mode"`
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
	verdict := map[string]string{"decision": "ask", "reason": "", "wait_id": ""}
	switch {
	case f != nil && hasGrant(f, kind):
		verdict["decision"] = "allow"
	case in.PermissionMode == "bypassPermissions":
		wait := s.waits.OpenRelease(in.SessionID, in.AgentID, in.TerminalID, kind, in.Command)
		if f != nil {
			s.waits.Annotate(wait.ID, f.ID, f.Title)
		}
		verdict["decision"], verdict["wait_id"] = "hold", wait.ID
	default:
		verdict["reason"] = fmt.Sprintf("Stratus, pravidlo 3: %s potrebuje tvoj súhlas. Povoľ to tu v termináli alebo cez Remote Control.", kind.Label())
	}
	json200(w, verdict)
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
