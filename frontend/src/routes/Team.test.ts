// @vitest-environment jsdom
import { it, expect, vi, afterEach } from 'vitest'
import { mount, unmount, flushSync } from 'svelte'
import Team from './Team.svelte'
import { wsClient } from '$lib/ws'

async function settle() { for (let i = 0; i < 30; i++) await Promise.resolve(); flushSync() }

afterEach(() => { vi.unstubAllGlobals() })

it('should show the sessions check, the plan limits and the usage under the roles table', async () => {
  vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL) => {
    const path = new URL(String(input), 'http://localhost').pathname
    if (path === '/api/sessions/check') return new Response(JSON.stringify({ sessions: [], fast_mode_user: false }))
    if (path === '/api/usage') return new Response(JSON.stringify({ agents: [], sessions: [] }))
    if (path === '/api/plan-usage') return new Response(JSON.stringify({ five_hour: null, seven_day: null, updated_at: null }))
    return new Response(JSON.stringify({}), { status: 500 })
  }))
  vi.spyOn(console, 'error').mockImplementation(() => {})
  const target = document.createElement('div')
  document.body.appendChild(target)
  const app = mount(Team, { target })
  await settle()
  try {
    const text = target.textContent ?? ''
    expect(text).toContain('Relácie')
    expect(text).toContain('Spotreba za 30 dní')
    expect(text.indexOf('Relácie')).toBeLessThan(text.indexOf('Limity predplatného Claude'))
    expect(text.indexOf('Limity predplatného Claude')).toBeLessThan(text.indexOf('Spotreba za 30 dní'))
  } finally { await unmount(app); target.remove(); vi.restoreAllMocks() }
})

const PAUSED = 'Automatické správy sú pozastavené: agenti si vymenili 5 správ bez teba. Napíš do ktorejkoľvek relácie a budú pokračovať.'

it('should show the pause notice when the server reports it and follow comms_paused', async () => {
  const handlers: Record<string, (msg: { type: string; payload: unknown }) => void> = {}
  vi.spyOn(wsClient, 'on').mockImplementation((type, handler) => {
    handlers[type] = handler as (typeof handlers)[string]
    return () => {}
  })
  vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL) => {
    const path = new URL(String(input), 'http://localhost').pathname
    if (path === '/api/peers') return new Response(JSON.stringify({ peers: [], auto_paused: true }))
    if (path === '/api/messages') return new Response(JSON.stringify({ messages: [] }))
    return new Response(JSON.stringify({}), { status: 500 })
  }))
  vi.spyOn(console, 'error').mockImplementation(() => {})
  const target = document.createElement('div')
  document.body.appendChild(target)
  const app = mount(Team, { target })
  try {
    await vi.waitFor(() => expect(target.textContent).toContain(PAUSED))
    handlers.comms_paused({ type: 'comms_paused', payload: { paused: false } })
    flushSync()
    expect(target.textContent).not.toContain(PAUSED)
    handlers.comms_paused({ type: 'comms_paused', payload: { paused: true } })
    flushSync()
    expect(target.textContent).toContain(PAUSED)
  } finally { await unmount(app); target.remove(); vi.restoreAllMocks() }
})

it('should load the pause notice again when the WebSocket connects', async () => {
  let paused = true
  vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL) => {
    const path = new URL(String(input), 'http://localhost').pathname
    if (path === '/api/peers') return new Response(JSON.stringify({ peers: [], auto_paused: paused }))
    if (path === '/api/messages') return new Response(JSON.stringify({ messages: [] }))
    return new Response(JSON.stringify({}), { status: 500 })
  }))
  vi.spyOn(console, 'error').mockImplementation(() => {})
  const target = document.createElement('div')
  document.body.appendChild(target)
  const app = mount(Team, { target })
  try {
    await vi.waitFor(() => expect(target.textContent).toContain(PAUSED))
    // A restarted server counts from zero and sends no comms_paused for it.
    paused = false
    ;(wsClient as unknown as { emit(m: { type: string }): void }).emit({ type: 'connected' })
    await vi.waitFor(() => expect(target.textContent).not.toContain(PAUSED))
  } finally { await unmount(app); target.remove(); vi.restoreAllMocks() }
})
