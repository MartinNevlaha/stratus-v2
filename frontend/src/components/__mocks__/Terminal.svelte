<script lang="ts">
  type Globals = { __sentKeys?: string[]; __visibleLines?: string[]; __keysAccepted?: boolean; __replaying?: boolean }
  const g = globalThis as Globals

  let { id }: { id: string; active: boolean; onGone: () => void } = $props()

  // Test hooks: sent keys are recorded; __keysAccepted = false simulates a terminal taken by another window.
  export function sendKeys(data: string): boolean {
    if (g.__keysAccepted === false) return false
    ;(g.__sentKeys ??= []).push(data)
    return true
  }
  export function canSend(): boolean {
    return g.__keysAccepted !== false
  }
  export function isReplaying(): boolean {
    return g.__replaying ?? false
  }
  export function visibleLines(): string[] {
    return g.__visibleLines ?? []
  }
</script>

<div data-terminal={id}></div>
