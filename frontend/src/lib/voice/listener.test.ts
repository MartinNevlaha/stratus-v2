import { describe, it, expect, vi, afterEach } from 'vitest'
import { startListener } from './listener'

const RATE = 16000
const FRAME = 2048
const FRAME_MS = (FRAME / RATE) * 1000 // 128 ms

type Handler = ((e: { inputBuffer: { getChannelData(c: number): Float32Array } }) => void) | null

function setup() {
  let processor: { onaudioprocess: Handler; connect: () => void; disconnect: () => void } | undefined
  const close = vi.fn(() => Promise.resolve())
  class FakeAudioContext {
    state = 'running'
    sampleRate = RATE
    destination = {}
    close = close
    resume = vi.fn(() => Promise.resolve())
    createMediaStreamSource() {
      return { connect: vi.fn(), disconnect: vi.fn() }
    }
    createScriptProcessor() {
      processor = { connect: vi.fn(), disconnect: vi.fn(), onaudioprocess: null }
      return processor
    }
  }
  vi.stubGlobal('AudioContext', FakeAudioContext)
  const track = { stop: vi.fn() }
  const stream = { getTracks: () => [track] } as unknown as MediaStream
  const wavs: Blob[] = []
  return { close, track, stream, wavs, feedFrame: (rms: number) => feed(processor, rms) }
}

// A constant-amplitude frame has an RMS equal to the amplitude.
function feed(processor: { onaudioprocess: Handler } | undefined, rms: number) {
  const data = new Float32Array(FRAME).fill(rms)
  processor!.onaudioprocess!({ inputBuffer: { getChannelData: () => data } })
}

function frames(n: number, rms: number, f: (rms: number) => void) {
  for (let i = 0; i < n; i++) f(rms)
}

const msToFrames = (ms: number) => Math.ceil(ms / FRAME_MS)

async function wavSamples(blob: Blob): Promise<number> {
  return ((await blob.arrayBuffer()).byteLength - 44) / 2
}

describe('startListener', () => {
  afterEach(() => {
    vi.unstubAllGlobals()
    vi.restoreAllMocks()
  })

  it('should emit one utterance after speech followed by silenceMs of quiet', async () => {
    const t = setup()
    startListener(t.stream, { silenceMs: 800, onUtterance: (w) => t.wavs.push(w) })
    frames(10, 0.001, t.feedFrame)
    frames(msToFrames(1000), 0.2, t.feedFrame)
    frames(msToFrames(900), 0.001, t.feedFrame)
    expect(t.wavs).toHaveLength(1)
    expect(t.wavs[0].type).toBe('audio/wav')
    // 3 pre-roll frames (384 ms) + 8 speech frames + 7 quiet frames that make up 800 ms of silence.
    expect(await wavSamples(t.wavs[0])).toBe((3 + 8 + 7) * FRAME)
  })

  it('should not emit before the silence is long enough', () => {
    const t = setup()
    startListener(t.stream, { silenceMs: 800, onUtterance: (w) => t.wavs.push(w) })
    frames(10, 0.001, t.feedFrame)
    frames(msToFrames(1000), 0.2, t.feedFrame)
    frames(msToFrames(600), 0.001, t.feedFrame)
    expect(t.wavs).toHaveLength(0)
  })

  it('should drop an utterance with under 400 ms of speech', () => {
    const t = setup()
    startListener(t.stream, { silenceMs: 800, onUtterance: (w) => t.wavs.push(w) })
    frames(10, 0.001, t.feedFrame)
    frames(2, 0.2, t.feedFrame) // 256 ms
    frames(msToFrames(900), 0.001, t.feedFrame)
    expect(t.wavs).toHaveLength(0)
  })

  it('should keep an utterance with 400 ms of speech or more', () => {
    const t = setup()
    startListener(t.stream, { silenceMs: 800, onUtterance: (w) => t.wavs.push(w) })
    frames(10, 0.001, t.feedFrame)
    frames(msToFrames(400), 0.2, t.feedFrame)
    frames(msToFrames(900), 0.001, t.feedFrame)
    expect(t.wavs).toHaveLength(1)
  })

  it('should cut an utterance at 30 s', async () => {
    const t = setup()
    startListener(t.stream, { silenceMs: 800, onUtterance: (w) => t.wavs.push(w) })
    frames(10, 0.001, t.feedFrame)
    frames(msToFrames(31000), 0.2, t.feedFrame)
    expect(t.wavs.length).toBeGreaterThanOrEqual(1)
    const seconds = (await wavSamples(t.wavs[0])) / RATE
    expect(seconds).toBeGreaterThanOrEqual(30)
    expect(seconds).toBeLessThan(30.2)
  })

  it('should adapt to a steady noise floor', () => {
    const t = setup()
    startListener(t.stream, { silenceMs: 800, onUtterance: (w) => t.wavs.push(w) })
    frames(msToFrames(2000), 0.02, t.feedFrame)
    frames(msToFrames(1500), 0.02, t.feedFrame)
    expect(t.wavs).toHaveLength(0)
    frames(msToFrames(1000), 0.2, t.feedFrame)
    frames(msToFrames(900), 0.02, t.feedFrame)
    expect(t.wavs).toHaveLength(1)
  })

  it('should hear speech soon after a loud first frame', () => {
    const t = setup()
    startListener(t.stream, { silenceMs: 800, onUtterance: (w) => t.wavs.push(w) })
    t.feedFrame(0.2) // mic warm-up pop or the toggle click
    frames(4, 0.001, t.feedFrame) // 512 ms
    frames(msToFrames(1000), 0.2, t.feedFrame)
    frames(msToFrames(900), 0.001, t.feedFrame)
    expect(t.wavs).toHaveLength(1)
  })

  it('should emit at most one capped utterance when the noise steps up and stays', () => {
    const t = setup()
    startListener(t.stream, { silenceMs: 800, onUtterance: (w) => t.wavs.push(w) })
    frames(10, 0.001, t.feedFrame)
    frames(msToFrames(70000), 0.05, t.feedFrame)
    expect(t.wavs).toHaveLength(1)
  })

  it('should still hear speech over a noise step after the capped utterance', () => {
    const t = setup()
    startListener(t.stream, { silenceMs: 800, onUtterance: (w) => t.wavs.push(w) })
    frames(10, 0.001, t.feedFrame)
    frames(msToFrames(31000), 0.05, t.feedFrame)
    expect(t.wavs).toHaveLength(1)
    frames(msToFrames(1000), 0.5, t.feedFrame)
    frames(msToFrames(900), 0.05, t.feedFrame)
    expect(t.wavs).toHaveLength(2)
  })

  it('should discard frames while muted', () => {
    const t = setup()
    const l = startListener(t.stream, { silenceMs: 800, onUtterance: (w) => t.wavs.push(w) })
    frames(10, 0.001, t.feedFrame)
    l.mute(true)
    frames(msToFrames(1000), 0.2, t.feedFrame)
    frames(msToFrames(900), 0.001, t.feedFrame)
    expect(t.wavs).toHaveLength(0)
  })

  it('should drop the utterance in progress when muted and listen again after unmute', () => {
    const t = setup()
    const l = startListener(t.stream, { silenceMs: 800, onUtterance: (w) => t.wavs.push(w) })
    frames(10, 0.001, t.feedFrame)
    frames(msToFrames(1000), 0.2, t.feedFrame)
    l.mute(true)
    frames(msToFrames(900), 0.001, t.feedFrame)
    l.mute(false)
    frames(msToFrames(900), 0.001, t.feedFrame)
    expect(t.wavs).toHaveLength(0)
    frames(msToFrames(1000), 0.2, t.feedFrame)
    frames(msToFrames(900), 0.001, t.feedFrame)
    expect(t.wavs).toHaveLength(1)
  })

  it('should report the level of the last frame and zero while muted', () => {
    const t = setup()
    const l = startListener(t.stream, { silenceMs: 800, onUtterance: () => {} })
    t.feedFrame(0.1)
    expect(l.level()).toBeCloseTo(0.1, 5)
    l.mute(true)
    t.feedFrame(0.1)
    expect(l.level()).toBe(0)
  })

  it('should stop the tracks and close the context on stop', async () => {
    const t = setup()
    const l = startListener(t.stream, { silenceMs: 800, onUtterance: (w) => t.wavs.push(w) })
    await l.stop()
    expect(t.track.stop).toHaveBeenCalledTimes(1)
    expect(t.close).toHaveBeenCalledTimes(1)
  })

  it('should stop the tracks and rethrow when a node cannot be created', () => {
    const track = { stop: vi.fn() }
    const stream = { getTracks: () => [track] } as unknown as MediaStream
    const close = vi.fn(() => Promise.resolve())
    vi.stubGlobal(
      'AudioContext',
      class {
        state = 'running'
        sampleRate = RATE
        close = close
        createMediaStreamSource() {
          throw new Error('source failed')
        }
      },
    )
    expect(() => startListener(stream, { silenceMs: 800, onUtterance: () => {} })).toThrow('source failed')
    expect(track.stop).toHaveBeenCalledTimes(1)
    expect(close).toHaveBeenCalledTimes(1)
  })
})
