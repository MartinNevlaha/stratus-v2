package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// autoMemoryServer returns a Server whose home is a temp dir, and the project's memory dir
// under it (not created).
func autoMemoryServer(t *testing.T) (*Server, string) {
	t.Helper()
	home := t.TempDir()
	s := &Server{userHome: home, projectRoot: "/p"}
	return s, autoMemoryDir(home, "/p")
}

func writeMemFile(t *testing.T, dir, name, body string) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatalf("write %s: %v", name, err)
	}
	return path
}

type autoMemoryBody struct {
	Dir    string `json:"dir"`
	Exists bool   `json:"exists"`
	Limits struct {
		Lines int `json:"lines"`
		Bytes int `json:"bytes"`
	} `json:"limits"`
	Index struct {
		Lines             int  `json:"lines"`
		Bytes             int  `json:"bytes"`
		LongestLine       int  `json:"longest_line"`
		LongestLineNumber int  `json:"longest_line_number"`
		Over              bool `json:"over"`
	} `json:"index"`
	Topics []struct {
		Name     string `json:"name"`
		Bytes    int    `json:"bytes"`
		Modified string `json:"modified"`
	} `json:"topics"`
}

func getAutoMemory(t *testing.T, s *Server) autoMemoryBody {
	t.Helper()
	rec := httptest.NewRecorder()
	s.handleAutoMemory(rec, httptest.NewRequest(http.MethodGet, "/api/memory/auto", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body)
	}
	var b autoMemoryBody
	if err := json.Unmarshal(rec.Body.Bytes(), &b); err != nil {
		t.Fatalf("decode %q: %v", rec.Body, err)
	}
	return b
}

func TestEncodeProjectDir(t *testing.T) {
	cases := map[string]string{
		"/home/u/My proj_1.0": "-home-u-My-proj-1-0",
		"/home/u/.config/x":   "-home-u--config-x",
		"/p":                  "-p",
	}
	for in, want := range cases {
		if got := encodeProjectDir(in); got != want {
			t.Errorf("encodeProjectDir(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestAutoMemoryDir(t *testing.T) {
	got := autoMemoryDir("/home/u", "/p/shop")
	want := filepath.Join("/home/u", ".claude", "projects", "-p-shop", "memory")
	if got != want {
		t.Errorf("autoMemoryDir = %q, want %q", got, want)
	}
}

func TestAutoMemory_ReportsIndexAndTopics(t *testing.T) {
	s, dir := autoMemoryServer(t)
	long := strings.Repeat("x", 2180)
	writeMemFile(t, dir, "MEMORY.md", "# Memory\n"+long+"\n- [a](a.md)\n")
	writeMemFile(t, dir, "a.md", "---\nname: a\nmodified: 2026-12-16T19:01:52.125Z\n---\nbody\n")
	pathB := writeMemFile(t, dir, "b.md", "no frontmatter\n")
	writeMemFile(t, dir, "notes.txt", "not a topic")
	mtime := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	if err := os.Chtimes(pathB, mtime, mtime); err != nil {
		t.Fatalf("chtimes: %v", err)
	}

	b := getAutoMemory(t, s)

	if !b.Exists || b.Dir != dir {
		t.Errorf("exists/dir = %v %q, want true %q", b.Exists, b.Dir, dir)
	}
	if b.Limits.Lines != 200 || b.Limits.Bytes != 25000 {
		t.Errorf("limits = %+v, want 200 and 25000", b.Limits)
	}
	if b.Index.Lines != 3 || b.Index.LongestLine != 2180 || b.Index.LongestLineNumber != 2 || b.Index.Over {
		t.Errorf("index = %+v, want lines 3, longest 2180 on line 2, not over", b.Index)
	}
	if len(b.Topics) != 2 || b.Topics[0].Name != "a.md" || b.Topics[1].Name != "b.md" {
		t.Fatalf("topics = %+v, want a.md and b.md", b.Topics)
	}
	if b.Topics[0].Modified != "2026-12-16T19:01:52.125Z" {
		t.Errorf("a.md modified = %q, want the frontmatter value", b.Topics[0].Modified)
	}
	if b.Topics[1].Modified != mtime.Format(time.RFC3339) {
		t.Errorf("b.md modified = %q, want the file time %q", b.Topics[1].Modified, mtime.Format(time.RFC3339))
	}
	if b.Topics[1].Bytes != len("no frontmatter\n") {
		t.Errorf("b.md bytes = %d", b.Topics[1].Bytes)
	}
}

func TestAutoMemory_OverLimits(t *testing.T) {
	t.Run("lines", func(t *testing.T) {
		s, dir := autoMemoryServer(t)
		writeMemFile(t, dir, "MEMORY.md", strings.Repeat("x\n", 201))
		if b := getAutoMemory(t, s); !b.Index.Over || b.Index.Lines != 201 {
			t.Errorf("index = %+v, want 201 lines and over", b.Index)
		}
	})
	t.Run("at the limit", func(t *testing.T) {
		s, dir := autoMemoryServer(t)
		writeMemFile(t, dir, "MEMORY.md", strings.Repeat("x\n", 200))
		if b := getAutoMemory(t, s); b.Index.Over {
			t.Errorf("index = %+v, 200 lines is not over", b.Index)
		}
	})
	t.Run("bytes", func(t *testing.T) {
		s, dir := autoMemoryServer(t)
		writeMemFile(t, dir, "MEMORY.md", strings.Repeat("x", 25001))
		if b := getAutoMemory(t, s); !b.Index.Over || b.Index.Bytes != 25001 {
			t.Errorf("index = %+v, want 25001 bytes and over", b.Index)
		}
	})
}

func TestAutoMemory_MissingDirIsNotAnError(t *testing.T) {
	s, dir := autoMemoryServer(t)
	rec := httptest.NewRecorder()
	s.handleAutoMemory(rec, httptest.NewRequest(http.MethodGet, "/api/memory/auto", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), `"topics":[]`) {
		t.Errorf("body = %s, want an empty topics array", rec.Body)
	}
	b := getAutoMemory(t, s)
	if b.Exists || b.Dir != dir {
		t.Errorf("exists/dir = %v %q, want false %q", b.Exists, b.Dir, dir)
	}
}

func TestAutoMemoryOpen_RejectsNamesOutsideTheDir(t *testing.T) {
	s, dir := autoMemoryServer(t)
	var opened []string
	s.openFile = func(path string) error { opened = append(opened, path); return nil }
	writeMemFile(t, dir, "a.md", "a")
	if err := os.Mkdir(filepath.Join(dir, "d.md"), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	outside := writeMemFile(t, t.TempDir(), "secret.md", "secret")
	if err := os.Symlink(outside, filepath.Join(dir, "link.md")); err != nil {
		t.Fatalf("symlink: %v", err)
	}

	post := func(name string) int {
		body, _ := json.Marshal(map[string]string{"name": name})
		rec := httptest.NewRecorder()
		s.handleAutoMemoryOpen(rec, httptest.NewRequest(http.MethodPost, "/api/memory/auto/open", strings.NewReader(string(body))))
		return rec.Code
	}

	for _, name := range []string{"../x.md", "a/b.md", "x.txt", "", "..md", "a..b.md", "link.md", "d.md", ".md", "a b.md"} {
		if code := post(name); code != http.StatusBadRequest {
			t.Errorf("open %q = %d, want 400", name, code)
		}
	}
	if code := post("nie.md"); code != http.StatusNotFound {
		t.Errorf("open nie.md = %d, want 404", code)
	}
	if len(opened) != 0 {
		t.Fatalf("openFile called for rejected names: %v", opened)
	}
	if code := post("a.md"); code != http.StatusNoContent {
		t.Fatalf("open a.md = %d, want 204", code)
	}
	if want := filepath.Join(dir, "a.md"); len(opened) != 1 || opened[0] != want {
		t.Errorf("openFile got %v, want [%s]", opened, want)
	}
}

func TestAutoMemoryOpen_MalformedBody(t *testing.T) {
	s, _ := autoMemoryServer(t)
	s.openFile = func(string) error { t.Fatal("openFile must not run"); return nil }
	rec := httptest.NewRecorder()
	s.handleAutoMemoryOpen(rec, httptest.NewRequest(http.MethodPost, "/api/memory/auto/open", strings.NewReader("{")))
	if rec.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want 400", rec.Code)
	}
}
