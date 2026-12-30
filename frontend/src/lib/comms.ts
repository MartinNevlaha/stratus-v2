import type { Peer } from './types'

export const RUNTIMES = ['claude-code', 'codex', 'opencode'] as const
export const MESSAGE_KINDS = ['text', 'done', 'question'] as const

/** Highlight classes: done and question stand out from plain text; any other kind (old task_* messages too) is plain. */
export function kindClass(kind: string): string {
  if (kind === 'done') return 'kind-done'
  if (kind === 'question') return 'kind-question'
  return 'kind-text'
}

export function toOptions(peers: Peer[]): string[] {
  return [...peers.filter((p) => p.active).map((p) => p.handle), ...RUNTIMES, '*']
}

/** Human-readable text for an API failure (UNKNOWN_RECIPIENT errors already list the active peers). */
export function describeCommsError(e: unknown): string {
  return e instanceof Error ? e.message : 'Unexpected error'
}

export function debounce(fn: () => void, ms: number): { call: () => void; cancel: () => void } {
  let timer: ReturnType<typeof setTimeout> | null = null
  const cancel = () => { if (timer) clearTimeout(timer); timer = null }
  return { call: () => { cancel(); timer = setTimeout(() => { timer = null; fn() }, ms) }, cancel }
}
