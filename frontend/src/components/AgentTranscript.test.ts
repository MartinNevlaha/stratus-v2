// @vitest-environment jsdom
import { it, expect, vi } from 'vitest'
import { mount, unmount } from 'svelte'
import AgentTranscript from './AgentTranscript.svelte'
it('should render Usage unavailable when the transcript has no usage', async () => {
  vi.stubGlobal('fetch', async () => Response.json({ steps: [], usage: null }))
  const target = document.createElement('div')
  document.body.append(target)
  const app = mount(AgentTranscript, { target, props: { workflowId: 'spec-a', agentId: 'a1', live: false } })
  try {
    await vi.waitFor(() => expect(target.textContent).toContain('Usage unavailable'))
  } finally {
    await unmount(app)
    target.remove()
    vi.unstubAllGlobals()
  }
})
