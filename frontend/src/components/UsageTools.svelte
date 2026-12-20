<script lang="ts">
  import { onMount } from 'svelte'
  import { getToolUsage } from '$lib/api'
  import type { ToolUsageResponse } from '$lib/types'

  const DAYS = 30

  let usage = $state<ToolUsageResponse | null>(null)
  let failed = $state(false)

  onMount(async () => {
    try {
      usage = await getToolUsage(DAYS)
    } catch (e) {
      console.error('[usage-tools] load failed', e)
      failed = true
    }
  })
</script>

<section class="usage">
  <h3>Nástroje Stratusu za {DAYS} dní</h3>
  {#if failed}
    <p class="muted">Použitie nástrojov sa nepodarilo načítať.</p>
  {:else if usage}
    <table data-table="tools">
      <thead><tr><th>Nástroj</th><th>Volania</th></tr></thead>
      <tbody>
        {#each usage.tools as t}
          <tr>
            <td>{t.tool}</td>
            <td class:zero={t.calls === 0}>{t.calls}</td>
          </tr>
        {/each}
      </tbody>
    </table>
    <h4>Udalosti pamäte</h4>
    {#if usage.events.length === 0}
      <p class="muted">Za posledných {DAYS} dní nepribudla žiadna udalosť.</p>
    {:else}
      <table data-table="events">
        <thead><tr><th>Autor</th><th>Typ</th><th>Počet</th></tr></thead>
        <tbody>
          {#each usage.events as e}
            <tr><td>{e.actor}</td><td>{e.type}</td><td>{e.count}</td></tr>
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
  td.zero { color: #6e7681; }
  p { margin: 0; }
  .muted { color: #8b949e; font-size: 0.8rem; }
</style>
