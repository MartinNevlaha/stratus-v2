package codex

import (
	"path/filepath"
	"strings"
)

func ProjectPath(root, path string) (string, bool) {
	if root == "" {
		if filepath.IsAbs(path) {
			return "", false
		}
		return filepath.ToSlash(filepath.Clean(path)), path != ".." && !strings.HasPrefix(filepath.Clean(path), "../")
	}
	root, e := filepath.Abs(root)
	if e != nil {
		return "", false
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(root, path)
	}
	rel, e := filepath.Rel(root, path)
	if e != nil || rel == ".." || strings.HasPrefix(rel, "../") {
		return "", false
	}
	return filepath.ToSlash(rel), true
}
