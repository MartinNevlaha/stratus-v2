<script lang="ts">
  import FlowAgents from './FlowAgents.svelte'
  import { closeFlow, freshContext, getFlowLead, resolveSuggestion, resumeFlow, setFlowReminders, setTaskDifficulty, startCoordinator, startFlowLead } from '$lib/api'
  import { codeOf, messageOf } from '$lib/apiMessage'
  import { DIFFICULTY_LABELS, STEP_LABELS, stepClass, taskProgress } from '$lib/flow'
  import { CONTEXT_WARN_TOKENS } from '$lib/meter'
  import { terminalFocus } from '$lib/terminalFocus.svelte'
  import { listTerminals, type TerminalInfo } from '$lib/terminals'
  import { wsClient } from '$lib/ws'
  import type { Difficulty, Flow, FlowSuggestion, FlowTask } from '$lib/types'

  let { flow, collapsed = false }: { flow: Flow; collapsed?: boolean } = $props()

  let toggled = $state<boolean | null>(null)
  let open = $derived(toggled ?? !collapsed)
  let showHistory = $state(false)
  let closing = $state(false)
  let starting = $state(false)
  let resuming = $state(false)
  let startingLead = $state(false)
  let clearing = $state(false)
  let error = $state('')
  let startWarnings = $state<string[]>([])
  let resolving = $state(false)
  // The suggestion as the server last answered a click; it wins over the flow's own once set; the status only moves forward, so a stale flow cannot bring a resolved suggestion back.
  let resolved = $state<FlowSuggestion | undefined>()
  let suggestion = $derived(resolved ?? flow.suggestion)

  const STATUS_LABELS: Record<string, string> = { running: 'beží', done: 'hotový', abandoned: 'opustený' }
  const OUTCOME_LABELS: Record<string, string> = {
    merged: 'zlúčené', pr: 'PR', discarded: 'zahodené', replaced: 'nahradený', closed: 'ukončený',
  }

  let progress = $derived(taskProgress(flow))
  let badge = $derived(flow.outcome ? (OUTCOME_LABELS[flow.outcome] ?? flow.outcome) : '')

  const DIFFICULTIES = Object.keys(DIFFICULTY_LABELS) as Difficulty[]

  let approved = $derived(!!flow.approval && !flow.approval.stale)
  let editable = $derived(flow.status === 'running' && !approved)
  let waiting = $derived(!!flow.plan_rel && !approved)
  // The live terminals, null until known. The recorded coordinator terminal may have ended while
  // no server watched it (the window before its tab was recorded); the flow's Vedenie may have
  // ended too (the app was closed, a process ran out of memory).
  let liveTerminals = $state<TerminalInfo[] | null>(null)
  let coordinatorTerminal = $derived(flow.status === 'running' ? (flow.coordinator?.terminal_id ?? '') : '')

  let running = $derived(flow.status === 'running')

  $effect(() => {
    // An ended flow's card needs the terminals only to offer clearing the Vedenie tab it left running.
    if (!running && !open) return
    const load = () => {
      listTerminals()
        .then((ts) => { liveTerminals = ts })
        .catch((e: unknown) => { console.warn('[flow-card] list terminals failed', e) }) // the card stays as recorded
    }
    load()
    const offs = [
      wsClient.on('terminals_changed', load),
      wsClient.on('connected', load),
      wsClient.on('session_state', load),
    ]
    return () => offs.forEach((off) => off())
  })

  let coordinatorGone = $derived(!!coordinatorTerminal && liveTerminals !== null && !liveTerminals.some((t) => t.id === coordinatorTerminal))
  let coordinatorShown = $derived(!!flow.coordinator?.label && !coordinatorGone)
  // A flow whose Koordinátor was asked for (it started once, or its start failed) can start it
  // again while none runs (the last start failed, or its terminal is gone). A plan approved
  // without one is carried out by Vedenie: a Koordinátor would carry it out a second time.
  let hadCoordinator = $derived(!!(flow.coordinator?.started_at || flow.coordinator?.error))
  let canStartCoordinator = $derived(
    flow.status === 'running' && approved && hadCoordinator && (!coordinatorShown || !!flow.coordinator?.error),
  )

  // Vedenie runs in a tab whose Claude session is the flow's lead session, or in a tab resumed
  // for this flow whose session has not registered yet.
  let leadRunning = $derived(
    !!liveTerminals?.some(
      (t) => (!!flow.lead_session && t.session?.session_id === flow.lead_session) || (t.kind === 'lead' && t.flow_id === flow.id),
    ),
  )
  // The lead's tab still runs the flow's own session: what the clear acts on, also for an ended flow.
  let leadSessionLive = $derived(
    !!flow.lead_session && !!liveTerminals?.some((t) => t.kind === 'lead' && t.session?.session_id === flow.lead_session),
  )
  let canClear = $derived(running ? approved && leadRunning : leadSessionLive)
  let canResume = $derived(flow.status === 'running' && !!flow.lead_session && liveTerminals !== null && !leadRunning)

  // Claude Code deletes old transcripts, so the lead session may no longer be resumable. The card
  // asks the server once, when it first has no running Vedenie; a resume that answers
  // no_transcript says the same.
  // Both are about one lead session: a new session in the flow's tab (a fresh Vedenie) has its own
  // transcript, so the card asks again when the lead session changes.
  let goneFor = $state('')
  let askedFor = ''
  let transcriptGone = $derived(goneFor !== '' && goneFor === flow.lead_session)
  let canStartLead = $derived(!!flow.plan_rel)
  // The context size the lead session last reported: a large one makes a fresh Vedenie worth offering.
  let lastContext = $state(0)
  let largeContext = $derived(lastContext >= CONTEXT_WARN_TOKENS)
  $effect(() => {
    const session = flow.lead_session
    if (!canResume || askedFor === session) return
    askedFor = session
    getFlowLead(flow.id)
      .then((l) => {
        if (l.transcript === 'missing') goneFor = session
        lastContext = l.context_tokens ?? 0
      })
      .catch((e: unknown) => { console.warn('[flow-card] get lead failed', e) }) // the card keeps offering the resume
  })

  function levelOf(t: FlowTask): Difficulty {
    return t.difficulty || 'normal'
  }

  function isDefault(t: FlowTask): boolean {
    return !t.difficulty || t.difficulty_by === 'default'
  }

  function clock(ts: string): string {
    const d = new Date(ts)
    return `${String(d.getHours()).padStart(2, '0')}:${String(d.getMinutes()).padStart(2, '0')}`
  }

  async function handleDifficulty(t: FlowTask, e: Event & { currentTarget: HTMLSelectElement }) {
    const select = e.currentTarget
    error = ''
    try {
      await setTaskDifficulty(flow.id, t.index, select.value as Difficulty)
    } catch (err) {
      error = err instanceof Error ? err.message : String(err)
      select.value = levelOf(t)
    }
  }

  function fmt(ts: string): string {
    return new Date(ts).toLocaleString('sk-SK', { day: 'numeric', month: 'numeric', hour: '2-digit', minute: '2-digit' })
  }

  async function handleStartCoordinator() {
    starting = true
    error = ''
    startWarnings = []
    try {
      startWarnings = (await startCoordinator(flow.id)).warnings ?? []
    } catch (e) {
      error = messageOf(e)
    } finally {
      starting = false
    }
  }

  async function handleReminders(e: Event & { currentTarget: HTMLInputElement }) {
    const box = e.currentTarget
    error = ''
    try {
      await setFlowReminders(flow.id, !box.checked)
    } catch (err) {
      error = messageOf(err)
      box.checked = !flow.reminders?.off
    }
  }

  async function handleResume() {
    resuming = true
    error = ''
    startWarnings = []
    try {
      let r
      try {
        r = await resumeFlow(flow.id)
      } catch (e) {
        // The session may still run outside the app: resume only when the user confirms.
        if (codeOf(e) !== 'outside') throw e
        if (!window.confirm(`${messageOf(e)} Pokračovať?`)) return
        r = await resumeFlow(flow.id, true)
      }
      startWarnings = r.warnings ?? []
      terminalFocus.id = r.terminal_id
    } catch (e) {
      if (codeOf(e) === 'no_transcript') goneFor = flow.lead_session
      else error = messageOf(e)
    } finally {
      resuming = false
    }
  }

  async function handleStartLead() {
    startingLead = true
    error = ''
    startWarnings = []
    try {
      const r = await startFlowLead(flow.id)
      startWarnings = r.warnings ?? []
      terminalFocus.id = r.terminal_id
    } catch (e) {
      error = messageOf(e)
    } finally {
      startingLead = false
    }
  }

  async function handleFreshContext() {
    if (!window.confirm('Vymazať kontext relácie Vedenia? Flow a plán ostanú, relácia začne odznova.')) return
    clearing = true
    error = ''
    try {
      const r = await freshContext(flow.id)
      terminalFocus.id = r.terminal_id
    } catch (e) {
      error = messageOf(e)
    } finally {
      clearing = false
    }
  }

  async function handleSuggestion(action: 'add' | 'dismiss') {
    resolving = true
    error = ''
    try {
      resolved = (await resolveSuggestion(flow.id, action)).suggestion
    } catch (e) {
      error = messageOf(e)
    } finally {
      resolving = false
    }
  }

  async function handleClose() {
    if (!window.confirm(`Ukončiť flow „${flow.title}“?`)) return
    closing = true
    error = ''
    try {
      await closeFlow(flow.id)
    } catch (e) {
      error = e instanceof Error ? e.message : String(e)
    } finally {
      closing = false
    }
  }
</script>

<div class="flow-card" class:ended={flow.status !== 'running'}>
  <div class="flow-header">
    <button class="flow-toggle" onclick={() => { toggled = !open }} aria-expanded={open}>
      <span class="doc-icon">{open ? '\u25BC' : '\u25B6'}</span>
      <span class="flow-title">{flow.title}</span>
    </button>
    <span class="flow-status {flow.status}">{STATUS_LABELS[flow.status] ?? flow.status}</span>
    {#if badge}<span class="flow-outcome">{badge}</span>{/if}
    {#if flow.status === 'running'}
      <button class="close-flow" onclick={handleClose} disabled={closing}>Ukončiť flow</button>
    {/if}
  </div>

  {#if open}
    {#if flow.warnings?.length}
      <div class="warnings" role="alert">
        {#each flow.warnings as w}<div>⚠ {w}</div>{/each}
      </div>
    {/if}
    {#if startWarnings.length}
      <div class="warnings" role="alert">
        {#each startWarnings as w}<div>⚠ {w}</div>{/each}
      </div>
    {/if}
    {#if error}<div class="warnings" role="alert">{error}</div>{/if}

    <div class="steps">
      {#each flow.steps as step (step.key)}
        <span class="step {stepClass(step.status)}">{STEP_LABELS[step.key] ?? step.key}</span>
      {/each}
    </div>

    {#if running}
      <FlowAgents flowId={flow.id} lead={coordinatorShown ? 'Koordinátor' : leadRunning ? 'Vedenie' : ''} />
    {/if}

    {#if flow.reason}<div class="flow-reason">{flow.reason}</div>{/if}

    {#if flow.tasks?.length}
      <div class="tasks">
        <div class="tasks-head">Úlohy {progress.done}/{progress.total}</div>
        {#each flow.tasks as t, i (i)}
          <div class="task" class:done={t.status === 'done'}>
            <span class="task-mark">{t.status === 'done' ? '✓' : '○'}</span>
            <span class="task-title">{t.index}. {t.title}</span>
            {#if t.commits}<code>{t.commits}</code>{/if}
            {#if editable}
              <select class="difficulty" aria-label="Náročnosť úlohy {t.index}" value={levelOf(t)} onchange={e => handleDifficulty(t, e)}>
                {#each DIFFICULTIES as d}<option value={d}>{DIFFICULTY_LABELS[d]}</option>{/each}
              </select>
              {#if isDefault(t)}<span class="difficulty-note">bežná (predvolená)</span>{/if}
            {:else}
              <span class="difficulty-note">{isDefault(t) ? 'bežná (predvolená)' : DIFFICULTY_LABELS[levelOf(t)]}</span>
            {/if}
            {#if t.difficulty_by === 'plan' && t.difficulty_reason}<span class="difficulty-reason">{t.difficulty_reason}</span>{/if}
          </div>
        {/each}
      </div>
    {/if}

    {#if flow.approval && approved}
      <div class="approval">Plán schválený {clock(flow.approval.at)} · {flow.approval.summary}</div>
    {:else if waiting}
      <div class="approval waiting">Čaká na schválenie: Vedenie zavolá flow_approve a Claude Code sa ťa opýta v termináli.</div>
    {/if}

    {#if coordinatorShown && flow.coordinator}
      <div class="coordinator">
        Koordinátor: {flow.coordinator.label}
        <button class="link" onclick={() => { terminalFocus.id = flow.coordinator?.terminal_id ?? null }}>Otvoriť terminál</button>
      </div>
    {/if}
    {#if running && approved}
      <div class="reminders">
        <label><input type="checkbox" checked={!flow.reminders?.off} onchange={handleReminders} /> Pripomienky pri zastavení</label>
        {#if flow.reminders?.count}<span>Pripomienky: {flow.reminders.count}/3</span>{/if}
      </div>
    {/if}
    {#if flow.verify}
      <div class="verify" class:failed={flow.verify.status === 'failed'}>
        {flow.verify.status === 'passed' ? 'Overenie: prešlo' : `Overenie: zlyhalo (${flow.verify.failures ?? 1}/3)`}
      </div>
    {/if}
    {#if flow.coordinator?.error}
      <div class="coordinator failed">Koordinátor sa nespustil: {flow.coordinator.error}</div>
    {/if}
    {#if canStartCoordinator}
      <div><button class="start-coordinator" onclick={handleStartCoordinator} disabled={starting}>Spustiť Koordinátora</button></div>
    {/if}

    {#if canResume}
      <div class="resume">
        {#if transcriptGone}
          Prepis relácie Vedenia už neexistuje.
          {#if canStartLead}
            <button class="resume-flow" onclick={handleStartLead} disabled={startingLead}>Nové Vedenie s plánom</button>
          {/if}
        {:else}
          Vedenie tohto flowu nebeží.
          {#if largeContext}Posledný kontext Vedenia: ≈ {Math.round(lastContext / 1000)} tis. tokenov.{/if}
          <button class="resume-flow" onclick={handleResume} disabled={resuming}>Pokračovať vo flowe</button>
          {#if largeContext && canStartLead}
            <button class="resume-flow" onclick={handleStartLead} disabled={startingLead}>Nové Vedenie s plánom</button>
          {/if}
        {/if}
      </div>
    {/if}

    {#if canClear}
      <div>
        <button class="resume-flow" onclick={handleFreshContext} disabled={clearing}>{running ? 'Čistý kontext a pokračuj v pláne' : 'Čistý kontext'}</button>
      </div>
    {/if}

    {#if flow.branch}
      <div class="paths">Vetva {flow.branch}{flow.worktree ? ` · ${flow.worktree}` : ''}</div>
    {/if}

    {#if flow.design_rel || flow.design_path || flow.plan_rel || flow.plan_path}
      <div class="paths">
        {#if flow.design_rel || flow.design_path}<div>Návrh: <code>{flow.design_rel || flow.design_path}</code></div>{/if}
        {#if flow.plan_rel || flow.plan_path}<div>Plán: <code>{flow.plan_rel || flow.plan_path}</code></div>{/if}
      </div>
    {/if}

    {#if flow.history?.length}
      <div class="history">
        <button class="doc-toggle" onclick={() => { showHistory = !showHistory }} aria-expanded={showHistory}>
          <span class="doc-icon">{showHistory ? '\u25BC' : '\u25B6'}</span>
          História ({flow.history.length})
        </button>
        {#if showHistory}
          {#each flow.history as h}
            <div class="history-row">{fmt(h.at)} · {h.by} · {h.change}{h.reason ? ` — ${h.reason}` : ''}</div>
          {/each}
        {/if}
      </div>
    {/if}
  {/if}

  {#if !open && error}<div class="warnings" role="alert">{error}</div>{/if}
  {#if suggestion?.status === 'open'}
    <div class="suggestion">
      <div class="suggestion-head">Návrh poučenia</div>
      <div>{suggestion.text}</div>
      <div class="suggestion-why">{suggestion.why}</div>
      {#if suggestion.kind === 'rule'}<div class="suggestion-why">Hodí sa skôr ako pravidlo s paths: v .claude/rules/.</div>{/if}
      {#if suggestion.kind === 'hook'}<div class="suggestion-why">Ak to má platiť vždy, patrí to do hooku.</div>{/if}
      <div class="suggestion-actions">
        <button class="resume-flow" onclick={() => handleSuggestion('add')} disabled={resolving}>Pridať do CLAUDE.md</button>
        <button class="resume-flow" onclick={() => handleSuggestion('dismiss')} disabled={resolving}>Zahodiť</button>
      </div>
    </div>
  {:else if suggestion?.status === 'added'}
    <div class="suggestion added">Pridané do CLAUDE.md.</div>
  {/if}
</div>

<style>
  .flow-card { background: #161b22; border: 1px solid #30363d; border-radius: 8px; padding: 16px; display: flex; flex-direction: column; gap: 12px; }
  .flow-card.ended { opacity: 0.75; }
  .flow-card.ended:hover { opacity: 1; }
  .flow-header { display: flex; align-items: center; gap: 8px; }
  .flow-toggle { display: flex; align-items: center; gap: 6px; background: none; border: none; color: #c9d1d9; cursor: pointer; padding: 0; flex: 1; text-align: left; font-size: 14px; font-weight: 600; }
  .flow-toggle:hover .flow-title { color: #58a6ff; }
  .doc-icon { font-size: 10px; width: 12px; color: #8b949e; }
  .flow-status { font-size: 11px; font-weight: 700; padding: 2px 6px; border-radius: 4px; white-space: nowrap; color: #58a6ff; background: #1f3056; }
  .flow-status.done { color: #3fb950; background: #1f2d1f; }
  .flow-status.abandoned { color: #8b949e; background: #21262d; }
  .flow-outcome { font-size: 11px; color: #8b949e; background: #21262d; padding: 2px 6px; border-radius: 4px; white-space: nowrap; }
  .close-flow { background: #21262d; border: 1px solid #30363d; color: #c9d1d9; cursor: pointer; font-size: 11px; padding: 3px 10px; border-radius: 4px; }
  .close-flow:hover:not(:disabled) { color: #f85149; background: #2d1117; border-color: #f85149; }
  .close-flow:disabled { opacity: 0.5; cursor: default; }

  .warnings { background: #2d2200; border: 1px solid #9e6a03; color: #d29922; border-radius: 6px; padding: 8px 12px; font-size: 12px; display: flex; flex-direction: column; gap: 2px; }

  .steps { display: flex; gap: 6px; flex-wrap: wrap; }
  .step { font-size: 12px; padding: 2px 10px; border-radius: 12px; background: #21262d; color: #8b949e; border: 1px solid transparent; }
  .step.running { color: #58a6ff; background: #1f3056; border-color: #1f6feb; font-weight: 600; }
  .step.done { color: #3fb950; background: #1f2d1f; border-color: #238636; }
  .step.skipped { color: #484f58; text-decoration: line-through; }

  .flow-reason { font-size: 13px; color: #c9d1d9; }
  .tasks { display: flex; flex-direction: column; gap: 3px; }
  .tasks-head { font-size: 12px; font-weight: 600; color: #8b949e; }
  .task { display: flex; align-items: center; gap: 6px; font-size: 12px; color: #c9d1d9; }
  .task.done { color: #8b949e; }
  .task-mark { width: 12px; color: #3fb950; }
  .task-title { flex: 1; }
  .difficulty { background: #21262d; color: #c9d1d9; border: 1px solid #30363d; border-radius: 4px; font-size: 11px; padding: 1px 4px; }
  .difficulty-note, .difficulty-reason { font-size: 11px; color: #8b949e; }
  .approval { font-size: 12px; color: #3fb950; }
  .approval.waiting { color: #d29922; }
  .coordinator { display: flex; align-items: center; gap: 8px; font-size: 12px; color: #c9d1d9; }
  .coordinator.failed { color: #d29922; }
  .reminders { display: flex; align-items: center; gap: 12px; font-size: 12px; color: #c9d1d9; }
  .reminders label { display: flex; align-items: center; gap: 6px; cursor: pointer; }
  .reminders span { color: #8b949e; }
  .verify { font-size: 12px; color: #3fb950; }
  .verify.failed { color: #f85149; }
  .suggestion { display: flex; flex-direction: column; gap: 4px; font-size: 12px; color: #c9d1d9; background: #1c2128; border: 1px solid #30363d; border-radius: 6px; padding: 8px 12px; }
  .suggestion-head { font-weight: 600; color: #8b949e; }
  .suggestion-why { color: #8b949e; }
  .suggestion-actions { display: flex; gap: 8px; margin-top: 4px; }
  .suggestion.added { color: #3fb950; background: none; border: none; padding: 0; }
  .link { background: none; border: none; color: #58a6ff; cursor: pointer; font-size: 12px; padding: 0; }
  .link:hover { text-decoration: underline; }
  .resume { display: flex; align-items: center; gap: 8px; font-size: 12px; color: #d29922; }
  .resume-flow, .start-coordinator { background: #21262d; border: 1px solid #30363d; color: #c9d1d9; cursor: pointer; font-size: 12px; padding: 3px 10px; border-radius: 4px; }
  .resume-flow:hover:not(:disabled), .start-coordinator:hover:not(:disabled) { color: #58a6ff; border-color: #1f6feb; }
  .resume-flow:disabled, .start-coordinator:disabled { opacity: 0.5; cursor: default; }
  code { background: #21262d; padding: 1px 4px; border-radius: 4px; font-size: 11px; color: #8b949e; }
  .paths { display: flex; flex-direction: column; gap: 2px; font-size: 12px; color: #8b949e; }

  .doc-toggle { display: flex; align-items: center; gap: 6px; background: none; border: none; color: #8b949e; cursor: pointer; font-size: 12px; font-weight: 600; padding: 4px 0; text-align: left; }
  .doc-toggle:hover { color: #c9d1d9; }
  .history-row { font-size: 12px; color: #8b949e; padding: 2px 0 2px 18px; }
</style>
