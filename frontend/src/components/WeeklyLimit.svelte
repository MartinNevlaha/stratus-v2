<script lang="ts">
  import { onMount } from 'svelte'
  import { getPlanUsage } from '$lib/api'
  import { formatAgo, formatReset, limitLevel } from '$lib/planLimits'
  import { setActiveTab } from '$lib/store'
  import type { PlanUsage } from '$lib/types'

  const RELOAD_MS = 60_000

  let usage = $state<PlanUsage | null>(null)
  let now = $state(Date.now())

  async function load() {
    try {
      usage = await getPlanUsage()
    } catch (e) {
      console.error('[plan-usage] load failed', e) // the last figure stays, its age is in the title
    }
    now = Date.now()
  }

  onMount(() => {
    load()
    const timer = setInterval(load, RELOAD_MS)
    return () => clearInterval(timer)
  })

  const week = $derived(usage?.seven_day ?? null)
  const expired = $derived(week !== null && week.resets_at * 1000 <= now)
  const title = $derived.by(() => {
    if (!week) return ''
    if (expired) return 'Týždenný limit Claude: obnovil sa, nové číslo príde s ďalšou odpoveďou Clauda'
    const age = usage?.updated_at ? `, aktualizované ${formatAgo(usage.updated_at, now)}` : ''
    return `Týždenný limit Claude: obnoví sa ${formatReset(week.resets_at, now)}${age}`
  })
</script>

{#if week}
  <button type="button" class="week" {title} onclick={() => setActiveTab('team')}>
    <span class="label">Týždeň</span>
    {#if expired}
      <span class="pct">–</span>
    {:else}
      <span class="bar"><span class="fill {limitLevel(week.used_percentage)}" style:width="{Math.min(100, week.used_percentage)}%"></span></span>
      <span class="pct">{Math.round(week.used_percentage)} %</span>
    {/if}
  </button>
{/if}

<style>
  .week { flex-shrink: 0; display: flex; align-items: center; gap: 8px; padding: 4px 8px; background: none; border: none; border-radius: 6px; font: inherit; font-size: 12px; white-space: nowrap; cursor: pointer; }
  .week:hover { background: #21262d; }
  .label { color: #8b949e; }
  .bar { width: 72px; height: 6px; background: #30363d; border-radius: 3px; overflow: hidden; }
  .fill { display: block; height: 100%; border-radius: 3px; }
  .fill.ok { background: #3fb950; }
  .fill.warn { background: #d29922; }
  .fill.high { background: #f85149; }
  .pct { color: #e6edf3; font-variant-numeric: tabular-nums; }
  /* the narrowest app window with the update button in the header */
  @media (max-width: 760px) { .bar { display: none; } }
</style>
