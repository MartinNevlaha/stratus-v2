// @vitest-environment jsdom
import { it, expect, vi, afterEach } from 'vitest'
import { mount, unmount, flushSync } from 'svelte'
import RolesTable from './RolesTable.svelte'
import type { RolesResponse, RoleSetting } from '$lib/types'

const cell = (model: string, effort: string): RoleSetting => ({ model, effort })
const row = (model: string) => ({ simple: cell(model, 'low'), normal: cell(model, 'medium'), hard: cell(model, 'high') })

function response(over: Partial<RolesResponse> = {}): RolesResponse {
  const agents = { plan: row('opus'), diagnose: row('opus'), implement: row('sonnet'), review: row('opus') }
  return {
    table: { agents, lead: { ...cell('opus', 'high'), mode: 'default' }, coordinator: { ...cell('opus', 'medium'), mode: 'auto' } },
    default: { agents, lead: { ...cell('opus', 'high'), mode: 'default' }, coordinator: { ...cell('opus', 'medium'), mode: 'auto' } },
    global: {},
    project: {},
    sources: { 'implement.hard': 'default' },
    catalog: [
      { model: 'opus', efforts: ['low', 'medium', 'high'] },
      { model: 'sonnet', efforts: ['low', 'medium', 'high'] },
      { model: 'haiku', efforts: [] },
    ],
    catalog_error: '',
    labels: { plan: 'Návrh a plán', diagnose: 'Diagnostika', implement: 'Implementácia', review: 'Kontrola' },
    ...over,
  }
}

interface Call { method: string; url: string; body: unknown }

function stubFetch(roles: RolesResponse, opts: { putStatus?: number; putBody?: unknown; blocksFail?: boolean } = {}) {
  const calls: Call[] = []
  vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = new URL(String(input), 'http://localhost')
    const method = init?.method ?? 'GET'
    calls.push({ method, url: url.pathname + url.search, body: init?.body ? JSON.parse(String(init.body)) : undefined })
    if (url.pathname === '/api/roles/blocks') {
      if (opts.blocksFail) return new Response(JSON.stringify({ error: 'read blocks failed' }), { status: 500 })
      return new Response(JSON.stringify({ days: 30, counts: { phase_guard: 3, agent_guard: 1, release_guard: 0 } }))
    }
    if (method === 'PUT') {
      return new Response(JSON.stringify(opts.putBody ?? roles), { status: opts.putStatus ?? 200 })
    }
    return new Response(JSON.stringify(roles))
  }))
  return calls
}

async function settle() { for (let i = 0; i < 20; i++) await Promise.resolve(); flushSync() }

async function render() {
  const target = document.createElement('div')
  document.body.appendChild(target)
  const app = mount(RolesTable, { target })
  await settle()
  return { target, cleanup: async () => { await unmount(app); target.remove() } }
}

function choose(select: HTMLSelectElement, value: string) {
  select.value = value
  select.dispatchEvent(new Event('change', { bubbles: true }))
  flushSync()
}

const cellEl = (target: Element, key: string) => target.querySelector<HTMLElement>(`[data-cell="${key}"]`)!
const button = (target: Element, text: string) =>
  [...target.querySelectorAll('button')].find(b => b.textContent?.trim() === text)

afterEach(() => { vi.unstubAllGlobals() })

it('should render 4 roles by 3 difficulties plus the lead and the coordinator', async () => {
  stubFetch(response())
  const { target, cleanup } = await render()
  try {
    expect(target.textContent).toContain('Roly a náročnosť')
    for (const label of ['Návrh a plán', 'Diagnostika', 'Implementácia', 'Kontrola', 'Vedenie', 'Koordinátor']) {
      expect(target.textContent).toContain(label)
    }
    for (const head of ['jednoduchá', 'bežná', 'náročná']) expect(target.textContent).toContain(head)
    for (const role of ['plan', 'diagnose', 'implement', 'review']) {
      for (const d of ['simple', 'normal', 'hard']) expect(cellEl(target, `${role}.${d}`)).toBeTruthy()
    }
    expect(cellEl(target, 'lead')).toBeTruthy()
    expect(cellEl(target, 'coordinator')).toBeTruthy()
    expect(target.textContent).toContain('(jedno nastavenie; v relácii ho zmeníš cez /model a /effort)')
    expect(cellEl(target, 'implement.hard').querySelector<HTMLSelectElement>('.model')!.value).toBe('sonnet')
    expect(cellEl(target, 'implement.hard').querySelector<HTMLSelectElement>('.effort')!.value).toBe('high')
  } finally { await cleanup() }
})

it('should send the changed cell with PUT scope=global when Uložiť is clicked', async () => {
  const calls = stubFetch(response())
  const { target, cleanup } = await render()
  try {
    choose(cellEl(target, 'implement.hard').querySelector<HTMLSelectElement>('.effort')!, 'low')
    button(target, 'Uložiť')!.click()
    await settle()
    const put = calls.find(c => c.method === 'PUT')!
    expect(put.url).toBe('/api/roles?scope=global')
    expect(put.body).toEqual({ agents: { implement: { hard: { model: 'sonnet', effort: 'low' } } } })
  } finally { await cleanup() }
})

it('should send scope=project in project scope and offer to clear the project layer', async () => {
  const calls = stubFetch(response({ project: { agents: { review: { simple: cell('opus', 'low') } } } }))
  const { target, cleanup } = await render()
  try {
    expect(button(target, 'Zrušiť nastavenie projektu')).toBeUndefined()
    button(target, 'Len tento projekt')!.click()
    flushSync()
    choose(cellEl(target, 'lead').querySelector<HTMLSelectElement>('.effort')!, 'low')
    button(target, 'Uložiť')!.click()
    await settle()
    const put = calls.find(c => c.method === 'PUT')!
    expect(put.url).toBe('/api/roles?scope=project')
    expect(put.body).toEqual({
      agents: { review: { simple: { model: 'opus', effort: 'low' } } },
      lead: { model: 'opus', effort: 'low', mode: 'default' },
    })
    button(target, 'Zrušiť nastavenie projektu')!.click()
    await settle()
    const puts = calls.filter(c => c.method === 'PUT')
    expect(puts[1].url).toBe('/api/roles?scope=project')
    expect(puts[1].body).toEqual({})
  } finally { await cleanup() }
})

it('should mark cells that come from the project', async () => {
  stubFetch(response({ sources: { 'implement.hard': 'project', 'plan.simple': 'global' } }))
  const { target, cleanup } = await render()
  try {
    expect(cellEl(target, 'implement.hard').textContent).toContain('projekt')
    expect(cellEl(target, 'plan.simple').textContent).not.toContain('projekt')
  } finally { await cleanup() }
})

it('should show the server message when saving fails with 400', async () => {
  stubFetch(response(), { putStatus: 400, putBody: { error: 'implement.hard: model sonnet has no effort "max"' } })
  const { target, cleanup } = await render()
  try {
    button(target, 'Uložiť')!.click()
    await settle()
    expect(target.querySelector('.err-msg')?.textContent).toBe('implement.hard: model sonnet has no effort "max"')
  } finally { await cleanup() }
})

it('should show no effort select for a model that lists no efforts', async () => {
  stubFetch(response())
  const { target, cleanup } = await render()
  try {
    const implement = cellEl(target, 'implement.hard')
    choose(implement.querySelector<HTMLSelectElement>('.model')!, 'haiku')
    expect(implement.querySelector('.effort')).toBeNull()
  } finally { await cleanup() }
})

it('should show the catalog error line when the catalog could not be read', async () => {
  stubFetch(response({ catalog_error: 'find claude: not found' }))
  const { target, cleanup } = await render()
  try {
    expect(target.textContent).toContain('Katalóg modelov sa nepodarilo načítať, ponuka je predvolená: find claude: not found')
  } finally { await cleanup() }
})

it('should render the block counts of the last 30 days', async () => {
  stubFetch(response())
  const { target, cleanup } = await render()
  try {
    expect(target.textContent).toContain('Blokovania za 30 dní')
    expect(target.textContent).toContain('Pravidlo 2 (zápisy rolí): 3 · Model a stupeň agenta: 1')
    expect(target.textContent).not.toContain('Pravidlo 3')
  } finally { await cleanup() }
})

// The project overrides implement.hard (opus/high) while the built-in default is sonnet/high.
function projectOverride(): RolesResponse {
  const base = response()
  const agents = { ...base.table.agents!, implement: { ...row('sonnet'), hard: cell('opus', 'high') } }
  return {
    ...base,
    table: { ...base.table, agents },
    project: { agents: { implement: { hard: cell('opus', 'high') } } },
    sources: { 'implement.hard': 'project' },
  }
}

it('should seed a global cell from the default and not the project, and note the override', async () => {
  const calls = stubFetch(projectOverride())
  const { target, cleanup } = await render()
  try {
    const implement = cellEl(target, 'implement.hard')
    expect(implement.querySelector<HTMLSelectElement>('.model')!.value).toBe('sonnet')
    expect(implement.textContent).toContain('Projekt má vlastné nastavenie')
    expect(cellEl(target, 'plan.hard').textContent).not.toContain('Projekt má vlastné nastavenie')
    choose(implement.querySelector<HTMLSelectElement>('.effort')!, 'low')
    button(target, 'Uložiť')!.click()
    await settle()
    const put = calls.find(c => c.method === 'PUT')!
    expect(put.url).toBe('/api/roles?scope=global')
    expect(put.body).toEqual({ agents: { implement: { hard: { model: 'sonnet', effort: 'low' } } } })
  } finally { await cleanup() }
})

it('should seed a global cell from the global layer when it has a value', async () => {
  const res = projectOverride()
  res.global = { agents: { implement: { hard: cell('opus', 'low') } } }
  const calls = stubFetch(res)
  const { target, cleanup } = await render()
  try {
    const implement = cellEl(target, 'implement.hard')
    expect(implement.querySelector<HTMLSelectElement>('.effort')!.value).toBe('low')
    choose(implement.querySelector<HTMLSelectElement>('.model')!, 'sonnet')
    button(target, 'Uložiť')!.click()
    await settle()
    expect(calls.find(c => c.method === 'PUT')!.body).toEqual({ agents: { implement: { hard: { model: 'sonnet', effort: 'low' } } } })
  } finally { await cleanup() }
})

it('should show the project value in project scope', async () => {
  stubFetch(projectOverride())
  const { target, cleanup } = await render()
  try {
    button(target, 'Len tento projekt')!.click()
    flushSync()
    const implement = cellEl(target, 'implement.hard')
    expect(implement.querySelector<HTMLSelectElement>('.model')!.value).toBe('opus')
    expect(implement.textContent).not.toContain('Projekt má vlastné nastavenie')
  } finally { await cleanup() }
})

it('should say the block counts could not be loaded and log the error', async () => {
  const log = vi.spyOn(console, 'error').mockImplementation(() => {})
  stubFetch(response(), { blocksFail: true })
  const { target, cleanup } = await render()
  try {
    expect(target.textContent).toContain('Počty blokovaní sa nepodarilo načítať.')
    expect(target.textContent).not.toContain('Pravidlo 2')
    expect(log).toHaveBeenCalled()
  } finally { log.mockRestore(); await cleanup() }
})

const modeSelect = (target: Element, key: string) => cellEl(target, key).querySelector<HTMLSelectElement>('.mode')

it('should show a mode select with the Slovak labels for Vedenie and Koordinátor only', async () => {
  stubFetch(response())
  const { target, cleanup } = await render()
  try {
    expect(modeSelect(target, 'lead')!.value).toBe('default')
    expect(modeSelect(target, 'coordinator')!.value).toBe('auto')
    expect([...modeSelect(target, 'lead')!.options].map(o => o.textContent)).toEqual(
      ['predvolený', 'prijímať úpravy', 'plán', 'auto', 'bez povolení'],
    )
    expect(target.querySelectorAll('.mode')).toHaveLength(2)
    expect(modeSelect(target, 'implement.hard')).toBeNull()
  } finally { await cleanup() }
})

it('should send the chosen mode together with model and effort', async () => {
  const calls = stubFetch(response())
  const { target, cleanup } = await render()
  try {
    choose(modeSelect(target, 'coordinator')!, 'bypassPermissions')
    button(target, 'Uložiť')!.click()
    await settle()
    expect(calls.find(c => c.method === 'PUT')!.body).toEqual({
      coordinator: { model: 'opus', effort: 'medium', mode: 'bypassPermissions' },
    })
  } finally { await cleanup() }
})

it('should keep the mode when the model or effort of Vedenie changes', async () => {
  const calls = stubFetch(response())
  const { target, cleanup } = await render()
  try {
    choose(modeSelect(target, 'lead')!, 'plan')
    choose(cellEl(target, 'lead').querySelector<HTMLSelectElement>('.effort')!, 'low')
    choose(cellEl(target, 'lead').querySelector<HTMLSelectElement>('.model')!, 'sonnet')
    button(target, 'Uložiť')!.click()
    await settle()
    expect(calls.find(c => c.method === 'PUT')!.body).toEqual({ lead: { model: 'sonnet', effort: 'low', mode: 'plan' } })
  } finally { await cleanup() }
})

it('should show the default mode for a global cell that sets none', async () => {
  const res = response()
  res.global = { coordinator: cell('sonnet', 'low') }
  stubFetch(res)
  const { target, cleanup } = await render()
  try {
    expect(modeSelect(target, 'coordinator')!.value).toBe('auto')
  } finally { await cleanup() }
})

const bypassBox = (target: Element, key: string) => cellEl(target, key).querySelector<HTMLInputElement>('input.allow-bypass')

it('should offer the bypass checkbox for Vedenie and Koordinátor only, ticked by default', async () => {
  stubFetch(response())
  const { target, cleanup } = await render()
  try {
    expect(target.querySelectorAll('input.allow-bypass')).toHaveLength(2)
    expect(bypassBox(target, 'lead')!.checked).toBe(true)
    expect(bypassBox(target, 'coordinator')!.checked).toBe(true)
    expect(bypassBox(target, 'implement.hard')).toBeNull()
    expect(cellEl(target, 'lead').textContent).toContain('Povoliť režim bez povolení')
  } finally { await cleanup() }
})

it('should send allow_bypass false when the checkbox is unticked', async () => {
  const calls = stubFetch(response())
  const { target, cleanup } = await render()
  try {
    const box = bypassBox(target, 'lead')!
    box.checked = false
    box.dispatchEvent(new Event('change', { bubbles: true }))
    flushSync()
    button(target, 'Uložiť')!.click()
    await settle()
    expect(calls.find(c => c.method === 'PUT')!.body).toEqual({
      lead: { model: 'opus', effort: 'high', mode: 'default', allow_bypass: false },
    })
  } finally { await cleanup() }
})

it('should send no allow_bypass when the checkbox is ticked again', async () => {
  const res = response()
  res.global = { lead: { ...cell('opus', 'high'), mode: 'default', allow_bypass: false } }
  const calls = stubFetch(res)
  const { target, cleanup } = await render()
  try {
    const box = bypassBox(target, 'lead')!
    expect(box.checked).toBe(false)
    box.checked = true
    box.dispatchEvent(new Event('change', { bubbles: true }))
    flushSync()
    button(target, 'Uložiť')!.click()
    await settle()
    expect(calls.find(c => c.method === 'PUT')!.body).toEqual({ lead: { model: 'opus', effort: 'high', mode: 'default' } })
  } finally { await cleanup() }
})

it('should keep allow_bypass when the model of Vedenie changes', async () => {
  const res = response()
  res.global = { lead: { ...cell('opus', 'high'), mode: 'default', allow_bypass: false } }
  const calls = stubFetch(res)
  const { target, cleanup } = await render()
  try {
    choose(cellEl(target, 'lead').querySelector<HTMLSelectElement>('.model')!, 'sonnet')
    button(target, 'Uložiť')!.click()
    await settle()
    expect(calls.find(c => c.method === 'PUT')!.body).toEqual({
      lead: { model: 'sonnet', effort: 'high', mode: 'default', allow_bypass: false },
    })
  } finally { await cleanup() }
})
