// @vitest-environment jsdom
import { it, expect, vi, beforeEach, afterEach, type Mock } from 'vitest'
import { mount, unmount } from 'svelte'
import TerminalTabs from './TerminalTabs.svelte'
import type { TerminalInfo } from '$lib/terminals'
import { appState } from '$lib/store'
import type { Wait } from '$lib/types'

vi.mock('./Terminal.svelte')

function lead(over: Partial<TerminalInfo> = {}): TerminalInfo {
  return { id: 'lead-1', kind: 'lead', label: 'Vedenie', permission_mode: 'default', created_at: '2026-12-17T10:00:00Z', session: null, ...over }
}

interface Call { url: string; method: string; body?: string }
let calls: Call[]

interface StubOptions {
  preflightStatus?: number
  postStatus?: number
  postBody?: unknown
  rolesLeadMode?: string
  rolesAllowBypass?: boolean
  rolesDelayMs?: number
}

function stubFetch(terminals: TerminalInfo[], opts: StubOptions = {}) {
  calls = []
  vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = String(input)
    const method = init?.method ?? 'GET'
    calls.push({ url, method, body: init?.body as string | undefined })
    const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })
    if (url.endsWith('/api/roles')) {
      if (opts.rolesDelayMs) await new Promise((r) => setTimeout(r, opts.rolesDelayMs))
      return json({ table: { lead: { model: 'opus', effort: 'high', mode: opts.rolesLeadMode ?? 'default', allow_bypass: opts.rolesAllowBypass } } })
    }
    if (url.endsWith('/api/terminals/preflight')) {
      if (opts.preflightStatus) return json({ error: 'preflight exploded' }, opts.preflightStatus)
      return json({ warnings: [], next_lead_name: 'Vedenie 2' })
    }
    if (url.endsWith('/api/terminals') && method === 'POST') {
      return json(opts.postBody ?? { id: 'lead-2', label: 'Vedenie 2', warnings: [] }, opts.postStatus ?? 201)
    }
    if (url.endsWith('/api/terminals')) return json({ terminals })
    if (url.endsWith('/api/waits')) return json({ waits: [] })
    if (url.endsWith('/api/config/voice')) {
      return json({
        stt: { endpoint: '', model: '', language: 'sk', has_key: false },
        tts: { endpoint: '', model: '', voice: '', has_key: false },
        silence_ms: 800,
      })
    }
    if (method === 'DELETE') return new Response(null, { status: 204 })
    return json({})
  }))
}

type Globals = { __sentKeys?: string[]; __visibleLines?: string[]; __keysAccepted?: boolean; __replaying?: boolean }
const g = globalThis as Globals

beforeEach(() => {
  sessionStorage.clear()
  g.__sentKeys = []
  g.__visibleLines = []
  g.__keysAccepted = true
  g.__replaying = false
})

afterEach(() => {
  vi.unstubAllGlobals()
})

async function render() {
  const target = document.createElement('div')
  document.body.appendChild(target)
  const app = mount(TerminalTabs, { target })
  return { target, app }
}

function button(target: HTMLElement, text: string): HTMLButtonElement {
  const found = [...target.querySelectorAll('button')].find((b) => b.textContent?.trim() === text)
  if (!found) throw new Error(`no button "${text}"`)
  return found as HTMLButtonElement
}

it('should show the empty state with both launch buttons when there are no terminals', async () => {
  stubFetch([])
  const { target, app } = await render()
  try {
    await vi.waitFor(() => expect(target.textContent).toContain('Žiadny terminál.'))
    expect(button(target, 'Nové Vedenie')).toBeTruthy()
    expect(button(target, 'Nový terminál')).toBeTruthy()
  } finally {
    await unmount(app)
  }
})

it('should render a red bez povolení badge for a lead in bypassPermissions', async () => {
  stubFetch([lead({ permission_mode: 'bypassPermissions' })])
  const { target, app } = await render()
  try {
    await vi.waitFor(() => expect(target.querySelector('.mode-badge')).not.toBeNull())
    const badge = target.querySelector('.mode-badge') as HTMLElement
    expect(badge.textContent).toBe('bez povolení')
    expect(badge.classList.contains('bypass')).toBe(true)
    expect(target.querySelector('[data-terminal="lead-1"]')).not.toBeNull()
  } finally {
    await unmount(app)
  }
})

it('should show the mode badge and the Remote Control icon on a coordinator tab, not on a shell', async () => {
  stubFetch([
    lead({ id: 'coord-1', kind: 'coordinator', label: 'Koordinátor', permission_mode: 'bypassPermissions' }),
    lead({ id: 'shell-1', kind: 'shell', label: 'Terminál', permission_mode: '' }),
  ])
  const { target, app } = await render()
  try {
    await vi.waitFor(() => expect(target.querySelectorAll('.tab')).toHaveLength(2))
    const [coordinator, shell] = [...target.querySelectorAll('.tab')] as HTMLElement[]
    const badge = coordinator.querySelector('.mode-badge') as HTMLElement | null
    expect(badge?.textContent).toBe('bez povolení')
    expect(badge?.classList.contains('bypass')).toBe(true)
    expect(coordinator.querySelector('[aria-label="Remote Control"]')).not.toBeNull()
    expect(shell.querySelector('.mode-badge')).toBeNull()
    expect(shell.querySelector('[aria-label="Remote Control"]')).toBeNull()
  } finally {
    await unmount(app)
  }
})

it('should post kind lead with the chosen mode when Spustiť Vedenie is clicked', async () => {
  stubFetch([lead()])
  const { target, app } = await render()
  try {
    await vi.waitFor(() => expect(target.querySelector('[aria-label="Nová záložka"]')).not.toBeNull())
    ;(target.querySelector('[aria-label="Nová záložka"]') as HTMLButtonElement).click()
    await vi.waitFor(() => expect(target.textContent).toContain('Spustiť Vedenie'))
    button(target, 'plán').click()
    button(target, 'Spustiť Vedenie').click()
    await vi.waitFor(() => expect(calls.some((c) => c.method === 'POST')).toBe(true))
    const post = calls.find((c) => c.method === 'POST')!
    expect(JSON.parse(post.body!)).toEqual({ kind: 'lead', permission_mode: 'plan' })
  } finally {
    await unmount(app)
  }
})

it('should preselect the lead mode of the roles table when the menu opens', async () => {
  stubFetch([lead()], { rolesLeadMode: 'acceptEdits' })
  const { target, app } = await render()
  try {
    await vi.waitFor(() => expect(target.querySelector('[aria-label="Nová záložka"]')).not.toBeNull())
    openMenu(target)
    await vi.waitFor(() => expect(target.querySelector('.menu')).not.toBeNull())
    const menu = target.querySelector('.menu') as HTMLElement
    await vi.waitFor(() => expect(button(menu, 'prijímať úpravy').getAttribute('aria-pressed')).toBe('true'))
    expect(button(menu, 'predvolený').getAttribute('aria-pressed')).toBe('false')
    button(target, 'Spustiť Vedenie').click()
    await vi.waitFor(() => expect(calls.some((c) => c.method === 'POST')).toBe(true))
    expect(JSON.parse(calls.find((c) => c.method === 'POST')!.body!)).toEqual({ kind: 'lead', permission_mode: 'acceptEdits' })
  } finally {
    await unmount(app)
  }
})

it('should keep the mode the user picked when the roles table answers later', async () => {
  stubFetch([lead()], { rolesLeadMode: 'acceptEdits', rolesDelayMs: 300 })
  const { target, app } = await render()
  try {
    await vi.waitFor(() => expect(target.querySelector('[aria-label="Nová záložka"]')).not.toBeNull())
    openMenu(target)
    // Picked before the roles answer arrives.
    await vi.waitFor(() => expect(target.querySelector('.menu')).not.toBeNull())
    const menu = target.querySelector('.menu') as HTMLElement
    button(menu, 'plán').click()
    await new Promise((r) => setTimeout(r, 450))
    expect(button(menu, 'plán').getAttribute('aria-pressed')).toBe('true')
    expect(button(menu, 'prijímať úpravy').getAttribute('aria-pressed')).toBe('false')
  } finally {
    await unmount(app)
  }
})

it('should post no mode from the empty-state button so that the server uses the table', async () => {
  stubFetch([])
  const { target, app } = await render()
  try {
    await vi.waitFor(() => expect(target.textContent).toContain('Žiadny terminál.'))
    button(target, 'Nové Vedenie').click()
    await vi.waitFor(() => expect(calls.some((c) => c.method === 'POST')).toBe(true))
    expect(JSON.parse(calls.find((c) => c.method === 'POST')!.body!)).toEqual({ kind: 'lead' })
  } finally {
    await unmount(app)
  }
})

it('should ask before closing a terminal', async () => {
  stubFetch([lead()])
  const confirmSpy = vi.fn(() => false)
  vi.stubGlobal('confirm', confirmSpy)
  const { target, app } = await render()
  try {
    await vi.waitFor(() => expect(target.querySelector('[aria-label="Zavrieť terminál"]')).not.toBeNull())
    ;(target.querySelector('[aria-label="Zavrieť terminál"]') as HTMLButtonElement).click()
    expect(confirmSpy).toHaveBeenCalledWith('Zavrieť terminál? Proces v ňom skončí.')
    expect(calls.some((c) => c.method === 'DELETE')).toBe(false)
  } finally {
    await unmount(app)
  }
})

it('should close the terminal when the user confirms', async () => {
  stubFetch([lead()])
  vi.stubGlobal('confirm', vi.fn(() => true))
  const { target, app } = await render()
  try {
    await vi.waitFor(() => expect(target.querySelector('[aria-label="Zavrieť terminál"]')).not.toBeNull())
    ;(target.querySelector('[aria-label="Zavrieť terminál"]') as HTMLButtonElement).click()
    await vi.waitFor(() => expect(calls.some((c) => c.method === 'DELETE' && c.url.endsWith('/api/terminals/lead-1'))).toBe(true))
  } finally {
    await unmount(app)
  }
})

function openMenu(target: HTMLElement) {
  ;(target.querySelector('[aria-label="Nová záložka"]') as HTMLButtonElement).click()
}

it('should show the launch failure inside the menu when the launch came from the menu', async () => {
  stubFetch([lead()], { postStatus: 500, postBody: { error: 'claude nenájdený' } })
  const { target, app } = await render()
  try {
    await vi.waitFor(() => expect(target.querySelector('[aria-label="Nová záložka"]')).not.toBeNull())
    openMenu(target)
    await vi.waitFor(() => expect(target.querySelector('.menu')).not.toBeNull())
    button(target, 'Spustiť Vedenie').click()
    await vi.waitFor(() => expect(target.querySelector('.menu')?.textContent).toContain('Terminál sa nepodarilo spustiť: claude nenájdený'))
  } finally {
    await unmount(app)
  }
})

it('should show a failed pre-start check in the menu instead of an empty Remote Control name', async () => {
  stubFetch([lead()], { preflightStatus: 500 })
  const { target, app } = await render()
  try {
    await vi.waitFor(() => expect(target.querySelector('[aria-label="Nová záložka"]')).not.toBeNull())
    openMenu(target)
    await vi.waitFor(() => expect(target.querySelector('.menu')?.textContent).toContain('Kontrola pred štartom zlyhala: preflight exploded'))
    expect(target.querySelector('.menu')?.textContent).not.toContain('Remote Control „“')
  } finally {
    await unmount(app)
  }
})

it('should not offer the bez povolení chip when the lead cell does not allow bypass', async () => {
  stubFetch([lead()], { rolesLeadMode: 'bypassPermissions', rolesAllowBypass: false })
  const { target, app } = await render()
  try {
    await vi.waitFor(() => expect(target.querySelector('[aria-label="Nová záložka"]')).not.toBeNull())
    openMenu(target)
    await vi.waitFor(() => expect(calls.some((c) => c.url.endsWith('/api/roles'))).toBe(true))
    const menu = target.querySelector('.menu') as HTMLElement
    await vi.waitFor(() => expect(button(menu, 'predvolený')).toBeTruthy())
    expect(menu.textContent).not.toContain('bez povolení')
    // The stored bypass mode of the table is not preselected when it cannot be launched.
    expect(button(menu, 'predvolený').getAttribute('aria-pressed')).toBe('true')
  } finally {
    await unmount(app)
  }
})

it('should offer the bez povolení chip when the lead cell leaves allow_bypass unset', async () => {
  stubFetch([lead()])
  const { target, app } = await render()
  try {
    await vi.waitFor(() => expect(target.querySelector('[aria-label="Nová záložka"]')).not.toBeNull())
    openMenu(target)
    await vi.waitFor(() => expect(target.querySelector('.menu')?.textContent).toContain('bez povolení'))
  } finally {
    await unmount(app)
  }
})

it('should press the default mode chip again each time the menu opens', async () => {
  stubFetch([lead()], { rolesAllowBypass: true })
  const { target, app } = await render()
  try {
    await vi.waitFor(() => expect(target.querySelector('[aria-label="Nová záložka"]')).not.toBeNull())
    openMenu(target)
    await vi.waitFor(() => expect(target.querySelector('.menu')).not.toBeNull())
    button(target, 'bez povolení').click()
    await vi.waitFor(() => expect(button(target, 'bez povolení').getAttribute('aria-pressed')).toBe('true'))
    openMenu(target) // closes
    await vi.waitFor(() => expect(target.querySelector('.menu')).toBeNull())
    openMenu(target)
    await vi.waitFor(() => expect(target.querySelector('.menu')).not.toBeNull())
    // The lead's own badge also reads "predvolený", so look inside the launcher menu.
    const menu = target.querySelector('.menu') as HTMLElement
    expect(button(menu, 'predvolený').getAttribute('aria-pressed')).toBe('true')
    expect(button(menu, 'bez povolení').getAttribute('aria-pressed')).toBe('false')
  } finally {
    await unmount(app)
  }
})

it('should show the pre-start warnings of a launch under the tab bar', async () => {
  stubFetch([], { postBody: { id: 'lead-2', label: 'Vedenie', warnings: ['ANTHROPIC_API_KEY je nastavený', 'CLAUDECODE je nastavený'] } })
  const { target, app } = await render()
  try {
    await vi.waitFor(() => expect(target.textContent).toContain('Žiadny terminál.'))
    button(target, 'Nové Vedenie').click()
    await vi.waitFor(() => expect(target.querySelector('.launch-warnings')).not.toBeNull())
    const lines = [...target.querySelectorAll('.launch-warnings div')].map((d) => d.textContent)
    expect(lines).toEqual(['ANTHROPIC_API_KEY je nastavený', 'CLAUDECODE je nastavený'])
  } finally {
    await unmount(app)
  }
})

async function chooseMode(target: HTMLElement, label: string) {
  await vi.waitFor(() => expect(target.querySelector('button.mode-badge')).not.toBeNull())
  ;(target.querySelector('button.mode-badge') as HTMLButtonElement).click()
  await vi.waitFor(() => expect(target.querySelector('fieldset')).not.toBeNull())
  const row = [...target.querySelectorAll('fieldset button')].find((b) => b.textContent?.includes(label))!
  ;(row as HTMLButtonElement).click()
}

it('should send two Shift+Tab presses when switching from default to plan', async () => {
  stubFetch([lead()])
  const { target, app } = await render()
  try {
    await chooseMode(target, 'plán')
    expect(g.__sentKeys).toEqual(['\x1b[Z\x1b[Z'])
    await vi.waitFor(() => expect(target.querySelector('button.mode-badge')?.textContent).toContain('→ plán…'))
  } finally {
    await unmount(app)
  }
})

it('should send nothing while the terminal shows a permission prompt', async () => {
  g.__visibleLines = ['❯ 1. Yes']
  stubFetch([lead()])
  const { target, app } = await render()
  try {
    await chooseMode(target, 'plán')
    await vi.waitFor(() => expect(target.textContent).toContain('V termináli je otvorená otázka alebo žiadosť o povolenie. Odpovedz na ňu a potom prepni režim.'))
    expect(g.__sentKeys).toEqual([])
  } finally {
    await unmount(app)
  }
})

it('should say so and set no pending when the terminal is open in another window', async () => {
  g.__keysAccepted = false
  stubFetch([lead()])
  const { target, app } = await render()
  try {
    await chooseMode(target, 'plán')
    await vi.waitFor(() => expect(target.textContent).toContain('Tento terminál je otvorený v inom okne.'))
    expect(target.querySelector('button.mode-badge')?.textContent).not.toContain('→')
  } finally {
    await unmount(app)
  }
})

it('should say the mode cannot be switched by key when the session is in dontAsk', async () => {
  stubFetch([lead({ permission_mode: 'dontAsk' })])
  const { target, app } = await render()
  try {
    await chooseMode(target, 'plán')
    await vi.waitFor(() => expect(target.textContent).toContain('Tento režim sa nedá prepnúť klávesou.'))
    expect(g.__sentKeys).toEqual([])
  } finally {
    await unmount(app)
  }
})

it('should send nothing while the terminal is still replaying its scrollback', async () => {
  g.__replaying = true
  stubFetch([lead()])
  const { target, app } = await render()
  try {
    await chooseMode(target, 'plán')
    await vi.waitFor(() => expect(target.textContent).toContain('Terminál sa ešte načítava. Skús to o chvíľu.'))
    expect(g.__sentKeys).toEqual([])
    expect(target.querySelector('button.mode-badge')?.textContent).not.toContain('→')
  } finally {
    await unmount(app)
  }
})

it('should select the tab of a lead whose mode badge is clicked', async () => {
  sessionStorage.setItem('stratus-terminal-selected', 'lead-1')
  stubFetch([lead(), lead({ id: 'lead-2', label: 'Vedenie 2' })])
  const { target, app } = await render()
  try {
    await vi.waitFor(() => expect(target.querySelectorAll('button.mode-badge').length).toBe(2))
    const tabs = () => [...target.querySelectorAll('[role="tab"]')]
    expect(tabs()[0].getAttribute('aria-selected')).toBe('true')
    ;(target.querySelectorAll('button.mode-badge')[1] as HTMLButtonElement).click()
    await vi.waitFor(() => expect(tabs()[1].getAttribute('aria-selected')).toBe('true'))
  } finally {
    await unmount(app)
  }
})

it('should show only the waits of the active terminal above it', async () => {
  stubFetch([lead({ id: 'lead-1' }), lead({ id: 'lead-2', label: 'Vedenie 2' })])
  const wait = (id: string, terminal_id: string, flow_title: string) =>
    ({ id, kind: 'permission', session_id: 's1', terminal_id, flow_title, tool_name: 'Bash', state: 'terminal', created_at: '' }) as Wait
  appState.dashboard = { waits: [wait('w1', 'lead-1', 'Prvý flow'), wait('w2', 'lead-2', 'Druhý flow')] } as never
  const { target, app } = await render()
  try {
    await vi.waitFor(() => expect(target.textContent).toContain('Prvý flow'))
    expect(target.textContent).not.toContain('Druhý flow')
  } finally {
    await unmount(app)
    appState.dashboard = null
  }
})

// A microphone and Web Audio without hardware: each getUserMedia call answers a stream with one track.
function stubAudio(opts: { denied?: boolean } = {}): { stop: Mock }[] {
  const tracks: { stop: Mock }[] = []
  class FakeAudioContext {
    state = 'running'
    sampleRate = 16000
    destination = {}
    resume = vi.fn(() => Promise.resolve())
    close = vi.fn(() => Promise.resolve())
    createMediaStreamSource() {
      return { connect: vi.fn(), disconnect: vi.fn() }
    }
    createScriptProcessor() {
      return { connect: vi.fn(), disconnect: vi.fn(), onaudioprocess: null }
    }
  }
  vi.stubGlobal('AudioContext', FakeAudioContext)
  vi.stubGlobal('navigator', {
    mediaDevices: {
      getUserMedia: vi.fn(async () => {
        if (opts.denied) throw new Error('NotAllowedError')
        const track = { stop: vi.fn() }
        tracks.push(track)
        return { getTracks: () => [track] }
      }),
    },
  })
  return tracks
}

const voiceToggles = (target: HTMLElement) =>
  [...target.querySelectorAll('button[title="Hlasový režim"]')] as HTMLButtonElement[]

it('should show the voice toggle on lead and coordinator tabs, not on a shell', async () => {
  stubFetch([
    lead(),
    lead({ id: 'coord-1', kind: 'coordinator', label: 'Koordinátor' }),
    lead({ id: 'shell-1', kind: 'shell', label: 'Terminál', permission_mode: '' }),
  ])
  const { target, app } = await render()
  try {
    await vi.waitFor(() => expect(target.querySelectorAll('.tab')).toHaveLength(3))
    const tabs = [...target.querySelectorAll('.tab')]
    expect(tabs.map((t) => t.querySelector('button[title="Hlasový režim"]') !== null)).toEqual([true, true, false])
    expect(voiceToggles(target).map((b) => b.getAttribute('aria-pressed'))).toEqual(['false', 'false'])
  } finally {
    await unmount(app)
  }
})

it('should turn voice mode off on one tab when it is turned on for another', async () => {
  const tracks = stubAudio()
  stubFetch([lead(), lead({ id: 'lead-2', label: 'Vedenie 2' })])
  const { target, app } = await render()
  try {
    await vi.waitFor(() => expect(voiceToggles(target)).toHaveLength(2))
    voiceToggles(target)[0].click()
    await vi.waitFor(() => expect(voiceToggles(target)[0].getAttribute('aria-pressed')).toBe('true'))
    await vi.waitFor(() => expect(tracks).toHaveLength(1))

    voiceToggles(target)[1].click()
    await vi.waitFor(() => expect(voiceToggles(target)[1].getAttribute('aria-pressed')).toBe('true'))
    expect(voiceToggles(target)[0].getAttribute('aria-pressed')).toBe('false')
    await vi.waitFor(() => expect(tracks[0].stop).toHaveBeenCalled())
    await vi.waitFor(() => expect(tracks).toHaveLength(2))
    expect(tracks[1].stop).not.toHaveBeenCalled()
  } finally {
    await unmount(app)
  }
})

it('should stop the microphone tracks when voice mode is turned off', async () => {
  const tracks = stubAudio()
  stubFetch([lead()])
  const { target, app } = await render()
  try {
    await vi.waitFor(() => expect(voiceToggles(target)).toHaveLength(1))
    voiceToggles(target)[0].click()
    await vi.waitFor(() => expect(calls.some((c) => c.url.endsWith('/api/waits'))).toBe(true))
    expect(tracks[0].stop).not.toHaveBeenCalled()

    voiceToggles(target)[0].click()
    await vi.waitFor(() => expect(tracks[0].stop).toHaveBeenCalled())
    expect(voiceToggles(target)[0].getAttribute('aria-pressed')).toBe('false')
  } finally {
    await unmount(app)
  }
})

it('should say so when the microphone cannot be turned on', async () => {
  vi.spyOn(console, 'warn').mockImplementation(() => {})
  stubAudio({ denied: true })
  stubFetch([lead()])
  const { target, app } = await render()
  try {
    await vi.waitFor(() => expect(voiceToggles(target)).toHaveLength(1))
    voiceToggles(target)[0].click()
    await vi.waitFor(() => expect(target.textContent).toContain('Mikrofón sa nepodarilo zapnúť.'))
    expect(voiceToggles(target)[0].getAttribute('aria-pressed')).toBe('false')
  } finally {
    await unmount(app)
    vi.restoreAllMocks()
  }
})

it('should offer an OpenCode block between Vedenie and Terminál that posts kind opencode', async () => {
  stubFetch([lead()], { postBody: { id: 'oc-1', label: 'OpenCode', warnings: [] } })
  const { target, app } = await render()
  try {
    await vi.waitFor(() => expect(target.querySelector('[aria-label="Nová záložka"]')).not.toBeNull())
    openMenu(target)
    await vi.waitFor(() => expect(target.querySelector('.menu')).not.toBeNull())
    const blocks = [...target.querySelectorAll('.menu .menu-block')] as HTMLElement[]
    expect(blocks.map((b) => b.querySelector('.menu-title')?.textContent)).toEqual(['Vedenie', 'OpenCode', 'Terminál'])
    expect(blocks[1].querySelector('.menu-line')?.textContent).toBe('tvoje modely a nastavenia z OpenCode')
    blocks[1].click()
    await vi.waitFor(() => expect(calls.some((c) => c.method === 'POST')).toBe(true))
    expect(JSON.parse(calls.find((c) => c.method === 'POST')!.body!)).toEqual({ kind: 'opencode' })
  } finally {
    await unmount(app)
  }
})
