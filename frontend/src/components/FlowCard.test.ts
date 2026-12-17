// @vitest-environment jsdom
import { it, expect, vi, afterEach } from 'vitest'
import { mount, unmount } from 'svelte'
import FlowCard from './FlowCard.svelte'
import type { Flow } from '$lib/types'

const { closeFlow } = vi.hoisted(() => ({ closeFlow: vi.fn() }))
vi.mock('$lib/api', () => ({ closeFlow }))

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

async function render(f: Flow) {
  const target = document.createElement('div')
  document.body.appendChild(target)
  const app = mount(FlowCard, { target, props: { flow: f } })
  return { target, cleanup: async () => { await unmount(app); target.remove() } }
}

afterEach(() => { vi.restoreAllMocks(); closeFlow.mockReset() })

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
