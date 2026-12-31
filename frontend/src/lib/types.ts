export interface Event {
  id: number
  ts: string
  actor: string
  scope: string
  type: string
  text: string
  title: string
  tags: string[]
  refs: Record<string, unknown>
  importance: number
  dedupe_key?: string
  project?: string
  session_id?: string
  created_ms: number
}

export interface ChangeSummary {
  capabilities_added: string[]
  capabilities_modified: string[]
  capabilities_removed: string[]
  downstream_risks: string[]
  governance_compliance: string[]
  test_coverage_delta: string
  files_changed: number
  lines_added: number
  lines_removed: number
  governance_docs_matched?: string[]
  vexor_excerpts?: string[]
  generated_at: string
}

export interface WorkflowState {
  id: string
  type: 'spec' | 'bug'
  phase: string
  complexity: 'simple' | 'complex'
  delegated_agents: Record<string, string[]>
  tasks: Task[]
  current_task?: number
  total_tasks: number
  aborted: boolean
  title: string
  session_id?: string
  plan_content?: string
  design_content?: string
  base_commit?: string
  change_summary?: ChangeSummary
  created_at: string
  updated_at: string
}

export interface Task {
  index: number
  title: string
  status: 'pending' | 'in_progress' | 'done' | 'skipped'
  started_at?: string
  completed_at?: string
  depends_on?: number[]
}

export interface WorkflowAgent {
  id: string
  workflow_id: string
  session_id: string
  agent_type: string
  phase: string
  task_index?: number
  status: 'running' | 'done' | 'failed'
  started_at: string
  ended_at?: string
  last_activity: string
  tool_calls: number
  last_tool?: string
  files: string[]
  verdict?: 'PASS' | 'FAIL' | ''
  must_fix: number
  should_fix: number
  suggestion: number
  tokens_in: number
  tokens_out: number
  // The role launch linked to the agent; absent for agents that are not role agents.
  role?: string
  role_label?: string
  tasks?: number[]
  final?: boolean
  difficulty?: Difficulty
  model?: string
  effort?: string
  // The effort level the agent reported in its own hook events; shown instead of effort.
  reported_effort?: string
  raised?: string
  // The Agent call of the main thread that ran the agent; set once its result arrived.
  tool_use_id?: string
}

export interface TranscriptStep {
  kind: 'tool' | 'text'
  name?: string
  summary?: string
  text?: string
}

// What a running agent does now: its last steps and the tool call that has not ended yet.
export interface AgentLive {
  steps: TranscriptStep[]
  current?: TranscriptStep
  quiet: boolean
  last_write: string
}

export interface FlowAgent extends WorkflowAgent {
  live?: AgentLive
}

export interface AgentTranscript {
  steps: TranscriptStep[]
  usage: { input_tokens: number; output_tokens: number; cache_read_tokens: number; cache_creation_tokens: number } | null
}

export interface MissionAgent extends WorkflowAgent {
  workflow_title: string
  idle: boolean
}

export interface WorkflowAgentsResponse {
  agents: WorkflowAgent[]
  conflicts: string[]
}

export interface WorkflowDenial {
  ts: string
  hook?: string
  tool_name?: string
  agent_type?: string
  reason?: string
}

export interface RunMetrics {
  id: string
  duration_sec: number
  tasks: number
  agents: number
  review_loops: number
  tokens: number
}

export interface RunComparison {
  current: RunMetrics
  previous: RunMetrics | null
}

export interface WorkflowLog {
  id: number
  workflow_id: string
  session_id: string
  ts: string
  tool_name: string
  summary: string
}

export interface SearchResult {
  source: 'code' | 'governance'
  file_path: string
  title: string
  excerpt: string
  score: number
  doc_type?: string
}

export type FlowStatus = 'running' | 'done' | 'abandoned'
export type FlowStepStatus = 'pending' | 'running' | 'done' | 'skipped'

export interface FlowStep {
  key: string
  status: FlowStepStatus
  started_at?: string
  ended_at?: string
}

export interface FlowHistoryEntry {
  at: string
  by: string
  change: string
  reason: string
}

export type Difficulty = 'simple' | 'normal' | 'hard'

export interface FlowTask {
  index: number
  title: string
  status: 'pending' | 'done'
  commits?: string
  difficulty: Difficulty | ''
  difficulty_reason?: string
  difficulty_by: 'plan' | 'default' | 'používateľ' | ''
}

export interface FlowApproval {
  at: string
  by: string
  summary: string
  plan_rel: string
  plan_sha: string
  tasks: number
  stale?: boolean
}

// The Koordinátor that runs the approved plan; error says why it did not start.
export interface FlowCoordinator {
  terminal_id?: string
  label?: string
  session_id?: string
  started_at?: string
  error?: string
}

// The reminders a session gets when it stops with plan tasks left: how many went out since the
// last progress (of 3) and whether the user switched them off.
export interface FlowReminders {
  count?: number
  done?: number
  off?: boolean
}

// The verification run when all plan tasks are done: `failures` counts the failing runs in a row
// (of 3) and `tail` is the end of the last failing run's output.
export interface FlowVerify {
  status: 'passed' | 'failed'
  failures?: number
  at?: string
  tail?: string
}

// GET/PUT /config/verify: the command run when the plan's tasks are done; an empty one switches
// the verification off and a limit of 0 means the default of 300 seconds.
export interface VerifyConfig {
  command: string
  timeout_seconds: number
}

// GET /flows/{id}/lead: the flow's Vedenie. `transcript` is `unknown` when the flow does not
// know the path, `missing` when Claude Code has deleted the file. `context_tokens` is the context
// size the session last reported, 0 when it never did.
export interface FlowLead {
  session_id: string
  running: boolean
  terminal_id: string
  label: string
  transcript: 'ok' | 'missing' | 'unknown'
  context_tokens: number
}

// The one lesson proposed when a flow ends: `kind` says where it fits best and `status` whether
// the user has added it to CLAUDE.md or dismissed it.
export interface FlowSuggestion {
  kind: 'claude_md' | 'rule' | 'hook'
  text: string
  why: string
  status: 'open' | 'added' | 'dismissed'
}

export interface Flow {
  id: string
  title: string
  reason: string
  status: FlowStatus
  outcome?: string
  lead_session: string
  sessions: string[]
  steps: FlowStep[]
  history: FlowHistoryEntry[]
  design_path?: string
  design_rel?: string
  plan_path?: string
  plan_rel?: string
  ledger_path?: string
  branch?: string
  worktree?: string
  approval?: FlowApproval
  coordinator?: FlowCoordinator
  reminders?: FlowReminders
  verify?: FlowVerify
  suggestion?: FlowSuggestion
  tasks: FlowTask[]
  rulings: string[]
  warnings: string[]
  created_at: string
  updated_at: string
  ended_at?: string
}

export interface WaitOption {
  label: string
  description: string
  preview?: string
}

export interface WaitQuestion {
  question: string
  header: string
  options: WaitOption[]
  multiSelect: boolean
}

// Something Claude waits for: a question held for the window or a permission request.
export interface Wait {
  id: string
  kind: 'question' | 'permission'
  session_id: string
  agent_id?: string
  terminal_id?: string
  flow_id?: string
  flow_title?: string
  tool_name?: string
  detail?: string
  state: 'held' | 'terminal'
  created_at: string
  questions?: WaitQuestion[]
}

export interface DashboardState {
  workflows: WorkflowState[]
  flows: Flow[]
  waits: Wait[]
  recent_events: Event[]
  governance: { total_chunks: number; by_type: Array<{ type: string; count: number }> }
  vexor_available: boolean
  ws_clients: number
  ts: string
}

export interface WsMessage {
  type: string
  payload?: unknown
}

export interface VersionInfo {
  current: string
  latest: string
  update_available: boolean
  release_url: string
  release_notes: string
  sync_required: boolean
  skipped_files: string[]
}

// Agent & Skill types
export interface AgentDef {
  name: string
  description: string
  tools: string[]
  model?: string
  skills: string[]
  body: string
  file_path: string
}

export interface SkillDef {
  name: string
  description: string
  disable_model_invocation: boolean
  argument_hint?: string
  body: string
  has_resources: boolean
  resource_dirs: string[]
  dir_path: string
}

export interface AgentsResponse {
  claude_code: AgentDef[]
}

export interface AgentDetail {
  name: string
  claude_code?: AgentDef
}

export interface SkillsResponse {
  skills: SkillDef[]
}

export interface RuleDef {
  name: string
  title: string
  body: string
  file_path: string
}

export interface RulesResponse {
  rules: RuleDef[]
}

export type PastItem = { kind: 'workflow'; data: WorkflowState }

export interface PastItemsResponse {
  items: PastItem[]
  total: number
  offset: number
  limit: number
}

export interface LLMConfig {
  provider: string
  model: string
  api_key: string
  base_url: string
  timeout: number
  max_tokens: number
  temperature: number
  max_retries: number
  concurrency: number
  min_request_interval_ms?: number
  context_tokens?: number
}

// Voice settings. Keys are write-only: the server answers has_key, never a key.
export interface VoiceConfig {
  stt: { endpoint: string; model: string; language: string; has_key: boolean }
  tts: { endpoint: string; model: string; voice: string; has_key: boolean }
  silence_ms: number
}

// A key left out keeps the stored one; '' clears it.
export interface VoiceConfigUpdate {
  stt: { endpoint: string; model: string; language: string; api_key?: string }
  tts: { endpoint: string; model: string; voice: string; api_key?: string }
  silence_ms: number
}

// Wiki

export interface WikiPage {
  id: string
  page_type: 'summary' | 'entity' | 'concept' | 'answer' | 'index'
  title: string
  content: string
  status: 'draft' | 'published' | 'stale' | 'archived'
  staleness_score: number
  source_hashes: string[]
  tags: string[]
  metadata: Record<string, unknown>
  generated_by: string
  version: number
  created_at: string
  updated_at: string
}

export interface WikiLink {
  id: string
  from_page_id: string
  to_page_id: string
  link_type: 'related' | 'parent' | 'child' | 'contradicts' | 'supersedes' | 'cites'
  strength: number
  created_at: string
}

export interface WikiPageRef {
  id: string
  page_id: string
  source_type: string
  source_id: string
  excerpt: string
  created_at: string
}

export interface WikiGraphData {
  nodes: { id: string; title: string; page_type: string; status: string; staleness_score: number }[]
  edges: { from_page_id: string; to_page_id: string; link_type: string; strength: number }[]
}

export interface WikiQueryResult {
  answer: string
  citations: { source_type: string; source_id: string; excerpt: string; relevance: number }[]
  wiki_page_id: string | null
  tokens_used: number
}

export interface VaultStatus {
  last_sync: string | null
  file_count: number
  vault_path: string
  errors: string[]
}

export interface WikiConfig {
  enabled: boolean
  ingest_on_event: boolean
  max_pages_per_ingest: number
  staleness_threshold: number
  max_page_size_tokens: number
  vault_path: string
  vault_sync_on_save: boolean
  onboarding_depth: string
  onboarding_max_pages: number
}

export interface OnboardingProgress {
  job_id: string
  status: 'idle' | 'scanning' | 'generating' | 'linking' | 'syncing' | 'complete' | 'failed'
  current_page: string
  generated: number
  total: number
  errors: string[]
  result?: OnboardingResult
}

export interface OnboardingResult {
  pages_generated: number
  pages_failed: number
  pages_skipped: number
  links_created: number
  vault_synced: boolean
  output_dir?: string
  duration: number
  tokens_used: number
  errors: string[]
  page_ids: string[]
}

// Language
export type Language = 'sk' | 'en'

// Comms: cross-runtime agent messaging
export type CommsRuntime = 'claude-code' | 'codex' | 'opencode'

export interface Peer {
  session_key: string
  runtime: CommsRuntime
  handle: string
  project: string
  started_at: string
  last_seen_at: string
  ended_at?: string
  active: boolean
}

export interface CommsMessage {
  id: number
  from_key: string
  from_handle: string
  from_runtime: string
  to: string
  kind: string // the server still lists old messages with removed kinds
  body: string
  created_at: string
  recipients?: string[]
}

// GET /api/peers
export interface PeersState {
  peers: Peer[]
  auto_paused: boolean // automatic wake-ups hit the limit and wait for the user
}

export interface SendMessageResult {
  message: CommsMessage
  recipients: number
  not_listening?: string[] // handles of OpenCode sessions nobody waits for messages in
}

// GET /api/retrieve/status, vexor_index (api.VexorIndexStatus); also the vexor_index WebSocket event
export interface VexorIndexStatus {
  indexing: boolean
  pending: boolean // files changed since the last run started
  last_started_at?: string
  last_duration_ms?: number
  last_error?: string
  next_run_at?: string // only while pending
  interval_min: number
}

// GET /api/superpowers (api.superpowersStatus)
export interface SuperpowersInstall {
  scope: 'user' | 'project' | string
  version: string
  marketplace: string
  project_path: string
  git_commit_sha: string
  marketplace_offers: string // what the marketplace offers instead of the latest: a version or "commit abc1234"
  marketplace_behind: boolean // the marketplace offers less than the latest release
  enabled: boolean // enabledPlugins in the settings file of the install's scope
}

export interface SuperpowersStatus {
  installed: SuperpowersInstall[]
  latest: string // "" when GitHub could not be reached
  latest_url: string
  verified: string[]
  marketplaces: Record<string, { version: string; sha: string }>
  update_available: boolean
  updating: boolean
  enabled_here: boolean // Claude Code loads Superpowers in this project's sessions
}

// WebSocket superpowers_update: output lines, then one message with done
export interface SuperpowersUpdateEvent {
  msg?: string
  done?: boolean
  error?: string
}

// GET/PUT /api/roles: the model and effort each role runs with
export interface RoleSetting {
  model: string
  effort: string
  mode?: string // permission mode a session starts in; only on lead and coordinator
  allow_bypass?: boolean // false forbids the bypass mode, unset or true allows it; only on lead and coordinator
}

// One layer of the table (global, project) or the effective table; a layer may fill only some cells.
export interface RolesTable {
  agents?: Record<string, Partial<Record<Difficulty, RoleSetting>>>
  lead?: RoleSetting
  coordinator?: RoleSetting
}

export interface RolesResponse {
  table: RolesTable // the effective table
  default: RolesTable // the built-in table
  global: RolesTable
  project: RolesTable
  sources: Record<string, 'default' | 'global' | 'project'> // keyed "implement.hard", "lead", "coordinator"
  catalog: { model: string; efforts: string[] }[]
  catalog_error: string
  labels: Record<string, string>
}

// GET /api/roles/blocks: denials of the last `days` days per hook name
export interface RoleBlocks {
  days: number
  counts: Record<string, number>
}

// GET /api/claude-sessions: a Claude Code session and what it is doing now
export interface ClaudeSession {
  session_id: string
  terminal_id: string
  terminal_label?: string
  state: 'working' | 'waiting' | 'idle' | 'failed' | 'ended'
  role: string
  model: string
  tokens_in: number
  tokens_out: number
  // The context size and cost Claude Code's status line last reported; 0 until it does.
  context_tokens: number
  context_size: number
  cost_usd: number
}

// GET /api/claude-sessions: a cost warning. `scope` is `account` for the subscription's window,
// which is the same in every project.
export interface SessionAlert {
  id: string
  kind: 'session_cost' | 'flow_cost' | 'five_hour'
  scope: 'project' | 'account'
  text: string
  session_id?: string
  terminal_id?: string
  flow_id?: string
}

// GET/PUT /config/cost: the thresholds of the cost alerts; 0 switches an alert off.
export interface CostConfig {
  session_usd: number
  flow_usd: number
  five_hour_percent: number
}

// GET /api/sessions/check: a session compared with the roles table
export interface SessionCheck {
  session_id: string
  terminal_label: string
  role: string
  model: string
  expected_model: string
  expected_effort: string
  launched_effort: string
  // The effort level Claude Code reported for the main thread; '' until one is reported.
  reported_effort: string
  overrides: string[]
  mismatch: string[]
  tokens_in: number
  tokens_out: number
  outside_app: boolean
}

export interface SessionsCheckResponse {
  sessions: SessionCheck[]
  fast_mode_user: boolean
  // Sessions whose transcript has assistant lines but yielded no tokens: the format may have changed.
  usage_unreadable: number
}

// GET /api/memory/auto: the project's Claude Code auto memory against what a session loads
export interface AutoMemoryTopic {
  name: string
  bytes: number
  modified: string
}

export interface AutoMemory {
  dir: string
  exists: boolean
  limits: { lines: number; bytes: number }
  index: { lines: number; bytes: number; longest_line: number; longest_line_number: number; over: boolean }
  topics: AutoMemoryTopic[]
}

// GET /api/usage: token usage of the last days
export interface AgentUsage {
  flow_id: string
  flow_title: string
  role: string
  difficulty: Difficulty | ''
  model: string
  count: number
  tokens_in: number
  tokens_out: number
}

export interface SessionUsage {
  role: string
  model: string
  flow_id: string
  tokens_in: number
  tokens_out: number
  cost_usd: number
}

// PlanWindow is one subscription limit window: percent used (0–100) and reset time in Unix seconds.
export interface PlanWindow {
  used_percentage: number
  resets_at: number
}

// PlanUsage is the account's limit windows as the status line saved them last.
export interface PlanUsage {
  five_hour: PlanWindow | null
  seven_day: PlanWindow | null
  updated_at: string | null
}

export interface UsageResponse {
  agents: AgentUsage[]
  sessions: SessionUsage[]
}

// ToolUsageResponse is GET /api/usage/tools: calls of each Stratus MCP tool and memory events.
export interface ToolUsageResponse {
  days: number
  tools: { tool: string; calls: number }[]
  events: { actor: string; type: string; count: number }[]
}
