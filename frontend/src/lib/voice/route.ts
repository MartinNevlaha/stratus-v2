// What a transcribed spoken sentence does. Pure: no I/O, the caller acts on the route.
import type { Wait } from '../types'
import { matchOptions, normalize } from './match'

export type Route =
  | { kind: 'answer'; waitId: string; answers: Record<string, string>; label?: string }
  | { kind: 'hold'; reason: 'permission' | 'multi' }
  | { kind: 'send' }
  | { kind: 'ignore' }

export interface RouteInput {
  text: string
  sessionId: string
  waits: Wait[]
  // The terminal currently shows a permission or question dialog (terminalShowsDialog).
  dialogOnScreen: boolean
}

export function routeSentence(input: RouteInput): Route {
  const text = input.text.trim()
  if (!normalize(text)) return { kind: 'ignore' }

  const waits = input.waits.filter((w) => w.session_id === input.sessionId)
  // A permission request or release card is decided in the terminal, never by voice, and a
  // question that is not held is shown in the terminal.
  if (waits.some((w) => w.kind !== 'question' || w.state !== 'held')) {
    return { kind: 'hold', reason: 'permission' }
  }
  // Voice answers only a single question; with more waits or parts the card answers.
  if (waits.length > 1 || (waits[0] && waits[0].questions?.length !== 1)) {
    return { kind: 'hold', reason: 'multi' }
  }
  const wait = waits[0]
  if (!wait) {
    return input.dialogOnScreen ? { kind: 'hold', reason: 'permission' } : { kind: 'send' }
  }

  const q = wait.questions![0]
  const named = matchOptions(text, q.options.map((o) => o.label), q.multiSelect)
  if (named.length === 0) return { kind: 'answer', waitId: wait.id, answers: { [q.question]: text } }
  // Several labels are joined as WaitCard joins them.
  const label = named.join(', ')
  return { kind: 'answer', waitId: wait.id, answers: { [q.question]: label }, label }
}
