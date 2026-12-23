// Package folder opens a folder in the user's default file manager.
package folder

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"strings"
	"time"
)

// failGrace is how long Open waits for xdg-open to report a failure.
const failGrace = 3 * time.Second

// Open shows path in the default file manager. The errors for a missing
// folder are shown to the user as they are.
func Open(path string) error {
	return open("xdg-open", path, failGrace)
}

// open runs bin with path. On some desktops xdg-open stays in the foreground
// as long as the file manager runs, so an opener still running after grace
// counts as a success and is left alone, never killed.
func open(bin, path string, grace time.Duration) error {
	info, err := os.Stat(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return fmt.Errorf("Priečinok %s neexistuje.", path)
	case err != nil:
		return fmt.Errorf("open the folder: %w", err)
	case !info.IsDir():
		return fmt.Errorf("%s nie je priečinok.", path)
	}

	// A file, not a buffer: with a buffer Wait would also wait for every
	// child that inherited stderr.
	stderr, err := os.CreateTemp("", "stratus-app-open-*")
	if err != nil {
		return fmt.Errorf("open the folder: %w", err)
	}
	cleanup := func() {
		stderr.Close()
		os.Remove(stderr.Name())
	}
	cmd := exec.Command(bin, path)
	cmd.Stderr = stderr
	if err := cmd.Start(); err != nil {
		cleanup()
		return fmt.Errorf("start %s: %w", bin, err)
	}

	done := make(chan error, 1)
	go func() {
		defer cleanup()
		err := cmd.Wait()
		if err != nil {
			if out, readErr := os.ReadFile(stderr.Name()); readErr == nil && len(out) > 0 {
				err = fmt.Errorf("%w: %s", err, strings.TrimSpace(string(out)))
			}
		}
		done <- err
	}()
	select {
	case err := <-done:
		if err != nil {
			return fmt.Errorf("%s: %w", bin, err)
		}
	case <-time.After(grace):
	}
	return nil
}
