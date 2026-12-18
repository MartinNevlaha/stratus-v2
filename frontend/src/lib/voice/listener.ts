// Continuous listening through Web Audio: cuts the microphone stream into one WAV per spoken
// utterance, by volume and silence. Speech is a frame whose RMS rises above an adaptive noise floor.

import { encodeWav } from '../wav'

const MIN_SPEECH_RMS = 0.015
const FLOOR_FACTOR = 3
const FLOOR_ALPHA = 0.05
// The floor falls faster than it rises, so a loud first frame (warm-up pop, the click) costs ~3 frames.
const FLOOR_FALL_ALPHA = 0.5
// A capped utterance is noise: the floor restarts from its quietest frames.
const CAP_FLOOR_PERCENTILE = 0.1
const PRE_ROLL_MS = 300
const MIN_SPEECH_MS = 400
const MAX_UTTERANCE_MS = 30000
const FRAME_SAMPLES = 2048

interface Frame {
  data: Float32Array
  rms: number
}

export interface Listener {
  mute(on: boolean): void
  level(): number
  stop(): Promise<void>
}

export interface ListenerOpts {
  silenceMs: number
  onUtterance(wav: Blob): void
}

export function startListener(stream: MediaStream, opts: ListenerOpts): Listener {
  let ctx: AudioContext | undefined
  let source: MediaStreamAudioSourceNode
  let processor: ScriptProcessorNode
  let muted = false
  let level = 0
  // The noise floor starts at the first frame heard, so steady background noise is not speech.
  let floor: number | undefined
  let preRoll: Frame[] = []
  let utterance: Frame[] = []
  let speechMs = 0
  let quietMs = 0
  let totalMs = 0

  const resetUtterance = () => {
    utterance = []
    speechMs = 0
    quietMs = 0
    totalMs = 0
  }

  const finish = (sampleRate: number) => {
    const enough = speechMs >= MIN_SPEECH_MS
    const frames = utterance
    // 30 s of sound without a pause of silenceMs is noise, not speech: learn it as the new floor.
    if (quietMs < opts.silenceMs) {
      const levels = frames.map((f) => f.rms).sort((a, b) => a - b)
      floor = levels[Math.floor((levels.length - 1) * CAP_FLOOR_PERCENTILE)]
    }
    resetUtterance()
    if (enough) {
      const blob = new Blob([encodeWav(frames.map((f) => f.data), sampleRate)], { type: 'audio/wav' })
      opts.onUtterance(blob)
    }
  }

  const onFrame = (data: Float32Array, sampleRate: number) => {
    let sum = 0
    for (let i = 0; i < data.length; i++) sum += data[i] * data[i]
    const rms = data.length ? Math.sqrt(sum / data.length) : 0
    level = rms
    floor ??= rms
    const speech = rms > Math.max(MIN_SPEECH_RMS, FLOOR_FACTOR * floor)
    if (!speech) floor += (rms < floor ? FLOOR_FALL_ALPHA : FLOOR_ALPHA) * (rms - floor)

    const frame = { data, rms }
    const frameMs = (data.length / sampleRate) * 1000
    if (utterance.length === 0) {
      if (!speech) {
        preRoll.push(frame)
        // Whole frames covering at least the pre-roll time.
        while (preRoll.length > 1 && (preRoll.length - 1) * frameMs >= PRE_ROLL_MS) preRoll.shift()
        return
      }
      utterance = [...preRoll]
      totalMs = preRoll.length * frameMs
      preRoll = []
    }
    utterance.push(frame)
    totalMs += frameMs
    if (speech) {
      speechMs += frameMs
      quietMs = 0
    } else {
      quietMs += frameMs
    }
    if (quietMs >= opts.silenceMs || totalMs >= MAX_UTTERANCE_MS) finish(sampleRate)
  }

  try {
    try {
      ctx = new AudioContext({ sampleRate: 16000 })
    } catch {
      ctx = new AudioContext()
    }
    if (ctx.state === 'suspended') {
      ctx.resume().catch((e: unknown) => {
        console.warn('listener: resume audio context failed', e)
      })
    }
    const sampleRate = ctx.sampleRate
    source = ctx.createMediaStreamSource(stream)
    // Deprecated, but works in WebKitGTK without loading an AudioWorklet module.
    processor = ctx.createScriptProcessor(FRAME_SAMPLES, 1, 1)
    processor.onaudioprocess = (e) => {
      if (muted) return
      onFrame(new Float32Array(e.inputBuffer.getChannelData(0)), sampleRate)
    }
    source.connect(processor)
    processor.connect(ctx.destination)
  } catch (e) {
    // Release the microphone: the caller never gets a listener to stop.
    stream.getTracks().forEach((t) => t.stop())
    ctx?.close().catch((closeErr: unknown) => {
      console.warn('listener: close audio context failed', closeErr)
    })
    throw e
  }
  const audio = ctx

  return {
    mute(on) {
      muted = on
      if (on) {
        // Whatever was heard before the mute is not part of the next utterance.
        preRoll = []
        resetUtterance()
        level = 0
      }
    },
    level: () => level,
    async stop() {
      processor.onaudioprocess = null
      processor.disconnect()
      source.disconnect()
      stream.getTracks().forEach((t) => t.stop())
      preRoll = []
      resetUtterance()
      await audio.close()
    },
  }
}
