import { describe, it, expect } from 'vitest'
import { activityOf, elapsed, DIFFICULTY_LABELS, STEP_LABELS, stepClass, taskProgress } from './flow'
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


describe('activityOf', () => {
  it.each([
    ['Write', 'write', 'upravuje'], ['Edit', 'write', 'upravuje'], ['NotebookEdit', 'write', 'upravuje'],
    ['Read', 'read', 'číta'], ['Grep', 'read', 'číta'], ['Glob', 'read', 'číta'],
    ['Bash', 'run', 'spúšťa'], ['mcp__stratus__retrieve', 'use', 'používa'],
  ])('should name what %s does', (name, kind, verb) => {
    expect(activityOf({ kind: 'tool', name })).toEqual({ kind, verb })
  })
  it('should tell writing a message from thinking', () => {
    expect(activityOf({ kind: 'text', text: 'x' })).toEqual({ kind: 'think', verb: 'píše' })
    expect(activityOf(undefined)).toEqual({ kind: 'think', verb: 'premýšľa' })
  })
})

describe('elapsed', () => {
  it.each([[48_000, '48 s'], [137_000, '2 min 17 s'], [240_000, '4 min'], [3_900_000, '1 h 5 min'], [-5, '0 s']])('should format %i ms', (ms, want) => {
    expect(elapsed(ms)).toBe(want)
  })
})
