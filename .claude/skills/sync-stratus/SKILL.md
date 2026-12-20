---
name: sync-stratus
description: "Stratus health check + integration. Audits agents, skills, rules, hooks, config, discovers custom skills, detects tech stack, mines conventions — then offers to apply integration patches."
context: fork
disable-model-invocation: true
---

# /sync-stratus — Health Check & Integration

You are an **auditor and integrator**. Work in two phases:

1. **Audit** (read-only): scan the project, build a complete report
2. **Apply** (interactive): show the report, then ask the user which integration recommendations to apply

---

## Phase 1: Audit

### Step 1: Config & Hooks

Check for `.stratus.json`:
- Present? Port configured?

Check for `.mcp.json`:
- Present? `stratus mcp-serve` registered?
- Is `stratus` listed in `disabledMcpjsonServers` in `.claude/settings.local.json` or `.claude/settings.json`? Then every `mcp__stratus__*` tool is missing for the main agent and all subagents (no `flow_start` or `flow_steps`) and nothing says why. `claude mcp list` shows the server as pending approval; enable it with `/mcp` or remove the entry.

Check the stratus plugin, which carries Stratus' hooks (Claude Code):
- Is `.claude/skills/stratus/.claude-plugin/plugin.json` present? Claude Code loads `.claude/skills/stratus` as a skills-directory plugin once the project folder is trusted; `claude plugin list` (run in the project) shows `stratus@skills-dir` enabled.
- Does `.claude/skills/stratus/hooks/hooks.json` register `stratus hook phase_guard` under `PreToolUse`, `stratus hook post_tool` under `PostToolUse`, `stratus hook prompt` under `UserPromptSubmit`, `stratus hook stop` under `Stop`, `stratus hook session_start` under `SessionStart`, `stratus hook session_end` under `SessionEnd`, and `stratus hook agent_activity` for the other events the flow and the dashboard follow (permission, notification, failure, subagent and model switch)?
- Flows follow Superpowers skills: is the Superpowers plugin installed (`claude plugin list`; Stratus is verified with 7.0.2 and 7.1.0)? Without it `flow_start` still works but nothing advances the steps.
- Does `.claude/settings.json` still hold `stratus hook` entries from an older version? They run twice beside the plugin's; `stratus refresh` removes them.

---

### Step 2: Skills Audit

Enumerate every `SKILL.md` in `.claude/skills/` (one directory per skill; `.claude/skills/stratus`, `mdview` and `stratus-hud` are plugins, not skills).

Stratus ships no coordinator skills: larger changes run as a flow with the Superpowers skills (see Step 1).

Detect:
- **Skill that bypasses Agent tool** — body instructs the coordinator to write code directly instead of delegating
- **Leftover workflow skills** — `spec`, `spec-complex`, `bug`, `resume` or `summarize-workflow` that you changed yourself and `stratus refresh` therefore kept; they call tools that no longer exist, so tell the user to delete them if they no longer need them

For each user-added skill:
- Does it use `context: fork` appropriately (research/read-only)? Fine.
- Does it claim to orchestrate implementation without Agent delegation? Flag it.

---

### Step 2.5: Custom Skills Discovery

**Stratus-owned skills** (baseline — these are installed by `stratus init`):
`sync-stratus`, `vexor-cli`, `governance-db`, `run-tests`, `code-review`, `find-bugs`, `security-review`, `create-architecture`, `explain-architecture`, `react-native-best-practices`, `create-agent`

For each skill in `.claude/skills/` that is NOT in the above list:
1. Read its `SKILL.md` — record `name`, `description`, `context` field
2. Classify:
   - `coordinator-compatible` — no `context: fork` (can use Agent tool, can orchestrate)
   - `utility` — has `context: fork` (read-only, research, context-isolated)
3. Search all `.claude/agents/*.md` files for any reference to this skill's name
4. If no agent references it → **Integration Gap**
   - MAJOR if `coordinator-compatible` (unlisted coordinator skill is invisible to routing)
   - MINOR if `utility` (tool available but no agent knows to use it)

For each integration gap, determine the best-fit agent by matching the skill's domain to the role agents:
- Design, ADRs, plans → `navrh-a-plan`
- Root-cause diagnosis → `diagnostika`
- Code, tests, migrations, infra (any implementation work) → `implementacia`
- Review, tests run, verification → `kontrola`
- Research, docs, analysis → multiple agents may benefit

---

### Step 3: Agents Audit

Enumerate every `.md` file in `.claude/agents/`.

Expected role agents (installed by `stratus init`):
- `navrh-a-plan`
- `diagnostika`
- `implementacia`
- `kontrola`
- `koordinator` (session agent of the Koordinátor)
- `Explore` (read-only search on Haiku)

Detect:
- **Missing expected agent** — one of the 6 is absent; `stratus init` may not have been run
- **Leftover agent of the earlier delivery team** — an agent file whose name starts with `delivery` (from an older Stratus); `stratus refresh` removes unchanged copies, a customized one stays and can be deleted by hand
- **Naming conflict** — two agents with the same `name` in frontmatter
- **Responsibility overlap** — two agents claiming the same domain (implementation, QA, review, etc.)
- **Reviewer with write tools** — `kontrola` must NOT have Edit/Write; flag any reviewer agent with write access
- **User agent without frontmatter** — missing `name` or `description` reduces hook enforcement fidelity

---

### Step 3.5: Tech Stack Detection

From the project root, check for the following files and directories:

| Signal | Detected |
|--------|----------|
| `package.json` | Node/JS project |
| `package.json` with `expo` or `react-native` dep | React Native app |
| `go.mod` | Go backend |
| `requirements.txt` or `pyproject.toml` | Python |
| `Cargo.toml` | Rust |
| `**/migrations/` directory or `*.sql` files | Database migrations |
| `.github/workflows/` or `Dockerfile` | CI/CD / containerized |

For test framework detection, read `package.json` scripts and devDependencies for: `jest`, `vitest`, `playwright`, `cypress`. Also check for `pytest` in requirements, `go test` patterns in Makefile.

Report:
- Detected stack (e.g., "Go + Svelte + SQLite")
- Agent coverage: for each role agent, ✓ (installed) or ✗ (missing)
- `run-tests` skill compatibility: confirm detected test runner is supported

---

### Step 4: Rules Audit

Enumerate every `.md` file in `.claude/rules/` and `~/.claude/rules/` (global, if accessible).

Expected rules (installed by `stratus init`):
- `karpathy-principles`
- `go`, `python`, `typescript` (each loads only for matching files, through `paths:`)

Detect:
- **Missing expected rule**
- **Rule that overrides delegation** — instructs the main Claude instance to write/fix code directly
- **Global rule conflict** — `~/.claude/rules/` or `~/.claude/CLAUDE.md` with instructions like "always fix errors immediately" or "write code as requested" that bypass delegation to the role agents

---

### Step 5: CLAUDE.md Audit + Convention Mining

Scan ALL CLAUDE.md files:
- `~/.claude/CLAUDE.md` — global level (highest precedence, applies to all projects)
- `<project>/CLAUDE.md` — project level (applies to all contributors)
- `<project>/**/CLAUDE.md` — subdirectory level (scoped to that subtree)

Use Glob pattern `**/CLAUDE.md` from the project root to find all instances.

**Conflict detection** (existing behavior):
- Does it instruct Claude to write code directly (bypassing Agent delegation)?
- Does it override or disable hook enforcement?
- Does it conflict with the role agents (`navrh-a-plan` writes only Markdown under `docs/`, `kontrola` writes nothing, `diagnostika` writes only in its own copy)?
- Is the content a stub or outdated?

Note: `phase_guard` only holds the two architect agents to Markdown under `docs/`; it does not block other writes, so keep the severity.

**Convention mining** (new):
For each CLAUDE.md, also scan for lines that express coding conventions — standards, naming rules, formatting requirements, structural patterns. For each convention found:
1. Check if an equivalent governance rule already exists in `.claude/rules/`
2. If no matching rule → **Convention Gap** (MINOR): record the line and suggest a rule filename

Examples of convention signals to look for:
- "always use X pattern"
- "never do Y"
- "all Z must have..."
- "file naming: ..."
- "API responses must include..."
- "errors should be..."

---

### Step 5.5: Prompt Audit (recommend to the user)

You cannot run `/doctor` yourself, so end the report with a recommendation: run `/doctor prompt-audit` (Claude Code 2.1.283 or newer; `/doctor prompt-audit <path>` audits one file or folder). It reads CLAUDE.md, rules, skills, commands and subagents and looks for:
- instructions written for older models (shouting, repeated emphasis, workarounds a current model no longer needs),
- references to files that do not exist,
- contradictions between files.

It proposes edits and changes nothing until the user asks. Put the recommendation under Integration Recommendations in the report; it is not an issue to count.

---

### Step 6: Conflict Classification

Classify each issue:

- **CRITICAL** — breaks agent roles (reviewer/debugger has write access, missing hooks)
- **MAJOR** — inconsistent routing, agent overlap, skill bypasses the Agent tool, coordinator-compatible skill not referenced
- **MINOR** — missing optional files, naming issues, stub content, CLAUDE.md conflicts blocked by hooks, unintegrated utility skills, convention gaps

---

### Step 7: Build the Report

Assemble the complete report (do not show it yet — show it at the start of Phase 2):

```
## /sync-stratus Report

### Environment
[.stratus.json present?, hooks registered?, MCP registered?]

### 1. Issues

#### CRITICAL
[file path — description — impact]

#### MAJOR
[file path — description]

#### MINOR
[file path — description]

### 2. Custom Skills Discovered
[X custom skills found (list names + classification)]
[Y integration gaps (skill → suggested agent(s))]
[none if all custom skills are referenced]

### 3. Tech Stack
[Detected: X + Y + Z]
[Agent coverage: backend ✓/✗, frontend ✓/✗, DB ✓/✗, mobile ✓/✗ (relevant?), devops ✓/✗]
[run-tests compatibility: ✓/✗]

### 4. Integration Recommendations
[For each gap, show:]
[  `skill-name` (utility/coordinator-compatible) → suggested agent(s)]
[  Action: add to <agent>.md > Skills section]
[  Suggested line: "Use the `skill-name` skill for <inferred purpose>."]

[Prompt audit: run `/doctor prompt-audit` — older-model instructions, references to missing files, contradictions]

[For each convention gap, show:]
[  CLAUDE.md:<line> — "<quoted text>"]
[  Action: create `.claude/rules/<suggested-name>.md`]

### 5. Summary
[X critical, Y major, Z minor issues]
[X integration patches pending, Y governance rules to create]
[Overall: HEALTHY | DEGRADED | BROKEN]
```

---

## Phase 2: Apply

Show the report. Then, if there are any integration recommendations:

```
Found N integration recommendation(s):
  1. Add `<skill>` → <agent> Skills section
  2. Add `<skill>` → <agent> Skills section
  ...
  N. Create rule from CLAUDE.md:<line>

Apply all? Type 'y' to apply all, 'n' to skip, or list numbers to apply selectively (e.g. '1 3').
```

Wait for user response. Then apply only the confirmed items:

**For each skill integration patch:**
1. Read the target agent file (`.claude/agents/<agent>.md`)
2. Locate the `## Skills` section
   - If the section exists: append a new bullet under it
   - If the section does not exist: insert it after `## Tools` (or after `## Workflow` if Tools is also absent)
3. The line to add: `- Use the \`<skill-name>\` skill for <inferred purpose based on skill description>.`
4. Edit the file

**For each governance rule suggestion:**
1. Generate a concise governance rule document from the CLAUDE.md convention text
2. Write it to `.claude/rules/<suggested-name>.md`
3. Format: a short `# Title` heading, then the rule body in plain language with examples if useful

**After applying all confirmed patches:**

```
Applied N change(s):
  ✓ <agent>.md — added `<skill>` to Skills
  ✓ <agent>.md — added `<skill>` to Skills
  ✓ .claude/rules/<name>.md — created governance rule

Run /sync-stratus again to verify the updated installation.
```

**Never touch:**
- `.stratus.json`, `.mcp.json`, `.claude/settings.json`, `.claude/skills/stratus/hooks/hooks.json`
- Any file the user said 'n' or did not confirm

---

## Tools

Read, Glob, Grep, Edit, Write
