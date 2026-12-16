import { describe, it, expect } from 'vitest'
import { isDashboardOnly, continuationText } from './runtime'
import type { WorkflowState } from './types'
describe('runtime presentation', () => {
  it('should continue a workflow with /resume when its id is given', () => {
    expect(continuationText({ id: 'spec-old' } as WorkflowState)).toBe('/resume spec-old')
  })
  it('should ignore a stale runtime field when a workflow was left by an older version', () => {
    expect(continuationText({ id: 'spec-codex', runtime: 'codex' } as unknown as WorkflowState)).toBe('/resume spec-codex')
  })
  it('should detect dashboard mode without changing ordinary URLs', () => {
    expect(isDashboardOnly('?view=dashboard')).toBe(true)
    expect(isDashboardOnly('')).toBe(false)
  })
})
