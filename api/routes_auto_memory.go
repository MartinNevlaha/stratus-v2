package api

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"
	"unicode/utf8"
)

// Claude Code loads at most this much of MEMORY.md into a session.
const (
	autoMemoryMaxLines  = 200
	autoMemoryMaxBytes  = 25000
	autoMemoryMaxTopics = 200
	// autoMemoryReadCap bounds how much of MEMORY.md is read to measure it.
	autoMemoryReadCap = 4 << 20
	// autoMemoryHeadCap bounds how much of a topic file is read to find its frontmatter.
	autoMemoryHeadCap = 4 << 10
)

var (
	autoMemoryNameRe = regexp.MustCompile(`^[A-Za-z0-9._-]+\.md$`)

	errOpenUnsupported = errors.New("otvorenie súboru tu nie je podporované")
)

// encodeProjectDir turns a project root into the directory name Claude Code uses under
// ~/.claude/projects: every character outside A–Z, a–z and 0–9 becomes "-".
func encodeProjectDir(root string) string {
	var b strings.Builder
	for _, r := range root {
		if r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
			b.WriteRune(r)
		} else {
			b.WriteByte('-')
		}
	}
	return b.String()
}

// autoMemoryDir is where Claude Code keeps the auto memory of the project at root.
func autoMemoryDir(home, root string) string {
	return filepath.Join(home, ".claude", "projects", encodeProjectDir(root), "memory")
}

// memoryProjectRoot is the directory Claude Code derives the auto memory location from: the
// repository's main working-tree root, so every worktree and subdirectory of a repository
// shares one memory. Outside a repository, or when git cannot tell, it is root itself.
func memoryProjectRoot(root string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "git", "-C", root, "rev-parse", "--path-format=absolute", "--git-common-dir").Output()
	if err != nil {
		return root
	}
	common := strings.TrimSpace(string(out))
	if filepath.Base(common) != ".git" {
		return root
	}
	return filepath.Dir(common)
}

// autoMemoryRoot is memoryProjectRoot of the server's project, looked up once.
func (s *Server) autoMemoryRoot() string {
	s.autoMemoryRootOnce.Do(func() { s.autoMemoryRootDir = memoryProjectRoot(s.projectRoot) })
	return s.autoMemoryRootDir
}

type autoMemoryIndex struct {
	Lines             int  `json:"lines"`
	Bytes             int  `json:"bytes"`
	LongestLine       int  `json:"longest_line"`
	LongestLineNumber int  `json:"longest_line_number"`
	Over              bool `json:"over"`
}

type autoMemoryTopic struct {
	Name     string `json:"name"`
	Bytes    int64  `json:"bytes"`
	Modified string `json:"modified"`
}

type autoMemoryLimits struct {
	Lines int `json:"lines"`
	Bytes int `json:"bytes"`
}

type autoMemoryResponse struct {
	Dir    string            `json:"dir"`
	Exists bool              `json:"exists"`
	Limits autoMemoryLimits  `json:"limits"`
	Index  autoMemoryIndex   `json:"index"`
	Topics []autoMemoryTopic `json:"topics"`
}

// handleAutoMemory serves GET /api/memory/auto: how MEMORY.md of this project measures against
// what Claude Code loads, and the topic files next to it.
func (s *Server) handleAutoMemory(w http.ResponseWriter, _ *http.Request) {
	dir := autoMemoryDir(s.userHome, s.autoMemoryRoot())
	resp := autoMemoryResponse{
		Dir:    dir,
		Limits: autoMemoryLimits{Lines: autoMemoryMaxLines, Bytes: autoMemoryMaxBytes},
		Topics: []autoMemoryTopic{},
	}
	if s.userHome == "" {
		jsonErr(w, http.StatusInternalServerError, "domovský adresár používateľa nie je známy")
		return
	}
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		json200(w, resp)
		return
	}
	if err != nil {
		jsonErr(w, http.StatusInternalServerError, fmt.Sprintf("read auto memory dir: %v", err))
		return
	}
	resp.Exists = true

	idx, err := measureMemoryIndex(filepath.Join(dir, "MEMORY.md"))
	if err != nil {
		jsonErr(w, http.StatusInternalServerError, fmt.Sprintf("read MEMORY.md: %v", err))
		return
	}
	resp.Index = idx

	for _, e := range entries {
		name := e.Name()
		if name == "MEMORY.md" || !strings.HasSuffix(name, ".md") || !e.Type().IsRegular() {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		modified := frontmatterModified(filepath.Join(dir, name))
		if modified == "" {
			modified = info.ModTime().UTC().Format(time.RFC3339)
		}
		resp.Topics = append(resp.Topics, autoMemoryTopic{Name: name, Bytes: info.Size(), Modified: modified})
		if len(resp.Topics) == autoMemoryMaxTopics {
			break
		}
	}
	json200(w, resp)
}

// measureMemoryIndex counts the lines and bytes of MEMORY.md and finds its longest line.
// A missing file measures as empty.
func measureMemoryIndex(path string) (autoMemoryIndex, error) {
	var idx autoMemoryIndex
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return idx, nil
	}
	if err != nil {
		return idx, fmt.Errorf("open index: %w", err)
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return idx, fmt.Errorf("stat index: %w", err)
	}
	idx.Bytes = int(info.Size())

	r := bufio.NewReader(io.LimitReader(f, autoMemoryReadCap))
	for {
		line, err := r.ReadString('\n')
		if line != "" {
			idx.Lines++
			if n := utf8.RuneCountInString(strings.TrimRight(line, "\r\n")); n > idx.LongestLine {
				idx.LongestLine, idx.LongestLineNumber = n, idx.Lines
			}
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return idx, fmt.Errorf("read index: %w", err)
		}
	}
	idx.Over = idx.Lines > autoMemoryMaxLines || idx.Bytes > autoMemoryMaxBytes
	return idx, nil
}

// frontmatterModified returns the value of the first "modified:" line in the file's
// frontmatter, or "" when there is none.
func frontmatterModified(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	sc := bufio.NewScanner(io.LimitReader(f, autoMemoryHeadCap))
	if !sc.Scan() || strings.TrimSpace(sc.Text()) != "---" {
		return ""
	}
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "---" {
			return ""
		}
		if v, ok := strings.CutPrefix(line, "modified:"); ok {
			return strings.Trim(strings.TrimSpace(v), `"'`)
		}
	}
	return ""
}

// handleAutoMemoryOpen serves POST /api/memory/auto/open: opens one topic file of the project's
// auto memory with the desktop's opener on this machine.
func (s *Server) handleAutoMemoryOpen(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name string `json:"name"`
	}
	if err := decodeBody(r, &req); err != nil {
		jsonErr(w, http.StatusBadRequest, "neplatné telo požiadavky")
		return
	}
	if !autoMemoryNameRe.MatchString(req.Name) || strings.Contains(req.Name, "..") {
		jsonErr(w, http.StatusBadRequest, "neplatné meno súboru")
		return
	}
	if s.userHome == "" {
		jsonErr(w, http.StatusInternalServerError, "domovský adresár používateľa nie je známy")
		return
	}
	path := filepath.Join(autoMemoryDir(s.userHome, s.autoMemoryRoot()), req.Name)
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		jsonErr(w, http.StatusNotFound, "súbor sa nenašiel")
		return
	}
	if err != nil {
		jsonErr(w, http.StatusInternalServerError, fmt.Sprintf("stat %s: %v", req.Name, err))
		return
	}
	if !info.Mode().IsRegular() {
		jsonErr(w, http.StatusBadRequest, "nie je obyčajný súbor")
		return
	}
	open := s.openFile
	if open == nil {
		open = defaultOpenFile
	}
	if err := open(path); err != nil {
		if errors.Is(err, errOpenUnsupported) || errors.Is(err, exec.ErrNotFound) {
			jsonErr(w, http.StatusNotImplemented, errOpenUnsupported.Error())
			return
		}
		jsonErr(w, http.StatusInternalServerError, fmt.Sprintf("open %s: %v", req.Name, err))
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// defaultOpenFile starts the desktop's opener for path and returns without waiting for it.
// The path is a single argument; no shell is involved.
func defaultOpenFile(path string) error {
	var opener string
	switch runtime.GOOS {
	case "linux":
		opener = "xdg-open"
	case "darwin":
		opener = "open"
	default:
		return errOpenUnsupported
	}
	cmd := exec.Command(opener, path)
	var stderr headBuffer
	cmd.Stderr = &stderr
	// Bounds the wait for pipes a long-lived child (the opened app) keeps after the opener exits.
	cmd.WaitDelay = 2 * time.Second
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start %s: %w", opener, err)
	}
	go func() {
		if err := cmd.Wait(); err != nil {
			log.Printf("auto memory: %s %s: %v: %s", opener, path, err, bytes.TrimSpace(stderr.Bytes()))
		}
	}()
	return nil
}

// headBuffer keeps the first bytes written to it and drops the rest; it is safe for one writer
// while Bytes is read after the writer is done.
type headBuffer struct{ b []byte }

const headBufferCap = 512

func (h *headBuffer) Write(p []byte) (int, error) {
	if room := headBufferCap - len(h.b); room > 0 {
		h.b = append(h.b, p[:min(room, len(p))]...)
	}
	return len(p), nil
}

func (h *headBuffer) Bytes() []byte { return h.b }
