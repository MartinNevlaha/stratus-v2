// @vitest-environment jsdom
import { it, expect, vi, afterEach, beforeEach } from 'vitest'
import { mount, unmount, flushSync } from 'svelte'
import FlowCard from './FlowCard.svelte'
import { reactiveFlowProps } from './flowCardProps.svelte'
import type { Flow } from '$lib/types'
import { terminalFocus } from '$lib/terminalFocus.svelte'

const { closeFlow, setTaskDifficulty, startCoordinator, resumeFlow, getFlowLead, startFlowLead, freshContext, setFlowReminders, resolveSuggestion, listTerminals, getFlowAgents } = vi.hoisted(() => ({
  closeFlow: vi.fn(), setTaskDifficulty: vi.fn(), startCoordinator: vi.fn(), resumeFlow: vi.fn(),
  getFlowLead: vi.fn(), startFlowLead: vi.fn(), freshContext: vi.fn(), setFlowReminders: vi.fn(), resolveSuggestion: vi.fn(), listTerminals: vi.fn(), getFlowAgents: vi.fn(),
}))
vi.mock('$lib/api', () => ({ closeFlow, setTaskDifficulty, startCoordinator, resumeFlow, getFlowLead, startFlowLead, freshContext, setFlowReminders, resolveSuggestion, getFlowAgents }))
vi.mock('$lib/terminals', () => ({ listTerminals }))

const flow = {
  id: 'f1', title: 'Nový flow', reason: 'Väčšia zmena', status: 'running',
  lead_session: 's1', sessions: ['s1'],
  steps: [
    { key: 'clarify', status: 'done' },
    { key: 'plan', status: 'running' },
    { key: 'implement', status: 'pending' },
    { key: 'finish', status: 'pending' },
  ],
  history: [{ at: '2026-12-17T10:00:00Z', by: 'stratus', change: 'plan začal', reason: 'nový plán' }],
  design_rel: 'docs/superpowers/specs/a.md', plan_rel: 'docs/superpowers/plans/a.md',
  ledger_mtime: '', tasks: [
    { index: 1, title: 'Prvá', status: 'done', commits: 'abc1234..def5678' },
    { index: 2, title: 'Druhá', status: 'pending' },
  ],
  rulings: [], warnings: [], created_at: '2026-12-17T09:00:00Z', updated_at: '2026-12-17T10:00:00Z',
} as unknown as Flow

async function render(f: Flow, collapsed = false) {
  const target = document.createElement('div')
  document.body.appendChild(target)
  const app = mount(FlowCard, { target, props: { flow: f, collapsed } })
  return { target, cleanup: async () => { await unmount(app); target.remove() } }
}

beforeEach(() => {
  // By default the coordinator's terminal (when a test records one) is live, and so is the flow's Vedenie.
  listTerminals.mockResolvedValue([
    { id: 'coordinator-1', kind: 'coordinator' },
    { id: 'lead-1', kind: 'lead', session: { session_id: 's1' } },
  ])
  getFlowLead.mockResolvedValue({ session_id: 's1', running: false, terminal_id: '', label: '', transcript: 'ok' })
  getFlowAgents.mockResolvedValue({ agents: [] })
})

afterEach(() => {
  vi.restoreAllMocks(); closeFlow.mockReset(); setTaskDifficulty.mockReset(); startCoordinator.mockReset(); resumeFlow.mockReset()
  getFlowLead.mockReset(); startFlowLead.mockReset(); freshContext.mockReset(); setFlowReminders.mockReset(); resolveSuggestion.mockReset(); listTerminals.mockReset(); getFlowAgents.mockReset()
  terminalFocus.id = null
})

it('should show steps with the running one marked', async () => {
  const { target, cleanup } = await render(flow)
  try {
    const chips = [...target.querySelectorAll('.step')]
    expect(chips.map(c => c.textContent?.trim())).toEqual(['Ujasnenie', 'Plán', 'Realizácia', 'Zlúčenie'])
    expect(target.querySelector('.step.running')?.textContent).toContain('Plán')
    expect(target.querySelector('.step.done')?.textContent).toContain('Ujasnenie')
    expect(target.textContent).toContain('beží')
    expect(target.textContent).toContain('1/2')
    expect(target.textContent).toContain('abc1234..def5678')
  } finally { await cleanup() }
})

it('should show warnings when the flow has some', async () => {
  const { target, cleanup } = await render({ ...flow, warnings: ['Plán sa zmenil'] } as Flow)
  try {
    expect(target.querySelector('.warnings')?.textContent).toContain('Plán sa zmenil')
  } finally { await cleanup() }
})

it('should close the flow when the user confirms', async () => {
  const confirm = vi.spyOn(window, 'confirm').mockReturnValue(true)
  closeFlow.mockResolvedValue({ ...flow, status: 'abandoned' })
  const { target, cleanup } = await render(flow)
  try {
    ;(target.querySelector('.close-flow') as HTMLButtonElement).click()
    await vi.waitFor(() => expect(closeFlow).toHaveBeenCalledWith('f1'))
    expect(confirm).toHaveBeenCalledWith('Ukončiť flow „Nový flow“?')
  } finally { await cleanup() }
})

it('should not close the flow when the user cancels', async () => {
  vi.spyOn(window, 'confirm').mockReturnValue(false)
  const { target, cleanup } = await render(flow)
  try {
    ;(target.querySelector('.close-flow') as HTMLButtonElement).click()
    await Promise.resolve()
    expect(closeFlow).not.toHaveBeenCalled()
  } finally { await cleanup() }
})

it('should render every task when the plan repeats a task number', async () => {
  const repeated = {
    ...flow,
    tasks: [
      { index: 2, title: 'Prvá dvojka', status: 'done' },
      { index: 2, title: 'Druhá dvojka', status: 'pending' },
    ],
  } as unknown as Flow
  const { target, cleanup } = await render(repeated)
  try {
    const titles = [...target.querySelectorAll('.task-title')].map(e => e.textContent)
    expect(titles).toEqual(['2. Prvá dvojka', '2. Druhá dvojka'])
  } finally { await cleanup() }
})

const planned = {
  ...flow,
  tasks: [
    { index: 1, title: 'Prvá', status: 'pending', difficulty: 'hard', difficulty_reason: 'Dotýka sa migrácie', difficulty_by: 'plan' },
    { index: 2, title: 'Druhá', status: 'pending', difficulty: 'normal', difficulty_by: 'default' },
    { index: 3, title: 'Tretia', status: 'pending', difficulty: '', difficulty_by: '' },
    { index: 4, title: 'Štvrtá', status: 'pending', difficulty: 'simple', difficulty_reason: 'staré', difficulty_by: 'používateľ' },
  ],
} as unknown as Flow

const approval = { at: '2026-12-17T10:05:00Z', by: 'používateľ', summary: '4 úlohy, jedna náročná', plan_rel: 'docs/superpowers/plans/a.md', plan_sha: 'abc', tasks: 4 }

it('should show a difficulty select per task when the plan is not approved', async () => {
  const { target, cleanup } = await render(planned)
  try {
    const selects = [...target.querySelectorAll('select.difficulty')] as HTMLSelectElement[]
    expect(selects).toHaveLength(4)
    expect([...selects[0].options].map(o => o.textContent?.trim())).toEqual(['jednoduchá', 'bežná', 'náročná'])
    expect(selects[0].value).toBe('hard')
    expect(selects[1].value).toBe('normal')
    expect(target.querySelectorAll('.task')[1].textContent).toContain('bežná (predvolená)')
    expect(target.querySelectorAll('.task')[2].textContent).toContain('bežná (predvolená)')
    expect(selects[2].value).toBe('normal')
    expect(selects[3].value).toBe('simple')
  } finally { await cleanup() }
})

it('should show the plan reason only when the plan set the difficulty', async () => {
  const { target, cleanup } = await render(planned)
  try {
    const tasks = target.querySelectorAll('.task')
    expect(tasks[0].textContent).toContain('Dotýka sa migrácie')
    expect(tasks[3].textContent).not.toContain('staré')
  } finally { await cleanup() }
})

it('should call setTaskDifficulty with the task index and key when the select changes', async () => {
  setTaskDifficulty.mockResolvedValue(planned)
  const { target, cleanup } = await render(planned)
  try {
    const select = target.querySelectorAll('select.difficulty')[1] as HTMLSelectElement
    select.value = 'hard'
    select.dispatchEvent(new Event('change', { bubbles: true }))
    await vi.waitFor(() => expect(setTaskDifficulty).toHaveBeenCalledWith('f1', 2, 'hard'))
  } finally { await cleanup() }
})

it('should show the API error and keep the old value when setTaskDifficulty fails', async () => {
  setTaskDifficulty.mockRejectedValue(new Error('409 plán je schválený'))
  const { target, cleanup } = await render(planned)
  try {
    const select = target.querySelectorAll('select.difficulty')[1] as HTMLSelectElement
    select.value = 'hard'
    select.dispatchEvent(new Event('change', { bubbles: true }))
    await vi.waitFor(() => expect(target.textContent).toContain('409 plán je schválený'))
    expect(select.value).toBe('normal')
  } finally { await cleanup() }
})

it('should show difficulty as text without a select when the plan is approved', async () => {
  const { target, cleanup } = await render({ ...planned, approval } as Flow)
  try {
    expect(target.querySelector('select')).toBeNull()
    const tasks = target.querySelectorAll('.task')
    expect(tasks[0].textContent).toContain('náročná')
    expect(tasks[1].textContent).toContain('bežná (predvolená)')
    expect(tasks[3].textContent).toContain('jednoduchá')
  } finally { await cleanup() }
})

it('should not offer a select when the flow is no longer running', async () => {
  const { target, cleanup } = await render({ ...planned, status: 'done' } as Flow)
  try {
    expect(target.querySelector('select')).toBeNull()
  } finally { await cleanup() }
})

it('should show the approval line with time and summary when approved', async () => {
  const { target, cleanup } = await render({ ...planned, approval } as Flow)
  try {
    expect(target.textContent).toMatch(/Plán schválený \d\d:\d\d · 4 úlohy, jedna náročná/)
    expect(target.textContent).not.toContain('Čaká na schválenie')
  } finally { await cleanup() }
})

it('should show the waiting-for-approval line when a plan exists without approval', async () => {
  const { target, cleanup } = await render(planned)
  try {
    expect(target.textContent).toContain('Čaká na schválenie: Vedenie zavolá flow_approve a Claude Code sa ťa opýta v termináli.')
    expect(target.textContent).not.toContain('Plán schválený')
  } finally { await cleanup() }
})

it('should not show the waiting line when the flow has no plan', async () => {
  const { target, cleanup } = await render({ ...planned, plan_rel: undefined } as unknown as Flow)
  try {
    expect(target.textContent).not.toContain('Čaká na schválenie')
  } finally { await cleanup() }
})

it('should allow editing again when the approval is stale', async () => {
  const { target, cleanup } = await render({ ...planned, approval: { ...approval, stale: true } } as Flow)
  try {
    expect(target.querySelectorAll('select.difficulty')).toHaveLength(4)
    expect(target.textContent).toContain('Čaká na schválenie')
    expect(target.textContent).not.toContain('Plán schválený')
  } finally { await cleanup() }
})

it('should show branch and worktree when known', async () => {
  const { target, cleanup } = await render({ ...flow, branch: 'feat/x', worktree: '/tmp/wt' } as Flow)
  try {
    expect(target.textContent).toContain('Vetva feat/x · /tmp/wt')
  } finally { await cleanup() }
})

it('should show only the branch when the worktree is empty', async () => {
  const { target, cleanup } = await render({ ...flow, branch: 'feat/x', worktree: '' } as Flow)
  try {
    expect(target.textContent).toContain('Vetva feat/x')
    expect(target.textContent).not.toContain('Vetva feat/x ·')
  } finally { await cleanup() }
})

it('should show no branch line when the branch is unknown', async () => {
  const { target, cleanup } = await render(flow)
  try {
    expect(target.textContent).not.toContain('Vetva')
  } finally { await cleanup() }
})

it('should show no grant line for a flow with grants from an older version', async () => {
  const grant = { at: '2026-12-17T10:00:00Z', by: 'používateľ' }
  const { target, cleanup } = await render({ ...flow, release_grants: { push: grant } } as unknown as Flow)
  try {
    expect(target.textContent).not.toContain('Povolené do konca flow')
  } finally { await cleanup() }
})

function buttonByText(target: HTMLElement, text: string): HTMLButtonElement | undefined {
  return [...target.querySelectorAll<HTMLButtonElement>('button')].find(b => b.textContent?.trim() === text)
}

it('should show the coordinator line and open its terminal', async () => {
  const coordinator = { terminal_id: 'coordinator-1', label: 'Koordinátor 2', started_at: '2026-12-17T10:06:00Z' }
  const { target, cleanup } = await render({ ...planned, approval, coordinator } as Flow)
  try {
    expect(target.textContent).toContain('Koordinátor: Koordinátor 2')
    expect(buttonByText(target, 'Spustiť Koordinátora')).toBeUndefined()
    buttonByText(target, 'Otvoriť terminál')!.click()
    expect(terminalFocus.id).toBe('coordinator-1')
  } finally { await cleanup() }
})

it('should offer the start again when the recorded coordinator terminal is not live', async () => {
  listTerminals.mockResolvedValue([{ id: 'lead-1', kind: 'lead' }])
  const coordinator = { terminal_id: 'coordinator-1', label: 'Koordinátor 2', started_at: '2026-12-17T10:06:00Z' }
  const { target, cleanup } = await render({ ...planned, approval, coordinator } as Flow)
  try {
    await vi.waitFor(() => expect(buttonByText(target, 'Spustiť Koordinátora')).toBeDefined())
    expect(target.textContent).not.toContain('Koordinátor: Koordinátor 2')
    expect(buttonByText(target, 'Otvoriť terminál')).toBeUndefined()
  } finally { await cleanup() }
})

it('should keep the coordinator line while the terminal list cannot be read', async () => {
  listTerminals.mockRejectedValue(new Error('list terminals: 500'))
  const warn = vi.spyOn(console, 'warn').mockImplementation(() => {})
  const coordinator = { terminal_id: 'coordinator-1', label: 'Koordinátor 2', started_at: '2026-12-17T10:06:00Z' }
  const { target, cleanup } = await render({ ...planned, approval, coordinator } as Flow)
  try {
    await vi.waitFor(() => expect(warn).toHaveBeenCalledWith('[flow-card] list terminals failed', expect.any(Error)))
    expect(target.textContent).toContain('Koordinátor: Koordinátor 2')
    expect(buttonByText(target, 'Spustiť Koordinátora')).toBeUndefined()
  } finally { await cleanup() }
})

it('should not offer the coordinator for a plan approved without one', async () => {
  // Vedenie carries out such a plan itself: a Koordinátor would carry it out a second time.
  const { target, cleanup } = await render({ ...planned, approval } as Flow)
  try {
    expect(target.textContent).not.toContain('Koordinátor:')
    expect(buttonByText(target, 'Spustiť Koordinátora')).toBeUndefined()
  } finally { await cleanup() }
})

it('should offer the start again for a coordinator that was asked for and closed', async () => {
  startCoordinator.mockResolvedValue({ terminal_id: 'coordinator-2', label: 'Koordinátor' })
  const coordinator = { started_at: '2026-12-18T10:00:00Z' }
  const { target, cleanup } = await render({ ...planned, approval, coordinator } as Flow)
  try {
    buttonByText(target, 'Spustiť Koordinátora')!.click()
    await vi.waitFor(() => expect(startCoordinator).toHaveBeenCalledWith('f1'))
  } finally { await cleanup() }
})

it('should show the warnings of a coordinator start', async () => {
  const warning = 'Režim bez povolení nie je v tabuľke rolí povolený, Koordinátor beží v režime default.'
  startCoordinator.mockResolvedValue({ terminal_id: 'coordinator-2', label: 'Koordinátor', warnings: [warning] })
  const coordinator = { started_at: '2026-12-18T10:00:00Z' }
  const { target, cleanup } = await render({ ...planned, approval, coordinator } as Flow)
  try {
    buttonByText(target, 'Spustiť Koordinátora')!.click()
    await vi.waitFor(() => expect(target.textContent).toContain(warning))
  } finally { await cleanup() }
})

it('should show the failure and offer the start again when the coordinator did not start', async () => {
  const coordinator = { error: 'claude sa nenašiel na PATH ani v ~/.local/bin' }
  const { target, cleanup } = await render({ ...planned, approval, coordinator } as Flow)
  try {
    expect(target.textContent).toContain('Koordinátor sa nespustil: claude sa nenašiel na PATH ani v ~/.local/bin')
    expect(buttonByText(target, 'Spustiť Koordinátora')).toBeDefined()
  } finally { await cleanup() }
})

it('should not offer the start without an approved plan or once the flow ended', async () => {
  for (const f of [planned, { ...planned, approval: { ...approval, stale: true } }, { ...planned, approval, status: 'done' }]) {
    const { target, cleanup } = await render(f as Flow)
    try {
      expect(buttonByText(target, 'Spustiť Koordinátora')).toBeUndefined()
    } finally { await cleanup() }
  }
})

it('should show the server message when the start is refused', async () => {
  startCoordinator.mockRejectedValue(new Error('409 {"error":"Koordinátor už beží v záložke „Koordinátor“"}\n'))
  const { target, cleanup } = await render({ ...planned, approval, coordinator: { started_at: '2026-12-18T10:00:00Z' } } as Flow)
  try {
    buttonByText(target, 'Spustiť Koordinátora')!.click()
    await vi.waitFor(() => expect(target.textContent).toContain('Koordinátor už beží v záložke „Koordinátor“'))
    expect(target.textContent).not.toContain('409')
  } finally { await cleanup() }
})

const OUTSIDE = 'Relácia Vedenia mohla bežať mimo Stratusu. Ak ešte beží, najprv ju zavri.'

function buttonOf(target: HTMLElement, text: string) {
  return [...target.querySelectorAll('button')].find(b => b.textContent?.trim() === text) as HTMLButtonElement | undefined
}

it('should offer resuming when no live terminal runs the flow\'s Vedenie', async () => {
  listTerminals.mockResolvedValue([])
  const { target, cleanup } = await render(flow)
  try {
    await vi.waitFor(() => expect(buttonOf(target, 'Pokračovať vo flowe')).toBeTruthy())
    expect(target.textContent).toContain('Vedenie tohto flowu nebeží.')
  } finally { await cleanup() }
})

it('should not offer resuming while the lead session runs in a tab', async () => {
  for (const terminals of [
    undefined,
    [{ id: 'lead-2', kind: 'lead', flow_id: 'f1', session: null }],
  ]) {
    if (terminals) listTerminals.mockResolvedValue(terminals)
    const { target, cleanup } = await render(flow)
    try {
      await vi.waitFor(() => expect(listTerminals).toHaveBeenCalled())
      await Promise.resolve()
      expect(buttonOf(target, 'Pokračovať vo flowe')).toBeUndefined()
      expect(target.textContent).not.toContain('Vedenie tohto flowu nebeží.')
    } finally { await cleanup() }
    listTerminals.mockClear()
  }
})

it('should not offer resuming for an ended flow', async () => {
  listTerminals.mockResolvedValue([])
  const { target, cleanup } = await render({ ...flow, status: 'done' } as Flow)
  try {
    await Promise.resolve()
    expect(buttonOf(target, 'Pokračovať vo flowe')).toBeUndefined()
  } finally { await cleanup() }
})

it('should show the launch warnings after resuming', async () => {
  listTerminals.mockResolvedValue([])
  resumeFlow.mockResolvedValue({ terminal_id: 'lead-3', label: 'Vedenie 2', warnings: ['Remote Control nebude fungovať: X nastavuje Y.'] })
  const { target, cleanup } = await render(flow)
  try {
    await vi.waitFor(() => expect(buttonOf(target, 'Pokračovať vo flowe')).toBeTruthy())
    buttonOf(target, 'Pokračovať vo flowe')!.click()
    await vi.waitFor(() => expect(target.textContent).toContain('Remote Control nebude fungovať: X nastavuje Y.'))
  } finally { await cleanup() }
})

it('should resume and focus the new terminal', async () => {
  listTerminals.mockResolvedValue([])
  resumeFlow.mockResolvedValue({ terminal_id: 'lead-3', label: 'Vedenie 2', warnings: [] })
  const { target, cleanup } = await render(flow)
  try {
    await vi.waitFor(() => expect(buttonOf(target, 'Pokračovať vo flowe')).toBeTruthy())
    buttonOf(target, 'Pokračovať vo flowe')!.click()
    await vi.waitFor(() => expect(resumeFlow).toHaveBeenCalledWith('f1'))
    await vi.waitFor(() => expect(terminalFocus.id).toBe('lead-3'))
  } finally { await cleanup() }
})

it('should ask before resuming a session that may run outside the app', async () => {
  listTerminals.mockResolvedValue([])
  const confirm = vi.spyOn(window, 'confirm').mockReturnValue(true)
  resumeFlow
    .mockRejectedValueOnce(new Error(`409 {"code":"outside","error":"${OUTSIDE}"}\n`))
    .mockResolvedValueOnce({ terminal_id: 'lead-3', label: 'Vedenie 2', warnings: [] })
  const { target, cleanup } = await render(flow)
  try {
    await vi.waitFor(() => expect(buttonOf(target, 'Pokračovať vo flowe')).toBeTruthy())
    buttonOf(target, 'Pokračovať vo flowe')!.click()
    await vi.waitFor(() => expect(resumeFlow).toHaveBeenCalledTimes(2))
    expect(confirm).toHaveBeenCalledWith(`${OUTSIDE} Pokračovať?`)
    expect(resumeFlow).toHaveBeenNthCalledWith(1, 'f1')
    expect(resumeFlow).toHaveBeenNthCalledWith(2, 'f1', true)
    await vi.waitFor(() => expect(terminalFocus.id).toBe('lead-3'))
  } finally { await cleanup() }
})

it('should not resume when the user declines the question', async () => {
  listTerminals.mockResolvedValue([])
  const confirm = vi.spyOn(window, 'confirm').mockReturnValue(false)
  resumeFlow.mockRejectedValue(new Error(`409 {"code":"outside","error":"${OUTSIDE}"}\n`))
  const { target, cleanup } = await render(flow)
  try {
    await vi.waitFor(() => expect(buttonOf(target, 'Pokračovať vo flowe')).toBeTruthy())
    buttonOf(target, 'Pokračovať vo flowe')!.click()
    await vi.waitFor(() => expect(confirm).toHaveBeenCalled())
    await vi.waitFor(() => expect(buttonOf(target, 'Pokračovať vo flowe')?.disabled).toBe(false))
    expect(resumeFlow).toHaveBeenCalledTimes(1)
    expect(terminalFocus.id).toBeNull()
  } finally { await cleanup() }
})

it('should show the server message without asking when resuming is refused otherwise', async () => {
  listTerminals.mockResolvedValue([])
  const confirm = vi.spyOn(window, 'confirm')
  resumeFlow.mockRejectedValue(new Error('409 {"error":"Vedenie už beží v záložke „Vedenie“"}\n'))
  const { target, cleanup } = await render(flow)
  try {
    await vi.waitFor(() => expect(buttonOf(target, 'Pokračovať vo flowe')).toBeTruthy())
    buttonOf(target, 'Pokračovať vo flowe')!.click()
    await vi.waitFor(() => expect(target.textContent).toContain('Vedenie už beží v záložke „Vedenie“'))
    expect(target.textContent).not.toContain('409')
    expect(confirm).not.toHaveBeenCalled()
  } finally { await cleanup() }
})

it('should list the terminals once when the flow object is replaced with the same status', async () => {
  const props = reactiveFlowProps(flow)
  const target = document.createElement('div')
  document.body.appendChild(target)
  const app = mount(FlowCard, { target, props })
  try {
    await vi.waitFor(() => expect(listTerminals).toHaveBeenCalledTimes(1))
    for (let i = 0; i < 5; i++) {
      props.flow = { ...flow, updated_at: `2026-12-17T10:0${i}:00Z` } as Flow
      flushSync()
      await Promise.resolve()
    }
    expect(listTerminals).toHaveBeenCalledTimes(1)
  } finally { await unmount(app); target.remove() }
})

const FRESH = 'Nové Vedenie s plánom'
const TRANSCRIPT_GONE = 'Prepis relácie Vedenia už neexistuje.'

it('should load the lead once and keep offering resume while the transcript is there', async () => {
  listTerminals.mockResolvedValue([])
  const { target, cleanup } = await render(flow)
  try {
    await vi.waitFor(() => expect(getFlowLead).toHaveBeenCalledTimes(1))
    expect(getFlowLead).toHaveBeenCalledWith('f1')
    await vi.waitFor(() => expect(buttonOf(target, 'Pokračovať vo flowe')).toBeTruthy())
    expect(buttonOf(target, FRESH)).toBeUndefined()
    expect(target.textContent).not.toContain(TRANSCRIPT_GONE)
  } finally { await cleanup() }
})

it('should not load the lead while Vedenie runs in a tab', async () => {
  const { target, cleanup } = await render(flow)
  try {
    await vi.waitFor(() => expect(listTerminals).toHaveBeenCalled())
    await vi.waitFor(() => expect(target.textContent).toContain('Nový flow'))
    await new Promise((r) => setTimeout(r, 0))
    expect(buttonOf(target, 'Pokračovať vo flowe')).toBeUndefined()
    expect(getFlowLead).not.toHaveBeenCalled()
  } finally { await cleanup() }
})

it('should offer a fresh lead when the transcript is missing', async () => {
  listTerminals.mockResolvedValue([])
  getFlowLead.mockResolvedValue({ session_id: 's1', running: false, terminal_id: '', label: '', transcript: 'missing' })
  const { target, cleanup } = await render(flow)
  try {
    await vi.waitFor(() => expect(buttonOf(target, FRESH)).toBeTruthy())
    expect(target.textContent).toContain(TRANSCRIPT_GONE)
    expect(buttonOf(target, 'Pokračovať vo flowe')).toBeUndefined()
  } finally { await cleanup() }
})

it('should start a fresh lead and focus its terminal', async () => {
  listTerminals.mockResolvedValue([])
  getFlowLead.mockResolvedValue({ session_id: 's1', running: false, terminal_id: '', label: '', transcript: 'missing' })
  startFlowLead.mockResolvedValue({ terminal_id: 'lead-5', label: 'Vedenie 2', warnings: ['Remote Control nebude fungovať: X nastavuje Y.'] })
  const { target, cleanup } = await render(flow)
  try {
    await vi.waitFor(() => expect(buttonOf(target, FRESH)).toBeTruthy())
    buttonOf(target, FRESH)!.click()
    await vi.waitFor(() => expect(startFlowLead).toHaveBeenCalledWith('f1'))
    await vi.waitFor(() => expect(terminalFocus.id).toBe('lead-5'))
    expect(target.textContent).toContain('Remote Control nebude fungovať: X nastavuje Y.')
  } finally { await cleanup() }
})

it('should switch to the fresh lead offer when resume answers no_transcript', async () => {
  listTerminals.mockResolvedValue([])
  resumeFlow.mockRejectedValue(new Error('409 {"code":"no_transcript","error":"Prepis relácie Vedenia už neexistuje (Claude Code ho po čase maže). Začni nové Vedenie s plánom."}\n'))
  const { target, cleanup } = await render(flow)
  try {
    await vi.waitFor(() => expect(buttonOf(target, 'Pokračovať vo flowe')).toBeTruthy())
    buttonOf(target, 'Pokračovať vo flowe')!.click()
    await vi.waitFor(() => expect(buttonOf(target, FRESH)).toBeTruthy())
    expect(buttonOf(target, 'Pokračovať vo flowe')).toBeUndefined()
    expect(target.textContent).toContain(TRANSCRIPT_GONE)
    expect(target.textContent).not.toContain('409')
  } finally { await cleanup() }
})

it('should show the server message when starting a fresh lead fails', async () => {
  listTerminals.mockResolvedValue([])
  getFlowLead.mockResolvedValue({ session_id: 's1', running: false, terminal_id: '', label: '', transcript: 'missing' })
  startFlowLead.mockRejectedValue(new Error('409 {"error":"Vedenie už beží v záložke „Vedenie“"}\n'))
  const { target, cleanup } = await render(flow)
  try {
    await vi.waitFor(() => expect(buttonOf(target, FRESH)).toBeTruthy())
    buttonOf(target, FRESH)!.click()
    await vi.waitFor(() => expect(target.textContent).toContain('Vedenie už beží v záložke „Vedenie“'))
    expect(target.textContent).not.toContain('409')
    expect(terminalFocus.id).toBeNull()
  } finally { await cleanup() }
})

it('should not offer a fresh lead when the flow has no plan', async () => {
  listTerminals.mockResolvedValue([])
  getFlowLead.mockResolvedValue({ session_id: 's1', running: false, terminal_id: '', label: '', transcript: 'missing' })
  const { target, cleanup } = await render({ ...flow, plan_rel: undefined } as Flow)
  try {
    await vi.waitFor(() => expect(target.textContent).toContain(TRANSCRIPT_GONE))
    expect(buttonOf(target, FRESH)).toBeUndefined()
    expect(buttonOf(target, 'Pokračovať vo flowe')).toBeUndefined()
  } finally { await cleanup() }
})

it('should offer resuming again when a new lead session replaces the one whose transcript was gone', async () => {
  listTerminals.mockResolvedValue([])
  getFlowLead
    .mockResolvedValueOnce({ session_id: 's1', running: false, terminal_id: '', label: '', transcript: 'missing' })
    .mockResolvedValueOnce({ session_id: 's9', running: false, terminal_id: '', label: '', transcript: 'ok' })
  const props = reactiveFlowProps(flow)
  const target = document.createElement('div')
  document.body.appendChild(target)
  const app = mount(FlowCard, { target, props })
  try {
    await vi.waitFor(() => expect(buttonOf(target, FRESH)).toBeTruthy())
    expect(buttonOf(target, 'Pokračovať vo flowe')).toBeUndefined()

    props.flow = { ...flow, lead_session: 's9' } as Flow
    flushSync()
    await vi.waitFor(() => expect(getFlowLead).toHaveBeenCalledTimes(2))
    await vi.waitFor(() => expect(buttonOf(target, 'Pokračovať vo flowe')).toBeTruthy())
    expect(buttonOf(target, FRESH)).toBeUndefined()
    expect(target.textContent).not.toContain(TRANSCRIPT_GONE)
  } finally { await unmount(app); target.remove() }
})

const CLEAR = 'Čistý kontext a pokračuj v pláne'
const CLEAR_ASK = 'Vymazať kontext relácie Vedenia? Flow a plán ostanú, relácia začne odznova.'
const leadWith = (context_tokens: number) => ({ session_id: 's1', running: false, terminal_id: '', label: '', transcript: 'ok', context_tokens })

it('should offer the fresh-context button when the plan is approved and the lead runs', async () => {
  const confirm = vi.spyOn(window, 'confirm').mockReturnValue(true)
  freshContext.mockResolvedValue({ terminal_id: 'lead-1', label: 'Vedenie', continued: true })
  const { target, cleanup } = await render({ ...planned, approval } as Flow)
  try {
    await vi.waitFor(() => expect(buttonOf(target, CLEAR)).toBeTruthy())
    buttonOf(target, CLEAR)!.click()
    await vi.waitFor(() => expect(freshContext).toHaveBeenCalledWith('f1'))
    expect(confirm).toHaveBeenCalledWith(CLEAR_ASK)
    await vi.waitFor(() => expect(terminalFocus.id).toBe('lead-1'))
  } finally { await cleanup() }
})

it('should not clear the context when the user declines the question', async () => {
  vi.spyOn(window, 'confirm').mockReturnValue(false)
  const { target, cleanup } = await render({ ...planned, approval } as Flow)
  try {
    await vi.waitFor(() => expect(buttonOf(target, CLEAR)).toBeTruthy())
    buttonOf(target, CLEAR)!.click()
    await Promise.resolve()
    expect(freshContext).not.toHaveBeenCalled()
  } finally { await cleanup() }
})

it('should not offer the fresh-context button without an approved plan or a running lead', async () => {
  listTerminals.mockResolvedValue([])
  for (const f of [{ ...planned, approval: { ...approval, stale: true } }, planned, { ...planned, approval }]) {
    const { target, cleanup } = await render(f as Flow)
    try {
      await vi.waitFor(() => expect(listTerminals).toHaveBeenCalled())
      await Promise.resolve()
      expect(buttonOf(target, CLEAR)).toBeUndefined()
      expect(buttonOf(target, 'Čistý kontext')).toBeUndefined()
    } finally { await cleanup() }
    listTerminals.mockClear()
  }
})

it('should offer only the clear for an ended flow whose tab still runs the same session', async () => {
  const ended = { ...flow, status: 'done' } as Flow
  const { target, cleanup } = await render(ended)
  try {
    await vi.waitFor(() => expect(buttonOf(target, 'Čistý kontext')).toBeTruthy())
    expect(buttonOf(target, CLEAR)).toBeUndefined()
  } finally { await cleanup() }
  listTerminals.mockResolvedValue([{ id: 'lead-1', kind: 'lead', session: { session_id: 's9' } }])
  const other = await render(ended)
  try {
    await vi.waitFor(() => expect(listTerminals).toHaveBeenCalledTimes(2))
    await Promise.resolve()
    expect(buttonOf(other.target, 'Čistý kontext')).toBeUndefined()
  } finally { await other.cleanup() }
})

it('should show the server message when the lead is busy', async () => {
  vi.spyOn(window, 'confirm').mockReturnValue(true)
  freshContext.mockRejectedValue(new Error('409 {"error":"Vedenie práve pracuje alebo čaká na tvoju odpoveď. Skús to, keď dokončí ťah."}\n'))
  const { target, cleanup } = await render({ ...planned, approval } as Flow)
  try {
    await vi.waitFor(() => expect(buttonOf(target, CLEAR)).toBeTruthy())
    buttonOf(target, CLEAR)!.click()
    await vi.waitFor(() => expect(target.textContent).toContain('Vedenie práve pracuje alebo čaká na tvoju odpoveď. Skús to, keď dokončí ťah.'))
    expect(target.textContent).not.toContain('409')
    expect(terminalFocus.id).toBeNull()
  } finally { await cleanup() }
})

it('should offer both ways back when the last context is large', async () => {
  listTerminals.mockResolvedValue([])
  getFlowLead.mockResolvedValue(leadWith(412000))
  const { target, cleanup } = await render(flow)
  try {
    await vi.waitFor(() => expect(target.textContent).toContain('Posledný kontext Vedenia: ≈ 412 tis. tokenov.'))
    expect(buttonOf(target, 'Pokračovať vo flowe')).toBeTruthy()
    expect(buttonOf(target, FRESH)).toBeTruthy()
  } finally { await cleanup() }
})

it('should offer only resume when the last context is small', async () => {
  listTerminals.mockResolvedValue([])
  getFlowLead.mockResolvedValue(leadWith(90000))
  const { target, cleanup } = await render(flow)
  try {
    await vi.waitFor(() => expect(getFlowLead).toHaveBeenCalled())
    await vi.waitFor(() => expect(buttonOf(target, 'Pokračovať vo flowe')).toBeTruthy())
    expect(target.textContent).not.toContain('Posledný kontext Vedenia')
    expect(buttonOf(target, FRESH)).toBeUndefined()
  } finally { await cleanup() }
})

it('should not offer a fresh lead for a large context when the flow has no plan', async () => {
  listTerminals.mockResolvedValue([])
  getFlowLead.mockResolvedValue(leadWith(412000))
  const { target, cleanup } = await render({ ...flow, plan_rel: undefined } as Flow)
  try {
    await vi.waitFor(() => expect(target.textContent).toContain('≈ 412 tis. tokenov'))
    expect(buttonOf(target, 'Pokračovať vo flowe')).toBeTruthy()
    expect(buttonOf(target, FRESH)).toBeUndefined()
  } finally { await cleanup() }
})

it('should turn the reminders off from the card', async () => {
  setFlowReminders.mockResolvedValue({})
  const { target, cleanup } = await render({ ...planned, approval } as Flow)
  try {
    const box = target.querySelector<HTMLInputElement>('.reminders input[type=checkbox]')
    expect(target.querySelector('.reminders')?.textContent).toContain('Pripomienky pri zastavení')
    expect(box?.checked).toBe(true)
    box?.click()
    await vi.waitFor(() => expect(setFlowReminders).toHaveBeenCalledWith('f1', true))
  } finally { await cleanup() }
})

it('should show how many reminders went out', async () => {
  const { target, cleanup } = await render({ ...planned, approval, reminders: { count: 2, done: 1 } } as Flow)
  try {
    expect(target.querySelector('.reminders')?.textContent).toContain('Pripomienky: 2/3')
  } finally { await cleanup() }
})

it('should offer the reminders only for a running flow with an approved plan', async () => {
  for (const f of [planned, { ...planned, approval: { ...approval, stale: true } }, { ...planned, approval, status: 'done' }]) {
    const { target, cleanup } = await render(f as Flow)
    try {
      expect(target.querySelector('.reminders')).toBeNull()
    } finally { await cleanup() }
  }
})

it('should show that the verification passed', async () => {
  const { target, cleanup } = await render({ ...planned, approval, verify: { status: 'passed' } } as Flow)
  try {
    expect(target.querySelector('.verify')?.textContent?.trim()).toBe('Overenie: prešlo')
    expect(target.querySelector('.verify.failed')).toBeNull()
  } finally { await cleanup() }
})

it('should show how many times the verification failed', async () => {
  const { target, cleanup } = await render({ ...planned, approval, verify: { status: 'failed', failures: 2, tail: 'boom' } } as Flow)
  try {
    expect(target.querySelector('.verify')?.textContent?.trim()).toBe('Overenie: zlyhalo (2/3)')
    expect(target.querySelector('.verify.failed')).not.toBeNull()
  } finally { await cleanup() }
})

it('should show no verification line before one ran', async () => {
  const { target, cleanup } = await render({ ...planned, approval } as Flow)
  try {
    expect(target.querySelector('.verify')).toBeNull()
  } finally { await cleanup() }
})

const open = { kind: 'claude_md', text: 'navrh-a-plan: píš len do docs/', why: 'Zablokované 3× počas flowu (phase_guard).', status: 'open' }
const ended = { ...flow, status: 'done', outcome: 'merged' }

it('should add the suggestion to CLAUDE.md when the user clicks the button', async () => {
  resolveSuggestion.mockResolvedValue({ ...ended, suggestion: { ...open, status: 'added' } })
  const { target, cleanup } = await render({ ...ended, suggestion: open } as Flow)
  try {
    const block = target.querySelector('.suggestion')
    expect(block?.textContent).toContain('Návrh poučenia')
    expect(block?.textContent).toContain('navrh-a-plan: píš len do docs/')
    expect(block?.textContent).toContain('Zablokované 3× počas flowu (phase_guard).')
    expect(block?.textContent).not.toContain('Hodí sa skôr ako pravidlo')
    buttonOf(target, 'Pridať do CLAUDE.md')!.click()
    await vi.waitFor(() => expect(resolveSuggestion).toHaveBeenCalledWith('f1', 'add'))
    await vi.waitFor(() => expect(target.querySelector('.suggestion')?.textContent).toContain('Pridané do CLAUDE.md.'))
    expect(buttonOf(target, 'Pridať do CLAUDE.md')).toBeUndefined()
  } finally { await cleanup() }
})

it('should hide the suggestion when it is dismissed', async () => {
  resolveSuggestion.mockResolvedValue({ ...ended, suggestion: { ...open, status: 'dismissed' } })
  const { target, cleanup } = await render({ ...ended, suggestion: open } as Flow)
  try {
    buttonOf(target, 'Zahodiť')!.click()
    await vi.waitFor(() => expect(resolveSuggestion).toHaveBeenCalledWith('f1', 'dismiss'))
    await vi.waitFor(() => expect(target.querySelector('.suggestion')).toBeNull())
  } finally { await cleanup() }
})

it('should show no suggestion block when the flow has none', async () => {
  for (const f of [ended, { ...ended, suggestion: { ...open, status: 'dismissed' } }]) {
    const { target, cleanup } = await render(f as Flow)
    try {
      expect(target.querySelector('.suggestion')).toBeNull()
    } finally { await cleanup() }
  }
})

it('should say a rule or a hook would fit the suggestion better', async () => {
  const rule = await render({ ...ended, suggestion: { ...open, kind: 'rule' } } as Flow)
  try {
    expect(rule.target.querySelector('.suggestion')?.textContent).toContain('Hodí sa skôr ako pravidlo s paths: v .claude/rules/.')
  } finally { await rule.cleanup() }
  const hook = await render({ ...ended, suggestion: { ...open, kind: 'hook' } } as Flow)
  try {
    expect(hook.target.querySelector('.suggestion')?.textContent).toContain('Ak to má platiť vždy, patrí to do hooku.')
  } finally { await hook.cleanup() }
})

it('should show an error and keep the suggestion when adding fails', async () => {
  resolveSuggestion.mockRejectedValue(new Error('zápis zlyhal'))
  const { target, cleanup } = await render({ ...ended, suggestion: open } as Flow)
  try {
    buttonOf(target, 'Pridať do CLAUDE.md')!.click()
    await vi.waitFor(() => expect(target.textContent).toContain('zápis zlyhal'))
    expect(buttonOf(target, 'Pridať do CLAUDE.md')).toBeTruthy()
  } finally { await cleanup() }
})

it('should show and resolve the suggestion on a collapsed card', async () => {
  resolveSuggestion.mockResolvedValue({ ...ended, suggestion: { ...open, status: 'added' } })
  const { target, cleanup } = await render({ ...ended, suggestion: open } as Flow, true)
  try {
    expect(target.querySelector('.steps')).toBeNull() // the card really is collapsed
    expect(target.querySelector('.suggestion')?.textContent).toContain('Návrh poučenia')
    buttonOf(target, 'Pridať do CLAUDE.md')!.click()
    await vi.waitFor(() => expect(resolveSuggestion).toHaveBeenCalledWith('f1', 'add'))
    await vi.waitFor(() => expect(target.querySelector('.suggestion')?.textContent).toContain('Pridané do CLAUDE.md.'))
  } finally { await cleanup() }
})

it('should show the error of a failed add on a collapsed card', async () => {
  resolveSuggestion.mockRejectedValue(new Error('Zápis do CLAUDE.md zlyhal.'))
  const { target, cleanup } = await render({ ...ended, suggestion: open } as Flow, true)
  try {
    buttonOf(target, 'Pridať do CLAUDE.md')!.click()
    await vi.waitFor(() => expect(target.textContent).toContain('Zápis do CLAUDE.md zlyhal.'))
  } finally { await cleanup() }
})

it('should show the live agents of a running flow under its lead', async () => {
  const { target, cleanup } = await render(flow)
  try {
    await vi.waitFor(() => expect(target.querySelector('.lead')?.textContent).toContain('Vedenie'))
    expect(getFlowAgents).toHaveBeenCalledWith('f1')
  } finally { await cleanup() }
})

it('should not load agents of an ended flow', async () => {
  const { cleanup } = await render({ ...flow, status: 'done' } as Flow)
  try {
    await new Promise(r => setTimeout(r, 400))
    expect(getFlowAgents).not.toHaveBeenCalled()
  } finally { await cleanup() }
})
