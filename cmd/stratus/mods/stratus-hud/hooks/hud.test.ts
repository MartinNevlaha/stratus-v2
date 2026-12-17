import { describe, expect, mock, test } from 'claude-code/testing'
import type { On } from 'claude-code'
import type { MockClock } from 'claude-code/testing'

import type { Flow } from '../types'
import { denialsOf, flowBand, freshDenials, parseClean, pickFlow } from './hud'

const flow = (over: Partial<Flow> = {}): Flow => ({
  id: 'flow-a', title: 'Add mods', status: 'running', sessions: ['sess-1'], updated_at: '2026-12-17T10:00:00Z',
  steps: [{ key: 'clarify', status: 'done' }, { key: 'plan', status: 'done' }, { key: 'implement', status: 'running' }, { key: 'finish', status: 'pending' }],
  tasks: [{ index: 0, title: 'a', status: 'done', difficulty: 'normal', difficulty_by: 'plan' }, { index: 1, title: 'b', status: 'pending', difficulty: 'normal', difficulty_by: 'plan' }],
  plan_rel: 'docs/plans/a.md',
  approval: { at: '2026-12-17T09:00:00Z', by: 'používateľ', summary: 'ok', plan_rel: 'docs/plans/a.md', plan_sha: 'x', tasks: 2 },
  ...over,
})

describe('hud', () => {
  test('pickFlow returns the running flow of this session', () => {
    const mine = flow({ id: 'mine' })
    expect(pickFlow([flow({ id: 'other', sessions: ['sess-2'] }), mine], 'sess-1')?.id).toBe('mine')
  })

  test('pickFlow returns null for another session’s flow, a finished one or no flows', () => {
    expect(pickFlow([flow({ sessions: ['sess-2'] })], 'sess-1')).toBeNull()
    expect(pickFlow([flow({ status: 'done' })], 'sess-1')).toBeNull()
    expect(pickFlow([], 'sess-1')).toBeNull()
  })

  test('pickFlow takes the most recently updated of several flows of this session', () => {
    const older = flow({ id: 'older', updated_at: '2026-12-17T09:00:00Z' })
    const newer = flow({ id: 'newer', updated_at: '2026-12-17T11:00:00Z' })
    expect(pickFlow([newer, older], 'sess-1')?.id).toBe('newer')
    expect(pickFlow([older, newer], 'sess-1')?.id).toBe('newer')
  })

  test('flowBand shows the running step, the tasks and an approved plan', () => {
    expect(flowBand(flow())).toBe('◆ Add mods · Realizácia · úlohy 1/2 · plán schválený')
  })

  test('flowBand says a plan waits for approval, or that the approval no longer holds', () => {
    expect(flowBand(flow({ approval: undefined }))).toBe('◆ Add mods · Realizácia · úlohy 1/2 · čaká na schválenie')
    const stale = flow().approval!
    expect(flowBand(flow({ approval: { ...stale, stale: true } }))).toBe('◆ Add mods · Realizácia · úlohy 1/2 · schválenie neplatí')
  })

  test('flowBand leaves out the approval without a plan and the tasks without tasks', () => {
    expect(flowBand(flow({ plan_rel: undefined, approval: undefined }))).toBe('◆ Add mods · Realizácia · úlohy 1/2')
    expect(flowBand(flow({ plan_rel: undefined, approval: undefined, tasks: [] }))).toBe('◆ Add mods · Realizácia')
    expect(flowBand(flow({ plan_rel: undefined, approval: undefined, tasks: null }))).toBe('◆ Add mods · Realizácia')
  })

  test('flowBand names the last done step when none runs, and no step when none started', () => {
    const idle = flow({ steps: [{ key: 'clarify', status: 'done' }, { key: 'plan', status: 'done' }, { key: 'implement', status: 'pending' }], tasks: [] , plan_rel: undefined })
    expect(flowBand(idle)).toBe('◆ Add mods · Plán')
    expect(flowBand(flow({ steps: [{ key: 'clarify', status: 'pending' }], tasks: [], plan_rel: undefined }))).toBe('◆ Add mods')
  })

  test('flowBand cuts a title over 40 characters and counts code points', () => {
    const title = 'Úprava čítania súborov z disku pre všetky vrstvy aplikácie'
    expect(title.length).toBeGreaterThan(45)
    expect(flowBand(flow({ title, steps: [], tasks: [], plan_rel: undefined }))).toBe(`◆ ${[...title].slice(0, 40).join('')}…`)
    const exactly = 'x'.repeat(40)
    expect(flowBand(flow({ title: exactly, steps: [], tasks: [], plan_rel: undefined }))).toBe(`◆ ${exactly}`)
    // an emoji is one code point, though two UTF-16 units
    const emoji = '😀'.repeat(40)
    expect(flowBand(flow({ title: emoji, steps: [], tasks: [], plan_rel: undefined }))).toBe(`◆ ${emoji}`)
    expect(flowBand(flow({ title: `${emoji}!`, steps: [], tasks: [], plan_rel: undefined }))).toBe(`◆ ${emoji}…`)
  })

  test('parseClean drops control characters from strings and keeps newlines and tabs', () => {
    const parsed = parseClean<{ title: string; plan: string; n: number }>(JSON.stringify({ title: 'a\u001b[2Jb\u0007', plan: '# P\n\tx', n: 1 }))
    expect(parsed).toEqual({ title: 'a[2Jb', plan: '# P\n\tx', n: 1 })
  })

  test('denials come newest first; fresh ones are this session’s, past the last seen, oldest first', () => {
    const ev = (id: number, session_id: string) => ({ id, ts: `t${id}`, refs: { hook: 'phase_guard', tool_name: 'Edit', reason: 'verify phase', session_id } })
    const denials = denialsOf([ev(3, 'sess-1'), ev(5, 'sess-1'), ev(4, 'sess-2')])
    expect(denials.map(d => d.id)).toEqual([5, 4, 3])
    expect(denials[0]).toMatchObject({ hook: 'phase_guard', tool: 'Edit', reason: 'verify phase', sessionId: 'sess-1' })
    expect(freshDenials(denials, 2, 'sess-1').map(d => d.id)).toEqual([3, 5])
    expect(freshDenials(denials, 3, 'sess-1').map(d => d.id)).toEqual([5])
  })
})

type World = {
  flows: Flow[]; events: object[]
  isDown: boolean; toasts: string[]; urls: string[]; writes: string[]; opened: string[]; clock?: MockClock
  sessionId: string; port: string; stall?: Promise<void>
}
const world = (): World => ({
  flows: [flow()], events: [], isDown: false, toasts: [], urls: [], writes: [], opened: [],
  sessionId: 'sess-1', port: '41999',
})
const JSON_TYPE = { 'content-type': 'application/json' }
const respond = (body: unknown) => ({ value: { status: 200, ok: true, headers: JSON_TYPE, text: JSON.stringify(body) } }) as never

// The engine beneath a started interactive session: the Stratus API, the port command, toasts and the pane.
const start = async ($: { session: { start: (e: never) => Promise<unknown> } }, on: On, w: World) => {
  w.clock = mock.clock(on)
  on('session.id', () => ({ value: w.sessionId }) as never)
  on('process.run', () => ({ value: { exitCode: 0, stdout: `${w.port}\n`, stderr: '', isStdoutTruncated: false, isStderrTruncated: false } }) as never)
  on('http.fetch', async ($, e) => {
    w.urls.push(e.url)
    if (w.stall) await w.stall
    if (w.isDown || new URL(e.url).port !== w.port) throw new Error('connect ECONNREFUSED')
    const path = new URL(e.url).pathname
    if (e.init?.method) w.writes.push(`${e.init.method} ${path}`)
    if (path === '/api/dashboard/state') return respond({ flows: w.flows })
    if (path === '/api/events/search') return respond({ results: w.events })
    throw new Error(`unexpected ${e.url}`)
  })
  on('ui.toast', ($, e) => (w.toasts.push(e.text), { value: undefined }) as never)
  on('command.register', () => ({ value: { command: 'stratus' } }) as never)
  on('ui.open', ($, e) => (w.opened.push(e.id), { value: { isPlaced: true } }) as never)
  on('ui.render', { component: 'AbovePrompt' }, () => ({ type: 'engine', ref: 0 }) as never)
  on('session.start', ($, e) => ({ cwd: e.cwd }))
  await $.session.start({ cwd: '/w', surface: null, isInteractive: true } as never)
  await w.clock.advance(0)
}
const FULL = { columns: 160, rows: 40, isFullscreen: true }
const band = { plugin: 'stratus-hud', surface: 'terminal', component: 'AbovePrompt', requestId: 'band', props: { hasSurvey: false, isWorking: false }, viewport: FULL } as never
const pane = {
  plugin: 'stratus-hud', surface: 'terminal', component: 'Pane', requestId: 'stratus',
  props: { title: 'Stratus', isFocused: true, bodyColumns: 80, placement: 'dock', scroll: { offset: 0, bodyRows: 30 }, view: {} },
  viewport: FULL,
} as never

test('the band shows the session’s flow from the port `stratus port` names', async ($, on) => {
  const w = world()
  await start($, on, w)
  expect(w.urls[0]).toBe('http://127.0.0.1:41999/api/dashboard/state')
  const ui = await $.ui.mount(band)
  expect(await ui.find({ type: 'Text', text: '◆ Add mods · Realizácia · úlohy 1/2 · plán schválený' })).toBeDefined()
  await ui.unmount()
})

test('a new denial of this session toasts once; another session’s denial and a step change do not', async ($, on) => {
  const w = world()
  w.events = [{ id: 7, ts: 't7', refs: { hook: 'phase_guard', tool_name: 'Edit', reason: 'old', session_id: 'sess-1' } }]
  await start($, on, w)
  expect(w.toasts).toEqual([])

  w.flows = [flow({ steps: [{ key: 'implement', status: 'done' }, { key: 'finish', status: 'running' }] })]
  w.events = [
    { id: 9, ts: 't9', refs: { hook: 'delegation_guard', tool_name: 'Agent', reason: 'other session', session_id: 'sess-2' } },
    { id: 8, ts: 't8', refs: { hook: 'phase_guard', tool_name: 'Write', reason: 'verify is read-only', session_id: 'sess-1' } },
    ...w.events,
  ]
  await w.clock!.advance(5_000)
  expect(w.toasts).toEqual(['⛔ phase_guard blocked Write: verify is read-only'])

  await w.clock!.advance(5_000)
  expect(w.toasts).toHaveLength(1)
})

test('with the API down the band says offline, and the pane says how to start it', async ($, on) => {
  const w = world()
  w.isDown = true
  await start($, on, w)
  const ui = await $.ui.mount(band)
  expect(await ui.find({ text: '◈ stratus offline' })).toBeDefined()
  await ui.unmount()
  const p = await $.ui.mount(pane)
  expect(await p.find({ text: /stratus serve/ })).toBeDefined()
  await p.unmount()
})

test('/stratus opens the pane, which lists the flow’s steps, tasks with difficulty, approval and the denials', async ($, on) => {
  const w = world()
  w.flows = [flow({
    tasks: [
      { index: 0, title: 'Write the mod', status: 'done', difficulty: 'hard', difficulty_by: 'plan' },
      { index: 1, title: 'Wire it up', status: 'pending', difficulty: 'simple', difficulty_by: 'používateľ' },
      { index: 2, title: 'Document it', status: 'pending', difficulty: '', difficulty_by: 'default' },
    ],
  })]
  w.events = [{ id: 1, ts: 't1', refs: { hook: 'bash_write_guard', tool_name: 'Bash', reason: 'no flow', session_id: 'sess-1' } }]
  await start($, on, w)
  expect(await $.command.run({ command: 'stratus', args: '' } as never)).toMatchObject({ text: 'Stratus pane opened.' })
  expect(w.opened).toEqual(['stratus'])

  const p = await $.ui.mount(pane)
  expect(await p.find({ type: 'Text', text: 'Add mods' })).toBeDefined()
  expect(await p.find({ text: '✓ Ujasnenie' })).toBeDefined()
  expect(await p.find({ text: '▸ Realizácia' })).toBeDefined()
  expect(await p.find({ text: '· Zlúčenie' })).toBeDefined()
  expect(await p.find({ text: '✓ Write the mod · náročná' })).toBeDefined()
  expect(await p.find({ text: '· Wire it up · jednoduchá' })).toBeDefined()
  expect(await p.find({ text: '· Document it · bežná' })).toBeDefined()
  expect(await p.find({ text: /plán schválený/ })).toBeDefined()
  expect(await p.find({ text: 'bash_write_guard' })).toBeDefined()
  expect(await p.find({ text: 'no flow' })).toBeDefined()
  // the pane only shows: no button, so nothing calls the API
  expect(await p.findAll({ type: 'Button' })).toEqual([])
  expect(w.writes).toEqual([])
  expect(w.urls.every(u => !u.includes('/api/workflows'))).toBe(true)
  await p.unmount()
})

test('the pane says when the approval no longer holds or the plan still waits', async ($, on) => {
  const w = world()
  w.flows = [flow({ approval: { ...flow().approval!, stale: true } })]
  await start($, on, w)
  const p = await $.ui.mount(pane)
  expect(await p.find({ text: /schválenie neplatí/ })).toBeDefined()
  await p.unmount()

  w.flows = [flow({ approval: undefined })]
  await w.clock!.advance(5_000)
  const q = await $.ui.mount(pane)
  expect(await q.find({ text: /čaká na schválenie/ })).toBeDefined()
  await q.unmount()
})

test('without a flow in this session the pane says so and still shows the denials', async ($, on) => {
  const w = world()
  w.flows = [flow({ sessions: ['sess-2'] })]
  w.events = [{ id: 1, ts: 't1', refs: { hook: 'phase_guard', tool_name: 'Edit', reason: 'verify is read-only', session_id: 'sess-1' } }]
  await start($, on, w)
  const p = await $.ui.mount(pane)
  expect(await p.find({ text: 'Žiadny flow v tejto relácii.' })).toBeDefined()
  expect(await p.find({ text: 'phase_guard' })).toBeDefined()
  expect(await p.find({ text: 'Add mods' })).toBeUndefined()
  await p.unmount()
})

test('a non-interactive session registers the command but never polls', async ($, on) => {
  const w = world()
  w.clock = mock.clock(on)
  on('http.fetch', ($, e) => (w.urls.push(e.url), respond({})))
  on('command.register', () => ({ value: { command: 'stratus' } }) as never)
  on('session.start', ($, e) => ({ cwd: e.cwd }))
  await $.session.start({ cwd: '/w', surface: null, isInteractive: false } as never)
  await w.clock.advance(10_000)
  expect(w.urls).toEqual([])
})

test('after /clear the new session id picks the flow and the denials', async ($, on) => {
  const w = world()
  w.flows = [flow(), flow({ id: 'flow-new', title: 'New work', sessions: ['sess-9'] })]
  await start($, on, w)
  w.sessionId = 'sess-9'
  w.events = [{ id: 4, ts: 't4', refs: { hook: 'phase_guard', tool_name: 'Edit', reason: 'verify is read-only', session_id: 'sess-9' } }]
  await w.clock!.advance(5_000)
  expect(w.toasts).toEqual(['⛔ phase_guard blocked Edit: verify is read-only'])
  const ui = await $.ui.mount(band)
  expect(await ui.find({ type: 'Text', text: /^◆ New work/ })).toBeDefined()
  await ui.unmount()
})

test('while the API is down the port is looked up again, so a server back on another port is found', async ($, on) => {
  const w = world()
  await start($, on, w)
  w.port = '42001'
  await w.clock!.advance(30_000)
  expect(w.urls.at(-1)).toBe('http://127.0.0.1:41999/api/dashboard/state')
  await w.clock!.advance(5_000)
  expect(w.urls.at(-1)).toMatch(/^http:\/\/127\.0\.0\.1:42001\//)
  const ui = await $.ui.mount(band)
  expect(await ui.find({ type: 'Text', text: /^◆ Add mods/ })).toBeDefined()
  await ui.unmount()
})

test('a slow API gets one poll at a time', async ($, on) => {
  const w = world()
  await start($, on, w)
  let release = () => {}
  w.stall = new Promise<void>(resolve => (release = resolve))
  const before = w.urls.length
  await w.clock!.advance(5_000)
  await w.clock!.advance(5_000)
  await w.clock!.advance(5_000)
  expect(w.urls.length - before).toBe(1)
  w.stall = undefined
  release()
  await w.clock!.advance(5_000)
  expect(w.urls.filter(u => u.endsWith('/api/dashboard/state')).length).toBeGreaterThan(2)
})

test('API strings reach the band and the pane without control characters', async ($, on) => {
  const w = world()
  w.flows = [flow({ title: 'Add\u001b[31m mods', tasks: [{ index: 0, title: 'do\u001b[2J it', status: 'pending', difficulty: 'normal', difficulty_by: 'plan' }] })]
  await start($, on, w)
  const ui = await $.ui.mount(band)
  expect(await ui.find({ type: 'Text', text: /^◆ Add\[31m mods/ })).toBeDefined()
  await ui.unmount()
  const p = await $.ui.mount(pane)
  expect(await p.find({ text: /do\[2J it/ })).toBeDefined()
  await p.unmount()
})

test('the band is one line, cut at its end', async ($, on) => {
  const w = world()
  await start($, on, w)
  const ui = await $.ui.mount(band)
  expect(await ui.drawn()).toMatchObject({ type: 'Text', props: { wrap: 'truncate' } })
  expect(await ui.findAll({ type: 'Box' })).toEqual([])
  await ui.unmount()
})
