# Stratus podľa návodov Claude Code — plán

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Stratus vkladá do relácií menej textu a jedno znenie pokynov, drží relácie Vedenia krátke a ich cenu viditeľnú, prijme súbor pustený do terminálu v okne a zbaví sa zastaraných skillov, pravidiel a trás — všetkých 21 krokov schváleného návrhu.

**Architecture:** Statické pokyny idú len cez inštrukcie MCP (podľa `STRATUS_ROLE` a účinnej tabuľky rolí), hook SessionStart nesie len stav. Flow si pamätá záložku a transkript svojho Vedenia, takže nová relácia v tej istej záložke (`/clear`, fork, nové Vedenie s plánom) flow prevezme. Statusline hlási serveru kontext a cenu relácie; z nich žije merač, strážca nákladov aj ponuka novej relácie. Stop hook pripomína plán aj Vedeniu a vie spustiť príkaz `verify`.

**Tech Stack:** Go 1.26 (`net/http`, `os/exec`, SQLite cez `db/`), Svelte 5 + TypeScript + Vitest (jsdom), Wails v3 (`cmd/stratus-app`, vlastný modul), Claude Code 2.1.353 (hooky, MCP, statusline).

**Spec:** `docs/superpowers/specs/2026-12-20-stratus-podla-navodov-claude-code-design.md`

Kroky návrhu a úlohy: P1-1 → 1 · P1-2 → 2 · P1-3 → 3 · P1-4 → 4 · P1-5 → 5, 6 · P2-1 → 7, 8 · P2-2 → 9, 10 · P2-3 → 11 · P2-4 → 12 · P2-5 → 23 · P2-6 → 24 · P3-1 → 13 · P3-2 → 14 · P3-3 → 15 · P3-4 → 16 · P3-5 → 17 · P3-6 → 18 · P3-7 → 7, 19 · R-1 → 20 · R-2 → 21 · R-3 → 22.

## Global Constraints

- Testy: `go test ./...` v koreni repozitára; `cd frontend && npx vitest run && npm run check`; pri zmene v `cmd/stratus-app` aj `make test-app`.
- `cmd/stratus/static/` sa necommituje (zostaví ho release). Žiadny push, zlúčenie, vydanie ani nasadenie.
- Žiadne názvy používateľových projektov v commitnutých súboroch; v testoch `shop`, `/p`, `/home/u`.
- Kód a komentáre po anglicky, texty pre používateľa po slovensky. Chyby v Go obaľ kontextom (`fmt.Errorf("…: %w", err)`).
- Každý endpoint, ktorý mení konfiguráciu, kontroluje rozsahy a pri chybe vráti 400 s konkrétnou správou (`.claude/rules/config-validation.md`); overený parameter sa odovzdá ďalej.
- Vkladaný text strážia rozpočtové testy: inštrukcie MCP najviac **3 800** jednotiek UTF-16 (hranica Claude Code je 4 096), vždy načítané vydávané pravidlá najviac **2 000 B**, `CLAUDE.md` tohto repozitára najviac **8 000 B**. Úloha, ktorá taký text mení, ich nechá zelené a hranice nezvyšuje.
- Repozitár sleduje vlastné kópie toho, čo zapisuje `stratus refresh`. Zmena v `cmd/stratus/rules`, `cmd/stratus/skills`, `cmd/stratus/agents` alebo `cmd/stratus/mods/stratus/hooks/hooks.json` ide v tom istom commite aj do `.claude/rules`, `.claude/skills`, `.claude/agents` a `.claude/skills/stratus/hooks/hooks.json`.
- Hooky ostávajú bez stavu a pri každej chybe prepúšťajú (výnimka `phase_guard`, `agent_guard`); blokujú kódom 2 s dôvodom na stderr.
- Nové stĺpce: DDL v `db/schema.go` aj riadok v `migrations` v `db/db.go`.
- Hranica veľkého kontextu je **200 000** tokenov. Čas v mene Vedenia má formát Go `02.01. 15:04` v miestnom čase.
- `README.md`, `CLAUDE.md` a `docs/architecture.md` upravuje až úloha 24, raz a podľa konečného stavu.

## Review Focus

1. Tlačidlo „Čistý kontext a pokračuj v pláne“ stlačené, kým Vedenie pracuje alebo čaká na povolenie či odpoveď — server odmietne (409) a do terminálu nenapíše nič. (test v úlohe 8)
2. Používateľ povie Vedeniu, aby uprostred plánu prestalo — príde najviac jedna pripomienka; ďalšie zastavenie bez volania nástroja prejde a pripomienky sa dajú na karte vypnúť. (testy v úlohe 9)
3. Pustený súbor má v ceste medzeru, diakritiku, `#`, `%` alebo apostrof, alebo ťahaná vec nie je miestny súbor — cesta príde do shellu ako jeden správne obalený argument, cudzie URI sa nenapíše. (testy v úlohe 1)
4. `stratus refresh` po aktualizácii nájde kópiu zrušeného skillu, ktorú si používateľ upravil — nechá ju a vypíše; zmaže len nezmenené. (test v úlohe 12)
5. Návrat do flowu, ktorého transkript Vedenia Claude Code medzitým zmazal — 409 s kódom `no_transcript`, žiadny terminál, karta ponúkne „Nové Vedenie s plánom“. (testy v úlohe 6)

---

### Task 1: Súbory pustené do terminálu v okne (P1-1)

**Náročnosť:** bežná — dva súbory s logikou a ich testy, rozhodnutia sú dané návrhom

**Files:**
- Modify: `frontend/src/lib/fileDrop.ts`, `frontend/src/components/Terminal.svelte`
- Test: `frontend/src/lib/fileDrop.test.ts`, `frontend/src/components/Terminal.test.ts`

**Interfaces:**
- Consumes: `shellQuote(path)` (`fileDrop.ts`), `appChannel()` (`$lib/embed`; `null` mimo okna), `send('input', { id, data })` a toast `Súbor: <meno>` / `Súbory: N` v `Terminal.svelte`.
- Produces (`fileDrop.ts`):
  - `export function localPathsFromUriList(uriList: string): string[]` — riadky delí podľa `\r\n` aj `\n`, vynechá prázdne a začínajúce `#`; berie len `file:` s hostom `''` alebo `localhost`; cesta je `decodeURIComponent(url.pathname)`; riadok, ktorý sa nedá rozobrať alebo dekódovať, vynechá bez výnimky.
  - `export function hasUriList(dt: { types: readonly string[] } | null | undefined): boolean`
  - `blockStrayFileDrops(win)` ruší `dragover` a `drop` aj pri `hasUriList` (dnes len `Files`).
- `Terminal.svelte`: `onDragOver` prijme `Files` ako dnes a navyše `hasUriList`, keď `appChannel() !== null`. `onDrop`: `files.length > 0` → dnešné nahrávanie; inak v okne `localPathsFromUriList(dt.getData('text/uri-list'))` a pri neprázdnom zozname `send('input', { id, data: paths.map(shellQuote).join(' ') + ' ' })` s toastom ako pri nahraní (meno = posledná časť cesty). Bez nahrávania.

- [ ] **Step 1: Write the failing tests**

```ts
// fileDrop.test.ts — describe('localPathsFromUriList')
it('should decode spaces, diacritics and # when the URI is percent-encoded')
// 'file:///home/u/My%20Pictures/sn%C3%ADmka%20%231.png\r\n' → ['/home/u/My Pictures/snímka #1.png']
it('should keep a literal percent sign when it is encoded as %25')
// 'file:///tmp/100%25.txt' → ['/tmp/100%.txt']
it('should skip comments, blank lines and non-file URIs')
// '# c\r\n\r\nhttps://example.com/a.png\r\nfile:///tmp/a.txt' → ['/tmp/a.txt']
it('should accept localhost and skip other hosts')
// 'file://localhost/tmp/a.txt\nfile://nas/share/b.txt' → ['/tmp/a.txt']
it('should skip a line that cannot be decoded')
// 'file:///tmp/%E0%A4%A\nfile:///tmp/ok.txt' → ['/tmp/ok.txt'], nič nevyhodí

// describe('blockStrayFileDrops')
it('should cancel dragover and drop when the drag carries only text/uri-list')
// dragEvent('dragover', ['text/uri-list','text/html']) → defaultPrevented, dropEffect 'none'

// Terminal.test.ts — vi.mock('$lib/embed') tak, aby appChannel() vracal objekt (v okne) alebo null
it('should type quoted local paths when a uri-list is dropped in the app window')
// drop s types ['text/uri-list'], getData → 'file:///home/u/My%20Pictures/sn%C3%ADmka%20%231.png\r\nfile:///tmp/it\'s.txt'
// sentOfType('input') == [{ id, data: "'/home/u/My Pictures/snímka #1.png' '/tmp/it'\\''s.txt' " }]; fetch sa nevolal
it('should type nothing when the uri-list holds no local file')
// 'https://example.com/a.png' → žiadny input, žiadny toast, default zrušený
it('should not accept a uri-list drag outside the app window')
// appChannel() === null → dragover nie je prijatý terminálom, drop nič nenapíše
it('should still upload when the drag carries Files')
// existujúci test nahrávania ostáva zelený aj v okne
```

- [ ] **Step 2: Run tests to verify they fail**

Run: `cd frontend && npx vitest run src/lib/fileDrop.test.ts src/components/Terminal.test.ts`
Expected: FAIL (`localPathsFromUriList` nie je exportovaná; nové prípady terminálu)

- [ ] **Step 3: Implement the two helpers and the drop path in `Terminal.svelte`**

- [ ] **Step 4: Run tests to verify they pass**

Run: `cd frontend && npx vitest run && npm run check`
Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add frontend/src/lib/fileDrop.ts frontend/src/lib/fileDrop.test.ts frontend/src/components/Terminal.svelte frontend/src/components/Terminal.test.ts
git commit -m "feat(terminal): type the paths of files dropped as text/uri-list in the app window"
```

---

### Task 2: Jedno znenie pokynov — MCP podľa roly, SessionStart len so stavom (P1-2)

**Náročnosť:** bežná — tri balíky, text sa presúva, správanie určujú testy rozpočtu

**Files:**
- Create: `mcp/instructions.go`, `mcp/instructions_test.go`
- Modify: `mcp/server.go` (inštrukcie pri `initialize`), `mcp/runtime.go` (`RegisterToolsForRuntime`), `roles/instruction.go` (zmazať `LeadNote`), `hooks/session_start.go`, `hooks/flow_context.go`
- Test: `mcp/server_test.go`, `hooks/flow_context_test.go`, `hooks/roles_context_test.go`, `hooks/session_start_test.go` (nový)

**Interfaces:**
- Consumes: `roles.Instruction(t roles.Table) string`, `roles.Default()`, `commsInstructions`, `mcpDisabledNotice(dirs)`, `runningFlowLine(f)`, `coordinatorFlowContext()`, `GET /api/roles` → `{"table": roles.Table}`.
- Produces:
  - `func Instructions(role string, t roles.Table) string` (`mcp`): prvá veta dnešných inštrukcií; pre `role != "coordinator"` blok `flowGuide`; potom `roles.Instruction(t)` a `commsInstructions`. `flowGuide` je dnešný text `hooks.flowInstruction` s názvami nástrojov bez predpony `mcp__stratus__`, bez poslednej vety o `/spec` a `/bug`, doplnený o odrážku o `retrieve` z dnešných inštrukcií.
  - `func (s *Server) SetInstructions(fn func() string)` — `initialize` zavolá `fn` raz; bez `fn` vráti `Instructions("", roles.Default())`.
  - `func effectiveTable(c *apiClient) roles.Table` — `GET /api/roles` s limitom 1 s; pri akejkoľvek chybe `roles.Default()`. `RegisterToolsForRuntime` pre Claude Code nastaví `SetInstructions(func() string { return Instructions(os.Getenv("STRATUS_ROLE"), effectiveTable(&apiClient{base: base, http: h})) })`; vetva `codex` nastaví cez `SetInstructions` dnešné `commsInstructions`.
  - `hooks.flowContext(event) string` vracia len riadok bežiaceho flowu alebo `""`; konštanta `flowInstruction` zaniká. `SessionStart` skladá: `mcpDisabledNotice` (ako dnes) · `rolesContext()` len keď je MCP vypnuté a `event.Source` nie je `resume` ani `fork` · riadok flowu (Koordinátor `coordinatorFlowContext()`) · `commsContext`. Prázdne časti sa nevkladajú.

- [ ] **Step 1: Write the failing tests**

```go
// mcp/instructions_test.go
func TestInstructions_FitTheLimit(t *testing.T)
// pre role "", "lead", "coordinator": len(utf16.Encode([]rune(Instructions(role, roles.Default())))) <= 3800
func TestInstructions_LeadGetsTheFlowGuideOnce(t *testing.T)
// Instructions("lead", Default()) obsahuje "flow_start", "flow_approve", "coordinator: true",
// "superpowers:brainstorming", "retrieve"; neobsahuje "mcp__stratus__", "/spec";
// strings.Count(…, "Agenti rolí Stratusu") == 1; strings.Count(…, "Tabuľka (rola") == 1
func TestInstructions_CoordinatorGetsNoFlowStart(t *testing.T)
// Instructions("coordinator", Default()) neobsahuje "flow_start" ani "flow_approve"; obsahuje "Agenti rolí Stratusu"
func TestInstructions_UseTheGivenTable(t *testing.T)
// tabuľka s Implementácia/bežná = opus/low → obsahuje "Implementácia: sonnet/low | opus/low | sonnet/high"
func TestInstructions_AreCalm(t *testing.T)
// regexp `\b(MUST|NEVER|ALWAYS|IMPORTANT)\b` nenájde nič (preber tvrdenia z TestFlowContext_IsCalm)

// mcp/server_test.go
func TestInitialize_AsksTheAPIForTheTable(t *testing.T)
// httptest API vracia tabuľku so zmenenou bunkou → instructions ju obsahujú;
// API nedostupné → obsahujú "Implementácia: sonnet/low | sonnet/medium | sonnet/high"

// hooks/session_start_test.go
func TestSessionStart_WithMCP_CarriesOnlyState(t *testing.T)
// API s bežiacim flowom relácie: Context obsahuje "Your running flow:";
// neobsahuje "Agenti rolí Stratusu", "flow_start", "Tabuľka (rola"
func TestSessionStart_NoFlowNoComms_IsEmpty(t *testing.T)
// API nedostupné, MCP zapnuté → Decision.Context == ""
func TestSessionStart_MCPDisabled_AddsRolesExceptOnResumeAndFork(t *testing.T)
// .claude/settings.json {"disabledMcpjsonServers":["stratus"]}: source startup, clear, compact →
// Context obsahuje "Agenti rolí Stratusu"; source resume, fork → neobsahuje
```

Existujúce testy prispôsob novému rozdeleniu: `TestFlowContext_InstructionAndRunningFlow`, `TestFlowContext_NoAPI`, `TestFlowContext_MentionsApprovalAndDifficulty` (tvrdenia o texte pokynov presuň na `Instructions("", …)`), `TestSessionStart_IncludesRolesOnCompact` (nahrádza ho test s vypnutým MCP), `TestInitialize_GivesRoleInstruction`.

- [ ] **Step 2: Run tests to verify they fail**

Run: `go test ./mcp/ ./hooks/ ./roles/ -run 'TestInstructions|TestInitialize|TestSessionStart|TestFlowContext' -v`
Expected: FAIL (build: `undefined: Instructions`)

- [ ] **Step 3: Implement `mcp/instructions.go`, wire `initialize`, strip the static text from the hook, delete `roles.LeadNote`**

- [ ] **Step 4: Run the suite**

Run: `go test ./... && go vet ./mcp/ ./hooks/ ./roles/`
Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add mcp/ roles/instruction.go roles/instruction_test.go hooks/session_start.go hooks/session_start_test.go hooks/flow_context.go hooks/flow_context_test.go hooks/roles_context_test.go
git commit -m "refactor(instructions): static guidance only in the MCP instructions, SessionStart carries state"
```

---

### Task 3: Pravidlá bez rozporov a s `paths:` (P1-3)

**Náročnosť:** bežná — texty a jeden test, ale v dvoch stromoch a s odkazmi z iných súborov

**Files:**
- Delete: `cmd/stratus/rules/error-handling.md`, `cmd/stratus/rules/review-verdict-format.md`, `cmd/stratus/rules/tdd-requirements.md` a ich kópie v `.claude/rules/`
- Create: `cmd/stratus/rules/go.md`, `cmd/stratus/rules/python.md`, `cmd/stratus/rules/typescript.md` a kópie v `.claude/rules/`
- Modify: `cmd/stratus/rules/karpathy-principles.md` (+ kópia), `api/routes_workflow_agents.go` (komentár pri `parseReviewVerdict` odkáže na `kontrola.md`), `cmd/stratus/skills/sync-stratus/SKILL.md` (+ kópia; zoznam pravidiel)
- Test: `cmd/stratus/assets_test.go`

**Interfaces:**
- Produces (obsah):
  - `karpathy-principles.md`: štyri zásady, každá jednou až dvoma vetami v pokojnom tóne; bez sekcie „Enforcement“, bez viet o tom, čo má hlásiť Kontrola.
  - `go.md` (`paths:` `"**/*.go"`): chyby obaľ kontextom cez `%w`; očakávané stavy ako sentinel a `errors.Is`; názvy testov `Test<Function>_<Scenario>`.
  - `python.md` (`"**/*.py"`): konkrétne typy výnimiek, žiadne holé `except`; `test_<function>_<scenario>_<expected>`.
  - `typescript.md` (`"**/*.ts"`, `"**/*.tsx"`, `"**/*.svelte"`): typované chyby, zúženie v `catch`, neznáme chyby posuň ďalej; `describe("<function>")` → `it("should <expected> when <scenario>")`.
  - Frontmatter pravidla s cestami: `---\npaths:\n  - "<glob>"\n---`.

- [ ] **Step 1: Write the failing tests** (`cmd/stratus/assets_test.go`, nad `rulesFS`)

```go
func TestRules_AlwaysLoadedBudget(t *testing.T)
// súčet bajtov pravidiel, ktorých frontmatter nemá "paths:", je <= 2000
func TestRules_LanguageRulesAreScoped(t *testing.T)
// rules/go.md, rules/python.md, rules/typescript.md začínajú "---\npaths:\n"
func TestRules_AreCalm(t *testing.T)
// žiadne pravidlo neobsahuje regexp `\b(MUST|NEVER|ALWAYS)\b`
func TestRules_LeaveTheReviewToKontrola(t *testing.T)
// žiadne pravidlo neobsahuje "kontrola", "[must_fix]" ani "Verdict:"
func TestRules_RemovedFilesAreNotShipped(t *testing.T)
// shippedAssets() nemá rules/error-handling.md, rules/review-verdict-format.md, rules/tdd-requirements.md
```

- [ ] **Step 2: Run tests to verify they fail**

Run: `go test ./cmd/stratus/ -run TestRules_ -v`
Expected: FAIL (rozpočet 6 249 B > 2 000; chýbajú súbory jazykov)

- [ ] **Step 3: Rewrite the rules, copy them to `.claude/rules/`, fix the two references**

Over, že verdikt ostal opísaný v `cmd/stratus/agents/kontrola.md` a v `cmd/stratus/skills/code-review/SKILL.md`; ak niektorý odkazuje na zmazané pravidlo, nahraď odkaz priamym opisom formátu.

- [ ] **Step 4: Run the suite and compare the copies**

Run: `go test ./cmd/stratus/ ./api/ && for f in karpathy-principles go python typescript; do diff cmd/stratus/rules/$f.md .claude/rules/$f.md; done`
Expected: PASS, `diff` bez výstupu

- [ ] **Step 5: Commit**

```bash
git add -A cmd/stratus/rules .claude/rules cmd/stratus/assets_test.go api/routes_workflow_agents.go cmd/stratus/skills/sync-stratus .claude/skills/sync-stratus
git commit -m "refactor(rules): one short always-loaded principles file, language rules scoped by paths"
```

---

### Task 4: Meno Vedenia jedinečné v čase (P1-4)

**Náročnosť:** bežná — tri súbory v dvoch balíkoch, meno je adresa pre Koordinátora

**Files:**
- Modify: `terminal/meta.go` (`CreateOptions`, `Info`, sidecar), `api/routes_terminals.go` (`leadName`, `leadOptions`), `api/routes_coordinator.go` (`leadSessionName`), `api/server.go` (`now`)
- Test: `terminal/kinds_test.go`, `api/routes_terminals_test.go`, `api/routes_coordinator_test.go`

**Interfaces:**
- Produces:
  - `terminal.CreateOptions.SessionName string`; `terminal.Info.SessionName string` (`json:"session_name,omitempty"`), uložené v sidecare.
  - `Server.now func() time.Time` (testovací šev; `nil` = `time.Now`).
  - `func (s *Server) leadName(label string, at time.Time) string` → `label + " · " + filepath.Base(s.projectRoot) + " · " + at.Format("02.01. 15:04")`.
  - `leadOptions` dá to isté meno do `--remote-control`, `--name` a `opts.SessionName`.
  - `leadSessionName(sessionID)` vráti `Info.SessionName` živej záložky Vedenia; keď je prázdne (terminál staršieho servera), dnešné `label · projekt`.

- [ ] **Step 1: Write the failing tests**

```go
func TestLeadName_HasLabelProjectAndStartTime(t *testing.T)
// projectRoot "/p/shop": leadName("Vedenie 2", time.Date(2026,12,20,14,5,0,0,time.Local)) == "Vedenie 2 · shop · 20.12. 14:05"
func TestHandleCreateTerminal_LeadStoresItsSessionName(t *testing.T)
// s.now = pevný čas; opts.SessionName == "Vedenie · shop · 20.12. 14:05" a tá istá hodnota nasleduje
// v opts.Command za "--name" aj za "--remote-control"
func TestLeadSessionName_UsesTheStoredName(t *testing.T)
// živý terminál Vedenia so SessionName "Vedenie · shop · 20.12. 14:05" a jeho relácia → to isté meno
func TestLeadSessionName_FallsBackForTerminalsWithoutAName(t *testing.T)
// SessionName "" → "Vedenie · shop"
func TestSidecar_KeepsSessionName(t *testing.T)   // terminal: zápis a čítanie sidecaru vráti SessionName
```

Uprav `TestLeadCommand_*`, `TestHandleCreateTerminal_LeadPassesCommandUnsetAndMeta` a `TestHandleTerminalPreflight_NamesNextLeadAndWarnings` na nový tvar mena (s pevným `s.now`).

- [ ] **Step 2: Run tests to verify they fail**

Run: `go test ./api/ ./terminal/ -run 'TestLeadName|TestLeadSessionName|TestSidecar_KeepsSessionName|TestHandleCreateTerminal_Lead' -v`
Expected: FAIL (build: `opts.SessionName`, podpis `leadName`)

- [ ] **Step 3: Implement the stored name**

- [ ] **Step 4: Run the suite**

Run: `go test ./api/ ./terminal/ ./cmd/stratus/`
Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add terminal/meta.go terminal/kinds_test.go api/routes_terminals.go api/routes_terminals_test.go api/routes_coordinator.go api/routes_coordinator_test.go api/server.go
git commit -m "feat(terminals): name each Vedenie session with its start time and store the name"
```

---

### Task 5: Flow ide za záložkou Vedenia (základ P1-5 a P2-1)

**Náročnosť:** náročná — poradie súbežných hookov, zmena vlastníka flowu a idempotencia

**Files:**
- Modify: `flow/flow.go` (`LeadTerminal`, `LeadTranscript`), `flow/tracker.go`, `api/routes_sessions.go`, `hooks/agent_activity.go` (`source`), `hooks/session_start.go`, `cmd/stratus/mods/stratus/hooks/hooks.json` a `.claude/skills/stratus/hooks/hooks.json` (SessionStart má len `session_start`)
- Create: `api/routes_flow_lead.go`
- Test: `flow/tracker_test.go`, `api/routes_flow_lead_test.go`, `hooks/session_start_test.go`, `hooks/agent_activity_test.go`, `cmd/stratus/writehooks_test.go`

**Interfaces:**
- Consumes: `Tracker.RunningForSession(sessionID)`, `sessionTranscriptAllowed(path)`, `terminalControl.List()`, `AgentActivity(event)`.
- Produces:
  - `Flow.LeadTerminal string` (`json:"lead_terminal,omitempty"`), `Flow.LeadTranscript string` (`json:"lead_transcript,omitempty"`).
  - `func (t *Tracker) NoteLead(flowID, terminalID, transcript string) (*Flow, error)` — zapíše neprázdne hodnoty, ktoré sa líšia; bez zmeny neukladá; bez záznamu v histórii.
  - `func (t *Tracker) HandOverLead(flowID, sessionID, transcript string) (*Flow, error)` — len bežiaci flow; keď `LeadSession == sessionID`, nič nemení; inak nastaví `LeadSession`, `LeadTranscript`, pripojí reláciu a pridá históriu `Vedenie pokračuje v novej relácii.` (autor `stratus`). Schválenie plánu ostáva.
  - `func (t *Tracker) RunningLedFrom(terminalID string) (*Flow, error)` — bežiaci flow s `LeadTerminal == terminalID`, pri viacerých najnovší, inak `nil`.
  - `sessionEventInput.Source string` (`json:"source"`); hook ho posiela pri SessionStart.
  - `func (s *Server) followLead(in sessionEventInput)` — volá ho `handleSessionEvent` po `ApplySessionEvent` pri udalostiach `session_start` a `stop` hlavného vlákna (`AgentID == ""`) s neprázdnym `TerminalID`:
    1. `session_start` so `Source` `startup`, `clear` alebo `fork` v termináli druhu `lead`: ak `RunningLedFrom(TerminalID)` vráti flow s iným `LeadSession`, zavolá `HandOverLead`.
    2. Ak je relácia `LeadSession` svojho bežiaceho flowu, zavolá `NoteLead(f.ID, TerminalID, transcript)`; `transcript` len keď ho `sessionTranscriptAllowed` povolí.
  - `hooks.SessionStart` najprv zavolá `AgentActivity(event)` (ohlási reláciu), až potom číta riadok flowu.

- [ ] **Step 1: Write the failing tests**

```go
// flow/tracker_test.go
func TestHandOverLead_MovesTheLeadAndKeepsTheApproval(t *testing.T)
// flow s LeadSession "s1" a schválením → HandOverLead(id,"s2","/t/s2.jsonl"): LeadSession "s2",
// Sessions obsahuje s1 aj s2, Approval nezmenené, posledná história "Vedenie pokračuje v novej relácii."
func TestHandOverLead_SameSessionChangesNothing(t *testing.T)   // UpdatedAt aj dĺžka History rovnaké
func TestHandOverLead_EndedFlowIsAnError(t *testing.T)
func TestNoteLead_SavesOnlyOnChange(t *testing.T)               // druhé rovnaké volanie nemení UpdatedAt
func TestRunningLedFrom_FindsTheRunningFlowOfTheTab(t *testing.T) // skončený flow s tou istou záložkou sa neráta

// api/routes_flow_lead_test.go — flow s LeadSession "s1"; falošné terminály: "t1" druhu lead, "sh" druhu shell
func TestSessionEvent_StopOfTheLeadRecordsTabAndTranscript(t *testing.T)
// POST stop {s1, t1, transcript_path povolený} → flow.lead_terminal "t1", lead_transcript = cesta
func TestSessionEvent_ClearInTheLeadTabHandsTheFlowOver(t *testing.T)
// potom POST session_start {s2, t1, source "clear"} → lead_session "s2"
func TestSessionEvent_ForkAndStartupHandOverToo(t *testing.T)    // source "fork", "startup"
func TestSessionEvent_ResumeAndCompactDoNotHandOver(t *testing.T) // source "resume", "compact" s inou reláciou
func TestSessionEvent_ShellTabDoesNotHandOver(t *testing.T)      // lead_terminal "sh" → session_start clear nič nemení
func TestSessionEvent_DuplicateStartIsIdempotent(t *testing.T)   // ten istý session_start dvakrát → jeden záznam histórie
func TestSessionEvent_AfterHandoverImplementSkillStaysInTheFlow(t *testing.T)
// po odovzdaní POST /api/flows/observe: s2 spúšťa superpowers:subagent-driven-development bez cesty k plánu →
// stále jeden bežiaci flow (nevznikne nový bez schválenia)

// hooks
func TestSessionEvent_StartCarriesTheSource(t *testing.T)        // sessionEvent(SessionStart, Source "clear")["source"] == "clear"
func TestSessionStart_ReportsTheSessionBeforeReadingTheFlow(t *testing.T)
// falošné API zapisuje poradie: POST /api/claude-sessions/events príde pred GET /api/flows

// cmd/stratus/writehooks_test.go
func TestHooksJSON_SessionStartIsOneProcess(t *testing.T)        // SessionStart má jediný príkaz "stratus hook session_start"
```

- [ ] **Step 2: Run tests to verify they fail**

Run: `go test ./flow/ ./api/ ./hooks/ ./cmd/stratus/ -run 'HandOverLead|NoteLead|RunningLedFrom|TestSessionEvent_|TestSessionStart_Reports|TestHooksJSON_SessionStart' -v`
Expected: FAIL (build: `undefined: HandOverLead`)

- [ ] **Step 3: Implement the tracker methods, `followLead`, the `source` field and the hook order; update both `hooks.json` copies**

- [ ] **Step 4: Run the suite**

Run: `go test ./... && diff cmd/stratus/mods/stratus/hooks/hooks.json .claude/skills/stratus/hooks/hooks.json`
Expected: PASS, `diff` bez výstupu

- [ ] **Step 5: Commit**

```bash
git add flow/flow.go flow/tracker.go flow/tracker_test.go api/routes_flow_lead.go api/routes_flow_lead_test.go api/routes_sessions.go hooks/agent_activity.go hooks/agent_activity_test.go hooks/session_start.go hooks/session_start_test.go cmd/stratus/mods/stratus/hooks/hooks.json .claude/skills/stratus/hooks/hooks.json cmd/stratus/writehooks_test.go
git commit -m "feat(flow): a new session in the lead's tab takes over the running flow"
```

---

### Task 6: „Pokračovať vo flowe“ — transkript, fork, režim a nové Vedenie s plánom (P1-5)

**Náročnosť:** bežná — rozšírenie existujúceho handlera, jeden nový endpoint a karta podľa vzoru

**Files:**
- Modify: `api/routes_flow_resume.go`, `api/routes_flow_lead.go`, `api/routes_flows.go` (registrácia trás), `frontend/src/lib/api.ts`, `frontend/src/lib/types.ts`, `frontend/src/components/FlowCard.svelte`
- Test: `api/routes_flow_resume_test.go`, `api/routes_flow_lead_test.go`, `frontend/src/components/FlowCard.test.ts`

**Interfaces:**
- Consumes: `Flow.LeadTranscript`, `Tracker.NoteLead`, `followLead` (úloha 5), `leadOptions`, odmietnutia a `outside` z `handleResumeFlow`.
- Produces:
  - `GET /api/flows/{id}/lead` → `{"session_id","running": bool,"terminal_id","label","transcript": "ok"|"missing"|"unknown"}` (`unknown` = flow cestu nepozná; `missing` = súbor neexistuje).
  - `POST /api/flows/{id}/resume`: pri `missing` 409 `{"code":"no_transcript","error":"Prepis relácie Vedenia už neexistuje (Claude Code ho po čase maže). Začni nové Vedenie s plánom."}` a žiadny terminál; s `force` pridá `--fork-session`; príkaz neobsahuje `--permission-mode`, iba ak je režim bunky Vedenia `bypassPermissions`; po vzniku terminálu `NoteLead(f.ID, terminalID, "")`.
  - `POST /api/flows/{id}/lead` → 201 `{"terminal_id","label","warnings"}`: terminál Vedenia s `FlowID`, posledný argument príkazu je `continuePrompt`; potom `NoteLead`. 409: `flow už skončil`; `Vedenie už beží v záložke „<label>“`; `flow nemá plán, s ktorým sa dá pokračovať`; `terminály nie sú k dispozícii`.
  - `func continuePrompt(f *flow.Flow, root string) string` — jeden riadok: `Pokračuj vo flowe „<title>“ (id <id>). Plán: <plan_rel>.` + pri ledgeri ` Záznam SDD: <cesta voči root>.` + pri platnom schválení ` Použi superpowers:subagent-driven-development a pokračuj prvou nedokončenou úlohou.`, inak ` Plán ešte nie je schválený: dokonči ho a požiadaj o schválenie cez flow_approve.`
  - Frontend: `getFlowLead(id)`, `startFlowLead(id)`; karta bez bežiaceho Vedenia načíta `lead` raz. Pri `missing` ukáže `Prepis relácie Vedenia už neexistuje.` a tlačidlo `Nové Vedenie s plánom` namiesto `Pokračovať vo flowe`; to isté po odpovedi s kódom `no_transcript`.

- [ ] **Step 1: Write the failing tests**

```go
func TestResumeFlow_MissingTranscriptIs409NoTranscript(t *testing.T)
// LeadTranscript = neexistujúca cesta v t.TempDir() → 409, code "no_transcript", presný text; CreateWith sa nevolal
func TestResumeFlow_UnknownTranscriptStillResumes(t *testing.T)      // LeadTranscript "" → 201
func TestResumeFlow_ForceForksTheSession(t *testing.T)               // príkaz obsahuje "--resume", <id>, "--fork-session"
func TestResumeFlow_WithoutForceDoesNotFork(t *testing.T)
func TestResumeFlow_KeepsTheStoredPermissionMode(t *testing.T)
// bunka Vedenia mode "auto" → príkaz nemá "--permission-mode"; mode "bypassPermissions" → má "--permission-mode","bypassPermissions"
func TestResumeFlow_PointsTheFlowAtTheNewTab(t *testing.T)           // flow.lead_terminal == terminal_id z odpovede
func TestFlowLead_ReportsTranscriptState(t *testing.T)               // ok / missing / unknown; running true s label živej záložky
func TestStartFlowLead_OpensLeadWithThePlanPrompt(t *testing.T)
// flow „Košík“ (id kosik), plán docs/superpowers/plans/p.md, ledger <root>/.superpowers/sdd/progress.md, schválený →
// posledný argument == "Pokračuj vo flowe „Košík“ (id kosik). Plán: docs/superpowers/plans/p.md. Záznam SDD: .superpowers/sdd/progress.md. Použi superpowers:subagent-driven-development a pokračuj prvou nedokončenou úlohou."
func TestStartFlowLead_UnapprovedPlanSaysSo(t *testing.T)            // končí "…požiadaj o schválenie cez flow_approve."
func TestStartFlowLead_Refusals(t *testing.T)                        // štyri 409 s presnými textami
func TestStartFlowLead_NewSessionBecomesTheLead(t *testing.T)
// po POST lead: POST session_start {s9, <terminal_id>, source "startup"} → lead_session "s9"
```

```ts
// FlowCard.test.ts
it('should offer a fresh lead when the transcript is missing')        // lead.transcript 'missing' → text + „Nové Vedenie s plánom“, bez „Pokračovať vo flowe“
it('should switch to the fresh lead offer when resume answers no_transcript')
it('should show the server message when starting a fresh lead fails')  // 409 → text chyby bez „409“
```

- [ ] **Step 2: Run tests to verify they fail**

Run: `go test ./api/ -run 'TestResumeFlow|TestFlowLead|TestStartFlowLead' -v; cd frontend && npx vitest run src/components/FlowCard.test.ts`
Expected: FAIL (404 pre nové trasy, chýbajúce `--fork-session`)

- [ ] **Step 3: Implement the two routes, the resume changes and the card**

- [ ] **Step 4: Run the suites**

Run: `go test ./... && cd frontend && npx vitest run && npm run check`
Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add api/routes_flow_resume.go api/routes_flow_resume_test.go api/routes_flow_lead.go api/routes_flow_lead_test.go api/routes_flows.go frontend/src/lib/api.ts frontend/src/lib/types.ts frontend/src/components/FlowCard.svelte frontend/src/components/FlowCard.test.ts
git commit -m "fix(flows): check the lead's transcript before resuming, fork a forced resume, offer a fresh lead"
```

---

### Task 7: Merač relácie zo statusline — kontext a cena (P2-1, P3-7)

**Náročnosť:** bežná — nový endpoint a stĺpce podľa existujúcich vzorov, statusline a dva komponenty

**Files:**
- Modify: `db/schema.go`, `db/db.go` (`migrations`), `db/claude_sessions.go`, `db/session_usage.go`, `api/routes_sessions.go`, `api/routes_usage.go`, `cmd/stratus/statusline.go`, `frontend/src/lib/types.ts`, `frontend/src/lib/terminals.ts` (`SessionInfo`), `frontend/src/components/LiveSessions.svelte`, `frontend/src/components/TerminalTabs.svelte`, `frontend/src/components/UsageTable.svelte`
- Create: `frontend/src/lib/meter.ts`, `frontend/src/lib/meter.test.ts`
- Test: `db/claude_sessions_test.go`, `db/session_usage_test.go`, `api/routes_sessions_test.go`, `api/routes_usage_test.go`, `cmd/stratus/statusline_test.go`, `frontend/src/components/LiveSessions.test.ts`, `frontend/src/components/UsageTable.test.ts`

**Interfaces:**
- Produces:
  - Stĺpce `claude_sessions.context_tokens INTEGER`, `context_size INTEGER`, `cost_usd REAL`; `session_usage.context_tokens INTEGER`, `cost_usd REAL` (všetky `NOT NULL DEFAULT 0`).
  - `db.ClaudeSession` + `ContextTokens int` (`context_tokens`), `ContextSize int` (`context_size`), `CostUSD float64` (`cost_usd`); `db.SessionUsageRow` + `ContextTokens int`, `CostUSD float64`.
  - `type SessionMeter struct { SessionID string; ContextTokens, ContextSize int; CostUSD float64 }`
  - `func (d *DB) SetSessionMeter(m SessionMeter, now time.Time) (ClaudeSession, bool, error)` — mení len existujúci riadok; cena sa ukladá ako väčšia z uloženej a ohlásenej; `false`, keď sa nič nezmenilo alebo reláciu nepozná.
  - `func (d *DB) SessionContextTokens(sessionID string) (int, error)` — zo živej relácie, inak zo `session_usage`, inak 0.
  - `POST /api/claude-sessions/meter` telo `{"session_id","context_tokens","context_size","cost_usd"}` → 200 `{"changed": bool}`; 400 pri prázdnom `session_id`, `context_tokens` alebo `context_size` mimo 0–10 000 000, `cost_usd` mimo 0–100 000. Pri zmene vysiela `session_state`.
  - `keepSessionUsage` kopíruje `ContextTokens` a `CostUSD` z riadku relácie; `GET /api/usage` má v riadkoch relácií `cost_usd` (súčet).
  - `cmd/stratus/statusline.go`: `slInput.ContextWindow.TotalInputTokens int` (`total_input_tokens`); po prečítaní vstupu pošle merač (limit 300 ms, chyba sa ignoruje), len keď `session_id != ""`.
  - `meter.ts`: `export const CONTEXT_WARN_TOKENS = 200_000`; `export function contextLabel(tokens: number, size: number): string` (`''` pri 0 tokenoch; tisíce zaokrúhlené, veľkosť `1M` pri celých miliónoch, inak `k`); `export function contextLevel(tokens: number): 'ok' | 'warn'`; `export function usd(v: number): string` (`''` pri 0, inak `12,40 $`).
  - `LiveSessions` a `TerminalTabs` ukážu `contextLabel` (trieda `ctx-warn` od 200 000) a `LiveSessions` aj cenu; `UsageTable` má pri reláciách stĺpec `USD`.

- [ ] **Step 1: Write the failing tests**

```go
func TestSetSessionMeter_UpdatesAKnownSession(t *testing.T)     // changed true; riadok nesie 215000 / 1000000 / 12.4
func TestSetSessionMeter_UnknownSessionChangesNothing(t *testing.T)
func TestSetSessionMeter_CostNeverDrops(t *testing.T)           // 5.0, potom 0.4 → uložené 5.0
func TestSessionContextTokens_FallsBackToSessionUsage(t *testing.T)
func TestSessionMeter_StoresAndBroadcasts(t *testing.T)         // POST → 200 changed true; GET /api/claude-sessions nesie hodnoty
func TestSessionMeter_RejectsOutOfRange(t *testing.T)
// "" session; context_tokens -1 a 10000001; context_size 10000001; cost_usd -0.1 a 100001 → 400
func TestKeepSessionUsage_CopiesCostAndContext(t *testing.T)    // po session_end má session_usage cost_usd a context_tokens
func TestUsage_SumsSessionCost(t *testing.T)
func TestStatusline_PostsTheMeter(t *testing.T)
// vstup: session_id "s1", context_window {total_input_tokens 215000, context_window_size 1000000}, cost.total_cost_usd 12.4
// → falošné API dostane POST /api/claude-sessions/meter s tými hodnotami
func TestStatusline_NoSessionIDPostsNothing(t *testing.T)
func TestStatusline_APIDownStillPrints(t *testing.T)            // výstup statusline rovnaký ako bez merača
```

```ts
// meter.test.ts
it('should format tokens and window when both are known')   // contextLabel(142300, 1000000) === '142k / 1M'; (199999, 200000) → '200k / 200k'
it('should return an empty label when nothing was reported') // contextLabel(0, 200000) === ''
it('should warn from 200 000 tokens')                        // contextLevel(199999) === 'ok'; contextLevel(200000) === 'warn'
it('should format dollars with a decimal comma')             // usd(12.4) === '12,40 $'; usd(0) === ''
// LiveSessions.test.ts
it('should show the context meter with the warn class when the session is large')
```

- [ ] **Step 2: Run tests to verify they fail**

Run: `go test ./db/ ./api/ ./cmd/stratus/ -run 'SessionMeter|SessionContextTokens|KeepSessionUsage|TestUsage_Sums|TestStatusline_' -v; cd frontend && npx vitest run src/lib/meter.test.ts`
Expected: FAIL (build: `undefined: SessionMeter`; chýba `meter.ts`)

- [ ] **Step 3: Implement the columns, the endpoint, the statusline post and the UI**

- [ ] **Step 4: Run the suites**

Run: `go test ./... && cd frontend && npx vitest run && npm run check`
Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add db/ api/routes_sessions.go api/routes_sessions_test.go api/routes_usage.go api/routes_usage_test.go cmd/stratus/statusline.go cmd/stratus/statusline_test.go frontend/src/lib/meter.ts frontend/src/lib/meter.test.ts frontend/src/lib/types.ts frontend/src/lib/terminals.ts frontend/src/components/LiveSessions.svelte frontend/src/components/LiveSessions.test.ts frontend/src/components/TerminalTabs.svelte frontend/src/components/UsageTable.svelte frontend/src/components/UsageTable.test.ts
git commit -m "feat(sessions): show each session's context size and cost as the statusline reports them"
```

---

### Task 8: „Čistý kontext a pokračuj v pláne“ a ponuka novej relácie (P2-1)

**Náročnosť:** náročná — zápis do PTY viazaný na stav relácie, čakanie na odovzdanie flowu, súbeh dvoch kliknutí

**Files:**
- Create: `api/routes_flow_fresh.go`, `api/routes_flow_fresh_test.go`
- Modify: `api/routes_terminals.go` (`terminalControl.Write`), `terminal/pty.go` (`Manager.Write`), `api/routes_flow_lead.go` (`context_tokens`), `api/routes_flows.go`, `api/server.go` (švy), `frontend/src/lib/api.ts`, `frontend/src/lib/types.ts`, `frontend/src/components/FlowCard.svelte`
- Test: `terminal/pty_test.go`, `api/routes_flow_lead_test.go`, `frontend/src/components/FlowCard.test.ts`; falošné `terminalControl` v testoch `api` dostanú `Write`

**Interfaces:**
- Consumes: `Flow.LeadTerminal`, `HandOverLead` cez `followLead` (úloha 5), `continuePrompt` (úloha 6), `SessionContextTokens` (úloha 7), `s.openWaits()`, najnovšia relácia terminálu ako v `handleListTerminals`.
- Produces:
  - `terminalControl.Write(id string, data []byte) error`; `func (m *Manager) Write(id string, data []byte) error` (neznámy terminál = chyba).
  - `Server.clearEnterDelay`, `Server.clearAdoptTimeout time.Duration` (0 = 150 ms a 10 s).
  - `POST /api/flows/{id}/fresh-context` → 200 `{"terminal_id","label","continued": bool}`. Postup: záložka `LeadTerminal` žije a jej najnovšia relácia je `LeadSession`; relácia je `idle` alebo `waiting` s `idle_prompt` a nemá otvorené čakanie; zápis `"\x15/clear"`, pauza, `"\r"`. Bežiaci flow: čaká (krok 100 ms), kým `LeadSession` nie je iná, potom `continuePrompt`, pauza, `"\r"` → `continued: true`. Skončený flow: len `/clear` → `continued: false`.
  - 409 `{"error"}`: `flow nemá schválený plán` (bežiaci flow bez platného schválenia) · `Vedenie tohto flowu nebeží v záložke.` · `Vedenie práve pracuje alebo čaká na tvoju odpoveď. Skús to, keď dokončí ťah.` · `Čistý kontext sa už pripravuje.` (druhá žiadosť pre ten istý flow) · `{"code":"not_adopted","error":"Relácia sa po /clear neohlásila; pokračovací prompt som neposlal."}`.
  - `GET /api/flows/{id}/lead` + `"context_tokens": int`.
  - Frontend: `freshContext(id)`. Karta: pri bežiacom flowe so schváleným plánom a živým Vedením tlačidlo `Čistý kontext a pokračuj v pláne`; pri skončenom flowe, ktorého záložka Vedenia ešte beží s tou istou reláciou, `Čistý kontext`. Potvrdenie: `Vymazať kontext relácie Vedenia? Flow a plán ostanú, relácia začne odznova.` Keď Vedenie nebeží a `context_tokens >= 200000`: riadok `Posledný kontext Vedenia: ≈ <N> tis. tokenov.` a popri `Pokračovať vo flowe` aj `Nové Vedenie s plánom`.

- [ ] **Step 1: Write the failing tests**

```go
// falošný terminál zapisuje každý Write; s.clearEnterDelay = time.Millisecond
func TestFreshContext_RefusesWhileVedenieWorks(t *testing.T)
// stavy: working; waiting/permission_prompt; idle s otvoreným čakaním vo waits → 409 s presným textom, nula zápisov
func TestFreshContext_ClearsThenContinuesAfterTheHandover(t *testing.T)
// po prvom "\r" test pošle session_start {s2, t1, source "clear"} → zápisy v poradí
// "\x15/clear", "\r", continuePrompt(f, root), "\r"; odpoveď continued true; lead_session "s2"
func TestFreshContext_NoNewSessionSendsNoPrompt(t *testing.T)
// clearAdoptTimeout 200 ms, nik sa neohlási → 409 code "not_adopted"; zápisy len "\x15/clear", "\r"
func TestFreshContext_SecondRequestWhileBusyIs409(t *testing.T)   // "Čistý kontext sa už pripravuje."
func TestFreshContext_EndedFlowOnlyClears(t *testing.T)           // continued false, dva zápisy
func TestFreshContext_EndedFlowWithAnotherSessionInTheTabIs409(t *testing.T)
func TestFreshContext_UnapprovedOrStalePlanIs409(t *testing.T)
func TestFreshContext_DeadTabIs409(t *testing.T)
func TestFlowLead_ReportsTheLastContext(t *testing.T)             // skončená relácia: hodnota zo session_usage
func TestManagerWrite_UnknownTerminalIsAnError(t *testing.T)
```

```ts
it('should offer the fresh-context button when the plan is approved and the lead runs')
it('should show the server message when the lead is busy')        // 409 → text bez „409“
it('should offer both ways back when the last context is large')  // context_tokens 412000 → „≈ 412 tis. tokenov“ a obe tlačidlá
it('should offer only resume when the last context is small')
```

- [ ] **Step 2: Run tests to verify they fail**

Run: `go test ./api/ ./terminal/ -run 'TestFreshContext|TestFlowLead_ReportsTheLastContext|TestManagerWrite' -v`
Expected: FAIL (build: `Write` chýba v `terminalControl`)

- [ ] **Step 3: Implement the endpoint with a per-flow in-progress guard, `Manager.Write`, and the card**

- [ ] **Step 4: Run the suites**

Run: `go test -race ./api/ ./terminal/ && go test ./... && cd frontend && npx vitest run && npm run check`
Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add api/routes_flow_fresh.go api/routes_flow_fresh_test.go api/routes_terminals.go api/routes_flow_lead.go api/routes_flow_lead_test.go api/routes_flows.go api/server.go api/*_test.go terminal/pty.go terminal/pty_test.go frontend/src/lib/api.ts frontend/src/lib/types.ts frontend/src/components/FlowCard.svelte frontend/src/components/FlowCard.test.ts
git commit -m "feat(flows): clear the lead's context and continue the plan from the flow card"
```

---

### Task 9: Pripomienky plánu aj pre Vedenie, počítané od pokroku (P2-2)

**Náročnosť:** náročná — mení, kedy sa relácii nedovolí zastaviť; súbeh udalostí nástrojov a zastavení

**Files:**
- Modify: `flow/flow.go` (`Reminders`, `Remind`), `flow/tracker.go`, `api/routes_coordinator.go` (handler pripomienky), `api/routes_flows.go`, `api/routes_sessions.go` (udalosť `tool`), `api/server.go`, `hooks/coordinator_stop.go` → `hooks/stop_check.go`, `cmd/stratus/main.go` (`hookHandlers`), `frontend/src/lib/api.ts`, `frontend/src/lib/types.ts`, `frontend/src/components/FlowCard.svelte`
- Test: `flow/flow_test.go`, `api/routes_coordinator_test.go`, `hooks/coordinator_stop_test.go` → `hooks/stop_check_test.go`, `frontend/src/components/FlowCard.test.ts`

**Interfaces:**
- Consumes: `Flow.DoneTasks()`, `MaxNudges = 3`, `RunningForSession`, kontrola bežiaceho agenta relácie z `handleNudgeCoordinator`, `s.openWaits()`.
- Produces:
  - `type Reminders struct { Count int; Done int; Off bool }` (`json:"count,omitempty"`, `"done,omitempty"`, `"off,omitempty"`); `Flow.Reminders *Reminders` (`json:"reminders,omitempty"`). `CoordinatorInfo.Nudges` ostáva len na čítanie starých flowov.
  - `func (f *Flow) Remind(who, at string) (string, bool)` nahrádza `Nudge`: bez ledgeru, pri všetkých úlohách hotových alebo pri `Off` nič; keď `DoneTasks() > Reminders.Done`, `Count` sa vynuluje; pri `Count >= MaxNudges` nič; inak `Count++`, `Done = DoneTasks()`, história `Pripomienka <who> (<Count>/3)` a text `Realizácia ešte nie je hotová: chýbajú úlohy <čísla>. Pokračuj podľa záznamu SDD. Ak potrebuješ rozhodnutie používateľa, opýtaj sa cez AskUserQuestion. Ak ťa používateľ požiadal prestať, skonči bez ďalšej práce.`
  - `func (t *Tracker) Remind(id, who string) (string, bool, error)` (nahrádza `Nudge`); `func (t *Tracker) SetRemindersOff(id string, off bool) (*Flow, error)` s históriou `Pripomienky vypnuté.` / `Pripomienky zapnuté.` (autor `user`).
  - `POST /api/flows/nudge` telo `{"session_id"}` → 200 `{"block": bool, "reason": string}`; trasa `POST /api/flows/{id}/nudge` zaniká. Flow sa hľadá cez `RunningForSession`; `who` je `Koordinátorovi`, keď je relácia `Coordinator.SessionID`, a `Vedeniu`, keď je `LeadSession`, plán je schválený a nezastaraný a flow nemá živého Koordinátora (`Coordinator.TerminalID == ""`). Inak, pri bežiacom agentovi relácie (aktivita do hodiny), pri otvorenom čakaní relácie alebo keď relácia od poslednej pripomienky nezavolala nástroj: `block: false`.
  - `Server.reminded map[string]bool` s mutexom: nastaví sa po odoslanej pripomienke, zmaže ho udalosť `tool` hlavného vlákna relácie a tiež zastavenie, ktoré kvôli nemu prešlo.
  - `PUT /api/flows/{id}/reminders` telo `{"off": bool}` → flow; chýbajúce `off` = 400.
  - `hooks.StopCheck(event HookEvent) Decision` — pre každú reláciu so `session_id` (bez podmienky na rolu) pošle `POST /api/flows/nudge`; pri `block` zablokuje s dôvodom; každá chyba prepúšťa. `hookHandlers["coordinator_stop"]` naň ukazuje.
  - Frontend: `setFlowReminders(id, off)`; karta bežiaceho flowu so schváleným plánom má prepínač `Pripomienky pri zastavení` a pri `count > 0` text `Pripomienky: <count>/3`.

- [ ] **Step 1: Write the failing tests**

```go
func TestRemind_ThreeInARowWithoutProgress(t *testing.T)     // tri true, štvrté false; história "Pripomienka Vedeniu (3/3)"
func TestRemind_ProgressResetsTheCount(t *testing.T)         // 2 pripomienky, pribudne hotová úloha → ďalšia má (1/3)
func TestRemind_OffOrNoLedgerOrAllDoneSendsNothing(t *testing.T)
func TestRemind_NamesOpenTasksAndTheWayOut(t *testing.T)     // presný text s "chýbajú úlohy 3, 4"

func TestNudge_LeadWithApprovedPlanIsReminded(t *testing.T)  // block true, reason = text pripomienky
func TestNudge_SecondStopWithoutAToolCallPasses(t *testing.T)
// 1. POST → block true; 2. POST bez udalosti nástroja → block false; POST tool {s1, agent_id ""}; 3. POST → block true (2/3)
func TestNudge_SubagentToolCallDoesNotCount(t *testing.T)    // tool s agent_id "a1" → ďalší POST stále block false
func TestNudge_LeadPassesWhen(t *testing.T)
// tabuľka: plán neschválený; schválenie zastarané; živý Koordinátor; pripomienky vypnuté; otvorené čakanie relácie; beží agent relácie
func TestNudge_CoordinatorIsStillReminded(t *testing.T)
func TestNudge_UnknownSessionPasses(t *testing.T)            // 200 block false
func TestSetReminders_TogglesAndRecordsHistory(t *testing.T)
func TestSetReminders_MissingOffIs400(t *testing.T)

func TestStopCheck_BlocksWithTheServerReason(t *testing.T)
func TestStopCheck_AsksForASessionWithoutARole(t *testing.T) // bez STRATUS_ROLE: požiadavka odíde so session_id
func TestStopCheck_APIDownAllows(t *testing.T)
```

```ts
it('should turn the reminders off from the card')      // PUT /flows/<id>/reminders {off:true}
it('should show how many reminders went out')          // reminders.count 2 → „Pripomienky: 2/3“
```

- [ ] **Step 2: Run tests to verify they fail**

Run: `go test ./flow/ ./api/ ./hooks/ -run 'TestRemind|TestNudge|TestSetReminders|TestStopCheck' -v`
Expected: FAIL (build: `undefined: Remind`, `StopCheck`)

- [ ] **Step 3: Implement `Remind`, the session-based nudge route, the toggle and the general hook**

- [ ] **Step 4: Run the suites**

Run: `go test -race ./api/ ./flow/ && go test ./... && cd frontend && npx vitest run && npm run check`
Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add flow/ api/routes_coordinator.go api/routes_coordinator_test.go api/routes_flows.go api/routes_sessions.go api/server.go hooks/ cmd/stratus/main.go frontend/src/lib/api.ts frontend/src/lib/types.ts frontend/src/components/FlowCard.svelte frontend/src/components/FlowCard.test.ts
git commit -m "feat(flows): remind Vedenie of an unfinished approved plan, counting from the last progress"
```

---

### Task 10: Príkaz `verify` po dokončení plánu (P2-2)

**Náročnosť:** náročná — hook spúšťa nastavený príkaz s časovým limitom a rozhoduje o zastavení relácie

**Files:**
- Modify: `config/config.go`, `api/routes_config.go`, `flow/flow.go`, `flow/tracker.go`, `api/routes_coordinator.go`, `api/routes_flows.go`, `hooks/stop_check.go`, `cmd/stratus/mods/stratus/hooks/hooks.json` (+ kópia; `timeout` Stop hooku), `frontend/src/lib/api.ts`, `frontend/src/lib/types.ts`, `frontend/src/routes/Settings.svelte`, `frontend/src/components/FlowCard.svelte`
- Test: `config/verify_test.go` (nový), `api/routes_config_test.go`, `api/routes_coordinator_test.go`, `flow/flow_test.go`, `hooks/stop_check_test.go`, `cmd/stratus/writehooks_test.go`, `frontend/src/components/FlowCard.test.ts`

**Interfaces:**
- Consumes: `POST /api/flows/nudge` a `StopCheck` (úloha 9), vzor `GET/PUT /api/config/worktree` (`config.WithWriteLock`, `SaveLocked`).
- Produces:
  - `type VerifyConfig struct { Command string; TimeoutSeconds int }` (`json:"command"`, `"timeout_seconds"`); `Config.Verify` (`json:"verify"`); `MaxVerifyCommandRunes = 300`, `MinVerifyTimeout = 10`, `MaxVerifyTimeout = 1800`, `DefaultVerifyTimeout = 300`; `func ValidateVerifyConfig(v VerifyConfig) error` (príkaz jeden riadok, najviac 300 znakov, prázdny = vypnuté; limit 0 = 300, inak 10–1800).
  - `GET/PUT /api/config/verify`.
  - `type Verify struct { Status string; Failures int; At string; Tail string }` (`status` `passed|failed`); `Flow.Verify *Verify` (`json:"verify,omitempty"`); `MaxVerifyFailures = 3`; `func (t *Tracker) RecordVerify(id string, ok bool, tail string) (*Flow, error)` — úspech: `passed`, `Failures = 0`, história `Overenie prešlo.`; neúspech: `failed`, `Failures++`, `Tail` (najviac 2 000 znakov), história `Overenie zlyhalo (<n>/3).`
  - Odpoveď `POST /api/flows/nudge` môže niesť `"verify": {"flow_id","command","timeout_seconds"}`: relácia je Vedenie alebo Koordinátor flowu podľa úlohy 9, ledger existuje, všetky úlohy sú hotové, príkaz je nastavený a `Verify` je `nil` alebo `failed` s `Failures < 3`.
  - `POST /api/flows/{id}/verify` telo `{"session_id","ok","exit_code","output_tail"}` → 200 flow; relácia, ktorá nie je Vedením ani Koordinátorom flowu, 409.
  - `StopCheck` pri `verify`: `sh -c <command>` v `event.Cwd`, vlastná skupina procesov, po limite zabije celú skupinu; spojený výstup, koniec najviac 2 000 bajtov; výsledok pošle serveru. Neúspech blokuje s `Overenie zlyhalo („<command>“, kód <n>):\n<koniec výstupu>\nOprav to a skús znova.`; po limite namiesto kódu `po <N> s vypršal čas`. Úspech prepúšťa.
  - Stop hook v `hooks.json` má `"timeout": 1860`.
  - Nastavenia: sekcia `Overenie po dokončení plánu` (príkaz, limit v sekundách, `Uložiť`); karta flowu: `Overenie: prešlo` / `Overenie: zlyhalo (<n>/3)`.

- [ ] **Step 1: Write the failing tests**

```go
func TestValidateVerifyConfig(t *testing.T)
// ok: {"go test ./...",0}, {"",0}, limit 10 a 1800; chyba: 301 znakov, "a\nb", limit 9, limit 1801
func TestVerifyConfig_PutValidatesAndSaves(t *testing.T)     // 400 s textom chyby; po 200 je hodnota v GET aj v .stratus.json
func TestNudge_AllDoneOffersVerifyOnce(t *testing.T)         // verify v odpovedi; po RecordVerify(ok) už nie
func TestNudge_VerifyStopsAfterThreeFailures(t *testing.T)
func TestNudge_NoCommandNoVerify(t *testing.T)
func TestRecordVerify_ForeignSessionIs409(t *testing.T)
func TestRecordVerify_KeepsTheTailAndCounts(t *testing.T)    // "Overenie zlyhalo (2/3)."; Tail orezaný na 2000 znakov

func TestStopCheck_VerifyFailureBlocksWithTheOutputTail(t *testing.T)
// príkaz "echo boom; exit 3" → blok; dôvod obsahuje "kód 3" a "boom"; server dostal ok false, exit_code 3
func TestStopCheck_VerifyPassAllows(t *testing.T)            // "true" → prepustí; server dostal ok true
func TestStopCheck_VerifyTimeoutKillsTheGroupAndBlocks(t *testing.T)
// "sleep 30 & sleep 30", timeout_seconds 1 → návrat do 5 s; dôvod obsahuje "vypršal čas"; žiadny sleep neprežije
func TestStopCheck_VerifyRunsInTheSessionCwd(t *testing.T)   // "pwd" → koniec výstupu == event.Cwd
func TestHooksJSON_StopTimeoutCoversVerify(t *testing.T)     // timeout Stop hooku >= 1860
```

- [ ] **Step 2: Run tests to verify they fail**

Run: `go test ./config/ ./api/ ./flow/ ./hooks/ ./cmd/stratus/ -run 'Verify|TestHooksJSON_StopTimeout' -v`
Expected: FAIL (build: `undefined: ValidateVerifyConfig`)

- [ ] **Step 3: Implement the config, the flow state, the two routes, the hook's runner and the UI**

- [ ] **Step 4: Run the suites**

Run: `go test ./... && cd frontend && npx vitest run && npm run check`
Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add config/ api/routes_config.go api/routes_config_test.go api/routes_coordinator.go api/routes_coordinator_test.go api/routes_flows.go flow/ hooks/stop_check.go hooks/stop_check_test.go cmd/stratus/mods/stratus/hooks/hooks.json .claude/skills/stratus/hooks/hooks.json cmd/stratus/writehooks_test.go frontend/src/lib/api.ts frontend/src/lib/types.ts frontend/src/routes/Settings.svelte frontend/src/components/FlowCard.svelte frontend/src/components/FlowCard.test.ts
git commit -m "feat(flows): run the configured verify command when the plan's tasks are done"
```

---

### Task 11: Strážca nákladov — prahy a notifikácie (P2-3)

**Náročnosť:** bežná — konfigurácia podľa vzoru, výpočet upozornení a ich prenos do okna (druhý modul)

**Files:**
- Modify: `config/config.go`, `api/routes_config.go`, `api/routes_sessions.go` (`handleListClaudeSessions`), `db/session_usage.go`, `cmd/stratus-app/internal/watch/watch.go`, `frontend/src/lib/api.ts`, `frontend/src/lib/types.ts`, `frontend/src/routes/Settings.svelte`, `frontend/src/components/LiveSessions.svelte`
- Create: `api/cost_alerts.go`, `api/cost_alerts_test.go`, `config/cost_test.go`
- Test: `db/session_usage_test.go`, `api/routes_config_test.go`, `cmd/stratus-app/internal/watch/watch_test.go`, `frontend/src/components/LiveSessions.test.ts`

**Interfaces:**
- Consumes: `ClaudeSession.CostUSD`, `session_usage.cost_usd` (úloha 7), `planusage` (5-hodinové okno: `UsedPercentage`, `ResetsAt`), `Flow.Sessions`.
- Produces:
  - `type CostConfig struct { SessionUSD, FlowUSD float64; FiveHourPercent int }` (`json:"session_usd"`, `"flow_usd"`, `"five_hour_percent"`); `Config.Cost` (`json:"cost"`); `func ValidateCostConfig(c CostConfig) error` (sumy 0–10 000, percentá 0–100; 0 = vypnuté). `GET/PUT /api/config/cost`.
  - `func (d *DB) SessionCosts(ids []string) (map[string]float64, error)` — pre každé id väčšia z hodnôt v `claude_sessions` a `session_usage`.
  - `type sessionAlert struct { ID, Kind, Scope, Text, SessionID, TerminalID, FlowID string }` (JSON `id`, `kind`, `scope`, `text`, `session_id`, `terminal_id`, `flow_id`); `func (s *Server) costAlerts(sessions []db.ClaudeSession) []sessionAlert`:
    - `session_cost:<session_id>` (`scope` `project`): `<štítok záložky alebo „Relácia“>: cena relácie <cena> prekročila prah <prah>.`
    - `flow_cost:<flow_id>` (`project`), bežiace flowy, súčet `SessionCosts(flow.Sessions)`: `Flow „<title>“: cena <cena> prekročila prah <prah>.`
    - `five_hour:<resets_at>` (`account`): `5-hodinové okno predplatného je na <N> % (prah <P> %).`
    - Sumy: desatinná čiarka, cena na dve miesta (`12,40 $`), prah bez zbytočných núl (`10 $`, `7,5 $`).
  - `GET /api/claude-sessions` → `{"sessions": […], "alerts": […]}`; `alerts` je vždy pole.
  - Okno: `type Alert struct { ID, Scope, Text, TerminalID string }`; `ProjectState.Alerts []Alert`; `Diff` pridá notifikáciu za každé upozornenie, ktoré v `prev` nebolo (prvé čítanie nič): `ID` je `Root|alert.ID`, pri `scope` `account` len `alert.ID`; `Title` `Stratus · <projekt>`, `Body` text. `Watcher` notifikáciu s `ID` účtu, ktorú už poslal, druhýkrát nepošle.
  - Frontend: Nastavenia majú sekciu `Strážca nákladov` (tri čísla, nápoveď `0 = vypnuté`); `LiveSessions` ukáže upozornenia nad reláciami (trieda `cost-alert`).

- [ ] **Step 1: Write the failing tests**

```go
func TestValidateCostConfig(t *testing.T)                     // chyba: -1, 10000.01, percentá -1 a 101; ok: nuly, 10000, 100
func TestCostConfig_PutRejectsOutOfRange(t *testing.T)        // 400 s názvom poľa
func TestSessionCosts_TakesTheLargerOfLiveAndKept(t *testing.T)
func TestCostAlerts_SessionOverThreshold(t *testing.T)
// prah 10, relácia v záložke „Vedenie“ s cenou 12.4 → id "session_cost:s1",
// text "Vedenie: cena relácie 12,40 $ prekročila prah 10 $."
func TestCostAlerts_FlowSumsEachSessionOnce(t *testing.T)     // živá 20 + skončená 11.2, prah 30 → "Flow „Košík“: cena 31,20 $ prekročila prah 30 $."
func TestCostAlerts_FiveHourIsAccountScoped(t *testing.T)     // id "five_hour:<resets_at>", scope "account", "… je na 82 % (prah 80 %)."
func TestCostAlerts_ZeroThresholdsGiveNone(t *testing.T)
func TestListClaudeSessions_AlertsIsAlwaysAnArray(t *testing.T)

// cmd/stratus-app/internal/watch
func TestDiff_NewAlertNotifiesOnce(t *testing.T)              // prev bez, next s upozornením → 1 notifikácia; rovnaké next znova → 0
func TestDiff_FirstReadSendsNoAlert(t *testing.T)
func TestWatcher_AccountAlertNotifiesOnceAcrossProjects(t *testing.T) // dva projekty, to isté "five_hour:…" → OnNotify raz
```

- [ ] **Step 2: Run tests to verify they fail**

Run: `go test ./config/ ./db/ ./api/ -run 'Cost|TestListClaudeSessions_Alerts' -v; make test-app`
Expected: FAIL (build: `undefined: ValidateCostConfig`, `Alert`)

- [ ] **Step 3: Implement the config, the alerts, the watcher change and the UI**

- [ ] **Step 4: Run the suites**

Run: `go test ./... && make test-app && cd frontend && npx vitest run && npm run check`
Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add config/ api/cost_alerts.go api/cost_alerts_test.go api/routes_config.go api/routes_config_test.go api/routes_sessions.go db/session_usage.go db/session_usage_test.go cmd/stratus-app/internal/watch/ frontend/src/lib/api.ts frontend/src/lib/types.ts frontend/src/routes/Settings.svelte frontend/src/components/LiveSessions.svelte frontend/src/components/LiveSessions.test.ts
git commit -m "feat(cost): thresholds per session, flow and 5-hour window with a desktop notification"
```

---

### Task 12: Skilly — bez duplikátov a zastaraných pokynov (P2-4)

**Náročnosť:** bežná — mazanie stromov a úprava textov v dvoch kópiách, správanie `refresh` drží test

**Files:**
- Delete: `cmd/stratus/skills/skill-creator/`, `cmd/stratus/skills/frontend-design/`, `cmd/stratus/skills/system-reminder/` a `.claude/skills/skill-creator/`, `.claude/skills/frontend-design/`, `.claude/skills/system-reminder/`
- Modify: `cmd/stratus/skills/sync-stratus/SKILL.md`, `cmd/stratus/skills/react-native-best-practices/SKILL.md` (+ kópie v `.claude/skills/`)
- Test: `cmd/stratus/prune_test.go`, `cmd/stratus/assets_test.go`

**Interfaces:**
- Consumes: `shippedAssets()`, `pruneRemovedAssets(projectRoot, stored, shipped)` (vracia `Removed` a `Kept`).
- Produces (obsah):
  - `sync-stratus`: frontmatter `disable-model-invocation: true`; namiesto agentov `delivery-*` štyria agenti rolí, `koordinator` a Explore; nový krok, ktorý používateľovi odporučí spustiť `/doctor prompt-audit` a povie, čo hľadá (pokyny pre staršie modely, odkazy na neexistujúce súbory, rozpory).
  - `react-native-best-practices`: `disable-model-invocation: true`, bez `paths:`.

- [ ] **Step 1: Write the failing tests**

```go
func TestShippedAssets_ExcludesRemovedTrees(t *testing.T)
// rozšír o predpony "skills/skill-creator/", "skills/frontend-design/", "skills/system-reminder/"
func TestPruneRemovedAssets_RemovedSkill_KeepsTheUsersCopy(t *testing.T)
// projekt: .claude/skills/frontend-design/SKILL.md so zmeneným obsahom (uložený hash pôvodného),
// .claude/skills/system-reminder/SKILL.md nezmenený (hash sedí) → po pruneRemovedAssets(root, stored, shippedAssets()):
// prvý súbor existuje a je v Kept, druhý neexistuje a je v Removed
func TestSkills_UserOnlySkillsDisableModelInvocation(t *testing.T)
// frontmatter skills/sync-stratus/SKILL.md a skills/react-native-best-practices/SKILL.md obsahuje "disable-model-invocation: true"
func TestAssets_NoStaleNames(t *testing.T)
// žiadny vložený skill ani agent neobsahuje "delivery-", "/spec", "/bug" ani "review-verdict-format"
```

- [ ] **Step 2: Run tests to verify they fail**

Run: `go test ./cmd/stratus/ -run 'TestShippedAssets|TestPruneRemovedAssets|TestSkills_|TestAssets_NoStaleNames' -v`
Expected: FAIL (stromy sa ešte vydávajú; `sync-stratus` spomína `delivery-`)

- [ ] **Step 3: Delete the three trees in both places and edit the two skills**

Testy v `cmd/stratus`, ktoré vymenúvajú skilly (`assets_test.go`, `plugin_test.go`, `mods_test.go`), uprav na nový zoznam.

- [ ] **Step 4: Run the suite and compare the copies**

Run: `go test ./cmd/stratus/ && diff -r cmd/stratus/skills/sync-stratus .claude/skills/sync-stratus && diff -r cmd/stratus/skills/react-native-best-practices .claude/skills/react-native-best-practices && ls .claude/skills`
Expected: PASS, `diff` bez výstupu, v zozname nie sú `skill-creator`, `frontend-design`, `system-reminder`

- [ ] **Step 5: Commit**

```bash
git add -A cmd/stratus/skills .claude/skills cmd/stratus/prune_test.go cmd/stratus/assets_test.go cmd/stratus/plugin_test.go cmd/stratus/mods_test.go
git commit -m "refactor(skills): stop shipping duplicate and obsolete skills, make sync-stratus user-invoked"
```

---

### Task 13: Pohľad na auto memory projektu (P3-1)

**Náročnosť:** bežná — čítací endpoint so súbormi mimo projektu a jeden komponent

**Files:**
- Create: `api/routes_auto_memory.go`, `api/routes_auto_memory_test.go`, `frontend/src/components/AutoMemory.svelte`, `frontend/src/components/AutoMemory.test.ts`
- Modify: `api/server.go` (registrácia, šev `openFile`), `frontend/src/lib/api.ts`, `frontend/src/lib/types.ts`, `frontend/src/components/WikiMemory.svelte` (komponent navrchu)

**Interfaces:**
- Consumes: `s.userHome`, `s.projectRoot`.
- Produces:
  - `func encodeProjectDir(root string) string` — každý znak mimo `A–Z`, `a–z`, `0–9` nahradí `-`.
  - `func autoMemoryDir(home, root string) string` → `<home>/.claude/projects/<encodeProjectDir(root)>/memory`.
  - `GET /api/memory/auto` → `{"dir","exists": bool,"limits":{"lines":200,"bytes":25000},"index":{"lines","bytes","longest_line","longest_line_number","over": bool},"topics":[{"name","bytes","modified"}]}`. `over` = viac než 200 riadkov alebo 25 000 bajtov. `topics`: súbory `*.md` okrem `MEMORY.md`, podľa mena, najviac 200; `modified` je hodnota prvého riadku `modified:` vo frontmatteri, inak čas zmeny súboru (RFC3339). Chýbajúci adresár: 200 s `exists: false`.
  - `POST /api/memory/auto/open` telo `{"name"}` → 204. Meno musí vyhovieť `^[A-Za-z0-9._-]+\.md$`, nesmie obsahovať `..` a musí byť obyčajný súbor v adresári (nie symlink): inak 400, neexistujúci 404. `Server.openFile func(path string) error` (`nil` = `xdg-open` na Linuxe, `open` na macOS, inak 501 `otvorenie súboru tu nie je podporované`).
  - Frontend: `getAutoMemory()`, `openAutoMemory(name)`. `AutoMemory.svelte`: nadpis `Auto memory Claude Code`; riadok `MEMORY.md: <riadky> riadkov z 200, <kB> kB z 25 kB`; pri `over` `MEMORY.md je nad limitom: Claude Code načíta len prvých 200 riadkov alebo 25 kB.`; pri najdlhšom riadku nad 200 znakov `Najdlhší riadok má <N> znakov (riadok <č>). Dlhý záznam patrí do tematického súboru.`; tabuľka tematických súborov s tlačidlom `Otvoriť`; pri `exists: false` `Adresár auto memory sa nenašiel (<dir>).`

- [ ] **Step 1: Write the failing tests**

```go
func TestEncodeProjectDir(t *testing.T)                    // "/home/u/My proj_1.0" → "-home-u-My-proj-1-0"
func TestAutoMemory_ReportsIndexAndTopics(t *testing.T)
// dočasný home: MEMORY.md s 3 riadkami, 2. má 2180 znakov; a.md s frontmatterom "modified: 2026-12-16T19:01:52.125Z"; b.md bez neho
// → lines 3, longest_line 2180, longest_line_number 2, over false; topics a.md (modified z frontmatteru), b.md (mtime)
func TestAutoMemory_OverLimits(t *testing.T)               // 201 riadkov → over true; 25001 bajtov → over true
func TestAutoMemory_MissingDirIsNotAnError(t *testing.T)   // 200, exists false, topics []
func TestAutoMemoryOpen_RejectsNamesOutsideTheDir(t *testing.T)
// "../x.md", "a/b.md", "x.txt", symlink na súbor mimo → 400; "nie.md" → 404; "a.md" → 204 a openFile dostal absolútnu cestu
```

```ts
it('should warn when a line of MEMORY.md is long')          // longest_line 2180, číslo 2 → text s „2 180“ a „riadok 2“
it('should say when the memory directory is missing')
it('should open a topic file when the button is clicked')   // POST /memory/auto/open {name:'a.md'}
```

- [ ] **Step 2: Run tests to verify they fail**

Run: `go test ./api/ -run 'TestEncodeProjectDir|TestAutoMemory' -v; cd frontend && npx vitest run src/components/AutoMemory.test.ts`
Expected: FAIL (build: `undefined: encodeProjectDir`; chýba komponent)

- [ ] **Step 3: Implement the two routes and the component**

- [ ] **Step 4: Run the suites**

Run: `go test ./api/ && cd frontend && npx vitest run && npm run check`
Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add api/routes_auto_memory.go api/routes_auto_memory_test.go api/server.go frontend/src/lib/api.ts frontend/src/lib/types.ts frontend/src/components/AutoMemory.svelte frontend/src/components/AutoMemory.test.ts frontend/src/components/WikiMemory.svelte
git commit -m "feat(memory): show the project's Claude Code auto memory against its load limits"
```

---

### Task 14: Meranie použitia nástrojov a pamäte (P3-2)

**Náročnosť:** bežná — tabuľka počítadiel, jedna čítacia trasa a tabuľka v Tíme

**Files:**
- Create: `db/tool_calls.go`, `db/tool_calls_test.go`, `frontend/src/components/UsageTools.svelte`, `frontend/src/components/UsageTools.test.ts`
- Modify: `db/schema.go`, `api/routes_sessions.go` (udalosť `tool`), `api/routes_usage.go`, `mcp/tools.go` (`ToolNames`), `frontend/src/lib/api.ts`, `frontend/src/lib/types.ts`, `frontend/src/routes/Team.svelte`
- Test: `api/routes_usage_test.go`, `api/routes_sessions_test.go`, `mcp/server_test.go`

**Interfaces:**
- Consumes: udalosť `tool` s `tool_name` v `handleSessionEvent` (hlavné vlákno aj agenti), tabuľka `events` (`actor`, `type`, `ts`).
- Produces:
  - Tabuľka `tool_calls (day TEXT NOT NULL, tool TEXT NOT NULL, calls INTEGER NOT NULL DEFAULT 0, PRIMARY KEY (day, tool))`.
  - `func (d *DB) CountToolCall(tool string, at time.Time) error` (deň v UTC `2006-01-02`); `func (d *DB) ToolCalls(since time.Time) ([]ToolCallCount, error)` (`{Tool string; Calls int}`, súčet za obdobie); `func (d *DB) EventCounts(since time.Time) ([]EventCount, error)` (`{Actor, Type string; Count int}`).
  - `handleSessionEvent`: pri `tool`, ktorého `tool_name` vyhovie `^mcp__stratus__[a-z_]{1,60}$`, zavolá `CountToolCall` s menom bez predpony; chyba sa len zaloguje.
  - `func ToolNames() []string` (`mcp`) — zoradené mená nástrojov, ktoré server registruje pre Claude Code.
  - `GET /api/usage/tools?days=30` (1–365, inak 400) → `{"days","tools":[{"tool","calls"}],"events":[{"actor","type","count"}]}`; `tools` obsahuje každé meno z `mcp.ToolNames()`, aj s 0, zoradené podľa volaní zostupne a potom podľa mena.
  - Frontend: `getToolUsage(days = 30)`; `UsageTools.svelte` v Tíme pod `UsageTable`: nadpis `Nástroje Stratusu za 30 dní`, tabuľka nástroj / volania (nula sivou), pod ňou `Udalosti pamäte` autor / typ / počet.

- [ ] **Step 1: Write the failing tests**

```go
func TestCountToolCall_SumsPerDayAndTool(t *testing.T)
func TestToolCalls_SinceCutsOlderDays(t *testing.T)
func TestEventCounts_GroupsByActorAndType(t *testing.T)
func TestSessionEvent_CountsStratusToolCalls(t *testing.T)
// udalosti tool: "mcp__stratus__search" ×2 (jedna s agent_id), "Bash", "mcp__other__search", "mcp__stratus__../x" → search má 2, nič iné nepribudlo
func TestToolUsage_ListsUncalledToolsWithZero(t *testing.T)   // "save_memory" je v odpovedi s calls 0
func TestToolUsage_RejectsBadDays(t *testing.T)               // days=0, 366, x → 400
func TestToolNames_AreSortedAndComplete(t *testing.T)         // obsahuje "flow_start", "search", "message_send"; zoradené
```

```ts
it('should list every tool with its calls when the usage loads')
```

- [ ] **Step 2: Run tests to verify they fail**

Run: `go test ./db/ ./api/ ./mcp/ -run 'ToolCall|EventCounts|TestToolUsage|TestToolNames|TestSessionEvent_Counts' -v`
Expected: FAIL (build: `undefined: CountToolCall`, `ToolNames`)

- [ ] **Step 3: Implement the counter, the route and the table**

- [ ] **Step 4: Run the suites**

Run: `go test ./... && cd frontend && npx vitest run && npm run check`
Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add db/tool_calls.go db/tool_calls_test.go db/schema.go api/routes_sessions.go api/routes_sessions_test.go api/routes_usage.go api/routes_usage_test.go mcp/tools.go mcp/server_test.go frontend/src/lib/api.ts frontend/src/lib/types.ts frontend/src/components/UsageTools.svelte frontend/src/components/UsageTools.test.ts frontend/src/routes/Team.svelte
git commit -m "feat(usage): count calls of the Stratus MCP tools and memory events over 30 days"
```

---

### Task 15: Návrh poučenia na konci flowu (P3-3)

**Náročnosť:** náročná — výber návrhu z dvoch zdrojov, voliteľné LLM a zápis do `CLAUDE.md` len na kliknutie

**Files:**
- Create: `api/flow_suggestion.go`, `api/flow_suggestion_test.go`
- Modify: `db/schema.go`, `db/db.go`, `db/workflow_agents.go` (`findings`), `api/routes_workflow_agents.go` (`parseReviewVerdict`), `api/flow_documenter.go`, `api/routes_flows.go`, `flow/flow.go`, `flow/tracker.go`, `frontend/src/lib/api.ts`, `frontend/src/lib/types.ts`, `frontend/src/components/FlowCard.svelte`
- Test: `api/routes_workflow_agents_test.go`, `flow/tracker_test.go`, `frontend/src/components/FlowCard.test.ts`

**Interfaces:**
- Consumes: udalosti typu `hook_denial` (`refs`: `session_id`, `hook`, `agent_type`, `reason`) cez `db.SearchEvents`, `Flow.Sessions`, `s.llmClient` (môže byť `nil`), `flowDocumenter.DocumentFlow`.
- Produces:
  - Stĺpec `workflow_agents.findings TEXT NOT NULL DEFAULT ''` (pole JSON); `db.ReviewVerdict.Findings []string`; `parseReviewVerdict` ponechá riadky začínajúce `[must_fix]` alebo `[should_fix]` (prvých 20, každý najviac 300 znakov); `func (d *DB) FlowFindings(workflowID string) ([]string, error)`.
  - `type Suggestion struct { Kind, Text, Why, Status string }` (`kind` `claude_md|rule|hook`, `status` `open|added|dismissed`); `Flow.Suggestion *Suggestion` (`json:"suggestion,omitempty"`); `func (t *Tracker) SetSuggestion(id string, s Suggestion) (*Flow, error)` (aj pre skončený flow; existujúci návrh neprepíše); `func (t *Tracker) ResolveSuggestion(id, status string) (*Flow, error)` (len z `open`).
  - `type denialGroup struct { Hook, AgentType, Reason string; Count int }`; `func repeatedDenials(events []db.Event, sessions []string) []denialGroup` — len relácie flowu, skupiny s `Count >= 2`, najčastejšia prvá.
  - `func suggestFor(denials []denialGroup, findings []string, ask func(system, user string) (string, error)) *flow.Suggestion`:
    - žiadna skupina zamietnutí a menej než 2 nálezy → `nil`;
    - `ask != nil`: odpoveď `NONE` → `nil`; odpoveď `KIND: <kind>\n<jedna veta>` → návrh s `Why` `Z opakovaných nálezov Kontroly a zamietnutí hookov.`; čokoľvek iné → postup bez LLM;
    - bez LLM: najčastejšia skupina → `Kind` `claude_md`, `Text` `<AgentType alebo „Relácia“>: <Reason>`, `Why` `Zablokované <Count>× počas flowu (<Hook>).`; bez skupiny `nil`.
  - `flowDocumenter` po skončení flowu na pozadí zavolá `suggestFor` a `SetSuggestion`.
  - `POST /api/flows/{id}/suggestion` telo `{"action":"add"|"dismiss"}` → flow; iná akcia 400; bez otvoreného návrhu 409 `flow nemá otvorený návrh`.
  - `func appendLesson(root, text string) error` — do `<root>/CLAUDE.md` pod nadpis `## Poučenia z flowov` (ak chýba, pridá ho na koniec; súbor vytvorí) pripíše `- <text>`; text na jeden riadok, najviac 300 znakov.
  - Frontend: `resolveSuggestion(id, action)`; karta pri `suggestion.status === 'open'`: `Návrh poučenia`, text, dôvod, pri `rule` `Hodí sa skôr ako pravidlo s paths: v .claude/rules/.`, pri `hook` `Ak to má platiť vždy, patrí to do hooku.`, tlačidlá `Pridať do CLAUDE.md` a `Zahodiť`; po pridaní `Pridané do CLAUDE.md.`

- [ ] **Step 1: Write the failing tests**

```go
func TestParseReviewVerdict_KeepsFindingLines(t *testing.T)   // 2 must_fix, 1 should_fix, 1 suggestion → Findings má 3 riadky
func TestRepeatedDenials_GroupsWithinTheFlowsSessions(t *testing.T)
// 3× (phase_guard, navrh-a-plan, R) v s1, 1× iné v s1, 5× v cudzej relácii → jedna skupina s Count 3
func TestSuggestFor_NothingRepeatedIsNil(t *testing.T)
func TestSuggestFor_FallbackUsesTheMostFrequentDenial(t *testing.T)
// {phase_guard, navrh-a-plan, "writes only Markdown under docs/", 5} →
// Text "navrh-a-plan: writes only Markdown under docs/", Why "Zablokované 5× počas flowu (phase_guard).", Kind "claude_md", Status "open"
func TestSuggestFor_ParsesTheLLMAnswer(t *testing.T)          // "KIND: rule\nV balíku api obaľ každú chybu kontextom." → Kind "rule", Text veta
func TestSuggestFor_LLMNoneIsNil(t *testing.T)
func TestSuggestFor_LLMGarbageOrErrorFallsBack(t *testing.T)
func TestSuggestion_AddAppendsOneBulletUnderTheHeading(t *testing.T)
// CLAUDE.md bez nadpisu → nadpis raz a "- <text>"; druhý flow → ďalšia odrážka pod tým istým nadpisom; status "added"
func TestSuggestion_AddCreatesClaudeMD(t *testing.T)
func TestSuggestion_DismissWritesNothing(t *testing.T)        // CLAUDE.md bajt po bajte rovnaký; status "dismissed"
func TestSuggestion_Refusals(t *testing.T)                    // druhé add → 409; flow bez návrhu → 409; action "x" → 400
func TestSetSuggestion_KeepsAnExistingOne(t *testing.T)
```

```ts
it('should add the suggestion to CLAUDE.md when the user clicks the button')
it('should hide the suggestion when it is dismissed')
it('should show no suggestion block when the flow has none')
```

- [ ] **Step 2: Run tests to verify they fail**

Run: `go test ./api/ ./flow/ ./db/ -run 'Suggest|Suggestion|RepeatedDenials|TestParseReviewVerdict' -v`
Expected: FAIL (build: `undefined: suggestFor`)

- [ ] **Step 3: Implement the findings column, the suggestion builder, the route and the card**

Systémový prompt pre `ask` (po anglicky): z opakovaných nálezov kontroly a zablokovaných volaní sprav jednu vetu pokynu pre `CLAUDE.md` projektu v jazyku nálezov; odpovedz presne `KIND: claude_md|rule|hook` a na druhom riadku vetu do 300 znakov, alebo `NONE`, keď sa nič neopakuje.

- [ ] **Step 4: Run the suites**

Run: `go test ./... && cd frontend && npx vitest run && npm run check`
Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add api/flow_suggestion.go api/flow_suggestion_test.go api/flow_documenter.go api/routes_flows.go api/routes_workflow_agents.go api/routes_workflow_agents_test.go db/schema.go db/db.go db/workflow_agents.go flow/ frontend/src/lib/api.ts frontend/src/lib/types.ts frontend/src/components/FlowCard.svelte frontend/src/components/FlowCard.test.ts
git commit -m "feat(flows): propose one CLAUDE.md lesson from repeated denials and review findings"
```

---

### Task 16: Jeden proces hooku na udalosť (P3-4)

**Náročnosť:** bežná — skladanie existujúcich handlerov a úprava `hooks.json`, bez nového správania

**Files:**
- Create: `hooks/composite.go`, `hooks/composite_test.go`
- Modify: `hooks/inbox.go` (`SessionEnd` ohlási koniec), `cmd/stratus/main.go` (`hookHandlers`), `cmd/stratus/mods/stratus/hooks/hooks.json` (+ kópia)
- Test: `cmd/stratus/writehooks_test.go`

**Interfaces:**
- Consumes: `Watcher`, `AgentActivity`, `Inbox`, `VoicePrompt`, `StopCheck` (úloha 9), `SessionEnd`, `Decision`.
- Produces:
  - `func combine(ds ...Decision) Decision` — prvé blokujúce rozhodnutie vyhráva so svojím dôvodom; inak sa neprázdne `Context` spoja cez `"\n\n"` v poradí.
  - `func PostTool(event HookEvent) Decision` — `Watcher` len pri `Write`, `Edit`, `NotebookEdit`; potom `AgentActivity`, `Inbox`.
  - `func Prompt(event HookEvent) Decision` — `Inbox`, `AgentActivity`, `VoicePrompt`.
  - `func Stop(event HookEvent) Decision` — `AgentActivity`, potom `StopCheck`.
  - `SessionEnd` najprv zavolá `AgentActivity(event)`.
  - `hookHandlers` + `post_tool`, `prompt`, `stop`; staré mená ostávajú pre `hooks.json`, ktoré ešte neprešli cez `refresh`.
  - `hooks.json`: PostToolUse jeden príkaz `stratus hook post_tool` (matcher `""`), UserPromptSubmit `stratus hook prompt` (`timeout` 5), Stop `stratus hook stop` (`timeout` 1860), SessionEnd `stratus hook session_end`, SessionStart `stratus hook session_start`. Ostatné udalosti bez zmeny.

- [ ] **Step 1: Write the failing tests**

```go
func TestCombine_FirstBlockWinsAndContextsJoin(t *testing.T)
func TestPostTool_RunsTheWatcherOnlyForWrites(t *testing.T)
// falošné API: tool "Edit" → príde POST /api/retrieve/dirty; tool "Bash" → nepríde; udalosť relácie príde v oboch prípadoch
func TestPrompt_JoinsTheInboxAndVoiceContext(t *testing.T)
func TestStop_ReportsTheStopBeforeItChecks(t *testing.T)     // poradie: /api/claude-sessions/events, potom /api/flows/nudge
func TestStop_BlockOfTheCheckSurvives(t *testing.T)
func TestSessionEnd_ReportsTheEnd(t *testing.T)              // POST /api/claude-sessions/events s event "session_end"
func TestHooksJSON_OneProcessPerEvent(t *testing.T)
// PostToolUse, UserPromptSubmit, Stop, SessionStart a SessionEnd majú po jednom príkaze s menami vyššie
```

Uprav `TestPluginHooks_MatchHandlers`, `TestPluginHooks_FeedSessionState`, `TestHooksJSON_CoordinatorStop`, `TestHooksJSON_VoicePrompt` a `TestHooksJSON_StopTimeoutCoversVerify` na nové mená.

- [ ] **Step 2: Run tests to verify they fail**

Run: `go test ./hooks/ ./cmd/stratus/ -run 'TestCombine|TestPostTool|TestPrompt_|TestStop_|TestSessionEnd_Reports|TestHooksJSON|TestPluginHooks' -v`
Expected: FAIL (build: `undefined: combine`, `PostTool`)

- [ ] **Step 3: Implement the composites and rewrite both `hooks.json` copies**

- [ ] **Step 4: Run the suite**

Run: `go test ./... && diff cmd/stratus/mods/stratus/hooks/hooks.json .claude/skills/stratus/hooks/hooks.json`
Expected: PASS, `diff` bez výstupu

- [ ] **Step 5: Commit**

```bash
git add hooks/composite.go hooks/composite_test.go hooks/inbox.go cmd/stratus/main.go cmd/stratus/mods/stratus/hooks/hooks.json .claude/skills/stratus/hooks/hooks.json cmd/stratus/writehooks_test.go
git commit -m "perf(hooks): one hook process per event instead of two or three"
```

---

### Task 17: Index governance bez toho, čo Claude Code načíta sám (P3-5)

**Náročnosť:** jednoduchá — jeden zoznam vzorov, čistenie riadkov a úprava popisov

**Files:**
- Modify: `db/governance.go`, `cmd/stratus/skills/governance-db/SKILL.md` (+ kópia), `mcp/tools.go` (popis `retrieve`, ak menuje pravidlá alebo skilly)
- Create: `db/governance_test.go`

**Interfaces:**
- Produces: `docGlobs` bez `.claude/rules/*.md`, `.claude/skills/**/*.md`, `.claude/agents/*.md` a `**/CLAUDE.md`; pribudne `docs/architecture.md` (typ `architecture`). `IndexGovernance` v tom istom behu zmaže riadky, ktorých cesta už nevyhovuje žiadnemu vzoru. Popis skillu `governance-db` hovorí o ADR a architektonických dokumentoch.

- [ ] **Step 1: Write the failing tests**

```go
func TestIndexGovernance_SkipsWhatClaudeCodeLoadsItself(t *testing.T)
// projekt: .claude/rules/a.md, .claude/skills/x/SKILL.md, .claude/agents/a.md, CLAUDE.md, sub/CLAUDE.md,
// docs/decisions/adr-1.md, docs/architecture.md, docs/architecture/x.md, README.md
// → zaindexované cesty sú presne posledné štyri
func TestIndexGovernance_DropsRowsOfRemovedGlobs(t *testing.T)
// vopred vložený riadok pre .claude/rules/a.md → po IndexGovernance ho hľadanie nenájde
```

- [ ] **Step 2: Run tests to verify they fail**

Run: `go test ./db/ -run TestIndexGovernance -v`
Expected: FAIL (pravidlá a `CLAUDE.md` sú v indexe)

- [ ] **Step 3: Change `docGlobs`, purge unmatched rows, update the two descriptions**

- [ ] **Step 4: Run the suite**

Run: `go test ./... && diff -r cmd/stratus/skills/governance-db .claude/skills/governance-db`
Expected: PASS, `diff` bez výstupu

- [ ] **Step 5: Commit**

```bash
git add db/governance.go db/governance_test.go cmd/stratus/skills/governance-db .claude/skills/governance-db mcp/tools.go
git commit -m "refactor(governance): index ADRs and architecture docs only"
```

---

### Task 18: Bypass len po výslovnom zapnutí, voliteľné `ask` pre `git push` (P3-6)

**Náročnosť:** náročná — bezpečnostné nastavenie: nové pole tabuľky rolí prechádza validáciou, príkazom, sidecarom a menu režimov

**Files:**
- Modify: `roles/table.go`, `roles/catalog.go` (`Validate`), `api/routes_terminals.go`, `api/routes_coordinator.go`, `terminal/meta.go`, `cmd/stratus/main.go` (`parseInitFlags`, `initClaudeCode`), `frontend/src/lib/terminals.ts`, `frontend/src/lib/types.ts`, `frontend/src/components/ModeMenu.svelte`, `frontend/src/components/RolesTable.svelte`
- Test: `roles/table_test.go`, `roles/catalog_test.go`, `api/routes_terminals_test.go`, `api/routes_coordinator_test.go`, `terminal/kinds_test.go`, `cmd/stratus/assets_test.go`, `frontend/src/lib/terminals.test.ts`, `frontend/src/components/ModeMenu.test.ts`, `frontend/src/components/RolesTable.test.ts`

**Interfaces:**
- Produces:
  - `roles.Setting.AllowBypass bool` (`json:"allow_bypass,omitempty"`). `Validate`: v bunke agenta roly chyba `<bunka>: allow_bypass is only for lead and coordinator`; `mode` `bypassPermissions` bez `allow_bypass` chyba `<bunka>: mode bypassPermissions needs allow_bypass`. `Effective`: platí hodnota bunky, ktorá vyhrala model. `Default()`: vypnuté.
  - `leadCommand(claudeBin, rcName, mode string, lead roles.Setting)` a príkaz Koordinátora pridajú `--allow-dangerously-skip-permissions` len pri `AllowBypass`.
  - Uložená tabuľka s `bypassPermissions` bez povolenia: terminál sa spustí v `default` s varovaním `Režim bez povolení nie je v tabuľke rolí povolený, Vedenie beží v režime default.`
  - `POST /api/terminals` s `permission_mode` `bypassPermissions` bez povolenia: 400 `Režim bez povolení treba najprv povoliť v tabuľke rolí (Tím → Vedenie).`
  - `terminal.CreateOptions.NoBypass`, `terminal.Info.NoBypass bool` (`json:"no_bypass,omitempty"`, v sidecare): `true` pri termináli spustenom bez prepínača. Terminály bez poľa (starší server) sa berú ako s prepínačom.
  - `stratus init --ask-git-push`: do `.claude/settings.json` pridá `"Bash(git push *)"` do `permissions.ask`, raz a bez zmeny ostatných kľúčov; bez prepínača nič.
  - Frontend: `TerminalInfo.no_bypass?: boolean`; `shiftTabPresses(from, to, noBypass = false)` — pri `noBypass` cyklus `default, acceptEdits, plan, auto`; `ModeMenu` pri `no_bypass` neponúka `bypassPermissions`; `RolesTable` má pri Vedení a Koordinátorovi zaškrtávacie pole `Povoliť režim bez povolení`.

- [ ] **Step 1: Write the failing tests**

```go
func TestDefault_HasNoBypass(t *testing.T)
func TestValidate_AllowBypassOnlyOnSessionCells(t *testing.T)
func TestValidate_BypassModeNeedsAllowBypass(t *testing.T)
func TestEffective_AllowBypassComesFromTheWinningCell(t *testing.T)   // globálna bunka s povolením, projektová bez → vypnuté
func TestLeadCommand_NoBypassFlagByDefault(t *testing.T)              // argumenty neobsahujú "--allow-dangerously-skip-permissions"
func TestLeadCommand_BypassFlagWhenAllowed(t *testing.T)
func TestLaunchCoordinator_BypassFlagFollowsTheCell(t *testing.T)
func TestHandleCreateTerminal_BypassModeNeedsAllowBypass(t *testing.T) // 400 s presným textom
func TestHandleCreateTerminal_StoresNoBypass(t *testing.T)            // opts.NoBypass true bez povolenia, false s ním
func TestLeadOptions_StoredBypassWithoutAllowFallsBack(t *testing.T)  // režim "default" a varovanie
func TestSidecar_KeepsNoBypass(t *testing.T)
func TestInit_AskGitPush_AddsTheRuleOnce(t *testing.T)                // dvakrát init → jedna položka; cudzie kľúče settings.json ostali
func TestInit_WithoutTheFlagWritesNoAskRule(t *testing.T)
```

```ts
it('should skip bypass in the cycle when the terminal runs without it') // shiftTabPresses('default','auto',true) === 3; bez tretieho argumentu 4
it('should return null for bypass when the terminal runs without it')   // shiftTabPresses('plan','bypassPermissions',true) === null
it('should hide the bypass option when the terminal runs without it')   // ModeMenu
it('should send allow_bypass when the checkbox is ticked')              // RolesTable: PUT /roles s lead.allow_bypass true
```

Uprav `TestLeadCommand_VedenieModelEffortModeAndRemoteControl`, testy Koordinátora, ktoré prepínač očakávajú, a `TestResumeFlow_KeepsTheStoredPermissionMode` z úlohy 6 (bunka s `bypassPermissions` potrebuje `allow_bypass`).

- [ ] **Step 2: Run tests to verify they fail**

Run: `go test ./roles/ ./api/ ./terminal/ ./cmd/stratus/ -run 'Bypass|TestInit_' -v; cd frontend && npx vitest run src/lib/terminals.test.ts src/components/ModeMenu.test.ts`
Expected: FAIL (build: `AllowBypass`)

- [ ] **Step 3: Implement the field end to end and the init flag**

- [ ] **Step 4: Run the suites**

Run: `go test ./... && cd frontend && npx vitest run && npm run check`
Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add roles/ api/routes_terminals.go api/routes_terminals_test.go api/routes_coordinator.go api/routes_coordinator_test.go terminal/meta.go terminal/kinds_test.go cmd/stratus/main.go cmd/stratus/assets_test.go frontend/src/lib/terminals.ts frontend/src/lib/terminals.test.ts frontend/src/lib/types.ts frontend/src/components/ModeMenu.svelte frontend/src/components/ModeMenu.test.ts frontend/src/components/RolesTable.svelte frontend/src/components/RolesTable.test.ts
git commit -m "feat(permissions): pass the bypass flag only when the roles table allows it"
```

---

### Task 19: Kontrakt transkriptu — vzorka, živá kontrola a upozornenie (P3-7)

**Náročnosť:** bežná — testy nad existujúcim čítaním a jedno počítadlo v kontrole relácií

**Files:**
- Create: `api/testdata/transcript-2.1.353.jsonl`, `api/transcript_contract_test.go`
- Modify: `api/routes_sessions.go` (príznak prázdnej spotreby), `api/routes_session_check.go`, `Makefile` (`check-transcript`), `frontend/src/lib/types.ts`, `frontend/src/components/SessionsCheck.svelte`
- Test: `api/routes_session_check_test.go`, `frontend/src/components/SessionsCheck.test.ts`

**Interfaces:**
- Consumes: čítanie spotreby relácie z transkriptu, ktoré volá `readSessionUsage`; `sessionTranscriptAllowed`.
- Produces:
  - Vzorka: najviac 40 riadkov so štruktúrou skutočného transkriptu Claude Code 2.1.353 — riadok používateľa, odpovede asistenta s `message.usage` (z toho dva riadky s tým istým `message.id`), riadok výsledku nástroja. Texty sú nahradené `x`, cesty `/p`, identifikátory vymyslenými hodnotami; žiadny obsah skutočnej relácie.
  - `Server.usageUnreadable` (množina relácií s mutexom): relácia, ktorej transkript má aspoň jeden riadok `"type":"assistant"`, ale čítanie vráti nulu tokenov; do logu raz na reláciu.
  - `GET /api/sessions/check` + `"usage_unreadable": int`.
  - `make check-transcript` → `STRATUS_LIVE_TRANSCRIPT=1 go test ./api -run TestTranscriptContract_Live -count=1 -v`.
  - `SessionsCheck` pri `usage_unreadable > 0`: `Spotrebu <N> relácií sa nepodarilo prečítať z transkriptu. Formát sa mohol zmeniť; spusti make check-transcript.`

- [ ] **Step 1: Write the failing tests**

```go
func TestReadUsage_Fixture_2_1_353(t *testing.T)
// TokensIn (input + cache read + cache creation) a TokensOut sa rovnajú súčtom spočítaným ručne zo vzorky
// a zapísaným v teste ako čísla; správa s opakovaným message.id sa ráta raz
func TestReadUsage_AssistantLinesWithoutUsageAreFlagged(t *testing.T)
// transkript s riadkami "type":"assistant" bez poľa usage → po udalosti stop je usage_unreadable 1
func TestSessionsCheck_ReportsUnreadableUsage(t *testing.T)
func TestTranscriptContract_Live(t *testing.T)
// bez STRATUS_LIVE_TRANSCRIPT=1 t.Skip. Najnovší *.jsonl pod ~/.claude/projects/*/ zmenený za 7 dní s aspoň 20 riadkami:
// TokensIn > 0, TokensOut > 0, model neprázdny; inak Fatalf("transcript format changed? version %s", verzia z transkriptu)
```

```ts
it('should warn when the usage of some sessions could not be read')
```

- [ ] **Step 2: Run tests to verify they fail**

Run: `go test ./api/ -run 'TestReadUsage|TestSessionsCheck_ReportsUnreadable' -v`
Expected: FAIL (chýba vzorka a pole `usage_unreadable`)

- [ ] **Step 3: Build the fixture, add the flag, the Makefile target and the warning**

Vzorku postav z transkriptu vlastnej relácie (najnovší `*.jsonl` pod `~/.claude/projects/`), ponechaj len kľúče a čísla, ktoré čítanie potrebuje, a pred commitom over, že v nej neostal text, cesta ani meno zo skutočnej relácie.

- [ ] **Step 4: Run the suites and the live check**

Run: `go test ./... && make check-transcript && cd frontend && npx vitest run && npm run check`
Expected: PASS; živá kontrola vypíše verziu Claude Code z transkriptu

- [ ] **Step 5: Commit**

```bash
git add api/testdata/transcript-2.1.353.jsonl api/transcript_contract_test.go api/routes_sessions.go api/routes_session_check.go api/routes_session_check_test.go Makefile frontend/src/lib/types.ts frontend/src/components/SessionsCheck.svelte frontend/src/components/SessionsCheck.test.ts
git commit -m "test(usage): pin the transcript format with a fixture, a live check and a visible warning"
```

---

### Task 20: Preč so zapisovacími trasami starých workflowov (R-1)

**Náročnosť:** bežná — mazanie naprieč API a dashboardom, čítanie histórie musí ostať

**Files:**
- Delete: `api/prefetch.go`, `api/prefetch_test.go`, `api/brief.go`, `api/brief_test.go`
- Modify: `api/server.go` (trasy, `SetEventBus` bez prefetchera), `api/routes_orchestration.go` a ďalšie súbory s handlermi, ktoré ostanú bez trasy, `frontend/src/lib/api.ts`, `frontend/src/components/WorkflowActivity.svelte`
- Create: `api/routes_legacy_workflows_test.go`

**Interfaces:**
- Zanikajú trasy: `POST /api/workflows`; `PUT /api/workflows/{id}/phase`, `/plan`, `/design`, `/summary`; `POST /api/workflows/{id}/delegate`, `/tasks`, `/tasks/{index}/start`, `/complete`, `/reset`, `/skip`; `PATCH /api/workflows/{id}/session`; `GET /api/workflows/{id}/dispatch`, `/brief`. S nimi ich handlery a pomocné funkcie, ktoré nemajú iného volajúceho.
- Ostávajú: `GET /api/past`, `GET /api/workflows`, `GET /api/workflows/{id}` a jeho čítacie podtrasy (`summary`, `summary.md`, `agents`, `logs`, `agents/{agent}/transcript`, `denials`, `run-summary`, `comparison`), `POST /api/workflows/{id}/abort`, `DELETE /api/workflows/{id}`, trasy `/api/workflow-agents…`.
- Frontend: z `api.ts` zmiznú `transitionPhase`, `setTasks`, `startTask`, `completeTask`, `updateWorkflowSummary`, `resetTask`, `skipTask`; `WorkflowActivity.svelte` stratí tlačidlá na reset a preskočenie úlohy.
- Metódy balíka `orchestration` ostávajú.

- [ ] **Step 1: Write the failing tests**

```go
func TestLegacyWorkflowWriteRoutes_AreGone(t *testing.T)
// každá zaniknutá metóda+cesta s existujúcim workflowom → odpoveď nie je 2xx (404 alebo 405) a workflow sa nezmenil
func TestLegacyWorkflowReadRoutes_StillAnswer(t *testing.T)
// GET /api/workflows, GET /api/workflows/{id}, GET …/agents, GET /api/past → 200; POST …/abort a DELETE fungujú
```

- [ ] **Step 2: Run tests to verify they fail**

Run: `go test ./api/ -run TestLegacyWorkflow -v`
Expected: FAIL (zapisovacie trasy odpovedajú 2xx)

- [ ] **Step 3: Remove the routes, handlers, prefetcher, brief and the frontend callers**

- [ ] **Step 4: Run the suites and look for leftovers**

Run: `go build ./... && go vet ./api/ && go test ./... && cd frontend && npx vitest run && npm run check && cd .. && grep -rnE "workflows/[^ ]*/(phase|delegate|dispatch|brief|tasks)" cmd/stratus/skills cmd/stratus/agents cmd/stratus/mods mcp hooks`
Expected: PASS; `grep` bez výstupu

- [ ] **Step 5: Commit**

```bash
git add -A api/ frontend/src/lib/api.ts frontend/src/components/WorkflowActivity.svelte
git commit -m "refactor(api): remove the write routes of the earlier workflows, the prefetcher and briefs"
```

---

### Task 21: `guardian_baselines` → `wiki_state` (R-2)

**Náročnosť:** bežná — malá zmena, ale s prenosom dát v existujúcich databázach

**Files:**
- Delete: `db/baselines.go`
- Create: `db/wiki_state.go`, `db/wiki_state_test.go`
- Modify: `db/schema.go`, `db/db.go` (`migrate`), `internal/wikihost/staleness.go`, `internal/wikihost/staleness_test.go`, `internal/wikihost/host_test.go`

**Interfaces:**
- Produces: tabuľka `wiki_state (key TEXT PRIMARY KEY, value TEXT NOT NULL, updated_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')))`; `func (d *DB) GetWikiState(key string) (string, error)` (`""`, keď kľúč nie je); `func (d *DB) SetWikiState(key, value string) error`. `GetBaseline` a `SetBaseline` zanikajú.
- Prenos v `migrate()`, v jednej transakcii a len keď `guardian_baselines` existuje: `INSERT OR IGNORE INTO wiki_state (key, value, updated_at) SELECT key, value, updated_at FROM guardian_baselines`, potom `DROP TABLE guardian_baselines`. DDL v `schema.go` beží pred prenosom, preto do neho nepatrí `CREATE TABLE guardian_baselines` ani `DROP TABLE IF EXISTS guardian_baselines`.

- [ ] **Step 1: Write the failing tests**

```go
func TestMigrate_MovesGuardianBaselinesToWikiState(t *testing.T)
// súbor databázy so starou tabuľkou a riadkom wiki_last_head_sha=abc → po otvorení GetWikiState("wiki_last_head_sha") == "abc"
// a sqlite_master nemá guardian_baselines
func TestMigrate_KeepsTheNewerWikiState(t *testing.T)
// wiki_state už má wiki_last_head_sha=new a stará tabuľka abc → ostane "new"
func TestMigrate_FreshDatabaseHasNoGuardianTable(t *testing.T)
func TestWikiState_SetThenGet(t *testing.T)                 // neznámy kľúč "" bez chyby; Set prepíše hodnotu
```

- [ ] **Step 2: Run tests to verify they fail**

Run: `go test ./db/ -run 'TestMigrate_|TestWikiState' -v`
Expected: FAIL (build: `undefined: GetWikiState`)

- [ ] **Step 3: Implement the table, the migration and the two methods; switch `wikihost` to them**

- [ ] **Step 4: Run the suite**

Run: `go test ./... && grep -rn "guardian_baselines\|GetBaseline\|SetBaseline" --include=*.go . | grep -v "^./db/db.go\|^./db/wiki_state_test.go"`
Expected: PASS; `grep` bez výstupu (meno starej tabuľky ostáva len v migrácii a v jej teste)

- [ ] **Step 5: Commit**

```bash
git add -A db/ internal/wikihost/
git commit -m "refactor(db): move the wiki's stored head from guardian_baselines to wiki_state"
```

---

### Task 22: Presné texty v zhrnutí po `init` a v README evalov (R-3)

**Náročnosť:** jednoduchá — jedna funkcia skladaná z vložených súborov a oprava jedného dokumentu

**Files:**
- Modify: `cmd/stratus/main.go` (`printInitSummary`), `evals/stratus/README.md`
- Test: `cmd/stratus/assets_test.go`

**Interfaces:**
- Produces: `func initSummary() string` — zoznam skillov z adresárov `skillsFS` (ako `/<meno>`), agentov z `agentsFS`, pravidiel z `rulesFS` a mien hookov z vloženého `hooks.json`; riadok o indexe znie `ADRs and architecture docs are indexed for retrieve`. `printInitSummary` ho vypíše. Ručne písané zoznamy zanikajú.
- `evals/stratus/README.md`: namiesto `stratus:delivery-*` mená agentov rolí v plugine (`stratus:kontrola`, `stratus:navrh-a-plan`, `stratus:diagnostika`, `stratus:implementacia`); ostatné vety over oproti cieľu `eval-plugin` v `Makefile` a súborom prípadov.

- [ ] **Step 1: Write the failing test**

```go
func TestInitSummary_ListsWhatShips(t *testing.T)
// obsahuje "/<meno>" každého adresára vo vložených skills/, "koordinator", "navrh-a-plan", "karpathy-principles";
// neobsahuje "frontend-design", "system-reminder", "delivery-", "CLAUDE.md, rules, skills"
```

- [ ] **Step 2: Run test to verify it fails**

Run: `go test ./cmd/stratus/ -run TestInitSummary -v`
Expected: FAIL (build: `undefined: initSummary`)

- [ ] **Step 3: Implement `initSummary` and fix the README**

- [ ] **Step 4: Run the suite and look for stale names**

Run: `go test ./cmd/stratus/ && grep -rn "delivery-" evals/ Makefile cmd/stratus/main.go`
Expected: PASS; `grep` bez výstupu

- [ ] **Step 5: Commit**

```bash
git add cmd/stratus/main.go cmd/stratus/assets_test.go evals/stratus/README.md
git commit -m "fix(init): build the init summary from what ships; correct the evals README"
```

---

### Task 23: Skill `/release` v tomto repozitári (P2-5)

**Náročnosť:** jednoduchá — jeden súbor s presne daným postupom

**Files:**
- Create: `.claude/skills/release/SKILL.md` (len v repozitári; nie v `cmd/stratus/skills`)

**Interfaces:**
- Consumes: `make release VERSION=x.y.z`, `make check-transcript` (úloha 19), `make test-app`, `POST /api/system/restart`, `GET /api/health`.
- Produces (obsah skillu; frontmatter `name: release`, `description`, `disable-model-invocation: true`, `argument-hint: x.y.z`), kroky v tomto poradí:
  1. Verzia z argumentu v tvare `x.y.z`; bez nej sa spýtaj a nepokračuj.
  2. Kontroly, pri neúspechu zastav a povedz prečo: práca je zlúčená v `main`; `git status` je čistý; zmeny vo `frontend/src` sú commitnuté (release pridáva len `cmd/stratus/static/` a `version.go`); `go test ./...`; `cd frontend && npx vitest run && npm run check`; `make test-app`, ak sa od posledného tagu menil `cmd/stratus-app`; `make check-transcript`.
  3. Ak má hlavný checkout cudziu necommitnutú prácu, nesiahaj na ňu a vydaj z dočasného worktree `origin/main` (`git worktree add -b release-vX.Y.Z <dočasný adresár> origin/main`, symlink na `frontend/node_modules`, `GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0=push.default GIT_CONFIG_VALUE_0=upstream make release VERSION=X.Y.Z`, potom `unlink` symlinku, `git worktree remove`, `git branch -d`).
  4. Vydanie len cez `make release VERSION=x.y.z`; nikdy ručný tag.
  5. Over `gh release view vX.Y.Z` a že release commit obsahuje `cmd/stratus/static/`.
  6. Nasadenie až po výslovnom súhlase používateľa: binárku zostav z tagu (`git archive`), starú zálohuj, novú presuň cez `mv`; servery nájdi cez `pgrep -f "stratus serve"`; každý reštartuj cez `POST /api/system/restart`, keď žiadna jeho relácia nepracuje; počkaj na novú verziu v `GET /api/health`. Server nikdy nespúšťaj s prostredím relácie Claude Code. Okno treba po reštarte zavrieť a otvoriť.
  7. Správa: verzia, commit, odkaz na vydanie, čo sa reštartovalo a čo ostáva na používateľa.
- Bez názvov projektov, portov a ciest používateľa.

- [ ] **Step 1: Write `.claude/skills/release/SKILL.md`**

- [ ] **Step 2: Verify the skill**

Run: `head -6 .claude/skills/release/SKILL.md && grep -c "make release VERSION" .claude/skills/release/SKILL.md && grep -nE "/home/|:4[0-9]{4}" .claude/skills/release/SKILL.md`
Expected: frontmatter s `disable-model-invocation: true`; počet aspoň 1; posledný `grep` bez výstupu

`stratus refresh` ho nezmaže: `pruneRemovedAssets` sa pozerá len na súbory s uloženým hashom, teda na to, čo Stratus sám zapísal.

- [ ] **Step 3: Commit**

```bash
git add .claude/skills/release/SKILL.md
git commit -m "docs(skills): add the user-invoked /release skill for this repository"
```

---

### Task 24: `CLAUDE.md` bez architektúry, `docs/architecture.md`, README (P2-6)

**Náročnosť:** bežná — tri dokumenty podľa konečného stavu kódu a dva testy rozpočtu

**Files:**
- Create: `docs/architecture.md`
- Modify: `CLAUDE.md`, `README.md`, `.claude/rules/config-validation.md`, `.claude/rules/api-parameter-passthrough.md`
- Test: `cmd/stratus/assets_test.go`

**Interfaces:**
- Consumes: stav po úlohách 1–23.
- Produces:
  - `docs/architecture.md`: časti Architecture, Package Map, Flow, Role agents and rules, Koordinátor a Models and usage z dnešného `CLAUDE.md`, prepísané podľa konečného stavu (inštrukcie MCP podľa roly, `lead_terminal` a odovzdanie flowu, `lead`, `fresh-context`, pripomienky a `verify`, merač a upozornenia, `allow_bypass`, zložené hooky, `wiki_state`, zaniknuté trasy workflowov).
  - `CLAUDE.md` (po anglicky, najviac 8 000 B): Build & Run (príkazy vrátane `make check-transcript`); pasce, ktoré z kódu nevidno (frontend treba zostaviť pred `go build`; hook blokuje kódom 2, nikdy `continue: false`; MCP je len proxy na API; repozitár sleduje kópie v `.claude/` a rozpočty textu strážia testy; nový stĺpec patrí do `schema.go` aj `migrations`; konfigurácia sa číta len pri štarte); rozhodnutia (flow sleduje Superpowers a nič nebráni; plán realizuje Vedenie, Koordinátor len na požiadanie; schvaľuje len používateľ; flow patrí záložke Vedenia; hooky pravidiel čítajú príkaz ako text); konvencie; odkaz na `docs/architecture.md` a na `/release`.
  - Pravidlá `config-validation.md` a `api-parameter-passthrough.md` dostanú frontmatter `paths:` s `"api/**/*.go"` a `"config/**/*.go"`.
  - `README.md`: Features (Flow, Roles, Hooks, Dashboard), Desktop app (pustenie súboru, notifikácie nákladov), Skills, API Reference (nové trasy z úloh 6–15, zaniknuté z úlohy 20, bez časti Briefs), Configuration (`verify`, `cost`), Release Process (odkaz na `/release`).

- [ ] **Step 1: Write the failing tests**

```go
func TestRepoClaudeMD_Budget(t *testing.T)
// ../../CLAUDE.md: najviac 8000 bajtov; nemá nadpisy "## Architecture" ani "## Package Map"; obsahuje "docs/architecture.md"
func TestRepoRules_APIRulesAreScoped(t *testing.T)
// ../../.claude/rules/config-validation.md a api-parameter-passthrough.md začínajú "---\npaths:\n"
```

- [ ] **Step 2: Run tests to verify they fail**

Run: `go test ./cmd/stratus/ -run 'TestRepoClaudeMD|TestRepoRules' -v`
Expected: FAIL (`CLAUDE.md` má 16 884 B a nadpis `## Package Map`)

- [ ] **Step 3: Write `docs/architecture.md`, trim `CLAUDE.md`, scope the two rules, update `README.md`**

Každé tvrdenie over v kóde vetvy (názvy trás cez `grep -n "HandleFunc" api/`), nie podľa tohto plánu.

- [ ] **Step 4: Run everything**

Run: `go test ./... && make test-app && cd frontend && npx vitest run && npm run check`
Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add CLAUDE.md README.md docs/architecture.md .claude/rules/config-validation.md .claude/rules/api-parameter-passthrough.md cmd/stratus/assets_test.go
git commit -m "docs: move the architecture out of CLAUDE.md and describe the final state"
```

---

## Živé kontroly po realizácii

Testy nepokryjú správanie skutočného okna a TUI Claude Code. Tieto kontroly robí Vedenie s používateľom po poslednej úlohe, pred vydaním:

1. V okne `stratus-app` pustiť súbor zo správcu súborov do terminálu Vedenia: cesta sa napíše do príkazového riadku; pustenie mimo terminálu okno nikam nepresmeruje.
2. „Čistý kontext a pokračuj v pláne“ na skutočnej relácii: `/clear` prebehne, flow ostane na karte a pokračovací prompt príde až potom.
3. `claude --resume <id> --fork-session`: SessionStart príde so `source` `fork` a flow prejde na novú reláciu.
4. Vedenie so schváleným plánom zastaví pred koncom: príde pripomienka; po pokyne „prestaň“ príde najviac jedna. S `verify` nastaveným na `false` relácia dostane koniec výstupu.
5. Prah `session_usd` 0,01: okno pošle jednu notifikáciu.
6. Koordinátor pošle výsledok Vedeniu s novým tvarom mena; `/resume` ukáže relácie Vedenia s rôznymi menami.
7. Terminál bez `allow_bypass`: Shift+Tab prejde štyri režimy a menu neponúka „bez povolení“.
8. `/mcp` alebo `/context` v relácii Vedenia a Koordinátora: inštrukcie Stratusu sú celé, neorezané.
9. `stratus refresh` v projekte s upravenou kópiou zrušeného skillu: kópia ostane a je vymenovaná.
