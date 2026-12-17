// @vitest-environment jsdom
import { it, expect, vi } from 'vitest'
import { flushSync, mount, unmount } from 'svelte'
import ModeMenu from './ModeMenu.svelte'
import type { SessionInfo, TerminalInfo } from '$lib/terminals'

function lead(session: Partial<SessionInfo> | null = null): TerminalInfo {
  return {
    id: 'lead-1', kind: 'lead', label: 'Vedenie', permission_mode: 'default', created_at: '2026-12-17T10:00:00Z',
    session: session && {
      session_id: 's1', terminal_id: 'lead-1', state: 'working', waiting_type: '', message: '', error: '',
      permission_mode: 'default', started_at: '2026-12-17T10:00:00Z', updated_at: '2026-12-17T10:00:00Z', ...session,
    },
  }
}

function render(terminal: TerminalInfo, props: Record<string, unknown> = {}) {
  const target = document.createElement('div')
  document.body.appendChild(target)
  const onSwitch = vi.fn()
  const app = mount(ModeMenu, { target, props: { terminal, pending: null, mismatch: null, onSwitch, ...props } })
  flushSync()
  return { target, app, onSwitch }
}

function badge(target: HTMLElement): HTMLButtonElement {
  return target.querySelector('button.mode-badge') as HTMLButtonElement
}

it('should call onSwitch with plan when plán is chosen', async () => {
  const { target, app, onSwitch } = render(lead())
  try {
    badge(target).click()
    await vi.waitFor(() => expect(target.querySelector('fieldset')).not.toBeNull())
    const row = [...target.querySelectorAll('label')].find((l) => l.textContent?.includes('plán'))!
    ;(row.querySelector('input') as HTMLInputElement).click()
    expect(onSwitch).toHaveBeenCalledWith('plan')
    await vi.waitFor(() => expect(target.querySelector('fieldset')).toBeNull())
  } finally {
    await unmount(app)
  }
})

it('should not open while the session waits on a permission prompt', async () => {
  const { target, app } = render(lead({ state: 'waiting', waiting_type: 'permission_prompt' }))
  try {
    expect(badge(target).disabled).toBe(true)
    badge(target).click()
    await Promise.resolve()
    expect(target.querySelector('fieldset')).toBeNull()
  } finally {
    await unmount(app)
  }
})

it('should show the pending target and the mismatch hint on the badge', async () => {
  const pending = render(lead(), { pending: { expected: 'plan', from: 'default' } })
  try {
    expect(badge(pending.target).textContent).toContain('→ plán…')
  } finally {
    await unmount(pending.app)
  }
  const mismatch = render(lead(), { mismatch: { expected: 'plan', actual: 'auto' } })
  try {
    expect(badge(mismatch.target).title).toBe('Režim nesedí: čakal sa plán, relácia hlási auto.')
  } finally {
    await unmount(mismatch.app)
  }
})
