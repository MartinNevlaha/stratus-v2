import type { WorkflowState } from './types'
export const isDashboardOnly = (search: string): boolean => new URLSearchParams(search).get('view') === 'dashboard'
export const continuationText = (wf: WorkflowState): string => `/resume ${wf.id}`
