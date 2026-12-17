<script lang="ts">
  import { onMount } from 'svelte'
  import { addProject, listKnown, pickFolder } from './appApi'

  let { onClose }: { onClose: () => void } = $props()

  let known = $state<{ root: string; name: string }[]>([])
  let loaded = $state(false)
  let busy = $state(false)
  let error = $state('')

  function message(e: unknown): string {
    return e instanceof Error ? e.message : String(e)
  }

  async function reload() {
    try {
      known = await listKnown()
    } catch (e) {
      error = message(e)
    } finally {
      loaded = true
    }
  }

  // The dialog stays open after an add: the known list reloads and the
  // sidebar gets the project from the server's state event.
  async function add(root: string) {
    busy = true
    error = ''
    try {
      await addProject(root)
      await reload()
    } catch (e) {
      error = message(e)
    } finally {
      busy = false
    }
  }

  async function pick() {
    busy = true
    error = ''
    try {
      const root = await pickFolder()
      if (root) {
        await addProject(root)
        await reload()
      }
    } catch (e) {
      error = message(e)
    } finally {
      busy = false
    }
  }

  onMount(reload)
</script>

<div class="overlay">
  <div class="dialog" role="dialog" aria-modal="true" aria-labelledby="add-title">
    <h2 id="add-title">Pridať projekt</h2>

    <h3>Známe projekty</h3>
    <ul class="known">
      {#each known as p (p.root)}
        <li>
          <span class="info">
            <span class="name">{p.name}</span>
            <span class="path">{p.root}</span>
          </span>
          <button type="button" disabled={busy} onclick={() => add(p.root)}>Pridať</button>
        </li>
      {/each}
      {#if loaded && known.length === 0}<li class="empty">Žiadne ďalšie známe projekty.</li>{/if}
    </ul>

    <button type="button" class="pick" disabled={busy} onclick={pick}>Vybrať priečinok…</button>
    {#if error}<p class="error" role="alert">{error}</p>{/if}

    <div class="actions"><button type="button" onclick={onClose}>Zavrieť</button></div>
  </div>
</div>

<style>
  .overlay {
    position: fixed;
    inset: 0;
    background: rgba(1, 4, 9, 0.7);
    display: flex;
    align-items: center;
    justify-content: center;
    z-index: 10;
  }
  .dialog {
    width: min(520px, 92vw);
    background: #161b22;
    border: 1px solid #30363d;
    border-radius: 8px;
    padding: 20px;
    color: #c9d1d9;
  }
  h2 { font-size: 16px; color: #e6edf3; margin-bottom: 14px; }
  h3 { font-size: 12px; color: #8b949e; font-weight: 400; margin-bottom: 6px; }
  .known {
    list-style: none;
    max-height: 320px;
    overflow-y: auto;
    border: 1px solid #30363d;
    border-radius: 6px;
    margin-bottom: 12px;
  }
  .known li {
    display: flex;
    align-items: center;
    gap: 10px;
    padding: 8px 10px;
    border-bottom: 1px solid #30363d;
  }
  .known li:last-child { border-bottom: none; }
  .info { flex: 1; min-width: 0; display: flex; flex-direction: column; }
  .name { font-weight: 600; color: #e6edf3; }
  .path {
    font-size: 12px;
    color: #8b949e;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .empty { color: #8b949e; }
  button {
    background: #21262d;
    border: 1px solid #30363d;
    border-radius: 6px;
    color: #c9d1d9;
    font: inherit;
    padding: 5px 12px;
    cursor: pointer;
  }
  button:hover:not(:disabled) { border-color: #58a6ff; }
  button:disabled { opacity: 0.5; cursor: default; }
  .error { color: #f85149; margin-top: 10px; }
  .actions { display: flex; justify-content: flex-end; margin-top: 16px; }
</style>
