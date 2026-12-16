export type Task = { index: number; title: string; status: string }

export type Workflow = {
  id: string
  type: string
  phase: string
  complexity?: string
  title: string
  session_id?: string
  aborted: boolean
  tasks: Task[] | null
  total_tasks: number
  delegated_agents: Record<string, string[]> | null
  plan_content?: string
  design_content?: string
}

export type Denial = { id: number; ts: string; hook: string; tool: string; reason: string; sessionId: string }

export type Snapshot = { isOnline: boolean; workflow: Workflow | null; isOwn: boolean; denials: Denial[] }

export type Tab = 'workflow' | 'plan' | 'denials'

// A workflow change waiting for the person to confirm it in the pane.
export type Pending = { workflowId: string; kind: 'phase'; phase: string } | { workflowId: string; kind: 'abort' }

declare module 'claude-code' {
  interface PluginState {
    'stratus-hud': { snapshot: Snapshot | null; tab: Tab; pending: Pending | null }
  }
}
