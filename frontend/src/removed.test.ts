/// <reference types="vite/client" />
import { describe, it, expect } from 'vitest'
import * as api from './lib/api'
import settings from './routes/Settings.svelte?raw'

// Each removal task appends the components and API calls of its feature here.
// 9f4f9ce removed Guardian, the risk analyzer and the decision queue.
const removedComponents: string[] = [
  'AnalysisPanel.svelte',
  'DecisionQueue.svelte',
  'GuardianWidget.svelte',
  // Managed teams, design review and the swarm. Team.svelte is missing on purpose:
  // the new Tím tab reuses that file name.
  'TeamHandoff.svelte',
  'WorkflowTeamLink.svelte',
  'DesignReviewStatus.svelte',
  'DesignReviewOverride.svelte',
  'SwarmDetail.svelte',
  'SwarmGraph.svelte',
  'SignalBus.svelte',
  'EvidenceTrail.svelte',
  'MissionHandoff.svelte',
  // The shared task board.
  'CommsTasks.svelte',
  'CommsTaskCard.svelte',
  // The knowledge base of Insight and the GitHub CI panel.
  'KnowledgeBase.svelte',
  'CiFailurePanel.svelte',
  // The old top-level tabs: Memory and Retrieve moved into Wiki, Comms became Tím.
  'Comms.svelte',
  'Memory.svelte',
  'Retrieval.svelte',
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
  'listMissions',
  'getMission',
  'getMissionHandoff',
  'missionScreenshotUrl',
  'getMissionFiles',
  'deleteMission',
  'getMissionSignals',
  'getTicketEvidence',
  'listSharedTasks',
  'createSharedTask',
  'updateSharedTask',
  'getInsightConfig',
  'updateInsightConfig',
  'listKBSolutions',
  'listKBProblems',
  'getKBRecommendation',
  'getKBStats',
  'getCiFailure',
]

describe('removed features', () => {
  it('should ship none of the removed components', () => {
    const shipped = Object.keys(import.meta.glob('./**/*.svelte')).map((p) => p.split('/').pop())
    expect(shipped.filter((name) => removedComponents.includes(name ?? ''))).toEqual([])
  })

  it('should export none of the removed API calls', () => {
    expect(Object.keys(api).filter((name) => removedApiExports.includes(name))).toEqual([])
  })

  it('should not show an Insight card in Settings', () => {
    expect(settings).not.toMatch(/Insight/)
  })
})
