// @vitest-environment jsdom
import { it, expect, vi, afterEach, beforeEach } from 'vitest'
import { mount, unmount, flushSync } from 'svelte'
import PlanLimits from './PlanLimits.svelte'
import type { PlanUsage } from '$lib/types'

const NOW = Date.parse('2026-12-18T09:00:00Z')

function stubFetch(res: PlanUsage | number) {
  const fetchMock = vi.fn(async () => typeof res === 'number'
    ? new Response(JSON.stringify({ error: 'read plan usage failed' }), { status: res })
    : new Response(JSON.stringify(res)))
  vi.stubGlobal('fetch', fetchMock)
  return fetchMock
}

async function settle() { for (let i = 0; i < 20; i++) await Promise.resolve(); flushSync() }

async function render() {
  const target = document.createElement('div')
  document.body.appendChild(target)
  const app = mount(PlanLimits, { target })
  await settle()
  return { target, cleanup: async () => { await unmount(app); target.remove() } }
}

const row = (target: Element, key: string) => target.querySelector(`[data-window="${key}"]`)

beforeEach(() => { vi.useFakeTimers({ now: NOW, toFake: ['Date', 'setInterval', 'clearInterval'] }) })
afterEach(() => { vi.useRealTimers(); vi.unstubAllGlobals(); vi.restoreAllMocks() })

it('should show each window with its percent, colour and reset', async () => {
  stubFetch({
    five_hour: { used_percentage: 92.4, resets_at: (NOW + (2 * 60 + 13) * 60_000) / 1000 },
    seven_day: { used_percentage: 23, resets_at: (NOW + 3 * 86_400_000) / 1000 },
    updated_at: new Date(NOW - 5 * 60_000).toISOString(),
  })
  const { target, cleanup } = await render()
  try {
    const five = row(target, 'five_hour')
    expect(five?.textContent).toContain('Aktuálna relácia (5 h)')
    expect(five?.textContent).toContain('92 %')
    expect(five?.textContent).toContain('obnoví sa o 2 h 13 min')
    expect(five?.querySelector('.fill')?.classList.contains('high')).toBe(true)
    expect(row(target, 'seven_day')?.textContent).toContain('23 %')
    expect(target.textContent).toContain('aktualizované pred 5 min')
  } finally { await cleanup() }
})

it('should not show the old percent of a window whose reset time has passed', async () => {
  stubFetch({ five_hour: { used_percentage: 80, resets_at: (NOW - 60_000) / 1000 }, seven_day: null, updated_at: new Date(NOW - 3 * 3_600_000).toISOString() })
  const { target, cleanup } = await render()
  try {
    const five = row(target, 'five_hour')
    expect(five?.textContent).toContain('obnovil sa')
    expect(five?.textContent).not.toContain('80 %')
    expect(row(target, 'seven_day')).toBeNull()
  } finally { await cleanup() }
})

it('should explain when there are no figures yet', async () => {
  stubFetch({ five_hour: null, seven_day: null, updated_at: null })
  const { target, cleanup } = await render()
  try {
    expect(target.textContent).toContain('Zatiaľ bez údajov')
  } finally { await cleanup() }
})

it('should say the limits could not be loaded when the request fails', async () => {
  stubFetch(500)
  vi.spyOn(console, 'error').mockImplementation(() => {})
  const { target, cleanup } = await render()
  try {
    expect(target.textContent).toContain('Limity sa nepodarilo načítať.')
  } finally { await cleanup() }
})

it('should reload the figures every minute', async () => {
  const fetchMock = stubFetch({ five_hour: null, seven_day: null, updated_at: null })
  const { cleanup } = await render()
  try {
    expect(fetchMock).toHaveBeenCalledTimes(1)
    vi.advanceTimersByTime(60_000)
    await settle()
    expect(fetchMock).toHaveBeenCalledTimes(2)
  } finally { await cleanup() }
})

it('should keep the figures it showed when a reload fails', async () => {
  const fetchMock = stubFetch({ five_hour: { used_percentage: 40, resets_at: (NOW + 3_600_000) / 1000 }, seven_day: null, updated_at: new Date(NOW).toISOString() })
  vi.spyOn(console, 'error').mockImplementation(() => {})
  const { target, cleanup } = await render()
  try {
    fetchMock.mockImplementation(async () => new Response(JSON.stringify({ error: 'down' }), { status: 502 }))
    vi.advanceTimersByTime(60_000)
    await settle()
    expect(row(target, 'five_hour')?.textContent).toContain('40 %')
    expect(target.textContent).toContain('Posledné obnovenie zlyhalo.')
  } finally { await cleanup() }
})
