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
  review_generation?: number
  runtime?: string
  runtime_session_id?: string
  id: string
  type: 'spec' | 'bug' | 'e2e'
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
  native_agent_id?: string
  turn_id?: string
  runtime?: string
  usage_available?: boolean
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
}

export interface TranscriptStep {
  kind: 'tool' | 'text'
  name?: string
  summary?: string
  text?: string
}

export interface AgentTranscript {
  runtime?: string
  usage_available?: boolean
  steps: TranscriptStep[]
  usage: { input_tokens: number; output_tokens: number; cache_read_tokens: number; cache_creation_tokens: number } | null
}

export interface MissionAgent extends WorkflowAgent {
  workflow_title: string
  idle: boolean
}

export interface ReviewState {
  status: 'awaiting' | 'running' | 'unverified' | 'outdated' | 'PASS' | 'FAIL'
  agent_id?: string
  must_fix: number
  should_fix: number
  suggestion: number
  reviews: number
  loops: number
}

export interface WorkflowAgentsResponse {
  review?: ReviewState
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

export interface DashboardState {
  workflows: WorkflowState[]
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
}

export interface InsightConfig {
  enabled: boolean
  interval: number
  llm: LLMConfig
}

export interface SolutionPattern {
  id: string
  problem_class: string
  solution_pattern: string
  repo_type: string
  success_rate: number
  occurrence_count: number
  example_artifacts: string[]
  confidence: number
  first_seen: string
  last_seen: string
}

export interface ProblemStats {
  id: string
  problem_class: string
  repo_type: string
  best_agent: string
  best_workflow: string
  success_rate: number
  occurrence_count: number
  avg_cycle_time: number
  agents_success: Record<string, number>
}

export interface KBRecommendation {
  solution: SolutionPattern | null
  best_agent: string
  agent_success_rate: number
}

export interface KBStats {
  solution_patterns: number
  problem_classes: number
}

// Self-Evolving System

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
  asset_proposals: number
}

// Language
export type Language = 'sk' | 'en'

// Comms: cross-runtime agent messaging
export type CommsRuntime = 'claude-code' | 'codex'
export type MessageKind = 'text' | 'done' | 'question' | 'task_assigned' | 'task_update' | 'task_done'
export type SharedTaskStatus = 'open' | 'claimed' | 'done' | 'cancelled'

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
  kind: MessageKind
  body: string
  task_id?: number
  created_at: string
  recipients?: string[]
}

export interface SendMessageResult {
  message: CommsMessage
  recipients: number
}

export interface SharedTask {
  id: number
  title: string
  description: string
  status: SharedTaskStatus
  created_by: string
  created_by_handle: string
  assignee?: string
  assignee_handle?: string
  result: string
  created_at: string
  updated_at: string
}

export interface SharedTaskPatch {
  actor: string
  status?: SharedTaskStatus
  result?: string
  assignee?: string
}

export interface CiFailureRun {
  run_id: number
  url: string
  workflow: string
  title: string
  head_sha: string
  branch: string
  conclusion: string
  created_at: string
}

export interface CiFailureResponse {
  available: boolean
  reason?: string
  note?: string
  failure: CiFailureRun | null
  local?: { head_sha: string; head_matches: boolean; dirty: boolean }
  log_excerpt?: string
  draft?: { title: string; task_text: string }
  warnings: string[]
}
