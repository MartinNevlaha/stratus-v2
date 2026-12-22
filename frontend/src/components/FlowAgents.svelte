<script lang="ts">
  import { onMount } from 'svelte'
  import { getFlowAgents } from '$lib/api'
  import { appState } from '$lib/store'
  import { activityOf, agentModelLine, elapsed } from '$lib/flow'
  import type { FlowAgent, TranscriptStep } from '$lib/types'

  // The flow's running agents as a live tree under the session that leads them.
  let { flowId, lead }: { flowId: string; lead: '' | 'Vedenie' | 'Koordinátor' } = $props()

  const POLL_MS = 2000
  const LOST_MS = 60 * 60_000 // an agent of a killed session never reports its end
  const ENDED_SHOWN = 6
  const ROLE_COLORS: Record<string, string> = { plan: '#d2a8ff', diagnose: '#ffa657', implement: '#58a6ff', review: '#3fb950' }

  let agents = $state<FlowAgent[]>([])
  let openId = $state('')
  let now = $state(Date.now())
  let loading = false
  let loadSeq = 0

  const lost = (a: FlowAgent) =>
    a.status === 'running' && now - Math.max(Date.parse(a.last_activity), Date.parse(a.live?.last_write ?? a.last_activity)) > LOST_MS
  const endOf = (a: FlowAgent) => a.ended_at || a.last_activity
  let running = $derived(agents.filter(a => a.status === 'running' && !lost(a)))
  let ended = $derived(agents.filter(a => a.status !== 'running' || lost(a)).sort((a, b) => Date.parse(endOf(a)) - Date.parse(endOf(b))))
  let showAll = $state(false)

  async function load() {
    const seq = ++loadSeq
    loading = true
    try {
      const res = await getFlowAgents(flowId)
      if (seq === loadSeq) agents = res.agents
    } catch (e) {
      console.warn('[flow-agents] load failed', e) // the tree stays as last known
    } finally {
      if (seq === loadSeq) loading = false
    }
  }

  // Agent events reload the tree; while an agent runs, polling also shows a step that has only begun.
  let started = false
  $effect(() => {
    void appState.workflowActivityCounter
    const t = setTimeout(load, started ? 300 : 0) // the first load at once, a burst of events as one
    started = true
    return () => clearTimeout(t)
  })

  onMount(() => {
    const poll = setInterval(() => { if (running.length > 0 && !loading) load() }, POLL_MS)
    const tick = setInterval(() => { now = Date.now() }, 1000)
    return () => { loadSeq++; clearInterval(poll); clearInterval(tick) }
  })

  const color = (a: FlowAgent) => ROLE_COLORS[a.role ?? ''] ?? '#8b949e'
  const name = (a: FlowAgent) => a.role_label || a.agent_type || 'agent'
  const since = (ts: string) => now - new Date(ts).getTime()
  const lasted = (a: FlowAgent) => (a.ended_at ? elapsed(new Date(a.ended_at).getTime() - new Date(a.started_at).getTime()) : '')

  function work(a: FlowAgent): string {
    if (a.final) return 'záverečná kontrola'
    if (a.tasks?.length === 1) return `úloha ${a.tasks[0]}`
    return a.tasks?.length ? `úlohy ${a.tasks.join(', ')}` : ''
  }

  function calls(n: number): string {
    return `${n} ${n === 1 ? 'volanie' : n >= 2 && n <= 4 ? 'volania' : 'volaní'} nástrojov`
  }

  // What the step works on; a tool without a summary shows its own name.
  const target = (s: TranscriptStep) => s.summary || s.name || ''
  const quietFor = (ts: string) => elapsed(Math.floor(since(ts) / 60_000) * 60_000)
</script>

{#if lead || agents.length > 0}
  <div class="flow-agents">
    {#if lead}
      <div class="lead">
        <span class="avatar" style="--c: #f2cc60">
          <svg viewBox="0 0 24 24" aria-hidden="true"><path d="M4 17l-1-9 5 4 4-7 4 7 5-4-1 9z" /></svg>
        </span>
        <span><b>{lead}</b> <span class="muted">{running.length > 0 ? `čaká na ${running.length} ${running.length === 1 ? 'agenta' : 'agentov'}` : 'pracuje samo, bez agentov'}</span></span>
      </div>
    {/if}

    {#if running.length > 0}
      <div class="tree">
        {#each running as a (a.id)}
          {@const act = activityOf(a.live?.current)}
          {@const quiet = a.live?.quiet ?? false}
          <div class="agent-row" class:live={a.live && !quiet} class:open={openId === a.id} style="--c: {color(a)}">
            <span class="pulse"></span>
            <button class="agent-card" aria-expanded={openId === a.id} onclick={() => { openId = openId === a.id ? '' : a.id }}>
              <span class="avatar {act.kind}">
                <svg viewBox="0 0 24 24" aria-hidden="true">
                  {#if act.kind === 'write'}<g class="move"><path d="M4 20l1-5L16 4l4 4L9 19z" /></g>
                  {:else if act.kind === 'read'}<g class="move"><circle cx="10" cy="10" r="6" /><path d="M15 15l5 5" /></g>
                  {:else if act.kind === 'run'}<path d="M4 6l6 6-6 6" /><path class="move" d="M13 18h7" />
                  {:else if act.kind === 'use'}<g class="move"><path d="M12 3v4M12 17v4M3 12h4M17 12h4" /><circle cx="12" cy="12" r="4" /></g>
                  {:else}<circle class="move" cx="5" cy="12" r="1.6" /><circle class="move" cx="12" cy="12" r="1.6" /><circle class="move" cx="19" cy="12" r="1.6" />{/if}
                </svg>
              </span>
              <span class="body">
                <b>{name(a)}</b> <span class="muted">{work(a)}</span>
                <span class="act">
                  {#if quiet && a.live}<span class="quiet">ticho {quietFor(a.live.last_write)}</span>
                  {:else if a.live}<span class="verb">{act.verb}</span> {#if a.live.current}<code>{target(a.live.current)}</code>{/if}
                  {:else if a.last_tool}<span class="muted">naposledy {a.last_tool}</span>{/if}
                </span>
              </span>
              <span class="time">{elapsed(since(a.started_at))}</span>
            </button>
            {#if openId === a.id}
              <div class="agent-detail">
                <div class="muted">{a.model ? `${agentModelLine(a)}, ` : ''}{calls(a.tool_calls)}</div>
                {#if !a.live}
                  <div class="muted">Kroky agenta sa nedajú prečítať.</div>
                {:else}
                  {#each a.live.steps as s, i (i)}
                    <div class="log-step" class:last={i === a.live.steps.length - 1}>
                      <span class="verb">{activityOf(s).verb}</span>
                      {#if s.kind === 'text'}<span>{s.text}</span>{:else}<code>{target(s)}</code>{/if}
                    </div>
                  {:else}
                    <div class="muted">Zatiaľ nevidno žiadny krok.</div>
                  {/each}
                {/if}
              </div>
            {/if}
          </div>
        {/each}
      </div>
    {/if}

    {#if ended.length > 0}
      <div class="ended">
        {#each showAll ? ended : ended.slice(-ENDED_SHOWN) as a (a.id)}
          <span class="ended-agent" class:bad={a.status === 'failed' || a.verdict === 'FAIL'} class:lost={lost(a)} style="--c: {color(a)}">
            <b>{a.status === 'failed' ? '✕' : lost(a) ? '?' : '✓'}</b>
            {[name(a), work(a), a.status === 'failed' ? 'zlyhal' : lost(a) ? 'bez odozvy' : (a.verdict ?? ''), lasted(a)].filter(Boolean).join(' · ')}
          </span>
        {/each}
        {#if ended.length > ENDED_SHOWN && !showAll}
          <button class="more" onclick={() => { showAll = true }}>Všetci dokončení ({ended.length})</button>
        {/if}
      </div>
    {/if}
  </div>
{/if}

<style>
  .flow-agents { display: flex; flex-direction: column; font-size: 13px; color: #c9d1d9; }
  b { font-weight: 600; }
  .muted { color: #8b949e; }
  code { font-family: ui-monospace, Menlo, monospace; font-size: 12px; color: #c9d1d9; }

  .lead { display: flex; align-items: center; gap: 12px; }
  .avatar { position: relative; flex: none; width: 44px; height: 44px; border-radius: 50%; border: 2px solid var(--c); background: #0d1117; color: var(--c); display: grid; place-items: center; }
  .avatar svg { width: 22px; height: 22px; fill: none; stroke: currentColor; stroke-width: 2; stroke-linecap: round; stroke-linejoin: round; overflow: visible; }
  .move { transform-box: fill-box; transform-origin: center; }

  .tree { margin-left: 21px; padding-top: 10px; }
  .agent-row { position: relative; padding: 0 0 10px 32px; animation: arrive 0.45s ease-out; }
  .agent-row::before { content: ''; position: absolute; left: 0; top: -10px; bottom: 0; border-left: 2px solid #30363d; }
  .agent-row:last-child::before { bottom: auto; height: 46px; }
  .agent-row::after { content: ''; position: absolute; left: 0; top: 36px; width: 32px; border-top: 2px solid #30363d; }
  .pulse { position: absolute; z-index: 1; left: -3px; top: 33px; width: 8px; height: 8px; border-radius: 50%; background: var(--c); opacity: 0; }

  .agent-card { width: 100%; min-height: 72px; display: flex; align-items: center; gap: 12px; padding: 12px; text-align: left; font: inherit; color: inherit; background: #0d1117; border: 1px solid #30363d; border-radius: 8px; cursor: pointer; }
  .agent-card:hover { border-color: #8b949e; }
  .agent-card:focus-visible { outline: 2px solid #58a6ff; outline-offset: 2px; }
  .open .agent-card { border-color: var(--c); border-radius: 8px 8px 0 0; }
  .body { flex: 1; min-width: 0; }
  .act { display: block; min-height: 1.5em; color: #8b949e; white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
  .verb { color: var(--c); }
  .quiet { color: #d29922; }
  .time { flex: none; font-size: 12px; color: #8b949e; font-variant-numeric: tabular-nums; }

  .agent-detail { display: flex; flex-direction: column; gap: 6px; padding: 12px; border: 1px solid var(--c); border-top: 0; border-radius: 0 0 8px 8px; }
  .log-step { display: grid; grid-template-columns: 64px minmax(0, 1fr); gap: 10px; }
  .log-step > :last-child { overflow-wrap: anywhere; }
  .log-step .verb { color: #8b949e; }
  .log-step.last .verb { color: var(--c); }

  .ended { display: flex; flex-wrap: wrap; gap: 6px; margin-top: 8px; }
  .ended-agent { padding: 2px 10px; font-size: 12px; color: #8b949e; border: 1px solid #30363d; border-radius: 12px; }
  .ended-agent b { color: var(--c); }
  .ended-agent.lost b { color: #d29922; }
  .more { padding: 2px 4px; font: inherit; font-size: 12px; color: #58a6ff; background: none; border: 0; cursor: pointer; }
  .more:hover { text-decoration: underline; }
  .ended-agent.bad, .ended-agent.bad b { color: #f85149; }

  /* The motion says what the agent does; a quiet agent stands still. */
  .live .avatar::after { content: ''; position: absolute; inset: -2px; border-radius: 50%; border: 2px solid var(--c); animation: ring 2s ease-out infinite; }
  .live .pulse { animation: travel 1.8s linear infinite; }
  .live .write .move { animation: write 0.7s ease-in-out infinite alternate; }
  .live .read .move { animation: read 1.6s ease-in-out infinite; }
  .live .run .move { animation: blink 0.9s steps(2) infinite; }
  .live .use .move { animation: turn 3s linear infinite; }
  .live .think .move { animation: think 1.2s ease-in-out infinite; }
  .live .think .move:nth-of-type(2) { animation-delay: 0.2s; }
  .live .think .move:nth-of-type(3) { animation-delay: 0.4s; }
  @keyframes arrive { from { opacity: 0; transform: translateX(-14px); } }
  @keyframes ring { to { transform: scale(1.5); opacity: 0; } }
  @keyframes travel { 0% { transform: translate(0, -40px); opacity: 0; } 15% { opacity: 1; } 55% { transform: translate(0, 0); } 90% { opacity: 1; } 100% { transform: translate(30px, 0); opacity: 0; } }
  @keyframes write { from { transform: translate(-2px, 1px) rotate(-6deg); } to { transform: translate(3px, -1px) rotate(5deg); } }
  @keyframes read { 0%, 100% { transform: translate(-3px, -2px); } 50% { transform: translate(3px, 2px); } }
  @keyframes blink { 50% { opacity: 0; } }
  @keyframes turn { to { transform: rotate(360deg); } }
  @keyframes think { 0%, 60%, 100% { transform: translateY(0); } 30% { transform: translateY(-5px); } }
  @media (prefers-reduced-motion: reduce) {
    .agent-row, .pulse, .avatar::after, .move { animation: none !important; }
  }
</style>
