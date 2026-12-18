import { describe, it, expect, vi, afterEach } from 'vitest'
import { APP_MSG, createAppChannel, isLoopbackOrigin, readClipboard, writeClipboard } from './embed'
import type { ChannelWindow } from './embed'

const PARENT = 'http://127.0.0.1:50123'

function fakeWindow() {
  const parent = { postMessage: vi.fn() }
  const listeners = new Set<(e: MessageEvent) => void>()
  const win: ChannelWindow = {
    parent,
    addEventListener: (_t, fn) => { listeners.add(fn) },
    removeEventListener: (_t, fn) => { listeners.delete(fn) },
  }
  const deliver = (data: unknown, origin = PARENT, source: unknown = parent) => {
    const e = { data, origin, source } as unknown as MessageEvent
    for (const fn of [...listeners]) fn(e)
  }
  return { win, parent, deliver }
}

afterEach(() => { vi.useRealTimers() })

describe('isLoopbackOrigin', () => {
  it('should accept 127.0.0.1 and localhost http origins and reject others', () => {
    expect(isLoopbackOrigin('http://127.0.0.1:41777')).toBe(true)
    expect(isLoopbackOrigin('http://localhost:5173')).toBe(true)
    expect(isLoopbackOrigin('https://127.0.0.1:1')).toBe(false)
    expect(isLoopbackOrigin('http://evil.example')).toBe(false)
    expect(isLoopbackOrigin('wails://localhost')).toBe(false)
    expect(isLoopbackOrigin('http://127.0.0.1')).toBe(false)
    expect(isLoopbackOrigin('http://127.0.0.1:0')).toBe(false)
    expect(isLoopbackOrigin('http://127.0.0.1:65536')).toBe(false)
    expect(isLoopbackOrigin('http://127.0.0.1:80/')).toBe(false)
    expect(isLoopbackOrigin('http://127.0.0.1:80/x')).toBe(false)
    expect(isLoopbackOrigin('http://127.0.0.1.evil.example:80')).toBe(false)
  })
})

describe('createAppChannel', () => {
  it('should not create a channel for a non-loopback parent', () => {
    const { win } = fakeWindow()
    expect(createAppChannel(win, 'http://evil.example:80')).toBeNull()
    expect(createAppChannel(win, null)).toBeNull()
  })

  it('should resolve a clipboard request when the app answers with the same reqId', async () => {
    const { win, parent, deliver } = fakeWindow()
    const ch = createAppChannel(win, PARENT)!
    const p = ch.requestClipboard()
    expect(parent.postMessage).toHaveBeenCalledTimes(1)
    const [msg, target] = parent.postMessage.mock.calls[0]
    expect(target).toBe(PARENT)
    expect(msg.type).toBe(APP_MSG.clipboardRead)
    deliver({ type: APP_MSG.clipboardText, reqId: 'other', text: 'wrong' })
    deliver({ type: APP_MSG.clipboardText, reqId: msg.reqId, text: 'hello' })
    deliver({ type: APP_MSG.clipboardText, reqId: msg.reqId, text: 'again' })
    await expect(p).resolves.toBe('hello')
  })

  it('should reject a clipboard request after 3000 ms and ignore a late answer', async () => {
    vi.useFakeTimers()
    const { win, parent, deliver } = fakeWindow()
    const ch = createAppChannel(win, PARENT)!
    const p = ch.requestClipboard()
    const assertion = expect(p).rejects.toThrow('clipboard request timed out')
    await vi.advanceTimersByTimeAsync(3000)
    await assertion
    deliver({ type: APP_MSG.clipboardText, reqId: parent.postMessage.mock.calls[0][0].reqId, text: 'late' })
  })

  it('should post clipboard writes to the parent origin', () => {
    const { win, parent } = fakeWindow()
    createAppChannel(win, PARENT)!.writeClipboard('copied')
    expect(parent.postMessage).toHaveBeenCalledWith({ type: APP_MSG.clipboardWrite, text: 'copied' }, PARENT)
  })

  it('should ignore messages from other origins', async () => {
    vi.useFakeTimers()
    const { win, parent, deliver } = fakeWindow()
    const ch = createAppChannel(win, PARENT)!
    const cb = vi.fn()
    ch.onShowTerminal(cb)
    const p = ch.requestClipboard()
    const reqId = parent.postMessage.mock.calls[0][0].reqId
    const assertion = expect(p).rejects.toThrow('clipboard request timed out')
    deliver({ type: APP_MSG.clipboardText, reqId, text: 'x' }, 'http://127.0.0.1:9999')
    deliver({ type: APP_MSG.clipboardText, reqId, text: 'x' }, PARENT, { postMessage: vi.fn() })
    deliver({ type: APP_MSG.showTerminal, id: 't1' }, 'http://evil.example:80')
    deliver({ type: APP_MSG.showTerminal, id: 't1' }, PARENT, {})
    expect(cb).not.toHaveBeenCalled()
    await vi.advanceTimersByTimeAsync(3000)
    await assertion
  })

  it('should deliver show-terminal ids from the app', () => {
    const { win, deliver } = fakeWindow()
    const ch = createAppChannel(win, PARENT)!
    const cb = vi.fn()
    const off = ch.onShowTerminal(cb)
    deliver({ type: APP_MSG.showTerminal, id: 't1' })
    deliver({ type: APP_MSG.showTerminal, id: 42 })
    deliver('junk')
    deliver(null)
    expect(cb).toHaveBeenCalledTimes(1)
    expect(cb).toHaveBeenCalledWith('t1')
    off()
    deliver({ type: APP_MSG.showTerminal, id: 't2' })
    expect(cb).toHaveBeenCalledTimes(1)
  })
})

describe('voice mode messages', () => {
  it('should post voice-on to the parent origin', () => {
    const { win, parent } = fakeWindow()
    createAppChannel(win, PARENT)!.voiceOn()
    expect(parent.postMessage).toHaveBeenCalledWith({ type: APP_MSG.voiceOn }, PARENT)
  })

  it('should call the voice-off callback for a voice-off from the loopback parent', () => {
    const { win, deliver } = fakeWindow()
    const ch = createAppChannel(win, PARENT)!
    const cb = vi.fn()
    const off = ch.onVoiceOff(cb)
    deliver({ type: APP_MSG.voiceOff })
    expect(cb).toHaveBeenCalledTimes(1)
    off()
    deliver({ type: APP_MSG.voiceOff })
    expect(cb).toHaveBeenCalledTimes(1)
  })

  it('should ignore a voice-off from another origin or another window', () => {
    const { win, deliver } = fakeWindow()
    const ch = createAppChannel(win, PARENT)!
    const cb = vi.fn()
    ch.onVoiceOff(cb)
    deliver({ type: APP_MSG.voiceOff }, 'http://evil.example:80')
    deliver({ type: APP_MSG.voiceOff }, 'http://127.0.0.1:9999')
    deliver({ type: APP_MSG.voiceOff }, PARENT, { postMessage: vi.fn() })
    expect(cb).not.toHaveBeenCalled()
  })
})

describe('readClipboard', () => {
  it('should return the clipboard text when readText works', async () => {
    const clip = { readText: vi.fn().mockResolvedValue('local') }
    await expect(readClipboard(clip, null)).resolves.toBe('local')
  })

  it('should fall back to the app when readText rejects', async () => {
    const clip = { readText: vi.fn().mockRejectedValue(new Error('denied')) }
    const channel = { requestClipboard: vi.fn().mockResolvedValue('from app'), writeClipboard: vi.fn(), onShowTerminal: vi.fn(), voiceOn: vi.fn(), onVoiceOff: vi.fn() }
    await expect(readClipboard(clip, channel)).resolves.toBe('from app')
  })

  it('should fall back to the app when there is no Clipboard API', async () => {
    const channel = { requestClipboard: vi.fn().mockResolvedValue('from app'), writeClipboard: vi.fn(), onShowTerminal: vi.fn(), voiceOn: vi.fn(), onVoiceOff: vi.fn() }
    await expect(readClipboard(undefined, channel)).resolves.toBe('from app')
  })

  it('should rethrow when readText rejects and there is no app', async () => {
    const clip = { readText: vi.fn().mockRejectedValue(new Error('denied')) }
    await expect(readClipboard(clip, null)).rejects.toThrow('denied')
  })
})

describe('writeClipboard', () => {
  it('should not involve the app when writeText works', async () => {
    const clip = { writeText: vi.fn().mockResolvedValue(undefined) }
    const channel = { requestClipboard: vi.fn(), writeClipboard: vi.fn(), onShowTerminal: vi.fn(), voiceOn: vi.fn(), onVoiceOff: vi.fn() }
    await writeClipboard('t', clip, channel)
    expect(clip.writeText).toHaveBeenCalledWith('t')
    expect(channel.writeClipboard).not.toHaveBeenCalled()
  })

  it('should hand the text to the app when writeText rejects', async () => {
    const clip = { writeText: vi.fn().mockRejectedValue(new Error('denied')) }
    const channel = { requestClipboard: vi.fn(), writeClipboard: vi.fn(), onShowTerminal: vi.fn(), voiceOn: vi.fn(), onVoiceOff: vi.fn() }
    await writeClipboard('t', clip, channel)
    expect(channel.writeClipboard).toHaveBeenCalledWith('t')
  })

  it('should rethrow when writeText rejects and there is no app', async () => {
    const clip = { writeText: vi.fn().mockRejectedValue(new Error('denied')) }
    await expect(writeClipboard('t', clip, null)).rejects.toThrow('denied')
  })

  it('should throw when there is neither a Clipboard API nor an app', async () => {
    await expect(writeClipboard('t', undefined, null)).rejects.toThrow('Clipboard API unavailable')
  })
})
