#!/usr/bin/env bash
# Headless end-to-end check of the flow (no model calls). It builds the stratus binary, starts a
# server in a throwaway project (own port, own data dir), plays one flow of Superpowers events
# through the real `stratus hook agent_activity` (the hook payloads Claude Code would send) and
# the flow API, and asserts what the dashboard would show:
#
#   flow_start -> brainstorming -> spec written -> writing-plans -> plan written (2 tasks)
#   -> subagent-driven-development -> ledger with both tasks complete -> rm -rf <workspace>
#   -> finishing-a-development-branch -> `gh pr create`
#
# Expected: the flow is done with outcome pr, 2/2 tasks, the steps clarify/plan/implement/finish
# done, the session_start hook offers mcp__stratus__flow_start (and no register_workflow), and a
# wiki page with metadata source workflow:<flow id> appears within 10 s.
#
# Needs bash, curl, jq and go. Touches nothing but its own temp dir and the server it starts.
# Usage: bash scripts/flow-smoke.sh   (prints OK on success, exits non-zero on the first failure)
set -euo pipefail

repo=$(cd "$(dirname "$0")/.." && pwd)
work=$(mktemp -d)
server_pid=""
cleanup() {
	if [ -n "$server_pid" ]; then
		kill "$server_pid" 2>/dev/null || true
		for _ in $(seq 1 50); do # up to 5 s for a clean shutdown
			kill -0 "$server_pid" 2>/dev/null || break
			sleep 0.1
		done
		if kill -0 "$server_pid" 2>/dev/null; then
			echo "flow-smoke: server $server_pid did not stop, sending SIGKILL" >&2
			kill -9 "$server_pid" 2>/dev/null || true
		fi
		wait "$server_pid" 2>/dev/null || true
	fi
	rm -rf "$work"
}
trap cleanup EXIT
trap 'exit 130' INT TERM

fail() { # fail <what> [json]
	echo "FAIL: $1" >&2
	if [ -n "${2:-}" ]; then echo "$2" >&2; fi
	if [ -f "$work/server.log" ]; then
		echo "--- server log (tail) ---" >&2
		tail -n 20 "$work/server.log" >&2
	fi
	exit 1
}

for tool in curl jq go; do
	command -v "$tool" >/dev/null || { echo "FAIL: $tool is required" >&2; exit 1; }
done

# free port: the first one in the range nothing listens on
port=""
for _ in $(seq 1 50); do
	candidate=$((RANDOM % 20000 + 30000))
	if ! (exec 3<>"/dev/tcp/127.0.0.1/$candidate") 2>/dev/null; then
		port=$candidate
		break
	fi
done
[ -n "$port" ] || fail "no free port found"

proj="$work/project"
mkdir -p "$proj/docs/superpowers/specs" "$proj/docs/superpowers/plans" "$work/data"
printf '{"port": %s, "data_dir": "%s/data"}\n' "$port" "$work" >"$proj/.stratus.json"

go build -C "$repo" -o "$work/stratus" ./cmd/stratus

# A clean environment: no Claude Code session variables, no port of another server, and a PATH
# without docker (and without vexor) so this server never touches the shared speech-to-text
# container of the machine.
mkdir -p "$work/nobin"
clean_env() {
	env -i PATH="$work/nobin" HOME="${HOME:-$work}" STRATUS_PORT="$port" STRATUS_DATA_DIR="$work/data" "$@"
}

# exec, so that $! is the server itself and not a wrapper shell that the kill would miss
(cd "$proj" && exec env -i PATH="$work/nobin" HOME="${HOME:-$work}" STRATUS_PORT="$port" STRATUS_DATA_DIR="$work/data" \
	"$work/stratus" serve >"$work/server.log" 2>&1) &
server_pid=$!

api="http://127.0.0.1:$port"
up=""
for _ in $(seq 1 100); do
	if curl -sf "$api/api/flows?status=all" >/dev/null 2>&1; then up=1; break; fi
	kill -0 "$server_pid" 2>/dev/null || fail "the server exited at startup"
	sleep 0.2
done
[ -n "$up" ] || fail "the server did not answer on $api"

session="smoke-$$"

# hook <json>: run one PostToolUse payload through the real hook, from the project directory
hook() {
	(cd "$proj" && printf '%s' "$1" | clean_env "$work/stratus" hook agent_activity >/dev/null)
}
skill_event() { # skill_event <skill>
	jq -nc --arg s "$session" --arg c "$proj" --arg k "$1" \
		'{session_id:$s, cwd:$c, hook_event_name:"PostToolUse", tool_name:"Skill", tool_input:{skill:$k, args:""}}'
}
write_event() { # write_event <abs path> (the file must exist already)
	jq -nc --arg s "$session" --arg c "$proj" --arg p "$1" --rawfile body "$1" \
		'{session_id:$s, cwd:$c, hook_event_name:"PostToolUse", tool_name:"Write", tool_input:{file_path:$p, content:$body}}'
}
bash_event() { # bash_event <command>
	jq -nc --arg s "$session" --arg c "$proj" --arg m "$1" \
		'{session_id:$s, cwd:$c, hook_event_name:"PostToolUse", tool_name:"Bash", tool_input:{command:$m}}'
}
flow_json() { curl -sf "$api/api/flows/$flow_id"; }

# 1. flow_start
started=$(curl -s -X POST "$api/api/flows" -H 'Content-Type: application/json' \
	-d "$(jq -nc --arg s "$session" '{title:"Smoke feature", reason:"end-to-end check", session_id:$s, steps:["clarify","plan","implement","finish"]}')") ||
	fail "POST /api/flows failed"
flow_id=$(jq -r '.id // empty' <<<"$started")
[ -n "$flow_id" ] || fail "flow_start returned no id" "$started"

# 2. brainstorming, the spec
hook "$(skill_event superpowers:brainstorming)"
spec="$proj/docs/superpowers/specs/2026-12-17-smoke-design.md"
printf '# Smoke design\n\nA tiny feature to prove the flow.\n' >"$spec"
hook "$(write_event "$spec")"

# 3. writing-plans, the plan with two tasks
hook "$(skill_event superpowers:writing-plans)"
plan="$proj/docs/superpowers/plans/2026-12-17-smoke.md"
cat >"$plan" <<'EOF'
# Smoke Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development.

**Goal:** Prove the flow.

---

### Task 1: Add the parser

- [ ] **Step 1: Write the failing test**

### Task 2: Wire the parser in

- [ ] **Step 1: Write the failing test**
EOF
hook "$(write_event "$plan")"

# 4. subagent-driven-development, the ledger with both tasks complete
hook "$(skill_event superpowers:subagent-driven-development)"
ws="$proj/.superpowers/sdd/2026-12-17-smoke"
mkdir -p "$ws"
ledger="$ws/progress.md"
cat >"$ledger" <<'EOF'
# SDD ledger — plan: docs/superpowers/plans/2026-12-17-smoke.md

Task 1: complete (commits a1b2c3d..e4f5a6b, review clean)
Task 2: Ruling: keep the existing error type
Task 2: complete (commits 1234abc..9f8e7d6, review clean)
EOF
hook "$(write_event "$ledger")"

# 5. the executor deletes the workspace after a clean final review (really, as it does)
rm -rf "$ws"
hook "$(bash_event "rm -rf $ws")"

# 6. finish: the branch skill, then a pull request
hook "$(skill_event superpowers:finishing-a-development-branch)"
hook "$(bash_event 'gh pr create --title "Smoke" --body "end-to-end check"')"

# assertions on the flow
flow=$(flow_json) || fail "GET /api/flows/$flow_id failed"
check() { # check <what> <jq filter that must be true>
	jq -e "$2" <<<"$flow" >/dev/null || fail "$1" "$flow"
}
check "flow status is done" '.status == "done"'
check "flow outcome is pr" '.outcome == "pr"'
check "flow has 2 tasks" '(.tasks | length) == 2'
check "both tasks are done" '[.tasks[] | select(.status == "done")] | length == 2'
for step in clarify plan implement finish; do
	check "step $step is done" "[.steps[] | select(.key == \"$step\" and .status == \"done\")] | length == 1"
done

# the session_start hook points at the flow tool and not at the removed workflow tool
ctx=$(cd "$proj" && jq -nc --arg s "$session-new" --arg c "$proj" \
	'{session_id:$s, cwd:$c, hook_event_name:"SessionStart", source:"startup"}' |
	clean_env "$work/stratus" hook session_start) || fail "hook session_start failed"
grep -q 'mcp__stratus__flow_start' <<<"$ctx" || fail "session_start output lacks mcp__stratus__flow_start" "$ctx"
if grep -q 'register_workflow' <<<"$ctx"; then
	fail "session_start output still mentions register_workflow" "$ctx"
fi

# the wiki page of the ended flow, written in the background
page=""
for _ in $(seq 1 50); do
	pages=$(curl -sf "$api/api/wiki/pages?limit=200" || true)
	page=$(jq -c --arg src "workflow:$flow_id" '[.pages[]? | select(.metadata.source == $src)] | first // empty' <<<"${pages:-{\}}" 2>/dev/null || true)
	[ -n "$page" ] && break
	sleep 0.2
done
[ -n "$page" ] || fail "no wiki page with source workflow:$flow_id within 10 s" "${pages:-}"

echo OK
