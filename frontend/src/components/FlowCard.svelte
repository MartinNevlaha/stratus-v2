<script lang="ts">
  import { closeFlow } from '$lib/api'
  import { STEP_LABELS, stepClass, taskProgress } from '$lib/flow'
  import type { Flow } from '$lib/types'

  let { flow, collapsed = false }: { flow: Flow; collapsed?: boolean } = $props()

  let toggled = $state<boolean | null>(null)
  let open = $derived(toggled ?? !collapsed)
  let showHistory = $state(false)
  let closing = $state(false)
  let error = $state('')

  const STATUS_LABELS: Record<string, string> = { running: 'beží', done: 'hotový', abandoned: 'opustený' }
  const OUTCOME_LABELS: Record<string, string> = {
    merged: 'zlúčené', pr: 'PR', discarded: 'zahodené', replaced: 'nahradený', closed: 'ukončený',
  }

  let progress = $derived(taskProgress(flow))
  let badge = $derived(flow.outcome ? (OUTCOME_LABELS[flow.outcome] ?? flow.outcome) : '')

  function fmt(ts: string): string {
    return new Date(ts).toLocaleString('sk-SK', { day: 'numeric', month: 'numeric', hour: '2-digit', minute: '2-digit' })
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
    {#if error}<div class="warnings" role="alert">{error}</div>{/if}

    <div class="steps">
      {#each flow.steps as step (step.key)}
        <span class="step {stepClass(step.status)}">{STEP_LABELS[step.key] ?? step.key}</span>
      {/each}
    </div>

    {#if flow.reason}<div class="flow-reason">{flow.reason}</div>{/if}

    {#if flow.tasks?.length}
      <div class="tasks">
        <div class="tasks-head">Úlohy {progress.done}/{progress.total}</div>
        {#each flow.tasks as t (t.index)}
          <div class="task" class:done={t.status === 'done'}>
            <span class="task-mark">{t.status === 'done' ? '✓' : '○'}</span>
            <span class="task-title">{t.index}. {t.title}</span>
            {#if t.commits}<code>{t.commits}</code>{/if}
          </div>
        {/each}
      </div>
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
  code { background: #21262d; padding: 1px 4px; border-radius: 4px; font-size: 11px; color: #8b949e; }
  .paths { display: flex; flex-direction: column; gap: 2px; font-size: 12px; color: #8b949e; }

  .doc-toggle { display: flex; align-items: center; gap: 6px; background: none; border: none; color: #8b949e; cursor: pointer; font-size: 12px; font-weight: 600; padding: 4px 0; text-align: left; }
  .doc-toggle:hover { color: #c9d1d9; }
  .history-row { font-size: 12px; color: #8b949e; padding: 2px 0 2px 18px; }
</style>
