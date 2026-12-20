import { describe, it, expect } from 'vitest'
import { CONTEXT_WARN_TOKENS, contextLabel, contextLevel, usd } from './meter'

describe('contextLabel', () => {
  it('should format tokens and window when both are known', () => {
    expect(contextLabel(142_300, 1_000_000)).toBe('142k / 1M')
    expect(contextLabel(199_999, 200_000)).toBe('200k / 200k')
  })

  it('should return an empty label when nothing was reported', () => {
    expect(contextLabel(0, 200_000)).toBe('')
  })

  it('should show the tokens alone when the window is unknown', () => {
    expect(contextLabel(142_300, 0)).toBe('142k')
  })

  it('should round a window that is not whole millions to thousands', () => {
    expect(contextLabel(5_000, 1_500_000)).toBe('5k / 1500k')
  })
})

describe('contextLevel', () => {
  it('should warn from 200 000 tokens', () => {
    expect(CONTEXT_WARN_TOKENS).toBe(200_000)
    expect(contextLevel(199_999)).toBe('ok')
    expect(contextLevel(200_000)).toBe('warn')
  })
})

describe('usd', () => {
  it('should format dollars with a decimal comma', () => {
    expect(usd(12.4)).toBe('12,40 $')
    expect(usd(0)).toBe('')
  })
})
