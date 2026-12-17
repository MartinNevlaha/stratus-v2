<script lang="ts">
  import { onMount } from 'svelte'
  import {
    getLLMConfig,
    updateLLMConfig,
    getWikiConfig,
    updateWikiConfig,
    getQuestionsConfig,
    updateQuestionsConfig,
    getReleaseConfig,
    updateReleaseConfig,
    getLanguage,
    setLanguage,
  } from '$lib/api'
  import { messageOf } from '$lib/apiMessage'
  import type { Language, LLMConfig, WikiConfig } from '$lib/types'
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

  // Deploy commands (rule 3), one per line.
  let deployText = $state('')
  let deploySaving = $state(false)
  let deploySaveMsg = $state<string | null>(null)
  let deploySaveError = $state<string | null>(null)

  onMount(async () => {
    try {
      const [llmCfg, wCfg, langRes, qCfg, rCfg] = await Promise.all([
        getLLMConfig(),
        getWikiConfig(),
        getLanguage(),
        getQuestionsConfig(),
        getReleaseConfig(),
      ])
      globalLLM = llmCfg
      wikiCfg = wCfg
      language = langRes.language as Language
      questionWaitSeconds = qCfg.wait_seconds
      deployText = rCfg.deploy_commands.join('\n')
    } catch (e) {
      loadError = 'Failed to load config'
    } finally {
      loading = false
    }
  })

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

  async function saveDeployCommands() {
    deploySaving = true
    deploySaveMsg = null
    deploySaveError = null
    try {
      const commands = deployText.split('\n').map(c => c.trim()).filter(c => c !== '')
      const saved = await updateReleaseConfig({ deploy_commands: commands })
      deployText = saved.deploy_commands.join('\n')
      deploySaveMsg = 'Uložené'
      setTimeout(() => { deploySaveMsg = null }, 3000)
    } catch (e) {
      deploySaveError = messageOf(e) || 'Uloženie zlyhalo'
    } finally {
      deploySaving = false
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
      <h3>Príkazy na nasadenie</h3>
      <p class="section-desc">Stratus sa pred každým z nich opýta (pravidlo 3). Napríklad make release.</p>

      <div class="form-group">
        <label for="deploy-commands">Jeden príkaz na riadok</label>
        <textarea id="deploy-commands" rows="4" bind:value={deployText}></textarea>
      </div>

      <div class="actions">
        <button class="btn-primary" onclick={saveDeployCommands} disabled={deploySaving}>
          {deploySaving ? 'Ukladá sa…' : 'Uložiť'}
        </button>
        {#if deploySaveMsg}
          <span class="ok-msg">{deploySaveMsg}</span>
        {/if}
        {#if deploySaveError}
          <span class="err-msg">{deploySaveError}</span>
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
          <input id="global-model" type="text" placeholder="claude-3-5-haiku, gpt-4o" bind:value={globalLLM.model} />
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
  textarea,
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

  textarea { font-family: ui-monospace, SFMono-Regular, Menlo, monospace; resize: vertical; }

  input:focus,
  textarea:focus,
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
