<script lang="ts">
  import { onMount } from 'svelte'
  import { getUsage } from '$lib/api'
  import { DIFFICULTY_LABELS, roleLabel } from '$lib/flow'
  import { usd } from '$lib/meter'
  import { formatTokens } from '$lib/ui'
  import type { UsageResponse } from '$lib/types'

  const DAYS = 30

  let usage = $state<UsageResponse | null>(null)
  let failed = $state(false)

  onMount(async () => {
    try {
      usage = await getUsage(DAYS)
    } catch (e) {
      console.error('[usage] load failed', e)
      failed = true
    }
  })

  const tokens = (u: { tokens_in: number; tokens_out: number }) => {
    const n = u.tokens_in + u.tokens_out
    return n > 0 ? formatTokens(n) : '–'
  }
</script>

<section class="usage">
  <h3>Spotreba za {DAYS} dní</h3>
  {#if failed}
    <p class="muted">Spotrebu sa nepodarilo načítať.</p>
  {:else if usage && usage.agents.length === 0 && usage.sessions.length === 0}
    <p class="muted">Za posledných {DAYS} dní nie je žiadna spotreba.</p>
  {:else if usage}
    {#if usage.agents.length > 0}
      <h4>Agenti</h4>
      <table data-table="agents">
        <thead><tr><th>Flow</th><th>Rola</th><th>Stupeň</th><th>Model</th><th>Počet</th><th>Tokeny</th></tr></thead>
        <tbody>
          {#each usage.agents as u}
            <tr>
              <td>{u.flow_title || u.flow_id || '–'}</td>
              <td>{u.role ? roleLabel(u.role) : '–'}</td>
              <td>{u.difficulty ? DIFFICULTY_LABELS[u.difficulty] : '–'}</td>
              <td>{u.model || '–'}</td>
              <td>{u.count}</td>
              <td>{tokens(u)}</td>
            </tr>
          {/each}
        </tbody>
      </table>
    {/if}
    {#if usage.sessions.length > 0}
      <h4>Relácie</h4>
      <table data-table="sessions">
        <thead><tr><th>Rola</th><th>Model</th><th>Flow</th><th>Tokeny</th><th>USD</th></tr></thead>
        <tbody>
          {#each usage.sessions as u}
            <tr>
              <td>{u.role ? roleLabel(u.role) : '–'}</td>
              <td>{u.model || '–'}</td>
              <td>{u.flow_id || '–'}</td>
              <td>{tokens(u)}</td>
              <td>{usd(u.cost_usd) || '–'}</td>
            </tr>
          {/each}
        </tbody>
      </table>
    {/if}
  {/if}
</section>

<style>
  .usage { flex-shrink: 0; background: #161b22; border: 1px solid #30363d; border-radius: 6px; padding: 16px; margin-bottom: 14px; color: #c9d1d9; }
  h3 { font-size: 0.95rem; color: #e6edf3; margin: 0 0 10px; }
  h4 { font-size: 0.8rem; color: #8b949e; margin: 10px 0 4px; font-weight: 600; }
  table { border-collapse: collapse; width: 100%; font-size: 0.8rem; }
  th, td { text-align: left; padding: 4px 8px; }
  thead th { color: #8b949e; font-weight: 600; }
  td { border-top: 1px solid #21262d; }
  p { margin: 0; }
  .muted { color: #8b949e; font-size: 0.8rem; }
</style>
