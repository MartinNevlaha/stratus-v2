# Vedenie realizuje schválený plán samo — plán realizácie

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Po schválení plánu ho realizuje Vedenie samo, Koordinátor sa spúšťa len na požiadanie, a krok spustený pred založením flowu sa zobrazuje ako bežiaci od skutočného začiatku.

**Architecture:** `POST /api/flows/{id}/approve` spustí Koordinátora len s `"coordinator": true`, ktoré pošle MCP `flow_approve`; inak len zapíše schválenie a `flow_approve` povie Vedeniu, nech plán realizuje samo. Pokyny pre Vedenie to vysvetlia. Karta flowu ponúkne „Spustiť Koordinátora“ len flowu, ktorý Koordinátora už mal. `Tracker.takePre` nastaví prevzatý krok na bežiaci.

**Tech Stack:** Go 1.25 (api, mcp, hooks, roles, flow), Svelte 5 + TypeScript + vitest (frontend).

**Spec:** `docs/superpowers/specs/2026-12-18-vedenie-realizuje-plan-design.md`

## Global Constraints

- Texty pre používateľa a Vedenie po slovensky presne podľa plánu; kód, komentáre a commity po anglicky.
- TDD: najprv padajúci test, potom kód. `gofmt` na zmenených Go súboroch.
- Overenie: `go vet ./... && go test ./...` v koreni; pri frontende `cd frontend && npx vitest run && npm run check` (0 chýb).
- Koordinátor ostáva celý (worktree, pripomienky, obmedzenie agentov, definícia), len sa nespúšťa automaticky.
- Žiadny prepínač v Nastaveniach.
- Plán nesmú realizovať naraz Vedenie aj Koordinátor.

## Review Focus

1. Opätovné schválenie bez `coordinator`, keď Koordinátor flowu ešte beží: Vedenie musí počuť, že plán robí Koordinátor (inak dve realizácie). Test v úlohe 1.
2. Odpoveď staršieho servera bez kľúča `requested`: text `flow_approve` ostane ako dnes. Test v úlohe 1.
3. Model pošle `coordinator` ako reťazec `"true"`: berie sa ako nevypýtaný (posiela sa len booleovské true). Test v úlohe 1.
4. Flow schválený starou verziou (Koordinátor zaznamenaný, záložka zavretá): tlačidlo ostáva. Pokrýva existujúci test karty „offer the start again when the recorded coordinator terminal is not live“ (úloha 3).
5. Prevzatý krok, ktorý flow nemá: flow ho nezíska, len história. Test v úlohe 4.

---

### Task 1: Schválenie bez Koordinátora

**Náročnosť:** bežná — tri balíky (api, mcp) a úprava 18 volaní testovacieho pomocníka, bez nových rozhodnutí.

**Files:**
- Modify: `api/routes_flows.go` (`coordinatorOutcome`, `handleApproveFlow`)
- Modify: `mcp/tools.go` (`flow_approve`, `approvalText`)
- Test: `api/routes_coordinator_test.go`, `mcp/flow_tools_test.go`

**Interfaces:**
- Produces: telo `POST /api/flows/{id}/approve` = `{"summary": string, "coordinator"?: bool}`; odpoveď nesie `coordinator: {"requested": bool, "started": bool, "label": string, "reason": string}`.
- Produces: MCP `flow_approve` má voliteľný parameter `coordinator` (boolean).

- [ ] **Step 1: Write the failing tests (api)**

Pomocník `approve(t, h, id)` v `api/routes_coordinator_test.go` posiela `{"summary":"Adds search in two tasks","coordinator":true}` (testy Koordinátora ho chcú); doplň `out.Coordinator.Requested` do kontroly v `TestApprove_StartsCoordinator` (want true). Pridaj:

```go
func TestApprove_WithoutCoordinatorStartsNothing(t *testing.T) {
	s, fake, h := coordinatorTestServer(t)
	f := startFlowWithPlan(t, h)
	w := doFlow(h, "POST", "/api/flows/"+f.ID+"/approve", `{"summary":"Adds search in two tasks"}`)
	// 200; out.Approval != nil; out.Coordinator == {Requested:false, Started:false, Label:"", Reason:""}
	// len(fake.created) == 0; stored flow's Coordinator == nil
}

func TestApprove_WithoutCoordinatorNamesTheOneRunning(t *testing.T) {
	// approve(t, h, f.ID) starts one (label "Koordinátor"); then POST approve with only the summary:
	// out.Coordinator == {Requested:false, Started:true, Label:"Koordinátor"}; len(fake.created) == 1
}
```

- [ ] **Step 2: Write the failing tests (mcp)**

V `TestFlowApproveTool_Texts` pridaj prípady (existujúce dva ostávajú bez zmeny — sú to odpovede staršieho servera bez `requested`):

```go
{"not requested", `{"id":"flow-1","coordinator":{"requested":false,"started":false,"label":"","reason":""}}`,
	"Plán je schválený. Realizuj ho sám skillom superpowers:subagent-driven-development."},
{"not requested, one runs", `{"id":"flow-1","coordinator":{"requested":false,"started":true,"label":"Koordinátor","reason":""}}`,
	"Plán je schválený. Realizáciu robí Koordinátor v záložke „Koordinátor“. Výsledok ti pošle správou; plán zatiaľ nerealizuj."},
```

A test, že nástroj pošle `"coordinator": true` len pre booleovské `true` (pre `true` je v tele, pre chýbajúci a pre reťazec `"true"` v tele nie je) — podľa vzoru existujúceho testu volania `flow_approve` v `mcp/flow_tools_test.go` (fake server zachytí telo).

- [ ] **Step 3: Run tests to verify they fail**

Run: `go test ./api/ ./mcp/ -run 'Approve|FlowApprove'`
Expected: FAIL (pole `Requested` neexistuje, Koordinátor sa spustí aj bez požiadania, chýba text „Realizuj ho sám“).

- [ ] **Step 4: Implement**

- `coordinatorOutcome` dostane `Requested bool \`json:"requested"\`` (prvé pole).
- `handleApproveFlow`: vstup `Coordinator bool \`json:"coordinator"\``. S ním ako dnes cez `launchCoordinator` a `Requested: true`. Bez neho Koordinátora nespúšťa; keď `s.terminals != nil` a `s.terminals.LiveForFlow(f.ID)` vráti bežiaceho, výsledok je `{Started: true, Label: live.Label}`, inak nulový. Doc komentár podľa novej logiky.
- `flow_approve`: parameter `opt("coordinator", "boolean", "true only when the user asked for the Koordinátor to carry out the plan in its own tab; without it you carry out the approved plan yourself")`; do popisu nástroja veta „Without coordinator you carry out the approved plan yourself with superpowers:subagent-driven-development.“; telo dostane `"coordinator": true` len keď `args["coordinator"] == true` (bool).
- `approvalText`: poradie — `started` true → text so záložkou (ako dnes); inak keď `c["requested"]` je bool false → „Plán je schválený. Realizuj ho sám skillom superpowers:subagent-driven-development.“; inak text nespusteného Koordinátora (ako dnes). Doc komentár aktualizuj.

- [ ] **Step 5: Run tests to verify they pass**

Run: `gofmt -l api mcp; go vet ./api/ ./mcp/ && go test ./api/ ./mcp/`
Expected: ok (gofmt vypíše len už predtým neformátované `api/routes_dashboard.go`, `api/routes_metrics.go`, `api/routes_system.go`).

- [ ] **Step 6: Commit**

```bash
git add api/routes_flows.go api/routes_coordinator_test.go mcp/tools.go mcp/flow_tools_test.go
git commit -m "feat(flow): approve a plan without starting the Koordinátor unless asked"
```

### Task 2: Pokyny pre Vedenie a dokumentácia

**Náročnosť:** jednoduchá — výmena textov a ich testov podľa presného znenia.

**Files:**
- Modify: `hooks/flow_context.go` (`flowInstruction`), `mcp/server.go` (`instructions`), `roles/instruction.go` (`LeadNote`), `CLAUDE.md`, `README.md`
- Test: `hooks/flow_context_test.go` (`wantFlowInstruction`), `hooks/session_test.go` (`TestSessionStart_LeadNoteOnlyOutsideCoordinator`)

**Interfaces:**
- Consumes: parameter `coordinator` z úlohy 1.

- [ ] **Step 1: Update the tests to the new wording (they fail)**

- `wantFlowInstruction`: za vetu „…; Claude Code asks the user to approve it.“ pridaj ` After the approval you carry out the plan yourself with superpowers:subagent-driven-development. Only when the user asks for the Koordinátor (the plan carried out in its own tab), pass coordinator: true to mcp__stratus__flow_approve; the Koordinátor then carries out the plan, not you.`
- `note` v `TestSessionStart_LeadNoteOnlyOutsideCoordinator`: `Schválený plán realizuješ sám. Koordinátor v novej záložke beží, len keď si ho používateľ vypýta; vtedy plán realizuje on a výsledok ti pošle správou.`

Run: `go test ./hooks/` — Expected: FAIL.

- [ ] **Step 2: Implement**

- `flowInstruction` a `LeadNote` presne podľa testov.
- `mcp/server.go` `instructions`: za vetu o `flow_approve` („…; Claude Code asks the user to approve it.“) rovnaká veta s `flow_approve` namiesto `mcp__stratus__flow_approve`.
- `CLAUDE.md`: v sekcii Flow pri `flow_approve` doplň, že bez `coordinator: true` Vedenie realizuje plán samo; sekcia Koordinátor: „Approving a plan with `coordinator: true` (`POST /api/flows/{id}/approve`) starts the Koordinátor …“ a že tlačidlo „Spustiť Koordinátora“ ukazuje len flow, ktorý Koordinátora mal. Odstavec „A start that fails … flow_approve tells Vedenie to run the plan …“ ponechaj.
- `README.md`: miesta, kde schválenie spúšťa Koordinátora (`grep -n "Koordin\|coordinator" README.md`), uprav rovnako.

- [ ] **Step 3: Verify**

Run: `gofmt -l hooks mcp roles; go vet ./... && go test ./hooks/ ./mcp/ ./roles/`
Expected: ok.

- [ ] **Step 4: Commit**

```bash
git add hooks/flow_context.go hooks/flow_context_test.go hooks/session_test.go mcp/server.go roles/instruction.go CLAUDE.md README.md
git commit -m "docs(flow): tell Vedenie it carries out an approved plan itself"
```

### Task 3: Tlačidlo len pre vypýtaného Koordinátora

**Náročnosť:** jednoduchá — jedna podmienka v jednom komponente a jej testy.

**Files:**
- Modify: `frontend/src/components/FlowCard.svelte` (`canStartCoordinator`)
- Test: `frontend/src/components/FlowCard.test.ts`

- [ ] **Step 1: Write the failing test**

Test „should offer to start the coordinator when the plan is approved and none runs“ nahraď testom `it('should not offer the coordinator for a plan approved without one')`: flow `{ ...planned, approval }` bez `coordinator` → `buttonByText(target, 'Spustiť Koordinátora')` je `undefined`. Pridaj `it('should offer the start again for a coordinator that was asked for and closed')`: `{ ...planned, approval, coordinator: { started_at: '2026-12-18T10:00:00Z' } }` → tlačidlo je, klik zavolá `startCoordinator('f1')`. Testy „offer the start again when the recorded coordinator terminal is not live“ a „show the failure and offer the start again“ ostávajú.

Run: `cd frontend && npx vitest run src/components/FlowCard.test.ts` — Expected: FAIL (tlačidlo sa ukáže aj bez Koordinátora).

- [ ] **Step 2: Implement**

`canStartCoordinator` navyše vyžaduje, že flow Koordinátora mal: `!!(flow.coordinator?.started_at || flow.coordinator?.error)`. Komentár nad ním aktualizuj.

- [ ] **Step 3: Verify**

Run: `cd frontend && npx vitest run && npm run check`
Expected: všetky testy prejdú, 0 chýb.

- [ ] **Step 4: Commit**

```bash
git add frontend/src/components/FlowCard.svelte frontend/src/components/FlowCard.test.ts
git commit -m "fix(ui): offer to start the Koordinátor only again, for a flow that had one"
```

### Task 4: Krok spustený pred založením flowu beží

**Náročnosť:** jednoduchá — jedna funkcia v `flow/tracker.go` a úprava troch testov.

**Files:**
- Modify: `flow/tracker.go` (`takePre`)
- Test: `flow/tracker_test.go`

- [ ] **Step 1: Update the tests (they fail)**

- `TestTrackerStart_TakesBrainstormingBeforeStart`: krok Ujasnenie má `Status == "running"`, `EndedAt == ""`, `StartedAt != ""` a `StartedAt < f.CreatedAt` (začal pri skille, pred založením); história „Krok „Ujasnenie“ začal pred založením flow“; uložený flow má clarify `running`. Doplň: po `mustObserve(... Skill: "superpowers:writing-plans")` má clarify `done` s neprázdnym `EndedAt` a plan `running`.
- `TestTrackerStart_TakesDebuggingBeforeStart`: diagnose `running`, história „Krok „Príčina“ začal pred založením flow“.
- `TestTrackerStart_PreFlowStepMissingFromFlowIsSkipped`: história „Krok „Príčina“ začal pred založením flow“, flow krok nezíska.

Run: `go test ./flow/ -run 'PreFlow|BeforeStart'` — Expected: FAIL.

- [ ] **Step 2: Implement**

V `takePre`: keď flow krok má, nastav ho na `running` so `StartedAt = e.at.UTC().Format(time.RFC3339)` (formát `Tracker.stamp`) a `EndedAt = ""`; ostatné kroky nemeň. Text histórie „Krok „<label>“ začal pred založením flow“. Doc komentár `takePre` aktualizuj.

- [ ] **Step 3: Verify**

Run: `gofmt -l flow; go vet ./flow/ && go test ./flow/ ./api/`
Expected: ok.

- [ ] **Step 4: Commit**

```bash
git add flow/tracker.go flow/tracker_test.go
git commit -m "fix(flow): show a step whose skill ran before the flow as running from its start"
```
