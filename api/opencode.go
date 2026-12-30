package api

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
)

// FindOpenCode locates the opencode binary: on PATH, else in ~/.opencode/bin, else in
// ~/.local/bin. It only looks for the file and never runs it.
func FindOpenCode() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		home = ""
	}
	return findOpenCode(exec.LookPath, home)
}

func findOpenCode(lookPath func(string) (string, error), home string) (string, error) {
	if path, err := lookPath("opencode"); err == nil {
		return path, nil
	}
	if home != "" { // without one the folders below would be relative
		for _, dir := range []string{".opencode", ".local"} {
			local := filepath.Join(home, dir, "bin", "opencode")
			if st, err := os.Stat(local); err == nil && st.Mode().IsRegular() && st.Mode().Perm()&0o111 != 0 {
				return local, nil
			}
		}
	}
	return "", errors.New("opencode is neither on PATH nor in ~/.opencode/bin or ~/.local/bin")
}
