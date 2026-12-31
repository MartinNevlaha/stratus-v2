// @vitest-environment jsdom
import { it, expect, vi, afterEach } from 'vitest'
import { mount, unmount, flushSync } from 'svelte'
import CommsFeed from './CommsFeed.svelte'

async function settle() { for (let i = 0; i < 30; i++) await Promise.resolve(); flushSync() }

afterEach(() => { vi.unstubAllGlobals() })

it('should say which session does not listen, until a message gets through', async () => {
  let answer = {}
  vi.stubGlobal('fetch', vi.fn(async () => new Response(JSON.stringify({ message: {}, recipients: 1, ...answer }))))
  const target = document.createElement('div')
  const app = mount(CommsFeed, { target, props: { messages: [], peers: [], filterLabel: null, onclearfilter: () => {}, onsent: () => {} } })
  const send = async () => {
    const body = target.querySelector('textarea')!
    body.value = 'hello'
    body.dispatchEvent(new Event('input', { bubbles: true }))
    flushSync()
    target.querySelector('form')!.dispatchEvent(new Event('submit', { bubbles: true, cancelable: true }))
    await vi.waitFor(async () => { await settle(); expect(body.value).toBe('') })
  }

  answer = { not_listening: ['opencode-1a2b'] }
  await send()
  expect(target.querySelector('[role="status"]')?.textContent).toContain('opencode-1a2b teraz nepočúva')
  answer = {}
  await send()
  expect(target.querySelector('[role="status"]')).toBeNull()
  await unmount(app)
})
