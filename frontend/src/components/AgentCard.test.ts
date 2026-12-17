// @vitest-environment jsdom
import { it, expect } from 'vitest'
import { mount, unmount } from 'svelte'
import AgentCard from './AgentCard.svelte'
import type { WorkflowAgent } from '$lib/types'

function makeAgent(over: Partial<WorkflowAgent> = {}): WorkflowAgent {
  return {
    id: 'a1', workflow_id: 'f1', session_id: 's1', agent_type: 'implementacia', phase: 'implement',
    status: 'running', started_at: '2026-12-17T10:00:00Z', last_activity: new Date().toISOString(),
    tool_calls: 2, files: [], must_fix: 0, should_fix: 0, suggestion: 0, tokens_in: 0, tokens_out: 0,
    ...over,
  }
}

function render(agent: WorkflowAgent) {
  const target = document.createElement('div')
  document.body.appendChild(target)
  const app = mount(AgentCard, { target, props: { agent, now: Date.now() } })
  return { target, cleanup: async () => { await unmount(app); target.remove() } }
}

const implement = { role: 'implement', role_label: 'Implementácia', difficulty: 'hard', model: 'sonnet', effort: 'high' } as const

it('should show the role, task, difficulty, model and effort of a role agent', async () => {
  const { target, cleanup } = render(makeAgent({ ...implement, tasks: [6] }))
  try {
    expect(target.querySelector('.role-line')?.textContent?.trim()).toBe('Implementácia · úloha 6 · náročná · sonnet/high')
    expect(target.textContent).not.toContain('zvýšené')
  } finally { await cleanup() }
})

it('should list every task of a batch', async () => {
  const { target, cleanup } = render(makeAgent({ ...implement, tasks: [3, 4], difficulty: 'normal', effort: 'medium' }))
  try {
    expect(target.querySelector('.role-line')?.textContent?.trim()).toBe('Implementácia · úlohy 3, 4 · bežná · sonnet/medium')
  } finally { await cleanup() }
})

it('should name the final review', async () => {
  const { target, cleanup } = render(makeAgent({
    agent_type: 'kontrola', role: 'review', role_label: 'Kontrola', final: true, difficulty: 'hard', model: 'opus', effort: 'high',
  }))
  try {
    expect(target.querySelector('.role-line')?.textContent?.trim()).toBe('Kontrola · záverečná kontrola · náročná · opus/high')
  } finally { await cleanup() }
})

it('should leave out the task part when the launch named only a difficulty', async () => {
  const { target, cleanup } = render(makeAgent({
    agent_type: 'diagnostika', role: 'diagnose', role_label: 'Diagnostika', difficulty: 'simple', model: 'opus', effort: 'low',
  }))
  try {
    expect(target.querySelector('.role-line')?.textContent?.trim()).toBe('Diagnostika · jednoduchá · opus/low')
  } finally { await cleanup() }
})

it('should show the zvýšené badge with the reason when the level was raised', async () => {
  const { target, cleanup } = render(makeAgent({ ...implement, tasks: [6], raised: 'BLOCKED twice' }))
  try {
    const badge = target.querySelector<HTMLElement>('.raised')
    expect(badge?.textContent?.trim()).toBe('zvýšené')
    expect(badge?.title).toBe('BLOCKED twice')
  } finally { await cleanup() }
})

it('should show no role line for an agent without a role launch', async () => {
  const { target, cleanup } = render(makeAgent({ agent_type: 'general-purpose' }))
  try {
    expect(target.querySelector('.role-line')).toBeNull()
  } finally { await cleanup() }
})
