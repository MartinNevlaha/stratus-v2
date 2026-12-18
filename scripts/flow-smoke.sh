#!/usr/bin/env bash
# Headless end-to-end check of the flow (no model calls). It builds the stratus binary, starts a
# server in a throwaway project (own port, own data dir), plays one flow of Superpowers events
# through the real `stratus hook agent_activity` (the hook payloads Claude Code would send) and
# the flow API, and asserts what the dashboard would show:
#
#   flow_start -> brainstorming -> spec written -> writing-plans -> plan written (2 tasks)
#   -> approval -> subagent-driven-development -> ledger with task 1 complete
#   -> ledger with both tasks complete -> rm -rf <workspace>
#   -> finishing-a-development-branch -> `gh pr create`
#
# Expected: the flow is done with outcome pr, 2/2 tasks, the steps clarify/plan/implement/finish
# done, the session_start hook offers mcp__stratus__flow_start (and no register_workflow), and a
# wiki page with metadata source workflow:<flow id> appears within 10 s.
#
# It also checks the plan's difficulty lines (one task without), the difficulty override and the
# plan approval (a second approval conflicts), and the waits: a question held for a connected
# dashboard (a raw WebSocket client) and answered through the API, the same question without a
# dashboard handed back to the terminal, and a permission request opened and closed by hooks.
#
# Stage 4a: the roles table (GET/PUT /api/roles, the project layer), rule 1 (the agent_guard hook),
# rule 2 (phase_guard for kontrola) and rule 3 (release_guard: ask in the terminal, a hold released
# through the API, a hold with no dashboard window). The global roles table lives in the temp dir
# (XDG_CONFIG_HOME), and the `stratus serve` processes of the machine are listed before and after
# to show that none of them was touched.
#
# Stage 4b: the Koordinátor. The temp project is a git repository with an ignored .env that
# .worktreeinclude names, and the server's PATH holds only git and a fake claude, which records
# how it was started and sleeps (no model call). The approval starts the Koordinátor; the script
# checks its terminal, the fake's working directory (the flow worktree), arguments and environment,
# the copied .env, the coordinator and worktree on the flow, the 409 of a second start, agent_guard
# in a Koordinátor session and the 3 reminders of coordinator_stop while a plan task is open. It
# closes the Koordinátor's terminal through the API before the server stops.
#
# Stage 5: voice mode. GET/PUT /api/config/voice (a silence under 300 ms is a 400, keys are
# write-only and show as has_key), POST /api/voice/speech with no speech model (503), a spoken
# sentence recorded through POST /api/voice/sentences and the `voice_prompt` hook that adds the
# brief-answer instruction to that prompt only, and GET /api/workflow-agents?session_id=. No
# speech or transcription endpoint is called.
#
# Needs bash, curl, jq, git and go. Touches nothing but its own temp dir and the server it starts.
# Usage: bash scripts/flow-smoke.sh   (prints OK on success, exits non-zero on the first failure)
set -euo pipefail

repo=$(cd "$(dirname "$0")/.." && pwd)
work=$(mktemp -d)
# the servers of the machine, to prove at the end that this script left them alone
serves_before=$(pgrep -f 'stratus serve' | sort -n || true)
server_pid=""
ws_pid=""
port=""
# close_terminals closes every terminal of this script's server through its API. A terminal
# outlives its server, so the Koordinátor's is closed before the server stops.
close_terminals() {
	[ -n "$port" ] || return 0
	local ids id
	ids=$(curl -sf "http://127.0.0.1:$port/api/terminals" 2>/dev/null | jq -r '.terminals[]?.id' 2>/dev/null) || true
	for id in $ids; do
		curl -s -o /dev/null -X DELETE "http://127.0.0.1:$port/api/terminals/$id" || true
	done
}
cleanup() {
	if [ -n "$ws_pid" ]; then kill "$ws_pid" 2>/dev/null || true; wait "$ws_pid" 2>/dev/null || true; fi
	if [ -n "$server_pid" ]; then
		close_terminals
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

for tool in curl jq go python3 git; do
	command -v "$tool" >/dev/null || { echo "FAIL: $tool is required" >&2; exit 1; }
done

# free port: the first one in the range nothing listens on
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
# voice.tts_model is empty on purpose: the settings API refuses an empty model, so only a file can
# leave the speech endpoint unconfigured (POST /api/voice/speech answers 503 until it is set).
printf '{"port": %s, "data_dir": "%s/data", "voice": {"tts_model": ""}}\n' "$port" "$work" >"$proj/.stratus.json"

# The project is a git repository: the Koordinátor's worktree is made from its HEAD, and
# .worktreeinclude names the ignored .env that the worktree gets a copy of. No user or system git
# configuration takes part.
project_git() {
	GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1 git -C "$proj" -c user.name=flow-smoke -c user.email=flow-smoke@example.invalid "$@"
}
printf '.env\n' >"$proj/.gitignore"
printf '.env\n' >"$proj/.worktreeinclude"
printf 'SMOKE_TOKEN=local\n' >"$proj/.env"
project_git init -q -b main
project_git add .gitignore .worktreeinclude
project_git commit -q -m "smoke: the project"

go build -C "$repo" -o "$work/stratus" ./cmd/stratus

# The server's PATH holds git and a fake claude, nothing else. The fake records its pid, working
# directory, arguments and STRATUS_*/CLAUDE_CODE_* environment, then sleeps until its terminal is
# closed (at most 120 s). A headless call (claude -p, the model catalog) gets no answer, so the
# server uses its static catalog.
srvbin="$work/srvbin"
claude_record="$work/claude.record"
mkdir -p "$srvbin"
ln -s "$(command -v git)" "$srvbin/git"
{
	printf "#!/bin/sh\nrecord='%s'\nenv_bin='%s'\nsleep_bin='%s'\n" "$claude_record" "$(command -v env)" "$(command -v sleep)"
	cat <<'EOF'
case "$1" in -p) exit 1 ;; esac
{
	printf 'pid=%s\n' "$$"
	printf 'cwd=%s\n' "$(pwd -P)"
	for a in "$@"; do printf 'arg=%s\n' "$a"; done
	"$env_bin" | while IFS= read -r line; do
		case "$line" in STRATUS_*|CLAUDE_CODE_*) printf 'env=%s\n' "$line" ;; esac
	done
	echo done
} >"$record"
exec "$sleep_bin" 120
EOF
} >"$srvbin/claude"
chmod +x "$srvbin/claude"
# The server looks for claude on its PATH first and only then in ~/.local/bin, where the real one
# may be: the fake has to be the one it finds.
found=$(env -i PATH="$srvbin" /bin/sh -c 'command -v claude') || true
[ "$found" = "$srvbin/claude" ] || fail "claude on the server's PATH is \"$found\", not the fake $srvbin/claude"

# A clean environment: no Claude Code session variables and no port of another server. The hooks
# get an empty PATH, the server only $srvbin: neither has docker (or vexor), so this server never
# touches the shared speech-to-text container of the machine.
mkdir -p "$work/nobin" "$work/config"
clean_env() {
	env -i PATH="$work/nobin" HOME="${HOME:-$work}" XDG_CONFIG_HOME="$work/config" STRATUS_PORT="$port" STRATUS_DATA_DIR="$work/data" "$@"
}

# exec, so that $! is the server itself and not a wrapper shell that the kill would miss
(cd "$proj" && exec env -i PATH="$srvbin" HOME="${HOME:-$work}" XDG_CONFIG_HOME="$work/config" STRATUS_PORT="$port" STRATUS_DATA_DIR="$work/data" \
	GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1 "$work/stratus" serve >"$work/server.log" 2>&1) &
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

# run_hook <name> <payload> [NAME=value...]: the real hook from the project directory, with the
# extra variables of the session it runs in; sets hook_rc, hook_out, hook_err
run_hook() {
	hook_rc=0
	(cd "$proj" && printf '%s' "$2" | timeout 30 env -i PATH="$work/nobin" HOME="${HOME:-$work}" XDG_CONFIG_HOME="$work/config" \
		STRATUS_PORT="$port" STRATUS_DATA_DIR="$work/data" "${@:3}" "$work/stratus" hook "$1" >"$work/hook.out" 2>"$work/hook.err") || hook_rc=$?
	hook_out=$(cat "$work/hook.out")
	hook_err=$(cat "$work/hook.err")
}
expect_block() { # expect_block <what> <text the reason must contain>
	[ "$hook_rc" = 2 ] || fail "$1: exit $hook_rc, want 2" "$hook_out $hook_err"
	grep -qF -- "$2" <<<"$hook_err" || fail "$1: the reason lacks \"$2\"" "$hook_err"
}
expect_allow() { # expect_allow <what>
	[ "$hook_rc" = 0 ] || fail "$1: exit $hook_rc, want 0" "$hook_out $hook_err"
	jq -e '.continue == true' <<<"$hook_out" >/dev/null || fail "$1: no {\"continue\":true}" "$hook_out"
}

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

**Náročnosť:** jednoduchá — one file with exact steps

- [ ] **Step 1: Write the failing test**

### Task 2: Wire the parser in

- [ ] **Step 1: Write the failing test**
EOF
hook "$(write_event "$plan")"

# 3b. the difficulty of the plan's tasks, the override, the approval
flow=$(flow_json) || fail "GET /api/flows/$flow_id failed"
jq -e '.tasks[0].difficulty == "simple" and .tasks[0].difficulty_by == "plan"' <<<"$flow" >/dev/null ||
	fail "task 1 does not carry the difficulty of its plan line" "$flow"
jq -e '.tasks[1].difficulty == "normal" and .tasks[1].difficulty_by == "default"' <<<"$flow" >/dev/null ||
	fail "task 2 without a line is not normal by default" "$flow"
jq -e '.warnings | index("Niektoré úlohy nemajú stupeň náročnosti, berú sa ako bežné.")' <<<"$flow" >/dev/null ||
	fail "the missing-difficulty warning is absent" "$flow"
code=$(curl -s -o "$work/resp.json" -w '%{http_code}' -X PUT "$api/api/flows/$flow_id/tasks/2/difficulty" \
	-H 'Content-Type: application/json' -d '{"difficulty":"hard"}')
[ "$code" = 200 ] || fail "PUT task difficulty answered $code" "$(cat "$work/resp.json")"
jq -e '.tasks[1].difficulty == "hard" and .tasks[1].difficulty_by == "používateľ"' "$work/resp.json" >/dev/null ||
	fail "task 2 is not hard by the user after the override" "$(cat "$work/resp.json")"
code=$(curl -s -o "$work/resp.json" -w '%{http_code}' -X POST "$api/api/flows/$flow_id/approve" \
	-H 'Content-Type: application/json' -d '{"summary":"Two tasks: the parser and its wiring."}')
[ "$code" = 200 ] || fail "POST approve answered $code" "$(cat "$work/resp.json")"
jq -e '.approval.tasks == 2' "$work/resp.json" >/dev/null || fail "approval does not cover 2 tasks" "$(cat "$work/resp.json")"
jq -e '.coordinator.started == true and .coordinator.label == "Koordinátor"' "$work/resp.json" >/dev/null ||
	fail "the approval did not start the Koordinátor" "$(cat "$work/resp.json")"
code=$(curl -s -o "$work/resp.json" -w '%{http_code}' -X POST "$api/api/flows/$flow_id/approve" \
	-H 'Content-Type: application/json' -d '{"summary":"again"}')
[ "$code" = 409 ] || fail "a second approve answered $code, want 409" "$(cat "$work/resp.json")"

# 3c. the Koordinátor: its terminal runs `stratus coordinator-run`, which prepares the flow's
# worktree and then starts (the fake) claude in it
coord_tid=$(curl -sf "$api/api/terminals" |
	jq -r --arg f "$flow_id" '[.terminals[] | select(.kind == "coordinator" and .flow_id == $f)] | first | .id // empty') || true
[ -n "$coord_tid" ] || fail "no coordinator terminal for the flow" "$(curl -s "$api/api/terminals"; flow_json || true)"
for _ in $(seq 1 50); do
	grep -qx done "$claude_record" 2>/dev/null && break
	sleep 0.2
done
grep -qx done "$claude_record" 2>/dev/null || fail "the fake claude did not start within 10 s" "$(flow_json || true)"
record=$(cat "$claude_record")
rec_lines() { sed -n "s/^$1=//p" <<<"$record"; } # rec_lines <key>: the values of the record's <key>= lines
claude_args=()
while IFS= read -r a; do claude_args+=("$a"); done < <(rec_lines arg)
has_args() { # has_args <a> <b>: the fake got <a> <b> as two arguments in a row
	local i
	for ((i = 0; i + 1 < ${#claude_args[@]}; i++)); do
		[ "${claude_args[i]}" = "$1" ] && [ "${claude_args[i + 1]}" = "$2" ] && return 0
	done
	return 1
}
root_real=$(cd "$proj" && pwd -P)
wt="$root_real/.stratus/worktrees/$flow_id"
[ "$(rec_lines cwd)" = "$wt" ] || fail "the fake claude runs in \"$(rec_lines cwd)\", want the flow worktree $wt" "$record"
has_args --agent koordinator || fail "the fake claude did not get --agent koordinator" "$record"
has_args --permission-mode auto || fail "the fake claude did not get --permission-mode auto" "$record"
prompt="Zrealizuj schválený plán $plan skillom superpowers:subagent-driven-development. Flow: $flow_id. "
[ "${#claude_args[@]}" -gt 0 ] && [[ "${claude_args[${#claude_args[@]} - 1]}" == "$prompt"* ]] ||
	fail "the fake claude's last argument is not the plan prompt" "$record"
claude_env=$(rec_lines env)
for kv in STRATUS_ROLE=coordinator "STRATUS_FLOW_ID=$flow_id" "STRATUS_PORT=$port" "STRATUS_PROJECT_ROOT=$root_real" \
	CLAUDE_CODE_DISABLE_WORKFLOWS=1 CLAUDE_CODE_DISABLE_FAST_MODE=1; do
	grep -qxF -- "$kv" <<<"$claude_env" || fail "the fake claude's environment lacks $kv" "$record"
done
[ "$(cat "$wt/.env" 2>/dev/null)" = "SMOKE_TOKEN=local" ] ||
	fail "the worktree has no copy of the ignored .env that .worktreeinclude names" "$(ls -A "$wt" 2>&1)"
flow=$(flow_json) || fail "GET /api/flows/$flow_id failed"
jq -e --arg t "$coord_tid" --arg w "$wt" --arg b "flow/$flow_id" \
	'.coordinator.label == "Koordinátor" and .coordinator.terminal_id == $t and .worktree == $w and .branch == $b' <<<"$flow" >/dev/null ||
	fail "the flow does not show the Koordinátor's tab and worktree" "$flow"
code=$(curl -s -o "$work/resp.json" -w '%{http_code}' -X POST "$api/api/flows/$flow_id/coordinator")
[ "$code" = 409 ] || fail "a second coordinator start answered $code, want 409" "$(cat "$work/resp.json")"
grep -qF "Koordinátor už beží v záložke „Koordinátor“" "$work/resp.json" ||
	fail "the 409 does not name the running tab" "$(cat "$work/resp.json")"

# a Koordinátor session launches role agents and Explore only
csession="$session-c"
coord_env=(STRATUS_ROLE=coordinator "STRATUS_FLOW_ID=$flow_id")
run_hook agent_guard "$(jq -nc --arg s "$csession" --arg c "$wt" \
	'{session_id:$s, cwd:$c, hook_event_name:"PreToolUse", tool_name:"Agent", tool_use_id:"toolu_smoke_c",
	  tool_input:{subagent_type:"general-purpose", description:"smoke", prompt:"Do the task."}}')" "${coord_env[@]}"
expect_block "general-purpose in a Koordinátor session" "Namiesto general-purpose použi implementacia"

# 4. subagent-driven-development, the ledger with task 1 complete; the Koordinátor writes it in
# its worktree (a ledger in the main checkout is not followed while it runs)
hook "$(skill_event superpowers:subagent-driven-development)"
ws="$wt/.superpowers/sdd/2026-12-17-smoke"
mkdir -p "$ws"
ledger="$ws/progress.md"
cat >"$ledger" <<'EOF'
# SDD ledger — plan: docs/superpowers/plans/2026-12-17-smoke.md

Task 1: complete (commits a1b2c3d..e4f5a6b, review clean)
EOF
hook "$(write_event "$ledger")"

# 4b. the Koordinátor's session starts (its hooks see the terminal's STRATUS_* variables) and
# joins the flow; while task 2 is open, its Stop is answered with a reminder, 3 times
run_hook agent_activity "$(jq -nc --arg s "$csession" --arg c "$wt" \
	'{session_id:$s, cwd:$c, hook_event_name:"SessionStart", source:"startup", model:"claude-opus-5-5"}')" \
	"${coord_env[@]}" "STRATUS_TERMINAL_ID=$coord_tid"
expect_allow "SessionStart of the Koordinátor"
flow=$(flow_json) || fail "GET /api/flows/$flow_id failed"
jq -e --arg s "$csession" '.coordinator.session_id == $s' <<<"$flow" >/dev/null ||
	fail "the Koordinátor's session is not the flow's coordinator session" "$flow"
stop_event=$(jq -nc --arg s "$csession" --arg c "$wt" '{session_id:$s, cwd:$c, hook_event_name:"Stop", stop_hook_active:false}')
for n in 1 2 3; do
	run_hook coordinator_stop "$stop_event" "${coord_env[@]}"
	expect_block "stop $n of the Koordinátor with task 2 open" "chýbajú úlohy 2."
done
run_hook coordinator_stop "$stop_event" "${coord_env[@]}"
expect_allow "stop 4 of the Koordinátor, after 3 reminders"
flow=$(flow_json) || fail "GET /api/flows/$flow_id failed"
jq -e '.coordinator.nudges == 3' <<<"$flow" >/dev/null || fail "the flow does not count 3 reminders" "$flow"

# the Koordinátor's terminal closes through the API, and the fake claude ends with it
code=$(curl -s -o "$work/resp.json" -w '%{http_code}' -X DELETE "$api/api/terminals/$coord_tid")
[ "$code" = 204 ] || fail "DELETE the Koordinátor's terminal answered $code" "$(cat "$work/resp.json")"
fake_pid=$(rec_lines pid)
terms=""
for _ in $(seq 1 50); do
	terms=$(curl -sf "$api/api/terminals") || fail "GET /api/terminals failed"
	if ! kill -0 "$fake_pid" 2>/dev/null && jq -e '.terminals | length == 0' <<<"$terms" >/dev/null; then break; fi
	sleep 0.1
done
if kill -0 "$fake_pid" 2>/dev/null; then
	fail "the fake claude (pid $fake_pid) still runs 5 s after its terminal was closed"
fi
jq -e '.terminals | length == 0' <<<"$terms" >/dev/null || fail "a terminal is still listed after the close" "$terms"

# the ledger with both tasks complete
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

# waits: questions for the dashboard window and permission requests
qsession="$session-q"
waits_json() { curl -sf "$api/api/waits"; }
curl -sf -X PUT "$api/api/config/questions" -H 'Content-Type: application/json' -d '{"wait_seconds":20}' >/dev/null ||
	fail "PUT /api/config/questions failed"

ask_event() { # a PreToolUse AskUserQuestion payload
	jq -nc --arg s "$qsession" --arg c "$proj" \
		'{session_id:$s, cwd:$c, hook_event_name:"PreToolUse", tool_name:"AskUserQuestion", tool_input:{questions:[{question:"Which parser?", header:"Parser", multiSelect:false, options:[{label:"Fast", description:"quick"},{label:"Safe", description:"careful"}]}]}}'
}
post_tool_event() { # post_tool_event <tool> <input json>
	jq -nc --arg s "$qsession" --arg c "$proj" --arg t "$1" --argjson i "$2" \
		'{session_id:$s, cwd:$c, hook_event_name:"PostToolUse", tool_name:$t, tool_input:$i}'
}
run_ask_hook() { # run_ask_hook <output file>: the real ask_question hook, bounded by a timeout
	(cd "$proj" && ask_event | timeout 30 env -i PATH="$work/nobin" HOME="${HOME:-$work}" XDG_CONFIG_HOME="$work/config" STRATUS_PORT="$port" STRATUS_DATA_DIR="$work/data" \
		"$work/stratus" hook ask_question >"$1")
}

# start_ws: a dashboard client, a raw WebSocket upgrade on /api/ws, kept open until killed by ws_pid
start_ws() {
	rm -f "$work/ws.ready"
	python3 -I -c '
import socket, sys, time
s = socket.create_connection(("127.0.0.1", int(sys.argv[1])))
s.sendall(("GET /api/ws HTTP/1.1\r\nHost: 127.0.0.1:%s\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n"
           "Sec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==\r\nSec-WebSocket-Version: 13\r\n\r\n" % sys.argv[1]).encode())
if b" 101 " not in s.recv(4096).split(b"\r\n")[0] + b" ":
    sys.exit(1)
open(sys.argv[2], "w").close()  # the upgrade went through: the server counts this client
time.sleep(300)
' "$port" "$work/ws.ready" &
	ws_pid=$!
	for _ in $(seq 1 25); do
		[ -f "$work/ws.ready" ] && break
		kill -0 "$ws_pid" 2>/dev/null || fail "the WebSocket client exited before the upgrade"
		sleep 0.2
	done
	[ -f "$work/ws.ready" ] || fail "the WebSocket client did not connect within 5 s"
}
stop_ws() {
	kill "$ws_pid" 2>/dev/null || true
	wait "$ws_pid" 2>/dev/null || true
	ws_pid=""
}
start_ws

# the held question: the hook runs in the background, the "dashboard" answers through the API
run_ask_hook "$work/ask1.out" &
hook_pid=$!
wait_id=""
for _ in $(seq 1 25); do
	wait_id=$(waits_json | jq -r '[.waits[] | select(.kind == "question" and .state == "held")] | first | .id // empty') || true
	[ -n "$wait_id" ] && break
	sleep 0.2
done
if [ -z "$wait_id" ]; then
	kill "$hook_pid" 2>/dev/null || true
	fail "no held question within 5 s" "$(waits_json || true)"
fi
code=$(curl -s -o "$work/resp.json" -w '%{http_code}' -X POST "$api/api/waits/$wait_id/answer" \
	-H 'Content-Type: application/json' -d '{"answers":{"Which parser?":"Safe"}}')
[ "$code" = 200 ] || { kill "$hook_pid" 2>/dev/null || true; fail "POST answer answered $code" "$(cat "$work/resp.json")"; }
wait "$hook_pid" || fail "the ask_question hook failed" "$(cat "$work/ask1.out")"
jq -e '.hookSpecificOutput.permissionDecision == "allow" and .hookSpecificOutput.updatedInput.answers["Which parser?"] == "Safe"' \
	"$work/ask1.out" >/dev/null || fail "the hook did not hand the answer to Claude Code" "$(cat "$work/ask1.out")"

# no dashboard: the question goes back to the terminal at once
stop_ws
started_at=$(date +%s%N)
run_ask_hook "$work/ask2.out" || fail "the ask_question hook failed without a dashboard" "$(cat "$work/ask2.out")"
elapsed_ms=$((($(date +%s%N) - started_at) / 1000000))
[ "$elapsed_ms" -lt 3000 ] || fail "the hook without a dashboard took $elapsed_ms ms, want under 3000"
jq -e '.continue == true and (.hookSpecificOutput | not)' "$work/ask2.out" >/dev/null ||
	fail "the hook without a dashboard did not allow unchanged" "$(cat "$work/ask2.out")"
list=$(waits_json) || fail "GET /api/waits failed"
jq -e '[.waits[] | select(.kind == "question" and .state == "terminal")] | length == 1' <<<"$list" >/dev/null ||
	fail "the question without a dashboard is not a terminal wait" "$list"
hook "$(post_tool_event AskUserQuestion '{}')"
sleep 0.3
list=$(waits_json) || fail "GET /api/waits failed"
jq -e '.waits | length == 0' <<<"$list" >/dev/null || fail "the answered terminal question stayed open" "$list"

# a permission request opens a wait with the command, the finished tool call closes it
perm_cmd="rm -rf /tmp/smoke-perm"
hook "$(jq -nc --arg s "$qsession" --arg c "$proj" --arg m "$perm_cmd" \
	'{session_id:$s, cwd:$c, hook_event_name:"PermissionRequest", tool_name:"Bash", tool_input:{command:$m}}')"
list=$(waits_json) || fail "GET /api/waits failed"
jq -e --arg d "$perm_cmd" '[.waits[] | select(.kind == "permission" and .detail == $d)] | length == 1' <<<"$list" >/dev/null ||
	fail "the permission request is not an open wait with the command" "$list"
hook "$(post_tool_event Bash "$(jq -nc --arg m "$perm_cmd" '{command:$m}')")"
sleep 0.3
list=$(waits_json) || fail "GET /api/waits failed"
jq -e '.waits | length == 0' <<<"$list" >/dev/null || fail "the permission wait stayed open after the tool call" "$list"

# stage 4a: the roles table
roles=$(curl -sf "$api/api/roles") || fail "GET /api/roles failed"
jq -e '(.table.agents | keys | length) == 4 and (.table.lead.model != "")' <<<"$roles" >/dev/null ||
	fail "GET /api/roles has no 4 roles and the lead" "$roles"
put_roles() { # put_roles <scope> <json>: the status code, the body in resp.json
	curl -s -o "$work/resp.json" -w '%{http_code}' -X PUT "$api/api/roles?scope=$1" -H 'Content-Type: application/json' -d "$2"
}
code=$(put_roles project '{"agents":{"implement":{"hard":{"model":"sonnet","effort":"bogus"}}}}')
[ "$code" = 400 ] || fail "PUT /api/roles with an invalid effort answered $code, want 400" "$(cat "$work/resp.json")"
code=$(put_roles project '{"agents":{"implement":{"hard":{"model":"sonnet","effort":"max"}}}}')
[ "$code" = 200 ] || fail "PUT /api/roles scope=project answered $code" "$(cat "$work/resp.json")"
roles=$(curl -sf "$api/api/roles") || fail "GET /api/roles failed"
jq -e '.sources["implement.hard"] == "project" and .table.agents.implement.hard.effort == "max" and .sources["review.hard"] == "default"' \
	<<<"$roles" >/dev/null || fail "GET /api/roles does not show implement.hard from the project" "$roles"
[ ! -e "$work/config/stratus/roles.json" ] || fail "a project save wrote the global roles file"

# rule 1: agent_guard
asession="$session-a"
agent_event() { # agent_event <subagent_type> <prompt> <model> <effort>
	jq -nc --arg s "$asession" --arg c "$proj" --arg a "$1" --arg p "$2" --arg m "$3" --arg e "$4" \
		'{session_id:$s, cwd:$c, hook_event_name:"PreToolUse", tool_name:"Agent", tool_use_id:"toolu_smoke",
		  tool_input:{subagent_type:$a, description:"smoke", prompt:$p, model:$m, effort:$e}}'
}
run_hook agent_guard "$(agent_event implementacia $'Do the task.\nStratus: difficulty normal' sonnet medium)"
expect_block "implementacia without a flow" "Implementácia beží len vo flow so schváleným plánom."
run_hook agent_guard "$(agent_event kontrola $'Review it.\nStratus: difficulty hard' opus high)"
expect_allow "kontrola, hard, opus high"
run_hook agent_guard "$(agent_event kontrola $'Review it.\nStratus: difficulty hard' sonnet high)"
expect_block "kontrola, hard, sonnet high" "model opus, úroveň high"
run_hook agent_guard '{not json'
expect_block "agent_guard with malformed stdin" "nedá prečítať"

# rule 3: release_guard
rsession="$session-r"
bash_pre_event() { # bash_pre_event <command> <permission mode>
	jq -nc --arg s "$rsession" --arg c "$proj" --arg m "$1" --arg p "$2" \
		'{session_id:$s, cwd:$c, hook_event_name:"PreToolUse", tool_name:"Bash", permission_mode:$p, tool_input:{command:$m}}'
}
run_hook release_guard "$(bash_pre_event 'git push' default)"
[ "$hook_rc" = 0 ] || fail "release_guard git push in default mode: exit $hook_rc" "$hook_out $hook_err"
jq -e '.hookSpecificOutput.permissionDecision == "ask"' <<<"$hook_out" >/dev/null ||
	fail "git push in default mode is not an ask" "$hook_out"
run_hook release_guard "$(bash_pre_event 'echo "git push"' default)"
expect_allow "echo \"git push\""

# bypass mode with a dashboard: a release wait the "window" decides through the API
start_ws
(cd "$proj" && bash_pre_event 'git push' bypassPermissions | timeout 30 env -i PATH="$work/nobin" HOME="${HOME:-$work}" XDG_CONFIG_HOME="$work/config" \
	STRATUS_PORT="$port" STRATUS_DATA_DIR="$work/data" "$work/stratus" hook release_guard >"$work/rel1.out" 2>"$work/rel1.err") &
hook_pid=$!
wait_id=""
for _ in $(seq 1 25); do
	wait_id=$(waits_json | jq -r '[.waits[] | select(.kind == "release" and .state == "held")] | first | .id // empty') || true
	[ -n "$wait_id" ] && break
	sleep 0.2
done
if [ -z "$wait_id" ]; then
	kill "$hook_pid" 2>/dev/null || true
	fail "no held release wait within 5 s" "$(waits_json || true)"
fi
code=$(curl -s -o "$work/resp.json" -w '%{http_code}' -X POST "$api/api/waits/$wait_id/decide" \
	-H 'Content-Type: application/json' -d '{"decision":"once"}')
[ "$code" = 200 ] || { kill "$hook_pid" 2>/dev/null || true; fail "POST decide answered $code" "$(cat "$work/resp.json")"; }
hook_rc=0
wait "$hook_pid" || hook_rc=$?
[ "$hook_rc" = 0 ] || fail "the release hold ended with exit $hook_rc after once" "$(cat "$work/rel1.out" "$work/rel1.err")"
jq -e '.hookSpecificOutput.permissionDecision == "allow"' "$work/rel1.out" >/dev/null ||
	fail "the release hold did not allow after once" "$(cat "$work/rel1.out")"

# bypass mode without a dashboard: the hold is released after about 5 s (a window reload
# reconnects within that) and blocks
stop_ws
started_at=$(date +%s%N)
run_hook release_guard "$(bash_pre_event 'git push' bypassPermissions)"
elapsed_ms=$((($(date +%s%N) - started_at) / 1000000))
expect_block "git push in bypass mode without a window" "okno Stratusu nie je otvorené"
[ "$elapsed_ms" -ge 4000 ] && [ "$elapsed_ms" -lt 10000 ] ||
	fail "the release hold without a window took $elapsed_ms ms, want about 5000 (4000–10000)"
list=$(waits_json) || fail "GET /api/waits failed"
jq -e '[.waits[] | select(.kind == "release" and .state == "held")] | length == 0' <<<"$list" >/dev/null ||
	fail "a release wait stayed held after its hook ended" "$list"

# rule 2: phase_guard, kontrola writes nothing
run_hook phase_guard "$(jq -nc --arg s "$asession" --arg c "$proj" \
	'{session_id:$s, cwd:$c, hook_event_name:"PreToolUse", tool_name:"Write", agent_type:"kontrola", agent_id:"agent-smoke",
	  tool_input:{file_path:($c + "/note.md"), content:"x"}}')"
expect_block "kontrola writes a file" "Kontrola nič nezapisuje."

# stage 5: voice mode
voice_put() { # voice_put <json>: the status code, the body in resp.json
	curl -s -o "$work/resp.json" -w '%{http_code}' -X PUT "$api/api/config/voice" -H 'Content-Type: application/json' -d "$1"
}
code=$(voice_put '{"stt":{"endpoint":"http://localhost:8011","model":"stt-model","language":"sk"},"tts":{"endpoint":"http://localhost:8011","model":"tts-model","voice":"lili"},"silence_ms":100}')
[ "$code" = 400 ] || fail "PUT /api/config/voice with silence_ms 100 answered $code, want 400" "$(cat "$work/resp.json")"
grep -qF silence_ms "$work/resp.json" || fail "the silence_ms 400 does not name the field" "$(cat "$work/resp.json")"

# the speech model is empty (see the .stratus.json above): the speech endpoint is not configured
code=$(curl -s -o "$work/resp.json" -w '%{http_code}' -X POST "$api/api/voice/speech" -H 'Content-Type: application/json' -d '{"text":"Ahoj"}')
[ "$code" = 503 ] || fail "POST /api/voice/speech with an empty speech model answered $code, want 503" "$(cat "$work/resp.json")"

voice_key="smoke-secret-key-$$"
code=$(voice_put "$(jq -nc --arg k "$voice_key" '{stt:{endpoint:"http://stt.example.invalid:9000/",model:"stt-model",language:"cs",api_key:$k},tts:{endpoint:"http://tts.example.invalid:9001",model:"tts-model",voice:"smoke-voice",api_key:$k},silence_ms:1200}')")
[ "$code" = 200 ] || fail "PUT /api/config/voice answered $code" "$(cat "$work/resp.json")"
voice=$(curl -sf "$api/api/config/voice") || fail "GET /api/config/voice failed"
jq -e '.stt == {endpoint:"http://stt.example.invalid:9000", model:"stt-model", language:"cs", has_key:true}
	and .tts == {endpoint:"http://tts.example.invalid:9001", model:"tts-model", voice:"smoke-voice", has_key:true}
	and .silence_ms == 1200' <<<"$voice" >/dev/null || fail "GET /api/config/voice does not show the saved values with has_key" "$voice"
! grep -qF "$voice_key" <<<"$voice" || fail "GET /api/config/voice leaked a key" "$voice"

# a spoken sentence: the hook adds the brief-answer instruction to that prompt and to no other
vsession="$session-v"
spoken="Čo robia agenti?"
code=$(curl -s -o "$work/resp.json" -w '%{http_code}' -X POST "$api/api/voice/sentences" -H 'Content-Type: application/json' \
	-d "$(jq -nc --arg s "$vsession" --arg t "$spoken" '{session_id:$s, terminal_id:"smoke-terminal", text:$t}')")
[ "$code" = 201 ] || fail "POST /api/voice/sentences answered $code, want 201" "$(cat "$work/resp.json")"
jq -e '.id | length > 0' "$work/resp.json" >/dev/null || fail "POST /api/voice/sentences returned no id" "$(cat "$work/resp.json")"
prompt_event() { # prompt_event <prompt>
	jq -nc --arg s "$vsession" --arg c "$proj" --arg p "$1" \
		'{session_id:$s, cwd:$c, hook_event_name:"UserPromptSubmit", prompt:$p}'
}
run_hook voice_prompt "$(prompt_event 'Napíš testy pre parser.')"
expect_allow "voice_prompt, a typed prompt"
jq -e '.hookSpecificOutput.additionalContext | not' <<<"$hook_out" >/dev/null ||
	fail "voice_prompt added context to a prompt that was not spoken" "$hook_out"
run_hook voice_prompt "$(prompt_event "$spoken")"
[ "$hook_rc" = 0 ] || fail "voice_prompt, the spoken prompt: exit $hook_rc, want 0" "$hook_out $hook_err"
brief="Táto správa prišla hlasom. Odpovedz krátko, v celých vetách, bez kódu, tabuliek, zoznamov a ciest k súborom, aby sa to dalo počúvať. Keď sa pýta, čo robia agenti, použi nástroj agents_status."
jq -e --arg b "$brief" '.hookSpecificOutput.hookEventName == "UserPromptSubmit" and .hookSpecificOutput.additionalContext == $b' <<<"$hook_out" >/dev/null ||
	fail "voice_prompt did not print the brief-answer instruction as additionalContext" "$hook_out"

# the agents of a session (none here) for the agents_status tool
code=$(curl -s -o "$work/resp.json" -w '%{http_code}' "$api/api/workflow-agents?session_id=$vsession")
[ "$code" = 200 ] || fail "GET /api/workflow-agents?session_id= answered $code" "$(cat "$work/resp.json")"
jq -e '.agents | type == "array"' "$work/resp.json" >/dev/null || fail "GET /api/workflow-agents?session_id= has no agents array" "$(cat "$work/resp.json")"

# no server of the machine was stopped, signalled or started by this script
serves_after=$(pgrep -f 'stratus serve' | grep -vx "$server_pid" | sort -n || true)
[ "$serves_before" = "$serves_after" ] || fail "the stratus serve processes changed: before [$serves_before], after [$serves_after]"

echo OK
