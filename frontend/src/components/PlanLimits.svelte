<script lang="ts">
  import { onMount } from 'svelte'
  import { getPlanUsage } from '$lib/api'
  import { formatAgo, formatReset, limitLevel } from '$lib/planLimits'
  import type { PlanUsage, PlanWindow } from '$lib/types'

  const RELOAD_MS = 60_000

  let usage = $state<PlanUsage | null>(null)
  let failed = $state(false)
  let now = $state(Date.now())

  async function load() {
    try {
      usage = await getPlanUsage()
      failed = false
    } catch (e) {
      console.error('[plan-usage] load failed', e)
      failed = true
    }
    now = Date.now()
  }

  onMount(() => {
    load()
    const timer = setInterval(load, RELOAD_MS)
    return () => clearInterval(timer)
  })

  const rows = $derived(
    usage
      ? [
          { key: 'five_hour', label: 'Aktuálna relácia (5 h)', w: usage.five_hour },
          { key: 'seven_day', label: 'Týždeň (všetky modely)', w: usage.seven_day },
        ].filter((r): r is { key: string; label: string; w: PlanWindow } => r.w !== null)
      : [],
  )
</script>

<section class="plan">
  <div class="head">
    <h3>Limity predplatného Claude</h3>
    {#if usage?.updated_at}<span class="muted">aktualizované {formatAgo(usage.updated_at, now)}</span>{/if}
  </div>
  {#if failed && !usage}
    <p class="muted">Limity sa nepodarilo načítať.</p>
  {:else if usage && rows.length === 0}
    <p class="muted">Zatiaľ bez údajov. Claude Code ich posiela status line Stratusu po prvej odpovedi v relácii, len pri predplatnom Pro, Max alebo Ultra.</p>
  {:else if usage}
    {#each rows as r (r.key)}
      <div class="row" data-window={r.key}>
        <span class="label">{r.label}</span>
        {#if r.w.resets_at * 1000 <= now}
          <span class="reset wide">obnovil sa, nové číslo príde s ďalšou odpoveďou Clauda</span>
        {:else}
          <div class="bar"><div class="fill {limitLevel(r.w.used_percentage)}" style:width="{Math.min(100, r.w.used_percentage)}%"></div></div>
          <span class="pct">{Math.round(r.w.used_percentage)} %</span>
          <span class="reset">obnoví sa {formatReset(r.w.resets_at, now)}</span>
        {/if}
      </div>
    {/each}
    <p class="note">Rovnaké pre všetky projekty; čísla prichádzajú, kým beží relácia Clauda.{#if failed} Posledné obnovenie zlyhalo.{/if}</p>
  {/if}
</section>

<style>
  .plan { flex-shrink: 0; background: #161b22; border: 1px solid #30363d; border-radius: 6px; padding: 16px; margin-bottom: 14px; color: #c9d1d9; }
  .head { display: flex; align-items: baseline; justify-content: space-between; gap: 12px; margin-bottom: 10px; }
  h3 { font-size: 0.95rem; color: #e6edf3; margin: 0; }
  .row { display: grid; grid-template-columns: 180px minmax(120px, 1fr) 48px 220px; align-items: center; gap: 12px; padding: 5px 0; font-size: 0.8rem; }
  .wide { grid-column: 2 / -1; }
  .label { color: #e6edf3; }
  .bar { height: 8px; background: #21262d; border-radius: 4px; overflow: hidden; }
  .fill { height: 100%; border-radius: 4px; }
  .fill.ok { background: #3fb950; }
  .fill.warn { background: #d29922; }
  .fill.high { background: #f85149; }
  .pct { text-align: right; color: #e6edf3; font-variant-numeric: tabular-nums; }
  .reset, .muted, .note { color: #8b949e; }
  .note { font-size: 0.7rem; margin: 8px 0 0; }
  p { margin: 0; }
  .muted { font-size: 0.8rem; }
</style>
