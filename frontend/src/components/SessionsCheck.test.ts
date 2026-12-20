// @vitest-environment jsdom
import { it, expect, vi, afterEach } from 'vitest'
import { mount, unmount, flushSync } from 'svelte'
import SessionsCheck from './SessionsCheck.svelte'
import type { SessionCheck, SessionsCheckResponse } from '$lib/types'

function makeSession(over: Partial<SessionCheck> = {}): SessionCheck {
  return {
    session_id: 's1', terminal_label: 'Vedenie 1', role: 'lead', model: 'claude-opus-4-7', expected_model: 'opus',
    expected_effort: 'high', launched_effort: 'high', reported_effort: '', overrides: [], mismatch: [], tokens_in: 12_300, tokens_out: 800,
    outside_app: false, ...over,
  }
}

function stubFetch(res: SessionsCheckResponse | number) {
  const fetchMock = vi.fn(async () => typeof res === 'number'
    ? new Response(JSON.stringify({ error: 'list sessions failed' }), { status: res })
    : new Response(JSON.stringify(res)))
  vi.stubGlobal('fetch', fetchMock)
  return fetchMock
}

async function settle() { for (let i = 0; i < 20; i++) await Promise.resolve(); flushSync() }

async function render() {
  const target = document.createElement('div')
  document.body.appendChild(target)
  const app = mount(SessionsCheck, { target })
  await settle()
  return { target, cleanup: async () => { await unmount(app); target.remove() } }
}

afterEach(() => { vi.unstubAllGlobals(); vi.restoreAllMocks() })

it('should show label, role, model, effort and tokens of a session', async () => {
  stubFetch({ sessions: [makeSession()], fast_mode_user: false, usage_unreadable: 0 })
  const { target, cleanup } = await render()
  try {
    expect(target.textContent).toContain('Relácie')
    const line = target.querySelector('[data-session="s1"] .line')!.textContent!
    for (const part of ['Vedenie 1', 'Vedenie', 'claude-opus-4-7', 'high', '13k']) expect(line).toContain(part)
    expect(target.querySelector('.mismatch')).toBeNull()
    expect(target.textContent).not.toContain('Fast mode')
  } finally { await cleanup() }
})

it('should show the effort override instead of the launched effort', async () => {
  stubFetch({ sessions: [makeSession({ overrides: ['CLAUDE_CODE_EFFORT_LEVEL=low'] })], fast_mode_user: false, usage_unreadable: 0 })
  const { target, cleanup } = await render()
  try {
    const line = target.querySelector('[data-session="s1"] .line')!.textContent!
    expect(line).toContain('low')
    expect(line).not.toContain('high')
  } finally { await cleanup() }
})

it('should show the effort the session reports before the override and the launched effort', async () => {
  stubFetch({ sessions: [makeSession({ reported_effort: 'max', overrides: ['CLAUDE_CODE_EFFORT_LEVEL=low'] })], fast_mode_user: false, usage_unreadable: 0 })
  const { target, cleanup } = await render()
  try {
    const line = target.querySelector('[data-session="s1"] .line')!.textContent!
    expect(line).toContain('max')
    expect(line).not.toContain('low')
    expect(line).not.toContain('high')
  } finally { await cleanup() }
})

it('should show every mismatch line in the attention color class', async () => {
  const mismatch = ['Model nesedí s tabuľkou: čakal sa opus, relácia hlási sonnet.', 'Prepísané premennou ANTHROPIC_MODEL=sonnet.']
  stubFetch({ sessions: [makeSession({ mismatch })], fast_mode_user: false, usage_unreadable: 0 })
  const { target, cleanup } = await render()
  try {
    const lines = [...target.querySelectorAll('.mismatch')].map(e => e.textContent?.trim())
    expect(lines).toEqual(mismatch)
  } finally { await cleanup() }
})

it('should name a session started outside the app', async () => {
  stubFetch({ sessions: [makeSession({ role: '', terminal_label: '', outside_app: true })], fast_mode_user: false, usage_unreadable: 0 })
  const { target, cleanup } = await render()
  try {
    expect(target.querySelector('[data-session="s1"]')!.textContent).toContain('Spustená mimo appky')
  } finally { await cleanup() }
})

it('should show the fast mode line when the user has fast mode on', async () => {
  stubFetch({ sessions: [], fast_mode_user: true, usage_unreadable: 0 })
  const { target, cleanup } = await render()
  try {
    expect(target.textContent).toContain('Fast mode je v nastaveniach používateľa zapnutý; Koordinátor ho má vypnutý.')
  } finally { await cleanup() }
})

it('should warn when the usage of some sessions could not be read', async () => {
  stubFetch({ sessions: [makeSession()], fast_mode_user: false, usage_unreadable: 2 })
  const { target, cleanup } = await render()
  try {
    expect(target.textContent).toContain(
      'Spotrebu 2 relácií sa nepodarilo prečítať z transkriptu. Formát sa mohol zmeniť; spusti make check-transcript.')
  } finally { await cleanup() }
})

it('should show no transcript warning when every usage was read', async () => {
  stubFetch({ sessions: [makeSession()], fast_mode_user: false, usage_unreadable: 0 })
  const { target, cleanup } = await render()
  try {
    expect(target.textContent).not.toContain('transkriptu')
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
