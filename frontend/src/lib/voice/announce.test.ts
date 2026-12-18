import { describe, it, expect } from 'vitest'
import type { Wait, WaitQuestion } from '../types'
import { announceWait, announceSessionWaiting, announceFlowEnded } from './announce'

function q(question: string, labels: string[]): WaitQuestion {
  return {
    question,
    header: '',
    multiSelect: false,
    options: labels.map((label) => ({ label, description: '' })),
  }
}

function wait(over: Partial<Wait>): Wait {
  return {
    id: 'w1',
    kind: 'question',
    session_id: 's1',
    state: 'held',
    created_at: '2026-12-18T10:00:00Z',
    ...over,
  }
}

describe('announceWait', () => {
  it('should ask for a voice answer when a single question is held', () => {
    const w = wait({ questions: [q('Pokračovať?', ['Áno', 'Nie'])] })
    expect(announceWait(w)).toBe('Claude sa pýta: Pokračovať? Možnosti: Áno, Nie. Odpovedz hlasom.')
  })

  it('should send the user to the terminal when the question is not held', () => {
    const w = wait({ state: 'terminal', questions: [q('Pokračovať?', ['Áno', 'Nie'])] })
    expect(announceWait(w)).toBe(
      'Claude sa pýta: Pokračovať? Možnosti: Áno, Nie. Odpovedz v termináli alebo na karte.',
    )
  })

  it('should send the user to the card when the wait has more than one question', () => {
    const w = wait({ questions: [q('Prvá?', ['A', 'B']), q('Druhá?', ['C', 'D'])] })
    expect(announceWait(w)).toBe(
      'Claude sa pýta: Prvá? Možnosti: A, B. Odpovedz v termináli alebo na karte.',
    )
  })

  it('should name the tool and detail of a permission request', () => {
    const w = wait({ kind: 'permission', state: 'terminal', tool_name: 'Bash', detail: 'rm -rf build' })
    expect(announceWait(w)).toBe(
      'Claude žiada povolenie: Bash rm -rf build. Povoliť sa dá len v termináli alebo cez Remote Control.',
    )
  })

  it('should not leave a gap in a permission request without detail', () => {
    const w = wait({ kind: 'permission', state: 'terminal', tool_name: 'Bash' })
    expect(announceWait(w)).toBe(
      'Claude žiada povolenie: Bash. Povoliť sa dá len v termináli alebo cez Remote Control.',
    )
  })

  it('should cut a detail over 120 characters with an ellipsis', () => {
    const w = wait({ kind: 'permission', tool_name: 'Bash', detail: 'x'.repeat(130) })
    expect(announceWait(w)).toContain(`Bash ${'x'.repeat(120)}…. Povoliť`)
  })

  it('should keep a detail of exactly 120 characters whole', () => {
    const w = wait({ kind: 'permission', tool_name: 'Bash', detail: 'x'.repeat(120) })
    expect(announceWait(w)).toContain(`Bash ${'x'.repeat(120)}. Povoliť`)
  })

  it('should send the user to the card or terminal for a release card', () => {
    const w = wait({ kind: 'release', detail: 'git push origin main' })
    expect(announceWait(w)).toBe(
      'Claude žiada súhlas: git push origin main. Rozhodni na karte v okne alebo v termináli.',
    )
  })

  it('should cut the detail of a release card too', () => {
    const w = wait({ kind: 'release', detail: 'y'.repeat(121) })
    expect(announceWait(w)).toBe(
      `Claude žiada súhlas: ${'y'.repeat(120)}…. Rozhodni na karte v okne alebo v termináli.`,
    )
  })
})

describe('announceSessionWaiting', () => {
  it('should say the session waits', () => {
    expect(announceSessionWaiting()).toBe('Relácia čaká na teba.')
  })
})

describe('announceFlowEnded', () => {
  it('should name the flow in quotes', () => {
    expect(announceFlowEnded('Hlasový režim')).toBe('Flow „Hlasový režim“ skončil.')
  })
})
