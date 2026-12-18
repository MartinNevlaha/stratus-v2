// @vitest-environment jsdom
import { it, expect, vi, afterEach } from 'vitest'
import { mount, unmount, flushSync } from 'svelte'
import Agents from './Agents.svelte'

const session = {
  session_id: 's1', terminal_id: 't1', terminal_label: 'Vedenie 1', state: 'working', role: 'lead',
  model: 'claude-opus-4-7', tokens_in: 12_300, tokens_out: 800,
}
const agent = {
  id: 'a1', workflow_id: 'f1', session_id: 's1', agent_type: 'implementacia', phase: 'implement', status: 'running',
  started_at: '2026-12-17T10:00:00Z', last_activity: new Date().toISOString(), tool_calls: 2, last_tool: 'Edit',
  files: [], must_fix: 0, should_fix: 0, suggestion: 0, tokens_in: 0, tokens_out: 0, workflow_title: 'Export', idle: false,
  role: 'implement', role_label: 'Implementácia', tasks: [6], difficulty: 'hard', model: 'sonnet', effort: 'high',
}

function stubFetch() {
  vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL) => {
    const path = new URL(String(input), 'http://localhost').pathname
    switch (path) {
      case '/api/claude-sessions': return new Response(JSON.stringify({ sessions: [session] }))
      case '/api/workflow-agents': return new Response(JSON.stringify({ agents: [agent] }))
      case '/api/agents': return new Response(JSON.stringify({ claude_code: [] }))
      default: return new Response(JSON.stringify({ skills: [], rules: [] }))
    }
  }))
}

async function settle() { for (let i = 0; i < 30; i++) await Promise.resolve(); flushSync() }

async function render() {
  const target = document.createElement('div')
  document.body.appendChild(target)
  const app = mount(Agents, { target })
  await settle()
  return { target, cleanup: async () => { await unmount(app); target.remove() } }
}

afterEach(() => { vi.unstubAllGlobals() })

it('should open on the Živé view, the first of the toggle', async () => {
  stubFetch()
  const { target, cleanup } = await render()
  try {
    const buttons = [...target.querySelectorAll('.view-toggle button')]
    expect(buttons[0].textContent?.trim()).toBe('Živé')
    expect(buttons[0].classList.contains('active')).toBe(true)
    expect(target.querySelector<HTMLElement>('[data-view="live"]')!.hidden).toBe(false)
    expect(target.querySelector<HTMLElement>('[data-view="agents"]')!.hidden).toBe(true)
  } finally { await cleanup() }
})

it('should list the sessions and the role row of a running agent in the Živé view', async () => {
  stubFetch()
  const { target, cleanup } = await render()
  try {
    const live = target.querySelector('[data-view="live"]')!
    expect(live.querySelector('[data-session="s1"]')?.textContent).toContain('Vedenie 1')
    expect(live.querySelector('.role-line')?.textContent?.trim()).toBe('Implementácia · úloha 6 · náročná · sonnet/high')
  } finally { await cleanup() }
})

it('should hide the New Agent button on the Živé view', async () => {
  stubFetch()
  const { target, cleanup } = await render()
  try {
    expect(target.querySelector('.actions')?.textContent ?? '').not.toContain('New')
  } finally { await cleanup() }
})
