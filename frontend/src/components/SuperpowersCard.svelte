<script lang="ts">
  import { onMount } from 'svelte'
  import { getSuperpowers, updateSuperpowers } from '$lib/api'
  import { wsClient } from '$lib/ws'
  import type { SuperpowersInstall, SuperpowersStatus, SuperpowersUpdateEvent } from '$lib/types'

  const SUPERPOWERS_MARKETPLACE = 'superpowers-marketplace'
  const MARKETPLACE_ADD = 'claude plugin marketplace add obra/superpowers-marketplace'
  const INSTALL = `claude plugin install superpowers@${SUPERPOWERS_MARKETPLACE}`

  let status = $state<SuperpowersStatus | null>(null)
  let loadError = $state<string | null>(null)
  let updating = $state(false)
  let finished = $state(false)
  let updateError = $state<string | null>(null)
  let log = $state<string[]>([])

  // The start and the end of an update both reload; only the newest answer may change what is shown.
  let latestLoad = 0

  async function load() {
    const mine = ++latestLoad
    try {
      const res = await getSuperpowers()
      if (mine !== latestLoad) return
      status = res
      updating = res.updating
      loadError = null
    } catch (e) {
      if (mine !== latestLoad) return
      loadError = e instanceof Error ? e.message : 'Nepodarilo sa načítať verziu Superpowers'
    }
  }

  async function update() {
    // Drop loads still in flight: they started before this update and would report it as not running.
    latestLoad++
    updating = true
    finished = false
    updateError = null
    log = []
    try {
      await updateSuperpowers()
    } catch (e) {
      const message = e instanceof Error ? e.message : 'Aktualizáciu sa nepodarilo spustiť'
      // The API client's errors begin with the HTTP status; 409 means one is already running.
      if (!message.startsWith('409')) {
        updating = false
        updateError = message
      }
    }
  }

  onMount(() => {
    load()
    const offUpdate = wsClient.on('superpowers_update', (msg) => {
      const e = (msg.payload ?? {}) as SuperpowersUpdateEvent
      if (e.msg) log.push(e.msg)
      if (e.done) {
        updating = false
        updateError = e.error ?? null
        finished = !e.error
        load()
      }
    })
    // A server restart can end an update without an event; the socket connecting again is the cue to ask.
    const offConnected = wsClient.on('connected', () => {
      load()
    })
    return () => {
      offUpdate()
      offConnected()
    }
  })

  const where = (i: SuperpowersInstall) =>
    i.scope === 'project' ? `projekt ${i.project_path}` : i.scope === 'local' ? `lokálne ${i.project_path}` : 'používateľ'

  // Enabling the user install makes Superpowers load in every project; without one they must be installed.
  let userInstall = $derived(status?.installed.find((i) => i.scope === 'user') ?? null)

  let unverified = $derived(
    status ? status.installed.some((i) => !status!.verified.includes(i.version)) : false,
  )
  // uninstall defaults to the user scope; a project or local install needs its scope.
  const uninstall = (i: SuperpowersInstall) =>
    `claude plugin uninstall ${i.scope && i.scope !== 'user' ? `--scope ${i.scope} ` : ''}superpowers@${i.marketplace}`

  // One note per marketplace, not per install; it lists the uninstall of each scope once.
  let behind = $derived.by(() => {
    const seen = new Map<string, { offers: string; uninstalls: string[] }>()
    for (const i of status?.installed ?? []) {
      if (!i.marketplace_behind) continue
      const note = seen.get(i.marketplace) ?? { offers: i.marketplace_offers, uninstalls: [] }
      if (!note.uninstalls.includes(uninstall(i))) note.uninstalls.push(uninstall(i))
      seen.set(i.marketplace, note)
    }
    return [...seen]
  })
</script>

<div class="superpowers">
  {#if loadError && !status}
    <div class="error" role="alert">{loadError}</div>
  {:else if !status}
    <div class="muted">Načítavam…</div>
  {:else}
    {#if status.installed.length === 0}
      <div class="muted">Superpowers nie je nainštalovaný.</div>
    {:else}
      <table>
        <thead><tr><th>Rozsah</th><th>Verzia</th><th>Marketplace</th></tr></thead>
        <tbody>
          {#each status.installed as i}
            <tr class="install">
              <td>{where(i)}{#if !i.enabled}{" "}<span class="warn">· vypnutý</span>{/if}</td>
              <td class:warn={!status.verified.includes(i.version)}>{i.version}</td>
              <td>{i.marketplace}</td>
            </tr>
          {/each}
        </tbody>
      </table>
    {/if}

    {#if status.installed.length > 0 && !status.enabled_here}
      <div class="note warn" role="status">
        V tomto projekte sú Superpowers vypnuté, flow ich nemôže použiť.
        {#if userInstall?.enabled}
          Vypína ich enabledPlugins v .claude/settings.json alebo .claude/settings.local.json tohto projektu.
        {:else if userInstall}
          Zapni ich príkazom <code>claude plugin enable superpowers@{userInstall.marketplace} --scope user</code>.
        {:else}
          Pridaj marketplace príkazom <code>{MARKETPLACE_ADD}</code> a nainštaluj ich príkazom <code>{INSTALL}</code>.
        {/if}
        Platí pre nové relácie.
      </div>
    {/if}

    <div class="latest">
      Najnovšia verzia:
      {#if status.latest}
        <a href={status.latest_url} target="_blank" rel="noopener noreferrer">{status.latest}</a>
        {#if status.update_available}<span class="warn">· je novšia než nainštalovaná</span>{/if}
      {:else}
        <span class="muted">nedá sa zistiť</span>
      {/if}
    </div>
    <div class="muted">overené so Stratusom: {status.verified.join(', ')}</div>

    {#if unverified}
      <div class="note warn" role="status">Stratus túto verziu Superpowers nepozná; čítanie plánov a záznamov môže zlyhať.</div>
    {/if}
    {#each behind as [mkt, note]}
      <div class="note" role="status">
        Marketplace {mkt} zatiaľ ponúka {note.offers || 'neznámu verziu'}.
        <!-- Superpowers from its own marketplace is already installed: installing it again does nothing, uninstalling removes it. -->
        {#if mkt !== SUPERPOWERS_MARKETPLACE}
          Verziu {status.latest} má marketplace obra/superpowers-marketplace: pridaj ho príkazom <code>{MARKETPLACE_ADD}</code>,
          nainštaluj z neho Superpowers príkazom <code>{INSTALL}</code> a starú inštaláciu odstráň
          {note.uninstalls.length > 1 ? 'príkazmi' : 'príkazom'}
          {#each note.uninstalls as cmd, k}{#if k > 0}, {/if}<code>{cmd}</code>{/each}.
        {/if}
      </div>
    {/each}
  {/if}

  <div class="actions">
    <button onclick={update} disabled={updating || !status || status.installed.length === 0}>
      {updating ? 'Aktualizujem…' : 'Aktualizovať'}
    </button>
  </div>

  {#if log.length > 0}
    <div class="log">{#each log as line}<div>{line}</div>{/each}</div>
  {/if}
  {#if updateError}
    <div class="error" role="alert">{updateError}</div>
  {/if}
  {#if finished}
    <div class="note ok" role="status">Reštartuj relácie Claude, aby načítali novú verziu.</div>
  {/if}
</div>

<style>
  .superpowers { display: flex; flex-direction: column; gap: 10px; min-width: 0; font-size: 13px; }
  table { border-collapse: collapse; width: 100%; }
  th { text-align: left; color: #8b949e; font-weight: 400; padding: 2px 12px 2px 0; }
  td { padding: 2px 12px 2px 0; color: #c9d1d9; overflow-wrap: anywhere; }
  td.warn, .warn { color: #d29922; }
  a { color: #58a6ff; }
  .muted { color: #8b949e; }
  .note { padding: 6px 10px; border: 1px solid #30363d; border-radius: 6px; line-height: 1.5; }
  .note.warn { border-color: #9e6a03; }
  .note.ok { border-color: #238636; color: #3fb950; }
  code { background: #21262d; padding: 1px 5px; border-radius: 4px; font-size: 12px; overflow-wrap: anywhere; }
  .error {
    padding: 6px 10px;
    background: rgba(248, 81, 73, 0.1);
    border: 1px solid #f85149;
    border-radius: 6px;
    color: #f85149;
    font-size: 12px;
    white-space: pre-wrap;
    overflow-wrap: anywhere;
  }
  .log { font-family: monospace; font-size: 12px; color: #8b949e; max-height: 200px; overflow-y: auto; white-space: pre-wrap; overflow-wrap: anywhere; }
  .actions { display: flex; align-items: center; gap: 12px; }
  button { padding: 6px 14px; background: #21262d; border: 1px solid #30363d; border-radius: 6px; color: #c9d1d9; cursor: pointer; font-size: 13px; }
  button:hover:not(:disabled) { background: #30363d; }
  button:disabled { opacity: 0.5; cursor: default; }
</style>
