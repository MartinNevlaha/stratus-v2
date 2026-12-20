// @vitest-environment jsdom
import { it, expect, vi, afterEach } from 'vitest'
import { mount, unmount, flushSync } from 'svelte'
import Settings from './Settings.svelte'

const { updateQuestionsConfig, updateLLMConfig } = vi.hoisted(() => ({ updateQuestionsConfig: vi.fn(), updateLLMConfig: vi.fn() }))
vi.mock('$lib/api', async (orig) => ({
  ...(await orig<Record<string, unknown>>()),
  getLLMConfig: async () => ({ provider: '', model: '', api_key: '', base_url: '', timeout: 0, max_tokens: 0, temperature: 0, max_retries: 0, concurrency: 0 }),
  getWikiConfig: async () => ({ enabled: false, ingest_on_event: true, max_pages_per_ingest: 20, staleness_threshold: 0.7, max_page_size_tokens: 4096, vault_path: '' }),
  getLanguage: async () => ({ language: 'sk' }),
  getQuestionsConfig: async () => ({ wait_seconds: 60 }),
  updateQuestionsConfig,
  updateLLMConfig,
}))

async function settle() { for (let i = 0; i < 30; i++) await Promise.resolve(); flushSync() }

const voiceLoaded = {
  stt: { endpoint: 'http://localhost:8011', model: 'matoog/whisper-large-v3-turbo-sk-ct2', language: 'sk', has_key: true },
  tts: { endpoint: 'https://speech.example.com', model: 'speaches-ai/piper-sk_SK-lili-medium', voice: 'lili', has_key: false },
  silence_ms: 800,
}

// voicePut answers PUT /api/config/voice; the tests set it per case.
let voicePut: (body: unknown) => Response = () => new Response('{}', { status: 500 })
const voicePuts: unknown[] = []

const verifyPuts: unknown[] = []
const costPuts: unknown[] = []
// When set, loading the verify and cost settings fails with a 500.
let configLoadFails = false

// The voice and verify cards talk to the server through fetch; the other cards load their own data and never get an answer.
function stubFetch() {
  vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const path = new URL(String(input), 'http://localhost').pathname
    if (configLoadFails && (path === '/api/config/verify' || path === '/api/config/cost') && init?.method !== 'PUT') {
      return new Response(JSON.stringify({ error: 'boom' }), { status: 500 })
    }
    if (path === '/api/config/verify') {
      if (init?.method === 'PUT') {
        const body = JSON.parse(String(init.body))
        verifyPuts.push(body)
        return new Response(JSON.stringify(body))
      }
      return new Response(JSON.stringify({ command: 'make check', timeout_seconds: 120 }))
    }
    if (path === '/api/config/cost') {
      if (init?.method === 'PUT') {
        const body = JSON.parse(String(init.body))
        costPuts.push(body)
        return new Response(JSON.stringify(body))
      }
      return new Response(JSON.stringify({ session_usd: 10, flow_usd: 0, five_hour_percent: 80 }))
    }
    if (path !== '/api/config/voice') return new Promise(() => {})
    if (init?.method === 'PUT') {
      const body = JSON.parse(String(init.body))
      voicePuts.push(body)
      return voicePut(body)
    }
    return new Response(JSON.stringify(voiceLoaded))
  }))
}

async function render() {
  stubFetch()
  const target = document.createElement('div')
  document.body.appendChild(target)
  const app = mount(Settings, { target })
  await settle()
  return { target, cleanup: async () => { await unmount(app); target.remove() } }
}

function type(input: HTMLInputElement, value: string) {
  input.value = value
  input.dispatchEvent(new Event('input', { bubbles: true }))
  flushSync()
}

function saveButton(target: Element): HTMLButtonElement {
  const section = [...target.querySelectorAll('section')].find(s => s.textContent?.includes('Otázky od Clauda'))!
  return [...section.querySelectorAll('button')].find(b => b.textContent?.trim() === 'Uložiť')!
}

afterEach(() => { updateQuestionsConfig.mockReset(); updateLLMConfig.mockReset(); voicePuts.length = 0; verifyPuts.length = 0; costPuts.length = 0; configLoadFails = false; vi.unstubAllGlobals() })

it('should disable Uložiť when the question wait field is empty or not a whole number', async () => {
  const { target, cleanup } = await render()
  try {
    const input = target.querySelector<HTMLInputElement>('#question-wait-seconds')!
    expect(input.value).toBe('60')
    expect(saveButton(target).disabled).toBe(false)
    type(input, '')
    expect(saveButton(target).disabled).toBe(true)
    type(input, '2.5')
    expect(saveButton(target).disabled).toBe(true)
    type(input, '30')
    expect(saveButton(target).disabled).toBe(false)
  } finally { await cleanup() }
})

it('should show the server message without the status prefix when saving the question wait fails', async () => {
  updateQuestionsConfig.mockRejectedValue(new Error('400 {"error":"wait_seconds must be between 0 and 600"}'))
  const { target, cleanup } = await render()
  try {
    saveButton(target).click()
    await settle()
    expect(target.querySelector('.err-msg')?.textContent).toBe('wait_seconds must be between 0 and 600')
  } finally { await cleanup() }
})

it('should not offer deploy commands', async () => {
  const { target, cleanup } = await render()
  try {
    expect(target.querySelector('#deploy-commands')).toBeNull()
    expect(target.textContent).not.toContain('Jeden príkaz na riadok')
  } finally { await cleanup() }
})

function voiceSection(target: Element): HTMLElement {
  return [...target.querySelectorAll<HTMLElement>('section')].find(s => s.querySelector('h3')?.textContent === 'Hlas')!
}

function field(section: HTMLElement, label: string): HTMLInputElement {
  const l = [...section.querySelectorAll('label')].find(l => l.textContent?.trim() === label)
  if (!l) throw new Error(`no field ${label}`)
  return section.querySelector<HTMLInputElement>('#' + l.htmlFor)!
}

function saveVoice(section: HTMLElement) {
  ;[...section.querySelectorAll('button')].find(b => b.textContent?.trim() === 'Uložiť')!.click()
}

it('should show the loaded voice settings without any key and say which key is stored', async () => {
  const { target, cleanup } = await render()
  try {
    const section = voiceSection(target)
    expect(field(section, 'Prepis: adresa').value).toBe('http://localhost:8011')
    expect(field(section, 'Prepis: model').value).toBe('matoog/whisper-large-v3-turbo-sk-ct2')
    expect(field(section, 'Prepis: jazyk').value).toBe('sk')
    expect(field(section, 'Hlas: adresa').value).toBe('https://speech.example.com')
    expect(field(section, 'Hlas: model').value).toBe('speaches-ai/piper-sk_SK-lili-medium')
    expect(field(section, 'Hlas: hlas').value).toBe('lili')
    expect(field(section, 'Pauza na konci vety (ms)').value).toBe('800')
    for (const label of ['Prepis: kľúč', 'Hlas: kľúč']) {
      expect(field(section, label).type).toBe('password')
      expect(field(section, label).value).toBe('')
    }
    expect(section.textContent?.match(/Kľúč je uložený/g)?.length).toBe(1)
    expect(field(section, 'Prepis: kľúč').parentElement!.textContent).toContain('Kľúč je uložený')
  } finally { await cleanup() }
})

it('should save the voice settings through PUT /api/config/voice, sending only a typed key', async () => {
  voicePut = () => new Response(JSON.stringify({ ...voiceLoaded, tts: { ...voiceLoaded.tts, has_key: true }, silence_ms: 1200 }))
  const { target, cleanup } = await render()
  try {
    const section = voiceSection(target)
    type(field(section, 'Pauza na konci vety (ms)'), '1200')
    type(field(section, 'Hlas: kľúč'), 'tts-secret')
    saveVoice(section)
    await settle()
    expect(voicePuts).toEqual([{
      stt: { endpoint: 'http://localhost:8011', model: 'matoog/whisper-large-v3-turbo-sk-ct2', language: 'sk' },
      tts: { endpoint: 'https://speech.example.com', model: 'speaches-ai/piper-sk_SK-lili-medium', voice: 'lili', api_key: 'tts-secret' },
      silence_ms: 1200,
    }])
    expect(section.querySelector('.ok-msg')?.textContent).toBe('Uložené')
    expect(field(section, 'Hlas: kľúč').value).toBe('')
    expect(section.innerHTML).not.toContain('tts-secret')
    expect(section.textContent?.match(/Kľúč je uložený/g)?.length).toBe(2)
  } finally { await cleanup() }
})

it('should show the server message when saving the voice settings fails', async () => {
  voicePut = () => new Response(JSON.stringify({ error: 'silence_ms must be between 300 and 3000' }), { status: 400 })
  const { target, cleanup } = await render()
  try {
    const section = voiceSection(target)
    type(field(section, 'Pauza na konci vety (ms)'), '100')
    saveVoice(section)
    await settle()
    expect(voicePuts).toHaveLength(1)
    expect(section.querySelector('.err-msg')?.textContent).toBe('silence_ms must be between 300 and 3000')
  } finally { await cleanup() }
})

it('should clear a stored key with Zmazať kľúč, shown only next to a stored key', async () => {
  voicePut = () => new Response(JSON.stringify({ ...voiceLoaded, stt: { ...voiceLoaded.stt, has_key: false } }))
  const { target, cleanup } = await render()
  try {
    const section = voiceSection(target)
    const clearButtons = () => [...section.querySelectorAll('button')].filter(b => b.textContent?.trim() === 'Zmazať kľúč')
    expect(clearButtons()).toHaveLength(1)
    expect(field(section, 'Prepis: kľúč').parentElement!.textContent).toContain('Zmazať kľúč')
    clearButtons()[0].click()
    await settle()
    expect(voicePuts).toEqual([{
      stt: { endpoint: 'http://localhost:8011', model: 'matoog/whisper-large-v3-turbo-sk-ct2', language: 'sk', api_key: '' },
      tts: { endpoint: 'https://speech.example.com', model: 'speaches-ai/piper-sk_SK-lili-medium', voice: 'lili' },
      silence_ms: 800,
    }])
    expect(clearButtons()).toHaveLength(0)
    expect(section.textContent).not.toContain('Kľúč je uložený')
  } finally { await cleanup() }
})

it('should send the model context window typed in Global LLM with the LLM config', async () => {
  updateLLMConfig.mockImplementation(async (c: unknown) => c)
  const { target, cleanup } = await render()
  try {
    const section = [...target.querySelectorAll('section')].find(s => s.querySelector('h3')?.textContent === 'Global LLM')!
    type(section.querySelector<HTMLInputElement>('#global-context-tokens')!, '1048576')
    ;[...section.querySelectorAll('button')].find(b => b.textContent?.trim() === 'Save Global LLM')!.click()
    await settle()
    expect(updateLLMConfig).toHaveBeenCalledTimes(1)
    expect(updateLLMConfig.mock.calls[0][0]).toMatchObject({ context_tokens: 1048576 })
  } finally { await cleanup() }
})

it('should say that an empty address turns transcription or speech off', async () => {
  const { target, cleanup } = await render()
  try {
    const card = [...target.querySelectorAll('section')].find(s => s.querySelector('h3')?.textContent === 'Hlas')!
    expect(card.textContent).toContain('Prázdna adresa prepis alebo hlas vypne a zmaže jeho uložený kľúč.')
  } finally {
    await cleanup()
  }
})

function verifySave(target: Element): HTMLButtonElement {
  const section = [...target.querySelectorAll('section')].find(s => s.textContent?.includes('Overenie po dokončení plánu'))!
  return [...section.querySelectorAll('button')].find(b => b.textContent?.trim() === 'Uložiť')!
}

it('should load the verify command and send the edited one', async () => {
  const { target, cleanup } = await render()
  try {
    const command = target.querySelector<HTMLInputElement>('#verify-command')!
    const limit = target.querySelector<HTMLInputElement>('#verify-timeout')!
    expect(command.value).toBe('make check')
    expect(limit.value).toBe('120')
    type(command, 'go test ./...')
    type(limit, '')
    verifySave(target).click()
    await settle()
    expect(verifyPuts).toEqual([{ command: 'go test ./...', timeout_seconds: 0 }])
  } finally { await cleanup() }
})

it('should disable Uložiť for the verify limit when it is outside 10 to 1800 or not whole', async () => {
  const { target, cleanup } = await render()
  try {
    const limit = target.querySelector<HTMLInputElement>('#verify-timeout')!
    for (const bad of ['9', '1801', '2.5']) {
      type(limit, bad)
      expect(verifySave(target).disabled, bad).toBe(true)
    }
    for (const good of ['10', '1800', '']) {
      type(limit, good)
      expect(verifySave(target).disabled, good).toBe(false)
    }
  } finally { await cleanup() }
})

function costSave(target: Element): HTMLButtonElement {
  const section = [...target.querySelectorAll('section')].find(s => s.querySelector('h3')?.textContent === 'Strážca nákladov')!
  return [...section.querySelectorAll('button')].find(b => b.textContent?.trim() === 'Uložiť')!
}

it('should load the cost thresholds and send the edited ones', async () => {
  const { target, cleanup } = await render()
  try {
    const session = target.querySelector<HTMLInputElement>('#cost-session')!
    const flow = target.querySelector<HTMLInputElement>('#cost-flow')!
    const percent = target.querySelector<HTMLInputElement>('#cost-five-hour')!
    expect([session.value, flow.value, percent.value]).toEqual(['10', '0', '80'])
    type(flow, '30.5')
    costSave(target).click()
    await settle()
    expect(costPuts).toEqual([{ session_usd: 10, flow_usd: 30.5, five_hour_percent: 80 }])
  } finally { await cleanup() }
})

it('should disable Uložiť for the cost thresholds when one is out of range or an empty field', async () => {
  const { target, cleanup } = await render()
  try {
    const session = target.querySelector<HTMLInputElement>('#cost-session')!
    const percent = target.querySelector<HTMLInputElement>('#cost-five-hour')!
    for (const [input, bad, good] of [[session, '-1', '10'], [session, '10001', '10'], [session, '', '10'], [percent, '101', '80'], [percent, '82.5', '80']] as const) {
      type(input, bad)
      expect(costSave(target).disabled, bad).toBe(true)
      type(input, good)
      expect(costSave(target).disabled, good).toBe(false)
    }
  } finally { await cleanup() }
})

it('should keep Uložiť disabled for the verify and cost settings when they could not be loaded', async () => {
  configLoadFails = true
  const { target, cleanup } = await render()
  try {
    // The empty fields would otherwise be saved as zeros and switch the cost alerts off.
    expect(verifySave(target).disabled).toBe(true)
    expect(costSave(target).disabled).toBe(true)
    expect(verifyPuts).toEqual([])
    expect(costPuts).toEqual([])
  } finally { await cleanup() }
})
