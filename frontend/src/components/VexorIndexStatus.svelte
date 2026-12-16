<script lang="ts">
  import { onMount } from 'svelte'
  import { getRetrieveStatus, triggerVexorIndex } from '$lib/api'
  import { wsClient } from '$lib/ws'
  import type { VexorIndexStatus } from '$lib/types'

  let available = $state<boolean | null>(null)
  let status = $state<VexorIndexStatus | null>(null)
  let loadError = $state<string | null>(null)
  let actionMsg = $state<string | null>(null)
  let starting = $state(false)

  // The start and the end of a run each send an event, and the answers can arrive out of order.
  // Only the newest request may change what is shown.
  let latest = 0

  async function load() {
    const mine = ++latest
    try {
      const res = await getRetrieveStatus()
      if (mine !== latest) return
      available = res.vexor_available
      status = res.vexor_index
      loadError = null
    } catch (e) {
      if (mine !== latest) return
      loadError = e instanceof Error ? e.message : 'Failed to load the index status'
    }
  }

  async function reindex() {
    starting = true
    actionMsg = null
    // Take the ticket before sending: the events of this run come after the POST,
    // so a load they start must win over this answer when it arrives late.
    const mine = ++latest
    try {
      const res = await triggerVexorIndex()
      if (mine === latest) status = res
    } catch (e) {
      const message = e instanceof Error ? e.message : 'Failed to start the index run'
      // The API client's errors begin with the HTTP status.
      if (message.startsWith('409')) {
        actionMsg = 'Already indexing'
        // The ticket taken above dropped any load still in flight; show the run that is going.
        load()
      }
      else if (message.startsWith('503')) actionMsg = 'Vexor is not installed'
      else actionMsg = message
    } finally {
      starting = false
    }
  }

  onMount(() => {
    load()
    // A server restart (the dashboard's self-update) can end a run without an event;
    // the socket connecting again is the cue to ask.
    const offIndex = wsClient.on('vexor_index', () => {
      load()
    })
    const offConnected = wsClient.on('connected', () => {
      load()
    })
    return () => {
      offIndex()
      offConnected()
    }
  })

  function formatTime(ts?: string): string {
    return ts ? new Date(ts).toLocaleString() : '—'
  }

  function formatDuration(ms?: number): string {
    if (!ms) return '0 s'
    if (ms < 1000) return `${ms} ms`
    const s = ms / 1000
    if (s < 60) return `${s.toFixed(1)} s`
    const whole = Math.round(s)
    return `${Math.floor(whole / 60)} min ${whole % 60} s`
  }

  let lastError = $derived(status?.last_error?.trim() ?? '')
  let stateLabel = $derived(status?.indexing ? 'Indexing' : status?.pending ? 'Pending changes' : 'Idle')
</script>

<div class="vexor">
  {#if loadError && !status}
    <div class="error" role="alert">{loadError}</div>
  {:else if !status}
    <div class="muted">Loading…</div>
  {:else}
    <dl>
      <dt>Vexor</dt>
      <dd class:ok={available} class:warn={!available}>{available ? 'Available' : 'Vexor is not installed'}</dd>

      <dt>State</dt>
      <dd class:busy={status.indexing}>{stateLabel}</dd>

      <dt>Last run</dt>
      <dd>
        {#if status.last_started_at && status.indexing}
          started {formatTime(status.last_started_at)} · running
        {:else if status.last_started_at}
          {formatTime(status.last_started_at)} · took {formatDuration(status.last_duration_ms)}
        {:else}
          No run since the server started
        {/if}
      </dd>

      {#if status.pending && status.next_run_at}
        <dt>Next run</dt>
        <dd>{formatTime(status.next_run_at)}</dd>
      {/if}

      <dt>Interval</dt>
      <dd>at most once every {status.interval_min} min</dd>
    </dl>

    {#if lastError}
      <div class="error">{lastError}</div>
    {/if}
  {/if}

  <div class="actions">
    <button onclick={reindex} disabled={starting || status?.indexing || available === false || !status}>
      {starting ? 'Starting…' : 'Reindex now'}
    </button>
    {#if actionMsg}<span class="action-msg" role="status">{actionMsg}</span>{/if}
  </div>
</div>

<style>
  .vexor { display: flex; flex-direction: column; gap: 10px; min-width: 0; }
  dl { display: grid; grid-template-columns: max-content 1fr; gap: 4px 16px; margin: 0; font-size: 13px; }
  dt { color: #8b949e; }
  dd { margin: 0; color: #c9d1d9; min-width: 0; }
  dd.ok { color: #3fb950; }
  dd.warn { color: #d29922; }
  dd.busy { color: #58a6ff; }
  .muted { color: #8b949e; font-size: 13px; }
  .error {
    padding: 6px 10px;
    background: rgba(248, 81, 73, 0.1);
    border: 1px solid #f85149;
    border-radius: 6px;
    color: #f85149;
    font-size: 12px;
    white-space: pre-wrap;
    overflow-wrap: anywhere;
    max-height: 160px;
    overflow-y: auto;
  }
  .actions { display: flex; align-items: center; gap: 12px; }
  button { padding: 6px 14px; background: #21262d; border: 1px solid #30363d; border-radius: 6px; color: #c9d1d9; cursor: pointer; font-size: 13px; }
  button:hover:not(:disabled) { background: #30363d; }
  button:disabled { opacity: 0.5; cursor: default; }
  .action-msg { color: #d29922; font-size: 12px; }
</style>
