// Package projects keeps the list of Stratus projects the window shows: the
// user's own list (persisted) and the projects that Stratus servers have run in.
package projects

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"sync"
)

// ErrNotStratusProject is returned by Add when the folder has no .stratus.json.
var ErrNotStratusProject = errors.New("no .stratus.json in the folder")

// Project is one Stratus project.
type Project struct {
	Root string `json:"root"`
	Name string `json:"name"` // filepath.Base(Root)
}

func newProject(root string) Project {
	return Project{Root: root, Name: filepath.Base(root)}
}

// registryFile is the on-disk format.
type registryFile struct {
	Projects []struct {
		Root string `json:"root"`
	} `json:"projects"`
	LastOpen string `json:"last_open"`
}

// Registry is the persisted list of projects. It is safe for concurrent use.
type Registry struct {
	path     string
	mu       sync.Mutex
	roots    []string
	lastOpen string
}

// Load reads the registry at path. A missing file yields an empty registry; so does one that
// cannot be parsed, after it is moved to path+".corrupt" (".corrupt.1", ... when taken).
func Load(path string) (*Registry, error) {
	r := &Registry{path: path}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return r, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read project registry %s: %w", path, err)
	}
	var f registryFile
	if err := json.Unmarshal(data, &f); err != nil {
		// A registry that cannot be read must not keep the window from opening: it is kept
		// beside as .corrupt for a manual repair, and the window starts with no projects.
		aside := freeName(path + ".corrupt")
		if rerr := os.Rename(path, aside); rerr != nil {
			return nil, fmt.Errorf("parse project registry %s: %w (moving it aside: %v)", path, err, rerr)
		}
		log.Printf("project registry %s could not be read (%v); moved to %s, starting with no projects", path, err, aside)
		return r, nil
	}
	for _, p := range f.Projects {
		if p.Root != "" && !r.has(p.Root) {
			r.roots = append(r.roots, p.Root)
		}
	}
	r.lastOpen = f.LastOpen
	return r, nil
}

// freeName returns name, or name.1, name.2, ... the first that is not there (or cannot be
// checked: the rename then reports why).
func freeName(name string) string {
	candidate := name
	for n := 1; ; n++ {
		if _, err := os.Lstat(candidate); err != nil {
			return candidate
		}
		candidate = fmt.Sprintf("%s.%d", name, n)
	}
}

// List returns the projects in the order they were added.
func (r *Registry) List() []Project {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]Project, 0, len(r.roots))
	for _, root := range r.roots {
		out = append(out, newProject(root))
	}
	return out
}

// Add registers the project in dir. A known root is returned unchanged.
func (r *Registry) Add(dir string) (Project, error) {
	root, err := resolveStratusRoot(dir)
	if err != nil {
		return Project{}, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.has(root) {
		return newProject(root), nil
	}
	r.roots = append(r.roots, root)
	if err := r.save(); err != nil {
		r.roots = r.roots[:len(r.roots)-1]
		return Project{}, err
	}
	return newProject(root), nil
}

// Remove unregisters root and clears last_open when it was root. Removing an
// unknown root is a no-op.
func (r *Registry) Remove(root string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.has(root) {
		return nil
	}
	prevRoots, prevLast := r.roots, r.lastOpen
	r.roots = make([]string, 0, len(prevRoots)-1)
	for _, existing := range prevRoots {
		if existing != root {
			r.roots = append(r.roots, existing)
		}
	}
	if r.lastOpen == root {
		r.lastOpen = ""
	}
	if err := r.save(); err != nil {
		r.roots, r.lastOpen = prevRoots, prevLast
		return err
	}
	return nil
}

// Has reports whether root is registered.
func (r *Registry) Has(root string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.has(root)
}

// LastOpen returns the project that was open last, or "".
func (r *Registry) LastOpen() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.lastOpen
}

// SetLastOpen records root as the project that was open last.
func (r *Registry) SetLastOpen(root string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	prev := r.lastOpen
	r.lastOpen = root
	if err := r.save(); err != nil {
		r.lastOpen = prev
		return err
	}
	return nil
}

// has must be called with the mutex held (or before the registry is shared).
func (r *Registry) has(root string) bool {
	for _, existing := range r.roots {
		if existing == root {
			return true
		}
	}
	return false
}

// save writes the registry to a temp file and renames it into place. The
// mutex must be held.
func (r *Registry) save() error {
	var f registryFile
	for _, root := range r.roots {
		f.Projects = append(f.Projects, struct {
			Root string `json:"root"`
		}{Root: root})
	}
	f.LastOpen = r.lastOpen
	data, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return fmt.Errorf("encode project registry: %w", err)
	}

	dir := filepath.Dir(r.path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create registry dir %s: %w", dir, err)
	}
	tmp, err := os.CreateTemp(dir, ".projects-*.tmp")
	if err != nil {
		return fmt.Errorf("create temp registry file in %s: %w", dir, err)
	}
	tmpName := tmp.Name()
	cleanup := func() { _ = os.Remove(tmpName) }
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		cleanup()
		return fmt.Errorf("chmod temp registry file: %w", err)
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		cleanup()
		return fmt.Errorf("write temp registry file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		cleanup()
		return fmt.Errorf("close temp registry file: %w", err)
	}
	if err := os.Rename(tmpName, r.path); err != nil {
		cleanup()
		return fmt.Errorf("replace project registry %s: %w", r.path, err)
	}
	return nil
}

// normalize makes dir absolute and resolves symlinks.
func normalize(dir string) (string, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", fmt.Errorf("absolute path of %s: %w", dir, err)
	}
	resolved, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", fmt.Errorf("resolve %s: %w", abs, err)
	}
	return resolved, nil
}

func hasStratusJSON(root string) bool {
	fi, err := os.Stat(filepath.Join(root, ".stratus.json"))
	return err == nil && fi.Mode().IsRegular()
}

// resolveStratusRoot normalizes dir and requires a .stratus.json in it.
func resolveStratusRoot(dir string) (string, error) {
	root, err := normalize(dir)
	if err != nil {
		return "", err
	}
	if !hasStratusJSON(root) {
		return "", fmt.Errorf("%s: %w", root, ErrNotStratusProject)
	}
	return root, nil
}

// Known lists the projects that Stratus servers have run in, read from
// <dataDir>/*/project_info.json. Roots that no longer exist or have no
// .stratus.json, roots in exclude, and unreadable or malformed info files are
// skipped; the result is deduplicated and sorted by name. A missing data
// directory means no known projects.
func Known(dataDir string, exclude []string) ([]Project, error) {
	entries, err := os.ReadDir(dataDir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read data dir %s: %w", dataDir, err)
	}
	skip := make(map[string]bool, len(exclude))
	for _, root := range exclude {
		skip[root] = true
	}
	var out []Project
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dataDir, e.Name(), "project_info.json"))
		if err != nil {
			continue
		}
		var info struct {
			ProjectRoot string `json:"project_root"`
		}
		if err := json.Unmarshal(data, &info); err != nil || info.ProjectRoot == "" {
			continue
		}
		root, err := resolveStratusRoot(info.ProjectRoot)
		if err != nil || skip[root] {
			continue
		}
		skip[root] = true // dedupe
		out = append(out, newProject(root))
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Name != out[j].Name {
			return out[i].Name < out[j].Name
		}
		return out[i].Root < out[j].Root
	})
	return out, nil
}

// DefaultDataDir returns where Stratus servers keep per-project data:
// STRATUS_DATA_DIR, else <home>/.stratus/data.
func DefaultDataDir(home string, getenv func(string) string) string {
	if dir := getenv("STRATUS_DATA_DIR"); dir != "" {
		return dir
	}
	return filepath.Join(home, ".stratus", "data")
}
