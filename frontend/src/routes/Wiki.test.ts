// @vitest-environment jsdom
import { it, expect, vi, afterEach } from 'vitest'
import { mount, unmount, flushSync } from 'svelte'
import Wiki from './Wiki.svelte'

async function settle() { for (let i = 0; i < 30; i++) await Promise.resolve(); flushSync() }

afterEach(() => { vi.unstubAllGlobals(); vi.restoreAllMocks() })

async function renderWithVault(vaultPath: string) {
  vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL) => {
    const path = new URL(String(input), 'http://localhost').pathname
    if (path === '/api/wiki/pages') return new Response(JSON.stringify({ pages: [], count: 0 }))
    if (path === '/api/wiki/vault/status') {
      return new Response(JSON.stringify({ vault_path: vaultPath, file_count: 3, last_sync: null, errors: [] }))
    }
    return new Response(JSON.stringify({ error: 'not stubbed' }), { status: 500 })
  }))
  vi.spyOn(console, 'error').mockImplementation(() => {})
  const target = document.createElement('div')
  document.body.appendChild(target)
  const app = mount(Wiki, { target })
  await settle()
  return { target, cleanup: async () => { await unmount(app); target.remove() } }
}

it('should offer no vault sync when no vault path is configured', async () => {
  const { target, cleanup } = await renderWithVault('')
  try {
    expect(target.textContent).toContain('Onboard Project')
    expect(target.textContent).not.toContain('Sync Vault')
    expect(target.textContent).not.toContain('vault files')
  } finally { await cleanup() }
})

it('should offer the vault sync when a vault path is configured', async () => {
  const { target, cleanup } = await renderWithVault('/home/me/vault')
  try {
    expect(target.textContent).toContain('Sync Vault')
    expect(target.textContent).toContain('3 vault files')
  } finally { await cleanup() }
})
