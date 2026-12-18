// @vitest-environment jsdom
import { it, expect, vi, afterEach } from 'vitest'
import { mount, unmount, flushSync } from 'svelte'
import Team from './Team.svelte'

async function settle() { for (let i = 0; i < 30; i++) await Promise.resolve(); flushSync() }

afterEach(() => { vi.unstubAllGlobals() })

it('should show the sessions check and the usage under the roles table', async () => {
  vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL) => {
    const path = new URL(String(input), 'http://localhost').pathname
    if (path === '/api/sessions/check') return new Response(JSON.stringify({ sessions: [], fast_mode_user: false }))
    if (path === '/api/usage') return new Response(JSON.stringify({ agents: [], sessions: [] }))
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
    expect(text.indexOf('Relácie')).toBeLessThan(text.indexOf('Spotreba za 30 dní'))
  } finally { await unmount(app); target.remove(); vi.restoreAllMocks() }
})
