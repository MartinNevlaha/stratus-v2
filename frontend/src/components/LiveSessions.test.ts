// @vitest-environment jsdom
import { it, expect, vi, afterEach } from 'vitest'
import { mount, unmount, flushSync } from 'svelte'
import LiveSessions from './LiveSessions.svelte'
import type { ClaudeSession } from '$lib/types'

function makeSession(over: Partial<ClaudeSession> = {}): ClaudeSession {
  return {
    session_id: 's1', terminal_id: 't1', terminal_label: 'Vedenie 1', state: 'working', role: 'lead',
    model: 'claude-opus-4-7', tokens_in: 12_300, tokens_out: 800, ...over,
  }
}

function stubFetch(res: ClaudeSession[] | number) {
  vi.stubGlobal('fetch', vi.fn(async () => typeof res === 'number'
    ? new Response(JSON.stringify({ error: 'list sessions failed' }), { status: res })
    : new Response(JSON.stringify({ sessions: res }))))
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
