import { describe, it, expect, vi } from 'vitest'
import { kindClass, toOptions, describeCommsError, debounce } from './comms'
import { CommsApiError } from './api'
import type { Peer } from './types'

const peer = (handle: string, active: boolean): Peer => ({
  session_key: handle, runtime: 'codex', handle, project: '', started_at: '', last_seen_at: '', active,
})

describe('kindClass', () => {
  it('should highlight done and question kinds when kind is special', () => {
    expect(kindClass('done')).toBe('kind-done')
    expect(kindClass('question')).toBe('kind-question')
    expect(kindClass('text')).toBe('kind-text')
  })
  it('should render plain text when kind is an old task kind', () => {
    expect(kindClass('task_done')).toBe('kind-text')
    expect(kindClass('task_assigned')).toBe('kind-text')
  })
})

describe('toOptions', () => {
  it('should list active handles, runtimes and wildcard when peers include ended ones', () => {
    expect(toOptions([])).toEqual(['claude-code', 'codex', 'opencode', '*'])
    expect(toOptions([peer('codex-aa', true), peer('old-one', false)])).toEqual(['codex-aa', 'claude-code', 'codex', 'opencode', '*'])
  })
})

describe('describeCommsError', () => {
  it('should show the server text once when recipient is unknown', () => {
    const e = new CommsApiError('unknown recipient "x"; active peers: a (codex)', 404, 'UNKNOWN_RECIPIENT')
    expect(describeCommsError(e)).toBe('unknown recipient "x"; active peers: a (codex)')
  })
  it('should return the message when error is a plain conflict', () => {
    expect(describeCommsError(new CommsApiError('handle taken', 409))).toBe('handle taken')
  })
  it('should fall back when value is not an Error', () => {
    expect(describeCommsError('x')).toBe('Unexpected error')
  })
})

describe('debounce', () => {
  it('should call once when invoked repeatedly within the window', () => {
    vi.useFakeTimers()
    const fn = vi.fn()
    const d = debounce(fn, 100)
    d.call(); d.call(); d.call()
    vi.advanceTimersByTime(100)
    expect(fn).toHaveBeenCalledTimes(1)
    vi.useRealTimers()
  })
})
