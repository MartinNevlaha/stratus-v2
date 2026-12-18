// The Slovak sentences the window reads aloud. Pure: no I/O.
import type { Wait } from '../types'

const MAX_DETAIL = 120

function cut(detail: string): string {
  return detail.length > MAX_DETAIL ? `${detail.slice(0, MAX_DETAIL)}…` : detail
}

export function announceWait(w: Wait): string {
  if (w.kind === 'permission') {
    const what = [w.tool_name, w.detail && cut(w.detail)].filter(Boolean).join(' ')
    return `Claude žiada povolenie: ${what}. Povoliť sa dá len v termináli alebo cez Remote Control.`
  }
  if (w.kind === 'release') {
    return `Claude žiada súhlas: ${cut(w.detail ?? '')}. Rozhodni na karte v okne alebo v termináli.`
  }
  const questions = w.questions ?? []
  const first = questions[0]
  const labels = (first?.options ?? []).map((o) => o.label).join(', ')
  const head = `Claude sa pýta: ${first?.question ?? ''} Možnosti: ${labels}.`
  const byVoice = w.state === 'held' && questions.length === 1
  return `${head} ${byVoice ? 'Odpovedz hlasom.' : 'Odpovedz v termináli alebo na karte.'}`
}

export function announceSessionWaiting(): string {
  return 'Relácia čaká na teba.'
}

export function announceFlowEnded(title: string): string {
  return `Flow „${title}“ skončil.`
}
