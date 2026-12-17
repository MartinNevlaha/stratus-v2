<script lang="ts">
  import { onMount } from 'svelte'
  import { continuationText } from '$lib/runtime'
  import { appState, dismissUpdate } from '$lib/store'
  import { listWorkflows, deleteWorkflow, listPastItems, listFlows } from '$lib/api'
  import PhaseTimeline from '../components/PhaseTimeline.svelte'
  import WorkflowActivity from '../components/WorkflowActivity.svelte'
  import WorkflowDetail from '../components/WorkflowDetail.svelte'
  import MissionControl from '../components/MissionControl.svelte'
  import FlowCard from '../components/FlowCard.svelte'
  import WaitCard from '../components/WaitCard.svelte'
  import type { WorkflowState, PastItem, Flow } from '$lib/types'

  let allWorkflows = $state<WorkflowState[]>([])
  let confirmDelete = $state<string | null>(null)
  let copiedId = $state<string | null>(null)
  let expandedPlans = $state<Set<string>>(new Set())
  let expandedDesigns = $state<Set<string>>(new Set())
  let confirmTimer: ReturnType<typeof setTimeout> | null = null

  // Deep link: `#/workflow/<id>` focuses one workflow card.
  const WF_HASH = '#/workflow/'
  let focusId = $state<string | null>(readFocusId())

  function readFocusId(): string | null {
    const h = window.location.hash
    return h.startsWith(WF_HASH) ? decodeURIComponent(h.slice(WF_HASH.length)) : null
  }

  let activeWfs = $derived(allWorkflows.filter(w => !w.aborted && w.phase !== 'complete'))
  // A focused workflow may already be finished: its agents and tasks stay inspectable.
  let visibleWfs = $derived(focusId ? allWorkflows.filter(w => w.id === focusId) : activeWfs)

  let waits = $derived(appState.dashboard?.waits ?? [])
  let runningFlows = $derived(appState.dashboard?.flows ?? [])
  let doneFlows = $state<Flow[]>([])
  let visibleDoneFlows = $derived(doneFlows.filter(f => !runningFlows.some(r => r.id === f.id)))

  let pastItems = $state<PastItem[]>([])
  let pastTotal = $state(0)
  let pastOffset = $state(0)
  let pastLoading = $state(false)
  let pastLoadSeq = 0
  const PAST_LIMIT = 20

  function displayType(wf: WorkflowState): string {
    if (wf.type === 'spec' && wf.complexity === 'complex') return 'spec-complex'
    return wf.type
  }

  let recentEvents = $derived(appState.dashboard?.recent_events ?? [])
  let vexorOk = $derived(appState.dashboard?.vexor_available ?? false)
  let govStats = $derived(appState.dashboard?.governance)
  let showUpdatePanel = $derived(appState.updateInProgress || appState.updateLog.length > 0)

  async function loadWorkflows() {
    try {
      allWorkflows = await listWorkflows()
    } catch { /* ignore */ }
  }

  async function loadDoneFlows() {
    try {
      const res = await listFlows('all', 20)
      doneFlows = res.flows.filter(f => f.status !== 'running')
    } catch { /* ignore */ }
  }

  async function loadPastItems(append = false) {
    if (pastLoading) return
    const seq = ++pastLoadSeq
    try {
      pastLoading = true
      const res = await listPastItems(PAST_LIMIT, append ? pastOffset : 0)
      if (seq !== pastLoadSeq) return
      if (append) {
        pastItems = [...pastItems, ...res.items]
      } else {
        pastItems = res.items
        pastOffset = 0
      }
      pastTotal = res.total
      pastOffset = append ? pastOffset + res.items.length : res.items.length
    } catch { /* ignore */ } finally {
      if (seq === pastLoadSeq) pastLoading = false
    }
  }

  async function loadMorePast() {
    await loadPastItems(true)
  }

  async function handleDelete(id: string) {
    if (confirmDelete !== id) {
      if (confirmTimer) clearTimeout(confirmTimer)
      confirmDelete = id
      confirmTimer = setTimeout(() => {
        if (confirmDelete === id) confirmDelete = null
        confirmTimer = null
      }, 10_000)
      return
    }
    if (confirmTimer) { clearTimeout(confirmTimer); confirmTimer = null }
    confirmDelete = null
    try {
      await deleteWorkflow(id)
      allWorkflows = allWorkflows.filter(w => w.id !== id)
      loadPastItems()
    } catch (e) {
      console.error('delete workflow failed', e)
      await loadWorkflows()
    }
  }

  function cancelDelete() {
    if (confirmTimer) { clearTimeout(confirmTimer); confirmTimer = null }
    confirmDelete = null
  }

  function copyToClipboard(text: string, key: string) {
    navigator.clipboard.writeText(text)
    copiedId = key
    setTimeout(() => { if (copiedId === key) copiedId = null }, 2000)
  }

  onMount(() => {
    loadWorkflows()
    loadPastItems()
    loadDoneFlows()
    const onHash = () => { focusId = readFocusId() }
    window.addEventListener('hashchange', onHash)
    return () => window.removeEventListener('hashchange', onHash)
  })

  $effect(() => {
    const _ = appState.dashboard
    loadWorkflows()
    loadDoneFlows()
  })
</script>

<div class="overview">
  <!-- Status bar -->
  <div class="status-bar">
    <span class="badge" class:ok={vexorOk} class:warn={!vexorOk}>
      Vexor {vexorOk ? '✓' : '✗'}
    </span>
    {#if govStats}
      <span class="badge ok">{govStats.total_chunks} governance chunks</span>
    {/if}
    <span class="badge ok">WS {appState.connected ? 'live' : 'offline'}</span>
  </div>

  <!-- Update progress panel -->
  {#if showUpdatePanel}
    <div class="update-panel" class:error={!!appState.updateError}>
      <div class="update-panel-header">
        <span class="update-header">
          {#if appState.updateInProgress}
            ⟳ Updating stratus…
          {:else if appState.updateError}
            ✕ Update failed
          {:else}
            ✓ Update complete — server restarting
          {/if}
        </span>
        {#if !appState.updateInProgress}
          <button class="dismiss-btn" onclick={dismissUpdate} title="Dismiss">✕</button>
        {/if}
      </div>
      <div class="update-log">
        {#each appState.updateLog as line}
          <div class="log-line" class:error-line={line.startsWith('Error:')}>{line}</div>
        {/each}
      </div>
    </div>
  {/if}

  <!-- Waits -->
  {#if !focusId && waits.length > 0}
    <div class="section-title">Čaká na teba</div>
    {#each waits as wait (wait.id)}
      <WaitCard {wait} />
    {/each}
  {/if}

  <!-- Flows -->
  {#if !focusId}
    <div class="section-title">Flowy</div>
    {#if runningFlows.length > 0}
      {#each runningFlows as flow (flow.id)}
        <FlowCard {flow} />
      {/each}
    {:else}
      <div class="empty">Žiadny bežiaci flow. Väčšiu zmenu začni v relácii Vedenia, Stratus ju sleduje sám.</div>
    {/if}

    {#if visibleDoneFlows.length > 0}
      <div class="section-title">Hotové flowy</div>
      {#each visibleDoneFlows as flow (flow.id)}
        <FlowCard {flow} collapsed />
      {/each}
    {/if}

    {#if activeWfs.length > 0}
      <div class="section-title">Staré workflowy (len na čítanie)</div>
      <MissionControl />
    {/if}
  {/if}
  {#if focusId}
    <a class="focus-back" href="#/" onclick={() => { focusId = null }}>← All workflows</a>
  {/if}
  {#if focusId && visibleWfs.length === 1}
    <WorkflowDetail wf={visibleWfs[0]} />
  {:else if visibleWfs.length === 0}
    {#if focusId}
      <div class="empty">Workflow <code>{focusId}</code> was not found.</div>
    {/if}
  {:else}
    {#each visibleWfs as wf (wf.id)}
      <div class="workflow-card">
        <div class="workflow-header">
          <span class="wf-type" class:bug={wf.type === 'bug'}>{displayType(wf)}</span>
          <a class="wf-id" href="{WF_HASH}{encodeURIComponent(wf.id)}" onclick={() => { focusId = wf.id }} title="Open this workflow only">{wf.id}</a>
          <span class="wf-phase">{wf.phase}</span>
          <div class="wf-actions">
            {#if confirmDelete === wf.id}
              <span class="confirm-label">Delete?</span>
              <button class="btn-confirm" onclick={() => handleDelete(wf.id)}>Yes</button>
              <button class="btn-cancel" onclick={cancelDelete}>No</button>
            {:else}
              <button class="btn-delete" onclick={() => handleDelete(wf.id)} title="Delete workflow">✕</button>
            {/if}
          </div>
        </div>
        {#if wf.title}
          <div class="wf-title">{wf.title}</div>
        {/if}
        <PhaseTimeline type={wf.type} complexity={wf.complexity} currentPhase={wf.phase} />

        <!-- Plan content -->
        {#if wf.plan_content}
          <div class="doc-section">
            <button
              class="doc-toggle"
              onclick={() => {
                const next = new Set(expandedPlans)
                if (next.has(wf.id)) next.delete(wf.id)
                else next.add(wf.id)
                expandedPlans = next
              }}
            >
              <span class="doc-icon">{expandedPlans.has(wf.id) ? '\u25BC' : '\u25B6'}</span>
              Plan
            </button>
            {#if expandedPlans.has(wf.id)}
              <div class="doc-content"><pre>{wf.plan_content}</pre></div>
            {/if}
          </div>
        {/if}

        <!-- Design content -->
        {#if wf.design_content}
          <div class="doc-section">
            <button
              class="doc-toggle"
              onclick={() => {
                const next = new Set(expandedDesigns)
                if (next.has(wf.id)) next.delete(wf.id)
                else next.add(wf.id)
                expandedDesigns = next
              }}
            >
              <span class="doc-icon">{expandedDesigns.has(wf.id) ? '\u25BC' : '\u25B6'}</span>
              Design Document
            </button>
            {#if expandedDesigns.has(wf.id)}
              <div class="doc-content"><pre>{wf.design_content}</pre></div>
            {/if}
          </div>
        {/if}

        <!-- Change summary (completed workflows) -->
        {#if wf.change_summary}
          <div class="change-summary">
            <div class="cs-stats">
              <span class="cs-stat">{wf.change_summary.files_changed} files</span>
              <span class="cs-stat added">+{wf.change_summary.lines_added}</span>
              <span class="cs-stat removed">-{wf.change_summary.lines_removed}</span>
              {#if wf.change_summary.test_coverage_delta}
                <span class="cs-stat">{wf.change_summary.test_coverage_delta}</span>
              {/if}
            </div>
            {#if wf.change_summary.capabilities_added.length > 0}
              <div class="cs-section">
                <span class="cs-label">Added</span>
                {#each wf.change_summary.capabilities_added as cap}
                  <span class="cs-item">{cap}</span>
                {/each}
              </div>
            {/if}
            {#if wf.change_summary.capabilities_modified.length > 0}
              <div class="cs-section">
                <span class="cs-label">Modified</span>
                {#each wf.change_summary.capabilities_modified as cap}
                  <span class="cs-item">{cap}</span>
                {/each}
              </div>
            {/if}
            {#if wf.change_summary.downstream_risks.length > 0}
              <div class="cs-section">
                <span class="cs-label cs-risk">Risks</span>
                {#each wf.change_summary.downstream_risks as risk}
                  <span class="cs-item risk">{risk}</span>
                {/each}
              </div>
            {/if}
            {#if wf.change_summary.governance_compliance.length > 0}
              <div class="cs-section">
                <span class="cs-label">Governance</span>
                {#each wf.change_summary.governance_compliance as g}
                  <span class="cs-tag">{g}</span>
                {/each}
              </div>
            {/if}
          </div>
        {:else if wf.phase === 'complete' && wf.base_commit}
          <div class="cs-pending">Analyzing changes…</div>
        {/if}

        <!-- Resume buttons -->
        <div class="resume-row">
          <button
            class="btn-resume skill"
            onclick={() => copyToClipboard(continuationText(wf), `skill-${wf.id}`)}
            title="Copy workflow continuation"
          >
            {copiedId === `skill-${wf.id}` ? 'Copied!' : continuationText(wf)}
          </button>
          {#if wf.session_id}
            <button
              class="btn-resume session"
              onclick={() => copyToClipboard(`claude --resume ${wf.session_id}`, `sess-${wf.id}`)}
              title="Copy claude --resume command to clipboard (restores full conversation)"
            >
              {copiedId === `sess-${wf.id}` ? 'Copied!' : 'claude --resume'}
            </button>
          {:else}
            <span class="btn-resume disabled" title="Run /spec or /bug first to capture session ID">claude --resume</span>
          {/if}
        </div>

        <WorkflowActivity {wf} />
      </div>
    {/each}
  {/if}

  <!-- Past workflows (paginated) -->
  {#if pastItems.length > 0 && !focusId}
    <div class="section-title">Past ({pastTotal})</div>
    {#each pastItems as item}
      {@const wf = item.data}
      <div class="workflow-card past">
        <div class="workflow-header">
          <span class="wf-type" class:bug={wf.type === 'bug'}>{displayType(wf)}</span>
          <a class="wf-id" href="{WF_HASH}{encodeURIComponent(wf.id)}" onclick={() => { focusId = wf.id }} title="Open agents and tasks of this run">{wf.id}</a>
          <span class="wf-phase" class:aborted={wf.aborted}>{wf.aborted ? 'aborted' : wf.phase}</span>
          <span class="wf-ts">{new Date(wf.updated_at).toLocaleDateString()}</span>
          <div class="wf-actions">
            {#if confirmDelete === wf.id}
              <span class="confirm-label">Delete?</span>
              <button class="btn-confirm" onclick={() => handleDelete(wf.id)}>Yes</button>
              <button class="btn-cancel" onclick={cancelDelete}>No</button>
            {:else}
              <button class="btn-delete" onclick={() => handleDelete(wf.id)} title="Delete workflow">✕</button>
            {/if}
          </div>
        </div>
        {#if wf.title}
          <div class="wf-title">{wf.title}</div>
        {/if}
        {#if wf.change_summary}
          <div class="cs-stats">
            <span class="cs-stat">{wf.change_summary.files_changed} files</span>
            <span class="cs-stat added">+{wf.change_summary.lines_added}</span>
            <span class="cs-stat removed">-{wf.change_summary.lines_removed}</span>
          </div>
        {/if}
      </div>
    {/each}
    {#if pastOffset < pastTotal}
      <button class="load-more-btn" onclick={loadMorePast} disabled={pastLoading}>
        {pastLoading ? 'Loading…' : `Load more (${pastTotal - pastOffset} remaining)`}
      </button>
    {/if}
  {/if}

  <!-- Recent events -->
  {#if recentEvents.length > 0}
    <div class="section-title">Recent Events</div>
    <div class="events-list">
      {#each recentEvents as event}
        <div class="event-row">
          <span class="event-type">{event.type}</span>
          <span class="event-title">{event.title || event.text.slice(0, 80)}</span>
          <span class="event-ts">{new Date(event.ts).toLocaleTimeString()}</span>
        </div>
      {/each}
    </div>
  {/if}
</div>

<style>
  .overview { display: flex; flex-direction: column; gap: 16px; }

  .status-bar { display: flex; gap: 8px; flex-wrap: wrap; }
  .badge { padding: 2px 8px; border-radius: 12px; font-size: 12px; background: #21262d; color: #8b949e; }
  .badge.ok { color: #3fb950; }
  .badge.warn { color: #d29922; }

  .empty { color: #8b949e; font-size: 14px; padding: 24px; text-align: center; background: #161b22; border-radius: 6px; }
  code { background: #21262d; padding: 1px 4px; border-radius: 4px; }

  .workflow-card { background: #161b22; border: 1px solid #30363d; border-radius: 8px; padding: 16px; display: flex; flex-direction: column; gap: 12px; }
  .workflow-card.past { opacity: 0.6; }
  .workflow-card.past:hover { opacity: 1; }
  .workflow-header { display: flex; align-items: center; gap: 8px; }
  .wf-type { font-size: 11px; text-transform: uppercase; font-weight: 700; color: #58a6ff; background: #1f3056; padding: 2px 6px; border-radius: 4px; white-space: nowrap; }
  .wf-type.bug { color: #f0883e; background: #3d2200; }
  .wf-id { font-size: 13px; font-weight: 600; color: #c9d1d9; flex: 1; text-decoration: none; }
  a.wf-id:hover { color: #58a6ff; text-decoration: underline; }
  .focus-back { font-size: 12px; color: #58a6ff; text-decoration: none; align-self: flex-start; }
  .focus-back:hover { text-decoration: underline; }
  .wf-phase { font-size: 12px; color: #8b949e; }
  .wf-phase.aborted { color: #f85149; }
  .wf-ts { font-size: 11px; color: #8b949e; }
  .wf-title { font-size: 14px; color: #c9d1d9; }

  .resume-row { display: flex; gap: 6px; align-items: center; }
  .btn-resume { font-size: 11px; padding: 3px 10px; border-radius: 4px; cursor: pointer; border: 1px solid #30363d; font-family: monospace; white-space: nowrap; transition: background 0.1s; }
  .btn-resume.skill { background: #1f2d1f; color: #3fb950; border-color: #238636; }
  .btn-resume.skill:hover { background: #2d3f2d; }
  .btn-resume.session { background: #1a2433; color: #58a6ff; border-color: #1f6feb; }
  .btn-resume.session:hover { background: #1f3056; }
  .btn-resume.disabled { background: #161b22; color: #484f58; border-color: #21262d; cursor: default; }

  .wf-actions { display: flex; align-items: center; gap: 4px; margin-left: auto; }
  .btn-delete { background: none; border: none; color: #8b949e; cursor: pointer; font-size: 12px; padding: 2px 6px; border-radius: 4px; line-height: 1; }
  .btn-delete:hover { color: #f85149; background: #2d1117; }
  .confirm-label { font-size: 12px; color: #f85149; }
  .btn-confirm { background: #f85149; border: none; color: #fff; cursor: pointer; font-size: 11px; padding: 2px 8px; border-radius: 4px; }
  .btn-confirm:hover { background: #da3633; }
  .btn-cancel { background: #21262d; border: none; color: #c9d1d9; cursor: pointer; font-size: 11px; padding: 2px 8px; border-radius: 4px; }
  .btn-cancel:hover { background: #30363d; }

  .update-panel {
    background: #1c1700;
    border: 1px solid #9e6a03;
    border-radius: 8px;
    padding: 12px 16px;
    display: flex;
    flex-direction: column;
    gap: 8px;
  }
  .update-panel.error {
    background: #2d1117;
    border-color: #f85149;
  }
  .update-panel-header { display: flex; align-items: center; justify-content: space-between; gap: 8px; }
  .update-header { font-size: 13px; font-weight: 600; color: #ffa657; }
  .update-panel.error .update-header { color: #f85149; }
  .dismiss-btn { background: none; border: none; color: #8b949e; cursor: pointer; font-size: 12px; padding: 2px 6px; border-radius: 4px; line-height: 1; }
  .dismiss-btn:hover { color: #c9d1d9; background: #30363d; }
  .update-log { display: flex; flex-direction: column; gap: 2px; }
  .log-line { font-size: 12px; color: #d29922; font-family: monospace; }
  .log-line.error-line { color: #f85149; }

  .section-title { font-size: 13px; font-weight: 600; color: #8b949e; text-transform: uppercase; letter-spacing: 0.05em; }

  .load-more-btn {
    background: #21262d; border: 1px solid #30363d; color: #8b949e; cursor: pointer;
    font-size: 12px; padding: 8px 16px; border-radius: 6px; text-align: center;
    transition: background 0.1s, color 0.1s;
  }
  .load-more-btn:hover:not(:disabled) { background: #30363d; color: #c9d1d9; }
  .load-more-btn:disabled { opacity: 0.5; cursor: default; }

  .events-list { display: flex; flex-direction: column; gap: 2px; }
  .event-row { display: flex; align-items: center; gap: 8px; padding: 6px 8px; border-radius: 4px; font-size: 13px; }
  .event-row:hover { background: #161b22; }
  .event-type { font-size: 11px; background: #21262d; color: #8b949e; padding: 1px 6px; border-radius: 4px; min-width: 80px; text-align: center; }
  .event-title { flex: 1; color: #c9d1d9; white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
  .event-ts { font-size: 11px; color: #8b949e; }

  /* === Change summary === */
  .change-summary { display: flex; flex-direction: column; gap: 6px; }
  .cs-pending { font-size: 12px; color: #8b949e; font-style: italic; }
  .cs-stats { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; }
  .cs-stat { font-size: 12px; color: #8b949e; background: #21262d; padding: 2px 8px; border-radius: 4px; }
  .cs-stat.added { color: #3fb950; }
  .cs-stat.removed { color: #f85149; }
  .cs-section { display: flex; align-items: flex-start; gap: 6px; flex-wrap: wrap; font-size: 12px; }
  .cs-label { color: #8b949e; font-weight: 600; min-width: 56px; padding-top: 2px; }
  .cs-label.cs-risk { color: #d29922; }
  .cs-item { color: #c9d1d9; background: #21262d; padding: 1px 8px; border-radius: 4px; }
  .cs-item.risk { color: #d29922; background: #2d2200; }
  .cs-tag { font-size: 11px; background: #1f2d1f; color: #3fb950; border: 1px solid #238636; padding: 1px 8px; border-radius: 12px; }

  /* Plan/Design doc sections */
  .doc-section { display: flex; flex-direction: column; gap: 0; }
  .doc-toggle {
    display: flex; align-items: center; gap: 6px;
    background: none; border: none; color: #8b949e; cursor: pointer;
    font-size: 12px; font-weight: 600; padding: 4px 0; text-align: left;
  }
  .doc-toggle:hover { color: #c9d1d9; }
  .doc-icon { font-size: 10px; width: 12px; }
  .doc-content {
    max-height: 400px; overflow-y: auto;
    background: #0d1117; border: 1px solid #21262d; border-radius: 6px;
    padding: 12px; margin-top: 4px;
  }
  .doc-content pre {
    margin: 0; font-size: 12px; color: #c9d1d9; white-space: pre-wrap;
    word-break: break-word; font-family: monospace; line-height: 1.5;
  }
</style>
