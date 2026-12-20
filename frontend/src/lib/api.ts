import type {
  Flow,
  FlowLead,
  Difficulty,
  DashboardState,
  Event,
  SearchResult,
  WorkflowState,
  WorkflowAgentsResponse,
  AgentTranscript,
  WorkflowDenial,
  MissionAgent,
  RunComparison,
  WorkflowLog,
  ChangeSummary,
  VersionInfo,
  SuperpowersStatus,
  AgentsResponse,
  AgentDetail,
  SkillsResponse,
  SkillDef,
  RulesResponse,
  RuleDef,
  PastItemsResponse,
  LLMConfig,
  WikiPage,
  WikiLink,
  WikiPageRef,
  WikiGraphData,
  WikiQueryResult,
  VaultStatus,
  WikiConfig,
  OnboardingProgress,
  Peer,
  CommsMessage,
  VexorIndexStatus,
  SendMessageResult,
  RolesResponse,
  RolesTable,
  RoleBlocks,
  ClaudeSession,
  SessionsCheckResponse,
  AutoMemory,
  UsageResponse,
  ToolUsageResponse,
  PlanUsage,
  VerifyConfig,
  CostConfig,
  SessionAlert,
  VoiceConfig,
  VoiceConfigUpdate,
  Wait,
} from './types'

const BASE = '/api'

async function get<T>(path: string, params?: Record<string, string>): Promise<T> {
  const url = new URL(BASE + path, window.location.origin)
  if (params) {
    Object.entries(params).forEach(([k, v]) => url.searchParams.set(k, v))
  }
  
  const controller = new AbortController()
  const timeoutId = setTimeout(() => controller.abort(), 10000)
  
  try {
    const res = await fetch(url, { signal: controller.signal })
    if (!res.ok) throw new Error(`${res.status} ${await res.text()}`)
    return res.json()
  } finally {
    clearTimeout(timeoutId)
  }
}

async function post<T>(path: string, body?: unknown): Promise<T> {
  const res = await fetch(BASE + path, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: body !== undefined ? JSON.stringify(body) : undefined,
  })
  if (!res.ok) throw new Error(`${res.status} ${await res.text()}`)
  return res.json()
}

async function put<T>(path: string, body: unknown): Promise<T> {
  const res = await fetch(BASE + path, {
    method: 'PUT',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(body),
  })
  if (!res.ok) throw new Error(`${res.status} ${await res.text()}`)
  return res.json()
}

async function del<T>(path: string): Promise<T> {
  const res = await fetch(BASE + path, { method: 'DELETE' })
  if (!res.ok) throw new Error(`${res.status} ${await res.text()}`)
  return res.json()
}

// Dashboard
export const getDashboardState = () => get<DashboardState>('/dashboard/state')

// Events / Memory
export const searchEvents = (q: string, opts?: Record<string, string>) =>
  get<{ results: Event[]; count: number }>('/events/search', { q, ...opts })

export const saveEvent = (body: Partial<Event>) => post<{ id: number }>('/events', body)

export const getTimeline = (id: number, before = 10, after = 10) =>
  get<{ events: Event[]; anchor_id: number }>(`/events/${id}/timeline`, {
    before: String(before),
    after: String(after),
  })

// Retrieval
export const retrieve = (q: string, corpus?: string, topK = 10) =>
  get<{ results: SearchResult[]; count: number; query: string }>('/retrieve', {
    q,
    ...(corpus ? { corpus } : {}),
    top_k: String(topK),
  })

export const getRetrieveStatus = () =>
  get<{
    vexor_available: boolean
    vexor_index: VexorIndexStatus
    governance_available: boolean
    governance_stats: unknown
  }>('/retrieve/status')

export const triggerReIndex = () => post<{ status: string }>('/retrieve/index')

export const triggerVexorIndex = () => post<VexorIndexStatus>('/retrieve/vexor-index')

// Workflows
export const listFlows = (status: 'running' | 'done' | 'abandoned' | 'all' = 'running', limit = 20) =>
  get<{ flows: Flow[] }>('/flows', { status, limit: String(limit) })
export const closeFlow = (id: string) => post<Flow>(`/flows/${encodeURIComponent(id)}/close`)
export const startCoordinator = (flowId: string) =>
  post<{ terminal_id: string; label: string; warnings?: string[] }>(`/flows/${encodeURIComponent(flowId)}/coordinator`)
export const resumeFlow = (flowId: string, force = false) =>
  post<{ terminal_id: string; label: string; warnings: string[] }>(`/flows/${encodeURIComponent(flowId)}/resume`, { force })
export const getFlowLead = (flowId: string) => get<FlowLead>(`/flows/${encodeURIComponent(flowId)}/lead`)
export const startFlowLead = (flowId: string) =>
  post<{ terminal_id: string; label: string; warnings: string[] }>(`/flows/${encodeURIComponent(flowId)}/lead`)
export const freshContext = (flowId: string) =>
  post<{ terminal_id: string; label: string; continued: boolean }>(`/flows/${encodeURIComponent(flowId)}/fresh-context`)
export const setFlowReminders = (flowId: string, off: boolean) =>
  put<Flow>(`/flows/${encodeURIComponent(flowId)}/reminders`, { off })
export const resolveSuggestion = (flowId: string, action: 'add' | 'dismiss') =>
  post<Flow>(`/flows/${encodeURIComponent(flowId)}/suggestion`, { action })
export const listWaits = () => get<{ waits: Wait[] }>('/waits')
export const answerWait = (id: string, answers: Record<string, string>) =>
  post<unknown>(`/waits/${encodeURIComponent(id)}/answer`, { answers })
export const releaseWait = (id: string) => post<unknown>(`/waits/${encodeURIComponent(id)}/release`)
export const getQuestionsConfig = () => get<{ wait_seconds: number }>('/config/questions')
export const updateQuestionsConfig = (c: { wait_seconds: number }) =>
  put<{ wait_seconds: number }>('/config/questions', c)
export const getVerifyConfig = () => get<VerifyConfig>('/config/verify')
export const updateVerifyConfig = (c: VerifyConfig) => put<VerifyConfig>('/config/verify', c)
export const getCostConfig = () => get<CostConfig>('/config/cost')
export const updateCostConfig = (c: CostConfig) => put<CostConfig>('/config/cost', c)
export const getVoiceConfig = () => get<VoiceConfig>('/config/voice')
export const updateVoiceConfig = (body: VoiceConfigUpdate) => put<VoiceConfig>('/config/voice', body)
export const getRoles = () => get<RolesResponse>('/roles')
export const saveRoles = (scope: 'global' | 'project', table: RolesTable) =>
  put<RolesResponse>(`/roles?scope=${scope}`, table)
export const getRoleBlocks = () => get<RoleBlocks>('/roles/blocks')
export const listClaudeSessions = () =>
  get<{ sessions: ClaudeSession[]; alerts: SessionAlert[] }>('/claude-sessions')
export const getSessionsCheck = () => get<SessionsCheckResponse>('/sessions/check')
export const getAutoMemory = () => get<AutoMemory>('/memory/auto')
// The server answers 204, so there is no body to parse.
export async function openAutoMemory(name: string): Promise<void> {
  const res = await fetch(BASE + '/memory/auto/open', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ name }),
  })
  if (!res.ok) throw new Error(`${res.status} ${await res.text()}`)
}
export const getUsage = (days = 30) => get<UsageResponse>('/usage', { days: String(days) })
export const getToolUsage = (days = 30) => get<ToolUsageResponse>('/usage/tools', { days: String(days) })
export const getPlanUsage = () => get<PlanUsage>('/plan-usage')
export const setTaskDifficulty = (flowId: string, index: number, difficulty: Difficulty) =>
  put<Flow>(`/flows/${encodeURIComponent(flowId)}/tasks/${index}/difficulty`, { difficulty })
export const listWorkflows = () => get<WorkflowState[]>('/workflows')
export const getWorkflowAgents = (id: string) =>
  get<WorkflowAgentsResponse>(`/workflows/${encodeURIComponent(id)}/agents`)
export const getWorkflowDenials = (id: string) =>
  get<{ denials: WorkflowDenial[] }>(`/workflows/${encodeURIComponent(id)}/denials`)
export const getRunSummary = (id: string) =>
  get<{ markdown: string }>(`/workflows/${encodeURIComponent(id)}/run-summary`)
export const getRunComparison = (id: string) =>
  get<RunComparison>(`/workflows/${encodeURIComponent(id)}/comparison`)
export const getAgentTranscript = (workflowId: string, agentId: string) =>
  get<AgentTranscript>(`/workflows/${encodeURIComponent(workflowId)}/agents/${encodeURIComponent(agentId)}/transcript`)
export const resetTask = (workflowId: string, index: number) =>
  post<WorkflowState>(`/workflows/${encodeURIComponent(workflowId)}/tasks/${index}/reset`)
export const skipTask = (workflowId: string, index: number) =>
  post<WorkflowState>(`/workflows/${encodeURIComponent(workflowId)}/tasks/${index}/skip`)
export const listAllAgents = (params?: Record<string, string>) =>
  get<{ agents: MissionAgent[] }>('/workflow-agents', params)
export const abortWorkflow = (id: string) =>
  post<WorkflowState>(`/workflows/${encodeURIComponent(id)}/abort`)
export const getWorkflowLogs = (id: string) =>
  get<WorkflowLog[]>(`/workflows/${encodeURIComponent(id)}/logs`)
export const setWorkflowAgentStatus = (agentId: string, status: 'done' | 'failed') =>
  put<{ id: string; status: string }>(`/workflow-agents/${encodeURIComponent(agentId)}/status`, { status })
export const deleteWorkflow = (id: string) => del<{ deleted: boolean }>(`/workflows/${id}`)
export const listPastItems = (limit = 20, offset = 0) =>
  get<PastItemsResponse>('/past', { limit: String(limit), offset: String(offset) })

export const getWorkflow = (id: string) => get<WorkflowState>(`/workflows/${id}`)

export const getWorkflowSummary = (id: string) =>
  get<ChangeSummary | { status: string }>(`/workflows/${id}/summary`)

export const updateWorkflowSummary = (id: string, summary: Partial<ChangeSummary>) =>
  put<ChangeSummary>(`/workflows/${id}/summary`, summary)

export const transitionPhase = (id: string, phase: string) =>
  put<WorkflowState>(`/workflows/${id}/phase`, { phase })

export const setTasks = (id: string, tasks: string[]) =>
  post<WorkflowState>(`/workflows/${id}/tasks`, { tasks })

export const startTask = (id: string, index: number) =>
  post<WorkflowState>(`/workflows/${id}/tasks/${index}/start`)

export const completeTask = (id: string, index: number) =>
  post<WorkflowState>(`/workflows/${id}/tasks/${index}/complete`)

// System
export const getVersion = () => get<VersionInfo>('/system/version')
export const getSuperpowers = () => get<SuperpowersStatus>('/superpowers')
export const updateSuperpowers = () => post<{ accepted: boolean }>('/superpowers/update')
export const triggerUpdate = () => post<{ accepted: boolean }>('/system/update', {})

// STT
export const getSttStatus = () => get<{ available: boolean; endpoint: string }>('/stt/status')

// SttOffError: the server has no transcription endpoint (Settings → Hlas, an empty address).
// The server says so with sttOffMessage; any other 503 is the endpoint's own.
const sttOffMessage = 'STT not configured' // api/routes_dashboard.go handleSTTTranscribe

export class SttOffError extends Error {
  constructor() {
    super('STT error: 503 (transcription is off)')
  }
}

export async function transcribeAudio(blob: Blob, filename = 'recording.wav'): Promise<{ text: string }> {
  const form = new FormData()
  form.append('file', blob, filename)
  form.append('model', 'whisper-1')
  const res = await fetch(BASE + '/stt/transcribe', { method: 'POST', body: form })
  if (res.status === 503 && (await res.json().catch(() => null))?.error === sttOffMessage) throw new SttOffError()
  if (!res.ok) throw new Error(`STT error: ${res.status}`)
  return res.json()
}

// Speech: the server reads the text aloud through the configured endpoint and answers audio bytes.
export async function speak(text: string): Promise<ArrayBuffer> {
  const res = await fetch(BASE + '/voice/speech', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ text }),
  })
  if (!res.ok) throw new Error(`Speech error: ${res.status}`)
  return res.arrayBuffer()
}

// A sentence the user spoke into a terminal: the server remembers it, so the hook can ask for a short answer.
export async function recordVoiceSentence(sessionId: string, terminalId: string, text: string): Promise<string> {
  const res = await fetch(BASE + '/voice/sentences', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ session_id: sessionId, terminal_id: terminalId, text }),
  })
  if (!res.ok) throw new Error(`Voice sentence error: ${res.status}`)
  return (await res.json()).id
}

// Terminal file upload (any type; the server answers the stored absolute path)
export async function uploadTerminalFile(file: Blob, filename: string): Promise<{ path: string; filename: string }> {
  // The server refuses it too, but only after reading 100 MiB, and then closes the connection.
  if (file.size > 100 * 1024 * 1024) throw new Error('súbor je väčší ako 100 MB')
  const form = new FormData()
  form.append('file', file, filename)
  const res = await fetch(BASE + '/terminal/upload', { method: 'POST', body: form })
  if (res.status === 413) throw new Error('súbor je väčší ako 100 MB')
  if (!res.ok) throw new Error(`Upload error: ${res.status}`)
  return res.json()
}

// Agents
export const listAgents = () => get<AgentsResponse>('/agents')
export const getAgent = (name: string) => get<AgentDetail>(`/agents/${name}`)
export const createAgent = (data: { name: string; description: string; tools?: string[]; model?: string; skills?: string[]; body?: string }) =>
  post<{ status: string; name: string }>('/agents', data)
export const updateAgent = (name: string, data: { description: string; tools?: string[]; model?: string; skills?: string[]; body?: string }) =>
  put<{ status: string; name: string }>(`/agents/${name}`, data)
export const deleteAgent = (name: string) => del<{ status: string; name: string }>(`/agents/${name}`)
export const assignSkills = (name: string, skills: string[]) =>
  put<{ status: string; name: string; skills: string[] }>(`/agents/${name}/skills`, { skills })

// Skills
export const listSkills = () => get<SkillsResponse>('/skills')
export const getSkill = (name: string) => get<SkillDef>(`/skills/${name}`)
export const createSkill = (data: { name: string; description: string; disable_model_invocation?: boolean; argument_hint?: string; body?: string }) =>
  post<{ status: string; name: string }>('/skills', data)
export const updateSkill = (name: string, data: { description: string; disable_model_invocation?: boolean; argument_hint?: string; body?: string }) =>
  put<{ status: string; name: string }>(`/skills/${name}`, data)
export const deleteSkill = (name: string) => del<{ status: string; name: string }>(`/skills/${name}`)

// Rules
export const listRules = () => get<RulesResponse>('/rules')
export const getRule = (name: string) => get<RuleDef>(`/rules/${name}`)
export const createRule = (data: { name: string; title?: string; body?: string }) =>
  post<{ status: string; name: string }>('/rules', data)
export const updateRule = (name: string, data: { title?: string; body?: string }) =>
  put<{ status: string; name: string }>(`/rules/${name}`, data)
export const deleteRule = (name: string) => del<{ status: string; name: string }>(`/rules/${name}`)

export const getLLMConfig = () => get<LLMConfig>('/llm/config')
export const updateLLMConfig = (cfg: LLMConfig) =>
  put<LLMConfig>('/llm/config', cfg)

// --- Wiki ---

export const listWikiPages = (params?: { type?: string; status?: string; tag?: string; limit?: number; offset?: number }) => {
  const q = new URLSearchParams()
  if (params?.type) q.set('type', params.type)
  if (params?.status) q.set('status', params.status)
  if (params?.tag) q.set('tag', params.tag)
  if (params?.limit) q.set('limit', String(params.limit))
  if (params?.offset) q.set('offset', String(params.offset))
  return get<{ pages: WikiPage[]; count: number }>(`/wiki/pages${q.toString() ? '?' + q : ''}`)
}

export const getWikiPage = (id: string) =>
  get<{ page: WikiPage; links_from: WikiLink[]; links_to: WikiLink[]; refs: WikiPageRef[] }>(`/wiki/pages/${id}`)

export const searchWiki = (q: string, type?: string, limit?: number) => {
  const params = new URLSearchParams({ q })
  if (type) params.set('type', type)
  if (limit) params.set('limit', String(limit))
  return get<{ results: WikiPage[]; count: number; query: string }>(`/wiki/search?${params}`)
}

export const queryWiki = (query: string, persist = false, maxSources = 10) =>
  post<WikiQueryResult>('/wiki/query', { query, persist, max_sources: maxSources })

export const getWikiGraph = (type?: string, limit?: number) => {
  const params = new URLSearchParams()
  if (type) params.set('type', type)
  if (limit) params.set('limit', String(limit))
  return get<WikiGraphData>(`/wiki/graph${params.toString() ? '?' + params : ''}`)
}

// --- Vault Sync ---

export const triggerVaultSync = () =>
  post<{ status: string; message: string }>('/wiki/vault/sync', {})

export const getVaultStatus = () =>
  get<VaultStatus>('/wiki/vault/status')

export const getWikiConfig = () => get<WikiConfig>('/wiki/config')

export const updateWikiConfig = (cfg: WikiConfig) =>
  put<WikiConfig>('/wiki/config', cfg)

// Onboarding
export async function triggerOnboarding(opts: { depth?: string; output_dir?: string; max_pages?: number }): Promise<{ job_id: string; status: string; message: string }> {
  return post('/onboard', opts)
}

export async function getOnboardingStatus(): Promise<OnboardingProgress> {
  return get('/onboard/status')
}

// Language
export const getLanguage = () => get<{ language: string }>('/config/language')
export const setLanguage = (lang: 'sk' | 'en') =>
  put<{ language: string }>('/config/language', { language: lang })

// Comms (agent messaging)
export class CommsApiError extends Error {
  constructor(
    message: string,
    public status: number,
    public code?: string,
  ) {
    super(message)
    this.name = 'CommsApiError'
  }
}

async function commsRequest<T>(method: string, path: string, body?: unknown): Promise<T> {
  const res = await fetch(BASE + path, {
    method,
    headers: body !== undefined ? { 'Content-Type': 'application/json' } : undefined,
    body: body !== undefined ? JSON.stringify(body) : undefined,
  })
  if (res.ok) return res.json()
  const data: { error?: string; code?: string } = await res.json().catch(() => ({}))
  throw new CommsApiError(data.error ?? `request failed (${res.status})`, res.status, data.code)
}

export const listPeers = async (): Promise<Peer[]> =>
  (await commsRequest<{ peers: Peer[] }>('GET', '/peers')).peers

export const renamePeer = (key: string, handle: string) =>
  commsRequest<Peer>('PATCH', `/peers/${encodeURIComponent(key)}`, { handle })

export const listCommsMessages = async (peer?: string, limit = 200): Promise<CommsMessage[]> => {
  const q = new URLSearchParams({ limit: String(limit) })
  if (peer) q.set('peer', peer)
  return (await commsRequest<{ messages: CommsMessage[] }>('GET', `/messages?${q}`)).messages
}

export const sendCommsMessage = (to: string, kind: string, body: string) =>
  commsRequest<SendMessageResult>('POST', '/messages', { from: 'user', to, kind, body })
