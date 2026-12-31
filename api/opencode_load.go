package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/url"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/MartinNevlaha/stratus-v2/db"
)

// OpenCode unloads a project without activity, by default after an hour, and the Stratus plugin
// with it: the sessions stay, but nobody waits for their messages. So a message to a session
// that does not listen makes OpenCode load the project again.

const (
	openCodeListenLimit = 6 * time.Second
	listenPollInterval  = 50 * time.Millisecond

	notListeningNote = " is not listening: OpenCode is not running there or did not load the Stratus plugin; the message waits in the inbox until the user writes in that session"
)

// silentOpenCode gets the OpenCode sessions among the recipients of a message to listen and
// returns the handles of those that do not. It returns once all listen, or after listenLimit.
func (s *Server) silentOpenCode(ctx context.Context, keys []string) []string {
	limit := s.listenLimit
	if limit == 0 {
		limit = openCodeListenLimit
	}
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	var (
		wg     sync.WaitGroup
		mu     sync.Mutex
		silent []string
	)
	for _, key := range keys {
		if !strings.HasPrefix(key, db.OpenCodeKeyPrefix) || s.wake.listening(key) {
			continue
		}
		p, err := s.db.GetPeerBySession(key)
		if err != nil || p.EndedAt != nil {
			continue
		}
		wg.Go(func() {
			// A waking wait of a peer idle for too long ends at once (see claimWake).
			if p.Active && s.awaitOpenCode(ctx, key) {
				return
			}
			mu.Lock()
			defer mu.Unlock()
			silent = append(silent, p.Handle)
		})
	}
	wg.Wait()
	slices.Sort(silent)
	return silent
}

// awaitOpenCode loads the project of a session and waits until the session listens.
func (s *Server) awaitOpenCode(ctx context.Context, key string) bool {
	if s.loadOpenCode == nil {
		return false
	}
	if err := s.loadOpenCode(ctx, strings.TrimPrefix(key, db.OpenCodeKeyPrefix)); err != nil {
		log.Printf("comms: load %s: %v", key, err)
		return s.wake.listening(key)
	}
	tick := time.NewTicker(listenPollInterval)
	defer tick.Stop()
	for !s.wake.listening(key) {
		select {
		case <-ctx.Done():
			return false
		case <-tick.C:
		}
	}
	return true
}

// loadOpenCodeSession asks the background service of OpenCode to load the folder the session is
// in now; it may have moved since it registered. It never starts the service: that would run
// without the environment of the user's shell, where the keys of the models may be.
func loadOpenCodeSession(ctx context.Context, sessionID string) error {
	bin, err := FindOpenCode()
	if err != nil {
		return err
	}
	run := func(args ...string) ([]byte, error) {
		cmd := exec.CommandContext(ctx, bin, args...)
		cmd.WaitDelay = time.Second
		out, err := cmd.Output()
		if err != nil {
			return nil, fmt.Errorf("opencode %s: %w", strings.Join(args, " "), err)
		}
		return out, nil
	}
	status, err := run("service", "status") // the URL of the service, or "stopped"
	if err != nil {
		return err
	}
	if !strings.HasPrefix(string(status), "http") {
		return errors.New("the background service of OpenCode is not running")
	}
	raw, err := run("api", "get", "/api/session/"+url.PathEscape(sessionID))
	if err != nil {
		return err
	}
	var session struct {
		Data struct {
			Location struct {
				Directory string `json:"directory"`
			} `json:"location"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &session); err != nil {
		return fmt.Errorf("read the OpenCode session: %w", err)
	}
	if session.Data.Location.Directory == "" {
		return errors.New("the OpenCode session names no folder")
	}
	_, err = run("api", "get", "/api/location?"+url.Values{"location[directory]": {session.Data.Location.Directory}}.Encode())
	return err
}
