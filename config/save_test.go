package config

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestSave_ConcurrentWritesStayValidAndLeaveNoTempFiles(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, ".stratus.json")
	var wg sync.WaitGroup
	for g := 0; g < 16; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			for i := 0; i < 25; i++ {
				cfg := Default()
				cfg.Language = "sk"
				cfg.Port = 40000 + g*100 + i
				if err := cfg.Save(path); err != nil {
					t.Errorf("save: %v", err)
					return
				}
			}
		}(g)
	}
	wg.Wait()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var back Config
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatalf("file is corrupt after concurrent saves: %v\n%s", err, raw)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 {
		names := []string{}
		for _, e := range entries {
			names = append(names, e.Name())
		}
		t.Fatalf("stray files after saves: %v", names)
	}
}

func TestSave_KeepsExistingFileMode(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".stratus.json")
	// 0640 is neither the 0600 a new file gets nor the 0644 the old Save wrote,
	// so only real preservation keeps it.
	if err := os.WriteFile(path, []byte(`{}`), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o640); err != nil {
		t.Fatal(err)
	}
	cfg := Default()
	if err := cfg.Save(path); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o640 {
		t.Fatalf("mode = %v, want 0640", info.Mode().Perm())
	}
}

func TestSave_NewFileIsPrivate(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".stratus.json")
	cfg := Default()
	if err := cfg.Save(path); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("mode = %v, want 0600", info.Mode().Perm())
	}
}

func TestSave_FailureLeavesNoTempFileAndWrapsError(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "missing-dir", ".stratus.json")
	cfg := Default()
	err := cfg.Save(path)
	if err == nil {
		t.Fatal("expected error for missing directory")
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Fatalf("unexpected files: %v", entries)
	}
}

func TestWithWriteLock_SerializesCallers(t *testing.T) {
	var inside, maxInside atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = WithWriteLock(func() error {
				n := inside.Add(1)
				for {
					m := maxInside.Load()
					if n <= m || maxInside.CompareAndSwap(m, n) {
						break
					}
				}
				time.Sleep(5 * time.Millisecond)
				inside.Add(-1)
				return nil
			})
		}()
	}
	wg.Wait()
	if got := maxInside.Load(); got != 1 {
		t.Fatalf("%d callers were inside the lock at once, want 1", got)
	}
}

func TestWithWriteLock_ExcludesSave(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".stratus.json")
	cfg := Default()
	saved := make(chan struct{})
	err := WithWriteLock(func() error {
		go func() {
			_ = cfg.Save(path)
			close(saved)
		}()
		select {
		case <-saved:
			t.Error("Save completed while the write lock was held")
		case <-time.After(50 * time.Millisecond):
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-saved:
	case <-time.After(2 * time.Second):
		t.Fatal("Save never completed after the lock was released")
	}
}

func TestWithWriteLock_PropagatesError(t *testing.T) {
	want := errors.New("boom")
	if got := WithWriteLock(func() error { return want }); !errors.Is(got, want) {
		t.Fatalf("error not propagated: %v", got)
	}
}

func TestWriteFileAtomic_WritesThroughSymlinkAndKeepsLink(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "dotfiles", "stratus.json")
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, []byte(`{}`), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(target, 0o640); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, ".stratus.json")
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	cfg := Default()
	cfg.Port = 41999
	if err := cfg.Save(link); err != nil {
		t.Fatal(err)
	}
	info, err := os.Lstat(link)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode()&os.ModeSymlink == 0 {
		t.Fatal("Save replaced the symlink with a regular file")
	}
	raw, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	var back Config
	if err := json.Unmarshal(raw, &back); err != nil || back.Port != 41999 {
		t.Fatalf("link target not updated: %v %s", err, raw)
	}
	if ti, _ := os.Stat(target); ti.Mode().Perm() != 0o640 {
		t.Fatalf("target mode = %v, want 0640", ti.Mode().Perm())
	}
	for _, d := range []string{dir, filepath.Dir(target)} {
		leftovers, _ := filepath.Glob(filepath.Join(d, "*.tmp"))
		if len(leftovers) != 0 {
			t.Fatalf("temp files left in %s: %v", d, leftovers)
		}
	}
}

func TestWriteFileAtomic_RenameFailureRemovesTempFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, ".stratus.json")
	if err := os.Mkdir(path, 0o755); err != nil { // rename of a file onto a directory fails
		t.Fatal(err)
	}
	if err := WriteFileAtomic(path, []byte(`{}`)); err == nil {
		t.Fatal("expected rename to fail")
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 || entries[0].Name() != ".stratus.json" {
		t.Fatalf("temp file left behind: %v", entries)
	}
}

func TestWriteFileAtomic_ReadOnlyDirFailsCleanly(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permissions")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, ".stratus.json")
	if err := os.WriteFile(path, []byte(`{"port":1}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(dir, 0o700) })
	if err := WriteFileAtomic(path, []byte(`{}`)); err == nil {
		t.Fatal("expected error in a read-only directory")
	}
	os.Chmod(dir, 0o700)
	if raw, _ := os.ReadFile(path); string(raw) != `{"port":1}` {
		t.Fatalf("original file changed: %s", raw)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 1 {
		t.Fatalf("stray files: %v", entries)
	}
}

// loadFrom writes content to a fresh .stratus.json, makes its directory the
// working directory and returns the loaded Config and the file path.
func loadFrom(t *testing.T, content string) (Config, string) {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, ".stratus.json")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	t.Setenv("STRATUS_PORT", "")
	t.Setenv("STRATUS_DATA_DIR", "")
	t.Setenv("STRATUS_DEV", "")
	return Load(), path
}

func decodeObject(t *testing.T, raw []byte) map[string]json.RawMessage {
	t.Helper()
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("not a JSON object: %v\n%s", err, raw)
	}
	return m
}

func sameJSON(t *testing.T, got, want json.RawMessage) bool {
	t.Helper()
	var g, w any
	if err := json.Unmarshal(got, &g); err != nil {
		t.Fatalf("decode got: %v", err)
	}
	if err := json.Unmarshal(want, &w); err != nil {
		t.Fatalf("decode want: %v", err)
	}
	gb, _ := json.Marshal(g)
	wb, _ := json.Marshal(w)
	return string(gb) == string(wb)
}

func TestSave_KeepsUnknownSections(t *testing.T) {
	sections := map[string]string{
		"insight":      `{"llm": {"provider": "openai", "base_url": "https://llm.example.invalid/v1", "api_key": "test-key"}}`,
		"guardian":     `{"enabled": true}`,
		"managed_team": `{"enabled": false}`,
	}
	cfg, path := loadFrom(t, `{"port": 41777, "language": "sk",
		"insight": `+sections["insight"]+`,
		"guardian": `+sections["guardian"]+`,
		"managed_team": `+sections["managed_team"]+`}`)

	if err := cfg.Save(path); err != nil {
		t.Fatal(err)
	}
	first, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	got := decodeObject(t, first)
	for key, want := range sections {
		raw, ok := got[key]
		if !ok {
			t.Fatalf("key %q was dropped by Save:\n%s", key, first)
		}
		if !sameJSON(t, raw, json.RawMessage(want)) {
			t.Errorf("%s = %s, want %s", key, raw, want)
		}
	}
	if err := cfg.Save(path); err != nil {
		t.Fatal(err)
	}
	second, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(first) != string(second) {
		t.Errorf("second Save changed the bytes:\n%s\n---\n%s", first, second)
	}
}

func TestSave_DropsClearedOmitemptyKeys(t *testing.T) {
	cfg, path := loadFrom(t, `{"port": 41777, "dev_mode": true, "sync_state": {"version": "0.1.0"}}`)
	cfg.DevMode = false
	cfg.SyncState = nil
	if err := cfg.Save(path); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	got := decodeObject(t, raw)
	for _, key := range []string{"dev_mode", "sync_state"} {
		if _, ok := got[key]; ok {
			t.Errorf("%q is still in the file after it was cleared:\n%s", key, raw)
		}
	}
}

func TestSave_NoUnknownKeysWritesSameBytes(t *testing.T) {
	cfg, path := loadFrom(t, `{"port": 41790, "language": "sk", "daily_token_budget": 5}`)
	if err := cfg.Save(path); err != nil {
		t.Fatal(err)
	}
	want, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(want) {
		t.Errorf("bytes differ from json.MarshalIndent:\n%s\n---\n%s", got, want)
	}
}

func TestSave_DropsCaseVariantOfOwnedKey(t *testing.T) {
	cfg, path := loadFrom(t, `{"port": 41777, "Port": 1}`)
	cfg.Port = 41790
	if err := cfg.Save(path); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := decodeObject(t, raw)["Port"]; ok {
		t.Errorf(`"Port" is still in the file:\n%s`, raw)
	}
	if back := Load(); back.Port != 41790 {
		t.Errorf("reloaded port = %d, want 41790", back.Port)
	}
}

func TestSave_NonObjectFileWritesStructOnly(t *testing.T) {
	for name, content := range map[string]string{"array": `[1, 2]`, "garbage": `not json`, "empty": ``} {
		t.Run(name, func(t *testing.T) {
			cfg, path := loadFrom(t, content)
			if err := cfg.Save(path); err != nil {
				t.Fatal(err)
			}
			want, _ := json.MarshalIndent(cfg, "", "  ")
			got, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != string(want) {
				t.Errorf("got %s, want the struct only", got)
			}
		})
	}
}

func TestSaveSection_ReplacesOnlyThatKey(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".stratus.json")
	original := `{"port": 41777, "roles": {"old": true}, "stt": {"x": [1, 2]}, "language": "sk"}`
	if err := os.WriteFile(path, []byte(original), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := SaveSection(path, "roles", json.RawMessage(`{"lead":{"model":"opus","effort":"high"}}`)); err != nil {
		t.Fatalf("SaveSection: %v", err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	got := decodeObject(t, raw)
	want := decodeObject(t, []byte(original))
	want["roles"] = json.RawMessage(`{"lead":{"model":"opus","effort":"high"}}`)
	if len(got) != len(want) {
		t.Fatalf("keys = %d, want %d:\n%s", len(got), len(want), raw)
	}
	for key, value := range want {
		if !sameJSON(t, got[key], value) {
			t.Errorf("%s = %s, want %s", key, got[key], value)
		}
	}
	if strings.Index(string(raw), `"port"`) > strings.Index(string(raw), `"stt"`) {
		t.Errorf("key order changed:\n%s", raw)
	}
	if info, _ := os.Stat(path); info.Mode().Perm() != 0o640 {
		t.Errorf("mode = %v, want 0640", info.Mode().Perm())
	}
}

func TestSaveSection_AddsKeyAndCreatesFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".stratus.json")
	if err := SaveSection(path, "roles", json.RawMessage(`{"a":1}`)); err != nil {
		t.Fatalf("create: %v", err)
	}
	if err := SaveSection(path, "other", json.RawMessage(`2`)); err != nil {
		t.Fatalf("add: %v", err)
	}
	raw, _ := os.ReadFile(path)
	got := decodeObject(t, raw)
	if len(got) != 2 || !sameJSON(t, got["roles"], json.RawMessage(`{"a":1}`)) || !sameJSON(t, got["other"], json.RawMessage(`2`)) {
		t.Errorf("unexpected file:\n%s", raw)
	}
}

func TestSaveSection_EmptyRemovesKey(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".stratus.json")
	if err := os.WriteFile(path, []byte(`{"port": 1, "roles": {"a": 1}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := SaveSection(path, "roles", nil); err != nil {
		t.Fatalf("SaveSection: %v", err)
	}
	raw, _ := os.ReadFile(path)
	got := decodeObject(t, raw)
	if _, ok := got["roles"]; ok || len(got) != 1 {
		t.Errorf("want only port left:\n%s", raw)
	}
}

func TestSaveSection_EmptyOnMissingFileCreatesNothing(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".stratus.json")
	if err := SaveSection(path, "roles", nil); err != nil {
		t.Fatalf("SaveSection: %v", err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("file exists after removing a key of a missing file: %v", err)
	}
}

func TestSaveSection_RejectsInvalidValueAndNonObjectFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".stratus.json")
	if err := os.WriteFile(path, []byte(`[1, 2]`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := SaveSection(path, "roles", json.RawMessage(`{}`)); err == nil {
		t.Error("non-object file: want an error")
	}
	if err := os.WriteFile(path, []byte(`{}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := SaveSection(path, "roles", json.RawMessage(`{bad`)); err == nil {
		t.Error("invalid value: want an error")
	}
	if raw, _ := os.ReadFile(path); string(raw) != `{}` {
		t.Errorf("file changed by failed saves: %s", raw)
	}
}
