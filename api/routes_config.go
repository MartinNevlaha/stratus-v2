package api

import (
	"net/http"
	"path/filepath"
	"strings"

	"github.com/MartinNevlaha/stratus-v2/config"
)

// GET /api/config/language — returns the current UI language setting.
func (s *Server) handleGetLanguage(w http.ResponseWriter, r *http.Request) {
	json200(w, map[string]string{"language": s.cfg.Language})
}

// PUT /api/config/language — updates the UI language setting.
// Body: {"language":"sk"} — only "en" and "sk" are accepted.
func (s *Server) handlePutLanguage(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Language string `json:"language"`
	}
	if err := decodeBody(r, &body); err != nil {
		jsonErr(w, http.StatusBadRequest, "invalid language")
		return
	}

	if !config.ValidLanguage(body.Language) {
		jsonErr(w, http.StatusBadRequest, "invalid language")
		return
	}

	prev := s.cfg.Language
	s.cfg.Language = body.Language
	if err := s.cfg.Save(filepath.Join(s.projectRoot, ".stratus.json")); err != nil {
		s.cfg.Language = prev
		jsonErr(w, http.StatusInternalServerError, "save config: "+err.Error())
		return
	}

	json200(w, map[string]string{"language": s.cfg.Language})
}

// GET /api/config/questions — returns how long a question is held for the dashboard.
func (s *Server) handleGetQuestionsConfig(w http.ResponseWriter, r *http.Request) {
	json200(w, config.QuestionsConfig{WaitSeconds: s.questionsWaitSeconds()})
}

// PUT /api/config/questions — updates how long a question is held for the dashboard.
// Body: {"wait_seconds":60} — 0..600, 0 never holds.
func (s *Server) handlePutQuestionsConfig(w http.ResponseWriter, r *http.Request) {
	var in struct {
		WaitSeconds *int `json:"wait_seconds"` // a pointer tells a missing or null value from 0
	}
	if err := decodeBody(r, &in); err != nil {
		jsonErr(w, http.StatusBadRequest, "invalid body: "+err.Error())
		return
	}
	if in.WaitSeconds == nil {
		jsonErr(w, http.StatusBadRequest, "wait_seconds is required")
		return
	}
	body := config.QuestionsConfig{WaitSeconds: *in.WaitSeconds}
	if err := config.ValidateQuestionsConfig(body); err != nil {
		jsonErr(w, http.StatusBadRequest, err.Error())
		return
	}

	err := config.WithWriteLock(func() error {
		prev := s.cfg.Questions
		s.cfg.Questions = body
		if err := s.cfg.SaveLocked(filepath.Join(s.projectRoot, ".stratus.json")); err != nil {
			s.cfg.Questions = prev
			return err
		}
		return nil
	})
	if err != nil {
		jsonErr(w, http.StatusInternalServerError, "save config: "+err.Error())
		return
	}

	json200(w, body)
}

// GET /api/config/worktree — returns the commands that set up a flow's worktree.
func (s *Server) handleGetWorktreeConfig(w http.ResponseWriter, r *http.Request) {
	out := config.WorktreeConfig{SetupCommands: []string{}}
	_ = config.WithWriteLock(func() error { // read while no config save is running
		out.SetupCommands = append(out.SetupCommands, s.cfg.Worktree.SetupCommands...)
		return nil
	})
	json200(w, out)
}

// PUT /api/config/worktree — replaces the commands that set up a flow's worktree.
// Body: {"setup_commands":["npm ci"]} — at most 10, each 1-300 characters, one line.
func (s *Server) handlePutWorktreeConfig(w http.ResponseWriter, r *http.Request) {
	var in struct {
		SetupCommands *[]string `json:"setup_commands"` // a pointer tells a missing or null value from []
	}
	if err := decodeBody(r, &in); err != nil {
		jsonErr(w, http.StatusBadRequest, "invalid body: "+err.Error())
		return
	}
	if in.SetupCommands == nil {
		jsonErr(w, http.StatusBadRequest, "setup_commands is required")
		return
	}
	body := config.WorktreeConfig{SetupCommands: *in.SetupCommands}
	if err := config.ValidateWorktreeConfig(body); err != nil {
		jsonErr(w, http.StatusBadRequest, err.Error())
		return
	}

	err := config.WithWriteLock(func() error {
		prev := s.cfg.Worktree
		s.cfg.Worktree = body
		if err := s.cfg.SaveLocked(filepath.Join(s.projectRoot, ".stratus.json")); err != nil {
			s.cfg.Worktree = prev
			return err
		}
		return nil
	})
	if err != nil {
		jsonErr(w, http.StatusInternalServerError, "save config: "+err.Error())
		return
	}

	json200(w, body)
}

// GET /api/config/verify — returns the command run when a flow's plan tasks are all done.
func (s *Server) handleGetVerifyConfig(w http.ResponseWriter, r *http.Request) {
	var out config.VerifyConfig
	_ = config.WithWriteLock(func() error { // read while no config save is running
		out = s.cfg.Verify
		return nil
	})
	json200(w, out)
}

// PUT /api/config/verify — replaces the verify command.
// Body: {"command":"go test ./...","timeout_seconds":300} — command one line, at most 300
// characters, empty switches it off; timeout_seconds 0 (default 300) or 10-1800.
func (s *Server) handlePutVerifyConfig(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Command        *string `json:"command"` // a pointer tells a missing or null value from ""
		TimeoutSeconds int     `json:"timeout_seconds"`
	}
	if err := decodeBody(r, &in); err != nil {
		jsonErr(w, http.StatusBadRequest, "invalid body: "+err.Error())
		return
	}
	if in.Command == nil {
		jsonErr(w, http.StatusBadRequest, "command is required (\"\" switches the verification off)")
		return
	}
	body := config.VerifyConfig{Command: strings.TrimSpace(*in.Command), TimeoutSeconds: in.TimeoutSeconds}
	if err := config.ValidateVerifyConfig(body); err != nil {
		jsonErr(w, http.StatusBadRequest, err.Error())
		return
	}

	err := config.WithWriteLock(func() error {
		prev := s.cfg.Verify
		s.cfg.Verify = body
		if err := s.cfg.SaveLocked(filepath.Join(s.projectRoot, ".stratus.json")); err != nil {
			s.cfg.Verify = prev
			return err
		}
		return nil
	})
	if err != nil {
		jsonErr(w, http.StatusInternalServerError, "save config: "+err.Error())
		return
	}

	json200(w, body)
}
