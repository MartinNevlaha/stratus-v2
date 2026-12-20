// @vitest-environment jsdom
import { it, expect, vi, afterEach } from 'vitest'
import { mount, unmount, flushSync } from 'svelte'
import LiveSessions from './LiveSessions.svelte'
import type { ClaudeSession, SessionAlert } from '$lib/types'

function makeSession(over: Partial<ClaudeSession> = {}): ClaudeSession {
  return {
    session_id: 's1', terminal_id: 't1', terminal_label: 'Vedenie 1', state: 'working', role: 'lead',
    model: 'claude-opus-4-7', tokens_in: 12_300, tokens_out: 800, context_tokens: 0, context_size: 0, cost_usd: 0, ...over,
  }
}

function stubFetch(res: ClaudeSession[] | number, alerts: SessionAlert[] = []) {
  vi.stubGlobal('fetch', vi.fn(async () => typeof res === 'number'
    ? new Response(JSON.stringify({ error: 'list sessions failed' }), { status: res })
    : new Response(JSON.stringify({ sessions: res, alerts }))))
}

async function settle() { for (let i = 0; i < 20; i++) await Promise.resolve(); flushSync() }

async function render() {
  const target = document.createElement('div')
  document.body.appendChild(target)
  const app = mount(LiveSessions, { target })
  await settle()
  return { target, cleanup: async () => { await unmount(app); target.remove() } }
}

afterEach(() => { vi.unstubAllGlobals(); vi.restoreAllMocks() })

it('should show label, role, model, state and tokens of each session', async () => {
  stubFetch([makeSession(), makeSession({ session_id: 's2', terminal_label: '', role: '', state: 'idle', model: '', tokens_in: 0, tokens_out: 0 })])
  const { target, cleanup } = await render()
  try {
    const cells = [...target.querySelectorAll('[data-session="s1"] > *')].map(e => e.textContent?.trim())
    expect(cells).toEqual(['Vedenie 1', 'Vedenie', 'claude-opus-4-7', 'pracuje', '13k'])
    const outside = [...target.querySelectorAll('[data-session="s2"] > *')].map(e => e.textContent?.trim())
    expect(outside).toEqual(['s2', '–', '–', 'nečinná', '–'])
  } finally { await cleanup() }
})

it('should say so when no session is running', async () => {
  stubFetch([])
  const { target, cleanup } = await render()
  try {
    expect(target.querySelector('.muted')?.textContent?.trim()).toBe('Žiadna relácia nebeží.')
  } finally { await cleanup() }
})

it('should show one muted line and log the error when the request fails', async () => {
  stubFetch(500)
  const logged = vi.spyOn(console, 'error').mockImplementation(() => {})
  const { target, cleanup } = await render()
  try {
    expect(target.querySelector('.muted')?.textContent?.trim()).toBe('Relácie sa nepodarilo načítať.')
    expect(logged).toHaveBeenCalledTimes(1)
  } finally { await cleanup() }
})

it('should show the context meter with the warn class when the session is large', async () => {
  stubFetch([
    makeSession({ context_tokens: 215_000, context_size: 1_000_000, cost_usd: 12.4 }),
    makeSession({ session_id: 's2', context_tokens: 142_300, context_size: 1_000_000 }),
  ])
  const { target, cleanup } = await render()
  try {
    const big = target.querySelector('[data-session="s1"] .ctx')
    expect(big?.textContent?.trim()).toBe('215k / 1M')
    expect(big?.classList.contains('ctx-warn')).toBe(true)
    expect(target.querySelector('[data-session="s1"] .cost')?.textContent?.trim()).toBe('12,40 $')
    const small = target.querySelector('[data-session="s2"] .ctx')
    expect(small?.textContent?.trim()).toBe('142k / 1M')
    expect(small?.classList.contains('ctx-warn')).toBe(false)
    expect(target.querySelector('[data-session="s2"] .cost')).toBeNull()
  } finally { await cleanup() }
})

it('should show each cost alert above the sessions in a cost-alert line', async () => {
  stubFetch([makeSession({ cost_usd: 12.4 })], [
    { id: 'session_cost:s1', kind: 'session_cost', scope: 'project', text: 'Vedenie 1: cena relácie 12,40 $ prekročila prah 10 $.', session_id: 's1' },
    { id: 'five_hour:1', kind: 'five_hour', scope: 'account', text: '5-hodinové okno predplatného je na 82 % (prah 80 %).' },
  ])
  const { target, cleanup } = await render()
  try {
    const alerts = [...target.querySelectorAll('.cost-alert')].map(e => e.textContent?.trim())
    expect(alerts).toEqual([
      'Vedenie 1: cena relácie 12,40 $ prekročila prah 10 $.',
      '5-hodinové okno predplatného je na 82 % (prah 80 %).',
    ])
    const live = target.querySelector('.live')!
    expect(live.querySelector('.cost-alert')!.compareDocumentPosition(live.querySelector('[data-session="s1"]')!)
      & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
  } finally { await cleanup() }
})

it('should show an account alert even when no session runs and none when the server reports none', async () => {
  stubFetch([], [{ id: 'five_hour:1', kind: 'five_hour', scope: 'account', text: '5-hodinové okno predplatného je na 82 % (prah 80 %).' }])
  const first = await render()
  try {
    expect(first.target.querySelectorAll('.cost-alert')).toHaveLength(1)
    expect(first.target.querySelector('.muted')?.textContent?.trim()).toBe('Žiadna relácia nebeží.')
  } finally { await first.cleanup() }

  stubFetch([makeSession()])
  const second = await render()
  try {
    expect(second.target.querySelectorAll('.cost-alert')).toHaveLength(0)
  } finally { await second.cleanup() }
})
