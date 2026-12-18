import { describe, it, expect, vi } from 'vitest'
import { APP_MSG } from '$lib/embed'
import { handleFrameMessage, type ClipboardApi } from './bridge'

const ORIGIN = 'http://127.0.0.1:41777'

function frame() {
  return { postMessage: vi.fn() } as unknown as MessageEventSource & { postMessage: ReturnType<typeof vi.fn> }
}

function clip(over: Partial<ClipboardApi> = {}): ClipboardApi {
  return { read: vi.fn().mockResolvedValue('hello'), write: vi.fn().mockResolvedValue(undefined), ...over }
}

describe('handleFrameMessage', () => {
  it('should answer a clipboard read to the asking frame at its origin', async () => {
    const f = frame()
    const c = clip()
    await handleFrameMessage(
      { data: { type: APP_MSG.clipboardRead, reqId: 'clip-7' }, origin: ORIGIN, source: f },
      new Map([[f, ORIGIN]]), c,
    )
    expect(f.postMessage).toHaveBeenCalledWith({ type: APP_MSG.clipboardText, reqId: 'clip-7', text: 'hello' }, ORIGIN)
  })

  it('should ignore frames it did not create', async () => {
    const stranger = frame()
    const c = clip()
    await handleFrameMessage(
      { data: { type: APP_MSG.clipboardRead, reqId: 'x' }, origin: ORIGIN, source: stranger },
      new Map(), c,
    )
    await handleFrameMessage(
      { data: { type: APP_MSG.clipboardWrite, text: 'x' }, origin: ORIGIN, source: null },
      new Map(), c,
    )
    expect(c.read).not.toHaveBeenCalled()
    expect(c.write).not.toHaveBeenCalled()
    expect(stranger.postMessage).not.toHaveBeenCalled()
  })

  it('should ignore a message whose origin differs from the frame origin', async () => {
    const f = frame()
    const c = clip()
    await handleFrameMessage(
      { data: { type: APP_MSG.clipboardRead, reqId: 'x' }, origin: 'http://127.0.0.1:9', source: f },
      new Map([[f, ORIGIN]]), c,
    )
    expect(c.read).not.toHaveBeenCalled()
    expect(f.postMessage).not.toHaveBeenCalled()
  })

  it('should write clipboard text', async () => {
    const f = frame()
    const c = clip()
    await handleFrameMessage(
      { data: { type: APP_MSG.clipboardWrite, text: 'copied' }, origin: ORIGIN, source: f },
      new Map([[f, ORIGIN]]), c,
    )
    expect(c.write).toHaveBeenCalledWith('copied')
  })

  it('should send no reply when the clipboard read fails', async () => {
    const f = frame()
    const c = clip({ read: vi.fn().mockRejectedValue(new Error('no clipboard')) })
    await handleFrameMessage(
      { data: { type: APP_MSG.clipboardRead, reqId: 'x' }, origin: ORIGIN, source: f },
      new Map([[f, ORIGIN]]), c,
    )
    expect(f.postMessage).not.toHaveBeenCalled()
  })

  it('should log a failed clipboard write with console.warn', async () => {
    const warn = vi.spyOn(console, 'warn').mockImplementation(() => {})
    try {
      const f = frame()
      const c = clip({ write: vi.fn().mockRejectedValue(new Error('denied')) })
      await handleFrameMessage(
        { data: { type: APP_MSG.clipboardWrite, text: 'x' }, origin: ORIGIN, source: f },
        new Map([[f, ORIGIN]]), c,
      )
      expect(warn).toHaveBeenCalled()
    } finally {
      warn.mockRestore()
    }
  })

  it('should ignore malformed messages', async () => {
    const f = frame()
    const c = clip()
    const frames = new Map([[f, ORIGIN]])
    for (const data of [null, 'x', { type: APP_MSG.clipboardRead }, { type: APP_MSG.clipboardWrite, text: 5 }, { type: 'other' }]) {
      await handleFrameMessage({ data, origin: ORIGIN, source: f }, frames, c)
    }
    expect(c.read).not.toHaveBeenCalled()
    expect(c.write).not.toHaveBeenCalled()
    expect(f.postMessage).not.toHaveBeenCalled()
  })

  it('should tell every other frame at its own origin to turn voice off, not the sender', async () => {
    const a = frame(), b = frame(), c = frame()
    await handleFrameMessage(
      { data: { type: APP_MSG.voiceOn }, origin: ORIGIN, source: a },
      new Map([[a, ORIGIN], [b, 'http://127.0.0.1:41778'], [c, 'http://localhost:41779']]), clip(),
    )
    expect(a.postMessage).not.toHaveBeenCalled()
    expect(b.postMessage).toHaveBeenCalledWith({ type: APP_MSG.voiceOff }, 'http://127.0.0.1:41778')
    expect(c.postMessage).toHaveBeenCalledWith({ type: APP_MSG.voiceOff }, 'http://localhost:41779')
  })

  it('should ignore a voice-on from a frame it did not create or at a wrong origin', async () => {
    const f = frame(), other = frame()
    const frames = new Map([[f, ORIGIN]])
    await handleFrameMessage({ data: { type: APP_MSG.voiceOn }, origin: ORIGIN, source: other }, frames, clip())
    await handleFrameMessage({ data: { type: APP_MSG.voiceOn }, origin: 'http://127.0.0.1:9', source: f }, frames, clip())
    expect(f.postMessage).not.toHaveBeenCalled()
    expect(other.postMessage).not.toHaveBeenCalled()
  })
})
