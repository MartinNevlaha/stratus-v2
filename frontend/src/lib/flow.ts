import type { Difficulty, Flow, FlowStepStatus, SessionCheck, TranscriptStep, WorkflowAgent } from './types'

export const STEP_LABELS: Record<string, string> = {
  clarify: 'Ujasnenie',
  diagnose: 'Príčina',
  plan: 'Plán',
  implement: 'Realizácia',
  finish: 'Zlúčenie',
}

export const DIFFICULTY_LABELS: Record<Difficulty, string> = {
  simple: 'jednoduchá',
  normal: 'bežná',
  hard: 'náročná',
}

// Slovak names of the roles, as the roles table shows them: the four agent roles and the
// two sessions Stratus starts.
export const ROLE_LABELS: Record<string, string> = {
  plan: 'Návrh a plán',
  diagnose: 'Diagnostika',
  implement: 'Implementácia',
  review: 'Kontrola',
  lead: 'Vedenie',
  coordinator: 'Koordinátor',
}

export function roleLabel(role: string): string {
  return ROLE_LABELS[role] ?? role
}

// "Implementácia · úloha 6 · náročná · sonnet/high"; empty for an agent without a role.
export function agentRoleLine(a: WorkflowAgent): string {
  if (!a.role_label) return ''
  const parts = [a.role_label]
  if (a.final) parts.push('záverečná kontrola')
  else if (a.tasks?.length === 1) parts.push(`úloha ${a.tasks[0]}`)
  else if (a.tasks?.length) parts.push(`úlohy ${a.tasks.join(', ')}`)
  if (a.difficulty) parts.push(DIFFICULTY_LABELS[a.difficulty])
  if (a.model) parts.push(agentModelLine(a))
  return parts.join(' · ')
}

// The model of an agent with its effort: the level it reported, else the one its launch requested.
export function agentModelLine(a: WorkflowAgent): string {
  const effort = a.reported_effort || a.effort
  return effort ? `${a.model ?? ''}/${effort}` : (a.model ?? '')
}

const EFFORT_OVERRIDE = 'CLAUDE_CODE_EFFORT_LEVEL='

// The effort a session runs with: the level it reported, else its override variable when set,
// else the one it was launched with.
export function sessionEffort(s: SessionCheck): string {
  if (s.reported_effort) return s.reported_effort
  const override = s.overrides.find(o => o.startsWith(EFFORT_OVERRIDE))
  return override ? override.slice(EFFORT_OVERRIDE.length) : s.launched_effort
}

export function stepClass(status: FlowStepStatus): string {
  return status
}

export function taskProgress(flow: Flow): { done: number; total: number } {
  const tasks = flow.tasks ?? []
  return { done: tasks.filter(t => t.status === 'done').length, total: tasks.length }
}

export type ActivityKind = 'write' | 'read' | 'run' | 'think' | 'use'

const TOOL_ACTIVITY: Record<string, { kind: ActivityKind; verb: string }> = {
  Write: { kind: 'write', verb: 'upravuje' },
  Edit: { kind: 'write', verb: 'upravuje' },
  NotebookEdit: { kind: 'write', verb: 'upravuje' },
  Read: { kind: 'read', verb: 'číta' },
  Grep: { kind: 'read', verb: 'číta' },
  Glob: { kind: 'read', verb: 'číta' },
  Bash: { kind: 'run', verb: 'spúšťa' },
}

// What an agent does in a step; without a running step it thinks.
export function activityOf(step?: TranscriptStep): { kind: ActivityKind; verb: string } {
  if (!step) return { kind: 'think', verb: 'premýšľa' }
  if (step.kind === 'text') return { kind: 'think', verb: 'píše' }
  return TOOL_ACTIVITY[step.name ?? ''] ?? { kind: 'use', verb: 'používa' }
}

// "48 s", "2 min 17 s", "1 h 5 min".
export function elapsed(ms: number): string {
  const s = Math.max(0, Math.floor(ms / 1000))
  if (s < 60) return `${s} s`
  const [big, small, units] = s < 3600 ? [Math.floor(s / 60), s % 60, ['min', 's']] : [Math.floor(s / 3600), Math.floor((s % 3600) / 60), ['h', 'min']]
  return small ? `${big} ${units[0]} ${small} ${units[1]}` : `${big} ${units[0]}`
}
