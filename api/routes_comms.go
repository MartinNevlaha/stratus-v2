package api

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/MartinNevlaha/stratus-v2/db"
	"github.com/MartinNevlaha/stratus-v2/hooks"
)

// Comms: messages between Claude Code, Codex and OpenCode sessions.

const (
	defaultWaitSeconds = 50
	maxWaitSeconds     = 600
	waitPollInterval   = time.Second
	waitBodyLimit      = 64 << 10 // the inbox wait takes no input; clients send at most "{}"
)

// commsError maps comms sentinel errors to HTTP statuses. Recipient errors list the
// active handles so the calling agent can correct its address.
func (s *Server) commsError(w http.ResponseWriter, op string, err error, caller ...string) {
	switch {
	case errors.Is(err, db.ErrUnknownRecipient), errors.Is(err, db.ErrNoRecipients):
		handles := []string{}
		var peers []db.Peer
		var perr error
		if len(caller) > 0 && caller[0] != db.UserKey {
			peers, perr = s.db.ListPeersForSession(caller[0], true)
		} else if len(caller) > 0 {
			peers, perr = s.db.ListPeers(true)
		}
		if perr == nil {
			for _, p := range peers {
				handles = append(handles, p.Handle+" ("+p.Runtime+")")
			}
		}
		// The MCP proxy keeps only "error", so the active handles go into the text too.
		msg := err.Error() + "; active peers: none"
		if len(handles) > 0 {
			msg = err.Error() + "; active peers: " + strings.Join(handles, ", ")
		}
		jsonErrCode(w, http.StatusNotFound, "UNKNOWN_RECIPIENT", msg, map[string]any{
			"active_peers": handles,
			"hint":         "address a handle, a runtime (claude-code, codex, opencode), '*' or 'user'",
		})
	case errors.Is(err, db.ErrPeerNotFound):
		jsonErr(w, http.StatusNotFound, err.Error())
	case errors.Is(err, db.ErrProjectScope):
		jsonErr(w, http.StatusForbidden, err.Error())
	case errors.Is(err, db.ErrHandleTaken):
		jsonErr(w, http.StatusConflict, err.Error())
	case errors.Is(err, db.ErrInvalidHandle), errors.Is(err, db.ErrInvalidKind), errors.Is(err, db.ErrEmptyBody),
		errors.Is(err, db.ErrTooLong), errors.Is(err, db.ErrInvalidProjectRoot):
		jsonErr(w, http.StatusBadRequest, err.Error())
	default:
		log.Printf("comms %s: %v", op, err)
		jsonErr(w, http.StatusInternalServerError, op+" failed")
	}
}

func (s *Server) handleRegisterPeer(w http.ResponseWriter, r *http.Request) {
	var body struct {
		SessionKey  string `json:"session_key"`
		Runtime     string `json:"runtime"`
		Project     string `json:"project"`
		ProjectRoot string `json:"project_root"`
		// UserPrompt says the registration comes with a prompt of the user; without it, the
		// session only moved to another folder.
		UserPrompt bool `json:"user_prompt"`
	}
	if err := decodeBody(r, &body); err != nil {
		jsonErr(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	if strings.TrimSpace(body.SessionKey) == "" || body.SessionKey == db.UserKey {
		jsonErr(w, http.StatusBadRequest, "session_key is required")
		return
	}
	if body.Runtime != "" && db.NormalizeRuntime(body.Runtime) == "" {
		jsonErr(w, http.StatusBadRequest, "runtime must be claude-code, codex or opencode")
		return
	}
	var p *db.Peer
	var err error
	if body.ProjectRoot != "" {
		p, err = s.db.UpsertPeerInProject(body.SessionKey, body.Runtime, body.Project, body.ProjectRoot)
	} else {
		p, err = s.db.UpsertPeer(body.SessionKey, body.Runtime, body.Project)
	}
	if err != nil {
		s.commsError(w, "register peer", err)
		return
	}
	s.hub.BroadcastJSON("peer_updated", p)
	if body.UserPrompt {
		s.noteUserPrompt()
	}
	intro, err := s.commsIntro(p)
	if err != nil {
		s.commsError(w, "register peer", err)
		return
	}
	json200(w, struct {
		*db.Peer
		Intro string `json:"intro"`
	}{p, intro})
}

// commsIntro is the text that tells a session who it is and who else of its project is online.
func (s *Server) commsIntro(self *db.Peer) (string, error) {
	peers, err := s.db.ListPeersForSession(self.SessionKey, true)
	if err != nil {
		return "", fmt.Errorf("list peers: %w", err)
	}
	others := make([]hooks.PeerInfo, len(peers))
	for i, p := range peers {
		others[i] = hooks.PeerInfo{SessionKey: p.SessionKey, Runtime: p.Runtime, Handle: p.Handle, Active: p.Active}
	}
	return hooks.CommsIntro(&hooks.PeerInfo{SessionKey: self.SessionKey, Runtime: self.Runtime, Handle: self.Handle},
		others, strings.TrimPrefix(self.SessionKey, self.Runtime+":")), nil
}

func (s *Server) handleListPeers(w http.ResponseWriter, r *http.Request) {
	var peers []db.Peer
	var err error
	if key := r.URL.Query().Get("session_id"); key != "" {
		peers, err = s.db.ListPeersForSession(key, r.URL.Query().Get("active") == "1")
	} else {
		peers, err = s.db.ListPeers(r.URL.Query().Get("active") == "1")
	}
	if err != nil {
		s.commsError(w, "list peers", err)
		return
	}
	json200(w, map[string]any{"peers": peers, "auto_paused": s.wake.paused()})
}

func (s *Server) handleEndPeer(w http.ResponseWriter, r *http.Request) {
	key := r.PathValue("key")
	if err := s.db.EndPeer(key); err != nil {
		s.commsError(w, "end peer", err)
		return
	}
	if p, err := s.db.GetPeer(key); err == nil {
		s.hub.BroadcastJSON("peer_updated", p)
	}
	json200(w, map[string]any{"ok": true})
}

func (s *Server) handleRenamePeer(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Handle string `json:"handle"`
	}
	if err := decodeBody(r, &body); err != nil {
		jsonErr(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	p, err := s.db.RenamePeer(r.PathValue("key"), body.Handle)
	if err != nil {
		s.commsError(w, "rename peer", err)
		return
	}
	s.hub.BroadcastJSON("peer_updated", p)
	json200(w, p)
}

func (s *Server) handleSendMessage(w http.ResponseWriter, r *http.Request) {
	var body struct {
		From string `json:"from"`
		To   string `json:"to"`
		Kind string `json:"kind"`
		Body string `json:"body"`
	}
	if err := decodeBody(r, &body); err != nil {
		jsonErr(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	if strings.TrimSpace(body.From) == "" || strings.TrimSpace(body.To) == "" {
		jsonErr(w, http.StatusBadRequest, "from and to are required")
		return
	}
	m, recipients, err := s.db.SendMessage(body.From, body.To, body.Kind, body.Body)
	if err != nil {
		s.commsError(w, "send message", err, body.From)
		return
	}
	s.hub.BroadcastJSON("message_sent", m)
	if body.From == db.UserKey {
		s.noteUserPrompt()
	}
	out := map[string]any{"message": m, "recipients": len(recipients)}
	ended := false
	if len(recipients) == 1 {
		if p, err := s.db.GetPeer(recipients[0]); err == nil && p.EndedAt != nil {
			ended = true
			out["note"] = "recipient session " + p.Handle + " has ended; the message waits in its inbox in case the session resumes"
		}
	}
	if !ended && len(recipients) > 0 {
		var notes []string
		if s.wake.paused() {
			notes = append(notes, pausedNote)
		}
		// Not bound to the request: a sender that gives up must not leave the session unloaded.
		if silent := s.silentOpenCode(context.WithoutCancel(r.Context()), m.ID, recipients); len(silent) > 0 {
			out["not_listening"] = silent
			notes = append(notes, strings.Join(silent, ", ")+notListeningNote)
		}
		if len(notes) > 0 {
			out["note"] = strings.Join(notes, "; ")
		}
	}
	json200(w, out)
}

func (s *Server) handleListMessages(w http.ResponseWriter, r *http.Request) {
	var msgs []db.Message
	var err error
	if key := r.URL.Query().Get("session_id"); key != "" {
		msgs, err = s.db.ListMessagesForSession(key, queryInt(r, "limit", 200))
	} else {
		msgs, err = s.db.ListMessages(r.URL.Query().Get("peer"), queryInt(r, "limit", 200))
	}
	if err != nil {
		s.commsError(w, "list messages", err)
		return
	}
	json200(w, map[string]any{"messages": msgs})
}

// inboxFilter reads from/kind and rejects filters that could never match, so a typo
// does not make a wait block for its whole timeout.
func (s *Server) inboxFilter(w http.ResponseWriter, r *http.Request) (db.InboxFilter, bool) {
	f := db.InboxFilter{From: r.URL.Query().Get("from"), Kind: r.URL.Query().Get("kind")}
	if err := s.db.ValidateInboxFilter(f); err != nil {
		jsonErr(w, http.StatusBadRequest, err.Error())
		return f, false
	}
	return f, true
}

// handleClaimInbox returns and marks delivered the session's unread messages.
// register=1 (used by hooks) registers a missing or ended session first, and stops the
// session's waking wait: the session is at work.
func (s *Server) handleClaimInbox(w http.ResponseWriter, r *http.Request) {
	filter, ok := s.inboxFilter(w, r)
	if !ok {
		return
	}
	register := r.URL.Query().Get("register") == "1"
	if register {
		s.wake.cancel(r.PathValue("key"))
	}
	msgs, err := s.db.ClaimInbox(r.Context(), r.PathValue("key"), filter, queryInt(r, "limit", 50), register)
	if err != nil {
		s.commsError(w, "claim inbox", err)
		return
	}
	json200(w, map[string]any{"messages": msgs})
}

func (s *Server) pollEvery() time.Duration {
	if s.inboxPollEvery > 0 {
		return s.inboxPollEvery
	}
	return waitPollInterval
}

// handleWaitInbox long-polls the inbox: it returns as soon as a matching message
// arrives, or {timed_out: true} after timeout_s seconds. A client that disconnects
// stops the wait before anything more is claimed. wake=1 makes it a waking wait (wakeWait);
// without it, it is the session's own wait and goes before a waking one.
func (s *Server) handleWaitInbox(w http.ResponseWriter, r *http.Request) {
	// net/http notices that a client went away only once the body is read to its end.
	if _, err := io.Copy(io.Discard, http.MaxBytesReader(w, r.Body, waitBodyLimit)); err != nil {
		jsonErr(w, http.StatusBadRequest, "unreadable or too large request body")
		return
	}
	timeout := defaultWaitSeconds
	if v := r.URL.Query().Get("timeout_s"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > maxWaitSeconds {
			jsonErr(w, http.StatusBadRequest, "timeout_s must be an integer between 1 and 600")
			return
		}
		timeout = n
	}
	filter, ok := s.inboxFilter(w, r)
	if !ok {
		return
	}
	if r.URL.Query().Get("wake") == "1" {
		s.wakeWait(w, r, filter, time.Duration(timeout)*time.Second)
		return
	}
	key := r.PathValue("key")
	deadline := time.NewTimer(time.Duration(timeout) * time.Second)
	defer deadline.Stop()
	tick := time.NewTicker(s.pollEvery())
	defer tick.Stop()
	// After the ticker: a test changes the seam once it sees the wait.
	defer s.wake.enterPlain(key)()
	for {
		msgs, err := s.db.ClaimInbox(r.Context(), key, filter, 50, false)
		if r.Context().Err() != nil {
			return
		}
		if err != nil {
			s.commsError(w, "wait inbox", err)
			return
		}
		if len(msgs) > 0 {
			json200(w, map[string]any{"messages": msgs, "timed_out": false})
			return
		}
		select {
		case <-r.Context().Done():
			return
		case <-deadline.C:
			json200(w, map[string]any{"messages": []db.Message{}, "timed_out": true})
			return
		case <-tick.C:
		}
	}
}
