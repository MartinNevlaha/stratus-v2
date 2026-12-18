// @vitest-environment jsdom
import { it, expect, vi, afterEach } from 'vitest'
import { mount, unmount, flushSync } from 'svelte'
import Overview from './Overview.svelte'

// An active workflow used to bring up the old "Mission control" list.
const workflow = {
  id: 'spec-export', type: 'spec', title: 'Export', phase: 'implement', aborted: false, tasks: [], delegated_agents: [],
}

async function settle() { for (let i = 0; i < 30; i++) await Promise.resolve(); flushSync() }

afterEach(() => { vi.unstubAllGlobals() })

it('should not render the agents list of Mission control', async () => {
  const fetchMock = vi.fn(async (input: RequestInfo | URL) => {
    const path = new URL(String(input), 'http://localhost').pathname
    if (path === '/api/workflows') return new Response(JSON.stringify([workflow]))
    return new Response(JSON.stringify({ flows: [], items: [], total: 0, agents: [], denials: [], conflicts: [] }))
  })
  vi.stubGlobal('fetch', fetchMock)
  const target = document.createElement('div')
  document.body.appendChild(target)
  const app = mount(Overview, { target })
  await settle()
  try {
    expect(target.textContent).not.toContain('Mission control')
    expect(fetchMock.mock.calls.some(c => String(c[0]).includes('/api/workflow-agents'))).toBe(false)
  } finally { await unmount(app); target.remove() }
})

it('should not offer the removed /resume skill or /spec and /bug on an old workflow card', async () => {
  const old = { ...workflow, session_id: '' }
  vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL) => {
    const path = new URL(String(input), 'http://localhost').pathname
    if (path === '/api/workflows') return new Response(JSON.stringify([old]))
    return new Response(JSON.stringify({ flows: [], items: [], total: 0, agents: [], denials: [], conflicts: [] }))
  }))
  const target = document.createElement('div')
  document.body.appendChild(target)
  const app = mount(Overview, { target })
  await settle()
  try {
    expect(target.textContent).toContain('claude --resume')
    expect(target.textContent).not.toContain('/resume spec-export')
    expect(target.innerHTML).not.toMatch(/\/spec or \/bug/)
  } finally { await unmount(app); target.remove() }
})
