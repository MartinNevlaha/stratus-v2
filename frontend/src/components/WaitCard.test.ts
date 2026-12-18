// @vitest-environment jsdom
import { it, expect, vi, afterEach } from 'vitest'
import { mount, unmount, flushSync } from 'svelte'
import WaitCard from './WaitCard.svelte'
import { terminalFocus } from '$lib/terminalFocus.svelte'
import type { Wait } from '$lib/types'

const { answerWait, releaseWait } = vi.hoisted(() => ({ answerWait: vi.fn(), releaseWait: vi.fn() }))
vi.mock('$lib/api', () => ({ answerWait, releaseWait }))

function question(over: Record<string, unknown> = {}) {
  return {
    question: 'q', header: 'Voľba', multiSelect: false,
    options: [
      { label: 'v1', description: 'prvá možnosť' },
      { label: 'v2', description: 'druhá možnosť' },
    ],
    ...over,
  }
}

function makeWait(over: Partial<Wait> = {}): Wait {
  return {
    id: 'w1', kind: 'question', session_id: 'abcdef123456', state: 'held',
    created_at: '2026-12-17T10:00:00Z', questions: [question()],
    ...over,
  } as Wait
}

function render(wait: Wait) {
  const target = document.createElement('div')
  document.body.appendChild(target)
  const app = mount(WaitCard, { target, props: { wait } })
  return { target, cleanup: async () => { await unmount(app); target.remove() } }
}

function byText<T extends Element>(target: Element, selector: string, text: string): T {
  const el = [...target.querySelectorAll<T>(selector)].find(e => e.textContent?.trim() === text)
  if (!el) throw new Error(`no ${selector} with text "${text}"`)
  return el
}

function type(input: HTMLInputElement, value: string) {
  input.value = value
  input.dispatchEvent(new Event('input', { bubbles: true }))
  flushSync()
}

async function settle() { for (let i = 0; i < 5; i++) await Promise.resolve(); flushSync() }

afterEach(() => {
  answerWait.mockReset(); releaseWait.mockReset(); terminalFocus.id = null
})

it('should answer at once when a single-select option is clicked', async () => {
  answerWait.mockResolvedValue({})
  const { target, cleanup } = render(makeWait())
  try {
    expect(target.textContent).toContain('prvá možnosť')
    expect(target.textContent).toContain('Voľba')
    byText<HTMLElement>(target, '.o-label', 'v2').click()
    expect(answerWait).toHaveBeenCalledWith('w1', { q: 'v2' })
  } finally { await cleanup() }
})

it('should join multi-select labels with a comma and space', async () => {
  answerWait.mockResolvedValue({})
  const { target, cleanup } = render(makeWait({ questions: [question({ multiSelect: true })] }))
  try {
    const boxes = target.querySelectorAll<HTMLInputElement>('input[type=checkbox]')
    boxes[0].click(); boxes[1].click(); flushSync()
    byText<HTMLButtonElement>(target, 'button', 'Odoslať odpoveď').click()
    expect(answerWait).toHaveBeenCalledWith('w1', { q: 'v1, v2' })
  } finally { await cleanup() }
})

it('should send the custom answer typed into Iná odpoveď', async () => {
  answerWait.mockResolvedValue({})
  const { target, cleanup } = render(makeWait())
  try {
    byText<HTMLButtonElement>(target, 'button', 'Iná odpoveď…').click(); flushSync()
    type(target.querySelector<HTMLInputElement>('input[type=text]')!, '  vlastná  ')
    byText<HTMLButtonElement>(target, 'button', 'Odoslať odpoveď').click()
    expect(answerWait).toHaveBeenCalledWith('w1', { q: 'vlastná' })
  } finally { await cleanup() }
})

it('should append the custom answer after the ticked labels when multi-select', async () => {
  answerWait.mockResolvedValue({})
  const { target, cleanup } = render(makeWait({ questions: [question({ multiSelect: true })] }))
  try {
    const boxes = target.querySelectorAll<HTMLInputElement>('input[type=checkbox]')
    boxes[1].click(); boxes[2].click(); flushSync()
    type(target.querySelector<HTMLInputElement>('input[type=text]')!, 'iné')
    byText<HTMLButtonElement>(target, 'button', 'Odoslať odpoveď').click()
    expect(answerWait).toHaveBeenCalledWith('w1', { q: 'v2, iné' })
  } finally { await cleanup() }
})

it('should keep Odoslať odpoveď disabled until every question has an answer', async () => {
  const { target, cleanup } = render(makeWait({
    questions: [question({ question: 'a' }), question({ question: 'b' })],
  }))
  try {
    const send = byText<HTMLButtonElement>(target, 'button', 'Odoslať odpoveď')
    expect(send.disabled).toBe(true)
    target.querySelector<HTMLInputElement>('input[name$="-0"]')!.click(); flushSync()
    expect(send.disabled).toBe(true)
    target.querySelector<HTMLInputElement>('input[name$="-1"]')!.click(); flushSync()
    expect(send.disabled).toBe(false)
  } finally { await cleanup() }
})

it('should release the question when Odpovedať v termináli is clicked', async () => {
  releaseWait.mockResolvedValue({})
  const { target, cleanup } = render(makeWait())
  try {
    byText<HTMLButtonElement>(target, 'button', 'Odpovedať v termináli').click()
    expect(releaseWait).toHaveBeenCalledWith('w1')
  } finally { await cleanup() }
})

it('should show the server message in an alert when answering fails', async () => {
  answerWait.mockRejectedValue(new Error('409 už je v termináli'))
  const { target, cleanup } = render(makeWait())
  try {
    byText<HTMLElement>(target, '.o-label', 'v1').click()
    await settle()
    expect(target.querySelector('[role=alert]')?.textContent).toContain('409 už je v termináli')
  } finally { await cleanup() }
})

it('should set terminalFocus when Otvoriť terminál is clicked', async () => {
  const { target, cleanup } = render(makeWait({ terminal_id: 't9' }))
  try {
    byText<HTMLButtonElement>(target, 'button', 'Otvoriť terminál').click()
    expect(terminalFocus.id).toBe('t9')
  } finally { await cleanup() }
})

it('should not show Otvoriť terminál when the wait has no terminal', async () => {
  const { target, cleanup } = render(makeWait())
  try {
    expect(target.textContent).not.toContain('Otvoriť terminál')
  } finally { await cleanup() }
})

it('should show the flow title or the session prefix in the header', async () => {
  const a = render(makeWait({ flow_title: 'Môj flow' }))
  const b = render(makeWait())
  try {
    expect(a.target.textContent).toContain('Môj flow')
    expect(b.target.textContent).toContain('Relácia abcdef12')
    expect(b.target.textContent).not.toContain('abcdef123')
  } finally { await a.cleanup(); await b.cleanup() }
})

it('should show only the question and a note when the question is in the terminal', async () => {
  const { target, cleanup } = render(makeWait({ state: 'terminal' }))
  try {
    expect(target.textContent).toContain('q')
    expect(target.textContent).toContain('Otázka je v termináli.')
    expect(target.querySelector('input')).toBeNull()
    expect(target.textContent).not.toContain('Odpovedať v termináli')
  } finally { await cleanup() }
})

it('should show the command of a permission request', async () => {
  const { target, cleanup } = render(makeWait({
    kind: 'permission', tool_name: 'Bash', detail: 'rm -rf build', questions: undefined, state: 'terminal',
  }))
  try {
    expect(target.textContent).toContain('Povolenie: Bash')
    expect(target.querySelector('code')?.textContent).toBe('rm -rf build')
    expect(target.textContent).toContain('Povoľuje sa v termináli.')
  } finally { await cleanup() }
})

it('should give the radio groups of two cards for one wait different names', async () => {
  const w = makeWait({ questions: [question({ multiSelect: false }), question({ question: 'b' })] })
  const a = render(w)
  const b = render(w)
  try {
    const names = (t: Element) => new Set([...t.querySelectorAll<HTMLInputElement>('input[type=radio]')].map(i => i.name))
    const na = names(a.target), nb = names(b.target)
    expect(na.size).toBe(2)
    for (const n of na) expect(nb.has(n)).toBe(false)
  } finally { await a.cleanup(); await b.cleanup() }
})

it('should keep the buttons disabled after the answer was sent until the card goes away', async () => {
  answerWait.mockResolvedValue({})
  const { target, cleanup } = render(makeWait({ questions: [question({ multiSelect: true })] }))
  try {
    target.querySelectorAll<HTMLInputElement>('input[type=checkbox]')[0].click(); flushSync()
    byText<HTMLButtonElement>(target, 'button', 'Odoslať odpoveď').click()
    await settle()
    expect(answerWait).toHaveBeenCalledTimes(1)
    expect(byText<HTMLButtonElement>(target, 'button', 'Odoslať odpoveď').disabled).toBe(true)
    expect(byText<HTMLButtonElement>(target, 'button', 'Odpovedať v termináli').disabled).toBe(true)
  } finally { await cleanup() }
})

it('should keep the buttons disabled after the question was released', async () => {
  releaseWait.mockResolvedValue({})
  const { target, cleanup } = render(makeWait())
  try {
    byText<HTMLButtonElement>(target, 'button', 'Odpovedať v termináli').click()
    await settle()
    expect(byText<HTMLButtonElement>(target, 'button', 'Odpovedať v termináli').disabled).toBe(true)
  } finally { await cleanup() }
})

it('should enable the buttons again when answering fails', async () => {
  answerWait.mockRejectedValue(new Error('500 {"error":"zlyhalo"}'))
  const { target, cleanup } = render(makeWait())
  try {
    byText<HTMLElement>(target, '.o-label', 'v1').click()
    await settle()
    expect(target.querySelector('[role=alert]')?.textContent).toBe('zlyhalo')
    expect(byText<HTMLButtonElement>(target, 'button', 'Odpovedať v termináli').disabled).toBe(false)
  } finally { await cleanup() }
})

it('should render options that share a label', async () => {
  const dup = question({ options: [{ label: 'rovnaká', description: 'a' }, { label: 'rovnaká', description: 'b' }] })
  const one = render(makeWait({ questions: [dup] }))
  const many = render(makeWait({ questions: [{ ...dup, multiSelect: true }] }))
  try {
    expect(one.target.querySelectorAll('.option:not(.other)').length).toBe(2)
    expect(many.target.querySelectorAll('input[type=checkbox]').length).toBe(3)
  } finally { await one.cleanup(); await many.cleanup() }
})

it('should offer no flow grant on a permission request of a flow', async () => {
  const { target, cleanup } = render(makeWait({
    kind: 'permission', state: 'terminal', tool_name: 'Bash', detail: 'git push origin main', questions: undefined,
    flow_id: 'f1', flow_title: 'Môj flow', release_kind: 'push',
  } as unknown as Partial<Wait>))
  try {
    const buttons = [...target.querySelectorAll('button')].map(b => b.textContent?.trim())
    expect(buttons).not.toContain('Povoliť do konca flow')
    expect(target.textContent).toContain('Povoľuje sa v termináli.')
  } finally { await cleanup() }
})
