// @vitest-environment jsdom
import { it, expect, vi, afterEach } from 'vitest'
import { mount, unmount, flushSync } from 'svelte'
import UsageTools from './UsageTools.svelte'
import type { ToolUsageResponse } from '$lib/types'

const usage: ToolUsageResponse = {
  days: 30,
  tools: [
    { tool: 'search', calls: 12 },
    { tool: 'retrieve', calls: 3 },
    { tool: 'vault_sync', calls: 0 },
  ],
  events: [
    { actor: 'agent', type: 'decision', count: 5 },
    { actor: 'user', type: 'bugfix', count: 1 },
  ],
}

async function settle() { for (let i = 0; i < 20; i++) await Promise.resolve(); flushSync() }

afterEach(() => { vi.unstubAllGlobals(); vi.restoreAllMocks() })

it('should list every tool with its calls when the usage loads', async () => {
  const fetchMock = vi.fn(async () => new Response(JSON.stringify(usage)))
  vi.stubGlobal('fetch', fetchMock)
  const target = document.createElement('div')
  document.body.appendChild(target)
  const app = mount(UsageTools, { target })
  await settle()
  try {
    expect(String((fetchMock.mock.calls[0] as unknown[])[0])).toContain('/api/usage/tools?days=30')
    expect(target.querySelector('h3')?.textContent).toBe('Nástroje Stratusu za 30 dní')
    const rows = [...target.querySelectorAll('[data-table="tools"] tbody tr')]
    expect(rows.map(tr => [...tr.querySelectorAll('td')].map(td => td.textContent?.trim()))).toEqual([
      ['search', '12'], ['retrieve', '3'], ['vault_sync', '0'],
    ])
    expect(rows[2].querySelector('.zero')).not.toBeNull()
    expect(rows[0].querySelector('.zero')).toBeNull()
    expect(target.textContent).toContain('Udalosti pamäte')
    expect([...target.querySelectorAll('[data-table="events"] tbody tr')].map(tr => [...tr.querySelectorAll('td')].map(td => td.textContent?.trim()))).toEqual([
      ['agent', 'decision', '5'], ['user', 'bugfix', '1'],
    ])
  } finally { await unmount(app); target.remove() }
})

it('should say so when the usage cannot be loaded', async () => {
  vi.stubGlobal('fetch', vi.fn(async () => new Response(JSON.stringify({ error: 'x' }), { status: 500 })))
  vi.spyOn(console, 'error').mockImplementation(() => {})
  const target = document.createElement('div')
  document.body.appendChild(target)
  const app = mount(UsageTools, { target })
  await settle()
  try {
    expect(target.textContent).toContain('nepodarilo načítať')
  } finally { await unmount(app); target.remove() }
})
