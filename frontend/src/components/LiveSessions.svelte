<script lang="ts">
  import { onMount } from 'svelte'
  import { listClaudeSessions } from '$lib/api'
  import { debounce } from '$lib/comms'
  import { roleLabel } from '$lib/flow'
  import { contextLabel, contextLevel, usd } from '$lib/meter'
  import { formatTokens } from '$lib/ui'
  import { wsClient } from '$lib/ws'
  import type { ClaudeSession, SessionAlert } from '$lib/types'

  const STATE_LABELS: Record<ClaudeSession['state'], string> = {
    working: 'pracuje',
    waiting: 'čaká',
    idle: 'nečinná',
    failed: 'chyba',
    ended: 'skončená',
  }

  let sessions = $state<ClaudeSession[]>([])
  let alerts = $state<SessionAlert[]>([])
  let failed = $state(false)

  async function load() {
    try {
      const res = await listClaudeSessions()
      sessions = res.sessions
      alerts = res.alerts ?? [] // a server older than the cost alerts sends none
      failed = false
    } catch (e) {
      console.error('[live-sessions] load failed', e)
      failed = true
    }
  }

  const refresh = debounce(load, 200)

  onMount(() => {
    load()
    const offs = [wsClient.on('session_state', refresh.call), wsClient.on('connected', refresh.call)]
    return () => {
      offs.forEach((off) => off())
      refresh.cancel()
    }
  })

  const tokens = (s: ClaudeSession) => s.tokens_in + s.tokens_out
</script>

<div class="live">
  <div class="title">Relácie</div>
  {#each alerts as a (a.id)}
    <div class="cost-alert" role="alert">{a.text}</div>
  {/each}
  {#if failed}
    <div class="muted">Relácie sa nepodarilo načítať.</div>
  {:else if sessions.length === 0}
    <div class="muted">Žiadna relácia nebeží.</div>
  {:else}
    {#each sessions as s (s.session_id)}
      <div class="row" data-session={s.session_id}>
        <span class="label">{s.terminal_label || s.session_id.slice(0, 8)}</span>
        <span>{s.role ? roleLabel(s.role) : '–'}</span>
        <span>{s.model || '–'}</span>
        <span class="state {s.state}">{STATE_LABELS[s.state] ?? s.state}</span>
        {#if contextLabel(s.context_tokens, s.context_size)}
          <span class="ctx" class:ctx-warn={contextLevel(s.context_tokens) === 'warn'} title="Kontext relácie">
            {contextLabel(s.context_tokens, s.context_size)}
          </span>
        {/if}
        {#if usd(s.cost_usd)}
          <span class="cost" title="Cena relácie">{usd(s.cost_usd)}</span>
        {/if}
        <span class="tokens">{tokens(s) > 0 ? formatTokens(tokens(s)) : '–'}</span>
      </div>
    {/each}
  {/if}
</div>

<style>
  .live { background: #161b22; border: 1px solid #30363d; border-radius: 8px; padding: 10px 14px; margin-bottom: 12px; }
  .title { font-size: 13px; font-weight: 600; color: #c9d1d9; margin-bottom: 6px; }
  .row { display: flex; gap: 14px; flex-wrap: wrap; font-size: 12px; color: #c9d1d9; padding: 4px 0; border-top: 1px solid #21262d; }
  .label { min-width: 110px; color: #e6edf3; }
  .state { color: #8b949e; }
  .state.working { color: #3fb950; }
  .state.waiting { color: #d29922; }
  .state.failed { color: #f85149; }
  .ctx { color: #8b949e; }
  .ctx-warn { color: #d29922; font-weight: 600; }
  .cost { color: #8b949e; }
  .cost-alert { font-size: 12px; color: #d29922; background: #2d2208; border: 1px solid #5a4410; border-radius: 6px; padding: 4px 8px; margin-bottom: 6px; }
  .tokens { margin-left: auto; color: #8b949e; }
  .muted { color: #8b949e; font-size: 12px; }
</style>
