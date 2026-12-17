package hooks

import (
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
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
