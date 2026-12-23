<script lang="ts">
  import { onMount } from 'svelte'
  import { APP_MSG } from '$lib/embed'
  import {
    getState, subscribe, openProject, openFolder, removeProject, restartServer, readAppClipboard, writeAppClipboard,
    type AppState, type ProjectView,
  } from './appApi'
  import { handleFrameMessage } from './bridge'
  import { outdatedLabel } from './format'
  import ProjectRow from './ProjectRow.svelte'
  import AddProjectDialog from './AddProjectDialog.svelte'

  interface Opened { url: string; key: string }

  let appState = $state<AppState | null>(null)
  let loadError = $state('')
  let selectedRoot = $state<string | null>(null)
  let opened = $state<Record<string, Opened>>({}) // one iframe per opened project
  let pending = $state<Record<string, boolean>>({}) // open request in flight
  let openErrors = $state<Record<string, string>>({})
  let showAdd = $state(false)

  let restarting = $state('')
  let restartErrors = $state<string[]>([])

  const projects = $derived(appState?.projects ?? [])
  const selected = $derived(projects.find((p) => p.root === selectedRoot) ?? null)
  const outdated = $derived(projects.filter((p) => p.outdated))
  const bannerText = $derived(
    `Je nainštalovaná nová verzia Stratus ${appState?.installed_version}. ` +
    `Na staršej verzii beží: ${outdated.map(outdatedLabel).join(', ')}. ` +
    'Relácie v termináloch pri reštarte bežia ďalej.',
  )

  // Not reactive: DOM bookkeeping for the bridge and the focus hand-over.
  const frameEls = new Map<string, HTMLIFrameElement>()
  const loadedKeys = new Set<string>()
  const pendingFocus = new Map<string, string>()
  const inflight = new Map<string, Promise<void>>()
  let generation = 0
  // Bumped when a project is dropped, so an open answer that was asked for
  // before the removal is ignored even if the project is added again.
  const epochs = new Map<string, number>()
  const epochOf = (root: string) => epochs.get(root) ?? 0
  let restartingRoot = '' // the project restartAll is working on
  // The port and version each project's server last answered with while running. A dashboard
  // does not reload itself: when its server comes back on another port or version (restarted
  // outside the window, or moved), the open iframe is recreated from a fresh open.
  const served = new Map<string, { port: number; version: string }>()

  function message(e: unknown): string {
    return e instanceof Error ? e.message : String(e)
  }

  function track(node: HTMLIFrameElement, root: string) {
    frameEls.set(root, node)
    return { destroy() { if (frameEls.get(root) === node) frameEls.delete(root) } }
  }

  function deliverFocus(root: string) {
    const id = pendingFocus.get(root)
    const o = opened[root]
    const win = frameEls.get(root)?.contentWindow
    if (id === undefined || !o || !win || !loadedKeys.has(o.key)) return
    // The iframe is about to be replaced: wait for the new one's load.
    if (inflight.has(root) || restartingRoot === root) return
    pendingFocus.delete(root)
    win.postMessage({ type: APP_MSG.showTerminal, id }, new URL(o.url).origin)
  }

  function onFrameLoad(root: string, key: string) {
    loadedKeys.add(key)
    deliverFocus(root)
  }

  /** Starts the project's server and (re)creates its iframe with the url it answers. */
  function open(root: string): Promise<void> {
    const running = inflight.get(root)
    if (running) return running
    pending[root] = true
    delete openErrors[root]
    const epoch = epochOf(root)
    const p = (async () => {
      try {
        const { url } = await openProject(root)
        if (epoch !== epochOf(root)) return
        opened[root] = { url, key: `${root}#${++generation}` }
        // The new iframe shows the server on the port it answered, at a version its next
        // report tells; only a change after that reloads it.
        served.set(root, { port: Number(new URL(url).port), version: '' })
      } catch (e) {
        if (epoch === epochOf(root)) openErrors[root] = message(e)
      } finally {
        if (epoch === epochOf(root)) {
          delete pending[root]
          inflight.delete(root)
        }
      }
    })()
    inflight.set(root, p)
    return p
  }

  function select(root: string) {
    selectedRoot = root
    const p = projects.find((x) => x.root === root)
    if (!opened[root] || !p?.running) void open(root)
  }

  function dropProject(root: string) {
    epochs.set(root, epochOf(root) + 1)
    inflight.delete(root)
    delete opened[root]
    delete openErrors[root]
    delete pending[root]
    pendingFocus.delete(root)
    served.delete(root)
    if (selectedRoot === root) selectedRoot = null
  }

  function noteServed(s: AppState) {
    for (const p of s.projects) {
      if (!p.running || !p.port || !p.version) continue
      const before = served.get(p.root)
      served.set(p.root, { port: p.port, version: p.version })
      if (!before) continue
      const moved = before.port !== p.port
      const updated = before.version !== '' && before.version !== p.version
      if (!moved && !updated) continue
      if (opened[p.root] && restartingRoot !== p.root) void open(p.root)
    }
  }

  function onState(s: AppState) {
    appState = s
    const roots = new Set(s.projects.map((p) => p.root))
    const known = new Set([...Object.keys(opened), ...Object.keys(pending), ...Object.keys(openErrors), ...inflight.keys()])
    for (const root of known) if (!roots.has(root)) dropProject(root)
    if (selectedRoot !== null && !roots.has(selectedRoot)) selectedRoot = null
    noteServed(s)
  }

  function onFocus(root: string, terminalId: string) {
    if (!projects.some((p) => p.root === root)) return
    pendingFocus.set(root, terminalId)
    select(root)
    deliverFocus(root)
  }

  async function remove(p: ProjectView) {
    try {
      await removeProject(p.root)
      dropProject(p.root)
    } catch (e) {
      window.alert(`Projekt ${p.name} sa nepodarilo odobrať: ${message(e)}`)
    }
  }

  async function showFolder(p: ProjectView) {
    try {
      await openFolder(p.root)
    } catch (e) {
      window.alert(`Priečinok projektu ${p.name} sa nepodarilo otvoriť: ${message(e)}`)
    }
  }

  async function restartAll() {
    restartErrors = []
    for (const p of [...outdated]) {
      restarting = p.name
      restartingRoot = p.root
      try {
        await restartServer(p.root)
        // The dashboard does not reload itself after a restart.
        if (opened[p.root]) await open(p.root)
      } catch (e) {
        restartErrors = [...restartErrors, `${p.name}: ${message(e)}`]
      } finally {
        restartingRoot = ''
        deliverFocus(p.root)
      }
    }
    restarting = ''
  }

  function frames(): Map<MessageEventSource, string> {
    const m = new Map<MessageEventSource, string>()
    for (const [root, el] of frameEls) {
      const o = opened[root]
      if (el.contentWindow && o) m.set(el.contentWindow, new URL(o.url).origin)
    }
    return m
  }

  onMount(() => {
    const clip = { read: readAppClipboard, write: writeAppClipboard }
    const onMessage = (e: MessageEvent) => { void handleFrameMessage(e, frames(), clip) }
    window.addEventListener('message', onMessage)

    let unsubscribe = () => {}
    void (async () => {
      try {
        const s = await getState()
        onState(s)
        if (s.last_open && s.projects.some((p) => p.root === s.last_open)) select(s.last_open)
      } catch (e) {
        loadError = `Nepodarilo sa načítať projekty: ${message(e)}`
      }
      unsubscribe = subscribe(onState, onFocus)
    })()

    return () => {
      window.removeEventListener('message', onMessage)
      unsubscribe()
    }
  })
</script>

<div class="shell">
  <aside>
    <div class="brand">
      <img src="/logo.png" alt="" height="28" />
      <span>Stratus</span>
    </div>
    <div class="label">Projekty</div>
    <div class="list">
      {#each projects as p (p.root)}
        <ProjectRow
          project={p}
          selected={p.root === selectedRoot}
          onSelect={() => select(p.root)}
          onRemove={() => remove(p)}
          onOpenFolder={() => showFolder(p)}
        />
      {/each}
    </div>
    <button type="button" class="add" onclick={() => (showAdd = true)}>Pridať projekt</button>
  </aside>

  <div class="content">
    {#if loadError}<div class="banner error">{loadError}</div>{/if}
    {#if appState?.stratus_missing}
      <div class="banner error">Nenašiel som program stratus. Nainštaluj ho (make install) a appku spusti znova.</div>
    {/if}
    {#if outdated.length > 0}
      <div class="banner">
        <span>{bannerText}</span>
        {#if restarting}
          <span class="progress">Reštartujem {restarting}…</span>
        {:else}
          <button type="button" onclick={restartAll}>Reštartovať servery</button>
        {/if}
        {#if restartErrors.length > 0}
          <ul class="errors">
            {#each restartErrors as err}<li>{err}</li>{/each}
          </ul>
        {/if}
      </div>
    {/if}

    <main>
      {#each Object.entries(opened) as [root, o] (o.key)}
        {@const p = projects.find((x) => x.root === root)}
        <iframe
          use:track={root}
          src={o.url}
          title="Stratus — {p?.name ?? root}"
          allow="microphone; clipboard-read; clipboard-write"
          hidden={root !== selectedRoot || pending[root] || !!openErrors[root]}
          onload={() => onFrameLoad(root, o.key)}
        ></iframe>
      {/each}

      {#if !selected}
        <div class="note">Vyber projekt vľavo alebo ho pridaj.</div>
      {:else if pending[selected.root]}
        <div class="note">Spúšťam server projektu {selected.name}…</div>
      {:else if openErrors[selected.root]}
        <div class="note">
          <p>Server projektu {selected.name} sa nepodarilo spustiť: {openErrors[selected.root]}</p>
          <button type="button" onclick={() => open(selected.root)}>Skúsiť znova</button>
        </div>
      {/if}
    </main>
  </div>
</div>

{#if showAdd}<AddProjectDialog onClose={() => (showAdd = false)} />{/if}

<style>
  :global(*) {
    box-sizing: border-box;
    margin: 0;
    padding: 0;
  }
  :global(html),
  :global(body) {
    height: 100%;
  }
  :global(body) {
    background: #0d1117;
    color: #c9d1d9;
    font-family: -apple-system, BlinkMacSystemFont, 'Segoe UI', system-ui, sans-serif;
    font-size: 14px;
    line-height: 1.5;
  }
  :global(#app) {
    height: 100%;
  }
  .shell {
    display: flex;
    height: 100%;
  }
  aside {
    flex: none;
    width: 220px;
    display: flex;
    flex-direction: column;
    background: #161b22;
    border-right: 1px solid #30363d;
    padding: 12px 8px;
  }
  .brand {
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 0 6px 12px;
    font-size: 18px;
    font-weight: 700;
    color: #e6edf3;
  }
  .brand img { height: 28px; }
  .label {
    font-size: 12px;
    color: #8b949e;
    padding: 0 6px 4px;
  }
  .list {
    flex: 1;
    overflow-y: auto;
    display: flex;
    flex-direction: column;
    gap: 2px;
  }
  .add {
    margin-top: 8px;
    padding: 8px;
    background: none;
    border: 1px dashed #30363d;
    border-radius: 6px;
    color: #8b949e;
    font: inherit;
    cursor: pointer;
  }
  .add:hover { color: #c9d1d9; border-color: #58a6ff; }
  .content {
    flex: 1;
    min-width: 0;
    display: flex;
    flex-direction: column;
  }
  .banner {
    flex: none;
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 8px 12px;
    padding: 8px 14px;
    background: #161b22;
    border-bottom: 1px solid #30363d;
    border-left: 3px solid #d29922;
  }
  .banner.error { border-left-color: #f85149; }
  .banner .errors { flex-basis: 100%; list-style: none; color: #f85149; }
  .progress { color: #8b949e; }
  button {
    background: #21262d;
    border: 1px solid #30363d;
    border-radius: 6px;
    color: #c9d1d9;
    font: inherit;
    padding: 4px 12px;
    cursor: pointer;
  }
  button:hover { border-color: #58a6ff; }
  main {
    flex: 1;
    min-height: 0;
    position: relative;
  }
  iframe {
    position: absolute;
    inset: 0;
    width: 100%;
    height: 100%;
    border: none;
    background: #0d1117;
  }
  iframe[hidden] { display: none; }
  .note {
    height: 100%;
    display: flex;
    flex-direction: column;
    align-items: center;
    justify-content: center;
    gap: 10px;
    color: #8b949e;
    text-align: center;
    padding: 0 24px;
  }
</style>
