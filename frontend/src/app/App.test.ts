// @vitest-environment jsdom
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { flushSync, mount, unmount } from 'svelte'
import { APP_MSG } from '$lib/embed'
import type { AppState, ProjectView } from './appApi'

const api = vi.hoisted(() => ({
  getState: vi.fn(),
  subscribe: vi.fn(),
  openProject: vi.fn(),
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

  it('should list a restart error until the next run', async () => {
    await start(stateOf([project('/p/alfa', { outdated: true, version: '' })]))
    expect(text()).toContain('alfa (neznáma verzia)')
    api.restartServer.mockRejectedValueOnce(new Error('too old'))
    ;[...target.querySelectorAll('button')].find((b) => b.textContent === 'Reštartovať servery')!.click()
    await vi.waitFor(() => expect(text()).toContain('alfa: too old'))
  })
})
