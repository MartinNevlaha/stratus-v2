<script lang="ts">
  import { onMount } from 'svelte'
  import {
    getLLMConfig,
    updateLLMConfig,
    getWikiConfig,
    updateWikiConfig,
    getQuestionsConfig,
    updateQuestionsConfig,
    getVerifyConfig,
    getCostConfig,
    updateCostConfig,
    updateVerifyConfig,
    getVoiceConfig,
    updateVoiceConfig,
    getLanguage,
    setLanguage,
  } from '$lib/api'
  import { messageOf } from '$lib/apiMessage'
  import type { Language, LLMConfig, VoiceConfig, WikiConfig } from '$lib/types'
  import { appState } from '$lib/store.svelte'
  import VexorIndexStatus from '../components/VexorIndexStatus.svelte'
  import SuperpowersCard from '../components/SuperpowersCard.svelte'

  const emptyLLM = (): LLMConfig => ({
    provider: '',
    model: '',
    api_key: '',
    base_url: '',
    timeout: 0,
    max_tokens: 0,
    temperature: 0,
    max_retries: 0,
    concurrency: 0,
  })

  let globalLLM = $state<LLMConfig>(emptyLLM())
  let globalLLMMsg = $state<string | null>(null)
  let globalLLMError = $state<string | null>(null)
  let globalLLMSaving = $state(false)
  let globalLLMApiKeyChanged = $state(false)

  let loading = $state(true)
  let loadError = $state<string | null>(null)

  let language = $state<Language>('en')
  let langSaving = $state(false)
  let langSaveMsg = $state<string | null>(null)
  let langSaveError = $state<string | null>(null)

  let wikiCfg = $state<WikiConfig>({
    enabled: false,
    ingest_on_event: true,
    max_pages_per_ingest: 20,
    staleness_threshold: 0.7,
    max_page_size_tokens: 4096,
    vault_path: '',
    vault_sync_on_save: true,
    onboarding_depth: 'standard',
    onboarding_max_pages: 20,
  })
  let wikiSaving = $state(false)
  let wikiSaveMsg = $state<string | null>(null)
  let wikiSaveError = $state<string | null>(null)

  let questionWaitSeconds = $state<number | null>(0)
  // An empty field binds to null and a decimal is no whole number of seconds: the server would reject both.
  let questionWaitValid = $derived(Number.isInteger(questionWaitSeconds))
  let questionsSaving = $state(false)
  let questionsSaveMsg = $state<string | null>(null)
  let questionsSaveError = $state<string | null>(null)

  // Verification after the plan: the command the Stop hook runs once all plan tasks are done.
  // Saving stays off until the stored settings were read: the empty fields would be saved as zeros.
  let verifyLoaded = $state(false)
  let costLoaded = $state(false)
  let verifyCommand = $state('')
  let verifyTimeout = $state<number | null>(null)
  // An empty limit means the server's default of 300 s; otherwise it is a whole number from 10 to 1800.
  let verifyValid = $derived(verifyTimeout === null || (Number.isInteger(verifyTimeout) && verifyTimeout >= 10 && verifyTimeout <= 1800))
  let verifySaving = $state(false)
  let verifySaveMsg = $state<string | null>(null)
  let verifySaveError = $state<string | null>(null)

  // Cost guard: thresholds of the alerts; 0 switches an alert off. An empty field binds to null.
  let costSession = $state<number | null>(0)
  let costFlow = $state<number | null>(0)
  let costFiveHour = $state<number | null>(0)
  const costAmountOk = (v: number | null) => v !== null && Number.isFinite(v) && v >= 0 && v <= 10000
  let costValid = $derived(
    costAmountOk(costSession) && costAmountOk(costFlow) &&
    costFiveHour !== null && Number.isInteger(costFiveHour) && costFiveHour >= 0 && costFiveHour <= 100,
  )
  let costSaving = $state(false)
  let costSaveMsg = $state<string | null>(null)
  let costSaveError = $state<string | null>(null)

  // Voice settings. The server never sends a key back; a key typed here is sent once and the field is cleared.
  let voice = $state<VoiceConfig>({
    stt: { endpoint: '', model: '', language: '', has_key: false },
    tts: { endpoint: '', model: '', voice: '', has_key: false },
    silence_ms: 800,
  })
  let sttKey = $state('')
  let ttsKey = $state('')
  let voiceSaving = $state(false)
  let voiceSaveMsg = $state<string | null>(null)
  let voiceSaveError = $state<string | null>(null)

  onMount(async () => {
    void loadVerify() // on its own: the other cards need not wait for it
    void loadCost()
    try {
      const [llmCfg, wCfg, langRes, qCfg, vCfg] = await Promise.all([
        getLLMConfig(),
        getWikiConfig(),
        getLanguage(),
        getQuestionsConfig(),
        getVoiceConfig(),
      ])
      globalLLM = llmCfg
      wikiCfg = wCfg
      language = langRes.language as Language
      questionWaitSeconds = qCfg.wait_seconds
      voice = vCfg
    } catch (e) {
      loadError = 'Failed to load config'
    } finally {
      loading = false
    }
  })

  async function loadVerify() {
    try {
      const v = await getVerifyConfig()
      verifyCommand = v.command
      verifyTimeout = v.timeout_seconds || null
      verifyLoaded = true
    } catch (e) {
      verifySaveError = messageOf(e) || 'Nastavenie overenia sa nenačítalo'
    }
  }

  async function loadCost() {
    try {
      const c = await getCostConfig()
      costSession = c.session_usd
      costFlow = c.flow_usd
      costFiveHour = c.five_hour_percent
      costLoaded = true
    } catch (e) {
      costSaveError = messageOf(e) || 'Nastavenie strážcu nákladov sa nenačítalo'
    }
  }

  async function saveLang() {
    langSaving = true
    langSaveMsg = null
    langSaveError = null
    try {
      const res = await setLanguage(language)
      language = res.language as Language
      appState.language = language
      langSaveMsg = 'Saved successfully'
      setTimeout(() => { langSaveMsg = null }, 3000)
    } catch (e) {
      langSaveError = e instanceof Error ? e.message : 'Save failed'
    } finally {
      langSaving = false
    }
  }

  async function saveWiki() {
    wikiSaving = true
    wikiSaveMsg = null
    wikiSaveError = null
    try {
      wikiCfg = await updateWikiConfig(wikiCfg)
      wikiSaveMsg = 'Saved — vault sync ready immediately'
      setTimeout(() => { wikiSaveMsg = null }, 4000)
    } catch (e) {
      wikiSaveError = e instanceof Error ? e.message : 'Save failed'
    } finally {
      wikiSaving = false
    }
  }

  async function saveQuestions() {
    questionsSaving = true
    questionsSaveMsg = null
    questionsSaveError = null
    try {
      const saved = await updateQuestionsConfig({ wait_seconds: questionWaitSeconds as number })
      questionWaitSeconds = saved.wait_seconds
      questionsSaveMsg = 'Uložené'
      setTimeout(() => { questionsSaveMsg = null }, 3000)
    } catch (e) {
      questionsSaveError = messageOf(e) || 'Uloženie zlyhalo'
    } finally {
      questionsSaving = false
    }
  }

  async function saveVerify() {
    verifySaving = true
    verifySaveMsg = null
    verifySaveError = null
    try {
      const saved = await updateVerifyConfig({ command: verifyCommand, timeout_seconds: verifyTimeout ?? 0 })
      verifyCommand = saved.command
      verifyTimeout = saved.timeout_seconds || null
      verifySaveMsg = 'Uložené'
      setTimeout(() => { verifySaveMsg = null }, 3000)
    } catch (e) {
      verifySaveError = messageOf(e) || 'Uloženie zlyhalo'
    } finally {
      verifySaving = false
    }
  }

  async function saveCost() {
    if (costSession === null || costFlow === null || costFiveHour === null) return
    costSaving = true
    costSaveMsg = null
    costSaveError = null
    try {
      const saved = await updateCostConfig({ session_usd: costSession, flow_usd: costFlow, five_hour_percent: costFiveHour })
      costSession = saved.session_usd
      costFlow = saved.flow_usd
      costFiveHour = saved.five_hour_percent
      costSaveMsg = 'Uložené'
      setTimeout(() => { costSaveMsg = null }, 3000)
    } catch (e) {
      costSaveError = messageOf(e) || 'Uloženie zlyhalo'
    } finally {
      costSaving = false
    }
  }

  // A key field left empty keeps the stored key; a cleared key is sent as ''.
  function keyOf(typed: string, clear: boolean): { api_key?: string } {
    if (clear) return { api_key: '' }
    return typed ? { api_key: typed } : {}
  }

  // Saves the card; clear names the key Zmazať kľúč removes.
  async function saveVoice(clear?: 'stt' | 'tts') {
    voiceSaving = true
    voiceSaveMsg = null
    voiceSaveError = null
    try {
      voice = await updateVoiceConfig({
        stt: {
          endpoint: voice.stt.endpoint,
          model: voice.stt.model,
          language: voice.stt.language,
          ...keyOf(sttKey, clear === 'stt'),
        },
        tts: {
          endpoint: voice.tts.endpoint,
          model: voice.tts.model,
          voice: voice.tts.voice,
          ...keyOf(ttsKey, clear === 'tts'),
        },
        silence_ms: voice.silence_ms,
      })
      sttKey = ''
      ttsKey = ''
      voiceSaveMsg = 'Uložené'
      setTimeout(() => { voiceSaveMsg = null }, 3000)
    } catch (e) {
      voiceSaveError = messageOf(e) || 'Uloženie zlyhalo'
    } finally {
      voiceSaving = false
    }
  }

  async function saveGlobalLLM() {
    globalLLMSaving = true
    globalLLMMsg = null
    globalLLMError = null
    try {
      globalLLM = await updateLLMConfig(globalLLM)
      globalLLMMsg = 'Saved successfully'
      globalLLMApiKeyChanged = false
      setTimeout(() => { globalLLMMsg = null }, 3000)
    } catch (e) {
      globalLLMError = e instanceof Error ? e.message : 'Save failed'
    } finally {
      globalLLMSaving = false
    }
  }
</script>

<div class="settings-root">
  <h2>Settings</h2>

  {#if loading}
    <p class="muted">Loading...</p>
  {:else}
    {#if loadError}
      <p class="err-msg">{loadError}</p>
    {/if}
    <section class="card">
      <h3>General</h3>
      <p class="section-desc">Application-wide preferences.</p>

      <div class="form-row">
        <div class="form-group">
          <label for="output-language">Output Language / Jazyk výstupu</label>
          <select
            id="output-language"
            bind:value={language}
            onchange={saveLang}
            disabled={langSaving}
          >
            <option value="en">English</option>
            <option value="sk">Slovenčina</option>
          </select>
          <span class="hint">Controls the language of LLM-written wiki pages.</span>
        </div>
      </div>

      {#if langSaveMsg}
        <span class="ok-msg">{langSaveMsg}</span>
      {/if}
      {#if langSaveError}
        <span class="err-msg">{langSaveError}</span>
      {/if}
    </section>

    <section class="card">
      <h3>Superpowers</h3>
      <p class="section-desc">
        Stratus vedie flow podľa skillov a súborov pluginu Superpowers; tu vidíš nainštalovanú verziu a môžeš ju aktualizovať.
      </p>
      <SuperpowersCard />
    </section>

    <section class="card">
      <h3>Otázky od Clauda</h3>
      <p class="section-desc">Koľko sekúnd čaká otázka na odpoveď v okne; 0 = hneď do terminálu.</p>

      <div class="form-group">
        <label for="question-wait-seconds">Čakanie na odpoveď (s)</label>
        <input id="question-wait-seconds" type="number" min="0" max="600" bind:value={questionWaitSeconds} />
      </div>

      <div class="actions">
        <button class="btn-primary" onclick={saveQuestions} disabled={questionsSaving || !questionWaitValid}>
          {questionsSaving ? 'Ukladá sa…' : 'Uložiť'}
        </button>
        {#if questionsSaveMsg}
          <span class="ok-msg">{questionsSaveMsg}</span>
        {/if}
        {#if questionsSaveError}
          <span class="err-msg">{questionsSaveError}</span>
        {/if}
      </div>
    </section>

    <section class="card">
      <h3>Overenie po dokončení plánu</h3>
      <p class="section-desc">
        Príkaz, ktorý sa spustí, keď sú hotové všetky úlohy plánu (napríklad testy alebo build).
        Kým zlyháva, Claude nemôže skončiť; najviac 3 zlyhania po sebe. Prázdny príkaz overenie vypne.
      </p>

      <div class="form-group">
        <label for="verify-command">Príkaz</label>
        <input id="verify-command" type="text" maxlength="300" placeholder="go test ./..." bind:value={verifyCommand} />
      </div>
      <div class="form-group">
        <label for="verify-timeout">Limit (s)</label>
        <input id="verify-timeout" type="number" min="10" max="1800" placeholder="300" bind:value={verifyTimeout} />
        <span class="hint">10 až 1800; prázdne = 300.</span>
      </div>

      <div class="actions">
        <button class="btn-primary" onclick={saveVerify} disabled={verifySaving || !verifyValid || !verifyLoaded}>
          {verifySaving ? 'Ukladá sa…' : 'Uložiť'}
        </button>
        {#if verifySaveMsg}
          <span class="ok-msg">{verifySaveMsg}</span>
        {/if}
        {#if verifySaveError}
          <span class="err-msg">{verifySaveError}</span>
        {/if}
      </div>
    </section>

    <section class="card">
      <h3>Strážca nákladov</h3>
      <p class="section-desc">
        Keď cena relácie, cena bežiaceho flowu alebo využitie 5-hodinového okna predplatného prekročí prah,
        Stratus to ukáže v Agentoch a okno pošle upozornenie. 0 = vypnuté.
      </p>

      <div class="form-group">
        <label for="cost-session">Relácia ($)</label>
        <input id="cost-session" type="number" min="0" max="10000" step="any" bind:value={costSession} />
        <span class="hint">0 až 10 000; 0 = vypnuté.</span>
      </div>
      <div class="form-group">
        <label for="cost-flow">Flow ($)</label>
        <input id="cost-flow" type="number" min="0" max="10000" step="any" bind:value={costFlow} />
        <span class="hint">Súčet relácií bežiaceho flowu; 0 = vypnuté.</span>
      </div>
      <div class="form-group">
        <label for="cost-five-hour">5-hodinové okno (%)</label>
        <input id="cost-five-hour" type="number" min="0" max="100" step="1" bind:value={costFiveHour} />
        <span class="hint">0 až 100; 0 = vypnuté.</span>
      </div>

      <div class="actions">
        <button class="btn-primary" onclick={saveCost} disabled={costSaving || !costValid || !costLoaded}>
          {costSaving ? 'Ukladá sa…' : 'Uložiť'}
        </button>
        {#if costSaveMsg}
          <span class="ok-msg">{costSaveMsg}</span>
        {/if}
        {#if costSaveError}
          <span class="err-msg">{costSaveError}</span>
        {/if}
      </div>
    </section>

    <section class="card">
      <h3>Hlas</h3>
      <p class="section-desc">
        Prepis reči a hlas, ktorý číta odpovede nahlas. Kľúč zostane na serveri; okno ho už neukáže.
        Prázdna adresa prepis alebo hlas vypne a zmaže jeho uložený kľúč.
      </p>

      <div class="form-group">
        <label for="voice-stt-endpoint">Prepis: adresa</label>
        <input id="voice-stt-endpoint" type="url" bind:value={voice.stt.endpoint} />
      </div>
      <div class="form-row">
        <div class="form-group">
          <label for="voice-stt-model">Prepis: model</label>
          <input id="voice-stt-model" type="text" bind:value={voice.stt.model} />
        </div>
        <div class="form-group">
          <label for="voice-stt-language">Prepis: jazyk</label>
          <input id="voice-stt-language" type="text" bind:value={voice.stt.language} />
        </div>
      </div>
      <div class="form-group">
        <label for="voice-stt-key">Prepis: kľúč</label>
        <input id="voice-stt-key" type="password" autocomplete="off" bind:value={sttKey} />
        {#if voice.stt.has_key}
          <div class="key-stored">
            <span class="hint">Kľúč je uložený</span>
            <button class="btn-secondary" onclick={() => saveVoice('stt')} disabled={voiceSaving}>Zmazať kľúč</button>
          </div>
        {/if}
      </div>

      <div class="form-group">
        <label for="voice-tts-endpoint">Hlas: adresa</label>
        <input id="voice-tts-endpoint" type="url" bind:value={voice.tts.endpoint} />
      </div>
      <div class="form-row">
        <div class="form-group">
          <label for="voice-tts-model">Hlas: model</label>
          <input id="voice-tts-model" type="text" bind:value={voice.tts.model} />
        </div>
        <div class="form-group">
          <label for="voice-tts-voice">Hlas: hlas</label>
          <input id="voice-tts-voice" type="text" bind:value={voice.tts.voice} />
        </div>
      </div>
      <div class="form-group">
        <label for="voice-tts-key">Hlas: kľúč</label>
        <input id="voice-tts-key" type="password" autocomplete="off" bind:value={ttsKey} />
        {#if voice.tts.has_key}
          <div class="key-stored">
            <span class="hint">Kľúč je uložený</span>
            <button class="btn-secondary" onclick={() => saveVoice('tts')} disabled={voiceSaving}>Zmazať kľúč</button>
          </div>
        {/if}
      </div>

      <div class="form-group">
        <label for="voice-silence-ms">Pauza na konci vety (ms)</label>
        <input id="voice-silence-ms" type="number" min="300" max="3000" bind:value={voice.silence_ms} />
      </div>

      <div class="actions">
        <button class="btn-primary" onclick={() => saveVoice()} disabled={voiceSaving}>
          {voiceSaving ? 'Ukladá sa…' : 'Uložiť'}
        </button>
        {#if voiceSaveMsg}
          <span class="ok-msg">{voiceSaveMsg}</span>
        {/if}
        {#if voiceSaveError}
          <span class="err-msg">{voiceSaveError}</span>
        {/if}
      </div>
    </section>

    <section class="card">
      <h3>Code index (Vexor)</h3>
      <p class="section-desc">
        Vexor indexes the project's code for semantic search. Changed files are reindexed in the background,
        at most once per interval.
      </p>
      <VexorIndexStatus />
    </section>

    <section class="card">
      <h3>Global LLM</h3>
      <p class="section-desc">
        LLM endpoint used by the wiki.
      </p>

      <div class="form-row">
        <div class="form-group">
          <label for="global-provider">Provider</label>
          <select id="global-provider" bind:value={globalLLM.provider}>
            <option value="">— none —</option>
            <option value="zai">zai</option>
            <option value="anthropic">anthropic</option>
            <option value="openai">openai</option>
            <option value="ollama">ollama</option>
            <option value="lmstudio">lmstudio</option>
          </select>
        </div>
        <div class="form-group">
          <label for="global-model">Model</label>
          <input id="global-model" type="text" placeholder="claude-haiku-5-5, gpt-4o" bind:value={globalLLM.model} />
        </div>
      </div>

      <div class="form-group">
        <label for="global-base-url">Base URL</label>
        <input id="global-base-url" type="url" placeholder="https://api.anthropic.com" bind:value={globalLLM.base_url} />
      </div>

      <div class="form-group">
        <label for="global-api-key">API Key</label>
        <input
          id="global-api-key"
          type="password"
          placeholder={globalLLM.api_key === '***' ? '(saved — enter new value to change)' : ''}
          bind:value={globalLLM.api_key}
          oninput={() => { globalLLMApiKeyChanged = true }}
        />
      </div>

      <div class="form-row">
        <div class="form-group">
          <label for="global-timeout">Timeout (s)</label>
          <input id="global-timeout" type="number" min="0" max="600" bind:value={globalLLM.timeout} />
        </div>
        <div class="form-group">
          <label for="global-max-tokens">Max tokens</label>
          <input id="global-max-tokens" type="number" min="0" max="200000" bind:value={globalLLM.max_tokens} />
        </div>
        <div class="form-group">
          <label for="global-context-tokens">Context window (tokens)</label>
          <input id="global-context-tokens" type="number" min="0" max="4194304" step="1" bind:value={globalLLM.context_tokens} />
          <small>0 = unknown. Above 32768 the wiki and onboarding feed the model proportionally more text.</small>
        </div>
        <div class="form-group">
          <label for="global-temperature">Temperature</label>
          <input id="global-temperature" type="number" min="0" max="2" step="0.05" bind:value={globalLLM.temperature} />
        </div>
        <div class="form-group">
          <label for="global-max-retries">Max retries</label>
          <input id="global-max-retries" type="number" min="0" max="10" bind:value={globalLLM.max_retries} />
        </div>
        <div class="form-group">
          <label for="global-concurrency">Concurrency</label>
          <input id="global-concurrency" type="number" min="0" max="100" bind:value={globalLLM.concurrency} />
        </div>
        <div class="form-group">
          <label for="global-min-interval">Min request interval (ms)</label>
          <input id="global-min-interval" type="number" min="0" max="60000" step="500" bind:value={globalLLM.min_request_interval_ms} />
          <small>0 = disabled. Use to stay under provider rate limits (e.g. 3000 = max ~20 req/min).</small>
        </div>
      </div>

      <div class="actions">
        <button class="btn-primary" onclick={saveGlobalLLM} disabled={globalLLMSaving}>
          {globalLLMSaving ? 'Saving...' : 'Save Global LLM'}
        </button>
        {#if globalLLMMsg}
          <span class="ok-msg">{globalLLMMsg}</span>
        {/if}
        {#if globalLLMError}
          <span class="err-msg">{globalLLMError}</span>
        {/if}
      </div>
    </section>

    <section class="card">
      <h3>Wiki — Obsidian Vault</h3>
      <p class="section-desc">
        Export published wiki pages to a local Obsidian vault directory. The path is applied
        immediately — no server restart required. Leave empty to disable vault sync.
      </p>

      <div class="form-group">
        <label for="wiki-vault-path">Vault path (absolute)</label>
        <input
          id="wiki-vault-path"
          type="text"
          placeholder="/home/you/Documents/ObsidianVault"
          bind:value={wikiCfg.vault_path}
        />
        <span class="hint">
          Absolute path. Created if it doesn't exist. Leave empty to disable.
        </span>
      </div>

      <div class="form-group row">
        <label class="checkbox-label">
          <input type="checkbox" bind:checked={wikiCfg.vault_sync_on_save} />
          Auto-sync on wiki page save
        </label>
      </div>

      <div class="form-row">
        <div class="form-group">
          <label for="wiki-max-pages">Max pages per ingest</label>
          <input id="wiki-max-pages" type="number" min="0" max="1000" bind:value={wikiCfg.max_pages_per_ingest} />
        </div>
        <div class="form-group">
          <label for="wiki-staleness">Staleness threshold (0-1)</label>
          <input id="wiki-staleness" type="number" min="0" max="1" step="0.05" bind:value={wikiCfg.staleness_threshold} />
        </div>
      </div>

      <div class="actions">
        <button class="btn-primary" onclick={saveWiki} disabled={wikiSaving}>
          {wikiSaving ? 'Saving...' : 'Save Wiki settings'}
        </button>
        {#if wikiSaveMsg}
          <span class="ok-msg">{wikiSaveMsg}</span>
        {/if}
        {#if wikiSaveError}
          <span class="err-msg">{wikiSaveError}</span>
        {/if}
      </div>
    </section>
  {/if}
</div>

<style>
  .settings-root {
    padding: 24px;
    max-width: 720px;
    color: #c9d1d9;
  }

  h2 {
    font-size: 1.2rem;
    color: #e6edf3;
    margin: 0 0 20px;
  }

  h3 {
    font-size: 0.95rem;
    color: #e6edf3;
    margin: 0 0 4px;
  }

  .section-desc {
    font-size: 0.78rem;
    color: #8b949e;
    margin: 0 0 16px;
    line-height: 1.5;
  }

  .card {
    background: #161b22;
    border: 1px solid #30363d;
    border-radius: 6px;
    padding: 20px;
    margin-bottom: 16px;
  }

  .form-group {
    display: flex;
    flex-direction: column;
    gap: 6px;
    margin-bottom: 14px;
    flex: 1;
  }

  .form-group.row {
    flex-direction: row;
    align-items: center;
  }

  .form-row {
    display: flex;
    gap: 16px;
  }

  label {
    font-size: 0.8rem;
    color: #8b949e;
  }

  .checkbox-label {
    display: flex;
    align-items: center;
    gap: 8px;
    font-size: 0.85rem;
    color: #c9d1d9;
    cursor: pointer;
  }

  input[type="text"],
  input[type="url"],
  input[type="password"],
  input[type="number"],
  select {
    background: #0d1117;
    border: 1px solid #30363d;
    border-radius: 4px;
    color: #c9d1d9;
    padding: 6px 10px;
    font-size: 0.85rem;
    outline: none;
    width: 100%;
    box-sizing: border-box;
  }

  input:focus,
  select:focus {
    border-color: #58a6ff;
  }

  .hint {
    font-size: 0.73rem;
    color: #6e7681;
  }

  .actions {
    display: flex;
    align-items: center;
    gap: 16px;
    margin-top: 8px;
  }

  .btn-primary {
    background: #238636;
    color: #fff;
    border: none;
    border-radius: 6px;
    padding: 8px 20px;
    font-size: 0.85rem;
    cursor: pointer;
  }

  .btn-primary:hover:not(:disabled) { background: #2ea043; }
  .btn-primary:disabled { opacity: 0.5; cursor: default; }

  .key-stored { display: flex; align-items: center; gap: 12px; }

  .btn-secondary {
    background: transparent;
    color: #c9d1d9;
    border: 1px solid #30363d;
    border-radius: 6px;
    padding: 2px 10px;
    font-size: 0.75rem;
    cursor: pointer;
  }

  .btn-secondary:hover:not(:disabled) { border-color: #8b949e; }
  .btn-secondary:disabled { opacity: 0.5; cursor: default; }

  .ok-msg { color: #3fb950; font-size: 0.82rem; }
  .err-msg { color: #f85149; font-size: 0.82rem; }

  .muted { color: #8b949e; font-size: 0.85rem; }

  .tooltip-icon {
    font-size: 0.75rem;
    color: #8b949e;
    cursor: help;
    margin-left: 4px;
  }
</style>
