// @vitest-environment jsdom
import { it, expect, vi, beforeEach, afterEach } from 'vitest'
import { mount, unmount, flushSync } from 'svelte'
import FlowAgents from './FlowAgents.svelte'
import { appState } from '$lib/store'
import type { FlowAgent } from '$lib/types'

const { getFlowAgents } = vi.hoisted(() => ({ getFlowAgents: vi.fn() }))
vi.mock('$lib/api', () => ({ getFlowAgents }))

const NOW = new Date('2026-12-22T10:00:00Z')
const ago = (ms: number) => new Date(NOW.getTime() - ms).toISOString()
const MIN = 60_000

const bash = { kind: 'tool' as const, name: 'Bash', summary: 'go test ./...' }
const read = { kind: 'tool' as const, name: 'Read', summary: 'shop/a.go' }

function agent(over: Partial<FlowAgent> = {}): FlowAgent {
  return {
    id: 'a1', workflow_id: 'f1', session_id: 's1', agent_type: 'implementacia', phase: 'implement', status: 'running',
    started_at: ago(2 * MIN + 17_000), last_activity: ago(0), tool_calls: 12, files: [],
    must_fix: 0, should_fix: 0, suggestion: 0, tokens_in: 0, tokens_out: 0,
    role: 'implement', role_label: 'Implementácia', tasks: [4], model: 'sonnet', effort: 'medium',
    live: { steps: [read, bash], current: bash, quiet: false, last_write: ago(0) },
    ...over,
  }
}

let app: ReturnType<typeof mount> | undefined
async function render(agents: FlowAgent[], lead: '' | 'Vedenie' | 'Koordinátor' = 'Vedenie') {
  getFlowAgents.mockResolvedValue({ agents })
  const target = document.createElement('div')
  document.body.append(target)
  app = mount(FlowAgents, { target, props: { flowId: 'f1', lead } })
  await advance(400)
  return target
}
async function advance(ms: number) {
  await vi.advanceTimersByTimeAsync(ms)
  flushSync()
}
const text = (el: Element | null) => (el?.textContent ?? '').replace(/\s+/g, ' ').trim()

beforeEach(() => { vi.useFakeTimers(); vi.setSystemTime(NOW) })
afterEach(async () => {
  if (app) await unmount(app)
  app = undefined
  document.body.replaceChildren()
  vi.useRealTimers()
  getFlowAgents.mockReset()
})

it('should show the role, task, running step and time of a running agent', async () => {
  const target = await render([agent()])
  const row = target.querySelector('.agent-row')!
  for (const part of ['Implementácia', 'úloha 4', 'spúšťa', 'go test ./...', '2 min 17 s']) expect(text(row)).toContain(part)
  expect(row.classList.contains('live')).toBe(true)
  expect(row.querySelector('.avatar')!.classList.contains('run')).toBe(true)
})

it('should open and close the steps of a clicked agent', async () => {
  const target = await render([agent()])
  const card = target.querySelector<HTMLButtonElement>('.agent-card')!
  expect(card.getAttribute('aria-expanded')).toBe('false')
  card.click(); flushSync()
  expect(card.getAttribute('aria-expanded')).toBe('true')
  const detail = target.querySelector('.agent-detail')
  for (const part of ['shop/a.go', 'sonnet/medium', '12 volaní']) expect(text(detail)).toContain(part)
  card.click(); flushSync()
  expect(target.querySelector('.agent-detail')).toBeNull()
})

it('should render transcript text as text', async () => {
  const target = await render([agent({ live: { steps: [{ kind: 'text', text: '<img src=x>' }], quiet: false, last_write: ago(0) } })])
  target.querySelector<HTMLButtonElement>('.agent-card')!.click(); flushSync()
  expect(target.querySelector('img')).toBeNull()
  expect(text(target.querySelector('.agent-detail'))).toContain('<img src=x>')
})

it('should stop pulsing and say how long an agent is quiet', async () => {
  const target = await render([agent({ live: { steps: [read], quiet: true, last_write: ago(4 * MIN) } })])
  const row = target.querySelector('.agent-row')!
  expect(text(row)).toContain('ticho 4 min')
  expect(row.classList.contains('live')).toBe(false)
})

it('should show an agent whose transcript is not readable', async () => {
  const target = await render([agent({ live: undefined })])
  expect(text(target.querySelector('.agent-row'))).toContain('Implementácia')
  target.querySelector<HTMLButtonElement>('.agent-card')!.click(); flushSync()
  expect(text(target.querySelector('.agent-detail'))).toContain('Kroky agenta sa nedajú prečítať.')
})

it('should list ended agents as chips with the verdict', async () => {
  const target = await render([
    agent({ id: 'r1', role: 'review', role_label: 'Kontrola', tasks: [1], status: 'done', verdict: 'PASS', ended_at: ago(0), live: undefined }),
    agent({ id: 'x1', status: 'failed', ended_at: ago(0), live: undefined }),
  ])
  const chips = [...target.querySelectorAll('.ended-agent')].map(text)
  expect(chips[0]).toContain('Kontrola')
  expect(chips[0]).toContain('PASS')
  expect(chips[1]).toContain('zlyhal')
  expect(target.querySelector('.agent-row')).toBeNull()
})

it('should poll every 2 s only while an agent runs', async () => {
  await render([agent()])
  const before = getFlowAgents.mock.calls.length
  await advance(2000)
  expect(getFlowAgents.mock.calls.length).toBe(before + 1)
  await unmount(app!); app = undefined
  await advance(10_000)
  expect(getFlowAgents.mock.calls.length).toBe(before + 1)
})

it('should not poll when no agent runs', async () => {
  await render([agent({ status: 'done', ended_at: ago(0), live: undefined })])
  const before = getFlowAgents.mock.calls.length
  await advance(10_000)
  expect(getFlowAgents.mock.calls.length).toBe(before)
})

it('should keep the last known agents when a load fails', async () => {
  vi.spyOn(console, 'warn').mockImplementation(() => {})
  const target = await render([agent()])
  getFlowAgents.mockRejectedValue(new Error('offline'))
  await advance(2000)
  expect(target.querySelector('.agent-row')).not.toBeNull()
  vi.mocked(console.warn).mockRestore()
})

it('should turn an open agent into a chip when it ends', async () => {
  const target = await render([agent()])
  target.querySelector<HTMLButtonElement>('.agent-card')!.click(); flushSync()
  getFlowAgents.mockResolvedValue({ agents: [agent({ status: 'done', ended_at: ago(0), live: undefined })] })
  await advance(2000)
  expect(target.querySelector('.agent-row')).toBeNull()
  expect(target.querySelector('.agent-detail')).toBeNull()
  expect(target.querySelectorAll('.ended-agent')).toHaveLength(1)
})

it('should say what the lead does', async () => {
  let target = await render([], 'Vedenie')
  expect(text(target)).toBe('Vedenie pracuje samo, bez agentov')
  await unmount(app!); app = undefined
  target = await render([agent(), agent({ id: 'a2' }), agent({ id: 'a3' })], 'Koordinátor')
  expect(text(target.querySelector('.lead'))).toBe('Koordinátor čaká na 3 agentov')
  await unmount(app!); app = undefined
  target = await render([], '')
  expect(text(target)).toBe('')
})

it('should not count an agent without a sign of life for an hour as running', async () => {
  const dead = agent({ id: 'd1', last_activity: ago(61 * MIN), live: { steps: [bash], current: bash, quiet: true, last_write: ago(61 * MIN) } })
  const target = await render([dead])
  expect(target.querySelector('.agent-row')).toBeNull()
  expect(text(target.querySelector('.ended-agent'))).toContain('bez odozvy')
  expect(text(target.querySelector('.lead'))).toContain('bez agentov')
  const before = getFlowAgents.mock.calls.length
  await advance(10_000)
  expect(getFlowAgents.mock.calls.length).toBe(before)
})

it('should keep a long running step whose transcript or hooks moved within the hour', async () => {
  const target = await render([
    agent({ id: 'w1', last_activity: ago(70 * MIN), live: { steps: [bash], current: bash, quiet: false, last_write: ago(50 * MIN) } }),
    agent({ id: 'w2', last_activity: ago(5 * MIN), live: undefined }),
  ])
  expect(target.querySelectorAll('.agent-row')).toHaveLength(2)
})

it('should show only the newest ended agents until asked for all', async () => {
  const target = await render(Array.from({ length: 30 }, (_, i) => agent({ id: `e${i}`, tasks: [i + 1], status: 'done', ended_at: ago(0), live: undefined })))
  expect(target.querySelectorAll('.ended-agent')).toHaveLength(6)
  expect(text(target.querySelector('.ended'))).toContain('úloha 30')
  const more = target.querySelector<HTMLButtonElement>('.ended button')!
  expect(text(more)).toBe('Všetci dokončení (30)')
  more.click(); flushSync()
  expect(target.querySelectorAll('.ended-agent')).toHaveLength(30)
})

it('should load again when an agent event arrives', async () => {
  const target = await render([])
  getFlowAgents.mockResolvedValue({ agents: [agent()] })
  appState.workflowActivityCounter++
  flushSync()
  await advance(400)
  expect(target.querySelector('.agent-row')).not.toBeNull()
})

it('should ignore a response older than the last one', async () => {
  const target = await render([])
  let slow!: (r: { agents: FlowAgent[] }) => void
  getFlowAgents.mockReturnValueOnce(new Promise(r => { slow = r }))
  appState.workflowActivityCounter++
  flushSync()
  await advance(400)
  getFlowAgents.mockResolvedValue({ agents: [agent({ id: 'new' }), agent({ id: 'new2' })] })
  appState.workflowActivityCounter++
  flushSync()
  await advance(400)
  slow({ agents: [] })
  await advance(0)
  expect(target.querySelectorAll('.agent-row')).toHaveLength(2)
})

it('should stand still when it cannot tell what the agent does', async () => {
  const target = await render([agent({ live: undefined })])
  expect(target.querySelector('.agent-row')!.classList.contains('live')).toBe(false)
})

it('should show the agent that ended last even when it started first', async () => {
  const early = agent({ id: 'early', tasks: [99], status: 'done', verdict: 'FAIL', ended_at: ago(0), live: undefined })
  const others = Array.from({ length: 8 }, (_, i) => agent({ id: `e${i}`, tasks: [i + 1], status: 'done', ended_at: ago(MIN), live: undefined }))
  const target = await render([early, ...others])
  expect(text(target.querySelector('.ended'))).toContain('úloha 99')
})

it('should not claim that an agent without visible steps did nothing', async () => {
  const target = await render([agent({ live: { steps: [], quiet: false, last_write: ago(0) } })])
  target.querySelector<HTMLButtonElement>('.agent-card')!.click(); flushSync()
  expect(text(target.querySelector('.agent-detail'))).toContain('Zatiaľ nevidno žiadny krok.')
})
