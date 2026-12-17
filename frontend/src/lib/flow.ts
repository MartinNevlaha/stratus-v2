import type { Difficulty, Flow, FlowStepStatus, ReleaseKind } from './types'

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

// Labels of release.Kind.Label(), in the order the window lists the kinds.
const RELEASE_LABELS: Record<ReleaseKind, string> = {
  push: 'push',
  'merge-main': 'zlúčenie do hlavnej vetvy',
  'pr-merge': 'zlúčenie PR',
  deploy: 'nasadenie',
}

export function releaseLabel(kind: string): string {
  return RELEASE_LABELS[kind as ReleaseKind] ?? kind
}

// "push", "push a nasadenie", "push, zlúčenie PR a nasadenie" — like the server's reason.
export function releaseKindsText(kinds: string[] | undefined): string {
  const labels = (kinds ?? []).map(releaseLabel)
  return labels.length > 1 ? `${labels.slice(0, -1).join(', ')} a ${labels[labels.length - 1]}` : labels.join('')
}

// The kinds the user granted until the flow ends.
export function grantedLabels(flow: Flow): string[] {
  const grants = flow.release_grants ?? {}
  return (Object.keys(RELEASE_LABELS) as ReleaseKind[]).filter(k => grants[k]).map(k => RELEASE_LABELS[k])
}

export function stepClass(status: FlowStepStatus): string {
  return status
}

export function taskProgress(flow: Flow): { done: number; total: number } {
  const tasks = flow.tasks ?? []
  return { done: tasks.filter(t => t.status === 'done').length, total: tasks.length }
}
