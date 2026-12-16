// @vitest-environment jsdom
import { it, expect, vi } from 'vitest'
import { mount, unmount } from 'svelte'
import PhaseTimeline from './PhaseTimeline.svelte'

it('should show the current phase when the workflow type has no phase list', async () => {
  const target = document.createElement('div')
  // A stored workflow of a removed type still reaches the dashboard from the API.
  const app = mount(PhaseTimeline, { target, props: { type: 'e2e' as never, currentPhase: 'generate' } })
  try {
    await vi.waitFor(() => expect(target.querySelectorAll('.step')).toHaveLength(1))
    expect(target.querySelector('.step')?.textContent).toContain('generate')
    expect(target.querySelector('.step')?.classList.contains('current')).toBe(true)
    expect(target.querySelectorAll('.line')).toHaveLength(0)
  } finally {
    await unmount(app)
  }
})

it('should show every phase of the spec flow when the type is spec', async () => {
  const target = document.createElement('div')
  const app = mount(PhaseTimeline, { target, props: { type: 'spec', currentPhase: 'implement' } })
  try {
    await vi.waitFor(() => expect(target.querySelectorAll('.step')).toHaveLength(5))
  } finally {
    await unmount(app)
  }
})
