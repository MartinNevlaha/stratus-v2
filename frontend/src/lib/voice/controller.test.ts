// @vitest-environment jsdom
import { describe, it, expect, vi, beforeEach, afterEach, type Mock } from 'vitest'

const embed = vi.hoisted(() => ({ channel: null as null | { voiceOn: () => void; onVoiceOff: (cb: () => void) => () => void } }))
vi.mock('../embed', () => ({ appChannel: () => embed.channel }))
vi.mock('./listener', () => ({ startListener: vi.fn() }))
vi.mock('./player', () => ({ createPlayer: vi.fn() }))

import { startListener, type ListenerOpts } from './listener'
import { createPlayer, type PlayerOpts } from './player'
import { voiceMode, type VoiceTerminal } from './controller.svelte'
import { wsClient } from '../ws'
import { appState } from '../store.svelte'
import type { SessionInfo, TerminalInfo } from '../terminals'
import type { Flow, Wait } from '../types'

const emit = (type: string, payload?: unknown) =>
  (wsClient as unknown as { emit(m: { type: string; payload?: unknown }): void }).emit({ type, payload })

function session(over: Partial<SessionInfo> = {}): SessionInfo {
  return {
    session_id: 's1', terminal_id: 'lead-1', state: 'working', waiting_type: '', message: '', error: '',
    permission_mode: 'default', started_at: '', updated_at: '', context_tokens: 0, context_size: 0, cost_usd: 0, ...over,
  }
}

function lead(id = 'lead-1', s: SessionInfo | null = session()): TerminalInfo {
  return { id, kind: 'lead', label: 'Vedenie', permission_mode: 'default', created_at: '', session: s }
}

function questionWait(over: Partial<Wait> = {}): Wait {
  return {
    id: 'q1', kind: 'question', session_id: 's1', terminal_id: 'lead-1', state: 'held', created_at: '',
    questions: [{
      question: 'Pokračovať?', header: '', multiSelect: false,
      options: [{ label: 'Áno', description: '' }, { label: 'Nie', description: '' }],
    }],
    ...over,
  }
}

function permissionWait(over: Partial<Wait> = {}): Wait {
  return {
    id: 'p1', kind: 'permission', session_id: 's1', terminal_id: 'lead-1', tool_name: 'Bash', detail: 'make test',
    state: 'terminal', created_at: '', ...over,
  }
}

function flow(over: Partial<Flow>): Flow {
  return { id: 'f1', title: 'Hlasový režim', status: 'running', lead_session: 's1', sessions: [], ...over } as Flow
}

interface Call { path: string; method: string; body?: unknown }

let calls: Call[]
// What happened, in order: fetches by path and terminal writes as keys:<data>.
let order: string[]
// transcripts: what the STT answers, one per utterance in order; null is a failed transcription.
// transcribing: while set, a transcription waits for it.
let world: {
  terminals: TerminalInfo[]
  waits: Wait[]
  transcripts: (string | null)[]
  onRecord?: () => void
  transcribing?: Promise<void>
}
// The silence_ms the voice settings answer; undefined leaves it out.
let silenceMs: number | undefined
let term: VoiceTerminal & { sent: string[]; lines: string[]; connected: boolean }
let listener: { mute: Mock; level: Mock; stop: Mock }
let listenerOpts: ListenerOpts
let player: { say: Mock; stop: Mock }
let playerOpts: PlayerOpts
let tracks: { stop: Mock }[]
let contexts: FakeAudioContext[]
let getUserMedia: Mock

class FakeAudioContext {
  state = 'suspended'
  resume = vi.fn(() => Promise.resolve())
  close = vi.fn(() => Promise.resolve())
  constructor() {
    contexts.push(this)
  }
}

async function fakeFetch(input: RequestInfo | URL, init?: RequestInit): Promise<Response> {
  const path = new URL(String(input), 'http://localhost').pathname
  const method = init?.method ?? 'GET'
  const body = typeof init?.body === 'string' ? JSON.parse(init.body) : init?.body
  calls.push({ path, method, body })
  order.push(path)
  const json = (b: unknown, status = 200) =>
    new Response(JSON.stringify(b), { status, headers: { 'Content-Type': 'application/json' } })
  switch (path) {
    case '/api/config/voice':
      return json({
        stt: { endpoint: '', model: '', language: 'sk', has_key: false },
        tts: { endpoint: '', model: '', voice: '', has_key: false },
        silence_ms: silenceMs,
      })
    case '/api/terminals':
      return json({ terminals: world.terminals })
    case '/api/waits':
      return json({ waits: world.waits })
    case '/api/stt/transcribe': {
      await world.transcribing
      const text = world.transcripts.shift()
      if (text === OFF) return json({ error: 'STT not configured' }, 503)
      if (text === BUSY) return json({ error: 'model is loading' }, 503)
      return text == null ? json({ error: 'stt down' }, 502) : json({ text })
    }
    case '/api/voice/sentences':
      world.onRecord?.()
      return json({ id: 'v1' }, 201)
  }
  if (/^\/api\/waits\/[^/]+\/answer$/.test(path)) return json({ ok: true })
  return json({ error: 'unexpected' }, 404)
}

beforeEach(() => {
  embed.channel = null
  calls = []
  order = []
  tracks = []
  contexts = []
  world = { terminals: [lead()], waits: [], transcripts: [] }
  silenceMs = 650
  term = {
    sent: [],
    lines: [],
    connected: true,
    sendKeys(data: string) {
      if (!this.connected) return false
      this.sent.push(data)
      order.push(`keys:${data}`)
      return true
    },
    canSend() {
      return this.connected
    },
    visibleLines() {
      return this.lines
    },
    isReplaying() {
      return false
    },
  }
  vi.mocked(startListener).mockImplementation((stream, opts) => {
    listenerOpts = opts
    listener = {
      mute: vi.fn(),
      level: vi.fn(() => 0),
      stop: vi.fn(async () => stream.getTracks().forEach((t) => t.stop())),
    }
    return listener
  })
  vi.mocked(createPlayer).mockImplementation((_ctx, opts) => {
    playerOpts = opts
    player = { say: vi.fn(), stop: vi.fn() }
    return player
  })
  getUserMedia = vi.fn(async () => {
    const track = { stop: vi.fn() }
    tracks.push(track)
    return { getTracks: () => [track] }
  })
  vi.stubGlobal('navigator', { mediaDevices: { getUserMedia } })
  vi.stubGlobal('AudioContext', FakeAudioContext)
  vi.stubGlobal('fetch', vi.fn(fakeFetch))
})

afterEach(async () => {
  await voiceMode.stop()
  appState.dashboard = null
  vi.useRealTimers()
  vi.unstubAllGlobals()
  vi.restoreAllMocks()
})

const startVoice = () => voiceMode.start('lead-1', () => term)

// OFF as a transcript: the server has no transcription endpoint (503).
const OFF = '\u0000off'
// BUSY: a configured transcription endpoint answers 503 itself (a model still loading).
const BUSY = '\u0000busy'

function utter(text: string | null) {
  world.transcripts.push(text)
  listenerOpts.onUtterance(new Blob(['wav'], { type: 'audio/wav' }))
}

// A real timer turn, taken before any test fakes setTimeout: lets fetches and their JSON settle.
const realSetTimeout = globalThis.setTimeout
const tick = () => new Promise((r) => realSetTimeout(r, 0))

async function until(cond: () => boolean) {
  for (let i = 0; i < 200 && !cond(); i++) await tick()
  expect(cond()).toBe(true)
}

const settle = () => tick().then(tick)
const posted = (path: string) => calls.filter((c) => c.path === path && c.method === 'POST')

describe('voiceMode.start', () => {
  it('should create and resume the playback context before anything is awaited', async () => {
    const pending = startVoice()
    expect(contexts).toHaveLength(1)
    expect(contexts[0].resume).toHaveBeenCalled()
    expect(getUserMedia).toHaveBeenCalledWith({ audio: true })
    expect(voiceMode.active).toBe('lead-1')
    await pending
    expect(startListener).toHaveBeenCalledWith(expect.anything(), expect.objectContaining({ silenceMs: 650 }))
  })

  it('should keep the silence length from the settings within 300 to 3000 ms', async () => {
    for (const [stored, used] of [[50, 300], [99999, 3000], [undefined, 800], [1200, 1200]]) {
      silenceMs = stored
      vi.mocked(startListener).mockClear()
      await startVoice()
      expect(startListener).toHaveBeenCalledWith(expect.anything(), expect.objectContaining({ silenceMs: used }))
    }
  })

  it('should mute the listener while the player speaks', async () => {
    await startVoice()
    playerOpts.onSpeaking(true)
    expect(listener.mute).toHaveBeenLastCalledWith(true)
    playerOpts.onSpeaking(false)
    expect(listener.mute).toHaveBeenLastCalledWith(false)
  })

  it('should say the microphone could not be turned on and stay off', async () => {
    vi.spyOn(console, 'warn').mockImplementation(() => {})
    getUserMedia.mockRejectedValueOnce(new Error('NotAllowedError'))
    await startVoice()
    expect(voiceMode.active).toBeNull()
    expect(voiceMode.error).toBe('Mikrofón sa nepodarilo zapnúť.')
    expect(contexts[0].close).toHaveBeenCalled()
  })

  it('should turn the first terminal off and release its microphone when another one starts', async () => {
    world.terminals = [lead(), lead('lead-2', session({ session_id: 's2', terminal_id: 'lead-2' }))]
    await startVoice()
    await voiceMode.start('lead-2', () => term)
    expect(tracks[0].stop).toHaveBeenCalled()
    expect(contexts[0].close).toHaveBeenCalled()
    expect(voiceMode.active).toBe('lead-2')
    expect(tracks[1].stop).not.toHaveBeenCalled()
  })
})

describe('one voice terminal in the app window', () => {
  let voiceOn: Mock
  let voiceOff: (() => void) | undefined
  let unsubscribe: Mock

  beforeEach(() => {
    voiceOff = undefined
    voiceOn = vi.fn()
    unsubscribe = vi.fn()
    embed.channel = {
      voiceOn,
      onVoiceOff: (cb) => {
        voiceOff = cb
        return unsubscribe
      },
    }
  })

  it('should tell the app when voice mode starts', async () => {
    const pending = startVoice()
    expect(voiceOn).toHaveBeenCalledTimes(1)
    await pending
    expect(voiceOn).toHaveBeenCalledTimes(1)
  })

  it('should stop and release the microphone when the app says voice off', async () => {
    await startVoice()
    voiceOff!()
    await vi.waitFor(() => expect(voiceMode.active).toBeNull())
    expect(listener.stop).toHaveBeenCalled()
    expect(tracks[0].stop).toHaveBeenCalled()
    expect(contexts[0].close).toHaveBeenCalled()
  })

  it('should stop when the app says voice off while the microphone is still starting', async () => {
    vi.mocked(startListener).mockClear()
    const pending = startVoice()
    voiceOff!()
    await pending
    expect(voiceMode.active).toBeNull()
    expect(startListener).not.toHaveBeenCalled()
    expect(tracks[0].stop).toHaveBeenCalled()
  })

  it('should stop listening for voice off once voice mode is off', async () => {
    await startVoice()
    await voiceMode.stop()
    expect(unsubscribe).toHaveBeenCalled()
  })

  it('should work without an app channel', async () => {
    embed.channel = null
    await startVoice()
    expect(voiceMode.active).toBe('lead-1')
  })
})

describe('a spoken sentence', () => {
  it('should record the sentence, type it and press Enter 150 ms later', async () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
    await startVoice()
    utter('Ahoj, ako to ide?')
    await until(() => term.sent.length === 1)
    expect(term.sent).toEqual(['Ahoj, ako to ide?'])
    expect(posted('/api/voice/sentences').map((c) => c.body)).toEqual([
      { session_id: 's1', terminal_id: 'lead-1', text: 'Ahoj, ako to ide?' },
    ])
    // Recorded before it is typed: the server reads the reply from that point of the transcript.
    expect(order.indexOf('/api/voice/sentences')).toBeLessThan(order.indexOf('keys:Ahoj, ako to ide?'))
    await vi.advanceTimersByTimeAsync(149)
    expect(term.sent).toHaveLength(1)
    await vi.advanceTimersByTimeAsync(1)
    expect(term.sent).toEqual(['Ahoj, ako to ide?', '\r'])
    await until(() => voiceMode.entries.length === 1)
    expect(voiceMode.entries[0]).toMatchObject({ text: 'Ahoj, ako to ide?', state: 'Odoslané', held: false })
  })

  it('should answer a held single question through the waits API and show the option', async () => {
    world.waits = [questionWait()]
    await startVoice()
    utter('Nie.')
    await vi.waitFor(() => expect(voiceMode.entries).toHaveLength(1))
    expect(voiceMode.entries[0]).toMatchObject({ text: 'Nie.', state: 'Odpoveď na otázku: „Nie“', held: false })
    expect(posted('/api/waits/q1/answer').map((c) => c.body)).toEqual([{ answers: { 'Pokračovať?': 'Nie' } }])
    expect(term.sent).toEqual([])
    expect(posted('/api/voice/sentences')).toEqual([])
  })

  it('should send a sentence naming no option as the custom answer', async () => {
    world.waits = [questionWait()]
    await startVoice()
    utter('Najprv spusti testy a potom uvidíme.')
    await vi.waitFor(() => expect(voiceMode.entries).toHaveLength(1))
    expect(voiceMode.entries[0].state).toBe('Vlastná odpoveď na otázku')
    expect(posted('/api/waits/q1/answer').map((c) => c.body)).toEqual([
      { answers: { 'Pokračovať?': 'Najprv spusti testy a potom uvidíme.' } },
    ])
  })

  it('should hold the sentence while a permission request is open and send it once the waits are gone', async () => {
    world.waits = [permissionWait()]
    await startVoice()
    utter('Pridaj aj test.')
    await vi.waitFor(() => expect(voiceMode.entries).toHaveLength(1))
    expect(voiceMode.entries[0]).toMatchObject({ text: 'Pridaj aj test.', state: 'Podržané, kým je otvorená žiadosť o povolenie', held: true })
    expect(term.sent).toEqual([])
    expect(posted('/api/voice/sentences')).toEqual([])

    world.waits = []
    emit('waits_changed', { count: 0 })
    await vi.waitFor(() => expect(voiceMode.entries[0].state).toBe('Odoslané'))
    expect(voiceMode.entries[0].held).toBe(false)
    expect(term.sent).toEqual(['Pridaj aj test.', '\r'])
    expect(posted('/api/voice/sentences')).toHaveLength(1)
  })

  it('should never send a held sentence the user dropped', async () => {
    world.waits = [permissionWait()]
    await startVoice()
    utter('Pridaj aj test.')
    await vi.waitFor(() => expect(voiceMode.entries).toHaveLength(1))
    voiceMode.drop(voiceMode.entries[0].id)
    expect(voiceMode.entries).toEqual([])

    world.waits = []
    emit('waits_changed', { count: 0 })
    await vi.waitFor(() => expect(calls.filter((c) => c.path === '/api/waits')).toHaveLength(2))
    await settle()
    expect(term.sent).toEqual([])
    expect(posted('/api/voice/sentences')).toEqual([])
  })

  it('should keep a sentence for a question with more parts in the panel and not send it later', async () => {
    const second = { question: 'Ktorý?', header: '', multiSelect: false, options: [{ label: 'A', description: '' }] }
    world.waits = [questionWait({ questions: [...questionWait().questions!, second] })]
    await startVoice()
    utter('Áno.')
    await vi.waitFor(() => expect(voiceMode.entries).toHaveLength(1))
    expect(voiceMode.entries[0]).toMatchObject({ state: 'Otázka má viac častí, odpovedz na karte.', held: false })

    world.waits = []
    emit('waits_changed', { count: 0 })
    await vi.waitFor(() => expect(calls.filter((c) => c.path === '/api/waits')).toHaveLength(2))
    await settle()
    expect(term.sent).toEqual([])
    expect(posted('/api/waits/q1/answer')).toEqual([])
  })

  it('should hold the sentence when the terminal shows a dialog the waits list does not have', async () => {
    term.lines = ['Do you want to proceed?', '❯ 1. Yes', '  2. No']
    await startVoice()
    utter('Pridaj aj test.')
    await vi.waitFor(() => expect(voiceMode.entries).toHaveLength(1))
    expect(voiceMode.entries[0]).toMatchObject({ state: 'Podržané, kým je otvorená žiadosť o povolenie', held: true })
    expect(term.sent).toEqual([])
    expect(posted('/api/voice/sentences')).toEqual([])
  })

  it('should read the screen again right before typing', async () => {
    world.onRecord = () => {
      term.lines = ['❯ 1. Yes', '  2. No']
    }
    await startVoice()
    utter('Pridaj aj test.')
    await vi.waitFor(() => expect(voiceMode.entries).toHaveLength(1))
    expect(voiceMode.entries[0]).toMatchObject({ state: 'Podržané, kým je otvorená žiadosť o povolenie', held: true })
    expect(term.sent).toEqual([])
  })

  it('should not press Enter into a dialog that opened after the text was typed', async () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
    await startVoice()
    utter('Pridaj aj test.')
    await until(() => term.sent.length === 1)
    term.lines = ['❯ 1. Yes', '  2. No']
    await vi.advanceTimersByTimeAsync(150)
    await until(() => voiceMode.entries.length === 1)
    expect(term.sent).toEqual(['Pridaj aj test.'])
    expect(voiceMode.entries[0]).toMatchObject({ state: 'Podržané, kým je otvorená žiadosť o povolenie', held: true })

    // Once the dialog is gone only Enter is outstanding.
    term.lines = []
    emit('waits_changed', { count: 0 })
    await until(() => voiceMode.entries[0].state === 'Odoslané')
    expect(term.sent).toEqual(['Pridaj aj test.', '\r'])
    expect(posted('/api/voice/sentences')).toHaveLength(1)
  })

  it('should press the Enter of a held sentence before typing a new one', async () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
    await startVoice()
    utter('Prvá veta.')
    await until(() => term.sent.length === 1)
    term.lines = ['❯ 1. Yes', '  2. No']
    await vi.advanceTimersByTimeAsync(150)
    await until(() => voiceMode.entries.length === 1)
    expect(voiceMode.entries[0].held).toBe(true)

    // The dialog is gone, but no event released the held sentence yet.
    term.lines = []
    utter('Druhá veta.')
    await until(() => term.sent.length >= 2)
    expect(term.sent.slice(0, 2)).toEqual(['Prvá veta.', '\r'])
    await until(() => term.sent.length === 3)
    await vi.advanceTimersByTimeAsync(150)
    await until(() => voiceMode.entries.every((e) => e.state === 'Odoslané'))
    expect(term.sent).toEqual(['Prvá veta.', '\r', 'Druhá veta.', '\r'])
    expect(voiceMode.entries.map((e) => e.text)).toEqual(['Prvá veta.', 'Druhá veta.'])
  })

  it('should keep a new sentence behind a held one released meanwhile', async () => {
    world.waits = [permissionWait()]
    await startVoice()
    utter('Prvá veta.')
    await vi.waitFor(() => expect(voiceMode.entries).toHaveLength(1))

    // The permission is decided while the next sentence is still being transcribed.
    let transcribed!: () => void
    world.transcribing = new Promise((r) => (transcribed = r))
    utter('Druhá veta.')
    world.waits = []
    emit('waits_changed', { count: 0 })
    await vi.waitFor(() => expect(calls.filter((c) => c.path === '/api/waits')).toHaveLength(2))
    await settle()
    transcribed()
    await vi.waitFor(() => expect(voiceMode.entries.map((e) => e.state)).toEqual(['Odoslané', 'Odoslané']))
    expect(term.sent).toEqual(['Prvá veta.', '\r', 'Druhá veta.', '\r'])
  })

  it('should send nothing of a sentence to a terminal voice mode moved to during its Enter delay', async () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
    world.terminals = [lead(), lead('lead-2', session({ session_id: 's2', terminal_id: 'lead-2' }))]
    const other = { ...term, sent: [] as string[], lines: [] as string[], connected: true }
    await startVoice()
    utter('Pridaj aj test.')
    await until(() => term.sent.length === 1)
    // A dialog opens in the first terminal while voice mode moves to the second one.
    term.lines = ['❯ 1. Yes', '  2. No']
    await voiceMode.start('lead-2', () => other)
    await vi.advanceTimersByTimeAsync(150)
    await settle()

    // One list per start, then the one the event asks for.
    emit('waits_changed', { count: 0 })
    await until(() => calls.filter((c) => c.path === '/api/waits').length === 3)
    await vi.advanceTimersByTimeAsync(150)
    await settle()
    expect(other.sent).toEqual([])
    expect(voiceMode.entries).toEqual([])
    expect(term.sent).toEqual(['Pridaj aj test.'])
  })

  it('should not show a sentence of the first terminal in the panel of the second one', async () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
    world.terminals = [lead(), lead('lead-2', session({ session_id: 's2', terminal_id: 'lead-2' }))]
    const other = { ...term, sent: [] as string[], lines: [] as string[], connected: true }
    await startVoice()
    utter('Pridaj aj test.')
    await until(() => term.sent.length === 1)
    await voiceMode.start('lead-2', () => other)
    await vi.advanceTimersByTimeAsync(150)
    await settle()
    // The first terminal still gets the Enter of its own sentence.
    expect(term.sent).toEqual(['Pridaj aj test.', '\r'])
    expect(voiceMode.entries).toEqual([])
    expect(other.sent).toEqual([])
  })

  it('should keep the sentence unsent and unrecorded when the terminal is not connected', async () => {
    term.connected = false
    await startVoice()
    utter('Pridaj aj test.')
    await vi.waitFor(() => expect(voiceMode.entries).toHaveLength(1))
    expect(voiceMode.entries[0]).toMatchObject({ state: 'Neodoslané: terminál nie je pripojený.', held: false })
    expect(posted('/api/voice/sentences')).toEqual([])
  })

  it('should still type the sentence when recording it fails', async () => {
    vi.spyOn(console, 'warn').mockImplementation(() => {})
    world.onRecord = () => {
      throw new Error('server down')
    }
    await startVoice()
    utter('Pridaj aj test.')
    await vi.waitFor(() => expect(voiceMode.entries[0]?.state).toBe('Odoslané'))
    expect(term.sent).toEqual(['Pridaj aj test.', '\r'])
  })

  it('should ignore an empty or punctuation-only transcript', async () => {
    await startVoice()
    utter(' … ')
    await vi.waitFor(() => expect(posted('/api/stt/transcribe')).toHaveLength(1))
    await settle()
    expect(voiceMode.entries).toEqual([])
    expect(term.sent).toEqual([])
  })

  it('should say the transcription is off when no endpoint is set', async () => {
    vi.spyOn(console, 'warn').mockImplementation(() => {})
    await startVoice()
    utter(OFF)
    await vi.waitFor(() => expect(voiceMode.error).toBe('Prepis je vypnutý: nastav jeho adresu v Nastaveniach → Hlas.'))
  })

  it('should not call a busy transcription endpoint off', async () => {
    vi.spyOn(console, 'warn').mockImplementation(() => {})
    await startVoice()
    utter(BUSY)
    await vi.waitFor(() => expect(voiceMode.error).toBe('Prepis zlyhal.'))
  })

  it('should send a held sentence in the next session even when its start event was missed', async () => {
    await startVoice()
    emit('session_state', { session_id: 's1', state: 'ended' })
    utter('Pridaj aj test.')
    await vi.waitFor(() => expect(voiceMode.entries[0]?.state).toBe('Podržané, kým sa nezačne nová relácia'))

    // The socket reconnected while s2 started: only the terminal list tells about s2.
    world.terminals = [lead('lead-1', session({ session_id: 's2', state: 'idle' }))]
    emit('terminals_changed', { id: 'lead-1' })
    await vi.waitFor(() => expect(voiceMode.entries[0]?.state).toBe('Odoslané'))
    expect(posted('/api/voice/sentences').map((c) => c.body)).toEqual([
      { session_id: 's2', terminal_id: 'lead-1', text: 'Pridaj aj test.' },
    ])
  })

  it('should say the transcription failed', async () => {
    vi.spyOn(console, 'warn').mockImplementation(() => {})
    await startVoice()
    utter(null)
    await vi.waitFor(() => expect(voiceMode.error).toBe('Prepis zlyhal.'))
    expect(voiceMode.entries).toEqual([])
    expect(voiceMode.active).toBe('lead-1')
  })

  it('should keep the last five sentences', async () => {
    await startVoice()
    for (const n of [1, 2, 3, 4, 5, 6]) utter(`Veta číslo ${n}.`)
    await vi.waitFor(() => expect(posted('/api/stt/transcribe')).toHaveLength(6))
    await vi.waitFor(() => expect(voiceMode.entries.map((e) => e.text)).toEqual([2, 3, 4, 5, 6].map((n) => `Veta číslo ${n}.`)))
  })

  it('should never push a held sentence out of the panel', async () => {
    world.waits = [permissionWait()]
    await startVoice()
    const texts = [1, 2, 3, 4, 5, 6, 7].map((n) => `Veta číslo ${n}.`)
    for (const t of texts) utter(t)
    await vi.waitFor(() => expect(posted('/api/stt/transcribe')).toHaveLength(7))
    await vi.waitFor(() => expect(voiceMode.entries.map((e) => e.text)).toEqual(texts))
    expect(voiceMode.entries.every((e) => e.held)).toBe(true)

    world.waits = []
    emit('waits_changed', { count: 0 })
    await vi.waitFor(() => expect(term.sent.filter((s) => s !== '\r')).toEqual(texts))
    await vi.waitFor(() => expect(voiceMode.entries.map((e) => e.text)).toEqual(texts.slice(2)))
  })
})

describe('what is read aloud', () => {
  it('should speak a reply for the voice terminal and not one for another terminal', async () => {
    await startVoice()
    emit('voice_reply', { session_id: 's1', terminal_id: 'lead-1', sentence_id: 'v1', text: 'Testy prešli.' })
    emit('voice_reply', { session_id: 's2', terminal_id: 'lead-2', sentence_id: 'v2', text: 'Iná relácia.' })
    expect(player.say.mock.calls).toEqual([['Testy prešli.']])
  })

  it('should say the speech could not be played', async () => {
    await startVoice()
    playerOpts.onError?.('Testy prešli.')
    expect(voiceMode.error).toBe('Hlas sa nepodarilo prehrať.')
  })

  it('should announce a new wait of the session once', async () => {
    world.waits = [permissionWait({ id: 'open-before' })]
    await startVoice()
    world.waits = [
      permissionWait({ id: 'open-before' }),
      permissionWait({ id: 'p2', tool_name: 'Edit', detail: 'api/server.go' }),
      permissionWait({ id: 'p3', session_id: 's2', terminal_id: 'lead-2' }),
    ]
    emit('waits_changed', { count: 3 })
    await vi.waitFor(() => expect(player.say).toHaveBeenCalled())
    emit('waits_changed', { count: 3 })
    await vi.waitFor(() => expect(calls.filter((c) => c.path === '/api/waits')).toHaveLength(3))
    await settle()
    expect(player.say.mock.calls).toEqual([
      ['Claude žiada povolenie: Edit api/server.go. Povoliť sa dá len v termináli alebo cez Remote Control.'],
    ])
  })

  it('should announce a waiting session that has no open wait', async () => {
    await startVoice()
    emit('session_state', session({ state: 'waiting', waiting_type: 'permission_prompt' }))
    emit('session_state', session({ state: 'working' }))
    emit('session_state', session({ state: 'waiting', waiting_type: 'idle_prompt' }))
    emit('session_state', session({ state: 'waiting', waiting_type: 'idle_prompt', message: 'still' }))
    expect(player.say.mock.calls).toEqual([['Relácia čaká na teba.']])
  })

  it('should not announce a waiting session that has an open wait', async () => {
    world.waits = [permissionWait({ detail: 'git push' })]
    await startVoice()
    emit('session_state', session({ state: 'waiting', waiting_type: 'elicitation_dialog' }))
    expect(player.say).not.toHaveBeenCalled()
  })

  it('should announce a flow of the session leaving running once', async () => {
    appState.dashboard = {
      flows: [
        flow({ id: 'f1' }),
        flow({ id: 'f2', title: 'Cudzí', lead_session: 'other' }),
        flow({ id: 'f3', title: 'Koordinovaný', lead_session: 'other', sessions: ['s1'] }),
      ],
    } as never
    await startVoice()
    emit('flow_updated', flow({ id: 'f1', status: 'done' }))
    emit('flow_updated', flow({ id: 'f1', status: 'done' }))
    emit('flow_updated', flow({ id: 'f2', title: 'Cudzí', lead_session: 'other', status: 'abandoned' }))
    emit('flow_updated', flow({ id: 'f3', title: 'Koordinovaný', lead_session: 'other', sessions: ['s1'], status: 'abandoned' }))
    expect(player.say.mock.calls).toEqual([['Flow „Hlasový režim“ skončil.'], ['Flow „Koordinovaný“ skončil.']])
  })
})

describe('turning voice mode off', () => {
  it('should turn off when the terminal exits', async () => {
    await startVoice()
    world.terminals = []
    emit('terminals_changed', { id: 'lead-1' })
    await vi.waitFor(() => expect(voiceMode.active).toBeNull())
    expect(listener.stop).toHaveBeenCalled()
    expect(tracks[0].stop).toHaveBeenCalled()
  })

  it('should stay on when the session ends and follow the next session of the terminal', async () => {
    await startVoice()
    // /clear ends the session; the terminal and its claude stay.
    emit('session_state', { session_id: 's1', state: 'ended' })
    expect(voiceMode.active).toBe('lead-1')
    expect(listener.stop).not.toHaveBeenCalled()
    expect(player.stop).not.toHaveBeenCalled()
    expect(tracks[0].stop).not.toHaveBeenCalled()

    emit('session_state', session({ session_id: 's2', state: 'working' }))
    utter('Pridaj aj test.')
    await vi.waitFor(() => expect(voiceMode.entries[0]?.state).toBe('Odoslané'))
    expect(posted('/api/voice/sentences').map((c) => c.body)).toEqual([
      { session_id: 's2', terminal_id: 'lead-1', text: 'Pridaj aj test.' },
    ])
  })

  it('should hold a sentence spoken between /clear and the next session and send it there', async () => {
    await startVoice()
    emit('session_state', { session_id: 's1', state: 'ended' })
    utter('Pridaj aj test.')
    await vi.waitFor(() => expect(voiceMode.entries).toHaveLength(1))
    expect(voiceMode.entries[0]).toMatchObject({ state: 'Podržané, kým sa nezačne nová relácia', held: true })
    expect(term.sent).toEqual([])

    // The terminal list still names the ended session until the next one starts.
    emit('terminals_changed', { id: 'lead-1' })
    await settle()
    expect(term.sent).toEqual([])

    emit('session_state', session({ session_id: 's2', state: 'idle' }))
    await vi.waitFor(() => expect(voiceMode.entries[0]?.state).toBe('Odoslané'))
    expect(term.sent).toEqual(['Pridaj aj test.', '\r'])
    expect(posted('/api/voice/sentences').map((c) => c.body)).toEqual([
      { session_id: 's2', terminal_id: 'lead-1', text: 'Pridaj aj test.' },
    ])
  })

  it('should turn off when the terminal is gone after its session ended', async () => {
    await startVoice()
    emit('session_state', { session_id: 's1', state: 'ended' })
    world.terminals = []
    emit('terminals_changed', { id: 'lead-1' })
    await vi.waitFor(() => expect(voiceMode.active).toBeNull())
    expect(listener.stop).toHaveBeenCalled()
    expect(tracks[0].stop).toHaveBeenCalled()
  })

  it('should release the microphone and the playback context on stop', async () => {
    await startVoice()
    await voiceMode.stop()
    expect(voiceMode.active).toBeNull()
    expect(tracks[0].stop).toHaveBeenCalled()
    expect(contexts[0].close).toHaveBeenCalled()
    emit('voice_reply', { session_id: 's1', terminal_id: 'lead-1', sentence_id: 'v1', text: 'Neskoro.' })
    expect(player.say).not.toHaveBeenCalled()
  })
})
