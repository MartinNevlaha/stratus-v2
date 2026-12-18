import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'

vi.mock('../api', () => ({ speak: vi.fn() }))

import { speak } from '../api'
import { createPlayer } from './player'

const speakMock = vi.mocked(speak)

interface FakeSource {
  buffer: unknown
  connect: ReturnType<typeof vi.fn>
  start: ReturnType<typeof vi.fn>
  stop: ReturnType<typeof vi.fn>
  onended: (() => void) | null
}

function setup(onError?: (text: string) => void) {
  const sources: FakeSource[] = []
  const ctx = {
    destination: {},
    // Every decoded text lasts 2 s.
    decodeAudioData: vi.fn((bytes: ArrayBuffer) => Promise.resolve({ bytes, duration: 2 })),
    createBufferSource: vi.fn(() => {
      const s: FakeSource = {
        buffer: null,
        connect: vi.fn(),
        start: vi.fn(),
        stop: vi.fn(),
        onended: null,
      }
      sources.push(s)
      return s
    }),
  }
  const onSpeaking = vi.fn()
  const player = createPlayer(ctx as unknown as AudioContext, { onSpeaking, onError })
  return { ctx, sources, onSpeaking, player }
}

const flush = () => vi.advanceTimersByTimeAsync(0)

describe('createPlayer', () => {
  beforeEach(() => {
    vi.useFakeTimers()
    speakMock.mockReset()
    speakMock.mockImplementation((text) => Promise.resolve(new TextEncoder().encode(text).buffer as ArrayBuffer))
  })
  afterEach(() => {
    vi.useRealTimers()
    vi.restoreAllMocks()
  })

  it('should play two texts in order, one at a time', async () => {
    const { sources, player, ctx } = setup()
    player.say('one')
    player.say('two')
    await flush()
    expect(sources).toHaveLength(1)
    expect(sources[0].start).toHaveBeenCalledTimes(1)
    expect(sources[0].connect).toHaveBeenCalledWith(ctx.destination)
    expect(speakMock).toHaveBeenCalledTimes(1)

    sources[0].onended!()
    await flush()
    expect(sources).toHaveLength(2)
    expect(sources[1].start).toHaveBeenCalledTimes(1)
    expect(speakMock.mock.calls.map((c) => c[0])).toEqual(['one', 'two'])
    expect(new TextDecoder().decode((sources[1].buffer as { bytes: ArrayBuffer }).bytes)).toBe('two')
  })

  it('should call onSpeaking(true) before the first and onSpeaking(false) 300 ms after the last ends', async () => {
    const { sources, player, onSpeaking } = setup()
    player.say('one')
    expect(onSpeaking).toHaveBeenCalledWith(true)
    expect(onSpeaking).toHaveBeenCalledTimes(1)
    await flush()
    sources[0].onended!()
    await flush()
    await vi.advanceTimersByTimeAsync(299)
    expect(onSpeaking).toHaveBeenCalledTimes(1)
    await vi.advanceTimersByTimeAsync(1)
    expect(onSpeaking).toHaveBeenCalledTimes(2)
    expect(onSpeaking).toHaveBeenLastCalledWith(false)
  })

  it('should stay speaking when a text arrives during the 300 ms tail', async () => {
    const { sources, player, onSpeaking } = setup()
    player.say('one')
    await flush()
    sources[0].onended!()
    await vi.advanceTimersByTimeAsync(200)
    player.say('two')
    await flush()
    expect(sources).toHaveLength(2)
    await vi.advanceTimersByTimeAsync(1000)
    expect(onSpeaking).toHaveBeenCalledTimes(1)
    expect(onSpeaking).toHaveBeenCalledWith(true)
  })

  it('should stay muted through a failed text and continue with the next one', async () => {
    const warn = vi.spyOn(console, 'warn').mockImplementation(() => {})
    speakMock.mockRejectedValueOnce(new Error('speech down'))
    const { sources, player, onSpeaking } = setup()
    player.say('bad')
    player.say('good')
    await flush()
    expect(onSpeaking.mock.calls).toEqual([[true]])
    expect(warn).toHaveBeenCalledTimes(1)
    expect(sources).toHaveLength(1)
    expect(sources[0].start).toHaveBeenCalledTimes(1)
    expect(speakMock.mock.calls.map((c) => c[0])).toEqual(['bad', 'good'])
  })

  it('should keep the 300 ms tail when the text after a played one fails', async () => {
    vi.spyOn(console, 'warn').mockImplementation(() => {})
    const { sources, player, onSpeaking } = setup()
    player.say('one')
    speakMock.mockRejectedValueOnce(new Error('speech down'))
    player.say('bad')
    await flush()
    sources[0].onended!()
    await flush()
    expect(onSpeaking.mock.calls).toEqual([[true]])
    await vi.advanceTimersByTimeAsync(299)
    expect(onSpeaking).toHaveBeenCalledTimes(1)
    await vi.advanceTimersByTimeAsync(1)
    expect(onSpeaking).toHaveBeenLastCalledWith(false)
  })

  it('should report the text whose speech failed through onError', async () => {
    vi.spyOn(console, 'warn').mockImplementation(() => {})
    speakMock.mockRejectedValueOnce(new Error('speech down'))
    const onError = vi.fn()
    const { player } = setup(onError)
    player.say('bad')
    player.say('good')
    await flush()
    expect(onError).toHaveBeenCalledTimes(1)
    expect(onError).toHaveBeenCalledWith('bad')
  })

  it('should give up a playback that never ends 1 s after its length, report it and go on', async () => {
    const onError = vi.fn()
    const { sources, player, onSpeaking } = setup(onError)
    player.say('stuck')
    player.say('next')
    await flush()
    await vi.advanceTimersByTimeAsync(2999)
    expect(sources[0].stop).not.toHaveBeenCalled()
    expect(onError).not.toHaveBeenCalled()
    await vi.advanceTimersByTimeAsync(1)
    expect(sources[0].stop).toHaveBeenCalledTimes(1)
    expect(onError).toHaveBeenCalledWith('stuck')
    expect(sources).toHaveLength(2)
    expect(sources[1].start).toHaveBeenCalledTimes(1)

    sources[1].onended!()
    await flush()
    await vi.advanceTimersByTimeAsync(300)
    expect(onSpeaking).toHaveBeenLastCalledWith(false)
  })

  it('should not stop or report a playback that ended in time', async () => {
    const onError = vi.fn()
    const { sources, player } = setup(onError)
    player.say('one')
    await flush()
    sources[0].onended!()
    await vi.advanceTimersByTimeAsync(5000)
    expect(sources[0].stop).not.toHaveBeenCalled()
    expect(onError).not.toHaveBeenCalled()
  })

  it('should clear the queue and stop the current source on stop', async () => {
    const { sources, player, onSpeaking } = setup()
    player.say('one')
    player.say('two')
    await flush()
    player.stop()
    expect(sources[0].stop).toHaveBeenCalledTimes(1)
    expect(onSpeaking).toHaveBeenLastCalledWith(false)
    await vi.advanceTimersByTimeAsync(1000)
    expect(sources).toHaveLength(1)
    expect(speakMock).toHaveBeenCalledTimes(1)
  })

  it('should not play a text whose speech arrives after stop', async () => {
    const { sources, player } = setup()
    let resolve!: (b: ArrayBuffer) => void
    speakMock.mockReturnValueOnce(new Promise<ArrayBuffer>((r) => (resolve = r)))
    player.say('late')
    await flush()
    player.stop()
    resolve(new ArrayBuffer(4))
    await flush()
    expect(sources).toHaveLength(0)
  })

  it('should play again after stop', async () => {
    const { sources, player } = setup()
    player.say('one')
    await flush()
    player.stop()
    player.say('again')
    await flush()
    expect(sources).toHaveLength(2)
    expect(sources[1].start).toHaveBeenCalledTimes(1)
  })
})
