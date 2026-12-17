import type { Flow, FlowStepStatus } from './types'

export const STEP_LABELS: Record<string, string> = {
  clarify: 'Ujasnenie',
  diagnose: 'Príčina',
  plan: 'Plán',
  implement: 'Realizácia',
  finish: 'Zlúčenie',
}

export function stepClass(status: FlowStepStatus): string {
  return status
}

export function taskProgress(flow: Flow): { done: number; total: number } {
  const tasks = flow.tasks ?? []
  return { done: tasks.filter(t => t.status === 'done').length, total: tasks.length }
}
