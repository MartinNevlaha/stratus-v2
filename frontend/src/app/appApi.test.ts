// @vitest-environment jsdom
import { describe, it, expect, vi, afterEach } from 'vitest'
import { getState, openFolder, pickFolder, removeProject, restartServer } from './appApi'

function reply(status: number, body?: unknown): Response {
  return new Response(body === undefined ? null : JSON.stringify(body), { status })
}

afterEach(() => {
  vi.unstubAllGlobals()
  history.replaceState(null, '', '/')
})

describe('appApi', () => {
  it('should send the token from the page url as a header and keep it in the url', async () => {
    history.replaceState(null, '', '/?t=abc')
    const fetchMock = vi.fn().mockResolvedValue(reply(200, { projects: [] }))
    vi.stubGlobal('fetch', fetchMock)
    await getState()
    const init = fetchMock.mock.calls[0][1] as RequestInit
    expect((init.headers as Record<string, string>)['X-Stratus-App-Token']).toBe('abc')
    expect(location.search).toBe('?t=abc')
  })

  it('should throw the JSON error text of a failed request', async () => {
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue(reply(409, { error: 'too old' })))
    await expect(restartServer('/p')).rejects.toThrow('too old')
  })

  it('should throw HTTP status when the error has no text', async () => {
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue(reply(500)))
    await expect(removeProject('/p')).rejects.toThrow('HTTP 500')
  })

  it('should ask the app to open the project folder', async () => {
    const fetchMock = vi.fn().mockResolvedValue(reply(204))
    vi.stubGlobal('fetch', fetchMock)
    await openFolder('/p/x')
    const [path, init] = fetchMock.mock.calls[0]
    expect(path).toBe('/api/projects/folder')
    expect(init.method).toBe('POST')
    expect(init.body).toBe('{"root":"/p/x"}')
  })

  it('should return null from pickFolder on 204', async () => {
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue(reply(204)))
    expect(await pickFolder()).toBeNull()
  })

  it('should return the picked folder', async () => {
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue(reply(200, { root: '/p/x' })))
    expect(await pickFolder()).toBe('/p/x')
  })
})
