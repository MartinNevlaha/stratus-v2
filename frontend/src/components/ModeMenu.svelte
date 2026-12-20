<script lang="ts">
  import {
    MODE_LABELS,
    currentMode,
    modeLabel,
    modeSwitchLocked,
    type PendingMode,
    type PermissionMode,
    type TerminalInfo,
  } from '$lib/terminals'

  let {
    terminal,
    pending,
    mismatch,
    onSwitch,
    onOpen,
  }: {
    terminal: TerminalInfo
    pending: PendingMode | null
    mismatch: { expected: string; actual: string } | null
    onSwitch: (target: PermissionMode) => void
    // Called when the menu opens, so the parent can drop a stale mismatch.
    onOpen?: () => void
  } = $props()

  const OPTIONS: { mode: PermissionMode; description: string }[] = [
    { mode: 'default', description: 'Pred prvým použitím nástroja sa opýta.' },
    { mode: 'acceptEdits', description: 'Súbory upravuje bez pýtania, na príkazy sa pýta.' },
    { mode: 'plan', description: 'Len číta a navrhuje, nič nemení.' },
    { mode: 'auto', description: 'O povoleniach rozhoduje automatická kontrola.' },
    { mode: 'bypassPermissions', description: 'Nepýta sa vôbec (--dangerously-skip-permissions).' },
  ]

  // A terminal launched without the bypass switch cannot reach that mode with Shift+Tab.
  const options = $derived(terminal.no_bypass ? OPTIONS.filter((o) => o.mode !== 'bypassPermissions') : OPTIONS)

  let open = $state(false)
  let badgeEl: HTMLButtonElement | undefined = $state()
  let menuEl: HTMLFieldSetElement | undefined = $state()
  // The tab strip scrolls and clips, so the menu is fixed to the viewport at the badge.
  let pos = $state({ top: 0, left: 0 })

  const mode = $derived(currentMode(terminal))
  const locked = $derived(modeSwitchLocked(terminal.session))
  const title = $derived(
    locked
      ? 'Keď je otvorená otázka alebo žiadosť o povolenie, štítok je zamknutý a menu sa neotvorí.'
      : pending
        ? 'Čaká sa na potvrdenie z hooku. Príde s ďalšou udalosťou relácie.'
        : mismatch
          ? `Režim nesedí: čakal sa ${modeLabel(mismatch.expected)}, relácia hlási ${modeLabel(mismatch.actual)}.`
          : `Režim: ${modeLabel(mode)}`,
  )

  // A prompt opening while the menu is up locks the badge; the menu goes with it.
  $effect(() => {
    if (locked) open = false
  })

  function toggle() {
    if (locked) return
    open = !open
    if (!open) return
    onOpen?.()
    const r = badgeEl?.getBoundingClientRect()
    if (r) pos = { top: r.bottom + 4, left: r.left }
  }

  function choose(target: PermissionMode) {
    open = false
    onSwitch(target)
  }

  function onWindowClick(e: MouseEvent) {
    if (!open) return
    const target = e.target as Node
    if (menuEl?.contains(target) || badgeEl?.contains(target)) return
    open = false
  }

  function onWindowKey(e: KeyboardEvent) {
    if (e.key === 'Escape') open = false
  }
</script>

<svelte:window onclick={onWindowClick} onkeydown={onWindowKey} />

<button
  class="mode-badge"
  class:bypass={mode === 'bypassPermissions'}
  class:mismatch={mismatch !== null && !pending}
  bind:this={badgeEl}
  aria-haspopup="true"
  aria-expanded={open}
  disabled={locked}
  {title}
  onclick={toggle}
>
  {#if locked}
    <svg width="10" height="10" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5" aria-hidden="true"><rect x="5" y="11" width="14" height="10" rx="2"/><path d="M8 11V7a4 4 0 0 1 8 0v4"/></svg>
  {/if}{pending ? `→ ${modeLabel(pending.expected)}…` : modeLabel(mode)}
</button>

{#if open}
  <fieldset class="menu" bind:this={menuEl} style:top="{pos.top}px" style:left="{pos.left}px">
    <legend class="visually-hidden">Režim relácie</legend>
    <div class="heading">Režim relácie</div>
    <div class="terminal-label">{terminal.label}</div>
    {#each options as o (o.mode)}
      <!-- Buttons, not radios: arrow keys must never commit a mode, only an explicit click or Enter does. -->
      <button
        type="button"
        class="row"
        class:bypass={o.mode === 'bypassPermissions'}
        aria-pressed={o.mode === mode}
        onclick={() => choose(o.mode)}
      >
        <span class="mark" aria-hidden="true">{o.mode === mode ? '●' : '○'}</span>
        <span class="text">
          <span class="name">{MODE_LABELS[o.mode]}</span>
          <span class="desc">{o.description}</span>
        </span>
      </button>
    {/each}
    <div class="footer">
      Prepne sa len tvojím kliknutím a len vtedy, keď v relácii nie je otvorená otázka ani žiadosť o povolenie. Stratus pošle do terminálu Shift+Tab a nový režim potvrdí ďalšia udalosť hooku.
    </div>
  </fieldset>
{/if}

<style>
  .mode-badge {
    display: inline-flex;
    align-items: center;
    gap: 3px;
    padding: 0 5px;
    border: 1px solid #30363d;
    border-radius: 9px;
    background: transparent;
    color: #c9d1d9;
    font: inherit;
    font-size: 11px;
    line-height: 14px;
    cursor: pointer;
  }

  .mode-badge:disabled { cursor: not-allowed; }
  .mode-badge.bypass { border-color: #b62324; background: #b62324; color: #ffffff; font-weight: 600; }
  .mode-badge.mismatch { border-color: #d29922; }

  .menu {
    position: fixed;
    z-index: 30;
    width: 340px;
    margin: 0;
    padding: 8px;
    border: 1px solid #30363d;
    border-radius: 8px;
    background: #161b22;
    box-shadow: 0 8px 24px rgba(1, 4, 9, 0.6);
    color: #c9d1d9;
    font-size: 13px;
  }

  .visually-hidden {
    position: absolute;
    width: 1px;
    height: 1px;
    overflow: hidden;
    clip: rect(0 0 0 0);
  }

  .heading { padding: 2px 4px 0; color: #e6edf3; font-weight: 600; }
  .terminal-label { padding: 0 4px 6px; color: #8b949e; font-size: 12px; }

  .row {
    width: 100%;
    border: 0;
    background: transparent;
    color: inherit;
    font: inherit;
    text-align: left;
    display: flex;
    align-items: flex-start;
    gap: 8px;
    padding: 5px 4px;
    border-radius: 6px;
    cursor: pointer;
  }

  .row:hover { background: #21262d; }
  .mark { flex: none; width: 13px; margin-top: 1px; color: #8b949e; font-size: 12px; line-height: 18px; }
  .row[aria-pressed='true'] .mark { color: #58a6ff; }
  .text { display: flex; flex-direction: column; }
  .name { color: #e6edf3; }
  .row.bypass .name { color: #ff7b72; font-weight: 600; }
  .desc { color: #8b949e; font-size: 12px; }

  .footer { margin-top: 6px; padding: 6px 4px 0; border-top: 1px solid #30363d; color: #8b949e; font-size: 11px; }
</style>
