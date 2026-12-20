// @vitest-environment jsdom
import { it, expect, vi, afterEach } from 'vitest'
import { mount, unmount, flushSync } from 'svelte'
import AutoMemory from './AutoMemory.svelte'
import type { AutoMemory as AutoMemoryData } from '$lib/types'

function makeMemory(over: Partial<AutoMemoryData> = {}): AutoMemoryData {
  return {
    dir: '/home/u/.claude/projects/-p/memory',
    exists: true,
    limits: { lines: 200, bytes: 25000 },
    index: { lines: 3, bytes: 3200, longest_line: 120, longest_line_number: 2, over: false },
    topics: [{ name: 'a.md', bytes: 1200, modified: '2026-12-16T19:01:52.125Z' }],
    ...over,
  }
}

function stubFetch(data: AutoMemoryData) {
  const fetchMock = vi.fn(async (_url: unknown, init?: RequestInit) =>
    init?.method === 'POST' ? new Response(null, { status: 204 }) : new Response(JSON.stringify(data)))
  vi.stubGlobal('fetch', fetchMock)
  return fetchMock
}

async function settle() { for (let i = 0; i < 20; i++) await Promise.resolve(); flushSync() }

async function render() {
  const target = document.createElement('div')
  document.body.appendChild(target)
  const app = mount(AutoMemory, { target })
  await settle()
  return { target, cleanup: async () => { await unmount(app); target.remove() } }
}

afterEach(() => { vi.unstubAllGlobals(); vi.restoreAllMocks() })

it('should show the index size against the limits', async () => {
  stubFetch(makeMemory())
  const { target, cleanup } = await render()
  try {
    expect(target.textContent).toContain('Auto memory Claude Code')
    expect(target.textContent).toContain('MEMORY.md: 3 riadkov z 200, 3,2 kB z 25 kB')
    expect(target.textContent).not.toContain('nad limitom')
    expect(target.textContent).not.toContain('Najdlhší riadok')
    expect(target.textContent).toContain('a.md')
  } finally { await cleanup() }
})

it('should warn when MEMORY.md is over the limits', async () => {
  stubFetch(makeMemory({ index: { lines: 201, bytes: 3200, longest_line: 10, longest_line_number: 1, over: true } }))
  const { target, cleanup } = await render()
  try {
    expect(target.textContent).toContain('MEMORY.md je nad limitom: Claude Code načíta len prvých 200 riadkov alebo 25 kB.')
  } finally { await cleanup() }
})

it('should warn when a line of MEMORY.md is long', async () => {
  stubFetch(makeMemory({ index: { lines: 3, bytes: 3200, longest_line: 2180, longest_line_number: 2, over: false } }))
  const { target, cleanup } = await render()
  try {
    const text = target.textContent!
    expect(text).toContain('2 180 znakov')
    expect(text).toContain('riadok 2')
    expect(text).toContain('Dlhý záznam patrí do tematického súboru.')
  } finally { await cleanup() }
})

it('should say when the memory directory is missing', async () => {
  stubFetch(makeMemory({ exists: false, index: { lines: 0, bytes: 0, longest_line: 0, longest_line_number: 0, over: false }, topics: [] }))
  const { target, cleanup } = await render()
  try {
    expect(target.textContent).toContain('Adresár auto memory sa nenašiel (/home/u/.claude/projects/-p/memory).')
    expect(target.textContent).not.toContain('MEMORY.md:')
  } finally { await cleanup() }
})

it('should open a topic file when the button is clicked', async () => {
  const fetchMock = stubFetch(makeMemory())
  const { target, cleanup } = await render()
  try {
    const btn = [...target.querySelectorAll('button')].find(b => b.textContent?.trim() === 'Otvoriť')!
    btn.click()
    await settle()
    const post = fetchMock.mock.calls.find(([, init]) => init?.method === 'POST')!
    expect(String(post[0])).toContain('/memory/auto/open')
    expect(JSON.parse(post[1]!.body as string)).toEqual({ name: 'a.md' })
  } finally { await cleanup() }
})

it('should show the error when opening a file fails', async () => {
  const fetchMock = stubFetch(makeMemory())
  fetchMock.mockImplementation(async (_url, init) =>
    init?.method === 'POST' ? new Response('{"error":"otvorenie súboru tu nie je podporované"}', { status: 501 }) : new Response(JSON.stringify(makeMemory())))
  const { target, cleanup } = await render()
  try {
    ;[...target.querySelectorAll('button')].find(b => b.textContent?.trim() === 'Otvoriť')!.click()
    await settle()
    expect(target.textContent).toContain('otvorenie súboru tu nie je podporované')
  } finally { await cleanup() }
})
