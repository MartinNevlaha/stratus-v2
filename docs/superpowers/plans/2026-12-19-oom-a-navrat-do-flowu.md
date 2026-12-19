# Terminály mimo skupiny okna a návrat do prerušeného flowu — plán

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Proces v termináli, ktorý minie pamäť, už nezhodí okno, servery ani ostatné relácie, a karta bežiaceho flowu ponúkne „Pokračovať vo flowe“, ktoré otvorí záložku Vedenia s `claude --resume <lead_session>`.

**Architecture:** `terminal.Manager` spúšťa držiteľa terminálu (`stratus pty-host`) cez `systemd-run --user --scope … -p OOMPolicy=continue`, ak to systém vie (skúška raz za proces), inak ako dnes. Server dostane `POST /api/flows/{id}/resume`, ktorý zdieľa skladanie príkazu Vedenia s `POST /api/terminals` a pridá `--resume`. `FlowCard.svelte` z živých terminálov zistí, či Vedenie flowu beží, a ak nie, ponúkne návrat.

**Tech Stack:** Go 1.26 (`os/exec`, `sync.OnceValue`, `net/http/httptest`), systemd 255 (`systemd-run --scope`), Svelte 5 + Vitest (jsdom).

**Spec:** `docs/superpowers/specs/2026-12-19-oom-a-navrat-do-flowu-design.md`

## Global Constraints

- Prefix scope presne: `systemd-run --user --scope --quiet --collect -p OOMPolicy=continue`; držiteľ k tomu `--description=Stratus terminál <id>` a `--` pred `<stratus> pty-host …`. Žiadne `--unit`.
- Skúška: `systemd-run --user --scope --quiet --collect -p OOMPolicy=continue true`, limit 2 s, raz za proces. Neúspech = spustenie ako dnes a jeden riadok v logu `terminal: systemd user scopes unavailable (…); terminals share the server's cgroup`.
- Endpoint `POST /api/flows/{id}/resume`, telo `{"force": bool}`, prázdne telo = `{"force": false}`. 201 `{"terminal_id","label","warnings"}`.
- Texty odmietnutí (409, `{"error": …}`): `flow už skončil`; `flow nemá reláciu Vedenia, ktorá sa dá obnoviť`; `Vedenie už beží v záložke „<label>“`; bez `force` pri relácii mimo appky `{"code":"outside","error":"Relácia Vedenia mohla bežať mimo Stratusu. Ak ešte beží, najprv ju zavri."}`; bez terminálov `terminály nie sú k dispozícii`.
- Tlačidlo: `Pokračovať vo flowe`; riadok pred ním: `Vedenie tohto flowu nebeží.`; potvrdenie pri `outside`: `<správa servera> Pokračovať?`.
- Kód a komentáre po anglicky, texty pre používateľa po slovensky. Žiadne názvy používateľových projektov v commitnutých súboroch.
- `cmd/stratus/static/` sa necommituje (zostaví ho release).
- Testy: `go test ./...` v koreni repozitára; `cd frontend && npx vitest run && npm run check`.

## Review Focus

1. Dvojklik alebo druhá karta: druhý návrat príde skôr, než sa obnovená relácia zaregistruje — server ho odmietne podľa živej záložky Vedenia s `FlowID` flowu. (test v úlohe 2)
2. `lead_session` nie je UUID (staré flowy, `s1` v testoch, hodnota začínajúca `-`) — 409 a žiadny terminál, nič sa neodovzdá claude ako prepínač. (test v úlohe 2)
3. `systemd-run` je na PATH, ale visí (user manager nedostupný cez D-Bus) — skúška do 2 s vráti „nie“ a terminály sa spúšťajú ako dnes. (test v úlohe 1)
4. Flow medzitým skončil, karta je ešte otvorená — 409 `flow už skončil`, karta ukáže správu bez „409“. (testy v úlohách 2 a 3)
5. Server odmietne návrat inak než `outside` (napr. beží v záložke) — karta sa nepýta na potvrdenie a ukáže správu servera. (test v úlohe 3)

---

### Task 1: Držiteľ terminálu vo vlastnom systemd scope

**Náročnosť:** bežná — dva súbory a testy, ale spúšťanie procesov a súčinnosť so systemd

**Files:**
- Create: `terminal/scope.go`
- Modify: `terminal/pty.go` (`NewManager`: `hostCmd`)
- Test: `terminal/scope_test.go`, `terminal/kinds_test.go` (`TestNewManager_HostCmdPutsCommandAfterDoubleDash`)
- Modify: `README.md` a `CLAUDE.md` (jedna veta k terminálom: každý terminál beží vo vlastnom user scope s `OOMPolicy=continue`, kde to systemd dovolí)

**Interfaces:**
- Produces (v balíku `terminal`):
  - `var scopePrefix = []string{"systemd-run", "--user", "--scope", "--quiet", "--collect", "-p", "OOMPolicy=continue"}`
  - `func probeScope(timeout time.Duration) error` — spustí `scopePrefix + "true"` s `exec.CommandContext` a limitom; `nil` = scope ide. `systemd-run` sa hľadá na PATH.
  - `var scopeAvailable = sync.OnceValue(func() bool { … probeScope(2 * time.Second) … })` — loguje riadok z Global Constraints pri chybe; testy ho nahradia.
  - `func holderCommand(exe string, scoped bool, socket, id string, command []string) *exec.Cmd` — bez scope presne dnešné `exe pty-host --socket S --id I [-- command…]`, so scope `systemd-run … --description=Stratus terminál I -- exe pty-host …`.
- `NewManager` zavolá `scopeAvailable()` raz a `hostCmd` vráti `holderCommand(exe, scoped, socket, id, command)`. `start` sa nemení (`Setsid`, `Env`, `Wait` platia pre ten istý pid, lebo `systemd-run --scope` robí `exec`).

- [ ] **Step 1: Write the failing tests** (`terminal/scope_test.go`)

```go
func TestHolderCommand_WithoutScopeRunsHolderDirectly(t *testing.T)
// holderCommand("/bin/stratus", false, "/s", "x", []string{"claude","--model","fable"}).Args ==
// {"/bin/stratus","pty-host","--socket","/s","--id","x","--","claude","--model","fable"}

func TestHolderCommand_WithScopePrefixesSystemdRun(t *testing.T)
// holderCommand("/bin/stratus", true, "/s", "x", nil).Args ==
// {"systemd-run","--user","--scope","--quiet","--collect","-p","OOMPolicy=continue",
//  "--description=Stratus terminál x","--","/bin/stratus","pty-host","--socket","/s","--id","x"}

func TestProbeScope_HangingSystemdRunTimesOut(t *testing.T)
// PATH = temp dir so skriptom systemd-run: "#!/bin/sh\nsleep 10\n"; start := time.Now();
// err := probeScope(200*time.Millisecond); err != nil; time.Since(start) < 2*time.Second

func TestProbeScope_FailingSystemdRunIsAnError(t *testing.T)
// skript systemd-run: "#!/bin/sh\necho no bus >&2\nexit 1\n"; probeScope(time.Second) != nil

func TestScope_RunsWithOOMPolicyContinue(t *testing.T)
// t.Skip, keď probeScope(2*time.Second) != nil. Spusti scopePrefix + {"sh","-c",
// `systemctl --user show -p OOMPolicy "$(basename "$(cut -d: -f3 /proc/self/cgroup)")"`};
// výstup obsahuje "OOMPolicy=continue".
```

V `kinds_test.go` v `TestNewManager_HostCmdPutsCommandAfterDoubleDash` pred `NewManager` nahraď `scopeAvailable` funkciou vracajúcou `false` (obnov v `t.Cleanup`), aby test nezávisel od stroja; očakávané argumenty ostávajú.

- [ ] **Step 2: Run tests to verify they fail**

Run: `go test ./terminal/ -run 'TestHolderCommand|TestProbeScope|TestScope_|TestNewManager_HostCmd' -v`
Expected: FAIL (build: `undefined: holderCommand`, `probeScope`, `scopeAvailable`)

- [ ] **Step 3: Implement `terminal/scope.go` and wire `NewManager` in `terminal/pty.go`**

- [ ] **Step 4: Run the package and the whole suite**

Run: `go test ./terminal/ ./api/ ./cmd/stratus/ && go vet ./terminal/`
Expected: PASS (na tomto stroji `TestScope_RunsWithOOMPolicyContinue` beží, nepreskočí sa)

- [ ] **Step 5: Commit**

```bash
git add terminal/scope.go terminal/scope_test.go terminal/pty.go terminal/kinds_test.go README.md CLAUDE.md
git commit -m "fix(terminal): run each terminal in its own systemd scope so an OOM kill stays inside it"
```

---

### Task 2: `POST /api/flows/{id}/resume` otvorí Vedenie s `claude --resume`

**Náročnosť:** bežná — nový handler a vytiahnutie spoločnej časti z `handleCreateTerminal`, zapadá do existujúcich vzorov

**Files:**
- Modify: `api/routes_terminals.go` (vytiahnuť `leadOptions`)
- Create: `api/routes_flow_resume.go`
- Modify: `api/routes_flows.go` (registrácia trasy)
- Test: `api/routes_flow_resume_test.go`
- Modify: `CLAUDE.md` (sekcia Flow: jedna veta o `POST /api/flows/{id}/resume`)

**Interfaces:**
- Consumes: `terminal.Info.FlowID` (existuje, sidecar ho ukladá), `s.db.GetClaudeSession`, `s.flows.Get`, `flowError`, `jsonErrCode`, `s.terminalsMu`.
- Produces:
  - `func (s *Server) leadOptions(claude, mode string, live []terminal.Info) (terminal.CreateOptions, []string)` — doterajšie telo vetvy `KindLead` z `handleCreateTerminal` (štítok `nextLabel`, `leadName`, `leadLaunch`, tabuľka rolí s varovaním, `mode == ""` = režim z tabuľky, `sessionEnv("lead")`, model a effort). Volajúci drží `terminalsMu`. `handleCreateTerminal` ho použije bez zmeny správania.
  - `func validSessionUUID(id string) bool` — `^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`
  - `func (s *Server) handleResumeFlow(w http.ResponseWriter, r *http.Request)` na `POST /api/flows/{id}/resume`.
- Postup handlera: telo cez `http.MaxBytesReader` a JSON (`io.EOF` = prázdne telo = `force:false`; iná chyba 400); `s.flows.Get` → `flowError`; `s.terminals == nil` → 409; `Status != "running"` → 409; `!validSessionUUID(f.LeadSession)` → 409; `lookClaude` zlyhá → 500 `claudeNotFoundMsg`. Pod `terminalsMu`: `live := s.terminals.List()`; ak niektorý `live` má `Kind == lead && FlowID == f.ID` → 409 s jeho štítkom; `GetClaudeSession(f.LeadSession)` (chyba → 500); záznam s `TerminalID` v `live` → 409 so štítkom toho terminálu; záznam s prázdnym `TerminalID` a `!force` → `jsonErrCode(w, 409, "outside", …, nil)`. Inak `opts, warnings := s.leadOptions(claude, "", live)`, `opts.Command = append(opts.Command, "--resume", f.LeadSession)`, `opts.FlowID = f.ID`, `CreateWith(newTerminalID(opts.Kind), opts)` (chyba → 500 `create terminal failed`), `BroadcastJSON("terminals_changed", …)`, 201.

- [ ] **Step 1: Write the failing tests** (`api/routes_flow_resume_test.go`; server a mux z `coordinatorTestServer`, volania cez `doFlow`, flow cez `POST /api/flows` so `session_id` `"0b6f3c1e-2a4d-4e5f-8a9b-0c1d2e3f4a5b"` ako v `startFlowWithPlan`)

```go
func TestResumeFlow_OpensLeadTerminalWithResume(t *testing.T)
// 201; fake.created[0]: Kind lead, FlowID == flow id, Command končí {"--resume", leadSession},
// Command obsahuje "--model" a "--remote-control"; body.terminal_id == fake.createdID[0], body.label == "Vedenie".

func TestResumeFlow_RefusesWhileLeadRunsInATab(t *testing.T)
// session uložená cez ApplySessionEvent s TerminalID "lead-1" a fake.infos = [{ID:"lead-1",Kind:lead,Label:"Vedenie"}];
// 409, error == "Vedenie už beží v záložke „Vedenie“", nič nevytvorené.

func TestResumeFlow_SecondRequestBeforeSessionRegistersIsRefused(t *testing.T)
// dve volania za sebou bez zápisu session; druhé 409 "Vedenie už beží v záložke „Vedenie“"; len 1 vytvorený terminál.

func TestResumeFlow_OutsideSessionNeedsForce(t *testing.T)
// session uložená bez TerminalID; bez tela → 409, code == "outside"; s {"force":true} → 201.

func TestResumeFlow_GoneTerminalSessionResumesWithoutForce(t *testing.T)
// session s TerminalID "lead-9", ktorý nie je v fake.infos → 201 bez force.

func TestResumeFlow_RefusesEndedFlowAndInvalidSession(t *testing.T)
// ukončený flow → 409 "flow už skončil"; lead_session "s1" aj "--version" → 409
// "flow nemá reláciu Vedenia, ktorá sa dá obnoviť"; v oboch prípadoch nič nevytvorené.

func TestResumeFlow_UnknownFlowIs404(t *testing.T)
```

- [ ] **Step 2: Run tests to verify they fail**

Run: `go test ./api/ -run 'TestResumeFlow' -v`
Expected: FAIL (build: `undefined: handleResumeFlow` / trasa neexistuje)

- [ ] **Step 3: Extract `leadOptions` in `api/routes_terminals.go`, implement `api/routes_flow_resume.go`, register the route in `api/routes_flows.go`**

- [ ] **Step 4: Run the API suite**

Run: `go test ./api/ && go vet ./api/`
Expected: PASS (vrátane doterajších `TestHandleCreateTerminal_*`)

- [ ] **Step 5: Commit**

```bash
git add api/routes_terminals.go api/routes_flow_resume.go api/routes_flow_resume_test.go api/routes_flows.go CLAUDE.md
git commit -m "feat(api): resume a running flow's Vedenie in a new lead terminal"
```

---

### Task 3: „Pokračovať vo flowe“ na karte flowu

**Náročnosť:** bežná — jeden komponent, API klient a testy, podľa vzoru „Spustiť Koordinátora“

**Files:**
- Modify: `frontend/src/lib/api.ts`, `frontend/src/lib/apiMessage.ts`, `frontend/src/lib/terminals.ts`, `frontend/src/components/FlowCard.svelte`
- Test: `frontend/src/components/FlowCard.test.ts`, `frontend/src/lib/apiMessage.test.ts` (vytvor, ak neexistuje)
- Modify: `README.md` (jedna veta pri karte flowu)

**Interfaces:**
- Consumes: `POST /api/flows/{id}/resume` z úlohy 2.
- Produces:
  - `export const resumeFlow = (flowId: string, force = false) => post<{ terminal_id: string; label: string; warnings: string[] }>(\`/flows/${encodeURIComponent(flowId)}/resume\`, { force })`
  - `export function codeOf(e: unknown): string` v `apiMessage.ts` — pole `code` z JSON tela chyby tvaru `"<status> {…}"`, inak `''`.
  - `TerminalInfo.flow_id?: string` v `terminals.ts`.
- `FlowCard.svelte`: `liveTerminals` drží `TerminalInfo[] | null` (nie len id); načítava sa pre každý `flow.status === 'running'` pri štarte, `terminals_changed`, `connected` a `session_state`. `leadRunning` = niektorý živý terminál má `session?.session_id === flow.lead_session` alebo `kind === 'lead' && flow_id === flow.id`. `canResume` = running && `lead_session` && `liveTerminals !== null` && `!leadRunning`. Klik: `resumeFlow(id)`; pri chybe s `codeOf(e) === 'outside'` → `window.confirm(\`${messageOf(e)} Pokračovať?\`)` a pri súhlase `resumeFlow(id, true)`; iná chyba → `error = messageOf(e)`; úspech → `terminalFocus.id = terminal_id`. Počas volania je tlačidlo `disabled`. Výpočet `coordinatorGone` ostáva rovnaký (z id v `liveTerminals`).

- [ ] **Step 1: Write the failing tests**

V `FlowCard.test.ts` pridaj `resumeFlow` do `vi.hoisted` a `vi.mock('$lib/api', …)`; predvolený `listTerminals` v `beforeEach` rozšír o `{ id: 'lead-1', kind: 'lead', session: { session_id: 's1' } }`, aby doterajšie testy mali bežiace Vedenie.

```ts
it('should offer resuming when no live terminal runs the flow\'s Vedenie')
// listTerminals → [] ; text obsahuje 'Vedenie tohto flowu nebeží.'; tlačidlo 'Pokračovať vo flowe' existuje.

it('should not offer resuming while the lead session runs in a tab')
// predvolený mock; tlačidlo chýba. Aj pre [{ id: 'lead-2', kind: 'lead', flow_id: 'f1', session: null }].

it('should not offer resuming for an ended flow')
// { ...flow, status: 'done' }, listTerminals → []; tlačidlo chýba.

it('should resume and focus the new terminal')
// listTerminals → []; resumeFlow → { terminal_id: 'lead-3', label: 'Vedenie 2', warnings: [] };
// klik; resumeFlow volané ('f1'); terminalFocus.id === 'lead-3'.

it('should ask before resuming a session that may run outside the app')
// resumeFlow najprv reject Error('409 {"code":"outside","error":"Relácia Vedenia mohla bežať mimo Stratusu. Ak ešte beží, najprv ju zavri."}\n'),
// potom resolve; window.confirm spy → true; confirm dostal '… najprv ju zavri. Pokračovať?';
// druhé volanie ('f1', true).

it('should not resume when the user declines the question')
// confirm → false; resumeFlow volané len raz.

it('should show the server message without asking when resuming is refused otherwise')
// reject Error('409 {"error":"Vedenie už beží v záložke „Vedenie“"}\n'); confirm sa nevolal;
// text obsahuje 'Vedenie už beží v záložke „Vedenie“' a neobsahuje '409'.
```

V `apiMessage.test.ts`: `codeOf(new Error('409 {"code":"outside","error":"x"}'))` === `'outside'`; `codeOf(new Error('500 oops'))` === `''`; `codeOf('x')` === `''`.

- [ ] **Step 2: Run tests to verify they fail**

Run: `cd frontend && npx vitest run src/components/FlowCard.test.ts src/lib/apiMessage.test.ts`
Expected: FAIL (`resumeFlow`/`codeOf` neexistujú, tlačidlo chýba)

- [ ] **Step 3: Implement in `api.ts`, `apiMessage.ts`, `terminals.ts`, `FlowCard.svelte`** (štýl tlačidla ako `.start-coordinator`)

- [ ] **Step 4: Run the frontend suite and type check**

Run: `cd frontend && npx vitest run && npm run check && npm run build`
Expected: všetky testy PASS, `svelte-check` 0 errors, build OK (zmeny v `cmd/stratus/static/` sa necommitujú)

- [ ] **Step 5: Commit**

```bash
git add frontend/src/lib/api.ts frontend/src/lib/apiMessage.ts frontend/src/lib/apiMessage.test.ts frontend/src/lib/terminals.ts frontend/src/components/FlowCard.svelte frontend/src/components/FlowCard.test.ts README.md
git commit -m "feat(ui): offer resuming a running flow whose Vedenie is gone"
```
