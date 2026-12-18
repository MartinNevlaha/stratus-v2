// @vitest-environment jsdom
import { it, expect, vi, afterEach } from 'vitest'
import { mount, unmount } from 'svelte'
import SuperpowersCard from './SuperpowersCard.svelte'
import { wsClient } from '$lib/ws'
import type { SuperpowersStatus } from '$lib/types'

const { getSuperpowers, updateSuperpowers } = vi.hoisted(() => ({
  getSuperpowers: vi.fn(),
  updateSuperpowers: vi.fn(),
}))
vi.mock('$lib/api', () => ({ getSuperpowers, updateSuperpowers }))

const install = {
  scope: 'user', version: '7.0.2', marketplace: 'claude-plugins-official', project_path: '',
  git_commit_sha: '22f0b46', marketplace_offers: '', marketplace_behind: false, enabled: true,
}
const status = (over: Partial<SuperpowersStatus> = {}): SuperpowersStatus => ({
  installed: [install],
  latest: '7.1.0', latest_url: 'https://github.com/obra/superpowers/releases/tag/v7.1.0',
  verified: ['7.0.2', '7.1.0'], marketplaces: {}, update_available: true, updating: false, enabled_here: true,
  ...over,
})

const emit = (m: { type: string; payload?: unknown }) =>
  (wsClient as unknown as { emit(m: { type: string; payload?: unknown }): void }).emit(m)

async function render() {
  const target = document.createElement('div')
  document.body.appendChild(target)
  const app = mount(SuperpowersCard, { target })
  return { target, cleanup: async () => { await unmount(app); target.remove() } }
}

afterEach(() => { getSuperpowers.mockReset(); updateSuperpowers.mockReset() })

it('should list the installs with scope, version and marketplace', async () => {
  getSuperpowers.mockResolvedValue(status({
    installed: [install, { ...install, scope: 'project', project_path: '/home/me/app' }],
  }))
  const { target, cleanup } = await render()
  try {
    await vi.waitFor(() => expect(target.textContent).toContain('používateľ'))
    const text = target.textContent ?? ''
    expect(text).toContain('projekt /home/me/app')
    expect(text).toContain('7.0.2')
    expect(text).toContain('claude-plugins-official')
    expect(text).toContain('overené so Stratusom: 7.0.2, 7.1.0')
    const link = target.querySelector('a[href="https://github.com/obra/superpowers/releases/tag/v7.1.0"]')
    expect(link?.textContent).toContain('7.1.0')
    expect(text).not.toContain('Stratus túto verziu Superpowers nepozná')
  } finally { await cleanup() }
})

it('should warn when the installed version is not verified', async () => {
  getSuperpowers.mockResolvedValue(status({ installed: [{ ...install, version: '6.9.0' }], update_available: true }))
  const { target, cleanup } = await render()
  try {
    await vi.waitFor(() =>
      expect(target.textContent).toContain('Stratus túto verziu Superpowers nepozná; čítanie plánov a záznamov môže zlyhať.'))
  } finally { await cleanup() }
})

it('should name the marketplace that has the latest version', async () => {
  getSuperpowers.mockResolvedValue(status({
    installed: [{ ...install, marketplace_behind: true, marketplace_offers: 'commit 22f0b46' }],
  }))
  const { target, cleanup } = await render()
  try {
    await vi.waitFor(() => expect(target.textContent).toContain('Marketplace claude-plugins-official zatiaľ ponúka commit 22f0b46.'))
    const note = target.querySelector('.note')
    expect(note?.textContent).toContain('Verziu 7.1.0 má marketplace obra/superpowers-marketplace:')
    expect([...(note?.querySelectorAll('code') ?? [])].map((c) => c.textContent)).toEqual([
      'claude plugin marketplace add obra/superpowers-marketplace',
      'claude plugin install superpowers@superpowers-marketplace',
      'claude plugin uninstall superpowers@claude-plugins-official',
    ])
    expect(note?.textContent?.trim().endsWith('.')).toBe(true)
  } finally { await cleanup() }
})

it('should give no install or uninstall command when superpowers-marketplace itself is behind', async () => {
  getSuperpowers.mockResolvedValue(status({
    installed: [{ ...install, marketplace: 'superpowers-marketplace', marketplace_behind: true, marketplace_offers: '7.0.2' }],
  }))
  const { target, cleanup } = await render()
  try {
    await vi.waitFor(() => expect(target.textContent).toContain('Marketplace superpowers-marketplace zatiaľ ponúka 7.0.2.'))
    const note = target.querySelector('.note')
    expect(note?.querySelectorAll('code').length).toBe(0)
    expect(note?.textContent).not.toContain('claude plugin')
  } finally { await cleanup() }
})

it('should give the uninstall the install scope when the old install is in a project', async () => {
  getSuperpowers.mockResolvedValue(status({
    installed: [{
      ...install, scope: 'project', project_path: '/home/me/app', marketplace_behind: true, marketplace_offers: 'commit 22f0b46',
    }],
  }))
  const { target, cleanup } = await render()
  try {
    await vi.waitFor(() => expect(target.querySelector('.note')).not.toBeNull())
    const codes = [...target.querySelectorAll('.note code')].map((c) => c.textContent)
    expect(codes).toContain('claude plugin uninstall --scope project superpowers@claude-plugins-official')
  } finally { await cleanup() }
})

it('should start the update when the user clicks Aktualizovať', async () => {
  getSuperpowers.mockResolvedValue(status())
  updateSuperpowers.mockResolvedValue({ accepted: true })
  const { target, cleanup } = await render()
  try {
    await vi.waitFor(() => expect(target.querySelector('button:not(:disabled)')).not.toBeNull())
    const button = [...target.querySelectorAll('button')].find((b) => b.textContent?.includes('Aktualizovať'))!
    button.click()
    await vi.waitFor(() => expect(updateSuperpowers).toHaveBeenCalledTimes(1))

    emit({ type: 'superpowers_update', payload: { msg: 'Updated superpowers' } })
    await vi.waitFor(() => expect(target.querySelector('.log')?.textContent).toContain('Updated superpowers'))
    expect(target.textContent).not.toContain('Reštartuj relácie Claude')

    emit({ type: 'superpowers_update', payload: { done: true } })
    await vi.waitFor(() => expect(target.textContent).toContain('Reštartuj relácie Claude, aby načítali novú verziu.'))
  } finally { await cleanup() }
})

it('should show the error when the update ends with one', async () => {
  getSuperpowers.mockResolvedValue(status())
  updateSuperpowers.mockResolvedValue({ accepted: true })
  const { target, cleanup } = await render()
  try {
    await vi.waitFor(() => expect(target.querySelector('button:not(:disabled)')).not.toBeNull())
    ;[...target.querySelectorAll('button')].find((b) => b.textContent?.includes('Aktualizovať'))!.click()
    await vi.waitFor(() => expect(updateSuperpowers).toHaveBeenCalled())
    emit({ type: 'superpowers_update', payload: { done: true, error: 'claude: exit status 1' } })
    await vi.waitFor(() => expect(target.querySelector('.error')?.textContent).toContain('exit status 1'))
    expect(target.textContent).not.toContain('Reštartuj relácie Claude')
  } finally { await cleanup() }
})

it('should enable the button again when a reload says no update is running, even without a done event', async () => {
  getSuperpowers.mockResolvedValueOnce(status({ updating: true }))
  getSuperpowers.mockResolvedValue(status({ updating: false }))
  const { target, cleanup } = await render()
  try {
    await vi.waitFor(() => expect(target.textContent).toContain('Aktualizujem…'))
    expect(target.querySelector('button')?.disabled).toBe(true)

    emit({ type: 'connected' })
    await vi.waitFor(() => expect(target.querySelector('button')?.textContent).toContain('Aktualizovať'))
    expect(target.querySelector('button')?.disabled).toBe(false)
  } finally { await cleanup() }
})

it('should ignore a load that started before the update when it answers late', async () => {
  let release!: (s: SuperpowersStatus) => void
  getSuperpowers.mockResolvedValueOnce(status())
  getSuperpowers.mockReturnValueOnce(new Promise<SuperpowersStatus>((r) => { release = r }))
  updateSuperpowers.mockResolvedValue({ accepted: true })
  const { target, cleanup } = await render()
  try {
    await vi.waitFor(() => expect(target.querySelector('button:not(:disabled)')).not.toBeNull())
    emit({ type: 'connected' }) // a load is now in flight
    const button = [...target.querySelectorAll('button')].find((b) => b.textContent?.includes('Aktualizovať'))!
    button.click()
    await vi.waitFor(() => expect(updateSuperpowers).toHaveBeenCalled())
    release(status({ updating: false })) // answers late, from before the update started
    await new Promise((r) => setTimeout(r, 20))
    expect(target.querySelector('button')?.textContent).toContain('Aktualizujem…')
  } finally { await cleanup() }
})

it('should label a local install with its project path', async () => {
  getSuperpowers.mockResolvedValue(status({ installed: [{ ...install, scope: 'local', project_path: '/home/me/app' }] }))
  const { target, cleanup } = await render()
  try {
    await vi.waitFor(() => expect(target.textContent).toContain('lokálne /home/me/app'))
  } finally { await cleanup() }
})

it('should mark a disabled install and tell how to enable Superpowers for flows', async () => {
  getSuperpowers.mockResolvedValue(status({ installed: [{ ...install, enabled: false }], enabled_here: false }))
  const { target, cleanup } = await render()
  try {
    await vi.waitFor(() => expect(target.textContent).toContain('používateľ · vypnutý'))
    const note = [...target.querySelectorAll('.note')].find((n) => n.textContent?.includes('flow ich nemôže použiť'))
    expect(note?.textContent).toContain('V tomto projekte sú Superpowers vypnuté, flow ich nemôže použiť.')
    expect([...(note?.querySelectorAll('code') ?? [])].map((c) => c.textContent)).toEqual([
      'claude plugin enable superpowers@claude-plugins-official --scope user',
    ])
    expect(note?.textContent).toContain('Platí pre nové relácie.')
  } finally { await cleanup() }
})

it('should tell how to install Superpowers when only another project has them', async () => {
  getSuperpowers.mockResolvedValue(status({
    installed: [{ ...install, scope: 'project', project_path: '/home/me/app' }], enabled_here: false,
  }))
  const { target, cleanup } = await render()
  try {
    await vi.waitFor(() => expect(target.textContent).toContain('flow ich nemôže použiť'))
    const note = [...target.querySelectorAll('.note')].find((n) => n.textContent?.includes('flow ich nemôže použiť'))
    expect([...(note?.querySelectorAll('code') ?? [])].map((c) => c.textContent)).toEqual([
      'claude plugin marketplace add obra/superpowers-marketplace',
      'claude plugin install superpowers@superpowers-marketplace',
    ])
  } finally { await cleanup() }
})

it('should not warn when Superpowers is enabled in this project', async () => {
  getSuperpowers.mockResolvedValue(status())
  const { target, cleanup } = await render()
  try {
    await vi.waitFor(() => expect(target.textContent).toContain('používateľ'))
    expect(target.textContent).not.toContain('vypnutý')
    expect(target.textContent).not.toContain('flow ich nemôže použiť')
  } finally { await cleanup() }
})

it('should name the project settings when they turn on Superpowers off', async () => {
  getSuperpowers.mockResolvedValue(status({ installed: [install], enabled_here: false }))
  const { target, cleanup } = await render()
  try {
    await vi.waitFor(() => expect(target.textContent).toContain('flow ich nemôže použiť'))
    const note = [...target.querySelectorAll('.note')].find((n) => n.textContent?.includes('flow ich nemôže použiť'))
    expect(note?.textContent).toContain('Vypína ich enabledPlugins v .claude/settings.json alebo .claude/settings.local.json tohto projektu.')
    expect(note?.querySelectorAll('code').length).toBe(0)
  } finally { await cleanup() }
})
