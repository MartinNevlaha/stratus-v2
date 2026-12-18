# Odstránenie pravidla 3 — plán realizácie

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Pravidlo 3 (hook `release_guard`, čakanie na rozhodnutie v okne, povolenia do konca flow, príkazy nasadenia) zmizne celé; blokovanie volaní schvaľovacích koncových bodov Stratusu cez curl ostane v `phase_guard`.

**Architecture:** Úloha 1 odstráni serverovú časť (API, `waits`, `flow`, `config`, údaje žiadosti o povolenie z `agent_activity`). Úloha 2 odstráni hook a presunie rozpoznanie volania schvaľovacieho koncového bodu z balíka `release` do nového balíka `shellcmd`, ktorý volá `phase_guard`; zvyšok balíka `release` zmizne. Úloha 3 odstráni časti okna, úloha 4 dokumentáciu.

**Tech Stack:** Go 1.25, Svelte 5 + TypeScript + vitest.

**Spec:** `docs/superpowers/specs/2026-12-18-odstranenie-pravidla-3-design.md`

## Global Constraints

- Texty pre používateľa po slovensky, kód, komentáre a commity po anglicky.
- TDD: najprv padajúci test (pri odstraňovaní test, že vec už nie je), potom zmena. `gofmt` na zmenených Go súboroch (`api/routes_dashboard.go`, `api/routes_metrics.go`, `api/routes_system.go` boli neformátované už pred zmenou, nechaj ich).
- Overenie: `go vet ./... && go test ./...` v koreni; pri frontende `cd frontend && npx vitest run && npm run check` (0 chýb).
- Ostáva: blokovanie Bash volania HTTP klientom na `/api/flows/<id>/approve`, `/api/waits/<id>/answer`, `/api/waits/<id>/release` v každom režime, text „Schválenie a povolenia dáva len používateľ: v termináli, cez Remote Control alebo v okne Stratusu.“
- Ostáva: karta „Claude žiada povolenie“, otázky v okne, `POST /api/waits/{id}/release` (otázka do terminálu), pokyny „Push, zlúčenie a nasadenie schvaľuje používateľ“ v `roles/instruction.go` a `cmd/stratus/agents/koordinator.md`.
- `docs/` so staršími návrhmi a plánmi sa nemení (história).

## Review Focus

1. Relácia spustená pred aktualizáciou volá `stratus hook release_guard` (PreToolUse aj PostToolUse, aj s nečitateľným vstupom): musí povoliť, exit 0. Test v úlohe 2.
2. Agent v hlavnej relácii (bez roly) zavolá `curl -X POST …/api/flows/<id>/approve`: musí byť zablokovaný ako doteraz, teraz cez `phase_guard`. Test v úlohe 2.
3. Commit, ktorého správa (heredoc) spomína `curl …/api/flows/<id>/approve`, alebo `echo` s takou URL: nesmie byť zablokovaný. Test v úlohe 2.
4. Flow uložený staršou verziou s `release_grants` sa načíta bez chyby a pole sa ďalej neposiela. Test v úlohe 1.
5. `.stratus.json` s `"release": {"deploy_commands": [...]}`: načíta sa a uloženie konfigurácie kľúč ponechá bez zmeny. Test v úlohe 1.

---

### Task 1: Server bez pravidla 3

**Náročnosť:** bežná — veľa súborov v piatich balíkoch, ale len mazanie bez nových rozhodnutí.

**Files:**
- Delete: `api/routes_release.go`, `api/routes_release_test.go`, `flow/release_test.go`, `waits/release_test.go`, `config/release_test.go`
- Modify: `api/server.go`, `api/routes_config.go`, `api/routes_waits.go`, `waits/waits.go`, `flow/flow.go`, `flow/tracker.go`, `config/config.go`, `hooks/agent_activity.go`
- Test: `api/routes_waits_test.go`, `flow/flow_test.go` (alebo existujúci test súbor flow s testami JSON), `config/config_test.go`, `hooks/agent_activity_test.go`

**Interfaces:**
- Produces: `POST /api/waits/permissions` prijíma `{session_id, agent_id, terminal_id, tool_name, detail}`; `command` a `cwd` už nečíta. Wait nemá `release_kind`, `release_kinds`, `command`, `command_truncated`, `release_segments`; kind je len `question` alebo `permission`. Flow nemá `release_grants`.
- Hook `release_guard` (odstráni ho úloha 2) sa v tejto úlohe ešte kompiluje: používa len balík `release`, `flow.GitBranch` a vlastné čítanie `.stratus.json`.

- [ ] **Step 1: Write the failing tests**

- `api/routes_waits_test.go` `TestReleaseRoutes_Gone`: pre `POST /api/release/check`, `POST /api/release/record`, `POST /api/flows/f1/release-grant`, `POST /api/waits/w1/decide`, `GET /api/config/release`, `PUT /api/config/release` je kód 404 alebo 405.
- `api/routes_waits_test.go` `TestHandleOpenPermission_ReleaseCommandIsAPlainPermission`: `POST /api/waits/permissions` s `tool_name: "Bash"`, `detail: "git push origin main"`, `command: "git push origin main"` → 201; `GET /api/waits` vráti wait s `kind == "permission"` a JSON waitu nemá kľúče `release_kind` ani `release_kinds`.
- `flow` `TestFlow_IgnoresReleaseGrantsOfAnOlderVersion`: `json.Unmarshal` flowu s `"release_grants":{"push":{"at":"2026-12-18T10:00:00Z","by":"používateľ"}}` bez chyby; `json.Marshal` výsledku neobsahuje `release_grants`.
- `config` `TestSave_KeepsTheReleaseKeyOfAnOlderVersion`: `.stratus.json` s `"release":{"deploy_commands":["make release"]}` → `Load` bez chyby, `Save` → súbor má sekciu `release` s hodnotou `{"deploy_commands":["make release"]}` (porovnaj po `json.Unmarshal`). Tento test je strážca: prejde pred zmenou aj po nej.
- `hooks/agent_activity_test.go`: v teste žiadosti o povolenie (dnes kontroluje `b["command"]` a `b["cwd"]`) over, že telo nemá kľúče `command` ani `cwd`; `TestAgentActivity_PermissionRequestLeavesOutAnOversizedCommand` a pomocníka `permissionBody` zmaž.

- [ ] **Step 2: Run tests to verify they fail**

Run: `go test ./api/ ./flow/ ./config/ ./hooks/ -run 'ReleaseRoutes_Gone|ReleaseCommandIsAPlainPermission|IgnoresReleaseGrants|KeepsTheReleaseKey|PermissionRequest'`
Expected: FAIL (cesty odpovedajú, wait nesie `release_kind`, flow vracia `release_grants`, telo nesie `command` a `cwd`); `KeepsTheReleaseKey` prejde.

- [ ] **Step 3: Implement**

- `api/routes_release.go` a jeho test zmaž; v `api/server.go` zmaž `s.registerReleaseRoutes(mux)` a dve cesty `/api/config/release`; v `api/routes_config.go` ich handlery.
- `api/routes_waits.go`: zmaž cestu a handler `decide`, rozpoznanie release príkazu v `handleOpenPermission` (vstup už nemá `Command`, `Cwd`), `commandDir`, vetvu `KindRelease` s `release.HoldTimeout` v čakaní (doc komentár bez zmienky o release príkaze); importy `release`, `hooks`, ak ostanú nepoužité.
- `waits/waits.go`: zmaž `KindRelease`, `maxReleaseCommand`, polia `ReleaseKind`, `ReleaseKinds`, `Command`, `CommandTruncated` (ak existuje), `ReleaseSegments`, `Result.Decision`, `entry.decision`, `OpenRelease`, `capCommand`, `kindNames`, `AnnotateRelease`, `Decide`, vetvu `KindRelease` v `Answer` a kopírovanie release polí v klonovaní; doc komentár balíka bez pravidla 3. `ErrInvalid` a ostatné chyby ostávajú, ak ich niečo používa.
- `flow/flow.go`: zmaž `Grant`, `ReleaseGrants`, `GrantRelease`, `RecordRelease` a import `release`; `flow/tracker.go`: `GrantRelease`, `RecordRelease`.
- `config/config.go`: zmaž pole `Release`, `ReleaseConfig`, jeho hranice a `ValidateReleaseConfig`.
- `hooks/agent_activity.go`: telo žiadosti o povolenie bez `cwd` a `command`, zmaž `maxPermissionCommand`; komentár „detail is cut for the card“ bez vety o release príkazoch.
- Ak test helper alebo iný test používa zmazaný symbol, uprav ho na najmenšiu zmenu, ktorá zachová jeho zmysel; test, ktorý skúša len pravidlo 3, zmaž.

- [ ] **Step 4: Run tests to verify they pass**

Run: `gofmt -l api waits flow config hooks; go vet ./... && go test ./...`
Expected: ok; gofmt vypíše len tri už predtým neformátované súbory.

- [ ] **Step 5: Commit**

```bash
git add -A api waits flow config hooks
git commit -m "refactor: drop rule 3 from the server: release checks, decisions, grants and deploy commands"
```

### Task 2: Hook release_guard preč, ochrana schválení v phase_guard

**Náročnosť:** náročná — bezpečnostná kontrola sa sťahuje do iného hooku a balíka; chyba by agentovi dovolila schváliť si plán sám.

**Files:**
- Rename: `release/` → `shellcmd/` (`git mv`), balík `shellcmd`
- Delete: `hooks/release_guard.go`, `hooks/release_guard_test.go`
- Modify: `shellcmd/release.go` → `shellcmd/shellcmd.go`, `shellcmd/*_test.go`, `hooks/phase_guard.go`, `hooks/handler.go`, `cmd/stratus/main.go`, `cmd/stratus/mods/stratus/hooks/hooks.json`, `.claude/skills/stratus/hooks/hooks.json`
- Test: `hooks/phase_guard_test.go`, `hooks/handler_test.go`, `cmd/stratus/writehooks_test.go`, `cmd/stratus/plugin_test.go`, `shellcmd/shellcmd_test.go`

**Interfaces:**
- Consumes: úloha 1 (server už nepoužíva `release` ani `hooks.BranchResolver`).
- Produces: `shellcmd.CallsDecisionEndpoint(command string) bool`.

- [ ] **Step 1: Write the failing tests**

- `hooks/handler_test.go`: `release_guard` presuň zo zoznamu prísnych hookov (exit 2 pri nečitateľnom vstupe) do zoznamu, ktorý povolí (`exit 0`, `{"continue":true}`), vedľa `watcher` a `inbox`.
- `cmd/stratus/writehooks_test.go`: `TestHooksJSON_ReleaseGuard` nahraď `TestHooksJSON_NoReleaseGuard`: v žiadnej udalosti plugin `hooks.json` nie je príkaz `stratus hook release_guard`.
- `cmd/stratus/plugin_test.go`: `inactiveRulesNote` pozná len pravidlá 1 a 2. Očakávania: len `phase_guard` → „does not register agent_guard, so rule 1 is not active …“; len `agent_guard` → „does not register phase_guard, so rule 2 is not active …“; len `release_guard` alebo `{"hooks":{}}` alebo chýbajúci súbor → „does not register agent_guard and phase_guard, so rules 1 and 2 are not active …“; dodaný `hooks.json` → žiadna poznámka.
- `hooks/phase_guard_test.go` `TestPhaseGuard_BlocksAnApprovalCallInEverySession`: PreToolUse Bash `curl -s -X POST http://localhost:41777/api/flows/f1/approve -d '{}'` bez `AgentType` aj s `AgentType: "implementacia"` → `Continue == false`, `Reason == "Schválenie a povolenia dáva len používateľ: v termináli, cez Remote Control alebo v okne Stratusu."`; `curl -s http://localhost:41777/api/flows/f1` → `Continue == true`.
- `shellcmd` testy (po premenovaní, pozri krok 3): `TestCallsDecisionEndpoint` bez prípadov pre zrušené `/release-grant` a `/decide`; nový `TestCallsDecisionEndpoint_MentionIsNotACall`: `git commit -F - <<'EOF'` + riadok `See curl -X POST http://localhost:41777/api/flows/f1/approve` + `EOF` → false; `echo "curl http://localhost:41777/api/flows/f1/approve"` → false.

- [ ] **Step 2: Run tests to verify they fail**

Run: `go test ./hooks/ ./cmd/stratus/ -run 'Run_|HooksJSON|InactiveRulesNote|BlocksAnApprovalCall'`
Expected: FAIL (release_guard je prísny a registrovaný, poznámka menuje pravidlo 3, phase_guard volanie nezablokuje).

- [ ] **Step 3: Implement**

- `git mv release shellcmd`, `git mv shellcmd/release.go shellcmd/shellcmd.go`; balík `shellcmd` s doc komentárom „Package shellcmd reads shell commands for the hooks: whether one calls a Stratus approval endpoint.“ Ponechaj `CallsDecisionEndpoint`, `decisionPathRe` (už `(approve|answer|release)`), `httpClients`, `splitSegments` a funkcie, ktoré volá, `tokenize`, `skipLeading`, `skipOptions`, `assignRe`, `keywords`, `wrappers`. Zmaž `HoldTimeout`, `Kind` s konštantami a `Label`, `BranchOf`, `Detect`, `DetectAll`, `Segments`, `eachRelease`, `declarers`, `noteAssignments`, `varRefRe`, `isComputed`, `isRooted`, `joinDir`, `resolveDir`, `absEnv`, `commandOptions`, `Direct`, `deployFileOptions`, `deployFileShorts`, `plainDeployArgs`, `carriesCommand`, `gitSubcommand`, `ghSubcommand`, `hasAny`, `firstPositional`, `hasWordPrefix` a nepoužité importy. Testy: ponechaj `TestCallsDecisionEndpoint`; test nedokončeného vstupu a fuzz test ponechaj len s volaním `CallsDecisionEndpoint` (`TestCallsDecisionEndpoint_UnterminatedInputDoesNotPanic`, `FuzzCallsDecisionEndpoint_NoPanic`); ostatné testy rozpoznania release zmaž; `detect_all_test.go` a `release_test.go` zlúč do `shellcmd_test.go`.
- `hooks/phase_guard.go`: konštanta `decisionByUserText` (text z Global Constraints); `PhaseGuard` na začiatku, pre `ToolName == "Bash"` a `shellcmd.CallsDecisionEndpoint(bashCommand(event))`, vráti `blockAudited(event, "phase_guard", decisionByUserText, nil)`. Doc komentár `PhaseGuard` to povie.
- Zmaž `hooks/release_guard.go` a jeho test; `hooks/handler.go` `strictHooks` = `phase_guard`, `agent_guard`.
- `cmd/stratus/main.go`: z `hookHandlers` zmaž `release_guard`, z pomocníka riadok `release_guard`, v `inactiveRulesNote` zoznam len `agent_guard`/1 a `phase_guard`/2 (doc komentár ostáva platný).
- `cmd/stratus/mods/stratus/hooks/hooks.json`: zmaž položky PreToolUse a PostToolUse `stratus hook release_guard`; `.claude/skills/stratus/hooks/hooks.json` nech je rovnaký súbor (`cp`).

- [ ] **Step 4: Run tests to verify they pass**

Run: `gofmt -l shellcmd hooks cmd/stratus; go vet ./... && go test ./... && grep -rn "release_guard\|stratus-v2/release\"" --include=*.go --include=*.json . | grep -v "^./docs/"`
Expected: testy ok; grep vypíše len testovacie dáta s menom `release_guard` (napríklad `api/routes_roles_blocks_test.go`, `hooks/handler_test.go`, `cmd/stratus/plugin_test.go`, `cmd/stratus/writehooks_test.go`).

- [ ] **Step 5: Commit**

```bash
git add -A release shellcmd hooks cmd/stratus .claude/skills/stratus/hooks/hooks.json
git commit -m "refactor(hooks): drop release_guard; phase_guard blocks calls to approval endpoints"
```

### Task 3: Okno bez pravidla 3

**Náročnosť:** bežná — šesť komponentov a ich testy, len odstraňovanie.

**Files:**
- Modify: `frontend/src/lib/types.ts`, `frontend/src/lib/api.ts`, `frontend/src/lib/flow.ts`, `frontend/src/components/WaitCard.svelte`, `frontend/src/components/FlowCard.svelte`, `frontend/src/routes/Settings.svelte`, `frontend/src/components/RolesTable.svelte`, `frontend/src/lib/voice/announce.ts`, `frontend/src/lib/voice/route.ts`
- Test: `frontend/src/lib/flow.test.ts`, `frontend/src/components/WaitCard.test.ts`, `frontend/src/components/FlowCard.test.ts`, `frontend/src/routes/Settings.test.ts`, `frontend/src/components/RolesTable.test.ts`, `frontend/src/lib/voice/announce.test.ts`, `frontend/src/lib/voice/route.test.ts`

**Interfaces:**
- Consumes: tvar waitu a flowu z úlohy 1.

- [ ] **Step 1: Write the failing tests**

- `WaitCard.test.ts` `it('should offer no flow grant on a permission request of a flow')`: wait `kind: 'permission'`, `flow_id: 'f1'`, `release_kind: 'push'` (pretypuj cez `as unknown as Wait`, typ pole už mať nebude) → žiadne tlačidlo „Povoliť do konca flow“.
- `FlowCard.test.ts` `it('should show no grant line for a flow with grants from an older version')`: flow s `release_grants: { push: { at, by } }` (pretypované) → text neobsahuje „Povolené do konca flow“.
- `Settings.test.ts` `it('should not offer deploy commands')`: Nastavenia neobsahujú text „Jeden príkaz na riadok“ ani pole `#deploy-commands`.
- `RolesTable.test.ts`: očakávaný text `Pravidlo 2 (zápisy rolí): 3 · Model a stupeň agenta: 1` a text neobsahuje „Pravidlo 3“.

Run: `cd frontend && npx vitest run src/components/WaitCard.test.ts src/components/FlowCard.test.ts src/routes/Settings.test.ts src/components/RolesTable.test.ts`
Expected: FAIL v štyroch nových alebo zmenených testoch.

- [ ] **Step 2: Implement**

- `types.ts`: zmaž `ReleaseKind`, `FlowGrant`, `Flow.release_grants`; `Wait.kind` = `'question' | 'permission'`; zmaž `release_kind`, `release_kinds`, `command`, `command_truncated`, `release_segments` (komentár nad `Wait` bez pravidla 3).
- `api.ts`: zmaž `decideWait`, `grantRelease`, `getReleaseConfig`, `updateReleaseConfig` a import `ReleaseKind`; `releaseWait` ostáva.
- `flow.ts`: zmaž `RELEASE_LABELS`, `releaseLabel`, `releaseKindsText`, `grantedLabels`; ich testy vo `flow.test.ts` zmaž.
- `WaitCard.svelte`: zmaž kartu release (vetva `wait.kind === 'release'`, `decide`, chybové texty rozhodnutia, `releaseEnded`, `decideEnded`), povolenie do konca flow (`canGrant`, `granted`, `grantKind`, `grant`) a ich štýly; titul je `header`. Testy kariet release a povolenia do konca flow (riadky 247–480 dnešného súboru) zmaž, ostatné ostávajú.
- `FlowCard.svelte`: zmaž riadok „Povolené do konca flow“, `granted` a štýl `.grant`; testy „should list the kinds granted …“ a „should show no grant line when nothing was granted“ zmaž.
- `Settings.svelte`: zmaž sekciu príkazov nasadenia, jej stav, `saveDeployCommands` a načítanie `getReleaseConfig`; jej tri testy zmaž.
- `RolesTable.svelte`: riadok blokovaní bez „Pravidlo 3 …“.
- `announce.ts`: zmaž vetvu `release` a jej dva testy; `route.ts`: komentár „A permission request is decided in the terminal, never by voice, …“, test „should hold while a release wait of the session is open“ zmaž.

- [ ] **Step 3: Verify**

Run: `cd frontend && npx vitest run && npm run check && grep -rn -E "release_grants|release_kind|ReleaseKind|decideWait|grantRelease|ReleaseConfig|'release'" src | grep -v "\.test\.ts"`
Expected: testy prejdú, 0 chýb, grep nič nevypíše.

- [ ] **Step 4: Commit**

```bash
git add -A frontend/src
git commit -m "refactor(ui): drop rule 3 cards, flow grants and deploy commands"
```

### Task 4: Dokumentácia

**Náročnosť:** jednoduchá — úprava textov v dvoch súboroch.

**Files:**
- Modify: `README.md`, `CLAUDE.md`

- [ ] **Step 1: Update the docs**

- `CLAUDE.md`: v Package Map riadok `release` nahraď `shellcmd` („Reads shell commands for the hooks: whether one calls a Stratus approval endpoint“), z riadku `hooks` zmaž `release_guard`; v „Role agents and rules“ zmaž odrážku Rule 3 a do odrážky Rule 2 alebo hneď za ňu doplň, že `phase_guard` v každej relácii blokuje Bash príkaz, ktorý HTTP klientom volá `/api/flows/<id>/approve`, `/api/waits/<id>/answer` alebo `/api/waits/<id>/release` (schvaľuje len používateľ); v Key Conventions prísne hooky len `phase_guard` a `agent_guard`.
- `README.md`: odrážku „Rule 3 — you decide on release“, riadok tabuľky `release_guard`, tri riadky API (`/api/config/release`, `/api/release/check`, `/api/flows/{id}/release-grant`), kľúč `release` v príklade `.stratus.json` a jeho vysvetlenie, `release_guard` v zozname hookov a riadok `release/` v štruktúre zmaž alebo nahraď (`shellcmd/`), zmienku o pravidlách 1–3 zmeň na 1–2; blokovanie volaní schvaľovacích koncových bodov opíš pri `phase_guard`.

- [ ] **Step 2: Verify**

Run: `grep -n -i -E "release_guard|rule 3|pravidl[oa] 3|deploy_commands|release-grant|/api/release|do konca flow" README.md CLAUDE.md`
Expected: nič.

- [ ] **Step 3: Commit**

```bash
git add README.md CLAUDE.md
git commit -m "docs: drop rule 3 from README and CLAUDE.md"
```
