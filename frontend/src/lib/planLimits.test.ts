import { describe, expect, it } from 'vitest'
import { formatAgo, formatReset, limitLevel } from './planLimits'

const NOW = Date.parse('2026-12-18T09:00:00Z')
const at = (ms: number) => (NOW + ms) / 1000

describe('limitLevel', () => {
  it('should colour like the terminal status line', () => {
    expect([0, 69.9, 70, 89.9, 90, 100].map(limitLevel)).toEqual(['ok', 'ok', 'warn', 'warn', 'high', 'high'])
  })
})

describe('formatReset', () => {
  it('should count down minutes and hours within a day', () => {
    expect(formatReset(at(25 * 60_000), NOW)).toBe('o 25 min')
    expect(formatReset(at((2 * 60 + 13) * 60_000), NOW)).toBe('o 2 h 13 min')
    expect(formatReset(at(3 * 3_600_000), NOW)).toBe('o 3 h')
  })
  it('should name the weekday and time when the reset is a day or more away', () => {
    const days = ['v nedeľu', 'v pondelok', 'v utorok', 'v stredu', 'vo štvrtok', 'v piatok', 'v sobotu']
    for (let d = 1; d <= 7; d++) {
      const resetsAt = at(d * 86_400_000 + 7 * 60_000)
      const date = new Date(resetsAt * 1000)
      const time = `${String(date.getHours()).padStart(2, '0')}:${String(date.getMinutes()).padStart(2, '0')}`
      expect(formatReset(resetsAt, NOW)).toBe(`${days[date.getDay()]} o ${time}`)
    }
  })
  it('should say now when the reset time has passed', () => {
    expect(formatReset(at(-60_000), NOW)).toBe('teraz')
  })
})

describe('formatAgo', () => {
  it('should say how long ago the figures came', () => {
    const iso = (ms: number) => new Date(NOW - ms).toISOString()
    expect(formatAgo(iso(20_000), NOW)).toBe('práve teraz')
    expect(formatAgo(iso(5 * 60_000), NOW)).toBe('pred 5 min')
    expect(formatAgo(iso(3 * 3_600_000), NOW)).toBe('pred 3 h')
    expect(formatAgo(iso(2 * 86_400_000), NOW)).toBe('pred 2 d')
  })
})
