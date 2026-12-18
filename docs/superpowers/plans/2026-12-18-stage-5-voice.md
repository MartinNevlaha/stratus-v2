# Stage 5: Voice Mode Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Let the user talk to the Claude session of a Stratus terminal (Vedenie or Koordinátor) by voice in the app window: each spoken sentence is transcribed and sent, answers and Claude's questions are read aloud through an OpenAI-compatible speech endpoint.

**Architecture:** The dashboard (inside the window's iframe) listens continuously while voice mode is on, cuts speech into sentences by volume and silence, transcribes each one through the existing STT proxy, and either answers Claude's open question through the waits API, holds the sentence while a permission prompt is open, or types it into the terminal with Enter. The server records voice sentences in memory, adds a "reply briefly" instruction through a UserPromptSubmit hook, tails the session transcript for the reply text, and sends it to the window, which speaks it through a new server-side speech proxy. A new MCP tool gives the session its agents' state.

**Tech Stack:** Go (net/http, encoding/json), Svelte 5 + TypeScript, Web Audio (ScriptProcessor, AudioContext), Vitest + jsdom, Claude Code hooks and MCP.

**Spec:** `docs/superpowers/specs/2026-12-16-native-app-design.md` §6.13 (Hlasový režim), §6.11 stage 5, §6.12 stage 5, §7 (voice builder items), §8 (WebKitGTK listening and playback, foreign sentence, Slovak voice).

## Global Constraints

- Voice mode exists only for terminals of kind `lead` and `coordinator`; at most one terminal has it on at a time in a dashboard, and in the app window at most one across all projects.
- Turning voice mode off stops every microphone track and closes the capture `AudioContext`.
- A spoken sentence never answers a permission request or a release card; those are decided only in the terminal, on the card by click, or through Remote Control.
- Stratus never types into a terminal on its own: only the user's own spoken sentence, followed by Enter.
- Enter is sent as `"\r"` in a separate terminal write 150 ms after the sentence's text.
- While the window speaks, and for 300 ms after, the microphone input is discarded.
- Config (`.stratus.json`):
  - `stt.api_key` — new, write-only, at most 500 characters;
  - `voice.tts_endpoint` — default `http://localhost:8011`;
  - `voice.tts_model` — default `speaches-ai/piper-sk_SK-lili-medium`;
  - `voice.tts_voice` — default `lili`;
  - `voice.tts_api_key` — write-only, at most 500 characters;
  - `voice.silence_ms` — default `800`, allowed `300`..`3000`.
- Endpoints: `GET`/`PUT /api/config/voice`, `POST /api/voice/speech`, `POST /api/voice/sentences`, `POST /api/voice/prompt`, `GET /api/workflow-agents?session_id=<id>`.
- WebSocket event: `voice_reply` with payload `{session_id, terminal_id, sentence_id, text}`.
- Hook: `stratus hook voice_prompt` on UserPromptSubmit (timeout 5 s), fail-open (not in `strictHooks`).
- MCP tool: `agents_status` with a required `session_id` argument.
- The speech proxy asks the endpoint for `response_format: "wav"`.
- A key never leaves the server: GET answers `has_key`/`tts_has_key` booleans only.
- Tests never open a real microphone, never call a real STT or speech endpoint, and never run `docker`; the smoke keeps its PATH without docker and its fake claude.
- UI copy Slovak, code and commits English; errors wrapped with context; config endpoints answer 400 with a specific message.
- Exact Slovak texts:
  - brief instruction (UserPromptSubmit `additionalContext`): `Táto správa prišla hlasom. Odpovedz krátko, v celých vetách, bez kódu, tabuliek, zoznamov a ciest k súborom, aby sa to dalo počúvať. Keď sa pýta, čo robia agenti, použi nástroj agents_status.`
  - question (held): `Claude sa pýta: {question} Možnosti: {labels joined by ", "}. Odpovedz hlasom.`
  - question (not held, or more than one question): `Claude sa pýta: {question} Možnosti: {labels}. Odpovedz v termináli alebo na karte.`
  - permission: `Claude žiada povolenie: {tool_name} {detail}. Povoliť sa dá len v termináli alebo cez Remote Control.`
  - release card: `Claude žiada súhlas: {detail}. Rozhodni na karte v okne alebo v termináli.`
  - session waiting (no open wait of that session): `Relácia čaká na teba.`
  - flow ended: `Flow „{title}“ skončil.`
  - toggle title: `Hlasový režim`; panel states: `Odoslané`, `Odpoveď na otázku: „{label}“`, `Vlastná odpoveď na otázku`, `Podržané, kým je otvorená žiadosť o povolenie`, `Otázka má viac častí, odpovedz na karte.`, `Neodoslané: terminál nie je pripojený.`; button `Zahodiť`.
  - errors: `Mikrofón sa nepodarilo zapnúť.`, `Prepis zlyhal.`, `Hlas sa nepodarilo prehrať.`, speech proxy upstream failure `Hlas sa nepodarilo vytvoriť ({status}).`

## Decisions

1. **Way 1, in the window** (spec: user's choice). Continuous capture reuses stage 2's path (getUserMedia + ScriptProcessor in the dashboard iframe; MediaRecorder does not work in WebKitGTK). The §8 check of continuous listening and playback is a before-release live check; way 2 (PipeWire in Go) is built only if it fails.
2. **Speech and silence by volume** (spec §7 leaves it to the builder): per-chunk RMS against an adaptive noise floor, no library and no AudioWorklet (WebKitGTK).
3. **Reply = text after the voice sentence**: the server tails the session transcript from its size when the sentence was recorded; the reply is the assistant text after the user message equal to the sentence, ending at the first tool call after some text, at the next user message with text, or at the end of the turn. Text before any text (tool calls first) is skipped. This keeps progress reports between steps silent (§6.12).
4. **The brief instruction is best effort**: the hook matches the prompt text against the session's recorded sentences; a message Claude Code injects mid-turn without UserPromptSubmit is still read, only without the instruction.
5. **Announcements are composed in the window** from events the dashboard already receives (`waits_changed`, `session_state`, `flow_updated`). No model writes them.
6. **Single-question answers only**: a held wait with exactly one question is answered by voice; a wait with more questions keeps the sentence in the panel.
7. **The local container starts only when an endpoint points at it** (spec §6.13): host `localhost`, `127.0.0.1` or `::1` and port `8011`. Today it starts unconditionally.
8. **Voice sentences live in memory** on the server (like waits); nothing is stored in the database.
9. **The speech defaults (Piper Slovak voice) are unverified on this machine**; they are a before-release check and editable in Settings.

## Review Focus

1. **A sentence spoken while a permission prompt is open** must never reach the terminal, even when the waits list is stale: the window also checks `terminalShowsDialog(visibleLines())` before typing (Task 8 test).
2. **The window's own speech picked up by the microphone** must not become a sentence: frames are discarded while speaking and 300 ms after (Task 6 test).
3. **Silence, a cough or a whisper hallucination** must not send anything: an utterance with under 400 ms of speech is dropped, and a transcript that is empty or only punctuation is ignored (Task 6 and Task 8 tests).
4. **A terminal that is disconnected or taken** keeps the sentence in the panel as `Neodoslané: terminál nie je pripojený.` and does not register it (Task 8 test).
5. **An old message with the same text earlier in the transcript** must not be taken as the voice sentence: reading starts at the transcript size when the sentence was recorded (Task 4 test).

---

### Task 1: Voice settings and the local container rule

**Files:**
- Modify: `config/config.go` (STTConfig `APIKey`, new `VoiceConfig`, defaults, validation helper)
- Create: `api/routes_config_voice.go`, `api/routes_config_voice_test.go`
- Modify: `api/server.go` (routes), `api/routes_dashboard.go` (STT proxy reads live config, sends the key)
- Modify: `cmd/stratus/main.go` (start the container only when an endpoint points at it; install the speech model when the speech endpoint does)
- Modify: `frontend/src/lib/api.ts`, `frontend/src/lib/types.ts`, `frontend/src/routes/Settings.svelte` (+ test)

**Interfaces:**
- Produces: `config.VoiceConfig{TTSEndpoint, TTSModel, TTSVoice, TTSAPIKey string; SilenceMS int}` with JSON `tts_endpoint, tts_model, tts_voice, tts_api_key, silence_ms`, in `Config.Voice` (`json:"voice"`); `config.STTConfig.APIKey` (`json:"api_key,omitempty"`); `config.PointsAtLocalSTT(endpoint string) bool`.
- Produces: `GET /api/config/voice` → `{stt:{endpoint, model, language, has_key}, tts:{endpoint, model, voice, has_key}, silence_ms}`; `PUT /api/config/voice` with the same shape where `api_key` / `tts.api_key` are optional write-only strings (absent = keep, present = set, `""` clears).
- Produces: frontend `getVoiceConfig()`, `updateVoiceConfig(body)`.

- [ ] **Step 1: Write the failing tests**
  - `TestVoiceConfig_GetHidesKeys`: with both keys set, the GET body contains `"has_key":true` twice and neither key string.
  - `TestVoiceConfig_PutValidates` (table, each 400 with a message naming the field): an endpoint that is not an absolute http(s) URL or is over 300 characters; an empty model or voice, one over 200 characters or with a newline; a language that is not `""` or two lowercase letters; `silence_ms` 299 or 3001; a key over 500 characters.
  - `TestVoiceConfig_PutKeepsAbsentKeysAndClearsEmpty`: a PUT without `api_key` keeps the stored key; with `"api_key":""` clears it; the file on disk matches.
  - `TestSTTProxy_UsesLiveConfigAndKey`: after a PUT that changes the STT endpoint to an httptest server and sets a key, `POST /api/stt/transcribe` reaches that server with `Authorization: Bearer <key>`.
  - `TestPointsAtLocalSTT`: true for `http://localhost:8011`, `http://127.0.0.1:8011/`, `http://[::1]:8011`; false for `http://localhost:8000`, `http://10.0.0.5:8011`, `""`, `not a url`.
  - `TestServe_StartsContainerOnlyForLocalEndpoint` (cmd/stratus, injectable starter): both endpoints remote → the starter is not called; either local → called once.
  - Settings vitest: the „Hlas“ card shows the loaded values, never a key, shows `Kľúč je uložený` when `has_key`, and saves through `PUT /api/config/voice`; a 400 shows its message.
- [ ] **Step 2: Run them and see them fail** — `go test ./config/ ./api/ ./cmd/stratus/ -run 'Voice|STTProxy|PointsAtLocalSTT|StartsContainer'` and `cd frontend && npx vitest run src/routes/Settings.test.ts`: FAIL (undefined names, missing route).
- [ ] **Step 3: Implement.** The STT handler reads endpoint, model, language and key from `s.cfg` under the config lock at request time (the constructor fields stay only as the initial value). `PointsAtLocalSTT` parses the URL and checks host and port as in Decision 7. In `serve`, call the existing starter only when `PointsAtLocalSTT(cfg.STT.Endpoint) || PointsAtLocalSTT(cfg.Voice.TTSEndpoint)`, and after a start run the existing model install for `cfg.Voice.TTSModel` too when the speech endpoint is local. Settings card title `Hlas`, fields `Prepis: adresa`, `Prepis: model`, `Prepis: jazyk`, `Prepis: kľúč`, `Hlas: adresa`, `Hlas: model`, `Hlas: hlas`, `Hlas: kľúč`, `Pauza na konci vety (ms)`.
- [ ] **Step 4: Run the tests** — same commands: PASS; then `go test ./...`.
- [ ] **Step 5: Commit** `feat(voice): speech and transcription settings, keys kept on the server`.

### Task 2: Speech proxy

**Files:**
- Create: `api/routes_voice.go`, `api/routes_voice_test.go`
- Modify: `api/server.go`, `frontend/src/lib/api.ts` (+ `api.test.ts`)

**Interfaces:**
- Consumes: `s.cfg.Voice` (Task 1).
- Produces: `POST /api/voice/speech` `{text}` → the endpoint's audio bytes with its content type; frontend `speak(text: string): Promise<ArrayBuffer>`.

- [ ] **Step 1: Write the failing tests**
  - `TestVoiceSpeech_ProxiesWithKey`: an httptest upstream receives `POST /v1/audio/speech` with JSON `{model, voice, input, response_format:"wav"}` and `Authorization: Bearer k`; the client gets 200, `audio/wav` and the same bytes.
  - `TestVoiceSpeech_Bounds`: empty or whitespace text → 400; 2001 runes → 400; endpoint, model or voice empty → 503 `Hlas nie je nastavený.`
  - `TestVoiceSpeech_UpstreamError`: upstream 500 → 502 with `Hlas sa nepodarilo vytvoriť (500).`; the body never contains the key.
  - `speak` vitest: posts `{text}` and resolves an ArrayBuffer; a non-OK response rejects with an Error.
- [ ] **Step 2: Run and see them fail.**
- [ ] **Step 3: Implement** with a 60 s client timeout and a 20 MiB response cap (`io.LimitReader`), no retry.
- [ ] **Step 4: Run** the tests and `go test ./api/`: PASS.
- [ ] **Step 5: Commit** `feat(voice): read text aloud through the configured speech endpoint`.

### Task 3: Voice sentences and the brief-answer hook

**Files:**
- Create: `voice/store.go`, `voice/store_test.go` (new package)
- Create: `hooks/voice_prompt.go`, `hooks/voice_prompt_test.go`
- Modify: `api/routes_voice.go` (+ test), `api/server.go`, `cmd/stratus/main.go` (`hookHandlers`), `cmd/stratus/mods/stratus/hooks/hooks.json`, `frontend/src/lib/api.ts`

**Interfaces:**
- Produces: `voice.NewStore(now func() time.Time) *Store`; `(*Store).Add(sessionID, terminalID, text string) Sentence`; `(*Store).MatchPrompt(sessionID, prompt string) bool`; `Sentence{ID, SessionID, TerminalID, Text string; At time.Time}`; `voice.BriefInstruction` (the Global Constraints text).
- Produces: `POST /api/voice/sentences` `{session_id, terminal_id, text}` → 201 `{id}`; `POST /api/voice/prompt` `{session_id, prompt}` → 200 `{voice: bool}`; frontend `recordVoiceSentence(sessionId, terminalId, text): Promise<string>`.

- [ ] **Step 1: Write the failing tests**
  - `TestStore_MatchPromptNormalizesWhitespace`: `Add("s1","t1","Čo robia  agenti?")`; `MatchPrompt("s1"," Čo robia agenti? ")` is true; `MatchPrompt("s2", …)` false; a sentence older than 10 minutes does not match.
  - `TestStore_MatchPromptOnce`: a second match of the same sentence is false (each sentence matches one prompt).
  - `TestVoiceSentences_Bounds`: missing `session_id`, empty text or over 2000 runes → 400.
  - `TestVoicePromptHook_AddsBriefInstruction`: the hook with a matching prompt (httptest server answering `{voice:true}`) returns `hookSpecificOutput.additionalContext` equal to `voice.BriefInstruction`; with `{voice:false}` it returns no context; with the server down it allows with no context.
  - The embedded hooks.json test (where agent_activity/coordinator_stop registrations are checked) also checks `stratus hook voice_prompt` under UserPromptSubmit with `"timeout": 5`.
- [ ] **Step 2: Run and see them fail.**
- [ ] **Step 3: Implement.** The store keeps at most 50 sentences per session and drops those older than 10 minutes on each Add. `voice_prompt` posts to `/api/voice/prompt` with a 2 s client timeout and is skipped for subagent events (agent_id set).
- [ ] **Step 4: Run** the tests, `go test ./...`, and `claude plugin validate cmd/stratus/mods/stratus`.
- [ ] **Step 5: Commit** `feat(voice): record spoken sentences and ask for short answers to them`.

### Task 4: Reading the reply from the transcript

**Files:**
- Create: `voice/reply.go`, `voice/reply_test.go`, `voice/speakable.go`, `voice/speakable_test.go`, `voice/testdata/*.jsonl`
- Modify: `voice/store.go` (tail state), `api/routes_voice.go`, `api/routes_sessions.go` (remember the session's transcript path), tests

**Interfaces:**
- Consumes: `Store` (Task 3); the session event's `transcript_path` and `sessionTranscriptAllowed` (api/routes_sessions.go).
- Produces: `voice.Speakable(markdown string) string`; `voice.Reader` that consumes transcript lines and returns reply texts for a sentence; the server broadcasts WS `voice_reply {session_id, terminal_id, sentence_id, text}`.

- [ ] **Step 1: Write the failing tests**
  - `TestSpeakable` (table): a fenced code block is removed; table lines (`|…|`) are removed; `**bold**`, `# heading`, `- item`, `1. item` become plain text; `[text](url)` becomes `text`; a bare URL is removed; inline code without `/` and up to 30 characters keeps its content, other inline code is removed; lines indented 4+ spaces are removed; whitespace collapses; text over 1500 characters is cut at the last sentence end before 1500.
  - `TestReader_TextAfterSentenceUntilToolCall` (testdata fixture with the real Claude Code line shapes: `type:"user"` with string content, `type:"assistant"` with one content block per line): user line = the sentence, assistant `tool_use`, assistant `text` "Agenti …", assistant `tool_use` → one reply "Agenti …"; the second tool call ends it.
  - `TestReader_EndsAtNextUserMessage`: text, then a user line with text (a task notification), then text → only the first text.
  - `TestReader_IgnoresToolResultUserLines`: user lines that carry only `tool_result` do not end the reply.
  - `TestReader_StartsAtRecordedOffset`: an earlier identical user message before the recorded offset is never matched (Review Focus 5).
  - `TestVoiceReply_Broadcasts`: with a temp transcript under a test projects dir (the allowed-path check made injectable for tests), a recorded sentence, a session event carrying the path, and lines appended after → one `voice_reply` broadcast with the speakable text; nothing is broadcast for a session without sentences.
- [ ] **Step 2: Run and see them fail.**
- [ ] **Step 3: Implement.** On `Add`, remember the transcript size of the session (0 when unknown, then match only user lines with a timestamp at or after the sentence). The server polls the transcript of a session with an open sentence once a second from the remembered offset, reading only complete lines, and stops when every sentence of the session has its reply ended, after 10 minutes, at `session_end`, or when the session's sentences are dropped. Each reply text is broadcast once (dedupe by message id and block index).
- [ ] **Step 4: Run** the tests and `go test -race ./voice/ ./api/`.
- [ ] **Step 5: Commit** `feat(voice): read the answer to a spoken sentence from the session transcript`.

### Task 5: Agents' state for the session (MCP `agents_status`)

**Files:**
- Modify: `api/routes_workflow_agents.go` (+ test): `session_id` filter
- Modify: `mcp/tools.go` (+ test)

**Interfaces:**
- Consumes: `agentOwnerForSession` (api/routes_flows.go:261).
- Produces: `GET /api/workflow-agents?session_id=<id>` → the agents of the session's running flow or active workflow (which includes the Koordinátor's agents), else the agents recorded for that session; MCP `agents_status {session_id}` → plain text, one line per agent.

- [ ] **Step 1: Write the failing tests**
  - `TestListAllAgents_FilterBySessionUsesItsFlow`: two flows with agents; `?session_id=` of a session joined to flow A returns only A's agents, including those started by A's coordinator session.
  - `TestAgentsStatusTool_Lines`: against an httptest API, the tool prints lines like `Implementácia · úloha 3 · beží 4 min · posledný krok: Bash · id: <native id>` and `Kontrola · hotovo · PASS`; with no agents `Žiadni agenti tejto relácie nebežia.`; a missing `session_id` is a tool error.
- [ ] **Step 2: Run and see them fail.**
- [ ] **Step 3: Implement**, reusing the role label and difficulty formatting the agent rows already carry (role_label, tasks, final) and the native agent id the session needs for SendMessage.
- [ ] **Step 4: Run** `go test ./api/ ./mcp/`.
- [ ] **Step 5: Commit** `feat(mcp): agents_status gives a session the state of its agents`.

### Task 6: Listening and speaking in the window

**Files:**
- Modify: `frontend/src/lib/wav.ts` (export `encodeWav`)
- Create: `frontend/src/lib/voice/listener.ts`, `listener.test.ts`, `frontend/src/lib/voice/player.ts`, `player.test.ts`

**Interfaces:**
- Consumes: `speak` (Task 2).
- Produces: `startListener(stream: MediaStream, opts: {silenceMs: number, onUtterance(wav: Blob): void}): Listener` with `Listener{mute(on: boolean): void; level(): number; stop(): Promise<void>}`; `createPlayer(ctx: AudioContext, opts: {onSpeaking(on: boolean): void}): Player` with `Player{say(text: string): void; stop(): void}`.

- [ ] **Step 1: Write the failing tests** (fake AudioContext and ScriptProcessor as in `wav.test.ts`, synthetic 2048-sample frames at 16 kHz)
  - `it("should emit one utterance after speech followed by silenceMs of quiet")`: quiet frames, 1 s of loud frames, 900 ms quiet with silenceMs 800 → one WAV whose length covers the speech plus at least 250 ms of pre-roll.
  - `it("should drop an utterance with under 400 ms of speech")`.
  - `it("should cut an utterance at 30 s")`.
  - `it("should adapt to a steady noise floor")`: steady noise at 0.02 RMS for 2 s, then speech at 0.2 → one utterance; the noise alone → none.
  - `it("should discard frames while muted")`: loud frames while `mute(true)` → no utterance.
  - `it("should stop the tracks and close the context on stop")`.
  - player: `say` twice plays the two decoded buffers in order, one at a time; `onSpeaking(true)` before the first, `onSpeaking(false)` 300 ms after the last ends (fake timers); a failed `speak` calls `onSpeaking(false)` and continues with the next text; `stop()` clears the queue and stops the current source.
- [ ] **Step 2: Run** `cd frontend && npx vitest run src/lib/voice/`: FAIL.
- [ ] **Step 3: Implement.** RMS per frame; speech when RMS > max(0.015, 3 × floor); the floor is an exponential average of quiet frames (α 0.05); 300 ms pre-roll ring buffer; WAV via `encodeWav`. The player decodes with `ctx.decodeAudioData` and plays through `AudioBufferSourceNode`s on the context it was given (created in the user's click, so WebKit does not block it).
- [ ] **Step 4: Run** the tests: PASS.
- [ ] **Step 5: Commit** `feat(voice): listen by volume and silence, speak replies in the window`.

### Task 7: What a sentence does, and what the window announces

**Files:**
- Create: `frontend/src/lib/voice/route.ts`, `route.test.ts`, `frontend/src/lib/voice/match.ts`, `match.test.ts`, `frontend/src/lib/voice/announce.ts`, `announce.test.ts`

**Interfaces:**
- Consumes: `Wait` (types.ts), `terminalShowsDialog` (lib/terminals.ts).
- Produces: `matchOptions(sentence: string, labels: string[], multi: boolean): string[]`; `routeSentence(input: {text, sessionId, waits: Wait[], dialogOnScreen: boolean}): Route` where `Route = {kind:'answer', waitId, answers, label?} | {kind:'hold', reason:'permission'|'multi'} | {kind:'send'} | {kind:'ignore'}`; `announceWait(w: Wait): string`, `announceSessionWaiting(): string`, `announceFlowEnded(title: string): string`.

- [ ] **Step 1: Write the failing tests**
  - `matchOptions`: matching ignores case, diacritics and punctuation; a sentence equal to a label or containing it as whole words matches; `tá druhá`, `možnosť dva`, `dvojka`, `2` pick the second label when the sentence has at most 4 words; two labels named in a single-select sentence → no match; multi-select returns every named label in label order.
  - `routeSentence`: empty or punctuation-only text → `ignore`; an open permission or release wait of the session → `hold/permission`; a question wait of the session that is not held → `hold/permission`; a held wait with two questions → `hold/multi`; a held single question → `answer` with `{[question]: label}` and `label`, or the sentence itself as the answer when nothing matches; `dialogOnScreen` with no wait → `hold/permission`; waits of other sessions are ignored → `send`.
  - `announce*`: each returns the exact Global Constraints text for a held question, a question that is not held, a permission, a release card, a waiting session and an ended flow; `detail` over 120 characters is cut with `…`.
- [ ] **Step 2: Run and see them fail.**
- [ ] **Step 3: Implement** as pure functions; multi-select answers are joined with `", "` as WaitCard joins them.
- [ ] **Step 4: Run** the tests: PASS.
- [ ] **Step 5: Commit** `feat(voice): route a spoken sentence and word the announcements`.

### Task 8: Voice mode on a terminal

**Files:**
- Create: `frontend/src/lib/voice/controller.svelte.ts`, `controller.test.ts`, `frontend/src/components/VoicePanel.svelte`, `VoicePanel.test.ts`
- Modify: `frontend/src/components/TerminalTabs.svelte` (+ test), `frontend/src/components/__mocks__/Terminal.svelte` if needed

**Interfaces:**
- Consumes: Tasks 2, 3, 6, 7; `answerWait`, `listTerminals`, `wsClient`, `terminalRefs[id].sendKeys/visibleLines`, `transcribeAudio`, `getVoiceConfig`.
- Produces: `voiceMode` controller: `start(terminalId)`, `stop()`, `active: string | null`, `entries` (the panel's last 5 sentences with their state); TerminalTabs microphone toggle with title `Hlasový režim` and `aria-pressed`.

- [ ] **Step 1: Write the failing tests** (getUserMedia, AudioContext and fetch stubbed; no real microphone)
  - TerminalTabs: lead and coordinator tabs show the toggle, a shell tab does not; turning it on for tab B turns A off; turning it off stops the stream's tracks.
  - controller: an utterance whose transcript routes to `send` posts `/api/voice/sentences`, calls `sendKeys(text)` and 150 ms later `sendKeys("\r")` (fake timers), and shows `Odoslané`; a held single question is answered through `POST /api/waits/{id}/answer` and shows `Odpoveď na otázku: „…“`; an open permission wait keeps the sentence as `Podržané, kým je otvorená žiadosť o povolenie` with `Zahodiť`, and sends it once the waits of the session are gone; `sendKeys` returning false shows `Neodoslané: terminál nie je pripojený.` and posts nothing; a `voice_reply` for the active terminal is spoken, one for another terminal is not; a new wait of the session is announced once; `session_state` waiting with no open wait of the session is announced; a flow leaving `running` is announced; the active terminal's exit or its session ending turns voice mode off; a transcription error shows `Prepis zlyhal.`, a microphone error `Mikrofón sa nepodarilo zapnúť.`
  - VoicePanel: renders the entries with their texts and states, and `Zahodiť` removes a held entry.
- [ ] **Step 2: Run and see them fail.**
- [ ] **Step 3: Implement.** On the toggle click: `getUserMedia({audio:true})`, a playback `AudioContext` created and resumed in the click, `startListener` with `silence_ms` from `getVoiceConfig`, the player's `onSpeaking` drives `listener.mute`. Before typing, re-check `terminalShowsDialog(ref.visibleLines())` (Review Focus 1). The panel sits under the tab bar for the active voice terminal only.
- [ ] **Step 4: Run** `npx vitest run` and `npm run check` (0 errors).
- [ ] **Step 5: Commit** `feat(voice): voice mode toggle, sentence panel and spoken replies on Claude terminals`.

### Task 9: One voice terminal in the whole window

**Files:**
- Modify: `frontend/src/lib/embed.ts` (+ `embed.test.ts`), `frontend/src/app/App.svelte` (+ `App.test.ts`), `frontend/src/lib/voice/controller.svelte.ts`

**Interfaces:**
- Produces: `APP_MSG.voiceOn` (dashboard → shell, `{type}`), `APP_MSG.voiceOff` (shell → dashboard); `AppChannel.voiceOn(): void` and an `onVoiceOff` callback.

- [ ] **Step 1: Write the failing tests**
  - embed: `voiceOn()` posts `{type: APP_MSG.voiceOn}` to the parent origin; a `voiceOff` message from a loopback parent calls the callback; from another origin it is ignored.
  - App: a `voiceOn` from one project's iframe posts `voiceOff` to every other project iframe and not back to the sender.
  - controller: starting voice mode calls `voiceOn()`; an `onVoiceOff` stops it.
- [ ] **Step 2: Run and see them fail.**
- [ ] **Step 3: Implement** in the existing bridge style (loopback-origin checks unchanged).
- [ ] **Step 4: Run** `npx vitest run src/lib/embed.test.ts src/app/`.
- [ ] **Step 5: Commit** `feat(app): keep voice mode on one terminal across projects`.

### Task 10: Docs and end to end

**Files:**
- Modify: `README.md`, `CLAUDE.md`, `scripts/flow-smoke.sh`

- [ ] **Step 1: Docs.** README: a „Hlasový režim“ section (the toggle, what is sent where, what is spoken, the panel states, that permissions are never given by voice, Settings → Hlas, the container rule) and the new endpoints, hook, WS event and MCP tool; CLAUDE.md: the `voice` package in the package map and `voice_prompt` in the hooks list. Replace README's "press Enter" STT note only where voice mode changes it (dictation stays without Enter).
- [ ] **Step 2: Extend the smoke** (its own server, fake claude, no docker on PATH):
  - `PUT /api/config/voice` with `silence_ms: 100` answers 400; a valid PUT then `GET` shows the values and `has_key` without the key;
  - `POST /api/voice/speech` with an empty speech model answers 503;
  - `POST /api/voice/sentences` for a session, then `stratus hook voice_prompt` with that prompt prints the brief instruction as `additionalContext`, and with another prompt prints none;
  - `GET /api/workflow-agents?session_id=` answers 200 with an `agents` array;
  - `pgrep -f 'stratus serve'` unchanged and no `docker` invoked.
- [ ] **Step 3: Run** `go vet ./...`, `go test -race ./...`, `go build ./...`, `cd frontend && npx vitest run && npm run check`, `bash scripts/flow-smoke.sh` (OK), `claude plugin validate cmd/stratus/mods/stratus`.
- [ ] **Step 4: Commit** `test: check voice settings, sentences and the brief-answer hook end to end`.

## Before release (live checks, not automated)

1. In the window: continuous listening for 10 minutes and playback (§8); if either fails, plan way 2.
2. A sentence typed with the separate `"\r"` is submitted, also while the session works (queued), and UserPromptSubmit fires for it or not (Decision 4).
3. The default Piper Slovak model and voice exist in speaches and sound acceptable; otherwise set others in Settings.
4. A spoken sentence while a permission prompt is open stays in the panel.
