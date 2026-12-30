<script lang="ts">
  import { onMount } from 'svelte'
  import Terminal from './Terminal.svelte'
  import ModeMenu from './ModeMenu.svelte'
  import WaitCard from './WaitCard.svelte'
  import VoicePanel from './VoicePanel.svelte'
  import { appState, setActiveTab } from '$lib/store'
  import { wsClient } from '$lib/ws'
  import { terminalFocus } from '$lib/terminalFocus.svelte'
  import { getRoles } from '$lib/api'
  import { voiceMode, type VoiceTerminal } from '$lib/voice/controller.svelte'
  import {
    listTerminals,
    createTerminal,
    closeTerminal,
    terminalPreflight,
    applySessionState,
    currentMode,
    modeLabel,
    normalizeMode,
    modeSwitchLocked,
    resolvePending,
    shiftTabPresses,
    terminalShowsDialog,
    SHIFT_TAB,
    type PendingMode,
    type PermissionMode,
    type SessionInfo,
    type TerminalInfo,
  } from '$lib/terminals'
  import { contextLabel, contextLevel } from '$lib/meter'

  const SELECTED_KEY = 'stratus-terminal-selected'
  // Order of the launcher chips (not the Shift+Tab cycle).
  const CHIP_MODES: PermissionMode[] = ['default', 'acceptEdits', 'plan', 'auto', 'bypassPermissions']

  let terminals = $state<TerminalInfo[]>([])
  let loaded = $state(false)
  let selected = $state<string | null>(loadSelected())
  let menuOpen = $state(false)
  let menuMode = $state<PermissionMode>('default')
  // Whether the user pressed a mode chip since the menu opened; until then the lead's mode of the roles table is preselected.
  let modePicked = false
  // Whether the lead cell of the roles table allows bypass; the server refuses a launch in that mode otherwise, so the chip is left out.
  let leadAllowsBypass = $state(false)
  const launchModes = $derived(CHIP_MODES.filter((m) => m !== 'bypassPermissions' || leadAllowsBypass))
  let preflight = $state<{ warnings: string[]; next_lead_name: string }>({ warnings: [], next_lead_name: '' })
  let launching = $state(false)
  let error = $state<string | null>(null)
  let preflightError = $state<string | null>(null)
  // Pre-start warnings of the last launch, shown until the next one.
  let launchWarnings = $state<string[]>([])
  // A mode switch the user asked for and the hook has not confirmed yet, per terminal id.
  let pending = $state<Record<string, PendingMode>>({})
  let mismatch = $state<Record<string, { expected: string; actual: string }>>({})
  // Mounted terminals by id: a switch goes to the terminal whose badge was used, not the selected tab.
  const terminalRefs: Record<string, VoiceTerminal | undefined> = {}
  let selectedWaits = $derived((appState.dashboard?.waits ?? []).filter((w) => w.terminal_id === selected))
  let menuEl: HTMLDivElement | undefined = $state()
  let plusEl: HTMLButtonElement | undefined = $state()

  function loadSelected(): string | null {
    try {
      return sessionStorage.getItem(SELECTED_KEY)
    } catch {
      return null
    }
  }

  function select(id: string) {
    selected = id
    try {
      sessionStorage.setItem(SELECTED_KEY, id)
    } catch {
      // not persisted; the selection just resets on reload
    }
  }

  async function refresh() {
    try {
      terminals = await listTerminals()
    } catch (e) {
      error = e instanceof Error ? e.message : 'Zoznam terminálov sa nepodarilo načítať'
    } finally {
      loaded = true
    }
  }

  // The selected tab disappears (closed, exited, taken over): fall back to the first one.
  $effect(() => {
    if (!loaded) return
    if (selected && terminals.some((t) => t.id === selected)) return
    selected = terminals[0]?.id ?? null
  })

  // Something asked to show a terminal: select it once listed and bring the pane up.
  $effect(() => {
    const id = terminalFocus.id
    if (!id || !terminals.some((t) => t.id === id)) return
    select(id)
    setActiveTab('overview')
    terminalFocus.id = null
  })

  onMount(() => {
    refresh()
    const offs = [
      wsClient.on('terminals_changed', () => refresh()),
      wsClient.on('connected', () => refresh()),
      wsClient.on('session_state', (msg) => {
        const s = msg.payload as SessionInfo
        terminals = applySessionState(terminals, s)
        confirmMode(s)
      }),
    ]
    return () => {
      offs.forEach((off) => off())
      // The microphone is not left on for terminals that are no longer shown.
      void voiceMode.stop()
    }
  })

  // Voice mode is on for at most one terminal; turning it on selects the tab, whose panel shows its sentences.
  function toggleVoice(t: TerminalInfo) {
    if (voiceMode.active === t.id) {
      void voiceMode.stop()
      return
    }
    select(t.id)
    void voiceMode.start(t.id, () => terminalRefs[t.id])
  }

  function dropEntry<T>(record: Record<string, T>, id: string): Record<string, T> {
    const { [id]: _gone, ...rest } = record
    return rest
  }

  // The hook's next event settles a requested switch.
  function confirmMode(s: SessionInfo) {
    const p = pending[s.terminal_id]
    if (!p) return
    if (s.state === 'ended') {
      pending = dropEntry(pending, s.terminal_id)
      return
    }
    if (!s.permission_mode) return
    const outcome = resolvePending(p, s.permission_mode)
    if (outcome === 'pending') return
    pending = dropEntry(pending, s.terminal_id)
    if (outcome === 'mismatch') {
      mismatch = { ...mismatch, [s.terminal_id]: { expected: p.expected, actual: normalizeMode(s.permission_mode) } }
    }
  }

  function switchMode(t: TerminalInfo, target: PermissionMode) {
    const ref = terminalRefs[t.id]
    if (!ref) return
    error = null
    // The screen is read below, so it has to be current: a replay still being parsed shows blank rows.
    if (ref.isReplaying()) {
      error = 'Terminál sa ešte načítava. Skús to o chvíľu.'
      return
    }
    // The hook state alone can miss an open dialog, so the screen is read as well.
    if (modeSwitchLocked(t.session) || terminalShowsDialog(ref.visibleLines())) {
      error = 'V termináli je otvorená otázka alebo žiadosť o povolenie. Odpovedz na ňu a potom prepni režim.'
      return
    }
    // Keys already sent and not yet confirmed count as the mode the terminal is in.
    const from = pending[t.id]?.expected ?? currentMode(t)
    const presses = shiftTabPresses(from, target, t.no_bypass === true)
    if (presses === null) {
      error = 'Tento režim sa nedá prepnúť klávesou.'
      return
    }
    if (presses === 0) return
    if (!ref.sendKeys(SHIFT_TAB.repeat(presses))) {
      error = 'Tento terminál je otvorený v inom okne.'
      return
    }
    pending = { ...pending, [t.id]: { expected: target, from: pending[t.id]?.from ?? from } }
  }

  async function preselectLeadMode() {
    try {
      const lead = (await getRoles()).table?.lead
      leadAllowsBypass = lead?.allow_bypass !== false
      const known = launchModes.find((m) => m === lead?.mode)
      if (known && !modePicked) menuMode = known
    } catch (e) {
      console.error('roles load failed:', e)
    }
  }

  async function toggleMenu() {
    menuOpen = !menuOpen
    if (!menuOpen) return
    menuMode = 'default'
    modePicked = false
    leadAllowsBypass = false
    preselectLeadMode()
    error = null
    preflightError = null
    preflight = { warnings: [], next_lead_name: '' }
    try {
      preflight = await terminalPreflight()
    } catch (e) {
      console.error('terminal preflight failed:', e)
      preflightError = e instanceof Error ? e.message : 'neznáma chyba'
    }
  }

  function onWindowClick(e: MouseEvent) {
    if (!menuOpen) return
    const target = e.target as Node
    if (menuEl?.contains(target) || plusEl?.contains(target)) return
    menuOpen = false
  }

  function onWindowKey(e: KeyboardEvent) {
    if (e.key === 'Escape') menuOpen = false
  }

  async function launch(kind: 'lead' | 'shell' | 'opencode', mode?: PermissionMode) {
    if (launching) return
    launching = true
    error = null
    launchWarnings = []
    try {
      const created = await createTerminal(kind, mode)
      launchWarnings = created.warnings ?? []
      menuOpen = false
      await refresh()
      select(created.id)
    } catch (e) {
      error = `Terminál sa nepodarilo spustiť: ${e instanceof Error ? e.message : 'neznáma chyba'}`
    } finally {
      launching = false
    }
  }

  async function close(t: TerminalInfo) {
    if (!confirm('Zavrieť terminál? Proces v ňom skončí.')) return
    try {
      await closeTerminal(t.id)
    } catch (e) {
      error = e instanceof Error ? e.message : 'Terminál sa nepodarilo zavrieť'
    }
    await refresh()
  }

  const DOT: Record<string, { color: string; title: string }> = {
    waiting: { color: '#d29922', title: 'Čaká na teba' },
    failed: { color: '#f85149', title: 'Relácia skončila chybou' },
    working: { color: '#3fb950', title: 'Pracuje' },
  }
</script>

<svelte:window onclick={onWindowClick} onkeydown={onWindowKey} />

<div class="tabs-root">
  <div class="tab-bar">
    <div class="tabs-scroll" role="tablist" aria-label="Terminály">
    {#each terminals as t (t.id)}
      {@const dot = t.session ? DOT[t.session.state] : undefined}
      <div class="tab" class:selected={t.id === selected}>
        <button
          class="tab-main"
          role="tab"
          aria-selected={t.id === selected}
          onclick={() => select(t.id)}
        >
          <span class="label" class:lead={t.kind === 'lead'}>{t.label}</span>
          {#if t.session && contextLabel(t.session.context_tokens, t.session.context_size)}
            <span class="ctx" class:ctx-warn={contextLevel(t.session.context_tokens) === 'warn'} title="Kontext relácie">
              {contextLabel(t.session.context_tokens, t.session.context_size)}
            </span>
          {/if}
        </button>
        <!-- The badge is a button of its own, so it sits beside the tab button, not inside it. -->
        {#if t.kind === 'lead' || t.kind === 'coordinator'}
          <ModeMenu
            terminal={t}
            pending={pending[t.id] ?? null}
            mismatch={mismatch[t.id] ?? null}
            onSwitch={(target) => switchMode(t, target)}
            onOpen={() => {
              // The switch runs on the selected tab: only that terminal is fitted to its pane.
              select(t.id)
              mismatch = dropEntry(mismatch, t.id)
            }}
          />
          <svg class="status" width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" role="img" aria-label="Remote Control"><rect x="7" y="2" width="10" height="20" rx="2"/><path d="M11 18h2"/></svg>
          <button
            class="voice status"
            title="Hlasový režim"
            aria-label="Hlasový režim"
            aria-pressed={voiceMode.active === t.id}
            onclick={() => toggleVoice(t)}
          >
            <svg width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" aria-hidden="true"><path d="M12 2a3 3 0 0 0-3 3v7a3 3 0 0 0 6 0V5a3 3 0 0 0-3-3z"/><path d="M19 10v2a7 7 0 0 1-14 0v-2M12 19v3"/></svg>
          </button>
        {/if}
        {#if dot}
          <span class="dot status" style:background={dot.color} title={dot.title}></span>
        {/if}
        <button class="close" aria-label="Zavrieť terminál" onclick={() => close(t)}>×</button>
      </div>
    {/each}
    </div>
    <button class="plus" bind:this={plusEl} aria-label="Nová záložka" aria-expanded={menuOpen} onclick={toggleMenu}>
      <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" aria-hidden="true"><path d="M12 5v14M5 12h14"/></svg>
    </button>

    {#if menuOpen}
      <div class="menu" bind:this={menuEl}>
        <div class="menu-heading">Nová záložka</div>
        <div class="menu-block">
          <div class="menu-title">Vedenie</div>
          <div class="menu-line">claude · fable · high</div>
          {#if preflight.next_lead_name}
            <div class="menu-line">Remote Control „{preflight.next_lead_name}“</div>
          {/if}
          <div class="menu-label" id="mode-label">Režim</div>
          <div class="chips" role="group" aria-labelledby="mode-label">
            {#each launchModes as m}
              <button
                class="chip"
                class:bypass={m === 'bypassPermissions'}
                aria-pressed={menuMode === m}
                onclick={() => { menuMode = m; modePicked = true }}
              >{modeLabel(m)}</button>
            {/each}
          </div>
          {#each preflight.warnings as w}
            <div class="warning">{w}</div>
          {/each}
          {#if preflightError}
            <div class="failure">Kontrola pred štartom zlyhala: {preflightError}</div>
          {/if}
          {#if error}
            <div class="failure" role="alert">{error}</div>
          {/if}
          <button class="primary" disabled={launching} onclick={() => launch('lead', menuMode)}>Spustiť Vedenie</button>
        </div>
        <button class="menu-block shell-block" disabled={launching} onclick={() => launch('opencode')}>
          <span class="menu-title">OpenCode</span>
          <span class="menu-line">tvoje modely a nastavenia z OpenCode</span>
        </button>
        <button class="menu-block shell-block" disabled={launching} onclick={() => launch('shell')}>
          <span class="menu-title">Terminál</span>
          <span class="menu-line">obyčajný shell v priečinku projektu</span>
        </button>
      </div>
    {/if}
  </div>

  {#if error && !menuOpen}
    <div class="error" role="alert">{error}</div>
  {/if}

  {#if !voiceMode.active && voiceMode.error}
    <div class="error" role="alert">{voiceMode.error}</div>
  {/if}

  {#if voiceMode.active && voiceMode.active === selected}
    <VoicePanel entries={voiceMode.entries} error={voiceMode.error} onDrop={(id) => voiceMode.drop(id)} />
  {/if}

  {#if launchWarnings.length > 0}
    <div class="launch-warnings">
      {#each launchWarnings as w}
        <div>{w}</div>
      {/each}
    </div>
  {/if}

  {#if selectedWaits.length > 0}
    <div class="waits">
      {#each selectedWaits as w (w.id)}
        <WaitCard wait={w} />
      {/each}
    </div>
  {/if}

  <div class="panes">
    {#each terminals as t (t.id)}
      <div class="pane" style:display={t.id === selected ? 'flex' : 'none'}>
        <Terminal bind:this={terminalRefs[t.id]} id={t.id} active={t.id === selected} onGone={refresh} />
      </div>
    {/each}
    {#if loaded && terminals.length === 0}
      <div class="empty">
        <p>Žiadny terminál.</p>
        <div class="empty-actions">
          <button class="primary" disabled={launching} onclick={() => launch('lead')}>Nové Vedenie</button>
          <button class="secondary" disabled={launching} onclick={() => launch('shell')}>Nový terminál</button>
        </div>
      </div>
    {/if}
  </div>
</div>

<style>
  .tabs-root {
    display: flex;
    flex-direction: column;
    flex: 1;
    min-height: 0;
    min-width: 0;
  }

  /* Not scrollable: the menu is positioned against it and must not be clipped. */
  .tab-bar {
    position: relative;
    display: flex;
    align-items: flex-end;
    padding: 0 8px;
    border-bottom: 1px solid #30363d;
    font-size: 13px;
  }

  /* Only the tabs scroll. The 1px negative margin lets the selected tab's own
     bottom border cover the bar's border line without overflowing the scroller. */
  .tabs-scroll {
    display: flex;
    align-items: flex-end;
    gap: 2px;
    min-width: 0;
    margin-bottom: -1px;
    overflow-x: auto;
    overflow-y: hidden;
    /* A visible scrollbar would push the tabs off the bar's border line. */
    scrollbar-width: none;
  }

  .tab {
    flex: none;
    display: flex;
    align-items: center;
    border: 1px solid transparent;
    border-radius: 6px 6px 0 0;
    color: #8b949e;
  }

  .tab.selected {
    border-color: #30363d #30363d #161b22;
    background: #161b22;
    color: #e6edf3;
  }

  .tab-main {
    display: flex;
    align-items: center;
    gap: 5px;
    padding: 6px 4px 6px 10px;
    border: 0;
    background: transparent;
    color: inherit;
    font: inherit;
    cursor: pointer;
    white-space: nowrap;
  }

  .label { color: #c9d1d9; }
  .label.lead { color: #58a6ff; font-weight: 600; }
  .ctx { margin-left: 6px; font-size: 11px; color: #8b949e; }
  .ctx-warn { color: #d29922; font-weight: 600; }

  .tab > :global(.mode-badge) { margin-left: 5px; }
  .status { margin-left: 5px; flex: none; }

  .dot {
    width: 7px;
    height: 7px;
    border-radius: 50%;
  }

  .close {
    padding: 0 6px;
    border: 0;
    background: transparent;
    color: #8b949e;
    font-size: 15px;
    line-height: 1;
    cursor: pointer;
  }

  .close:hover { color: #f0f6fc; }

  .voice {
    display: flex;
    padding: 0;
    border: 0;
    background: transparent;
    color: #8b949e;
    cursor: pointer;
  }

  .voice:hover { color: #f0f6fc; }
  .voice[aria-pressed='true'] { color: #f85149; }

  .plus {
    flex: none;
    margin: 0 0 4px 4px;
    width: 28px;
    height: 28px;
    padding: 0;
    border: 0;
    border-radius: 6px;
    background: transparent;
    color: #8b949e;
    display: flex;
    align-items: center;
    justify-content: center;
    cursor: pointer;
  }

  .plus:hover { background: #21262d; color: #f0f6fc; }

  .menu {
    position: absolute;
    top: 100%;
    left: 8px;
    z-index: 20;
    width: 300px;
    padding: 8px;
    border: 1px solid #30363d;
    border-radius: 8px;
    background: #161b22;
    box-shadow: 0 8px 24px rgba(1, 4, 9, 0.6);
    color: #c9d1d9;
  }

  .menu-heading {
    padding: 2px 4px 8px;
    color: #8b949e;
    font-size: 12px;
  }

  .menu-block {
    display: flex;
    flex-direction: column;
    gap: 4px;
    padding: 8px;
    border: 1px solid #30363d;
    border-radius: 6px;
    background: #0d1117;
    color: inherit;
    text-align: left;
    font: inherit;
  }

  .shell-block { width: 100%; margin-top: 6px; cursor: pointer; }
  .shell-block:hover:not(:disabled) { border-color: #58a6ff; }

  .menu-title { color: #e6edf3; font-weight: 600; }
  .menu-line { color: #8b949e; font-size: 12px; }
  .menu-label { margin-top: 6px; color: #8b949e; font-size: 12px; }

  .chips { display: flex; flex-wrap: wrap; gap: 4px; }

  .chip {
    padding: 2px 8px;
    border: 1px solid #30363d;
    border-radius: 12px;
    background: transparent;
    color: #c9d1d9;
    font-size: 12px;
    cursor: pointer;
  }

  .chip[aria-pressed='true'] { background: #21262d; border-color: #58a6ff; color: #f0f6fc; }
  .chip.bypass { border-color: #da3633; color: #ff7b72; }
  .chip.bypass[aria-pressed='true'] { background: #21262d; }

  .warning { color: #d29922; font-size: 12px; }
  .failure { color: #f85149; font-size: 12px; }

  .launch-warnings {
    padding: 6px 12px;
    background: #161b22;
    border-bottom: 1px solid #30363d;
    color: #d29922;
    font-size: 12px;
  }

  .primary, .secondary {
    padding: 5px 12px;
    border: 1px solid #30363d;
    border-radius: 6px;
    font-size: 13px;
    cursor: pointer;
  }

  .primary { margin-top: 6px; background: #238636; border-color: #238636; color: #ffffff; font-weight: 600; }
  .secondary { background: #21262d; color: #c9d1d9; }
  .primary:disabled, .secondary:disabled, .shell-block:disabled { opacity: 0.5; cursor: not-allowed; }

  .error {
    padding: 6px 12px;
    background: #161b22;
    border-bottom: 1px solid #30363d;
    color: #f85149;
    font-size: 12px;
  }

  .waits {
    display: flex;
    flex-direction: column;
    gap: 8px;
    padding: 8px 12px;
    border-bottom: 1px solid #30363d;
  }

  .panes {
    display: flex;
    flex-direction: column;
    flex: 1;
    min-height: 0;
  }

  .pane {
    flex: 1;
    min-height: 0;
    flex-direction: column;
  }

  .empty {
    flex: 1;
    display: flex;
    flex-direction: column;
    align-items: center;
    justify-content: center;
    gap: 12px;
    color: #8b949e;
  }

  .empty p { margin: 0; }
  .empty-actions { display: flex; gap: 8px; }
</style>
