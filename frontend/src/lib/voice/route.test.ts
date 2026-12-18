import { describe, it, expect } from 'vitest'
import type { Wait, WaitQuestion } from '../types'
import { routeSentence } from './route'

function q(question: string, labels: string[], multiSelect = false): WaitQuestion {
  return {
    question,
    header: '',
    multiSelect,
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

const base = { sessionId: 's1', waits: [] as Wait[], dialogOnScreen: false }

describe('routeSentence', () => {
  it('should ignore empty text', () => {
    expect(routeSentence({ ...base, text: '' })).toEqual({ kind: 'ignore' })
    expect(routeSentence({ ...base, text: '   ' })).toEqual({ kind: 'ignore' })
  })

  it('should ignore text that is only punctuation', () => {
    expect(routeSentence({ ...base, text: '... ?!' })).toEqual({ kind: 'ignore' })
  })

  it('should send a sentence when nothing is open', () => {
    expect(routeSentence({ ...base, text: 'spusti testy' })).toEqual({ kind: 'send' })
  })

  it('should hold while a permission wait of the session is open', () => {
    const waits = [wait({ kind: 'permission', state: 'terminal' })]
    expect(routeSentence({ ...base, text: 'áno', waits })).toEqual({ kind: 'hold', reason: 'permission' })
  })

  it('should hold while a release wait of the session is open', () => {
    const waits = [wait({ kind: 'release' })]
    expect(routeSentence({ ...base, text: 'áno', waits })).toEqual({ kind: 'hold', reason: 'permission' })
  })

  it('should hold a sentence while a question wait is not held', () => {
    const waits = [wait({ state: 'terminal', questions: [q('Pokračovať?', ['Áno', 'Nie'])] })]
    expect(routeSentence({ ...base, text: 'áno', waits })).toEqual({ kind: 'hold', reason: 'permission' })
  })

  it('should hold with "multi" when a held wait has two questions', () => {
    const waits = [wait({ questions: [q('A?', ['x', 'y']), q('B?', ['z', 'w'])] })]
    expect(routeSentence({ ...base, text: 'x', waits })).toEqual({ kind: 'hold', reason: 'multi' })
  })

  it('should hold with "multi" when two held questions are open at once', () => {
    const waits = [
      wait({ id: 'w1', questions: [q('A?', ['x', 'y'])] }),
      wait({ id: 'w2', questions: [q('B?', ['z', 'w'])] }),
    ]
    expect(routeSentence({ ...base, text: 'x', waits })).toEqual({ kind: 'hold', reason: 'multi' })
  })

  it('should hold with "permission" before "multi" when both are open', () => {
    const waits = [
      wait({ id: 'w1', questions: [q('A?', ['x', 'y']), q('B?', ['z', 'w'])] }),
      wait({ id: 'w2', kind: 'permission', state: 'terminal' }),
    ]
    expect(routeSentence({ ...base, text: 'x', waits })).toEqual({ kind: 'hold', reason: 'permission' })
  })

  it('should answer a held single question with the named label', () => {
    const waits = [wait({ questions: [q('Pokračovať?', ['Áno', 'Nie'])] })]
    expect(routeSentence({ ...base, text: 'Áno, prosím.', waits })).toEqual({
      kind: 'answer',
      waitId: 'w1',
      answers: { 'Pokračovať?': 'Áno' },
      label: 'Áno',
    })
  })

  it('should answer with the sentence itself when no label is named', () => {
    const waits = [wait({ questions: [q('Ako sa to volá?', ['Alfa', 'Beta'])] })]
    const route = routeSentence({ ...base, text: ' Nazvi to Gama. ', waits })
    expect(route).toEqual({
      kind: 'answer',
      waitId: 'w1',
      answers: { 'Ako sa to volá?': 'Nazvi to Gama.' },
    })
    expect(route).not.toHaveProperty('label')
  })

  it('should answer with the sentence itself when a label is only a word of a long sentence', () => {
    const waits = [wait({ questions: [q('Pokračovať?', ['Áno', 'Nie'])] })]
    expect(routeSentence({ ...base, text: 'Nie som si istý, skús to inak.', waits })).toEqual({
      kind: 'answer',
      waitId: 'w1',
      answers: { 'Pokračovať?': 'Nie som si istý, skús to inak.' },
    })
  })

  it('should answer with the sentence itself when a long sentence names a label and a number', () => {
    const waits = [wait({ questions: [q('Pokračovať?', ['Áno', 'Nie'])] })]
    expect(routeSentence({ ...base, text: 'Áno, asi to druhé', waits })).toEqual({
      kind: 'answer',
      waitId: 'w1',
      answers: { 'Pokračovať?': 'Áno, asi to druhé' },
    })
  })

  it('should answer a multi-select question with the named labels joined by ", "', () => {
    const waits = [wait({ questions: [q('Čo spustiť?', ['Testy', 'Lint', 'Build'], true)] })]
    expect(routeSentence({ ...base, text: 'build a testy', waits })).toEqual({
      kind: 'answer',
      waitId: 'w1',
      answers: { 'Čo spustiť?': 'Testy, Build' },
      label: 'Testy, Build',
    })
  })

  it('should answer a multi-select question with the sentence when none is named', () => {
    const waits = [wait({ questions: [q('Čo spustiť?', ['Testy', 'Lint'], true)] })]
    expect(routeSentence({ ...base, text: 'nič', waits })).toEqual({
      kind: 'answer',
      waitId: 'w1',
      answers: { 'Čo spustiť?': 'nič' },
    })
  })

  it('should ignore waits of other sessions', () => {
    const waits = [
      wait({ session_id: 's2', kind: 'permission', state: 'terminal' }),
      wait({ id: 'w2', session_id: 's2', questions: [q('Pokračovať?', ['Áno', 'Nie'])] }),
    ]
    expect(routeSentence({ ...base, text: 'áno', waits })).toEqual({ kind: 'send' })
  })

  it('should hold when a dialog is on screen and no wait is known', () => {
    expect(routeSentence({ ...base, text: 'áno', dialogOnScreen: true })).toEqual({
      kind: 'hold',
      reason: 'permission',
    })
  })

  it('should answer a held question rather than hold when a dialog is also on screen', () => {
    const waits = [wait({ questions: [q('Pokračovať?', ['Áno', 'Nie'])] })]
    expect(routeSentence({ ...base, text: 'nie', waits, dialogOnScreen: true }).kind).toBe('answer')
  })

  it('should answer when a held question is open beside waits of another session', () => {
    const waits = [
      wait({ id: 'w9', session_id: 's2', kind: 'permission' }),
      wait({ questions: [q('Pokračovať?', ['Áno', 'Nie'])] }),
    ]
    expect(routeSentence({ ...base, text: 'nie', waits }).kind).toBe('answer')
  })
})
