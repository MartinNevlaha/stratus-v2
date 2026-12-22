# Živí agenti v karte flowu — plán

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Karta bežiaceho flowu ukazuje animovaný strom bežiacich agentov s aktuálnym krokom a po kliknutí ich posledné kroky naživo.

**Architecture:** `api/agent_live.go` prečíta koniec prepisu agenta a zistí kroky a bežiace volanie (`tool_use` bez `tool_result`). Nová cesta `GET /api/flows/{id}/agents` ho pridá k riadkom agentov z databázy. Komponent `FlowAgents.svelte` v karte flowu ju číta a kreslí strom.

**Tech Stack:** Go 1.26, Svelte 5 (runes), vitest + jsdom; žiadna nová závislosť.

**Spec:** `docs/superpowers/specs/2026-12-22-zivi-agenti-vo-flowe-design.md`

## Global Constraints

- Koniec prepisu: 256 KB. Kroky: posledných 8. Ticho: 3 min bez zápisu do prepisu; pri bežiacom kroku 1 h.
- Obnovovanie: každé 2 s, len kým v karte beží agent; inak pri zmene `appState.workflowActivityCounter`.
- Nečitateľný alebo chýbajúci prepis nie je chyba: riadok je bez `live`.
- Žiadny nový hook, stĺpec v databáze ani závislosť. Tabuľka na karte Agents sa nemení.
- Text z prepisu sa vypisuje ako text, nikdy `{@html}`.
- Kód, komentáre a commity po anglicky, texty pre používateľa po slovensky. V testoch neutrálne názvy (`shop`, `/p`).
- `cmd/stratus/static/` sa necommituje (robí to vydanie).

## Review Focus

1. Prepis práve dopisovaný: posledný riadok je neúplný JSON. Kroky pred ním sa ukážu, nič nespadne. (test v úlohe 1)
2. Súbežné volania: jedno skončilo, druhé beží. Aktuálny je ten bežiaci. (test v úlohe 1)
3. Koniec súboru začína uprostred riadku alebo je jeden riadok dlhší než 256 KB: žiadna chyba, najviac prázdne kroky. (test v úlohe 1)
4. Agent zabitý uprostred kroku: po hodine bez zápisu je tichý, nepulzuje navždy. (test v úlohe 1)
5. Agent skončí, kým je otvorený jeho detail, alebo jedno načítanie zlyhá: detail zmizne s riadkom, resp. ostane posledný známy stav; karta sa nezosype. (test v úlohe 3)

---

### Task 1: Aktuálny krok z konca prepisu

**Náročnosť:** bežná — jeden nový súbor, ale neúplné riadky, súbežné volania a časy

**Files:**
- Create: `api/agent_live.go`
- Test: `api/agent_live_test.go`

**Interfaces:**
- Consumes: `TranscriptStep`, `toolInputSummary`, `clip`, `maxStepText`, `maxStepSummary` z `api/agent_transcript.go`
- Produces:
  ```go
  type AgentLive struct {
      Steps     []TranscriptStep `json:"steps"`                // the last 8, oldest first
      Current   *TranscriptStep  `json:"current,omitempty"`    // the newest tool call without a result; nil = thinking
      Quiet     bool             `json:"quiet"`
      LastWrite time.Time        `json:"last_write"`
  }
  func readAgentLive(path, root string, now time.Time) (AgentLive, error)
  ```
  `root` sa odreže z ciest v `Summary` (`/p/shop/a.go` → `shop/a.go`); prázdny `root` nič nemení.

- [ ] **Step 1: Napíš padajúce testy.** Prepis zapíš do `t.TempDir()`, čas zápisu nastav cez `os.Chtimes`, `now` podaj ako parameter.
  - `TestReadAgentLive_CallWithoutResultIsCurrent`: Read s výsledkom, potom Bash `go test ./...` bez výsledku → `Current.Name == "Bash"`, `Current.Summary == "go test ./..."`, `len(Steps) == 2`.
  - `TestReadAgentLive_AllCallsAnsweredIsThinking` → `Current == nil`.
  - `TestReadAgentLive_ParallelCallsPickTheRunningOne`: volania `t1`, `t2`, výsledok len pre `t2` → `Current` je `t1`.
  - `TestReadAgentLive_IgnoresAHalfWrittenLastLine`: posledný riadok `{"type":"assis` → bez chyby, `len(Steps)` podľa celých riadkov.
  - `TestReadAgentLive_TailStartsMidLine`: 300 KB výplne v prvom riadku, za ním jeden Read → `len(Steps) == 1`; samotný 300 KB riadok → `len(Steps) == 0`, bez chyby.
  - `TestReadAgentLive_KeepsTheLastEightSteps`: 12 volaní → `len(Steps) == 8`, posledný je dvanásty.
  - `TestReadAgentLive_TrimsTheProjectRoot`: `/p/shop/a.go` s `root` `/p` → `shop/a.go`.
  - `TestReadAgentLive_Quiet` (tabuľka): bez bežiaceho kroku 2 min → false, 4 min → true; s bežiacim krokom 4 min → false, 61 min → true.
- [ ] **Step 2: Spusti** `go test ./api -run TestReadAgentLive`. Očakávané: nekompiluje sa, `undefined: readAgentLive`.
- [ ] **Step 3: Implementuj `readAgentLive`.** `Seek` na posledných 256 KB a pri skoku zahoď prvý riadok. Volania páruj podľa `tool_use.id` a `tool_result.tool_use_id`. `LastWrite` je čas zmeny súboru. Volanie `SubagentHandback` preskoč.
- [ ] **Step 4: Spusti** ten istý príkaz. Očakávané: PASS.
- [ ] **Step 5: Commit** `feat(api): read an agent's running step from its transcript`

### Task 2: `GET /api/flows/{id}/agents`

**Náročnosť:** jednoduchá — jedna čítacia cesta nad hotovými funkciami

**Files:**
- Modify: `api/routes_flows.go` (registrácia), `api/agent_live.go` (handler), `README.md` (tabuľka API), `docs/architecture.md` (veta k agentom)
- Test: `api/agent_live_test.go`

**Interfaces:**
- Consumes: `readAgentLive`; `newAgentRow`, `s.agentRoles`, `subagentTranscriptPath`, `s.flows.Get`, `s.db.ListWorkflowAgents`, `s.projectRoot`
- Produces: `{"agents": [agentRow + "live"?: AgentLive]}` v poradí databázy; `live` majú len agenti so `status == "running"` a čitateľným prepisom. Neznámy flow: 404.

- [ ] **Step 1: Napíš padajúce testy** cez HTTP handler z `flowTestServer`, flow vytvor ako `flowAgentServer`.
  - `TestHandleFlowAgents_RunningAgentHasItsCurrentStep`: agent `a1` s prepisom v `<dir>/sess/subagents/agent-a1.jsonl` s bežiacim Bash → 200, `agents[0].live.current.name == "Bash"`.
  - `TestHandleFlowAgents_MissingTranscriptLeavesLiveOut` → 200, riadok bez kľúča `live`.
  - `TestHandleFlowAgents_DoneAgentHasNoLive` → 200, `status == "done"`, bez `live`.
  - `TestHandleFlowAgents_NoAgentsIsAnEmptyList` → `"agents":[]`.
  - `TestHandleFlowAgents_UnknownFlowIs404`.
- [ ] **Step 2: Spusti** `go test ./api -run TestHandleFlowAgents`. Očakávané: FAIL (404 namiesto 200).
- [ ] **Step 3: Implementuj** `func (s *Server) handleFlowAgents(w http.ResponseWriter, r *http.Request)` a zaregistruj `GET /api/flows/{id}/agents`. Keď má flow `Worktree`, je `root` ten, inak `s.projectRoot`. Doplň README a architektúru.
- [ ] **Step 4: Spusti** `go test ./api`. Očakávané: PASS.
- [ ] **Step 5: Commit** `feat(api): list a flow's agents with what they do now`

### Task 3: Strom agentov v karte flowu

**Náročnosť:** bežná — nový komponent s časovaním a animáciami, zapojený do existujúcej karty

**Files:**
- Create: `frontend/src/components/FlowAgents.svelte`, `frontend/src/components/FlowAgents.test.ts`
- Modify: `frontend/src/components/FlowCard.svelte` (pod `.steps`), `frontend/src/components/FlowCard.test.ts` (mock API), `frontend/src/lib/api.ts`, `frontend/src/lib/types.ts`, `frontend/src/lib/flow.ts`, `frontend/src/lib/flow.test.ts`

**Interfaces:**
- Consumes: cesta z úlohy 2; `agentModelLine`, `roleLabel`, `appState.workflowActivityCounter`
- Produces:
  ```ts
  interface AgentLive { steps: TranscriptStep[]; current?: TranscriptStep; quiet: boolean; last_write: string }
  interface FlowAgent extends WorkflowAgent { live?: AgentLive }
  getFlowAgents(id: string): Promise<{ agents: FlowAgent[] }>
  type ActivityKind = 'write' | 'read' | 'run' | 'think' | 'use'
  activityOf(step?: TranscriptStep): { kind: ActivityKind; verb: string }
  // FlowAgents props: { flowId: string; lead: '' | 'Vedenie' | 'Koordinátor' }
  ```

- [ ] **Step 1: Napíš padajúce testy.**
  - `flow.test.ts`, `activityOf`: `Write`/`Edit`/`NotebookEdit` → `write`, „upravuje“; `Read`/`Grep`/`Glob` → `read`, „číta“; `Bash` → `run`, „spúšťa“; iný nástroj → `use`, „používa“; text → `think`, „píše“; `undefined` → `think`, „premýšľa“.
  - `FlowAgents.test.ts` (mock `$lib/api`, falošné časovače):
    - bežiaci agent s `current` Bash: riadok obsahuje „Implementácia“, „úloha 4“, „spúšťa“, `go test ./...`; ikona má triedu `run`.
    - klik na riadok: `aria-expanded="true"`, viditeľné kroky, „sonnet/medium“ a „12 volaní“; druhý klik ho zavrie.
    - `quiet: true`, posledný zápis pred 4 min: text „ticho 4 min“, riadok nemá triedu `live`.
    - agent bez `live`: riadok s rolou a časom, bez pádu.
    - `done` agent je štítok pod stromom, kontrola s „PASS“; `failed` má „zlyhal“.
    - s bežiacim agentom sa po 2 s načíta znova; bez bežiaceho agenta sa po 10 s nenačíta; po odpojení komponentu tiež nie.
    - druhé načítanie zlyhá: riadok ostane. Agent s otvoreným detailom skončí: riadok aj detail zmiznú, pribudne štítok.
    - `lead` je „Vedenie“ a nebeží nikto: „pracuje samo, bez agentov“; traja bežia: „čaká na 3 agentov“; bez `lead` a bez agentov sa nevykreslí nič.
  - `FlowCard.test.ts`: bežiaci flow vykreslí strom, dokončený flow `getFlowAgents` nevolá.
- [ ] **Step 2: Spusti** `cd frontend && npx vitest run src/components/FlowAgents.test.ts src/components/FlowCard.test.ts src/lib/flow.test.ts`. Očakávané: FAIL, komponent neexistuje.
- [ ] **Step 3: Implementuj.** Vzhľad podľa makety: zvislá čiara od vedúceho, k agentom odbočky s putujúcou bodkou, okrúhla ikona 44 px, karta agenta je `<button>`. Farby rolí: plan `#d2a8ff`, diagnose `#ffa657`, implement `#58a6ff`, review `#3fb950`, vedúci `#f2cc60`, bez roly `#8b949e`. Agent bez roly sa volá podľa `agent_type`. Animácie len cez CSS `transform`/`opacity` a vypnuté pri `prefers-reduced-motion: reduce`. `FlowCard` podá `lead`: „Koordinátor“ pri `coordinatorShown`, inak „Vedenie“ pri `leadRunning`, inak prázdne.
- [ ] **Step 4: Spusti** `npx vitest run && npm run check`. Očakávané: všetko prejde, 0 chýb.
- [ ] **Step 5: Over naživo.** Zostav frontend aj binár do dočasného priečinka, spusti na voľnom porte s dočasným `STRATUS_DATA_DIR` v dočasnom projekte, cez API založ flow, troch agentov a ich prepisy. Snímky pri šírke 400 a 700 px; konzola bez chýb. Potom vráť `cmd/stratus/static/`.
- [ ] **Step 6: Commit** `feat(ui): show the flow's running agents as a live tree`
