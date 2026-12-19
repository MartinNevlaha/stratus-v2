// Package lifecycle starts the servers of every project when the window
// starts, and stops them, terminals included, when the user quits.
package lifecycle

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/MartinNevlaha/stratus-v2/cmd/stratus-app/internal/watch"
)

// Ensurer starts root's server unless it runs (servers.Manager).
type Ensurer interface {
	Ensure(ctx context.Context, root string) (int, error)
}

// Marker shows a project as starting and its error (watch.Watcher).
type Marker interface {
	SetStarting(root string, on bool)
	SetError(root, msg string)
}

// Stopper stops root's server with its terminals (servers.Manager).
type Stopper interface {
	Stop(ctx context.Context, root string) error
}

// StartAll ensures every root's server at once and returns when all are done;
// each root is marked starting while its Ensure runs, then its error is set
// (empty on success), as opening a project does.
func StartAll(ctx context.Context, roots []string, e Ensurer, m Marker) {
	var wg sync.WaitGroup
	for _, root := range roots {
		wg.Go(func() {
			m.SetStarting(root, true)
			_, err := e.Ensure(ctx, root)
			m.SetStarting(root, false)
			msg := ""
			if err != nil {
				msg = err.Error()
			}
			m.SetError(root, msg)
		})
	}
	wg.Wait()
}

// QuitQuestion returns the question to ask before quitting and true when a
// project has sessions that work or wait (Working+Waiting > 0).
func QuitQuestion(states []watch.ProjectState) (string, bool) {
	var busy []string
	for _, st := range states {
		if n := st.Working + st.Waiting; n > 0 {
			busy = append(busy, fmt.Sprintf("%s (%d)", st.Name, n))
		}
	}
	if len(busy) == 0 {
		return "", false
	}
	return "Pracujú relácie: " + strings.Join(busy, ", ") + ". Ukončiť a vypnúť ich?", true
}

// StopAll stops every root's server at once and joins their errors.
func StopAll(ctx context.Context, roots []string, s Stopper) error {
	var (
		wg   sync.WaitGroup
		mu   sync.Mutex
		errs []error
	)
	for _, root := range roots {
		wg.Go(func() {
			if err := s.Stop(ctx, root); err != nil {
				mu.Lock()
				errs = append(errs, err)
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	return errors.Join(errs...)
}
