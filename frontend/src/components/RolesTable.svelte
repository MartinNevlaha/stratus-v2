<script lang="ts">
  import { onMount } from 'svelte'
  import { getRoles, saveRoles, getRoleBlocks } from '$lib/api'
  import { messageOf } from '$lib/apiMessage'
  import { MODE_LABELS, type PermissionMode } from '$lib/terminals'
  import type { Difficulty, RoleBlocks, RoleSetting, RolesResponse, RolesTable } from '$lib/types'

  const roleKeys = ['plan', 'diagnose', 'implement', 'review']
  const difficulties: { key: Difficulty; label: string }[] = [
    { key: 'simple', label: 'jednoduchá' },
    { key: 'normal', label: 'bežná' },
    { key: 'hard', label: 'náročná' },
  ]
  const singles: { key: 'lead' | 'coordinator'; label: string }[] = [
    { key: 'lead', label: 'Vedenie' },
    { key: 'coordinator', label: 'Koordinátor' },
  ]

  // Order of the mode choices, as in the launcher of a new Vedenie.
  const modes: PermissionMode[] = ['default', 'acceptEdits', 'plan', 'auto', 'bypassPermissions']

  let data = $state<RolesResponse | null>(null)
  let blocks = $state<RoleBlocks | null>(null)
  let scope = $state<'global' | 'project'>('global')
  // The layer being edited: the saved layer of the chosen scope plus the cells changed since.
  let draft = $state<RolesTable>({})
  let loadError = $state('')
  let blocksError = $state(false)
  let saving = $state(false)
  let saveMsg = $state('')
  let saveError = $state('')

  onMount(() => {
    getRoles().then(apply, (e) => (loadError = messageOf(e)))
    getRoleBlocks().then(
      (b) => (blocks = b),
      (e) => {
        console.error('Failed to load role blocks:', messageOf(e))
        blocksError = true
      },
    )
  })

  function apply(res: RolesResponse) {
    data = res
    draft = structuredClone($state.snapshot(res[scope]))
  }

  function chooseScope(next: 'global' | 'project') {
    scope = next
    saveMsg = saveError = ''
    if (data) draft = structuredClone($state.snapshot(data[scope]))
  }

  const keyOf = (role: string, d: Difficulty) => `${role}.${d}`

  const empty: RoleSetting = { model: '', effort: '' }

  // What the cell runs with when it is not edited. In global scope that is the global layer's
  // cell, else the built-in default, never the project's value; in project scope it is the
  // effective one.
  function baseOf(role: string, d?: Difficulty): RoleSetting {
    const pick = (t: RolesTable) => (d === undefined ? t[role as 'lead' | 'coordinator'] : t.agents?.[role]?.[d])
    if (scope === 'project') return pick(data!.table) ?? empty
    const own = pick(data!.global)
    const dflt = pick(data!.default) ?? empty
    // A global cell without a mode runs with the default mode.
    return own && own.model !== '' ? { ...own, mode: own.mode ?? dflt.mode } : dflt
  }

  // What the cell shows: the edited value, else the base one.
  function cellOf(role: string, d?: Difficulty): RoleSetting {
    const edited = d === undefined ? draft[role as 'lead' | 'coordinator'] : draft.agents?.[role]?.[d]
    const shown = edited ?? baseOf(role, d)
    // A cell saved without a mode runs with the mode of the layer below.
    return d === undefined && shown.mode === undefined ? { ...shown, mode: baseOf(role).mode } : shown
  }

  function setCell(role: string, d: Difficulty | undefined, s: RoleSetting) {
    if (d === undefined) {
      draft[role as 'lead' | 'coordinator'] = s
      return
    }
    draft.agents ??= {}
    draft.agents[role] ??= {}
    draft.agents[role][d] = s
  }

  function efforts(model: string): string[] {
    return data?.catalog.find((m) => m.model === model)?.efforts ?? []
  }

  // The catalog's models, plus the one the cell has now if the catalog lacks it.
  function modelOptions(current: string): string[] {
    const all = data!.catalog.map((m) => m.model)
    return all.includes(current) || !current ? all : [current, ...all]
  }

  function setModel(role: string, d: Difficulty | undefined, model: string) {
    const kept = cellOf(role, d).effort
    const list = efforts(model)
    setCell(role, d, { ...cellOf(role, d), model, effort: list.includes(kept) ? kept : (list[0] ?? '') })
  }

  function setEffort(role: string, d: Difficulty | undefined, effort: string) {
    setCell(role, d, { ...cellOf(role, d), effort })
  }

  function setMode(role: string, mode: string) {
    setCell(role, undefined, { ...cellOf(role, undefined), mode })
  }

  // Bypass is allowed unless the cell says false, so ticking drops the key and unticking stores false.
  function setAllowBypass(role: string, allow: boolean) {
    const { allow_bypass: _, ...rest } = cellOf(role, undefined)
    setCell(role, undefined, allow ? rest : { ...rest, allow_bypass: false })
  }

  function sourceOf(key: string): string {
    return data?.sources[key] ?? 'default'
  }

  async function save(table: RolesTable) {
    saving = true
    saveMsg = saveError = ''
    try {
      apply(await saveRoles(scope, table))
      saveMsg = 'Uložené'
      setTimeout(() => (saveMsg = ''), 3000)
    } catch (e) {
      saveError = messageOf(e) || 'Uloženie zlyhalo'
    } finally {
      saving = false
    }
  }
</script>

{#snippet cell(role: string, d: Difficulty | undefined, key: string)}
  {@const c = cellOf(role, d)}
  {@const list = efforts(c.model)}
  <div class="cell" data-cell={key}>
    <select class="model" aria-label={`${key} model`} value={c.model} onchange={(e) => setModel(role, d, e.currentTarget.value)}>
      {#each modelOptions(c.model) as m (m)}<option value={m}>{m}</option>{/each}
    </select>
    {#if list.length > 0}
      <select class="effort" aria-label={`${key} stupeň`} value={c.effort} onchange={(e) => setEffort(role, d, e.currentTarget.value)}>
        {#each list as eff (eff)}<option value={eff}>{eff}</option>{/each}
      </select>
    {/if}
    {#if d === undefined}
      <select class="mode" aria-label={`${key} režim`} value={c.mode ?? ''} onchange={(e) => setMode(role, e.currentTarget.value)}>
        {#each modes as m (m)}<option value={m}>{MODE_LABELS[m]}</option>{/each}
      </select>
      <label class="bypass">
        <input type="checkbox" class="allow-bypass" checked={c.allow_bypass !== false} onchange={(e) => setAllowBypass(role, e.currentTarget.checked)} />
        Povoliť režim bez povolení
      </label>
    {/if}
    {#if sourceOf(key) === 'project'}<span class="badge">projekt</span>{/if}
    {#if scope === 'global' && sourceOf(key) === 'project'}<div class="override">Projekt má vlastné nastavenie</div>{/if}
  </div>
{/snippet}

<section class="roles">
  <h3>Roly a náročnosť</h3>
  {#if loadError}
    <div class="err-msg" role="alert">{loadError}</div>
  {:else if data}
    {#if data.catalog_error}
      <p class="warn">Katalóg modelov sa nepodarilo načítať, ponuka je predvolená: {data.catalog_error}</p>
    {/if}

    <div class="scope" role="group" aria-label="Rozsah">
      <button class:active={scope === 'global'} aria-pressed={scope === 'global'} onclick={() => chooseScope('global')}>Pre všetky projekty</button>
      <button class:active={scope === 'project'} aria-pressed={scope === 'project'} onclick={() => chooseScope('project')}>Len tento projekt</button>
    </div>

    <table>
      <thead>
        <tr><th></th>{#each difficulties as d (d.key)}<th>{d.label}</th>{/each}</tr>
      </thead>
      <tbody>
        {#each roleKeys as role (role)}
          <tr>
            <th scope="row">{data.labels[role] ?? role}</th>
            {#each difficulties as d (d.key)}
              <td>{@render cell(role, d.key, keyOf(role, d.key))}</td>
            {/each}
          </tr>
        {/each}
        {#each singles as s (s.key)}
          <tr>
            <th scope="row">{s.label}</th>
            <td>{@render cell(s.key, undefined, s.key)}</td>
            <td colspan="2" class="note">(jedno nastavenie; v relácii ho zmeníš cez /model a /effort)</td>
          </tr>
        {/each}
      </tbody>
    </table>

    <div class="actions">
      <button class="btn-primary" onclick={() => save($state.snapshot(draft))} disabled={saving}>
        {saving ? 'Ukladá sa…' : 'Uložiť'}
      </button>
      {#if scope === 'project'}
        <button onclick={() => save({})} disabled={saving}>Zrušiť nastavenie projektu</button>
      {/if}
      {#if saveMsg}<span class="ok-msg">{saveMsg}</span>{/if}
      {#if saveError}<span class="err-msg">{saveError}</span>{/if}
    </div>

    {#if blocks}
      <div class="blocks">
        <h4>Blokovania za {blocks.days} dní</h4>
        <p>Pravidlo 2 (zápisy rolí): {blocks.counts.phase_guard ?? 0} · Model a stupeň agenta: {blocks.counts.agent_guard ?? 0}</p>
      </div>
    {:else if blocksError}
      <p class="muted">Počty blokovaní sa nepodarilo načítať.</p>
    {/if}
  {:else}
    <p class="muted">Loading…</p>
  {/if}
</section>

<style>
  .roles { flex-shrink: 0; background: #161b22; border: 1px solid #30363d; border-radius: 6px; padding: 16px; margin-bottom: 14px; color: #c9d1d9; }
  h3 { font-size: 0.95rem; color: #e6edf3; margin: 0 0 10px; }
  h4 { font-size: 0.8rem; color: #8b949e; margin: 0 0 4px; font-weight: 600; }
  table { border-collapse: collapse; width: 100%; font-size: 0.8rem; }
  th, td { text-align: left; padding: 6px 8px; vertical-align: middle; }
  thead th { color: #8b949e; font-weight: 600; }
  tbody th { color: #e6edf3; font-weight: 500; white-space: nowrap; }
  .cell { display: flex; gap: 6px; align-items: center; flex-wrap: wrap; }
  select { background: #0d1117; border: 1px solid #30363d; border-radius: 4px; color: #c9d1d9; padding: 4px 6px; font-size: 0.8rem; }
  .badge { font-size: 0.7rem; color: #58a6ff; border: 1px solid #1f6feb; border-radius: 10px; padding: 0 6px; }
  .bypass { display: inline-flex; gap: 4px; align-items: center; color: #8b949e; font-size: 0.75rem; }
  .override { flex-basis: 100%; color: #8b949e; font-size: 0.7rem; }
  .note { color: #8b949e; font-size: 0.75rem; }
  .scope { display: inline-flex; margin-bottom: 10px; }
  .scope button { background: #0d1117; border: 1px solid #30363d; color: #c9d1d9; padding: 4px 12px; font-size: 0.8rem; cursor: pointer; }
  .scope button:first-child { border-radius: 4px 0 0 4px; }
  .scope button:last-child { border-radius: 0 4px 4px 0; border-left: none; }
  .scope button.active { background: #1f6feb; border-color: #1f6feb; color: #fff; }
  .actions { display: flex; gap: 10px; align-items: center; margin-top: 12px; }
  .actions button { background: #21262d; border: 1px solid #30363d; color: #c9d1d9; border-radius: 4px; padding: 5px 14px; font-size: 0.8rem; cursor: pointer; }
  .actions button.btn-primary { background: #238636; border-color: #238636; color: #fff; }
  .actions button:disabled { opacity: 0.5; cursor: default; }
  .ok-msg { color: #3fb950; font-size: 0.8rem; }
  .err-msg { color: #f85149; font-size: 0.8rem; }
  .warn { color: #d29922; font-size: 0.78rem; margin: 0 0 10px; }
  .blocks { margin-top: 14px; border-top: 1px solid #30363d; padding-top: 10px; }
  .blocks p { margin: 0; font-size: 0.8rem; }
  .muted { color: #8b949e; font-size: 0.8rem; }
</style>
