// @vitest-environment jsdom
import { afterEach, beforeEach, describe, it, expect, vi } from 'vitest'
import { mount, unmount } from 'svelte'
import VexorIndexStatus from './VexorIndexStatus.svelte'
import { wsClient } from '$lib/ws'
import type { VexorIndexStatus as Status } from '$lib/types'

const idle: Status = { indexing: false, pending: false, interval_min: 30 }
const status = (vexor_index: Status, vexor_available = true) =>
  Response.json({ vexor_available, vexor_index, governance_available: true, governance_stats: {} })

let target: HTMLElement
let app: ReturnType<typeof mount> | undefined

function render() {
  app = mount(VexorIndexStatus, { target })
}
const text = () => target.textContent ?? ''
const button = () => [...target.querySelectorAll('button')].find((b) => b.textContent?.includes('Reindex now'))!

beforeEach(() => {
  target = document.createElement('div')
  document.body.append(target)
})
afterEach(async () => {
  if (app) await unmount(app)
  app = undefined
  target.remove()
  vi.unstubAllGlobals()
})

describe('VexorIndexStatus', () => {
  it('should show the last run and the next run', async () => {
    vi.stubGlobal('fetch', async () =>
      status({
        indexing: false,
        pending: true,
        last_started_at: '2026-12-16T10:00:00Z',
        last_duration_ms: 12500,
        last_error: '  vexor exited with status 2  ',
        next_run_at: '2026-12-16T10:30:00Z',
        interval_min: 30,
      }),
    )
    render()
    await vi.waitFor(() => expect(text()).toContain('12.5 s'))
    expect(text()).toContain('Pending changes')
    expect(text()).toContain('Next run')
    expect(text()).toContain('every 30 min')
    expect(target.querySelector('.error')?.textContent).toBe('vexor exited with status 2')
  })

  it('should post to /retrieve/vexor-index when Reindex now is clicked', async () => {
    const calls: { url: string; method?: string }[] = []
    vi.stubGlobal('fetch', async (input: string | URL | Request, init?: RequestInit) => {
      calls.push({ url: String(input), method: init?.method })
      if (init?.method === 'POST') return Response.json({ ...idle, indexing: true }, { status: 202 })
      return status(idle)
    })
    render()
    await vi.waitFor(() => expect(button().disabled).toBe(false))
    button().click()
    await vi.waitFor(() => expect(calls.some((c) => c.method === 'POST' && c.url.endsWith('/retrieve/vexor-index'))).toBe(true))
    await vi.waitFor(() => expect(text()).toContain('Indexing'))
  })

  it('should say Already indexing when the server answers 409', async () => {
    vi.stubGlobal('fetch', async (_input: string | URL | Request, init?: RequestInit) =>
      init?.method === 'POST' ? new Response('an index run is already going', { status: 409 }) : status(idle),
    )
    render()
    await vi.waitFor(() => expect(button().disabled).toBe(false))
    button().click()
    await vi.waitFor(() => expect(text()).toContain('Already indexing'))
  })

  it('should say Vexor is not installed when the server answers 503', async () => {
    vi.stubGlobal('fetch', async (_input: string | URL | Request, init?: RequestInit) =>
      init?.method === 'POST' ? new Response('vexor is not available', { status: 503 }) : status(idle),
    )
    render()
    await vi.waitFor(() => expect(button().disabled).toBe(false))
    button().click()
    await vi.waitFor(() => expect(text()).toContain('Vexor is not installed'))
  })

  it('should disable Reindex now when Vexor is not available', async () => {
    vi.stubGlobal('fetch', async () => status(idle, false))
    render()
    await vi.waitFor(() => expect(text()).toContain('Vexor is not installed'))
    expect(button().disabled).toBe(true)
  })

  it('should load the status again on a vexor_index event', async () => {
    let n = 0
    vi.stubGlobal('fetch', async () => status(++n === 1 ? idle : { ...idle, indexing: true }))
    render()
    await vi.waitFor(() => expect(text()).toContain('Idle'))
    ;(wsClient as unknown as { emit(m: { type: string }): void }).emit({ type: 'vexor_index' })
    await vi.waitFor(() => expect(text()).toContain('Indexing'))
  })

  it('should load the status again when the WebSocket connects', async () => {
    let n = 0
    vi.stubGlobal('fetch', async () => status(++n === 1 ? { ...idle, indexing: true } : idle))
    render()
    await vi.waitFor(() => expect(text()).toContain('Indexing'))
    ;(wsClient as unknown as { emit(m: { type: string }): void }).emit({ type: 'connected' })
    await vi.waitFor(() => expect(text()).toContain('Idle'))
    expect(button().disabled).toBe(false)
  })

  it('should load the status again when Reindex now is answered with 409', async () => {
    let gets = 0
    vi.stubGlobal('fetch', async (_input: string | URL | Request, init?: RequestInit) => {
      if (init?.method === 'POST') return new Response('an index run is already going', { status: 409 })
      return status(++gets === 1 ? idle : { ...idle, indexing: true })
    })
    render()
    await vi.waitFor(() => expect(button().disabled).toBe(false))
    button().click()
    await vi.waitFor(() => expect(text()).toContain('Already indexing'))
    await vi.waitFor(() => expect(text()).toContain('Indexing'))
    expect(gets).toBe(2)
  })

  it.each([
    [119600, '2 min 0 s'],
    [90400, '1 min 30 s'],
  ])('should show a last run of %i ms as %s', async (ms, shown) => {
    vi.stubGlobal('fetch', async () =>
      status({ indexing: false, pending: false, last_started_at: '2026-12-16T10:00:00Z', last_duration_ms: ms, interval_min: 30 }),
    )
    render()
    await vi.waitFor(() => expect(text()).toContain(`took ${shown}`))
  })

  it('should keep the newest status when an older response arrives late', async () => {
    const resolvers: ((r: Response) => void)[] = []
    vi.stubGlobal('fetch', () => new Promise<Response>((resolve) => resolvers.push(resolve)))
    render() // request 1 (mount)
    await vi.waitFor(() => expect(resolvers.length).toBe(1))
    ;(wsClient as unknown as { emit(m: { type: string }): void }).emit({ type: 'vexor_index' }) // request 2
    await vi.waitFor(() => expect(resolvers.length).toBe(2))
    resolvers[1](status({ ...idle, indexing: true }))
    await vi.waitFor(() => expect(text()).toContain('Indexing'))
    resolvers[0](status(idle)) // older response, late
    await new Promise((r) => setTimeout(r, 20))
    expect(text()).toContain('Indexing')
    expect(text()).not.toContain('Idle')
  })

  it('should keep a status loaded while the POST was pending when the POST answers last', async () => {
    let resolvePost!: (r: Response) => void
    let gets = 0
    vi.stubGlobal('fetch', (_input: string | URL | Request, init?: RequestInit) => {
      if (init?.method === 'POST') return new Promise<Response>((resolve) => (resolvePost = resolve))
      // mount: idle; after the click: the run has already failed
      return Promise.resolve(
        ++gets === 1
          ? status(idle)
          : status({ ...idle, pending: true, last_error: 'vexor exited with status 2', interval_min: 30 }),
      )
    })
    render()
    await vi.waitFor(() => expect(button().disabled).toBe(false))
    button().click()
    await vi.waitFor(() => expect(typeof resolvePost).toBe('function'))
    ;(wsClient as unknown as { emit(m: { type: string }): void }).emit({ type: 'vexor_index' })
    await vi.waitFor(() => expect(target.querySelector('.error')?.textContent).toBe('vexor exited with status 2'))
    resolvePost(Response.json({ ...idle, indexing: true }, { status: 202 })) // the older snapshot, late
    await new Promise((r) => setTimeout(r, 20))
    expect(target.querySelector('.error')?.textContent).toBe('vexor exited with status 2')
    expect(text()).not.toContain('Indexing')
    expect(button().disabled).toBe(false)
  })

  it('should show no duration while a run is going', async () => {
    vi.stubGlobal('fetch', async () =>
      status({ indexing: true, pending: false, last_started_at: '2026-12-16T10:00:00Z', interval_min: 30 }),
    )
    render()
    await vi.waitFor(() => expect(text()).toContain('running'))
    expect(text()).not.toContain('took')
    expect(text()).not.toContain('0 s')
  })

  it('should remove its WebSocket handler when destroyed', async () => {
    const fetchSpy = vi.fn(async () => status(idle))
    vi.stubGlobal('fetch', fetchSpy)
    render()
    await vi.waitFor(() => expect(text()).toContain('Idle'))
    await unmount(app!)
    app = undefined
    const before = fetchSpy.mock.calls.length
    for (const type of ['vexor_index', 'connected']) {
      ;(wsClient as unknown as { emit(m: { type: string }): void }).emit({ type })
    }
    await new Promise((r) => setTimeout(r, 20))
    expect(fetchSpy.mock.calls.length).toBe(before)
  })
})
