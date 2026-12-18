<script lang="ts">
  import { answerWait, decideWait, grantRelease, releaseWait } from '$lib/api'
  import { messageOf } from '$lib/apiMessage'
  import { releaseKindsText, releaseLabel } from '$lib/flow'
  import { pushToast, refreshDashboard } from '$lib/store'
  import { terminalFocus } from '$lib/terminalFocus.svelte'
  import type { Wait } from '$lib/types'

  let { wait }: { wait: Wait } = $props()
  // The same wait can be on screen twice (Overview and the terminal tabs); radio groups need names of their own.
  const uid = $props.id()

  interface Choice { picked: string[]; other: boolean; otherText: string }

  let choices = $state<Choice[]>([])
  let busy = $state(false)
  let error = $state('')

  let questions = $derived(wait.questions ?? [])
  let held = $derived(wait.kind === 'question' && wait.state === 'held')
  // One single-select question: clicking an option answers at once.
  let oneClick = $derived(questions.length === 1 && !questions[0].multiSelect)
  let header = $derived(wait.flow_title || `Relácia ${wait.session_id.slice(0, 8)}`)
  let title = $derived(wait.kind === 'release' ? `${header}: ${releaseKindsText(wait.release_kinds)} v režime bez povolení` : header)

  // A release wait ends without a decision when its hold times out or no window is left; a
  // decision that arrives later finds it no longer held.
  let decideEnded = $state(false)
  let releaseEnded = $derived(wait.kind === 'release' && (wait.state !== 'held' || decideEnded))
  // A permission request for a release command can let the rest of the flow's commands of its kind through.
  let canGrant = $derived(wait.kind === 'permission' && !!wait.release_kind && !!wait.flow_id)
  let granted = $state(false)
  // The server refused a flow decision because the wait has no flow; once and deny still work.
  let flowRefused = $state(false)
  // The card may show only the start of the command, so a grant always names what it covers.
  let grantKind = $derived(`Do konca flow sa povolí: ${releaseLabel(wait.release_kind ?? '')}`)

  function choiceOf(i: number): Choice {
    return choices[i] ?? { picked: [], other: false, otherText: '' }
  }

  function setChoice(i: number, patch: Partial<Choice>) {
    const next = [...choices]
    for (let k = 0; k < questions.length; k++) next[k] = choices[k] ?? { picked: [], other: false, otherText: '' }
    next[i] = { ...next[i], ...patch }
    choices = next
  }

  function answerOf(i: number): string {
    const c = choiceOf(i)
    const extra = c.other ? c.otherText.trim() : ''
    if (!questions[i].multiSelect) return c.other ? extra : (c.picked[0] ?? '')
    const labels = questions[i].options.map(o => o.label).filter(l => c.picked.includes(l))
    return (extra ? [...labels, extra] : labels).join(', ')
  }

  let complete = $derived(questions.length > 0 && questions.every((_, i) => answerOf(i) !== ''))

  function toggle(i: number, label: string) {
    const c = choiceOf(i)
    setChoice(i, { picked: c.picked.includes(label) ? c.picked.filter(l => l !== label) : [...c.picked, label] })
  }

  async function run(action: () => Promise<unknown>) {
    busy = true
    error = ''
    try {
      await action()
      // Stay busy: the card goes away with the next waits_changed refresh, and until then a second click must not send again.
    } catch (e) {
      error = messageOf(e)
      busy = false
    }
  }

  const submit = (answers: Record<string, string>) => run(() => answerWait(wait.id, answers))

  function submitAll() {
    submit(Object.fromEntries(questions.map((q, i) => [q.question, answerOf(i)])))
  }

  const release = () => run(() => releaseWait(wait.id))

  const ONCE_FLOW_ENDED = 'Povolené raz; povolenie do konca flow sa neuložilo, flow už skončil.'
  const ONCE_NOT_SAVED = 'Povolené raz; povolenie do konca flow sa nepodarilo uložiť.'

  // The status of a failed request ("<status> <body>"); 0 when it did not reach the server.
  function statusOf(e: unknown): number {
    const m = (e instanceof Error ? e.message : String(e)).match(/^(\d{3}) /)
    return m ? Number(m[1]) : 0
  }

  async function decide(decision: 'once' | 'flow' | 'deny') {
    busy = true
    error = ''
    try {
      await decideWait(wait.id, decision)
      // Stay busy, like run: the card goes away with the next refresh.
    } catch (e) {
      const msg = messageOf(e)
      const status = statusOf(e)
      if (status === 404 || msg.startsWith('wait is not held')) {
        decideEnded = true
        refreshDashboard()
      } else if (msg.startsWith('the wait belongs to no flow')) {
        error = msg
        flowRefused = true
        busy = false
      } else if (msg.startsWith('the command is allowed once')) {
        // The command went through once, so the card stays busy; the toast outlives the card.
        error = msg.startsWith('the command is allowed once; the flow grant was not saved') ? ONCE_FLOW_ENDED : ONCE_NOT_SAVED
        pushToast('warn', error)
      } else {
        error = msg
        // Only a server failure or a lost connection may go better on a retry.
        busy = status !== 0 && status < 500
      }
    }
  }

  // Only offered when canGrant, so the flow and the kind are set.
  const grant = () => run(async () => { await grantRelease(wait.flow_id!, wait.release_kind!); granted = true })
</script>

<div class="wait-card" class:ended={releaseEnded}>
  <div class="wait-header">
    <span class="wait-who">{title}</span>
    {#if wait.terminal_id}
      <button class="link" onclick={() => { terminalFocus.id = wait.terminal_id ?? null }}>Otvoriť terminál</button>
    {/if}
  </div>

  {#if wait.kind === 'permission'}
    <div class="wait-tool">Povolenie: {wait.tool_name}</div>
    {#if wait.detail}<code>{wait.detail}</code>{/if}
    {#if canGrant}
      {#if granted}
        <div class="granted">Povolené do konca flow</div>
      {:else}
        <div class="actions">
          <button class="send" disabled={busy} onclick={grant}>Povoliť do konca flow</button>
        </div>
        <div class="hint">{grantKind}</div>
      {/if}
      <div class="note">Túto žiadosť povoľ v termináli; ďalšie pôjdu bez pýtania.</div>
    {:else}
      <div class="note">Povoľuje sa v termináli.</div>
    {/if}
  {:else if wait.kind === 'release'}
    {#if wait.release_segments?.length}
      <div class="segments">
        <span>Na schválenie:</span>
        {#each wait.release_segments as segment, i (i)}<code>{segment}</code>{/each}
      </div>
    {/if}
    {#if wait.command}<pre class="command"><code>{wait.command}</code></pre>{/if}
    {#if wait.command_truncated}<div class="note">Príkaz je skrátený.</div>{/if}
    {#if releaseEnded}
      <div class="note">Žiadosť už skončila.</div>
    {:else}
      <div class="actions">
        <button class="send" disabled={busy} onclick={() => decide('once')}>Povoliť raz</button>
        {#if wait.flow_id}
          <button class="send" disabled={busy || flowRefused} onclick={() => decide('flow')}>Povoliť do konca flow</button>
        {/if}
        <button class="deny" disabled={busy} onclick={() => decide('deny')}>Zamietnuť</button>
      </div>
      {#if wait.flow_id}
        <div class="hint">{grantKind}</div>
      {/if}
    {/if}
  {:else}
    {#each questions as q, i (i)}
      {@const c = choiceOf(i)}
      <div class="question">
        <div class="q-head">
          {#if q.header}<span class="chip">{q.header}</span>{/if}
          <span class="q-text">{q.question}</span>
        </div>
        {#if held}
          {#if oneClick}
            {#each q.options as o, j (j)}
              <button class="option" disabled={busy} onclick={() => submit({ [q.question]: o.label })}>
                <span class="o-label">{o.label}</span>
                {#if o.description}<span class="o-desc">{o.description}</span>{/if}
              </button>
            {/each}
            <button class="option other" disabled={busy} onclick={() => setChoice(i, { other: true })}>Iná odpoveď…</button>
          {:else}
            {#each q.options as o, j (j)}
              <label class="choice">
                {#if q.multiSelect}
                  <input type="checkbox" checked={c.picked.includes(o.label)} onchange={() => toggle(i, o.label)} />
                {:else}
                  <input type="radio" name={`${uid}-${i}`} checked={!c.other && c.picked[0] === o.label}
                    onchange={() => setChoice(i, { picked: [o.label], other: false })} />
                {/if}
                <span class="o-label">{o.label}</span>
                {#if o.description}<span class="o-desc">{o.description}</span>{/if}
              </label>
            {/each}
            <label class="choice">
              {#if q.multiSelect}
                <input type="checkbox" checked={c.other} onchange={() => setChoice(i, { other: !c.other })} />
              {:else}
                <input type="radio" name={`${uid}-${i}`} checked={c.other}
                  onchange={() => setChoice(i, { other: true, picked: [] })} />
              {/if}
              <span class="o-label">Iná odpoveď…</span>
            </label>
          {/if}
          {#if c.other}
            <input type="text" class="other-text" aria-label="Iná odpoveď" bind:value={() => c.otherText, v => setChoice(i, { otherText: v })} />
          {/if}
        {/if}
      </div>
    {/each}

    {#if !held}
      <div class="note">Otázka je v termináli.</div>
    {:else}
      <div class="actions">
        {#if !oneClick || choiceOf(0).other}
          <button class="send" disabled={busy || !complete} onclick={submitAll}>Odoslať odpoveď</button>
        {/if}
        <button class="link" disabled={busy} onclick={release}>Odpovedať v termináli</button>
      </div>
    {/if}
  {/if}

  {#if error}<div class="error" role="alert">{error}</div>{/if}
</div>

<style>
  .wait-card { background: #161b22; border: 1px solid #9e6a03; border-radius: 8px; padding: 14px; display: flex; flex-direction: column; gap: 10px; }
  .wait-header { display: flex; align-items: center; justify-content: space-between; gap: 8px; font-size: 14px; font-weight: 600; color: #e6edf3; }
  .wait-tool { font-size: 13px; color: #c9d1d9; }
  .question { display: flex; flex-direction: column; gap: 6px; }
  .q-head { display: flex; align-items: center; gap: 8px; font-size: 13px; color: #c9d1d9; }
  .chip { font-size: 11px; padding: 1px 8px; border-radius: 12px; background: #21262d; color: #8b949e; }
  .option { display: flex; flex-direction: column; align-items: flex-start; gap: 2px; text-align: left; background: #21262d; border: 1px solid #30363d; border-radius: 6px; padding: 6px 10px; color: #c9d1d9; cursor: pointer; font-size: 13px; }
  .option:hover:not(:disabled) { border-color: #58a6ff; }
  .option:disabled, .send:disabled, .deny:disabled, .link:disabled { opacity: 0.5; cursor: default; }
  .wait-card.ended { border-color: #30363d; opacity: 0.6; }
  .deny { padding: 5px 12px; border: 1px solid #f85149; border-radius: 6px; background: none; color: #f85149; font-size: 13px; font-weight: 600; cursor: pointer; }
  .hint { font-size: 12px; color: #8b949e; }
  .granted { font-size: 13px; color: #3fb950; }
  .choice { display: flex; align-items: baseline; gap: 6px; font-size: 13px; color: #c9d1d9; }
  .o-label { font-weight: 600; }
  .o-desc { font-size: 12px; color: #8b949e; font-weight: 400; }
  .other-text { background: #0d1117; border: 1px solid #30363d; border-radius: 6px; padding: 5px 8px; color: #c9d1d9; font-size: 13px; }
  .actions { display: flex; align-items: center; gap: 10px; }
  .send { padding: 5px 12px; border: 1px solid #238636; border-radius: 6px; background: #238636; color: #fff; font-size: 13px; font-weight: 600; cursor: pointer; }
  .link { background: none; border: none; color: #58a6ff; cursor: pointer; font-size: 12px; padding: 0; }
  .link:hover:not(:disabled) { text-decoration: underline; }
  .note { font-size: 12px; color: #d29922; }
  code { background: #21262d; padding: 2px 6px; border-radius: 4px; font-size: 12px; color: #c9d1d9; word-break: break-all; }
  .segments { display: flex; flex-direction: column; align-items: flex-start; gap: 4px; font-size: 12px; color: #c9d1d9; }
  .command { margin: 0; max-height: 240px; overflow: auto; background: #21262d; border-radius: 4px; padding: 6px 8px; white-space: pre-wrap; word-break: break-all; }
  .command code { padding: 0; }
  .error { font-size: 12px; color: #f85149; }
</style>
