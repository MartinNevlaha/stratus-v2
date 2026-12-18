package api

import (
	"context"
	"errors"
	"log"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"github.com/MartinNevlaha/stratus-v2/config"
	"github.com/MartinNevlaha/stratus-v2/flow"
	"github.com/MartinNevlaha/stratus-v2/hooks"
	"github.com/MartinNevlaha/stratus-v2/release"
	"github.com/MartinNevlaha/stratus-v2/waits"
)

const (
	waitsBodyLimit = 256 << 10
	// awaitClientCheck is how often a held await checks that a dashboard is still connected.
	awaitClientCheck = time.Second
	// awaitClientMisses is how many checks in a row may find no dashboard before a held
	// await gives up: 5 s, so a window reload does not end it.
	awaitClientMisses = 5
)

// initWaits creates the store of open questions and permission requests and
// announces the number of open waits to the dashboard on every change.
func (s *Server) initWaits() {
	s.waits = waits.NewStore(time.Now)
	s.waits.SetOnChange(func() {
		s.hub.BroadcastJSON("waits_changed", map[string]any{"count": len(s.waits.List())})
	})
}

func (s *Server) registerWaitsRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/waits", s.handleListWaits)
	mux.HandleFunc("POST /api/waits/questions", s.handleOpenQuestion)
	mux.HandleFunc("POST /api/waits/permissions", s.handleOpenPermission)
	mux.HandleFunc("GET /api/waits/{id}/await", s.handleAwaitWait)
	mux.HandleFunc("POST /api/waits/{id}/answer", s.handleAnswerWait)
	mux.HandleFunc("POST /api/waits/{id}/release", s.handleReleaseWait)
	mux.HandleFunc("POST /api/waits/{id}/decide", s.handleDecideWait)
}

// clients returns the number of connected dashboards; tests replace it.
func (s *Server) clients() int {
	if s.clientCount != nil {
		return s.clientCount()
	}
	return s.hub.ClientCount()
}

// questionsWaitSeconds reads questions.wait_seconds while no config save is running.
func (s *Server) questionsWaitSeconds() int {
	var n int
	_ = config.WithWriteLock(func() error {
		n = s.cfg.Questions.WaitSeconds
		return nil
	})
	return n
}

// openWaits returns the open waits, an empty list when there is no store.
func (s *Server) openWaits() []waits.Wait {
	if s.waits == nil {
		return []waits.Wait{}
	}
	return s.waits.List()
}

// closeWaitsForEvent closes the waits an ended tool call, turn or session leaves behind.
func (s *Server) closeWaitsForEvent(event, sessionID, agentID, toolName string) {
	if s.waits == nil {
		return
	}
	switch event {
	case "tool":
		s.waits.CloseTool(sessionID, agentID, toolName)
	case "stop", "prompt", "stop_failure":
		s.waits.CloseTurn(sessionID)
	case eventSubagentStop:
		s.waits.CloseAgent(sessionID, agentID)
	case "session_end":
		s.waits.CloseSession(sessionID)
	}
}

// annotateWithFlow records the session's running flow (id and title) on a wait and returns
// it. Best effort: a failed lookup only leaves the wait without a flow.
func (s *Server) annotateWithFlow(waitID, sessionID string) *flow.Flow {
	if s.flows == nil {
		return nil
	}
	f, err := s.flows.RunningForSession(sessionID)
	if err != nil {
		log.Printf("waits: flow of session %s: %v", sessionID, err)
		return nil
	}
	if f != nil {
		s.waits.Annotate(waitID, f.ID, f.Title)
	}
	return f
}

// GET /api/waits
func (s *Server) handleListWaits(w http.ResponseWriter, r *http.Request) {
	json200(w, map[string]any{"waits": s.openWaits()})
}

// POST /api/waits/questions registers an AskUserQuestion call. The hook holds it
// (hold: true) only when a dashboard is connected and questions.wait_seconds > 0.
func (s *Server) handleOpenQuestion(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, waitsBodyLimit)
	var in struct {
		SessionID  string           `json:"session_id"`
		AgentID    string           `json:"agent_id"`
		TerminalID string           `json:"terminal_id"`
		Questions  []waits.Question `json:"questions"`
	}
	if err := decodeBody(r, &in); err != nil {
		jsonErr(w, http.StatusBadRequest, "invalid body: "+err.Error())
		return
	}
	if in.SessionID == "" {
		jsonErr(w, http.StatusBadRequest, "session_id is required")
		return
	}
	waitSeconds := s.questionsWaitSeconds()
	hold := waitSeconds > 0 && s.clients() > 0
	wait, err := s.waits.OpenQuestion(in.SessionID, in.AgentID, in.TerminalID, in.Questions, hold)
	if err != nil {
		if errors.Is(err, waits.ErrInvalid) {
			jsonErr(w, http.StatusBadRequest, err.Error())
			return
		}
		log.Printf("waits: open question: %v", err)
		jsonErr(w, http.StatusInternalServerError, "open question failed")
		return
	}
	s.annotateWithFlow(wait.ID, in.SessionID)
	w.WriteHeader(http.StatusCreated)
	json200(w, map[string]any{"id": wait.ID, "hold": hold, "wait_seconds": waitSeconds})
}

// POST /api/waits/permissions registers a permission request; those are answered in the terminal.
func (s *Server) handleOpenPermission(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, waitsBodyLimit)
	var in struct {
		SessionID  string `json:"session_id"`
		AgentID    string `json:"agent_id"`
		TerminalID string `json:"terminal_id"`
		ToolName   string `json:"tool_name"`
		Detail     string `json:"detail"`  // the start of the command, shown on the card
		Command    string `json:"command"` // the full Bash command
		Cwd        string `json:"cwd"`     // where the command runs
	}
	if err := decodeBody(r, &in); err != nil {
		jsonErr(w, http.StatusBadRequest, "invalid body: "+err.Error())
		return
	}
	if in.SessionID == "" {
		jsonErr(w, http.StatusBadRequest, "session_id is required")
		return
	}
	if in.ToolName == "" {
		jsonErr(w, http.StatusBadRequest, "tool_name is required")
		return
	}
	wait := s.waits.OpenPermission(in.SessionID, in.AgentID, in.TerminalID, in.ToolName, in.Detail)
	f := s.annotateWithFlow(wait.ID, in.SessionID)
	if in.ToolName == "Bash" {
		if kinds := release.DetectAll(in.Command, hooks.BranchResolver(s.commandDir(in.Cwd)), s.deployCommands()); len(kinds) > 0 {
			var kind release.Kind
			if pending := pendingKinds(f, kinds); len(pending) > 0 {
				kind = pending[0]
			}
			s.waits.AnnotateRelease(wait.ID, kind, kinds)
		}
	}
	w.WriteHeader(http.StatusCreated)
	json200(w, map[string]any{"id": wait.ID})
}

// commandDir is where a permission request's command runs, for judging its branches: the
// session's cwd when it is an absolute path at or inside the project root (a coordinator's
// worktree under .stratus/worktrees), else the project root. The server reads git files
// there, so it takes no other path from the request.
func (s *Server) commandDir(cwd string) string {
	if !filepath.IsAbs(cwd) {
		return s.projectRoot
	}
	rel, err := filepath.Rel(s.projectRoot, cwd)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return s.projectRoot
	}
	return filepath.Clean(cwd)
}

// GET /api/waits/{id}/await blocks while the dashboard may answer: up to
// questions.wait_seconds (a release command: release.HoldTimeout), and until no
// dashboard has been connected for awaitClientMisses checks in a row.
func (s *Server) handleAwaitWait(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	timeout := time.Duration(s.questionsWaitSeconds()) * time.Second
	if wait, ok := s.waits.Get(id); ok && wait.Kind == waits.KindRelease {
		timeout = release.HoldTimeout
	}
	every := awaitClientCheck
	if s.awaitCheck > 0 {
		every = s.awaitCheck
	}

	stop := make(chan struct{})
	defer close(stop)
	go func() {
		tick := time.NewTicker(every)
		defer tick.Stop()
		misses := 0
		for {
			select {
			case <-stop:
				return
			case <-tick.C:
				if s.clients() > 0 {
					misses = 0
					continue
				}
				if misses++; misses >= awaitClientMisses {
					// ErrNotFound only means the wait ended meanwhile.
					_ = s.waits.Release(id)
					return
				}
			}
		}
	}()

	res, err := s.waits.Await(r.Context(), id, timeout)
	switch {
	case err == nil:
		json200(w, res)
	case errors.Is(err, waits.ErrNotFound):
		jsonErr(w, http.StatusNotFound, "wait not found")
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		// The hook went away; nobody reads a response.
	default:
		log.Printf("waits: await %s: %v", id, err)
		jsonErr(w, http.StatusInternalServerError, "await failed")
	}
}

// POST /api/waits/{id}/answer
func (s *Server) handleAnswerWait(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, waitsBodyLimit)
	var in struct {
		Answers map[string]string `json:"answers"`
	}
	if err := decodeBody(r, &in); err != nil {
		jsonErr(w, http.StatusBadRequest, "invalid body: "+err.Error())
		return
	}
	err := s.waits.Answer(r.PathValue("id"), in.Answers)
	switch {
	case err == nil:
		json200(w, map[string]bool{"ok": true})
	case errors.Is(err, waits.ErrNotFound):
		jsonErr(w, http.StatusNotFound, "wait not found")
	case errors.Is(err, waits.ErrNotHeld):
		jsonErr(w, http.StatusConflict, "wait is not held; it is shown in the terminal")
	case errors.Is(err, waits.ErrInvalid):
		jsonErr(w, http.StatusBadRequest, err.Error())
	default:
		log.Printf("waits: answer %s: %v", r.PathValue("id"), err)
		jsonErr(w, http.StatusInternalServerError, "answer failed")
	}
}

// POST /api/waits/{id}/release hands a held question to the terminal.
func (s *Server) handleReleaseWait(w http.ResponseWriter, r *http.Request) {
	err := s.waits.Release(r.PathValue("id"))
	switch {
	case err == nil:
		json200(w, map[string]bool{"ok": true})
	case errors.Is(err, waits.ErrNotFound):
		jsonErr(w, http.StatusNotFound, "wait not found")
	default:
		log.Printf("waits: release %s: %v", r.PathValue("id"), err)
		jsonErr(w, http.StatusInternalServerError, "release failed")
	}
}

// POST /api/waits/{id}/decide answers a held release command: once, flow (also lets the
// flow's release commands of the same kind through until it ends) or deny. The wait is
// decided before the flow is granted, so a refused decision grants nothing.
func (s *Server) handleDecideWait(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, waitsBodyLimit)
	var in struct {
		Decision string `json:"decision"`
	}
	if err := decodeBody(r, &in); err != nil {
		jsonErr(w, http.StatusBadRequest, "invalid body: "+err.Error())
		return
	}
	id := r.PathValue("id")
	var flowID string
	var kind release.Kind
	if in.Decision == "flow" {
		wait, ok := s.waits.Get(id)
		if ok && wait.Kind == waits.KindRelease && wait.FlowID == "" {
			jsonErr(w, http.StatusConflict, "the wait belongs to no flow; decide once or deny")
			return
		}
		flowID, kind = wait.FlowID, release.Kind(wait.ReleaseKind)
	}
	err := s.waits.Decide(id, in.Decision)
	switch {
	case err == nil:
	case errors.Is(err, waits.ErrNotFound):
		jsonErr(w, http.StatusNotFound, "wait not found")
		return
	case errors.Is(err, waits.ErrNotHeld):
		jsonErr(w, http.StatusConflict, "wait is not held")
		return
	case errors.Is(err, waits.ErrInvalid):
		jsonErr(w, http.StatusBadRequest, err.Error())
		return
	default:
		log.Printf("waits: decide %s: %v", id, err)
		jsonErr(w, http.StatusInternalServerError, "decide failed")
		return
	}
	if in.Decision == "flow" {
		if _, err := s.flows.GrantRelease(flowID, kind); err != nil {
			if !errors.Is(err, flow.ErrConflict) && !errors.Is(err, flow.ErrNotFound) {
				log.Printf("waits: decide %s: %v", id, err)
				jsonErr(w, http.StatusInternalServerError, "the command is allowed once; saving the flow grant failed")
				return
			}
			jsonErr(w, http.StatusConflict, "the command is allowed once; the flow grant was not saved because the flow is no longer running")
			return
		}
	}
	json200(w, map[string]bool{"ok": true})
}
