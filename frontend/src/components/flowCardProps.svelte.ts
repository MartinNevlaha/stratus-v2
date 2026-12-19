import type { Flow } from '$lib/types'

// Reactive props for mounting FlowCard in a test: assigning `flow` re-renders the mounted card.
export function reactiveFlowProps(flow: Flow): { flow: Flow } {
  const props = $state({ flow })
  return props
}
