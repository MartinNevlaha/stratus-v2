// @vitest-environment jsdom
import { it, expect, vi, afterEach } from 'vitest'
import { mount, unmount, flushSync } from 'svelte'
import MissionControl from './MissionControl.svelte'
import type { MissionAgent } from '$lib/types'

function makeAgent(over: Partial<MissionAgent> = {}): MissionAgent {
  return {
    id: 'a1', workflow_id: 'f1', session_id: 's1', agent_type: 'implementacia', phase: 'implement', status: 'running',
    started_at: '2026-12-17T10:00:00Z', last_activity: new Date().toISOString(), tool_calls: 2, last_tool: 'Edit',
    files: [], must_fix: 0, should_fix: 0, suggestion: 0, tokens_in: 0, tokens_out: 0, workflow_title: 'Export', idle: false,
    ...over,
  }
}

const roleAgent = makeAgent({
  role: 'implement', role_label: 'Implementácia', tasks: [6], difficulty: 'hard', model: 'sonnet', effort: 'high',
})
const doneAgent = makeAgent({
  id: 'a2', agent_type: 'kontrola', status: 'done', verdict: 'PASS', tokens_in: 120_000, tokens_out: 8_000,
  role: 'review', role_label: 'Kontrola', final: true, difficulty: 'hard', model: 'opus', effort: 'high',
})
const plainAgent = makeAgent({ id: 'a3', agent_type: 'delivery-qa-engineer', model: 'haiku' })

function stubFetch(res: MissionAgent[] | number) {
  vi.stubGlobal('fetch', vi.fn(async () => typeof res === 'number'
    ? new Response(JSON.stringify({ error: 'list agents failed' }), { status: res })
    : new Response(JSON.stringify({ agents: res }))))
}

async function settle() { for (let i = 0; i < 20; i++) await Promise.resolve(); flushSync() }

async function render() {
  const target = document.createElement('div')
  document.body.appendChild(target)
  const app = mount(MissionControl, { target })
  await settle()
  return { target, cleanup: async () => { await unmount(app); target.remove() } }
}

afterEach(() => { vi.unstubAllGlobals(); vi.restoreAllMocks() })

it('should list the agents without a click', async () => {
  stubFetch([roleAgent])
  const { target, cleanup } = await render()
  try {
    expect(target.querySelectorAll('tbody tr')).toHaveLength(1)
  } finally { await cleanup() }
})

it('should show the role line and the last tool of a running role agent', async () => {
  stubFetch([roleAgent])
  const { target, cleanup } = await render()
  try {
    const row = target.querySelector('tbody tr')!
    expect(row.querySelector('.role-line')?.textContent?.trim()).toBe('Implementácia · úloha 6 · náročná · sonnet/high')
    expect(row.textContent).toContain('Edit')
  } finally { await cleanup() }
})

it('should show the verdict and the tokens of a finished role agent', async () => {
  stubFetch([doneAgent])
  const { target, cleanup } = await render()
  try {
    const row = target.querySelector('tbody tr')!
    expect(row.querySelector('.role-line')?.textContent?.trim()).toBe('Kontrola · záverečná kontrola · náročná · opus/high')
    expect(row.textContent).toContain('PASS')
    expect(row.textContent).toContain('128k')
  } finally { await cleanup() }
})

it('should show the type and the model of an agent without a role', async () => {
  stubFetch([plainAgent])
  const { target, cleanup } = await render()
  try {
    const row = target.querySelector('tbody tr')!
    expect(row.querySelector('.role-line')).toBeNull()
    expect(row.querySelector('.agent-cell')?.textContent).toContain('qa-engineer')
    expect(row.querySelector('.agent-cell')?.textContent).toContain('haiku')
  } finally { await cleanup() }
})

it('should show the effort level an agent reports instead of the requested one', async () => {
  stubFetch([
    { ...roleAgent, reported_effort: 'medium' },
    { ...plainAgent, reported_effort: 'low' },
  ])
  const { target, cleanup } = await render()
  try {
    const [role, plain] = [...target.querySelectorAll('tbody tr')]
    expect(role.querySelector('.role-line')?.textContent?.trim()).toBe('Implementácia · úloha 6 · náročná · sonnet/medium')
    expect(plain.querySelector('.agent-cell')?.textContent?.trim()).toBe('qa-engineer · haiku/low')
  } finally { await cleanup() }
})

it('should show one muted line and log the error when the request fails', async () => {
  stubFetch(500)
  const logged = vi.spyOn(console, 'error').mockImplementation(() => {})
  const { target, cleanup } = await render()
  try {
    expect(target.querySelector('.muted')?.textContent?.trim()).toBe('Agentov sa nepodarilo načítať.')
    expect(target.querySelector('table')).toBeNull()
    expect(logged).toHaveBeenCalled()
  } finally { await cleanup() }
})
