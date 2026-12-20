<script lang="ts">
  import { onMount } from 'svelte'
  import { getAutoMemory, openAutoMemory } from '$lib/api'
  import type { AutoMemory } from '$lib/types'

  const LONG_LINE = 200

  let memory = $state<AutoMemory | null>(null)
  let failed = $state(false)
  let openError = $state('')

  onMount(async () => {
    try {
      memory = await getAutoMemory()
    } catch (e) {
      console.error('[auto-memory] load failed', e)
      failed = true
    }
  })

  async function open(name: string) {
    openError = ''
    try {
      await openAutoMemory(name)
    } catch (e) {
      console.error('[auto-memory] open failed', e)
      openError = e instanceof Error ? e.message : String(e)
    }
  }

  const thousands = (n: number) => String(n).replace(/\B(?=(\d{3})+(?!\d))/g, ' ')
  const kb = (bytes: number) => (bytes / 1000).toFixed(1).replace('.', ',')
  const kbLimit = (bytes: number) => String(Math.round(bytes / 1000))
  const day = (iso: string) => {
    const d = new Date(iso)
    return Number.isNaN(d.getTime()) ? iso : d.toLocaleDateString('sk-SK')
  }
</script>

<section class="auto-memory">
  <h3>Auto memory Claude Code</h3>
  {#if failed}
    <p class="muted">Auto memory sa nepodarilo načítať.</p>
  {:else if memory}
    {#if !memory.exists}
      <p class="muted">Adresár auto memory sa nenašiel ({memory.dir}).</p>
    {:else}
      <p class="size">
        MEMORY.md: {memory.index.lines} riadkov z {memory.limits.lines}, {kb(memory.index.bytes)} kB z {kbLimit(memory.limits.bytes)} kB
      </p>
      {#if memory.index.over}
        <p class="warn">
          MEMORY.md je nad limitom: Claude Code načíta len prvých {memory.limits.lines} riadkov alebo {kbLimit(memory.limits.bytes)} kB.
        </p>
      {/if}
      {#if memory.index.longest_line > LONG_LINE}
        <p class="warn">
          Najdlhší riadok má {thousands(memory.index.longest_line)} znakov (riadok {memory.index.longest_line_number}). Dlhý záznam patrí do tematického súboru.
        </p>
      {/if}
      {#if memory.topics.length === 0}
        <p class="muted">Žiadne tematické súbory.</p>
      {:else}
        <table>
          <tbody>
            {#each memory.topics as t (t.name)}
              <tr>
                <td class="name">{t.name}</td>
                <td class="num">{kb(t.bytes)} kB</td>
                <td class="num">{day(t.modified)}</td>
                <td><button onclick={() => open(t.name)}>Otvoriť</button></td>
              </tr>
            {/each}
          </tbody>
        </table>
      {/if}
      {#if openError}
        <p class="warn">{openError}</p>
      {/if}
    {/if}
  {/if}
</section>

<style>
  .auto-memory { background: #161b22; border: 1px solid #30363d; border-radius: 6px; padding: 16px; color: #c9d1d9; }
  h3 { font-size: 0.95rem; color: #e6edf3; margin: 0 0 10px; }
  p { margin: 6px 0 0; font-size: 0.85rem; }
  .muted { color: #8b949e; }
  .warn { color: #d29922; }
  table { width: 100%; border-collapse: collapse; margin-top: 10px; font-size: 0.8rem; }
  td { padding: 4px 8px; border-top: 1px solid #21262d; }
  .name { color: #e6edf3; }
  .num { color: #8b949e; text-align: right; white-space: nowrap; }
  button { padding: 2px 10px; background: #21262d; border: 1px solid #30363d; border-radius: 6px; color: #c9d1d9; cursor: pointer; font-size: 0.8rem; }
  button:hover { background: #30363d; }
</style>
