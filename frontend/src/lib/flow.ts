import type { Difficulty, Flow, FlowStepStatus } from './types'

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

export function stepClass(status: FlowStepStatus): string {
  return status
}

export function taskProgress(flow: Flow): { done: number; total: number } {
  const tasks = flow.tasks ?? []
  return { done: tasks.filter(t => t.status === 'done').length, total: tasks.length }
}
