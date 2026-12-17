import { describe, it, expect, vi, afterEach } from 'vitest'
import { encodeWav, startWavRecording } from './wav'

function ascii(view: DataView, offset: number): string {
  return String.fromCharCode(
    view.getUint8(offset),
    view.getUint8(offset + 1),
    view.getUint8(offset + 2),
    view.getUint8(offset + 3),
  )
}

describe('encodeWav', () => {
  it('should write a 44-byte RIFF header for 16 kHz mono 16-bit PCM', () => {
    const n = 5
    const buf = encodeWav([new Float32Array(n)], 16000)
    const v = new DataView(buf)
    expect(buf.byteLength).toBe(44 + 2 * n)
    expect(ascii(v, 0)).toBe('RIFF')
    expect(v.getUint32(4, true)).toBe(36 + 2 * n)
    expect(ascii(v, 8)).toBe('WAVE')
    expect(ascii(v, 12)).toBe('fmt ')
    expect(v.getUint32(16, true)).toBe(16)
    expect(v.getUint16(20, true)).toBe(1)
    expect(v.getUint16(22, true)).toBe(1)
    expect(v.getUint32(24, true)).toBe(16000)
    expect(v.getUint32(28, true)).toBe(32000)
    expect(v.getUint16(32, true)).toBe(2)
    expect(v.getUint16(34, true)).toBe(16)
    expect(ascii(v, 36)).toBe('data')
    expect(v.getUint32(40, true)).toBe(2 * n)
  })

  it('should clamp and scale samples', () => {
    const v = new DataView(encodeWav([Float32Array.of(1.5, -1.5, 0.5, 0)], 16000))
    const out = [0, 1, 2, 3].map((i) => v.getInt16(44 + 2 * i, true))
    expect(out).toEqual([32767, -32768, 16383, 0])
  })

  it('should keep chunk order', () => {
    const v = new DataView(encodeWav([Float32Array.of(0.5), Float32Array.of(-0.5)], 16000))
    expect([v.getInt16(44, true), v.getInt16(46, true)]).toEqual([16383, -16384])
  })
})

interface FakeOpts {
  state?: string
  failSource?: boolean
  failProcessor?: boolean
  resume?: () => Promise<void>
}

function fakeAudio(opts: FakeOpts = {}) {
  const close = vi.fn(() => Promise.resolve())
  const resume = vi.fn(opts.resume ?? (() => Promise.resolve()))
  class FakeAudioContext {
    state = opts.state ?? 'running'
    sampleRate = 16000
    destination = {}
    close = close
    resume = resume
    createMediaStreamSource() {
      if (opts.failSource) throw new Error('source failed')
      return { connect: vi.fn(), disconnect: vi.fn() }
    }
    createScriptProcessor() {
      if (opts.failProcessor) throw new Error('processor failed')
      return { connect: vi.fn(), disconnect: vi.fn(), onaudioprocess: null }
    }
  }
  vi.stubGlobal('AudioContext', FakeAudioContext)
  const track = { stop: vi.fn() }
  const stream = { getTracks: () => [track] } as unknown as MediaStream
  return { close, resume, track, stream }
}

describe('startWavRecording', () => {
  afterEach(() => {
    vi.unstubAllGlobals()
    vi.restoreAllMocks()
  })

  it('should stop the tracks, close the context and rethrow when a node cannot be created', () => {
    const f = fakeAudio({ failProcessor: true })
    expect(() => startWavRecording(f.stream)).toThrow('processor failed')
    expect(f.track.stop).toHaveBeenCalledTimes(1)
    expect(f.close).toHaveBeenCalledTimes(1)
  })

  it('should stop the tracks and rethrow when the context cannot be created', () => {
    const track = { stop: vi.fn() }
    const stream = { getTracks: () => [track] } as unknown as MediaStream
    vi.stubGlobal('AudioContext', function () {
      throw new Error('no audio')
    })
    expect(() => startWavRecording(stream)).toThrow('no audio')
    expect(track.stop).toHaveBeenCalledTimes(1)
  })

  it('should resume a suspended context', () => {
    const f = fakeAudio({ state: 'suspended' })
    startWavRecording(f.stream)
    expect(f.resume).toHaveBeenCalledTimes(1)
  })

  it('should not resume a running context', () => {
    const f = fakeAudio({ state: 'running' })
    startWavRecording(f.stream)
    expect(f.resume).not.toHaveBeenCalled()
  })

  it('should log instead of leaving a rejected resume unhandled', async () => {
    const warn = vi.spyOn(console, 'warn').mockImplementation(() => {})
    const f = fakeAudio({ state: 'suspended', resume: () => Promise.reject(new Error('denied')) })
    startWavRecording(f.stream)
    await Promise.resolve()
    await Promise.resolve()
    expect(warn).toHaveBeenCalledTimes(1)
  })
})
