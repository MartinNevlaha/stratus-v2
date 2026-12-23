// @vitest-environment jsdom
import { it, expect, vi, afterEach, beforeEach } from 'vitest'
import { mount, unmount, flushSync } from 'svelte'
import WeeklyLimit from './WeeklyLimit.svelte'
import { appState } from '$lib/store'
import type { PlanUsage } from '$lib/types'

const NOW = Date.parse('2026-12-18T09:00:00Z')

function usage(percent: number, resetsAt = NOW + 2 * 3_600_000): PlanUsage {
  return {
    five_hour: { used_percentage: 11, resets_at: (NOW + 3_600_000) / 1000 },
    seven_day: { used_percentage: percent, resets_at: resetsAt / 1000 },
    updated_at: new Date(NOW - 5 * 60_000).toISOString(),
  }
}

function stubFetch(...replies: (PlanUsage | number)[]) {
  let i = 0
  const fetchMock = vi.fn(async () => {
    const r = replies[Math.min(i++, replies.length - 1)]
    return typeof r === 'number' ? new Response('{"error":"x"}', { status: r }) : new Response(JSON.stringify(r))
  })
  vi.stubGlobal('fetch', fetchMock)
}

async function settle() { for (let i = 0; i < 20; i++) await Promise.resolve(); flushSync() }

async function render() {
  const target = document.createElement('div')
  document.body.appendChild(target)
  const app = mount(WeeklyLimit, { target })
  await settle()
  return { button: () => target.querySelector('button'), cleanup: async () => { await unmount(app); target.remove() } }
}

beforeEach(() => { vi.useFakeTimers({ now: NOW, toFake: ['Date', 'setInterval', 'clearInterval'] }) })
afterEach(() => { vi.useRealTimers(); vi.unstubAllGlobals(); vi.restoreAllMocks() })

it('should show the weekly percent with its colour, reset and age', async () => {
  stubFetch(usage(72.6))
  const { button, cleanup } = await render()
  try {
    expect(button()?.textContent).toContain('Týždeň')
    expect(button()?.textContent).toContain('73 %')
    expect(button()?.textContent).not.toContain('11 %')
    expect(button()?.querySelector('.fill')?.classList.contains('warn')).toBe(true)
    expect(button()?.title).toBe('Týždenný limit Claude: obnoví sa o 2 h, aktualizované pred 5 min')
  } finally { await cleanup() }
})

it('should show a dash instead of the old percent once the week has reset', async () => {
  stubFetch(usage(80, NOW - 60_000))
  const { button, cleanup } = await render()
  try {
    expect(button()?.textContent).toContain('–')
    expect(button()?.textContent).not.toContain('80')
    expect(button()?.querySelector('.fill')).toBeNull()
    expect(button()?.title).toBe('Týždenný limit Claude: obnovil sa, nové číslo príde s ďalšou odpoveďou Clauda')
  } finally { await cleanup() }
})

it('should show nothing without a weekly figure', async () => {
  stubFetch({ five_hour: null, seven_day: null, updated_at: null } as unknown as PlanUsage)
  const { button, cleanup } = await render()
  try { expect(button()).toBeNull() } finally { await cleanup() }
})

it('should reload every minute and keep the last figure when a reload fails', async () => {
  vi.spyOn(console, 'error').mockImplementation(() => {})
  stubFetch(usage(20), usage(30), 500)
  const { button, cleanup } = await render()
  try {
    expect(button()?.textContent).toContain('20 %')
    vi.advanceTimersByTime(60_000); await settle()
    expect(button()?.textContent).toContain('30 %')
    vi.advanceTimersByTime(60_000); await settle()
    expect(button()?.textContent).toContain('30 %')
  } finally { await cleanup() }
})

it('should open the team page on click', async () => {
  stubFetch(usage(20))
  appState.activeTab = 'overview'
  const { button, cleanup } = await render()
  try {
    button()!.click()
    expect(appState.activeTab).toBe('team')
  } finally { await cleanup(); appState.activeTab = 'overview' }
})
