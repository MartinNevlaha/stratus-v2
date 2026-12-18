package hooks

import (
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestIsWriteBashCommand(t *testing.T) {
	tests := []struct {
		cmd      string
		expected bool
	}{
		// Write commands
		{"echo foo > file.txt", true},
		{"echo foo >> file.txt", true},
		{"cmd 1>out.txt", true},
		{"cmd 2>err.txt", true},
		{"cmd &>all.txt", true},
		// Inverted 2026-08-20: `2>&1` duplicates a descriptor, it does not write a file.
		// The old expectation denied every `pytest ... 2>&1 | tail` a reviewer ran.
		{"cmd 2>&1", false},
		{"cmd > out.txt 2>&1", true}, // ...but a real redirect next to it still writes
		{"sed -i 's/foo/bar/' file.txt", true},
		{"git commit -m 'msg'", true},
		{"git push origin main", true},
		{"rm file.txt", true},
		{"mkdir newdir", true},
		{"touch newfile", true},
		{"mv old new", true},
		{"cp src dst", true},
		{"tee output.txt", true},
		{"chmod +x script.sh", true},
		{"dd if=/dev/zero of=file", true},
		{"truncate -s 0 file", true},

		// Tab handling
		{"rm\t-rf /path", true}, // tab instead of space

		// Read-only commands
		{"git status", false},
		{"git log --oneline", false},
		{"git diff HEAD", false},
		{"cat file.txt", false},
		{"ls -la", false},
		{"grep pattern file.txt", false},
		{"curl http://example.com", false},
		{"curl http://example.com/api?foo=bar>baz", false}, // > in URL, preceded by =
		{"go test ./...", false},
		{"npm test", false},
		{"pytest tests/", false},

		// Edge cases: write patterns take precedence
		{"cat file | tee output", true},

		// Edge cases: > not a redirect
		{"curl http://example.com/path>next", false}, // part of URL, preceded by /
		// Note: "echo $a>$b" IS a redirect in bash - redirects to file named by $b
		{"cmd>file", true}, // redirect without spaces
	}

	for _, tt := range tests {
		t.Run(tt.cmd, func(t *testing.T) {
			result := isWriteBashCommand(tt.cmd)
			if result != tt.expected {
				t.Errorf("isWriteBashCommand(%q) = %v, expected %v", tt.cmd, result, tt.expected)
			}
		})
	}
}

// `2>&1` duplicates a file descriptor -- nothing reaches disk. Reading it as a write
// denied the reviewer every command it actually needed: `pytest ... 2>&1 | tail` is the
// documented way to run this repo's suites. Measured live 2026-08-20.
func TestIsWriteBashCommandTreatsDescriptorDuplicationAsReadOnly(t *testing.T) {
	readOnly := []string{
		".venv/bin/python -m pytest tests/unit/research/ -q 2>&1 | tail -15",
		"go test ./... 2>&1 | tail -5",
		"cd uvo-admin && pnpm test -- --maxWorkers=4 2>&1 | tail -20",
		"git diff --stat 2>&1",
		"grep -rn TODO . 1>&2",
	}
	for _, cmd := range readOnly {
		if isWriteBashCommand(cmd) {
			t.Errorf("isWriteBashCommand(%q) = true, want false (fd duplication is not a write)", cmd)
		}
	}

	// Redirecting into a FILE is still a write, descriptor duplication next to it or not.
	stillWrites := []string{
		"pytest -q > results.txt",
		"pytest -q > results.txt 2>&1",
		"go build ./... &> build.log",
		"echo hi >> notes.md",
	}
	for _, cmd := range stillWrites {
		if !isWriteBashCommand(cmd) {
			t.Errorf("isWriteBashCommand(%q) = false, want true (writes a file)", cmd)
		}
	}
}

// dashboardState is the /api/dashboard/state payload setDashboardState serves. The hooks
// no longer read it; the fake server keeps denial posts off a real Stratus.
type dashboardState struct {
	Workflows []map[string]any `json:"workflows"`
}

// The workflow phases no longer gate writes: a reviewer's Write is allowed even when the
// server still reports a spec in verify. Only the architect rule denies.
func TestPhaseGuard_NoWorkflowPhaseBlocking(t *testing.T) {
	setDashboardState(t, dashboardState{
		Workflows: []map[string]any{
			{"id": "spec-a", "session_id": "session-a", "type": "spec", "phase": "verify"},
			{"id": "bug-x", "session_id": "session-a", "type": "bug", "phase": "review"},
		},
	})

	for _, ev := range []HookEvent{
		{ToolName: "Write", SessionID: "session-a", AgentType: "delivery-code-reviewer", ToolInput: map[string]any{"file_path": "/tmp/x.go"}},
		{ToolName: "Bash", SessionID: "session-a", AgentType: "delivery-code-reviewer", ToolInput: map[string]any{"command": "rm -rf build"}},
	} {
		if d := PhaseGuard(ev); !d.Continue {
			t.Errorf("%s %v: blocked with %q, want allow", ev.ToolName, ev.ToolInput, d.Reason)
		}
	}
}

func setDashboardState(t *testing.T, state dashboardState) {
	t.Helper()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/dashboard/state" {
			_ = json.NewEncoder(w).Encode(state)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/api/workflows/") {
			id, err := url.PathUnescape(strings.TrimPrefix(r.URL.Path, "/api/workflows/"))
			if err != nil {
				http.NotFound(w, r)
				return
			}
			for _, wf := range state.Workflows {
				if got, _ := wf["id"].(string); got == id {
					_ = json.NewEncoder(w).Encode(wf)
					return
				}
			}
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(server.Close)

	u, err := url.Parse(server.URL)
	if err != nil {
		t.Fatalf("parse server url: %v", err)
	}
	_, port, err := net.SplitHostPort(u.Host)
	if err != nil {
		t.Fatalf("split host/port: %v", err)
	}
	t.Setenv("STRATUS_PORT", port)
}

// Redirecting a stream to /dev/null discards it -- nothing reaches disk, so it is not a
// write. Measured live 2026-09-01: `grep -rn "..." --include=*.py uvo_rag_api/ 2>/dev/null
// | head -80` was denied twice to a reviewer in verify phase, because the write pattern
// " 2>" is tested BEFORE the read-only pattern "grep ". Same class as the `2>&1` inversion
// above, one step further: the fix there normalized descriptor duplication only.
func TestIsWriteBashCommandTreatsDevNullRedirectAsReadOnly(t *testing.T) {
	readOnly := []string{
		`grep -rn "MISSING_VALUE" --include=*.py uvo_rag_api/ tests/ 2>/dev/null | head -80`,
		"find . -name '*.go' 2>/dev/null",
		"cat missing.txt 2> /dev/null",
		"ls /nope &>/dev/null",
		"pytest -q >/dev/null 2>&1",
	}
	for _, cmd := range readOnly {
		if isWriteBashCommand(cmd) {
			t.Errorf("isWriteBashCommand(%q) = true, want false (/dev/null discards, it does not write)", cmd)
		}
	}

	// A redirect into a real FILE is still a write, /dev/null elsewhere or not.
	stillWrites := []string{
		"pytest -q > results.txt 2>/dev/null",
		"go build ./... 2>/dev/null > build.log",
		"echo hi >> /dev/null/notes.md",
	}
	for _, cmd := range stillWrites {
		if !isWriteBashCommand(cmd) {
			t.Errorf("isWriteBashCommand(%q) = false, want true (writes a file)", cmd)
		}
	}
}

// N3: "dd " matched the substring inside "add --detach", so a reviewer could not
// create the baseline worktree it needs to tell a regression from a pre-existing failure.
func TestIsWriteBashCommandWordBoundaries(t *testing.T) {
	tests := []struct {
		cmd  string
		want bool
	}{
		{"git worktree add --detach /tmp/baseline abc123", false},
		{"git worktree list", false},
		{"echo confirm", false},
		{"dd if=/dev/zero of=file", true},
		{"git add -A", true},
		{"git -C /repo commit -m x", true},
		{"rmdir olddir", true},
	}
	for _, tt := range tests {
		if got := isWriteBashCommand(tt.cmd); got != tt.want {
			t.Errorf("isWriteBashCommand(%q) = %v, want %v", tt.cmd, got, tt.want)
		}
	}
}

// `git merge-base` only reads history, but `merge` is in the git write list and matched
// on a word boundary ("merge-base"), denying a reviewer the ancestry check it needs.
func TestIsWriteBashCommandMergeBaseIsReadOnly(t *testing.T) {
	tests := []struct {
		cmd  string
		want bool
	}{
		{"git merge-base --is-ancestor abc123 def456 && echo ok", false},
		{"git -C /repo merge-base HEAD main", false},
		{"git merge feature", true},
		{"git -C /repo merge feature", true},
	}
	for _, tt := range tests {
		if got := isWriteBashCommand(tt.cmd); got != tt.want {
			t.Errorf("isWriteBashCommand(%q) = %v, want %v", tt.cmd, got, tt.want)
		}
	}
}

// A heredoc body is data fed to a program, not shell syntax: a `>` inside Python source
// (`missing_count>0`, `"->rewards"`) is not a redirect. The shell head still counts.
func TestIsWriteBashCommandIgnoresHeredocBody(t *testing.T) {
	tests := []struct {
		name string
		cmd  string
		want bool
	}{
		{"python comparison in body", "uv run python - <<'EOF'\nprint('missing_count>0')\nEOF", false},
		{"arrow in body", "python3 - <<EOF\nprint(\"->rewards\")\nEOF", false},
		{"redirect in head before heredoc", "cat > out.txt <<'EOF'\nhello\nEOF", true},
		{"redirect after heredoc", "python3 - <<'EOF'\nprint(1)\nEOF\necho x > out.txt", true},
		{"unterminated heredoc keeps head only", "python3 - <<'EOF'\nprint('a>b')", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := isWriteBashCommand(tt.cmd); got != tt.want {
				t.Errorf("isWriteBashCommand(%q) = %v, want %v", tt.cmd, got, tt.want)
			}
		})
	}
}

// A reviewer needs the session scratchpad for test logs; writes there are not repo writes.
func TestIsWriteBashCommandScratchpadWritesAreAllowed(t *testing.T) {
	sp := "/tmp/claude-1000/-home-martin-projects-app/6939f2e0-4a02/scratchpad"
	tests := []struct {
		name string
		cmd  string
		want bool
	}{
		{"mkdir and redirects", "mkdir -p " + sp + " && (uv run pytest -q > " + sp + "/t.log 2>&1; echo \"exit=$?\" >> " + sp + "/t.log)", false},
		{"redirect to nested file", "go test ./... > " + sp + "/out/go.log", false},
		{"tee into scratchpad", "go test ./... | tee " + sp + "/go.log", false},
		{"redirect outside scratchpad", "go test ./... > /tmp/other.log", true},
		{"scratchpad plus repo write", "echo x > " + sp + "/a; echo y > src/main.go", true},
		{"dotdot escapes scratchpad", "echo x > " + sp + "/../../../../etc/passwd", true},
		{"rm in scratchpad still a write", "rm -rf " + sp + "/old", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := isWriteBashCommand(tt.cmd); got != tt.want {
				t.Errorf("isWriteBashCommand(%q) = %v, want %v", tt.cmd, got, tt.want)
			}
		})
	}
}

// Measured live 2026-10-14: jsonb operators (`->>`), a date format (`MM-DD` read as `dd`) and
// `>` inside a quoted SQL string denied a read-only `docker exec ... psql` to a reviewer.
func TestIsWriteBashCommandQuotedAndOperatorTextIsReadOnly(t *testing.T) {
	tests := []struct {
		name string
		cmd  string
		want bool
	}{
		{"jsonb arrow operator", `psql -Atc "SELECT provenance->>'skill_version' FROM t"`, false},
		{"date format dd in quotes", `psql -Atc "SELECT to_char(created_at,'MM-DD HH24:MI') FROM t"`, false},
		{"dd in sh -c string", `docker exec db sh -c "psql -Atc \"SELECT to_char(c,'MM-DD')\""`, false},
		{"comparison in quoted sql", `psql -c "SELECT * FROM t WHERE n > 5" | head`, false},
		{"jsonb path operator", `psql -c "SELECT r #>> '{a,b}' FROM t"`, false},
		{"real dd still a write", "dd if=/dev/zero of=disk.img bs=1M", true},
		{"redirect after quoted arg", `echo "a" > out.txt`, true},
		{"rm inside quotes passed to sh -c", `sh -c "rm -rf build"`, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := isWriteBashCommand(tt.cmd); got != tt.want {
				t.Errorf("isWriteBashCommand(%q) = %v, want %v", tt.cmd, got, tt.want)
			}
		})
	}
}

const (
	wantKontrolaDenial    = "Kontrola nič nezapisuje. Nález opíš v správe; opraví ho Implementácia."
	wantDiagnostikaDenial = "Diagnostika zapisuje len vo svojej kópii projektu (isolation: worktree). " +
		"Výpis alebo test pridaj tam a test odovzdaj v správe ako text."
)

func TestPhaseGuard_KontrolaCannotWrite(t *testing.T) {
	root := t.TempDir()
	t.Setenv("CLAUDE_PROJECT_DIR", root)
	setDashboardState(t, dashboardState{})
	scratch := "/tmp/claude-1000/-home-martin-projects-app/6939f2e0-4a02/scratchpad"
	tmp := os.TempDir()

	cases := []struct {
		name    string
		tool    string
		input   map[string]any
		allowed bool
	}{
		{"Write", "Write", map[string]any{"file_path": filepath.Join(root, "x.go")}, false},
		{"Edit", "Edit", map[string]any{"file_path": filepath.Join(root, "x.go")}, false},
		{"Write in docs", "Write", map[string]any{"file_path": filepath.Join(root, "docs", "x.md")}, false},
		{"NotebookEdit", "NotebookEdit", map[string]any{"notebook_path": filepath.Join(root, "a.ipynb")}, false},
		{"go test", "Bash", map[string]any{"command": "go test ./..."}, true},
		{"go test to stderr", "Bash", map[string]any{"command": "go test ./... 2>&1 | tail -20"}, true},
		{"sed -i", "Bash", map[string]any{"command": "sed -i s/a/b/ x.go"}, false},
		{"redirect to a project file", "Bash", map[string]any{"command": "go test ./... > out.txt"}, false},
		{"redirect to the system temp directory", "Bash", map[string]any{"command": "go test ./... > " + tmp + "/out.txt"}, true},
		{"redirect to the temp directory, stderr too", "Bash", map[string]any{"command": "go test ./... > " + tmp + "/out.txt 2>&1"}, true},
		{"mkdir in the system temp directory", "Bash", map[string]any{"command": "mkdir -p " + tmp + "/kontrola-x"}, true},
		{"mkdir in the temp directory and one in the project", "Bash", map[string]any{"command": "mkdir " + tmp + "/a src"}, false},
		{"redirect that climbs out of the temp directory", "Bash", map[string]any{"command": "go test ./... > " + tmp + "/../x.txt"}, false},
		{"redirect to a sibling of the temp directory", "Bash", map[string]any{"command": "go test ./... > " + tmp + "foo/x.txt"}, false},
		{"redirect to a temp file and a project file", "Bash", map[string]any{"command": "go test ./... > " + tmp + "/o.txt > out.txt"}, false},
		{"redirect into the project when it lives under the temp directory", "Bash", map[string]any{"command": "go test ./... > " + filepath.Join(root, "out.txt")}, false},
		{"redirect to the scratchpad", "Bash", map[string]any{"command": "go test ./... > " + scratch + "/out.txt"}, true},
		{"git commit", "Bash", map[string]any{"command": "git commit -am x"}, false},
		{"Read", "Read", map[string]any{"file_path": filepath.Join(root, "x.go")}, true},
	}
	for _, c := range cases {
		d := PhaseGuard(HookEvent{ToolName: c.tool, AgentType: "kontrola", Cwd: root, ToolInput: c.input})
		if d.Continue != c.allowed {
			t.Errorf("%s: allowed=%v, want %v (%s)", c.name, d.Continue, c.allowed, d.Reason)
		}
		if !c.allowed && d.Reason != wantKontrolaDenial {
			t.Errorf("%s: reason = %q, want %q", c.name, d.Reason, wantKontrolaDenial)
		}
	}
}

// gitRepoWithWorktree builds a repository with one commit and a second worktree next to it.
func gitRepoWithWorktree(t *testing.T) (root, worktree string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	base := t.TempDir()
	root = filepath.Join(base, "project")
	worktree = filepath.Join(base, "project-diag")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	git := func(args ...string) {
		t.Helper()
		out, err := exec.Command("git", append([]string{"-C", root}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	git("init", "-q")
	git("-c", "user.email=t@t", "-c", "user.name=t", "commit", "-q", "--allow-empty", "-m", "init")
	git("worktree", "add", "-q", "-b", "diag", worktree)
	return root, worktree
}

func TestPhaseGuard_DiagnostikaWritesOnlyInItsWorktree(t *testing.T) {
	root, worktree := gitRepoWithWorktree(t)
	other := t.TempDir()
	if out, err := exec.Command("git", "-C", other, "init", "-q").CombinedOutput(); err != nil {
		t.Fatalf("git init: %v\n%s", err, out)
	}
	t.Setenv("CLAUDE_PROJECT_DIR", root)
	setDashboardState(t, dashboardState{})

	cases := []struct {
		name    string
		tool    string
		cwd     string
		input   map[string]any
		allowed bool
	}{
		{"Write in the worktree", "Write", worktree, map[string]any{"file_path": filepath.Join(worktree, "dbg_test.go")}, true},
		{"Write in a new subdirectory of the worktree", "Write", worktree, map[string]any{"file_path": filepath.Join(worktree, "new", "dbg.go")}, true},
		{"Edit in the worktree", "Edit", worktree, map[string]any{"file_path": filepath.Join(worktree, "a.go")}, true},
		{"NotebookEdit in the worktree", "NotebookEdit", worktree, map[string]any{"notebook_path": filepath.Join(worktree, "a.ipynb")}, true},
		{"Write in the project", "Write", worktree, map[string]any{"file_path": filepath.Join(root, "x.go")}, false},
		{"Write that climbs out of the worktree", "Write", worktree, map[string]any{"file_path": filepath.Join(worktree, "..", "project", "x.go")}, false},
		{"Write in another repository", "Write", worktree, map[string]any{"file_path": filepath.Join(other, "x.go")}, false},
		{"Write outside any repository", "Write", worktree, map[string]any{"file_path": "/tmp/x.go"}, false},
		{"Bash redirect, cwd in the worktree", "Bash", worktree, map[string]any{"command": "echo x > dbg.txt"}, true},
		{"Bash heredoc, cwd in the worktree", "Bash", worktree, map[string]any{"command": "cat > dbg.go <<'EOF'\npackage x\nEOF"}, true},
		{"Bash mkdir, cwd in the worktree", "Bash", worktree, map[string]any{"command": "mkdir -p sub/dir && echo x > sub/dir/a.txt"}, true},
		{"Bash redirect, cwd in the project", "Bash", root, map[string]any{"command": "echo x > dbg.txt"}, false},
		{"Bash redirect into the project, cwd in the worktree", "Bash", worktree, map[string]any{"command": "echo x > " + filepath.Join(root, "dbg.txt")}, false},
		{"Bash redirect that climbs out, cwd in the worktree", "Bash", worktree, map[string]any{"command": "echo x > ../project/dbg.txt"}, false},
		{"Bash rm, cwd in the worktree", "Bash", worktree, map[string]any{"command": "rm -rf build"}, false},
		{"Bash git commit, cwd in the worktree", "Bash", worktree, map[string]any{"command": "git commit -am x"}, false},
		{"Bash redirect to the system temp directory, cwd in the project", "Bash", root, map[string]any{"command": "go test ./... > " + os.TempDir() + "/out.txt"}, true},
		{"Bash read in the project", "Bash", root, map[string]any{"command": "go test ./... 2>&1 | tail"}, true},
	}
	for _, c := range cases {
		d := PhaseGuard(HookEvent{ToolName: c.tool, AgentType: "diagnostika", Cwd: c.cwd, ToolInput: c.input})
		if d.Continue != c.allowed {
			t.Errorf("%s: allowed=%v, want %v (%s)", c.name, d.Continue, c.allowed, d.Reason)
		}
		if !c.allowed && d.Reason != wantDiagnostikaDenial {
			t.Errorf("%s: reason = %q, want %q", c.name, d.Reason, wantDiagnostikaDenial)
		}
	}
}

func TestPhaseGuard_NavrhAPlanDocsOnly(t *testing.T) {
	root := t.TempDir()
	t.Setenv("CLAUDE_PROJECT_DIR", root)
	setDashboardState(t, dashboardState{})

	for path, allowed := range map[string]bool{
		"docs/plans/x.md": true,
		"main.go":         false,
		"docs/x.go":       false,
	} {
		d := PhaseGuard(HookEvent{
			ToolName: "Write", AgentType: "navrh-a-plan", Cwd: root,
			ToolInput: map[string]any{"file_path": filepath.Join(root, path)},
		})
		if d.Continue != allowed {
			t.Errorf("Write %s: allowed=%v, want %v (%s)", path, d.Continue, allowed, d.Reason)
		}
		if !allowed && !strings.HasPrefix(d.Reason, "navrh-a-plan writes only Markdown design docs") {
			t.Errorf("Write %s: reason = %q", path, d.Reason)
		}
	}
}

// The delivery-* architects are gone; their names carry no rule any more.
func TestPhaseGuard_OldDeliveryArchitectNoLongerSpecial(t *testing.T) {
	root := t.TempDir()
	t.Setenv("CLAUDE_PROJECT_DIR", root)
	setDashboardState(t, dashboardState{})

	for _, agent := range []string{"delivery-system-architect", "delivery-strategic-architect", "delivery-code-reviewer"} {
		d := PhaseGuard(HookEvent{
			ToolName: "Write", AgentType: agent, Cwd: root,
			ToolInput: map[string]any{"file_path": filepath.Join(root, "main.go")},
		})
		if !d.Continue {
			t.Errorf("%s: blocked with %q, want allow", agent, d.Reason)
		}
	}
}

func TestPhaseGuard_ImplementaciaAndLeadWriteFreely(t *testing.T) {
	root := t.TempDir()
	t.Setenv("CLAUDE_PROJECT_DIR", root)
	setDashboardState(t, dashboardState{})

	for _, agent := range []string{"implementacia", ""} {
		for _, ev := range []HookEvent{
			{ToolName: "Write", ToolInput: map[string]any{"file_path": filepath.Join(root, "main.go")}},
			{ToolName: "Bash", ToolInput: map[string]any{"command": "rm -rf build"}},
		} {
			ev.AgentType, ev.Cwd = agent, root
			if d := PhaseGuard(ev); !d.Continue {
				t.Errorf("agent %q %s: blocked with %q, want allow", agent, ev.ToolName, d.Reason)
			}
		}
	}
}

// Only kontrola and diagnostika may send output to the system temp directory; the docs-only
// rule of navrh-a-plan is unchanged.
func TestPhaseGuard_NavrhAPlanTempRedirectStillDenied(t *testing.T) {
	root := t.TempDir()
	t.Setenv("CLAUDE_PROJECT_DIR", root)
	setDashboardState(t, dashboardState{})

	d := PhaseGuard(HookEvent{
		ToolName: "Bash", AgentType: "navrh-a-plan", Cwd: root,
		ToolInput: map[string]any{"command": "go test ./... > " + os.TempDir() + "/out.txt"},
	})
	if d.Continue {
		t.Error("navrh-a-plan redirected into the temp directory, want deny")
	}
}

// Probes from the task 4 review: Bash commands that write a project file although each looks
// like a plain test run, listing or git read.
func TestPhaseGuard_KontrolaBashWriteProbes(t *testing.T) {
	root := t.TempDir()
	t.Setenv("CLAUDE_PROJECT_DIR", root)
	setDashboardState(t, dashboardState{})

	denied := []string{
		// a no-space redirect behind a read-only word
		"go test ./... ; echo hi>foo.go",
		"go test ./... && echo x >foo.go",
		"ls ; echo x>foo.go",
		"cat a>b.go",
		"echo hi>foo.go",
		// a target the hook cannot resolve
		"echo x > $PWD/x.go",
		"echo x > \"$(pwd)/x.go\"",
		"echo x > ~/x.go",
		"mkdir $HOME/x",
		// write verbs that are not redirects
		"git checkout -- a.go", "git restore a.go", "git stash", "git stash pop", "git clean -fd",
		"git apply x.diff", "git am x.patch", "git revert HEAD", "git -C /somewhere checkout -- a.go",
		"git reset --hard", "git commit -am x", "git merge main", "git rebase main", "git cherry-pick abc",
		"git rm a.go", "git mv a.go b.go", "git add .",
		"gofmt -w a.go", "goimports -w a.go", "go fmt ./...", "go mod tidy", "go generate ./...",
		"patch -p1 < x.diff", "sort -o a.go a.go", "curl -o a.go http://x", "curl -O http://x/a.go",
		"curl --output a.go http://x", "wget http://x/a.go", "ln -s a b", "truncate -s 0 a.go",
		"dd if=/dev/zero of=a.go", "install a b", "rsync -a a/ b/", "tar xf a.tar", "tar -xzf a.tgz",
		"unzip a.zip", "npm install", "pnpm add x", "yarn add x", "npm ci",
		"prettier --write .", "eslint --fix .", "ruff check --fix .", "black .", "go build -o bin/x ./cmd/x",
		"sed -i s/a/b/ x.go", "sed -ni s/a/b/p x.go",
		// deletes and ref or index changes
		"find . -name x -delete", "unlink f", "shred f", "git branch -f x", "git branch -D x",
		"git branch -d x", "git branch --delete x", "git update-ref refs/heads/x HEAD", "git tag -d v1",
		"git worktree remove x", "git update-index --assume-unchanged f", "git read-tree HEAD",
		"git --no-pager stash", "git stash -u", "unzip a.zip", "unzip -d out a.zip",
		// a stash a line break or comment cannot hide
		"git stash\ngo test ./...", "go test ./...\ngit stash\ngo test ./...", "git stash # x", "git stash\r\nls",
		"git stash push -m x", "git stash pop",
		// creating a tag, changing a branch's upstream
		"git tag v1", "git tag -- v1 HEAD", "git branch -u origin/x", "git branch --set-upstream-to=origin/x",
		"git branch --unset-upstream",
		// a hard verb after a prefix is still in command position
		"sudo unlink f", "FOO=1 shred f", "cd sub && unlink f", "echo x | xargs unlink", "\\unlink f", "$(unlink f)",
		"if git branch -D x; then ls; fi",
		// a git verb followed directly by an operator
		"git stash;ls", "git stash&&ls", "git stash|cat", "(git stash)", "cd x;git stash;go test ./...",
		"git stash<x", "git pull;ls", "git merge&&ls", "patch<x.diff", "git worktree prune;ls", "(git worktree prune)",
		// a hard verb behind a prefix that takes arguments
		"sudo -u root unlink f", "timeout 5 unlink f", "nice -n 10 shred f", "env -u X unlink f",
		"xargs -I {} unlink {}",
		// --help that the command itself does not ask for
		"find . -name x -delete --help", "unlink f # --help", "unlink f --help",
	}
	for _, cmd := range denied {
		d := PhaseGuard(HookEvent{ToolName: "Bash", AgentType: "kontrola", Cwd: root, ToolInput: map[string]any{"command": cmd}})
		if d.Continue {
			t.Errorf("%q: allowed, want deny", cmd)
		} else if d.Reason != wantKontrolaDenial {
			t.Errorf("%q: reason = %q", cmd, d.Reason)
		}
	}

	allowed := []string{
		"go test ./...", "go test ./... 2>&1 | tail -20", "go test ./hooks/ -run TestX -count=1", "npm test", "npx vitest run",
		"pytest -q", "go vet ./...", "git diff", "git diff --stat | head", "git log --oneline -5", "git show HEAD",
		"git status", "git status --short", "git worktree add --detach /tmp/baseline abc123",
		"black --check .", "curl -s http://x/api -o /dev/null", "tar tf a.tar", "git log --patch -1",
		"grep -rn \"a>b\" .", "jq '.a > 3' f.json", "go test ./... 2>/dev/null",
		"go build ./...", "ls -ln", "git merge-base HEAD main",
		// a git verb that is only a later word, or a read of a verb that also writes
		"git stash list", "git stash show -p", "git --no-pager log --grep restore", "git checkout-index --help",
		"git --no-pager log --grep add", "git log --grep=checkout", "go test ./... | tee /dev/null", "unzip -l a.zip",
		"git branch", "git branch -a", "git branch --list 'v*'", "git tag -l", "git worktree list",
		"find . -name '*.go' -print",
		// a hard verb as an argument or a help request, a tag listing
		"grep -rn unlink .", "echo shred", "git update-index --help", "git branch --help", "git tag", "git tag -l",
		"git tag --list", "git tag --contains abc123", "git tag -l 'v*'", "git tag --points-at HEAD",
		"git tag --sort=-creatordate", "git stash list", "git stash show -p", "git stash list | head",
		// a stash read followed directly by an operator, a sort key that starts with a dash
		"git stash list;go test ./...", "git stash show -p|head",
		"git tag --sort -creatordate", "git branch --sort -committerdate",
		// a prefix with arguments in front of a read, a command's own --help
		"timeout 60 go test ./...", "nice -n 10 grep -rn shred .", "sudo -u root grep -rn unlink .",
		"unlink --help", "git -C sub branch --help",
	}
	for _, cmd := range allowed {
		d := PhaseGuard(HookEvent{ToolName: "Bash", AgentType: "kontrola", Cwd: root, ToolInput: map[string]any{"command": cmd}})
		if !d.Continue {
			t.Errorf("%q: denied (%s), want allow", cmd, d.Reason)
		}
	}
}

func TestPhaseGuard_DiagnostikaBashWriteProbes(t *testing.T) {
	root, worktree := gitRepoWithWorktree(t)
	t.Setenv("CLAUDE_PROJECT_DIR", root)
	setDashboardState(t, dashboardState{})

	cases := []struct {
		cmd, cwd string
		allowed  bool
	}{
		// a no-space redirect behind a read-only word aimed at the project
		{"ls ; echo x>" + root + "/f", worktree, false},
		{"go test ./... && echo x >" + root + "/f", worktree, false},
		{"ls ; echo x>dbg.txt", worktree, true},
		{"go test ./... && echo x >dbg.txt", worktree, true},
		{"cat a>../project/b.go", worktree, false},
		// targets the hook cannot resolve
		{"echo x > $PWD/../project/x", worktree, false},
		{"echo x > ${PWD}/../project/x", worktree, false},
		{"echo x > ~/x", worktree, false},
		{"echo x > $CLAUDE_PROJECT_DIR/x", worktree, false},
		{"echo x > \"$(pwd)/../project/x\"", worktree, false},
		{"echo x > `pwd`/../project/x", worktree, false},
		{"mkdir $PWD/../project/new", worktree, false},
		{"mkdir \"../project/new\"", worktree, false},
		{"mkdir -p sub/dir", worktree, true},
		// write verbs: fine in the worktree, never aimed outside it
		{"git checkout -- a.go", worktree, true},
		{"git restore a.go", worktree, true},
		{"git stash", worktree, true},
		{"gofmt -w a.go", worktree, true},
		{"go mod tidy", worktree, true},
		{"go build -o bin/x ./cmd/x", worktree, true},
		{"git -C " + worktree + " restore a.go", worktree, true},
		{"git -C " + root + " checkout -- f", worktree, false},
		{"git -C ../project checkout -- f", worktree, false},
		{"git --work-tree=" + root + " checkout -- f", worktree, false},
		{"git --git-dir=" + root + "/.git checkout .", worktree, false},
		{"git --git-dir " + root + "/.git restore .", worktree, false},
		{"GIT_DIR=" + root + "/.git git checkout .", worktree, false},
		{"git -C $PWD/../project checkout -- f", worktree, false},
		{"git checkout -- a.go", root, false},
		{"gofmt -w a.go", root, false},
		{"git checkout -- a.go; echo x > " + worktree + "/a", root, false},
		// a write verb may not name a path outside the worktree
		{"gofmt -w " + root + "/a.go", worktree, false},
		{"sed -ni s/a/b/p " + root + "/a.go", worktree, false},
		{"sed -n -i s/a/b/ " + root + "/a.go", worktree, false},
		{"curl -o " + root + "/a.go http://x", worktree, false},
		{"patch " + root + "/a.go < x.diff", worktree, false},
		{"sort -o " + root + "/a.go " + root + "/a.go", worktree, false},
		{"go fmt " + root + "/...", worktree, false},
		{"git checkout HEAD -- " + root + "/a.go", worktree, false},
		{"gofmt -w ../project/a.go", worktree, false},
		{"gofmt -w " + worktree + "/../project/a.go", worktree, false},
		{"gofmt -w a.go " + root + "/b.go", worktree, false},
		{"gofmt -w $F", worktree, false},
		{"git checkout -- a.go && gofmt -w " + root + "/b.go", worktree, false},
		{"gofmt -w " + worktree + "/a.go", worktree, true},
		{"gofmt -w ./...", worktree, true},
		{"go fmt ./...", worktree, true},
		{"git checkout --detach abc123", worktree, true},
		{"curl -o dbg.json http://x/../y", worktree, true},
		{"curl -o /tmp/o.json http://x", worktree, true},
		{"echo x > /tmp/o", worktree, true},
		{"gofmt -w a.go 2>/dev/null", worktree, true},
		// a cd out of the worktree in a command that writes
		{"cd " + root + " && git checkout -- f", worktree, false},
		{"cd .. && git checkout .", worktree, false},
		{"cd " + root + " && echo x > f", worktree, false},
		{"cd && git checkout .", worktree, false},
		{"pushd " + root + "; gofmt -w a.go", worktree, false},
		{"cd -P " + root + " && git checkout -- f", worktree, false},
		{"cd -- " + root + " && git checkout -- f", worktree, false},
		{"cd -L -- " + root + " && git checkout -- f", worktree, false},
		{"\\cd " + root + " && git checkout -- f", worktree, false},
		{"cd -e -@ " + root + " && git checkout -- f", worktree, false},
		{"cd -P && git checkout -- f", worktree, false},
		{"cd -P sub && git checkout -- f", worktree, true},
		{"cd -- sub && git checkout -- f", worktree, true},
		{"cd sub && git checkout -- f", worktree, true},
		{"cd " + worktree + " && gofmt -w a.go", root, false},
		{"cd " + root + " && git log --oneline", worktree, true},
		// branch and ref changes are never the worktree's own
		{"git branch -D x", worktree, false},
		{"git update-ref refs/heads/x HEAD", worktree, false},
		{"git branch -a", worktree, true},
		// a write verb followed directly by an operator, a hard verb behind a prefix with arguments
		{"git stash;ls", root, false},
		{"git pull;ls", root, false},
		{"git stash;ls", worktree, true},
		{"timeout 5 unlink f", worktree, false},
		// reads stay allowed
		{"git -C " + root + " log --oneline -3", worktree, true},
		{"git diff", root, true},
		{"go test ./... 2>&1 | tail", root, true},
	}
	for _, c := range cases {
		d := PhaseGuard(HookEvent{ToolName: "Bash", AgentType: "diagnostika", Cwd: c.cwd, ToolInput: map[string]any{"command": c.cmd}})
		if d.Continue != c.allowed {
			t.Errorf("%q (cwd %s): allowed=%v, want %v (%s)", c.cmd, filepath.Base(c.cwd), d.Continue, c.allowed, d.Reason)
		} else if !c.allowed && d.Reason != wantDiagnostikaDenial {
			t.Errorf("%q: reason = %q", c.cmd, d.Reason)
		}
	}
}

// navrh-a-plan keeps its docs-only rule, but a target the shell expands is not a docs path.
func TestPhaseGuard_NavrhAPlanUnresolvableTargetDenied(t *testing.T) {
	root := t.TempDir()
	t.Setenv("CLAUDE_PROJECT_DIR", root)
	setDashboardState(t, dashboardState{})

	for cmd, allowed := range map[string]bool{
		"cat > docs/plans/x.md <<'EOF'\nx\nEOF":      true,
		"cat > $PWD/docs/plans/x.md <<'EOF'\nx\nEOF": false,
		"cat > ~/docs/plans/x.md <<'EOF'\nx\nEOF":    false,
	} {
		d := PhaseGuard(HookEvent{ToolName: "Bash", AgentType: "navrh-a-plan", Cwd: root, ToolInput: map[string]any{"command": cmd}})
		if d.Continue != allowed {
			t.Errorf("%q: allowed=%v, want %v (%s)", cmd, d.Continue, allowed, d.Reason)
		}
	}
}

// TestPhaseGuard_BlocksAnApprovalCallInEverySession: only the user approves a plan or answers a
// wait, so a Bash call to those endpoints is blocked whoever makes it; reading a flow is not.
func TestPhaseGuard_BlocksAnApprovalCallInEverySession(t *testing.T) {
	const approve = `curl -s -X POST http://localhost:41777/api/flows/f1/approve -d '{}'`
	const want = "Schválenie a povolenia dáva len používateľ: v termináli, cez Remote Control alebo v okne Stratusu."
	for _, agent := range []string{"", "implementacia"} {
		d := PhaseGuard(HookEvent{HookEventName: "PreToolUse", ToolName: "Bash", SessionID: "s1", AgentType: agent,
			ToolInput: map[string]any{"command": approve}})
		if d.Continue || d.Reason != want {
			t.Errorf("agent %q: decision = %+v, want blocked with %q", agent, d, want)
		}
	}
	d := PhaseGuard(HookEvent{HookEventName: "PreToolUse", ToolName: "Bash", SessionID: "s1",
		ToolInput: map[string]any{"command": "curl -s http://localhost:41777/api/flows/f1"}})
	if !d.Continue {
		t.Errorf("reading a flow: blocked with %q, want allow", d.Reason)
	}
}
