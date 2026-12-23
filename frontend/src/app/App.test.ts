// @vitest-environment jsdom
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { flushSync, mount, unmount } from 'svelte'
import { APP_MSG } from '$lib/embed'
import type { AppState, ProjectView } from './appApi'

const api = vi.hoisted(() => ({
  getState: vi.fn(),
  subscribe: vi.fn(),
  openProject: vi.fn(),
  openFolder: vi.fn(),
  removeProject: vi.fn(),
  restartServer: vi.fn(),
  readAppClipboard: vi.fn(),
  writeAppClipboard: vi.fn(),
  addProject: vi.fn(),
  listKnown: vi.fn(),
  pickFolder: vi.fn(),
}))
vi.mock('./appApi', () => api)

import App from './App.svelte'

function project(root: string, over: Partial<ProjectView> = {}): ProjectView {
  return {
    root, name: root.split('/').pop()!, running: true, starting: false, error: '', port: 41777, version: '0.26.1',
    outdated: false, working: 0, waiting: 0, failed: 0, sessions: [], ...over,
  }
}

function stateOf(projects: ProjectView[], over: Partial<AppState> = {}): AppState {
  return { installed_version: '0.26.1', last_open: '', stratus_missing: false, projects, ...over }
}

let onState: (s: AppState) => void
let onFocus: (root: string, id: string) => void
let app: ReturnType<typeof mount> | null = null
let target: HTMLElement

async function start(s: AppState) {
  api.getState.mockResolvedValue(s)
  api.subscribe.mockImplementation((st, fo) => { onState = st; onFocus = fo; return () => {} })
  target = document.createElement('div')
  document.body.appendChild(target)
  app = mount(App, { target })
  await vi.waitFor(() => expect(api.subscribe).toHaveBeenCalled())
  flushSync()
}

const frames = () => [...target.querySelectorAll('iframe')] as HTMLIFrameElement[]
const text = () => target.textContent ?? ''

beforeEach(() => {
  Object.values(api).forEach((f) => f.mockReset())
})
afterEach(() => {
  if (app) unmount(app)
  app = null
  document.body.innerHTML = ''
})

describe('App', () => {
  it('should open the last open project and show its dashboard', async () => {
    api.openProject.mockResolvedValue({ port: 41777, url: 'http://127.0.0.1:41777/' })
    await start(stateOf([project('/p/alfa'), project('/p/beta')], { last_open: '/p/alfa' }))
    await vi.waitFor(() => expect(frames()).toHaveLength(1))
    expect(api.openProject).toHaveBeenCalledWith('/p/alfa')
    expect(frames()[0].getAttribute('src')).toBe('http://127.0.0.1:41777/')
    expect(frames()[0].title).toBe('Stratus — alfa')
    expect(frames()[0].hidden).toBe(false)
  })

  it('should show a hint when nothing is selected', async () => {
    await start(stateOf([project('/p/alfa')]))
    expect(text()).toContain('Vyber projekt vľavo alebo ho pridaj.')
    expect(api.openProject).not.toHaveBeenCalled()
  })

  it('should open the folder of a stopped project without starting it', async () => {
    api.openFolder.mockResolvedValue(undefined)
    await start(stateOf([project('/p/alfa', { running: false })]))
    ;(target.querySelector('button[aria-label="Otvoriť priečinok"]') as HTMLButtonElement).click()
    expect(api.openFolder).toHaveBeenCalledWith('/p/alfa')
    expect(api.openProject).not.toHaveBeenCalled()
  })

  it('should tell why the folder could not be opened', async () => {
    const alert = vi.spyOn(window, 'alert').mockImplementation(() => {})
    try {
      api.openFolder.mockRejectedValue(new Error('gone'))
      await start(stateOf([project('/p/alfa')]))
      ;(target.querySelector('button[aria-label="Otvoriť priečinok"]') as HTMLButtonElement).click()
      await vi.waitFor(() => expect(alert).toHaveBeenCalledWith('Priečinok projektu alfa sa nepodarilo otvoriť: gone'))
    } finally {
      alert.mockRestore()
    }
  })

  it('should show the open error and retry', async () => {
    api.openProject.mockRejectedValueOnce(new Error('port busy'))
    await start(stateOf([project('/p/alfa', { running: false })], { last_open: '/p/alfa' }))
    await vi.waitFor(() => expect(text()).toContain('Server projektu alfa sa nepodarilo spustiť: port busy'))
    api.openProject.mockResolvedValue({ port: 41778, url: 'http://127.0.0.1:41778/' })
    const retry = [...target.querySelectorAll('button')].find((b) => b.textContent === 'Skúsiť znova')!
    retry.click()
    await vi.waitFor(() => expect(frames()).toHaveLength(1))
    expect(text()).not.toContain('sa nepodarilo spustiť')
  })

  it('should drop the iframe of a removed project and clear the selection', async () => {
    api.openProject.mockResolvedValue({ port: 41777, url: 'http://127.0.0.1:41777/' })
    await start(stateOf([project('/p/alfa')], { last_open: '/p/alfa' }))
    await vi.waitFor(() => expect(frames()).toHaveLength(1))
    onState(stateOf([]))
    flushSync()
    expect(frames()).toHaveLength(0)
    expect(text()).toContain('Vyber projekt vľavo alebo ho pridaj.')
  })

  it('should post show-terminal only after the iframe has loaded', async () => {
    api.openProject.mockResolvedValue({ port: 41777, url: 'http://127.0.0.1:41777/' })
    await start(stateOf([project('/p/alfa')]))
    onFocus('/p/alfa', 'lead-1')
    await vi.waitFor(() => expect(frames()).toHaveLength(1))
    const post = vi.spyOn(frames()[0].contentWindow!, 'postMessage')
    expect(post).not.toHaveBeenCalled()
    frames()[0].dispatchEvent(new Event('load'))
    expect(post).toHaveBeenCalledWith({ type: APP_MSG.showTerminal, id: 'lead-1' }, 'http://127.0.0.1:41777')
  })

  it('should post voice-off to the other project iframes and not back to the sender on a voice-on', async () => {
    api.openProject.mockImplementation(async (root: string) => {
      const port = root === '/p/alfa' ? 41777 : 41778
      return { port, url: `http://127.0.0.1:${port}/` }
    })
    await start(stateOf([project('/p/alfa'), project('/p/beta')]))
    onFocus('/p/alfa', 'lead-1')
    await vi.waitFor(() => expect(frames()).toHaveLength(1))
    onFocus('/p/beta', 'lead-2')
    await vi.waitFor(() => expect(frames()).toHaveLength(2))
    const [alfa, beta] = frames().map((f) => vi.spyOn(f.contentWindow!, 'postMessage'))
    window.dispatchEvent(new MessageEvent('message', {
      data: { type: APP_MSG.voiceOn }, origin: 'http://127.0.0.1:41777', source: frames()[0].contentWindow,
    }))
    expect(beta).toHaveBeenCalledWith({ type: APP_MSG.voiceOff }, 'http://127.0.0.1:41778')
    expect(alfa).not.toHaveBeenCalledWith({ type: APP_MSG.voiceOff }, expect.anything())
  })

  it('should recreate the iframe with the new url after a banner restart', async () => {
    api.openProject.mockResolvedValueOnce({ port: 41777, url: 'http://127.0.0.1:41777/' })
    await start(stateOf([project('/p/alfa', { outdated: true, version: '0.26.0' })], {
      last_open: '/p/alfa', installed_version: '0.26.1',
    }))
    await vi.waitFor(() => expect(frames()).toHaveLength(1))
    const before = frames()[0]
    expect(text()).toContain('Na staršej verzii beží: alfa (v0.26.0)')

    api.restartServer.mockResolvedValue(undefined)
    api.openProject.mockResolvedValue({ port: 41999, url: 'http://127.0.0.1:41999/' })
    ;[...target.querySelectorAll('button')].find((b) => b.textContent === 'Reštartovať servery')!.click()
    await vi.waitFor(() => expect(frames()[0]?.getAttribute('src')).toBe('http://127.0.0.1:41999/'))
    expect(frames()).toHaveLength(1)
    expect(frames()[0]).not.toBe(before)
    expect(api.restartServer).toHaveBeenCalledWith('/p/alfa')
  })

  it('should reload the dashboard when its server comes back on another version', async () => {
    api.openProject.mockResolvedValue({ port: 41777, url: 'http://127.0.0.1:41777/' })
    await start(stateOf([project('/p/alfa', { version: '0.28.3' })], { last_open: '/p/alfa' }))
    await vi.waitFor(() => expect(frames()).toHaveLength(1))
    const before = frames()[0]

    onState(stateOf([project('/p/alfa', { version: '0.28.3' })]))
    flushSync()
    expect(api.openProject).toHaveBeenCalledTimes(1)

    onState(stateOf([project('/p/alfa', { version: '0.28.4' })]))
    await vi.waitFor(() => expect(api.openProject).toHaveBeenCalledTimes(2))
    await vi.waitFor(() => expect(frames()[0]).not.toBe(before))
    expect(frames()).toHaveLength(1)
  })

  it('should follow the server of an open project to its new port', async () => {
    api.openProject.mockResolvedValueOnce({ port: 41777, url: 'http://127.0.0.1:41777/' })
    await start(stateOf([project('/p/alfa')], { last_open: '/p/alfa' }))
    await vi.waitFor(() => expect(frames()).toHaveLength(1))

    api.openProject.mockResolvedValueOnce({ port: 41790, url: 'http://127.0.0.1:41790/' })
    onState(stateOf([project('/p/alfa', { port: 41790 })]))
    await vi.waitFor(() => expect(frames()[0]?.getAttribute('src')).toBe('http://127.0.0.1:41790/'))
    expect(api.openProject).toHaveBeenCalledTimes(2)
  })

  it('should not reload a project that is not open or reload twice after a banner restart', async () => {
    api.openProject.mockResolvedValue({ port: 41777, url: 'http://127.0.0.1:41777/' })
    await start(stateOf([project('/p/alfa', { outdated: true, version: '0.26.0' }), project('/p/beta', { version: '0.26.0' })], {
      last_open: '/p/alfa', installed_version: '0.26.1',
    }))
    await vi.waitFor(() => expect(frames()).toHaveLength(1))

    api.restartServer.mockResolvedValue(undefined)
    ;[...target.querySelectorAll('button')].find((b) => b.textContent === 'Reštartovať servery')!.click()
    await vi.waitFor(() => expect(api.openProject).toHaveBeenCalledTimes(2))
    // The watcher reports the new versions only after the restart answered.
    onState(stateOf([project('/p/alfa', { version: '0.26.1' }), project('/p/beta', { version: '0.26.1' })], { installed_version: '0.26.1' }))
    flushSync()
    await Promise.resolve()
    expect(api.openProject).toHaveBeenCalledTimes(2)
    expect(api.openProject).not.toHaveBeenCalledWith('/p/beta')
  })

  it('should load a stopped project opened after an update once', async () => {
    api.openProject.mockResolvedValue({ port: 41777, url: 'http://127.0.0.1:41777/' })
    await start(stateOf([project('/p/alfa', { version: '0.28.3' })]))
    // The server stopped; selecting the project starts it on the installed version.
    onState(stateOf([project('/p/alfa', { running: false, version: '' })]))
    flushSync()
    ;[...target.querySelectorAll('button')].find((b) => b.textContent?.includes('alfa'))!.click()
    await vi.waitFor(() => expect(frames()).toHaveLength(1))

    onState(stateOf([project('/p/alfa', { version: '0.28.4' })]))
    flushSync()
    await Promise.resolve()
    expect(api.openProject).toHaveBeenCalledTimes(1)
  })

  it('should list a restart error until the next run', async () => {
    await start(stateOf([project('/p/alfa', { outdated: true, version: '' })]))
    expect(text()).toContain('alfa (neznáma verzia)')
    api.restartServer.mockRejectedValueOnce(new Error('too old'))
    ;[...target.querySelectorAll('button')].find((b) => b.textContent === 'Reštartovať servery')!.click()
    await vi.waitFor(() => expect(text()).toContain('alfa: too old'))
  })
  it('should hold a focus for the recreated iframe when the project is re-opened', async () => {
    api.openProject.mockResolvedValueOnce({ port: 41777, url: 'http://127.0.0.1:41777/' })
    await start(stateOf([project('/p/alfa')], { last_open: '/p/alfa' }))
    await vi.waitFor(() => expect(frames()).toHaveLength(1))
    const old = frames()[0]
    old.dispatchEvent(new Event('load'))
    const oldPost = vi.spyOn(old.contentWindow!, 'postMessage')

    let resolveOpen!: (v: { port: number; url: string }) => void
    api.openProject.mockReturnValueOnce(new Promise((r) => { resolveOpen = r }))
    onState(stateOf([project('/p/alfa', { running: false })]))
    onFocus('/p/alfa', 'lead-1')
    flushSync()
    expect(oldPost).not.toHaveBeenCalled()

    resolveOpen({ port: 41999, url: 'http://127.0.0.1:41999/' })
    await vi.waitFor(() => expect(frames()[0]?.getAttribute('src')).toBe('http://127.0.0.1:41999/'))
    const fresh = frames()[0]
    const freshPost = vi.spyOn(fresh.contentWindow!, 'postMessage')
    expect(freshPost).not.toHaveBeenCalled()
    fresh.dispatchEvent(new Event('load'))
    expect(freshPost).toHaveBeenCalledWith({ type: APP_MSG.showTerminal, id: 'lead-1' }, 'http://127.0.0.1:41999')
    expect(oldPost).not.toHaveBeenCalled()
  })

  it('should hold a focus that lands while a banner restart re-opens the project', async () => {
    api.openProject.mockResolvedValueOnce({ port: 41777, url: 'http://127.0.0.1:41777/' })
    await start(stateOf([project('/p/alfa', { outdated: true, version: '0.26.0' })], { last_open: '/p/alfa' }))
    await vi.waitFor(() => expect(frames()).toHaveLength(1))
    const old = frames()[0]
    old.dispatchEvent(new Event('load'))
    const oldPost = vi.spyOn(old.contentWindow!, 'postMessage')

    let resolveRestart!: () => void
    api.restartServer.mockReturnValueOnce(new Promise<void>((r) => { resolveRestart = r }))
    api.openProject.mockResolvedValue({ port: 41999, url: 'http://127.0.0.1:41999/' })
    ;[...target.querySelectorAll('button')].find((b) => b.textContent === 'Reštartovať servery')!.click()
    await vi.waitFor(() => expect(api.restartServer).toHaveBeenCalled())
    onFocus('/p/alfa', 'lead-1')
    expect(oldPost).not.toHaveBeenCalled()

    resolveRestart()
    await vi.waitFor(() => expect(frames()[0]?.getAttribute('src')).toBe('http://127.0.0.1:41999/'))
    const fresh = frames()[0]
    const freshPost = vi.spyOn(fresh.contentWindow!, 'postMessage')
    fresh.dispatchEvent(new Event('load'))
    expect(freshPost).toHaveBeenCalledWith({ type: APP_MSG.showTerminal, id: 'lead-1' }, 'http://127.0.0.1:41999')
    expect(oldPost).not.toHaveBeenCalled()
  })

  it('should not recreate the iframe of a project removed while it was opening', async () => {
    let resolveOpen!: (v: { port: number; url: string }) => void
    api.openProject.mockReturnValue(new Promise((r) => { resolveOpen = r }))
    await start(stateOf([project('/p/alfa', { running: false })], { last_open: '/p/alfa' }))
    await vi.waitFor(() => expect(api.openProject).toHaveBeenCalled())
    onState(stateOf([]))
    flushSync()
    resolveOpen({ port: 41777, url: 'http://127.0.0.1:41777/' })
    await new Promise((r) => setTimeout(r, 0))
    flushSync()
    expect(frames()).toHaveLength(0)
  })

  it('should not accept the old open answer for a project removed and added again', async () => {
    let resolveOpen!: (v: { port: number; url: string }) => void
    api.openProject.mockReturnValue(new Promise((r) => { resolveOpen = r }))
    await start(stateOf([project('/p/alfa', { running: false })], { last_open: '/p/alfa' }))
    await vi.waitFor(() => expect(api.openProject).toHaveBeenCalled())
    onState(stateOf([]))
    onState(stateOf([project('/p/alfa', { running: false })]))
    flushSync()
    resolveOpen({ port: 41777, url: 'http://127.0.0.1:41777/' })
    await new Promise((r) => setTimeout(r, 0))
    flushSync()
    expect(frames()).toHaveLength(0)
    expect(text()).not.toContain('Spúšťam server projektu')
  })
})
