/// <reference types="vite/client" />
import { describe, it, expect } from 'vitest'
import * as api from './lib/api'

// Each removal task appends the components and API calls of its feature here.
// 9f4f9ce removed Guardian, the risk analyzer and the decision queue.
const removedComponents: string[] = [
  'AnalysisPanel.svelte',
  'DecisionQueue.svelte',
  'GuardianWidget.svelte',
]

const removedApiExports: string[] = [
  'getDecisions',
  'analyzeWorkflow',
  'listGuardianAlerts',
  'dismissGuardianAlert',
  'dismissAllGuardianAlerts',
  'deleteGuardianAlert',
  'killSwarmWorker',
  'getGuardianConfig',
  'updateGuardianConfig',
  'runGuardianScan',
  'testGuardianLLM',
]

describe('removed features', () => {
  it('should ship none of the removed components', () => {
    const shipped = Object.keys(import.meta.glob('./**/*.svelte')).map((p) => p.split('/').pop())
    expect(shipped.filter((name) => removedComponents.includes(name ?? ''))).toEqual([])
  })

  it('should export none of the removed API calls', () => {
    expect(Object.keys(api).filter((name) => removedApiExports.includes(name))).toEqual([])
  })
})
