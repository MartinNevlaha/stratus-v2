// @vitest-environment jsdom
import { it, expect, vi } from 'vitest'
import { mount, unmount } from 'svelte'
import VoicePanel from './VoicePanel.svelte'
import type { VoiceEntry } from '$lib/voice/controller.svelte'

const HELD = 'Podržané, kým je otvorená žiadosť o povolenie'

function render(entries: VoiceEntry[], error: string | null, onDrop = vi.fn()) {
  const target = document.createElement('div')
  document.body.appendChild(target)
  const app = mount(VoicePanel, { target, props: { entries, error, onDrop } })
  return { target, app, onDrop }
}

it('should list the sentences with their states', async () => {
  const { target, app } = render(
    [
      { id: 1, text: 'Ahoj, ako to ide?', state: 'Odoslané', held: false },
      { id: 2, text: 'Nie.', state: 'Odpoveď na otázku: „Nie“', held: false },
      { id: 3, text: 'Pridaj aj test.', state: HELD, held: true },
    ],
    null,
  )
  try {
    const rows = [...target.querySelectorAll('.entry')].map((r) => [
      r.querySelector('.text')?.textContent,
      r.querySelector('.state')?.textContent,
    ])
    expect(rows).toEqual([
      ['Ahoj, ako to ide?', 'Odoslané'],
      ['Nie.', 'Odpoveď na otázku: „Nie“'],
      ['Pridaj aj test.', HELD],
    ])
    expect(target.querySelector('[role="alert"]')).toBeNull()
  } finally {
    await unmount(app)
  }
})

it('should offer Zahodiť only on a held sentence and drop that one', async () => {
  const { target, app, onDrop } = render(
    [
      { id: 1, text: 'Ahoj.', state: 'Odoslané', held: false },
      { id: 7, text: 'Pridaj aj test.', state: HELD, held: true },
    ],
    null,
  )
  try {
    const buttons = [...target.querySelectorAll('button')].filter((b) => b.textContent?.trim() === 'Zahodiť')
    expect(buttons).toHaveLength(1)
    buttons[0].click()
    expect(onDrop).toHaveBeenCalledWith(7)
  } finally {
    await unmount(app)
  }
})

it('should show the error of voice mode', async () => {
  const { target, app } = render([], 'Prepis zlyhal.')
  try {
    expect(target.querySelector('[role="alert"]')?.textContent).toBe('Prepis zlyhal.')
  } finally {
    await unmount(app)
  }
})
