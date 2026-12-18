// @vitest-environment jsdom
import { it, expect, vi, afterEach } from 'vitest'
import { mount, unmount, flushSync } from 'svelte'
import WaitCard from './WaitCard.svelte'
import { terminalFocus } from '$lib/terminalFocus.svelte'
import type { Wait } from '$lib/types'

const { answerWait, releaseWait, decideWait, grantRelease, refreshDashboard, pushToast } = vi.hoisted(() => ({
  answerWait: vi.fn(), releaseWait: vi.fn(), decideWait: vi.fn(), grantRelease: vi.fn(),
  refreshDashboard: vi.fn(), pushToast: vi.fn(),
}))
vi.mock('$lib/api', () => ({ answerWait, releaseWait, decideWait, grantRelease }))
vi.mock('$lib/store', () => ({ refreshDashboard, pushToast }))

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
  answerWait.mockReset(); releaseWait.mockReset(); decideWait.mockReset(); grantRelease.mockReset()
  refreshDashboard.mockReset(); pushToast.mockReset(); terminalFocus.id = null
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

function releaseWaitOf(over: Partial<Wait> = {}): Wait {
  return makeWait({
    kind: 'release', questions: undefined, flow_id: 'f1', flow_title: 'Môj flow',
    release_kind: 'push', release_kinds: ['push'], command: 'git push origin main', ...over,
  })
}

it('should show a held release command with its decisions', async () => {
  const { target, cleanup } = render(releaseWaitOf())
  try {
    expect(target.querySelector('.wait-who')?.textContent).toBe('Môj flow: push v režime bez povolení')
    expect(target.querySelector('code')?.textContent).toBe('git push origin main')
    for (const label of ['Povoliť raz', 'Povoliť do konca flow', 'Zamietnuť']) byText<HTMLButtonElement>(target, 'button', label)
    expect(target.textContent).toContain('Do konca flow sa povolí: push')
  } finally { await cleanup() }
})

it('should list the release segments above the whole command', async () => {
  const message = 'Popis zmeny, ktorý je dlhý. '.repeat(40)
  const command = `git add -A && git commit -m "$(cat <<'EOF'\nfeat: x\n\n${message}\nEOF\n)" && git push origin HEAD:main --force`
  const { target, cleanup } = render(releaseWaitOf({ command, release_segments: ['git push origin HEAD:main --force'] }))
  try {
    const segments = target.querySelector('.segments')
    expect(segments?.textContent).toContain('Na schválenie:')
    expect([...segments!.querySelectorAll('code')].map(c => c.textContent)).toEqual(['git push origin HEAD:main --force'])
    const box = target.querySelector('pre.command')
    expect(box?.textContent).toBe(command)
    expect(segments!.compareDocumentPosition(box!) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
    expect(target.textContent).not.toContain('Príkaz je skrátený.')
  } finally { await cleanup() }
})

it('should say so when the held command is truncated', async () => {
  const { target, cleanup } = render(releaseWaitOf({ command: 'git commit -m x… (skrátené)', command_truncated: true }))
  try {
    expect(target.querySelector('pre.command')?.textContent).toBe('git commit -m x… (skrátené)')
    expect(target.textContent).toContain('Príkaz je skrátený.')
    expect(target.querySelector('.segments')).toBeNull()
  } finally { await cleanup() }
})

it('should send once, flow or deny for the matching release button', async () => {
  decideWait.mockResolvedValue({ ok: true })
  for (const [label, decision] of [['Povoliť raz', 'once'], ['Povoliť do konca flow', 'flow'], ['Zamietnuť', 'deny']]) {
    const { target, cleanup } = render(releaseWaitOf())
    try {
      byText<HTMLButtonElement>(target, 'button', label).click()
      expect(decideWait).toHaveBeenLastCalledWith('w1', decision)
    } finally { await cleanup() }
  }
})

it('should hide Povoliť do konca flow when the release wait has no flow', async () => {
  const { target, cleanup } = render(releaseWaitOf({ flow_id: undefined, flow_title: undefined }))
  try {
    expect(target.querySelector('.wait-who')?.textContent).toBe('Relácia abcdef12: push v režime bez povolení')
    byText<HTMLButtonElement>(target, 'button', 'Povoliť raz')
    expect(target.textContent).not.toContain('Povoliť do konca flow')
    expect(target.textContent).not.toContain('Do konca flow sa povolí')
  } finally { await cleanup() }
})

it('should name every kind of the command and the one the flow grant covers', async () => {
  const { target, cleanup } = render(releaseWaitOf({ release_kind: 'deploy', release_kinds: ['push', 'deploy'] }))
  try {
    expect(target.querySelector('.wait-who')?.textContent).toBe('Môj flow: push a nasadenie v režime bez povolení')
    expect(target.textContent).toContain('Do konca flow sa povolí: nasadenie')
  } finally { await cleanup() }
})

it('should show a release wait that ended without a decision as ended', async () => {
  const { target, cleanup } = render(releaseWaitOf({ state: 'terminal', terminal_id: 't1' }))
  try {
    expect(target.querySelector('.wait-card')?.classList.contains('ended')).toBe(true)
    expect(target.textContent).toContain('Žiadosť už skončila.')
    expect(target.querySelector('code')?.textContent).toBe('git push origin main')
    for (const label of ['Povoliť raz', 'Povoliť do konca flow', 'Zamietnuť']) expect(target.textContent).not.toContain(label)
    byText<HTMLButtonElement>(target, 'button', 'Otvoriť terminál')
  } finally { await cleanup() }
})

it('should keep the release buttons disabled after a decision was sent', async () => {
  decideWait.mockResolvedValue({ ok: true })
  const { target, cleanup } = render(releaseWaitOf())
  try {
    byText<HTMLButtonElement>(target, 'button', 'Povoliť raz').click()
    await settle()
    byText<HTMLButtonElement>(target, 'button', 'Povoliť raz').click()
    expect(decideWait).toHaveBeenCalledTimes(1)
    for (const label of ['Povoliť raz', 'Povoliť do konca flow', 'Zamietnuť']) {
      expect(byText<HTMLButtonElement>(target, 'button', label).disabled).toBe(true)
    }
  } finally { await cleanup() }
})

it('should show the request as ended and refresh when the wait is no longer held', async () => {
  decideWait.mockRejectedValue(new Error('409 {"error":"wait is not held"}'))
  const { target, cleanup } = render(releaseWaitOf())
  try {
    byText<HTMLButtonElement>(target, 'button', 'Zamietnuť').click()
    await settle()
    expect(target.textContent).toContain('Žiadosť už skončila.')
    expect(target.textContent).not.toContain('Zamietnuť')
    expect(target.querySelector('[role=alert]')).toBeNull()
    expect(refreshDashboard).toHaveBeenCalled()
  } finally { await cleanup() }
})

it('should say the command is allowed once when the flow grant was not saved', async () => {
  decideWait.mockRejectedValue(new Error('409 {"error":"the command is allowed once; the flow grant was not saved because the flow is no longer running"}'))
  const { target, cleanup } = render(releaseWaitOf())
  try {
    byText<HTMLButtonElement>(target, 'button', 'Povoliť do konca flow').click()
    await settle()
    const text = 'Povolené raz; povolenie do konca flow sa neuložilo, flow už skončil.'
    expect(target.querySelector('[role=alert]')?.textContent).toBe(text)
    expect(pushToast).toHaveBeenCalledWith('warn', text)
    expect(byText<HTMLButtonElement>(target, 'button', 'Povoliť raz').disabled).toBe(true)
  } finally { await cleanup() }
})

it('should show the request as ended and refresh when the wait is gone', async () => {
  decideWait.mockRejectedValue(new Error('404 {"error":"wait not found"}'))
  const { target, cleanup } = render(releaseWaitOf())
  try {
    byText<HTMLButtonElement>(target, 'button', 'Povoliť raz').click()
    await settle()
    expect(target.textContent).toContain('Žiadosť už skončila.')
    expect([...target.querySelectorAll<HTMLButtonElement>('button')].filter(b => !b.disabled && b.textContent !== 'Otvoriť terminál')).toEqual([])
    expect(target.querySelector('[role=alert]')).toBeNull()
    expect(refreshDashboard).toHaveBeenCalled()
  } finally { await cleanup() }
})

it('should say the command is allowed once and keep the buttons disabled when saving the flow grant failed', async () => {
  decideWait.mockRejectedValue(new Error('500 {"error":"the command is allowed once; saving the flow grant failed"}'))
  const { target, cleanup } = render(releaseWaitOf())
  try {
    byText<HTMLButtonElement>(target, 'button', 'Povoliť do konca flow').click()
    await settle()
    const text = 'Povolené raz; povolenie do konca flow sa nepodarilo uložiť.'
    expect(target.querySelector('[role=alert]')?.textContent).toBe(text)
    expect(pushToast).toHaveBeenCalledWith('warn', text)
    expect(byText<HTMLButtonElement>(target, 'button', 'Povoliť raz').disabled).toBe(true)
  } finally { await cleanup() }
})

it('should show other decide errors and enable the buttons again only when a retry can help', async () => {
  const cases: [Error, string, boolean][] = [
    [new Error('500 {"error":"decide failed"}'), 'decide failed', true],
    [new TypeError('Failed to fetch'), 'Failed to fetch', true],
    [new Error('409 {"error":"wait is busy"}'), 'wait is busy', false],
    [new Error('400 {"error":"invalid body: unexpected EOF"}'), 'invalid body: unexpected EOF', false],
  ]
  for (const [err, message, enabled] of cases) {
    decideWait.mockRejectedValueOnce(err)
    const { target, cleanup } = render(releaseWaitOf())
    try {
      byText<HTMLButtonElement>(target, 'button', 'Povoliť do konca flow').click()
      await settle()
      expect(target.querySelector('[role=alert]')?.textContent).toBe(message)
      for (const label of ['Povoliť raz', 'Povoliť do konca flow', 'Zamietnuť']) {
        expect(byText<HTMLButtonElement>(target, 'button', label).disabled, `${message}: ${label}`).toBe(!enabled)
      }
    } finally { await cleanup() }
  }
  expect(refreshDashboard).not.toHaveBeenCalled()
})

it('should let the user decide once or deny when the wait belongs to no flow', async () => {
  decideWait.mockRejectedValue(new Error('409 {"error":"the wait belongs to no flow; decide once or deny"}'))
  const { target, cleanup } = render(releaseWaitOf())
  try {
    byText<HTMLButtonElement>(target, 'button', 'Povoliť do konca flow').click()
    await settle()
    expect(target.querySelector('[role=alert]')?.textContent).toBe('the wait belongs to no flow; decide once or deny')
    expect(byText<HTMLButtonElement>(target, 'button', 'Povoliť raz').disabled).toBe(false)
    expect(byText<HTMLButtonElement>(target, 'button', 'Zamietnuť').disabled).toBe(false)
    expect(byText<HTMLButtonElement>(target, 'button', 'Povoliť do konca flow').disabled).toBe(true)
  } finally { await cleanup() }
})

function releasePermission(over: Partial<Wait> = {}): Wait {
  return makeWait({
    kind: 'permission', tool_name: 'Bash', detail: 'git push', questions: undefined, state: 'terminal',
    flow_id: 'f1', flow_title: 'Môj flow', release_kind: 'push', release_kinds: ['push'], ...over,
  })
}

it('should grant the release kind of a permission request until the flow ends', async () => {
  grantRelease.mockResolvedValue({})
  const { target, cleanup } = render(releasePermission())
  try {
    expect(target.textContent).toContain('Túto žiadosť povoľ v termináli; ďalšie pôjdu bez pýtania.')
    byText<HTMLButtonElement>(target, 'button', 'Povoliť do konca flow').click()
    expect(grantRelease).toHaveBeenCalledWith('f1', 'push')
    await settle()
    expect(target.textContent).toContain('Povolené do konca flow')
    expect(target.textContent).not.toContain('Povoliť do konca flow')
    expect(target.textContent).toContain('Túto žiadosť povoľ v termináli; ďalšie pôjdu bez pýtania.')
  } finally { await cleanup() }
})

it('should name the kind a grant covers when the command has several kinds', async () => {
  const { target, cleanup } = render(releasePermission({ release_kinds: ['merge-main', 'push'] }))
  try {
    expect(target.textContent).toContain('Do konca flow sa povolí: push')
  } finally { await cleanup() }
})

it('should name the one kind a grant covers even when the shown command does not reach it', async () => {
  const cut = 'echo krok; '.repeat(15).slice(0, 160)
  const { target, cleanup } = render(releasePermission({ detail: cut, release_kind: 'deploy', release_kinds: ['deploy'] }))
  try {
    expect(target.querySelector('code')?.textContent).toBe(cut)
    expect(target.textContent).toContain('Do konca flow sa povolí: nasadenie')
  } finally { await cleanup() }
})

it('should show the server message when the grant fails', async () => {
  grantRelease.mockRejectedValue(new Error('409 {"error":"conflict: grant release: flow f1 has already ended"}'))
  const { target, cleanup } = render(releasePermission())
  try {
    byText<HTMLButtonElement>(target, 'button', 'Povoliť do konca flow').click()
    await settle()
    expect(target.querySelector('[role=alert]')?.textContent).toBe('conflict: grant release: flow f1 has already ended')
    expect(byText<HTMLButtonElement>(target, 'button', 'Povoliť do konca flow').disabled).toBe(false)
  } finally { await cleanup() }
})

it('should offer no flow grant on a permission request without a flow or a release kind', async () => {
  const a = render(releasePermission({ flow_id: undefined, flow_title: undefined }))
  const b = render(releasePermission({ release_kind: undefined }))
  try {
    for (const { target } of [a, b]) {
      expect(target.textContent).not.toContain('Povoliť do konca flow')
      expect(target.textContent).toContain('Povoľuje sa v termináli.')
    }
  } finally { await a.cleanup(); await b.cleanup() }
})
