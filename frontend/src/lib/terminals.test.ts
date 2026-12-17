import { describe, it, expect } from 'vitest'
import { normalizeMode, currentMode, applySessionState, type TerminalInfo, type SessionInfo } from './terminals'

function terminal(over: Partial<TerminalInfo> = {}): TerminalInfo {
  return { id: 't1', kind: 'lead', label: 'Vedenie', permission_mode: 'default', created_at: '2026-12-17T10:00:00Z', session: null, ...over }
}

function session(over: Partial<SessionInfo> = {}): SessionInfo {
  return {
    session_id: 's1', terminal_id: 't1', state: 'working', waiting_type: '', message: '', error: '',
    permission_mode: 'plan', started_at: '2026-12-17T10:00:00Z', updated_at: '2026-12-17T10:00:00Z', ...over,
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
