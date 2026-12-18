import { describe, it, expect } from 'vitest'
import { DIFFICULTY_LABELS, STEP_LABELS, grantedLabels, releaseKindsText, releaseLabel, stepClass, taskProgress } from './flow'
import type { Flow } from './types'

const base = { tasks: [] } as unknown as Flow

describe('taskProgress', () => {
  it('should count done tasks when tasks exist', () => {
    const flow = { ...base, tasks: [
      { index: 1, title: 'a', status: 'done' },
      { index: 2, title: 'b', status: 'pending' },
      { index: 3, title: 'c', status: 'done' },
    ] } as Flow
    expect(taskProgress(flow)).toEqual({ done: 2, total: 3 })
  })

  it('should return zeros when the flow has no tasks', () => {
    expect(taskProgress(base)).toEqual({ done: 0, total: 0 })
  })
})

describe('STEP_LABELS', () => {
  it('should label every step key in Slovak', () => {
    expect(STEP_LABELS).toEqual({
      clarify: 'Ujasnenie',
      diagnose: 'Príčina',
      plan: 'Plán',
      implement: 'Realizácia',
      finish: 'Zlúčenie',
    })
  })
})

describe('stepClass', () => {
  it('should map each step status to its own class', () => {
    expect(stepClass('running')).toBe('running')
    expect(stepClass('done')).toBe('done')
    expect(stepClass('skipped')).toBe('skipped')
    expect(stepClass('pending')).toBe('pending')
  })
})

describe('DIFFICULTY_LABELS', () => {
  it('should label every difficulty in Slovak', () => {
    expect(DIFFICULTY_LABELS).toEqual({ simple: 'jednoduchá', normal: 'bežná', hard: 'náročná' })
  })
})

describe('releaseLabel', () => {
  it('should name every release kind like the server does', () => {
    expect(['push', 'merge-main', 'pr-merge', 'deploy'].map(releaseLabel))
      .toEqual(['push', 'zlúčenie do hlavnej vetvy', 'zlúčenie PR', 'nasadenie'])
  })

  it('should show an unknown kind as it is', () => {
    expect(releaseLabel('tag')).toBe('tag')
  })
})

describe('releaseKindsText', () => {
  it('should join the labels with commas and a before the last one', () => {
    expect(releaseKindsText(['push'])).toBe('push')
    expect(releaseKindsText(['push', 'deploy'])).toBe('push a nasadenie')
    expect(releaseKindsText(['push', 'pr-merge', 'deploy'])).toBe('push, zlúčenie PR a nasadenie')
  })

  it('should give an empty text when there are no kinds', () => {
    expect(releaseKindsText(undefined)).toBe('')
  })
})

describe('grantedLabels', () => {
  const grant = { at: '2026-12-17T10:00:00Z', by: 'používateľ' }

  it('should list the granted kinds in the order push, merge, PR merge, deploy', () => {
    const flow = { ...base, release_grants: { deploy: grant, push: grant, 'merge-main': grant } } as Flow
    expect(grantedLabels(flow)).toEqual(['push', 'zlúčenie do hlavnej vetvy', 'nasadenie'])
  })

  it('should give no labels when the flow has no grants', () => {
    expect(grantedLabels(base)).toEqual([])
  })
})
