package projects

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// newProject creates a directory holding a .stratus.json and returns its
// symlink-resolved path.
func makeProject(t *testing.T, parent, name string) string {
	t.Helper()
	dir := filepath.Join(parent, name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".stratus.json"), []byte("{}"), 0o644); err != nil {
		t.Fatalf("write .stratus.json: %v", err)
	}
	resolved, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatalf("eval symlinks: %v", err)
	}
	return resolved
}

func TestLoad_MissingFileIsEmpty(t *testing.T) {
	reg, err := Load(filepath.Join(t.TempDir(), "sub", "projects.json"))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got := reg.List(); len(got) != 0 {
		t.Errorf("List = %v, want empty", got)
	}
	if got := reg.LastOpen(); got != "" {
		t.Errorf("LastOpen = %q, want empty", got)
	}
}

func TestLoad_CorruptFileIsMovedAsideAndEmpty(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "projects.json")
	if err := os.WriteFile(path, []byte(`{"projects": [`), 0o600); err != nil {
		t.Fatal(err)
	}
	reg, err := Load(path)
	if err != nil {
		t.Fatalf("Load of a corrupt file: %v, want an empty registry", err)
	}
	if got := reg.List(); len(got) != 0 {
		t.Errorf("List = %v, want empty", got)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the corrupt file is still at %s (%v)", path, err)
	}
	kept, err := os.ReadFile(path + ".corrupt")
	if err != nil || string(kept) != `{"projects": [` {
		t.Errorf("moved file = %q, %v; want the corrupt bytes kept", kept, err)
	}
	// A second corrupt file does not overwrite the first copy.
	if err := os.WriteFile(path, []byte(`second`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err != nil {
		t.Fatalf("Load of a second corrupt file: %v", err)
	}
	if first, _ := os.ReadFile(path + ".corrupt"); string(first) != `{"projects": [` {
		t.Errorf("first copy = %q, want it kept", first)
	}
	if second, _ := os.ReadFile(path + ".corrupt.1"); string(second) != `second` {
		t.Errorf("second copy = %q, want it in %s.corrupt.1", second, path)
	}
	if _, err := reg.Add(makeProject(t, dir, "shop")); err != nil {
		t.Fatalf("Add after a corrupt file: %v", err)
	}
	if again, err := Load(path); err != nil || len(again.List()) != 1 {
		t.Errorf("reload after Add = %v, %v; want one project", again, err)
	}
}

func TestAdd_RequiresStratusJSON(t *testing.T) {
	reg, err := Load(filepath.Join(t.TempDir(), "projects.json"))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	_, err = reg.Add(t.TempDir())
	if !errors.Is(err, ErrNotStratusProject) {
		t.Fatalf("Add error = %v, want ErrNotStratusProject", err)
	}
	if len(reg.List()) != 0 {
		t.Errorf("registry must stay empty after a failed Add")
	}
}

func TestAdd_ResolvesSymlinksAndDeduplicates(t *testing.T) {
	base := t.TempDir()
	root := makeProject(t, base, "alpha")
	link := filepath.Join(base, "link")
	if err := os.Symlink(root, link); err != nil {
		t.Fatalf("symlink: %v", err)
	}
	reg, err := Load(filepath.Join(base, "projects.json"))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	first, err := reg.Add(link)
	if err != nil {
		t.Fatalf("Add(link): %v", err)
	}
	if first.Root != root || first.Name != "alpha" {
		t.Errorf("Add(link) = %+v, want root %q name alpha", first, root)
	}
	second, err := reg.Add(root)
	if err != nil {
		t.Fatalf("Add(root): %v", err)
	}
	if second != first {
		t.Errorf("second Add = %+v, want %+v", second, first)
	}
	if got := reg.List(); len(got) != 1 {
		t.Errorf("List = %v, want one project", got)
	}
	if !reg.Has(root) {
		t.Errorf("Has(%q) = false", root)
	}
}

func TestAdd_PersistsAcrossLoad(t *testing.T) {
	base := t.TempDir()
	a := makeProject(t, base, "a")
	b := makeProject(t, base, "b")
	path := filepath.Join(base, "cfg", "projects.json")
	reg, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	for _, dir := range []string{a, b} {
		if _, err := reg.Add(dir); err != nil {
			t.Fatalf("Add(%s): %v", dir, err)
		}
	}
	if err := reg.SetLastOpen(b); err != nil {
		t.Fatalf("SetLastOpen: %v", err)
	}

	again, err := Load(path)
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	got := again.List()
	if len(got) != 2 || got[0].Root != a || got[1].Root != b {
		t.Errorf("List after reload = %v, want [%s %s] in order", got, a, b)
	}
	if again.LastOpen() != b {
		t.Errorf("LastOpen = %q, want %q", again.LastOpen(), b)
	}

	var raw struct {
		Projects []struct {
			Root string `json:"root"`
		} `json:"projects"`
		LastOpen string `json:"last_open"`
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read file: %v", err)
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatalf("file is not valid JSON: %v", err)
	}
	if len(raw.Projects) != 2 || raw.LastOpen != b {
		t.Errorf("file contents = %s", data)
	}
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat file: %v", err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Errorf("file mode = %v, want 0600", fi.Mode().Perm())
	}
	di, err := os.Stat(filepath.Dir(path))
	if err != nil {
		t.Fatalf("stat dir: %v", err)
	}
	if di.Mode().Perm() != 0o700 {
		t.Errorf("dir mode = %v, want 0700", di.Mode().Perm())
	}
}

func TestRemove_ClearsLastOpen(t *testing.T) {
	base := t.TempDir()
	a := makeProject(t, base, "a")
	b := makeProject(t, base, "b")
	path := filepath.Join(base, "projects.json")
	reg, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	for _, dir := range []string{a, b} {
		if _, err := reg.Add(dir); err != nil {
			t.Fatalf("Add: %v", err)
		}
	}
	if err := reg.SetLastOpen(a); err != nil {
		t.Fatalf("SetLastOpen: %v", err)
	}

	if err := reg.Remove(b); err != nil {
		t.Fatalf("Remove(b): %v", err)
	}
	if reg.LastOpen() != a {
		t.Errorf("removing another project must keep LastOpen, got %q", reg.LastOpen())
	}
	if err := reg.Remove(a); err != nil {
		t.Fatalf("Remove(a): %v", err)
	}
	if reg.LastOpen() != "" || reg.Has(a) || len(reg.List()) != 0 {
		t.Errorf("after removing last-open project: LastOpen=%q List=%v", reg.LastOpen(), reg.List())
	}
	if err := reg.Remove("/never/added"); err != nil {
		t.Errorf("Remove of an unknown root = %v, want nil", err)
	}

	again, err := Load(path)
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	if again.LastOpen() != "" || len(again.List()) != 0 {
		t.Errorf("removal was not persisted: %v %q", again.List(), again.LastOpen())
	}
}

func writeInfo(t *testing.T, dataDir, hash, content string) {
	t.Helper()
	dir := filepath.Join(dataDir, hash)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "project_info.json"), []byte(content), 0o644); err != nil {
		t.Fatalf("write info: %v", err)
	}
}

func infoFor(t *testing.T, root string) string {
	t.Helper()
	data, err := json.Marshal(map[string]string{"project_root": root, "created_at": "2026-01-01T00:00:00Z"})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return string(data)
}

func TestKnown_SkipsMissingExcludedAndNonStratusRoots(t *testing.T) {
	base := t.TempDir()
	projectsDir := filepath.Join(base, "projects")
	zeta := makeProject(t, projectsDir, "zeta")
	alpha := makeProject(t, projectsDir, "alpha")
	excluded := makeProject(t, projectsDir, "excluded")
	gone := filepath.Join(projectsDir, "gone")
	plain := filepath.Join(projectsDir, "plain")
	if err := os.MkdirAll(plain, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	link := filepath.Join(base, "alpha-link")
	if err := os.Symlink(alpha, link); err != nil {
		t.Fatalf("symlink: %v", err)
	}

	dataDir := filepath.Join(base, "data")
	writeInfo(t, dataDir, "h1", infoFor(t, zeta))
	writeInfo(t, dataDir, "h2", infoFor(t, alpha))
	writeInfo(t, dataDir, "h3", infoFor(t, link)) // same project through a symlink
	writeInfo(t, dataDir, "h4", infoFor(t, excluded))
	writeInfo(t, dataDir, "h5", infoFor(t, gone))
	writeInfo(t, dataDir, "h6", infoFor(t, plain))
	writeInfo(t, dataDir, "h7", "{not json")
	writeInfo(t, dataDir, "h8", `{"project_root": ""}`)
	if err := os.MkdirAll(filepath.Join(dataDir, "h9"), 0o755); err != nil { // no project_info.json
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dataDir, "stray-file"), []byte("x"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}

	got, err := Known(dataDir, []string{excluded})
	if err != nil {
		t.Fatalf("Known: %v", err)
	}
	want := []Project{{Root: alpha, Name: "alpha"}, {Root: zeta, Name: "zeta"}}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Errorf("Known = %v, want %v", got, want)
	}
}

func TestKnown_MissingDataDirIsEmpty(t *testing.T) {
	got, err := Known(filepath.Join(t.TempDir(), "absent"), nil)
	if err != nil {
		t.Fatalf("Known: %v", err)
	}
	if len(got) != 0 {
		t.Errorf("Known = %v, want empty", got)
	}
}

func TestDefaultDataDir_HonorsEnv(t *testing.T) {
	env := map[string]string{}
	getenv := func(k string) string { return env[k] }

	if got, want := DefaultDataDir("/home/u", getenv), filepath.Join("/home/u", ".stratus", "data"); got != want {
		t.Errorf("default = %q, want %q", got, want)
	}
	env["STRATUS_DATA_DIR"] = "/custom/data"
	if got := DefaultDataDir("/home/u", getenv); got != "/custom/data" {
		t.Errorf("override = %q, want /custom/data", got)
	}
}
