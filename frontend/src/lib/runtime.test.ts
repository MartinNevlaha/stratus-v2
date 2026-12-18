import { describe, it, expect } from 'vitest'
import { isDashboardOnly } from './runtime'
describe('runtime presentation', () => {
  it('should detect dashboard mode without changing ordinary URLs', () => {
    expect(isDashboardOnly('?view=dashboard')).toBe(true)
    expect(isDashboardOnly('')).toBe(false)
  })
})
