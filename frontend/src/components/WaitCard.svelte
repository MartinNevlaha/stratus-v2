<script lang="ts">
  import { answerWait, releaseWait } from '$lib/api'
  import { terminalFocus } from '$lib/terminalFocus.svelte'
  import type { Wait } from '$lib/types'

  let { wait }: { wait: Wait } = $props()

  interface Choice { picked: string[]; other: boolean; otherText: string }

  let choices = $state<Choice[]>([])
  let busy = $state(false)
  let error = $state('')

  let questions = $derived(wait.questions ?? [])
  let held = $derived(wait.kind === 'question' && wait.state === 'held')
  // One single-select question: clicking an option answers at once.
  let oneClick = $derived(questions.length === 1 && !questions[0].multiSelect)
  let header = $derived(wait.flow_title || `Relácia ${wait.session_id.slice(0, 8)}`)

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

  // The API reports "<status> <body>"; show the body's message when it is JSON.
  function messageOf(e: unknown): string {
    const text = e instanceof Error ? e.message : String(e)
    const m = text.match(/^\d{3} (\{.*\})\s*$/s)
    if (m) {
      try {
        const body = JSON.parse(m[1]) as { error?: unknown }
        if (typeof body.error === 'string') return body.error
      } catch {
        // not JSON: show the text as it is
      }
    }
    return text
  }

  async function run(action: () => Promise<unknown>) {
    busy = true
    error = ''
    try {
      await action()
    } catch (e) {
      error = messageOf(e)
    } finally {
      busy = false
    }
  }

  const submit = (answers: Record<string, string>) => run(() => answerWait(wait.id, answers))

  function submitAll() {
    submit(Object.fromEntries(questions.map((q, i) => [q.question, answerOf(i)])))
  }

  const release = () => run(() => releaseWait(wait.id))
</script>

<div class="wait-card">
  <div class="wait-header">
    <span class="wait-who">{header}</span>
    {#if wait.terminal_id}
      <button class="link" onclick={() => { terminalFocus.id = wait.terminal_id ?? null }}>Otvoriť terminál</button>
    {/if}
  </div>

  {#if wait.kind === 'permission'}
    <div class="wait-tool">Povolenie: {wait.tool_name}</div>
    {#if wait.detail}<code>{wait.detail}</code>{/if}
    <div class="note">Povoľuje sa v termináli.</div>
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
            {#each q.options as o (o.label)}
              <button class="option" disabled={busy} onclick={() => submit({ [q.question]: o.label })}>
                <span class="o-label">{o.label}</span>
                {#if o.description}<span class="o-desc">{o.description}</span>{/if}
              </button>
            {/each}
            <button class="option other" disabled={busy} onclick={() => setChoice(i, { other: true })}>Iná odpoveď…</button>
          {:else}
            {#each q.options as o (o.label)}
              <label class="choice">
                {#if q.multiSelect}
                  <input type="checkbox" checked={c.picked.includes(o.label)} onchange={() => toggle(i, o.label)} />
                {:else}
                  <input type="radio" name={`${wait.id}-${i}`} checked={!c.other && c.picked[0] === o.label}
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
                <input type="radio" name={`${wait.id}-${i}`} checked={c.other}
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
  .option:disabled, .send:disabled, .link:disabled { opacity: 0.5; cursor: default; }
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
  .error { font-size: 12px; color: #f85149; }
</style>
