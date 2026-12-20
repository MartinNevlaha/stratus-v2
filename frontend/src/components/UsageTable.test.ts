// @vitest-environment jsdom
import { it, expect, vi, afterEach } from 'vitest'
import { mount, unmount, flushSync } from 'svelte'
import UsageTable from './UsageTable.svelte'
import type { UsageResponse } from '$lib/types'

const usage: UsageResponse = {
  agents: [
    { flow_id: 'f1', flow_title: 'Pridať export', role: 'implement', difficulty: 'hard', model: 'sonnet', count: 4, tokens_in: 120_000, tokens_out: 8_000 },
    { flow_id: 'f1', flow_title: 'Pridať export', role: 'review', difficulty: 'normal', model: 'opus', count: 1, tokens_in: 500, tokens_out: 100 },
  ],
  sessions: [
    { role: 'lead', model: 'claude-opus-4-7', flow_id: 'f1', tokens_in: 2_500_000, tokens_out: 90_000, cost_usd: 31.5 },
    { role: 'coordinator', model: 'claude-opus-4-7', flow_id: '', tokens_in: 900, tokens_out: 50, cost_usd: 0 },
  ],
}

function stubFetch(res: UsageResponse | number) {
  const fetchMock = vi.fn(async () => typeof res === 'number'
    ? new Response(JSON.stringify({ error: 'sum agent usage failed' }), { status: res })
    : new Response(JSON.stringify(res)))
  vi.stubGlobal('fetch', fetchMock)
  return fetchMock
}

async function settle() { for (let i = 0; i < 20; i++) await Promise.resolve(); flushSync() }

async function render() {
  const target = document.createElement('div')
  document.body.appendChild(target)
  const app = mount(UsageTable, { target })
  await settle()
  return { target, cleanup: async () => { await unmount(app); target.remove() } }
}

const rowsOf = (target: Element, table: string) =>
  [...target.querySelectorAll(`[data-table="${table}"] tbody tr`)].map(tr => [...tr.querySelectorAll('td')].map(td => td.textContent?.trim()))

afterEach(() => { vi.unstubAllGlobals(); vi.restoreAllMocks() })

it('should ask for the last 30 days', async () => {
  const fetchMock = stubFetch(usage)
  const { cleanup } = await render()
  try {
    expect(String((fetchMock.mock.calls[0] as unknown[])[0])).toContain('/api/usage?days=30')
  } finally { await cleanup() }
})

it('should list the agents by flow, role, level and model with count and tokens', async () => {
  stubFetch(usage)
  const { target, cleanup } = await render()
  try {
    expect(target.textContent).toContain('Spotreba za 30 dní')
    expect(rowsOf(target, 'agents')).toEqual([
      ['Pridať export', 'Implementácia', 'náročná', 'sonnet', '4', '128k'],
      ['Pridať export', 'Kontrola', 'bežná', 'opus', '1', '600'],
    ])
  } finally { await cleanup() }
})

it('should list the sessions by role, model and flow with tokens', async () => {
  stubFetch(usage)
  const { target, cleanup } = await render()
  try {
    expect(rowsOf(target, 'sessions')).toEqual([
      ['Vedenie', 'claude-opus-4-7', 'f1', '2.6M', '31,50 $'],
      ['Koordinátor', 'claude-opus-4-7', '–', '950', '–'],
    ])
  } finally { await cleanup() }
})

it('should say so when there is no usage', async () => {
  stubFetch({ agents: [], sessions: [] })
  const { target, cleanup } = await render()
  try {
    expect(target.querySelector('table')).toBeNull()
    expect(target.querySelector('.muted')?.textContent?.trim()).toBe('Za posledných 30 dní nie je žiadna spotreba.')
  } finally { await cleanup() }
})

it('should show one muted line and log the error when the request fails', async () => {
  stubFetch(500)
  const logged = vi.spyOn(console, 'error').mockImplementation(() => {})
  const { target, cleanup } = await render()
  try {
    expect(target.querySelector('.muted')?.textContent?.trim()).toBe('Spotrebu sa nepodarilo načítať.')
    expect(logged).toHaveBeenCalledTimes(1)
  } finally { await cleanup() }
})
