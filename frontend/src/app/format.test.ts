import { describe, it, expect } from 'vitest'
import { pluralSk, projectSubtitle, outdatedLabel } from './format'
import type { ProjectView } from './appApi'

function project(over: Partial<ProjectView> = {}): ProjectView {
  return {
    root: '/p', name: 'p', running: true, starting: false, error: '', port: 41777, version: '0.26.0',
    outdated: false, working: 0, waiting: 0, failed: 0, sessions: [], ...over,
  }
}

describe('pluralSk', () => {
  it('should pick one, few and many forms', () => {
    const f = (n: number) => pluralSk(n, 'one', 'few', 'many')
    expect(f(1)).toBe('one')
    expect([2, 3, 4].map(f)).toEqual(['few', 'few', 'few'])
    expect([0, 5, 11].map(f)).toEqual(['many', 'many', 'many'])
  })
})

describe('projectSubtitle', () => {
  it('should say server nebeží when stopped', () => {
    expect(projectSubtitle(project({ running: false }))).toBe('server nebeží')
  })
  it('should count working agents', () => {
    expect(projectSubtitle(project({ working: 1 }))).toBe('1 agent pracuje')
    expect(projectSubtitle(project({ working: 2 }))).toBe('2 agenti pracujú')
    expect(projectSubtitle(project({ working: 5 }))).toBe('5 agentov pracuje')
  })
  it('should say spúšťa sa… while starting', () => {
    expect(projectSubtitle(project({ starting: true, running: false }))).toBe('spúšťa sa…')
  })
  it('should say server sa nespustil on error', () => {
    expect(projectSubtitle(project({ error: 'boom', running: false }))).toBe('server sa nespustil')
  })
  it('should report a failed session and a plain running server', () => {
    expect(projectSubtitle(project({ failed: 1 }))).toBe('relácia skončila chybou')
    expect(projectSubtitle(project())).toBe('server beží')
  })
})

describe('outdatedLabel', () => {
  it('should show the version when known', () => {
    expect(outdatedLabel(project({ name: 'alfa', version: '0.26.0' }))).toBe('alfa (v0.26.0)')
  })
  it('should say neznáma verzia when the version is empty', () => {
    expect(outdatedLabel(project({ name: 'beta', version: '' }))).toBe('beta (neznáma verzia)')
  })
})
