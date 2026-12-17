// @vitest-environment jsdom
import { it, expect, vi, afterEach } from 'vitest'
import { mount, unmount, flushSync } from 'svelte'
import Settings from './Settings.svelte'

const { updateQuestionsConfig } = vi.hoisted(() => ({ updateQuestionsConfig: vi.fn() }))
vi.mock('$lib/api', async (orig) => ({
  ...(await orig<Record<string, unknown>>()),
  getLLMConfig: async () => ({ provider: '', model: '', api_key: '', base_url: '', timeout: 0, max_tokens: 0, temperature: 0, max_retries: 0, concurrency: 0 }),
  getWikiConfig: async () => ({ enabled: false, ingest_on_event: true, max_pages_per_ingest: 20, staleness_threshold: 0.7, max_page_size_tokens: 4096, vault_path: '' }),
  getLanguage: async () => ({ language: 'sk' }),
  getQuestionsConfig: async () => ({ wait_seconds: 60 }),
  updateQuestionsConfig,
}))

async function settle() { for (let i = 0; i < 10; i++) await Promise.resolve(); flushSync() }

async function render() {
  vi.stubGlobal('fetch', vi.fn(() => new Promise(() => {}))) // other cards load their own data; never answer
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

afterEach(() => { updateQuestionsConfig.mockReset(); vi.unstubAllGlobals() })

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
