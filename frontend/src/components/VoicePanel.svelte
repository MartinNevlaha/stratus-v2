<script lang="ts">
  import type { VoiceEntry } from '$lib/voice/controller.svelte'

  let { entries, error, onDrop }: { entries: VoiceEntry[]; error: string | null; onDrop: (id: number) => void } = $props()
</script>

{#if error || entries.length > 0}
  <div class="voice-panel">
    {#if error}<div class="error" role="alert">{error}</div>{/if}
    {#each entries as e (e.id)}
      <div class="entry">
        <span class="text">{e.text}</span>
        <span class="state" class:held={e.held}>{e.state}</span>
        {#if e.held}<button class="drop" onclick={() => onDrop(e.id)}>Zahodiť</button>{/if}
      </div>
    {/each}
  </div>
{/if}

<style>
  .voice-panel {
    display: flex;
    flex-direction: column;
    gap: 4px;
    padding: 6px 12px;
    border-bottom: 1px solid #30363d;
    background: #161b22;
    font-size: 12px;
  }

  .entry {
    display: flex;
    align-items: baseline;
    gap: 8px;
    min-width: 0;
  }

  .text {
    flex: 1;
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    color: #e6edf3;
  }

  .state { flex: none; color: #8b949e; }
  .state.held { color: #d29922; }
  .error { color: #f85149; }

  .drop {
    flex: none;
    padding: 1px 8px;
    border: 1px solid #30363d;
    border-radius: 6px;
    background: #21262d;
    color: #c9d1d9;
    font-size: 12px;
    cursor: pointer;
  }

  .drop:hover { border-color: #58a6ff; }
</style>
