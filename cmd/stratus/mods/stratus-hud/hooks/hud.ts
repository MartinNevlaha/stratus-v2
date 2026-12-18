// What the HUD shows, worked out from Stratus API payloads: which flow is this
// session's, how it reads on the band, and the denials worth a toast.

import type { Denial, Flow } from '../types'

// Slovak names of the flow steps, as flow/catalog.go labels them; the API sends the keys only.
const STEP_LABELS: Record<string, string> = {
  clarify: 'Ujasnenie',
  diagnose: 'Príčina',
  plan: 'Plán',
  implement: 'Realizácia',
  finish: 'Zlúčenie',
}

export const stepLabel = (key: string) => STEP_LABELS[key] ?? key

const DIFFICULTY_LABELS: Record<string, string> = { simple: 'jednoduchá', normal: 'bežná', hard: 'náročná' }

// A task without a level, or with one this HUD does not know, counts as normal, as the server does.
export const difficultyLabel = (difficulty: string) => DIFFICULTY_LABELS[difficulty] ?? DIFFICULTY_LABELS.normal

const updatedAt = (f: Flow) => Date.parse(f.updated_at) || 0

// This session's running flow; of several, the most recently updated. Another session's flow is never shown.
export function pickFlow(flows: readonly Flow[], sessionId: string): Flow | null {
  let picked: Flow | null = null
  for (const f of flows) {
    if (f.status !== 'running' || !f.sessions.includes(sessionId)) continue
    if (picked === null || updatedAt(f) > updatedAt(picked)) picked = f
  }
  return picked
}

// What the plan's approval stands at; null while the flow has no plan.
export function approvalLabel(f: Flow): string | null {
  if (!f.plan_rel) return null
  if (!f.approval) return 'čaká na schválenie'
  return f.approval.stale ? 'schválenie neplatí' : 'plán schválený'
}

// A long title leaves the rest room on the band. Counted in code points, not UTF-16 units.
const TITLE_MAX = 40
const clip = (text: string) => {
  const points = [...text]
  return points.length > TITLE_MAX ? `${points.slice(0, TITLE_MAX).join('')}…` : text
}

// ◆ title · running step (else last done) · úlohy 1/3 · plán schválený
export function flowBand(f: Flow): string {
  const steps = f.steps ?? []
  const step = steps.find(s => s.status === 'running') ?? steps.filter(s => s.status === 'done').at(-1)
  const tasks = f.tasks ?? []
  const approval = approvalLabel(f)
  return [
    `◆ ${clip(f.title)}`,
    ...(step ? [stepLabel(step.key)] : []),
    ...(tasks.length > 0 ? [`úlohy ${tasks.filter(t => t.status === 'done').length}/${tasks.length}`] : []),
    ...(approval ? [approval] : []),
  ].join(' · ')
}

type DenialEvent = { id: number; ts: string; refs?: Record<string, unknown> | null }

// hook_denial events as posted by hooks/audit.go, newest first.
export function denialsOf(events: readonly DenialEvent[]): Denial[] {
  return events
    .map(ev => ({
      id: ev.id,
      ts: ev.ts,
      hook: String(ev.refs?.hook ?? ''),
      tool: String(ev.refs?.tool_name ?? ''),
      reason: String(ev.refs?.reason ?? ''),
      sessionId: String(ev.refs?.session_id ?? ''),
    }))
    .sort((a, b) => b.id - a.id)
}

// Denials newer than lastSeen that belong to this session, oldest first.
export function freshDenials(denials: readonly Denial[], lastSeen: number, sessionId: string): Denial[] {
  return denials.filter(d => d.id > lastSeen && d.sessionId === sessionId).reverse()
}

// Control characters in API strings (an escape sequence in a title, say) would reach the
// terminal through the band and toasts; newlines and tabs stay for the plan's Markdown.
const CONTROL = /[\u0000-\u0008\u000b-\u001f\u007f-\u009f]/g

export function parseClean<T>(text: string): T {
  return JSON.parse(text, (_key, value: unknown) => (typeof value === 'string' ? value.replace(CONTROL, '') : value)) as T
}
