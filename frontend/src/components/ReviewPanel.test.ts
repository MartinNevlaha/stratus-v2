// @vitest-environment jsdom
import { it, expect, vi } from 'vitest'
import { mount, unmount } from 'svelte'
import ReviewPanel from './ReviewPanel.svelte'
import type { WorkflowAgent } from '$lib/types'

const reviewer = {
  id: 'r1', workflow_id: 'spec-a', session_id: 's1', agent_type: 'delivery-code-reviewer', phase: 'verify',
  status: 'done', started_at: '2026-10-20T10:00:00Z', ended_at: '2026-10-20T10:01:00Z', last_activity: '2026-10-20T10:01:00Z',
  tool_calls: 0, files: [], verdict: 'PASS', must_fix: 0, should_fix: 1, suggestion: 0, tokens_in: 0, tokens_out: 0,
} as WorkflowAgent

it('should show the verdict of the latest review when an agent reported one', async () => {
  const target = document.createElement('div')
  const app = mount(ReviewPanel, { target, props: { agents: [reviewer] } })
  try {
    await vi.waitFor(() => expect(target.textContent).toContain('PASS'))
    expect(target.textContent).toContain('1 should_fix')
  } finally {
    await unmount(app)
  }
})

it('should render nothing when no agent reported a verdict', async () => {
  const target = document.createElement('div')
  const app = mount(ReviewPanel, { target, props: { agents: [{ ...reviewer, verdict: '' }] } })
  try {
    await vi.waitFor(() => expect(target.querySelector('.review')).toBeNull())
  } finally {
    await unmount(app)
  }
})
