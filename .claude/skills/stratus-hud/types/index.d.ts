export type FlowStep = { key: string; status: string }

export type FlowTask = { index: number; title: string; status: string; difficulty: string; difficulty_by: string }

export type Approval = { at: string; by: string; summary: string; plan_rel: string; plan_sha: string; tasks: number; stale?: boolean }

export type Flow = {
  id: string
  title: string
  status: string
  sessions: string[]
  steps: FlowStep[] | null
  tasks: FlowTask[] | null
  plan_rel?: string
  approval?: Approval | null
  updated_at: string
}

export type Denial = { id: number; ts: string; hook: string; tool: string; reason: string; sessionId: string }

export type Snapshot = { isOnline: boolean; flow: Flow | null; denials: Denial[] }

declare module 'claude-code' {
  interface PluginState {
    'stratus-hud': { snapshot: Snapshot | null }
  }
}
