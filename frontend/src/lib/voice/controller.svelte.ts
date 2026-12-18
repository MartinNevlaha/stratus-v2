// Voice mode on one Claude terminal (Vedenie or Koordinátor): listens, transcribes each spoken
// sentence, then answers Claude's open question, holds the sentence or types it with Enter.
// Replies to spoken sentences and Stratus's own announcements are read aloud.

import { appChannel } from '../embed'
import { answerWait, getVoiceConfig, listWaits, recordVoiceSentence, SttOffError, transcribeAudio } from '../api'
import { appState } from '../store.svelte'
import { listTerminals, terminalShowsDialog, type SessionInfo } from '../terminals'
import type { Flow, FlowStatus, Wait } from '../types'
import { wsClient } from '../ws'
import { announceFlowEnded, announceSessionWaiting, announceWait } from './announce'
import { startListener, type Listener } from './listener'
import { createPlayer, type Player } from './player'
import { routeSentence } from './route'

const DEFAULT_SILENCE_MS = 800
// The bounds Settings enforce; a hand-edited .stratus.json may hold anything.
const MIN_SILENCE_MS = 300
const MAX_SILENCE_MS = 3000
const ENTER_DELAY_MS = 150
const MAX_ENTRIES = 5
// These waiting kinds are announced through their waits, not as a waiting session.
const WAITING_WITH_WAIT = ['permission_prompt', 'ask_user_question']

const SENT = 'Odoslané'
const HELD = 'Podržané, kým je otvorená žiadosť o povolenie'
const NO_SESSION = 'Podržané, kým sa nezačne nová relácia'
const MULTI = 'Otázka má viac častí, odpovedz na karte.'
const NOT_CONNECTED = 'Neodoslané: terminál nie je pripojený.'
const CUSTOM_ANSWER = 'Vlastná odpoveď na otázku'
const ANSWER_FAILED = 'Neodoslané: odpoveď sa nepodarilo poslať.'
const MIC_ERROR = 'Mikrofón sa nepodarilo zapnúť.'
const STT_ERROR = 'Prepis zlyhal.'
const STT_OFF = 'Prepis je vypnutý: nastav jeho adresu v Nastaveniach → Hlas.'
const PLAYBACK_ERROR = 'Hlas sa nepodarilo prehrať.'

// The mounted terminal voice mode types into.
export interface VoiceTerminal {
  sendKeys(data: string): boolean
  // Whether the terminal takes input: an open socket that still owns it.
  canSend(): boolean
  visibleLines(): string[]
  isReplaying(): boolean
}

// One sentence of the panel.
export interface VoiceEntry {
  id: number
  text: string
  state: string
  // Waiting for the session's waits to be gone; the user may drop it.
  held: boolean
}

interface VoiceReply {
  terminal_id: string
  text: string
}

type Outcome = 'sent' | 'not_connected' | 'held' | 'enter_held' | 'no_session' | 'stopped'

const sleep = (ms: number) => new Promise<void>((resolve) => setTimeout(resolve, ms))

// A replayed screen is not current yet, so it counts as showing a dialog.
function dialogShown(t: VoiceTerminal): boolean {
  return t.isReplaying() || terminalShowsDialog(t.visibleLines())
}

class VoiceMode {
  // The terminal in voice mode; at most one.
  active = $state<string | null>(null)
  // The last sentences, oldest first.
  entries = $state<VoiceEntry[]>([])
  error = $state<string | null>(null)

  // Bumped on every start and stop; work of an older generation is dropped.
  #generation = 0
  #terminal: () => VoiceTerminal | undefined = () => undefined
  #listener: Listener | undefined
  #player: Player | undefined
  #playback: AudioContext | undefined
  #offs: (() => void)[] = []
  #session: SessionInfo | null = null
  #waits: Wait[] = []
  #waitsSeq = 0
  // Ids of waits already announced, or open before voice mode started; null until the first list.
  #announced: Set<string> | null = null
  #flows = new Map<string, FlowStatus>()
  // Held entries whose text is already in the terminal; only Enter is outstanding.
  #typed = new Set<number>()
  // Sessions of the terminal that ended (/clear): never followed again, though the terminal
  // list names one until the next session starts. Between the two a sentence is held, so it
  // is recorded in the next session and its answer read there.
  #ended = new Set<string>()
  #betweenSessions = false
  // Sentences are handled one at a time, so keys of two sentences never interleave.
  #chain: Promise<void> = Promise.resolve()
  #nextId = 0

  // Called from the toggle's click: the playback context is created and resumed before any
  // await, so WebKit lets it play. Turns voice mode off on any other terminal first, and in the
  // app window on every other project's dashboard too.
  async start(terminalId: string, terminal: () => VoiceTerminal | undefined): Promise<void> {
    void this.#teardown()
    const gen = this.#generation
    this.active = terminalId
    this.error = null
    this.#terminal = terminal
    const channel = appChannel()
    if (channel) {
      this.#offs.push(channel.onVoiceOff(() => void this.stop()))
      channel.voiceOn()
    }
    let playback: AudioContext
    try {
      playback = new AudioContext()
      this.#playback = playback
      playback.resume().catch((e: unknown) => console.warn('voice: resume playback failed', e))
      const [stream, silenceMs] = await Promise.all([
        navigator.mediaDevices.getUserMedia({ audio: true }),
        this.#silenceMs(),
      ])
      if (gen !== this.#generation) {
        stream.getTracks().forEach((t) => t.stop())
        return
      }
      this.#listener = startListener(stream, {
        silenceMs,
        onUtterance: (wav) => this.#enqueue(() => this.#onUtterance(wav, gen)),
      })
    } catch (e) {
      console.warn('voice: start failed', e)
      if (gen !== this.#generation) return
      void this.#teardown()
      this.error = MIC_ERROR
      return
    }
    this.#player = createPlayer(playback, {
      onSpeaking: (on) => this.#listener?.mute(on),
      onError: () => {
        this.error = PLAYBACK_ERROR
      },
    })
    this.#offs.push(
      wsClient.on('voice_reply', (m) => this.#onReply(m.payload as VoiceReply)),
      wsClient.on('waits_changed', () => void this.#refreshWaits()),
      wsClient.on('session_state', (m) => this.#onSessionState(m.payload as SessionInfo)),
      wsClient.on('flow_updated', (m) => this.#onFlow(m.payload as Flow)),
      wsClient.on('terminals_changed', () => void this.#refreshTerminal()),
      wsClient.on('connected', () => {
        void this.#refreshTerminal()
        void this.#refreshWaits()
      }),
    )
    // Running flows the dashboard holds: one of them ending is announced.
    for (const f of appState.dashboard?.flows ?? []) this.#flows.set(f.id, f.status)
    await this.#refreshTerminal()
    await this.#refreshWaits()
  }

  // Turns voice mode off: the microphone and both audio contexts are released.
  async stop(): Promise<void> {
    const released = this.#teardown()
    this.error = null
    await released
  }

  // Drops a sentence from the panel; a held one is then never sent.
  drop(id: number): void {
    this.entries = this.entries.filter((e) => e.id !== id)
    this.#typed.delete(id)
  }

  #teardown(): Promise<void> {
    this.#generation++
    this.#offs.forEach((off) => off())
    this.#offs = []
    const listener = this.#listener
    const playback = this.#playback
    this.#player?.stop()
    this.#listener = undefined
    this.#player = undefined
    this.#playback = undefined
    this.#terminal = () => undefined
    this.active = null
    this.entries = []
    this.#session = null
    this.#waits = []
    this.#announced = null
    this.#flows.clear()
    this.#typed.clear()
    this.#ended.clear()
    this.#betweenSessions = false
    this.#chain = Promise.resolve()
    return Promise.all([
      listener?.stop().catch((e: unknown) => console.warn('voice: stop listening failed', e)),
      playback?.close().catch((e: unknown) => console.warn('voice: close playback failed', e)),
    ]).then(() => undefined)
  }

  async #silenceMs(): Promise<number> {
    try {
      const ms = (await getVoiceConfig()).silence_ms
      if (typeof ms !== 'number' || !Number.isFinite(ms)) return DEFAULT_SILENCE_MS
      return Math.min(MAX_SILENCE_MS, Math.max(MIN_SILENCE_MS, ms))
    } catch (e) {
      console.warn('voice: load voice settings failed, using the default silence', e)
      return DEFAULT_SILENCE_MS
    }
  }

  #enqueue(job: () => Promise<void>): void {
    this.#chain = this.#chain.then(job).catch((e: unknown) => console.warn('voice: sentence failed', e))
  }

  #say(text: string): void {
    this.#player?.say(text)
  }

  #add(text: string, state: string, held: boolean): number {
    const id = ++this.#nextId
    this.entries = this.#trim([...this.entries, { id, text, state, held }])
    return id
  }

  #update(id: number, state: string, held: boolean): void {
    this.entries = this.#trim(this.entries.map((e) => (e.id === id ? { ...e, state, held } : e)))
  }

  // Keeps at most MAX_ENTRIES sentences by dropping the oldest that are not held: a held one
  // still has to be sent or its Enter pressed, so it is never pushed out.
  #trim(entries: VoiceEntry[]): VoiceEntry[] {
    const out = [...entries]
    while (out.length > MAX_ENTRIES) {
      const i = out.findIndex((e) => !e.held)
      if (i < 0) break
      out.splice(i, 1)
    }
    return out
  }

  #route(text: string) {
    const t = this.#terminal()
    return routeSentence({
      text,
      sessionId: this.#session?.session_id ?? '',
      waits: this.#waits,
      dialogOnScreen: t ? dialogShown(t) : false,
    })
  }

  async #onUtterance(wav: Blob, gen: number): Promise<void> {
    let text: string
    try {
      text = (await transcribeAudio(wav)).text.trim()
    } catch (e) {
      console.warn('voice: transcription failed', e)
      if (gen === this.#generation) this.error = e instanceof SttOffError ? STT_OFF : STT_ERROR
      return
    }
    if (gen !== this.#generation) return
    this.error = null
    const route = this.#route(text)
    switch (route.kind) {
      case 'ignore':
        return
      case 'hold':
        this.#add(text, route.reason === 'permission' ? HELD : MULTI, route.reason === 'permission')
        return
      case 'answer': {
        let state = route.label ? `Odpoveď na otázku: „${route.label}“` : CUSTOM_ANSWER
        try {
          await answerWait(route.waitId, route.answers)
        } catch (e) {
          console.warn('voice: answer the question failed', e)
          state = ANSWER_FAILED
        }
        if (gen === this.#generation) this.#add(text, state, false)
        return
      }
      case 'send': {
        // Sentences reach the terminal in order: a new one waits behind a held one, so its text
        // is never typed before the held sentence or onto one whose Enter is outstanding.
        if (this.entries.some((e) => e.held)) {
          this.#add(text, this.#betweenSessions ? NO_SESSION : HELD, true)
          this.#releaseHeld()
          return
        }
        const outcome = await this.#type(text, gen, false)
        // Voice mode may have moved to another terminal during the Enter delay.
        if (outcome === 'stopped' || gen !== this.#generation) return
        const id = this.#add(text, ...this.#entryState(outcome))
        if (outcome === 'enter_held') this.#typed.add(id)
      }
    }
  }

  // The panel state and the held flag of a sentence after typing it.
  #entryState(outcome: Exclude<Outcome, 'stopped'>): [string, boolean] {
    if (outcome === 'sent') return [SENT, false]
    if (outcome === 'not_connected') return [NOT_CONNECTED, false]
    if (outcome === 'no_session') return [NO_SESSION, true]
    return [HELD, true]
  }

  // Types a sentence, then Enter 150 ms later; typed: the text is in already, only Enter is
  // outstanding. The sentence is recorded first, so the server knows the prompt it becomes
  // and reads the reply from that point of the transcript.
  async #type(text: string, gen: number, typed: boolean): Promise<Outcome> {
    const t = this.#terminal()
    const terminalId = this.active
    if (!terminalId) return 'stopped'
    if (!t?.canSend()) return 'not_connected'
    if (!typed) {
      if (this.#betweenSessions) return 'no_session'
      // Best effort: an unrecorded sentence is still typed, only without the short-answer instruction.
      const sessionId = this.#session?.session_id
      if (sessionId) {
        try {
          await recordVoiceSentence(sessionId, terminalId, text)
        } catch (e) {
          console.warn('voice: record the spoken sentence failed', e)
        }
      }
      if (gen !== this.#generation) return 'stopped'
      // The waits list can be stale: the screen is read again right before typing.
      if (dialogShown(t)) return 'held'
      if (!t.sendKeys(text)) return 'not_connected'
      await sleep(ENTER_DELAY_MS)
    }
    // Enter into a permission prompt that opened meanwhile would pick its highlighted option.
    if (dialogShown(t)) return 'enter_held'
    if (!t.sendKeys('\r')) return 'not_connected'
    return 'sent'
  }

  // Sends the held sentences whose session has no wait left and no dialog on screen.
  #releaseHeld(): void {
    if (!this.entries.some((e) => e.held)) return
    const gen = this.#generation
    this.#enqueue(async () => {
      for (const id of this.entries.filter((e) => e.held).map((e) => e.id)) {
        const entry = this.entries.find((e) => e.id === id)
        if (gen !== this.#generation || !entry?.held) continue
        if (this.#route(entry.text).kind !== 'send') continue
        const outcome = await this.#type(entry.text, gen, this.#typed.has(id))
        if (outcome === 'stopped' || !this.entries.some((e) => e.id === id)) continue
        if (outcome === 'enter_held') this.#typed.add(id)
        else this.#typed.delete(id)
        this.#update(id, ...this.#entryState(outcome))
      }
    })
  }

  // Turns voice mode off when its terminal is gone; learns the terminal's session if not known yet.
  async #refreshTerminal(): Promise<void> {
    const gen = this.#generation
    let list
    try {
      list = await listTerminals()
    } catch (e) {
      console.warn('voice: list terminals failed', e)
      return
    }
    if (gen !== this.#generation) return
    const t = list.find((x) => x.id === this.active)
    if (!t) {
      void this.stop()
      return
    }
    if (!t.session || this.#ended.has(t.session.session_id)) return
    this.#session ??= t.session
    // A session that started while its own report was missed (a reconnect) ends the wait too.
    if (this.#betweenSessions) {
      this.#betweenSessions = false
      this.#releaseHeld()
    }
  }

  // Announces each new wait of the session once, then retries the held sentences.
  async #refreshWaits(): Promise<void> {
    const gen = this.#generation
    const seq = ++this.#waitsSeq
    let waits: Wait[]
    try {
      waits = (await listWaits()).waits
    } catch (e) {
      console.warn('voice: list waits failed', e)
      return
    }
    if (gen !== this.#generation || seq !== this.#waitsSeq) return
    this.#waits = waits
    const announced = this.#announced
    if (!announced) {
      this.#announced = new Set(waits.map((w) => w.id))
    } else {
      const sessionId = this.#session?.session_id
      for (const w of waits) {
        if (w.session_id !== sessionId || announced.has(w.id)) continue
        announced.add(w.id)
        this.#say(announceWait(w))
      }
    }
    this.#releaseHeld()
  }

  #onReply(r: VoiceReply): void {
    if (r.terminal_id === this.active) this.#say(r.text)
  }

  #onSessionState(s: SessionInfo): void {
    const mine = s.terminal_id === this.active || (!!this.#session && s.session_id === this.#session.session_id)
    if (!mine) return
    // /clear ends the session while the terminal stays; the next session on it is followed.
    // Voice mode turns off only when the terminal is gone.
    if (s.state === 'ended') {
      if (s.session_id === this.#session?.session_id) {
        this.#session = null
        this.#ended.add(s.session_id)
        this.#betweenSessions = true
      }
      return
    }
    if (this.#ended.has(s.session_id)) return
    this.#betweenSessions = false
    const was = this.#session
    this.#session = s
    const waiting =
      s.state === 'waiting' &&
      was?.state !== 'waiting' &&
      !WAITING_WITH_WAIT.includes(s.waiting_type) &&
      !this.#waits.some((w) => w.session_id === s.session_id)
    if (waiting) this.#say(announceSessionWaiting())
    this.#releaseHeld()
  }

  #onFlow(f: Flow): void {
    const was = this.#flows.get(f.id)
    this.#flows.set(f.id, f.status)
    const sessionId = this.#session?.session_id
    if (!sessionId || was !== 'running' || f.status === 'running') return
    if (f.lead_session === sessionId || f.sessions?.includes(sessionId)) this.#say(announceFlowEnded(f.title))
  }
}

export const voiceMode = new VoiceMode()
