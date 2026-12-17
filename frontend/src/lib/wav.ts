// WAV recording through Web Audio. WebKitGTK has no usable WebM MediaRecorder,
// so dictation captures raw PCM and uploads a WAV file instead.

const HEADER_BYTES = 44

function writeAscii(view: DataView, offset: number, text: string) {
  for (let i = 0; i < text.length; i++) view.setUint8(offset + i, text.charCodeAt(i))
}

// Encodes mono 16-bit PCM with a 44-byte RIFF header.
export function encodeWav(chunks: Float32Array[], sampleRate: number): ArrayBuffer {
  const total = chunks.reduce((n, c) => n + c.length, 0)
  const dataBytes = total * 2
  const buf = new ArrayBuffer(HEADER_BYTES + dataBytes)
  const view = new DataView(buf)

  writeAscii(view, 0, 'RIFF')
  view.setUint32(4, 36 + dataBytes, true)
  writeAscii(view, 8, 'WAVE')
  writeAscii(view, 12, 'fmt ')
  view.setUint32(16, 16, true)
  view.setUint16(20, 1, true) // PCM
  view.setUint16(22, 1, true) // mono
  view.setUint32(24, sampleRate, true)
  view.setUint32(28, sampleRate * 2, true) // byte rate
  view.setUint16(32, 2, true) // block align
  view.setUint16(34, 16, true) // bits per sample
  writeAscii(view, 36, 'data')
  view.setUint32(40, dataBytes, true)

  let offset = HEADER_BYTES
  for (const chunk of chunks) {
    for (let i = 0; i < chunk.length; i++) {
      const s = Math.max(-1, Math.min(1, chunk[i]))
      view.setInt16(offset, s < 0 ? s * 0x8000 : s * 0x7fff, true)
      offset += 2
    }
  }
  return buf
}

export interface WavRecorder {
  level(): number
  stop(): Promise<Blob>
}

export function startWavRecording(stream: MediaStream): WavRecorder {
  let ctx: AudioContext | undefined
  let source: MediaStreamAudioSourceNode
  let processor: ScriptProcessorNode
  const chunks: Float32Array[] = []
  let level = 0

  try {
    try {
      ctx = new AudioContext({ sampleRate: 16000 })
    } catch {
      ctx = new AudioContext()
    }
    // The context is created after the getUserMedia await, outside the click's
    // user gesture, so WebKit may leave it suspended (no audio callbacks).
    if (ctx.state === 'suspended') {
      ctx.resume().catch((e: unknown) => {
        console.warn('wav: resume audio context failed', e)
      })
    }
    source = ctx.createMediaStreamSource(stream)
    // Deprecated, but works in WebKitGTK without loading an AudioWorklet module.
    processor = ctx.createScriptProcessor(4096, 1, 1)
    processor.onaudioprocess = (e) => {
      const data = new Float32Array(e.inputBuffer.getChannelData(0))
      chunks.push(data)
      let sum = 0
      for (let i = 0; i < data.length; i++) sum += data[i] * data[i]
      level = data.length ? Math.sqrt(sum / data.length) : 0
    }
    source.connect(processor)
    processor.connect(ctx.destination)
  } catch (e) {
    // Release the microphone: the caller never gets a recorder to stop.
    stream.getTracks().forEach((t) => t.stop())
    ctx?.close().catch((closeErr: unknown) => {
      console.warn('wav: close audio context failed', closeErr)
    })
    throw e
  }
  const audio = ctx

  return {
    level: () => level,
    async stop() {
      processor.onaudioprocess = null
      processor.disconnect()
      source.disconnect()
      stream.getTracks().forEach((t) => t.stop())
      const sampleRate = audio.sampleRate
      await audio.close()
      return new Blob([encodeWav(chunks, sampleRate)], { type: 'audio/wav' })
    },
  }
}
