import { describe, it, expect } from 'vitest'
import {
  normalizeMode, currentMode, applySessionState, shiftTabPresses, modeSwitchLocked, resolvePending, terminalShowsDialog,
  type TerminalInfo, type SessionInfo,
} from './terminals'

function terminal(over: Partial<TerminalInfo> = {}): TerminalInfo {
  return { id: 't1', kind: 'lead', label: 'Vedenie', permission_mode: 'default', created_at: '2026-12-17T10:00:00Z', session: null, ...over }
}

function session(over: Partial<SessionInfo> = {}): SessionInfo {
  return {
    session_id: 's1', terminal_id: 't1', state: 'working', waiting_type: '', message: '', error: '',
    permission_mode: 'plan', started_at: '2026-12-17T10:00:00Z', updated_at: '2026-12-17T10:00:00Z',
    context_tokens: 0, context_size: 0, cost_usd: 0, ...over,
  }
}

describe('normalizeMode', () => {
  it('should treat manual as default', () => {
    expect(normalizeMode('manual')).toBe('default')
    expect(normalizeMode('plan')).toBe('plan')
  })
})

describe('currentMode', () => {
  it('should prefer the mode the hook reported over the launch mode', () => {
    const t = terminal({ permission_mode: 'default', session: session({ permission_mode: 'plan' }) })
    expect(currentMode(t)).toBe('plan')
  })

  it('should fall back to the launch mode when no session reported one', () => {
    expect(currentMode(terminal({ permission_mode: 'acceptEdits' }))).toBe('acceptEdits')
    expect(currentMode(terminal({ session: session({ permission_mode: '' }), permission_mode: 'auto' }))).toBe('auto')
  })
})

describe('applySessionState', () => {
  it('should attach a session to its terminal', () => {
    const list = [terminal({ id: 't1' }), terminal({ id: 't2' })]
    const next = applySessionState(list, session({ terminal_id: 't2', state: 'waiting' }))
    expect(next[0].session).toBeNull()
    expect(next[1].session?.state).toBe('waiting')
  })

  it('should clear the session when it ended', () => {
    const list = [terminal({ session: session() })]
    const next = applySessionState(list, session({ state: 'ended' }))
    expect(next[0].session).toBeNull()
  })

  it('should leave the list alone when the terminal is unknown', () => {
    const list = [terminal()]
    expect(applySessionState(list, session({ terminal_id: 'zzz' }))).toEqual(list)
  })
})

describe('shiftTabPresses', () => {
  it('should need 2 presses from default to plan', () => {
    expect(shiftTabPresses('default', 'plan')).toBe(2)
  })

  it('should need 3 presses from plan to default', () => {
    expect(shiftTabPresses('plan', 'default')).toBe(3)
  })

  it('should need 0 presses for the current mode', () => {
    expect(shiftTabPresses('auto', 'auto')).toBe(0)
  })

  it('should treat manual as default', () => {
    expect(shiftTabPresses('manual', 'acceptEdits')).toBe(1)
  })

  it('should return null when the session is in dontAsk', () => {
    expect(shiftTabPresses('dontAsk', 'plan')).toBeNull()
  })

  it('should skip bypass in the cycle when the terminal runs without it', () => {
    expect(shiftTabPresses('default', 'auto', true)).toBe(3)
    expect(shiftTabPresses('default', 'auto')).toBe(4)
    expect(shiftTabPresses('auto', 'default', true)).toBe(1)
    expect(shiftTabPresses('plan', 'default', true)).toBe(2)
  })

  it('should return null for bypass when the terminal runs without it', () => {
    expect(shiftTabPresses('plan', 'bypassPermissions', true)).toBeNull()
    expect(shiftTabPresses('plan', 'bypassPermissions')).toBe(1)
  })

  it('should return null when a terminal without bypass reports the bypass mode', () => {
    expect(shiftTabPresses('bypassPermissions', 'plan', true)).toBeNull()
  })
})

describe('modeSwitchLocked', () => {
  it('should lock while a permission prompt is open', () => {
    expect(modeSwitchLocked(session({ state: 'waiting', waiting_type: 'permission_prompt' }))).toBe(true)
  })

  it('should not lock for idle_prompt', () => {
    expect(modeSwitchLocked(session({ state: 'waiting', waiting_type: 'idle_prompt' }))).toBe(false)
  })

  it('should not lock while working', () => {
    expect(modeSwitchLocked(session({ state: 'working' }))).toBe(false)
    expect(modeSwitchLocked(null)).toBe(false)
  })
})

describe('resolvePending', () => {
  const p = { expected: 'plan' as const, from: 'default' }

  it('should confirm when the hook reports the expected mode', () => {
    expect(resolvePending(p, 'plan')).toBe('confirmed')
  })

  it('should stay pending while the hook still reports the old mode', () => {
    expect(resolvePending(p, 'default')).toBe('pending')
    expect(resolvePending(p, 'manual')).toBe('pending')
  })

  it('should report a mismatch for any other mode', () => {
    expect(resolvePending(p, 'auto')).toBe('mismatch')
  })
})

describe('terminalShowsDialog', () => {
  it('should detect a permission prompt', () => {
    expect(terminalShowsDialog([
      'Do you want to make this edit to a.go?',
      '❯ 1. Yes',
      '  2. Yes, allow all edits during this session (shift+tab)',
    ])).toBe(true)
  })

  it('should detect a question with the second option selected', () => {
    expect(terminalShowsDialog(['  1. Ano', '❯ 2. Nie'])).toBe(true)
  })

  it('should ignore the mode footer and an empty prompt', () => {
    expect(terminalShowsDialog(['⏵⏵ accept edits on (shift+tab to cycle)', '❯ '])).toBe(false)
  })
})
