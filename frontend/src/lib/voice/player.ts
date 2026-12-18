// Reads reply texts aloud one after another through the AudioContext it is given.
// The context is created in the user's click, so WebKit lets it play.

import { speak } from '../api'

// The microphone stays muted for this long after the last sound, so the room echo is not heard.
const TAIL_MS = 300
// A playback that never ends (a suspended context, a lost device) is given up this long after
// its audio's length, so the microphone is not muted for good.
const END_GRACE_MS = 1000

export interface Player {
  say(text: string): void
  stop(): void
}

export interface PlayerOpts {
  onSpeaking(on: boolean): void
  // A text that could not be read aloud.
  onError?(text: string): void
}

export function createPlayer(ctx: AudioContext, opts: PlayerOpts): Player {
  let queue: string[] = []
  let running = false
  let speaking = false
  let generation = 0
  let tail: ReturnType<typeof setTimeout> | undefined
  let current: { source: AudioBufferSourceNode; done: () => void } | undefined

  const setSpeaking = (on: boolean) => {
    if (speaking === on) return
    speaking = on
    opts.onSpeaking(on)
  }

  // Resolves true when the audio ended (or the player stopped it), false when it was given up.
  const play = (buffer: AudioBuffer) =>
    new Promise<boolean>((resolve) => {
      const source = ctx.createBufferSource()
      source.buffer = buffer
      source.connect(ctx.destination)
      const giveUp = setTimeout(() => {
        source.onended = null
        source.stop()
        resolve(false)
      }, buffer.duration * 1000 + END_GRACE_MS)
      const done = () => {
        clearTimeout(giveUp)
        resolve(true)
      }
      current = { source, done }
      source.onended = done
      source.start()
    })

  const run = async () => {
    running = true
    const gen = generation
    while (queue.length > 0 && gen === generation) {
      const text = queue.shift() as string
      let buffer: AudioBuffer
      try {
        buffer = await ctx.decodeAudioData(await speak(text))
      } catch (e) {
        console.warn('voice player: speech failed', e)
        // The microphone stays muted: the tail after the run unmutes it once the echo is gone.
        if (gen === generation) opts.onError?.(text)
        continue
      }
      if (gen !== generation) break
      setSpeaking(true)
      const ended = await play(buffer)
      current = undefined
      if (!ended && gen === generation) opts.onError?.(text)
    }
    if (gen !== generation) return
    running = false
    if (speaking) {
      tail = setTimeout(() => {
        tail = undefined
        setSpeaking(false)
      }, TAIL_MS)
    }
  }

  return {
    say(text) {
      clearTimeout(tail)
      tail = undefined
      queue.push(text)
      // The microphone is muted from the moment a text is queued, not once its audio arrives.
      setSpeaking(true)
      if (!running) void run()
    },
    stop() {
      generation++
      queue = []
      running = false
      clearTimeout(tail)
      tail = undefined
      if (current) {
        current.source.onended = null
        current.source.stop()
        current.done()
        current = undefined
      }
      setSpeaking(false)
    },
  }
}
