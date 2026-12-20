<script lang="ts">
  import { onMount } from 'svelte'
  import { getSessionsCheck } from '$lib/api'
  import { debounce } from '$lib/comms'
  import { roleLabel, sessionEffort } from '$lib/flow'
  import { formatTokens } from '$lib/ui'
  import { wsClient } from '$lib/ws'
  import type { SessionCheck } from '$lib/types'

  let sessions = $state<SessionCheck[]>([])
  let fastModeUser = $state(false)
  let usageUnreadable = $state(0)
  let failed = $state(false)

  async function load() {
    try {
      const res = await getSessionsCheck()
      sessions = res.sessions
      fastModeUser = res.fast_mode_user
      usageUnreadable = res.usage_unreadable ?? 0
      failed = false
    } catch (e) {
      console.error('[sessions-check] load failed', e)
      failed = true
    }
  }

  const refresh = debounce(load, 200)

  onMount(() => {
    load()
    const offs = [wsClient.on('session_state', refresh.call), wsClient.on('connected', refresh.call)]
    return () => {
      offs.forEach((off) => off())
      refresh.cancel()
    }
  })

  const tokens = (s: SessionCheck) => s.tokens_in + s.tokens_out
</script>

<section class="sessions">
  <h3>Relácie</h3>
  {#if failed}
    <p class="muted">Relácie sa nepodarilo načítať.</p>
  {:else}
    {#if sessions.length === 0}
      <p class="muted">Žiadna relácia nebeží.</p>
    {/if}
    {#each sessions as s (s.session_id)}
      <div class="session" data-session={s.session_id}>
        <div class="line">
          <span class="label">{s.terminal_label || s.session_id.slice(0, 8)}</span>
          <span>{s.role ? roleLabel(s.role) : '–'}</span>
          <span>{s.model || '–'}</span>
          <span>{sessionEffort(s) || '–'}</span>
          <span class="tokens">{tokens(s) > 0 ? formatTokens(tokens(s)) : '–'}</span>
        </div>
        {#if s.outside_app}
          <div class="note">Spustená mimo appky</div>
        {/if}
        {#each s.mismatch as m}
          <div class="mismatch">{m}</div>
        {/each}
      </div>
    {/each}
    {#if usageUnreadable > 0}
      <p class="mismatch">Spotrebu {usageUnreadable} relácií sa nepodarilo prečítať z transkriptu. Formát sa mohol zmeniť; spusti make check-transcript.</p>
    {/if}
    {#if fastModeUser}
      <p class="note">Fast mode je v nastaveniach používateľa zapnutý; Koordinátor ho má vypnutý.</p>
    {/if}
  {/if}
</section>

<style>
  .sessions { flex-shrink: 0; background: #161b22; border: 1px solid #30363d; border-radius: 6px; padding: 16px; margin-bottom: 14px; color: #c9d1d9; }
  h3 { font-size: 0.95rem; color: #e6edf3; margin: 0 0 10px; }
  .session { padding: 4px 0; border-top: 1px solid #21262d; font-size: 0.8rem; }
  .session:first-of-type { border-top: none; }
  .line { display: flex; gap: 14px; flex-wrap: wrap; }
  .label { color: #e6edf3; min-width: 110px; }
  .tokens { margin-left: auto; color: #8b949e; }
  .note { color: #8b949e; font-size: 0.75rem; }
  .mismatch { color: #d29922; font-size: 0.75rem; padding-left: 4px; }
  p { margin: 6px 0 0; }
  .muted { color: #8b949e; font-size: 0.8rem; }
</style>
