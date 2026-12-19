# Servery so spustením a ukončením okna — plán

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Okno `stratus-app` spustí pri štarte servery všetkých svojich projektov a „Ukončiť a vypnúť servery“ v lište ich vypne aj s terminálmi; pri pracujúcej relácii sa najprv opýta.

**Architecture:** `servers.Manager` dostane `Stop` (zatvorí terminály cez API servera, pošle SIGTERM na `pid` z `/api/health`, počká, kým port prestane odpovedať). Nový balík `internal/lifecycle` súbežne spúšťa a vypína všetky projekty a skladá otázku pred ukončením zo stavu sledovača. `main.go` to zapojí do udalosti spustenia aplikácie a do položky lišty.

**Tech Stack:** Go 1.26 (samostatný modul `cmd/stratus-app`), Wails v3.1.0, `net/http/httptest` v testoch.

**Spec:** `docs/superpowers/specs/2026-12-19-servery-s-oknom-design.md`

## Global Constraints

- Mení sa len modul `cmd/stratus-app` a README; server `stratus` sa nemení.
- Spúšťajú a vypínajú sa len projekty registrované v okne (`registry.List()`).
- Krížik okna sa nemení (skryje do lišty). Žiadne nové nastavenie.
- Text položky lišty: `Ukončiť a vypnúť servery`.
- Otázka pred ukončením: titulok `Ukončiť Stratus`, správa `Pracujú relácie: <názov> (<počet>), <názov> (<počet>). Ukončiť a vypnúť ich?`, tlačidlá `Ukončiť` a `Zrušiť`; `Zrušiť` je predvolené aj zrušovacie. Počet = `Working + Waiting` projektu, poradie projektov ako v `watcher.Snapshot()`.
- Časový limit vypnutia jedného servera: 10 s (`Manager.StopTimeout`, 0 = 10 s). Celé vypnutie pri ukončení: 30 s.
- Kód a komentáre po anglicky, texty pre používateľa po slovensky. Žiadne názvy používateľových projektov v commitnutých súboroch.
- Testy: `cd cmd/stratus-app && go test ./...`; `go vet ./...` v tom istom module.

## Review Focus

1. Na porte projektu neodpovedá nič alebo odpovedá server iného projektu: `Stop` nič nezabije ani nezatvorí a vráti `nil`, ukončenie pokračuje bez čakania. (test v úlohe 1)
2. Server, ktorý po SIGTERM neskončí: `Stop` vráti chybu s koreňom projektu po `StopTimeout`, okno sa aj tak ukončí, nič nevisí donekonečna. (test v úlohe 1)
3. Terminál, ktorý sa nedá zatvoriť (500): server dostane SIGTERM aj tak a chyba terminál menuje; 404 (terminál už neexistuje) nie je chyba. (test v úlohe 1)
4. Server bez `pid` v `/api/health` (v0.26.0): `Stop` vráti chybu, nič nezabije a terminály nezatvára. (test v úlohe 1)
5. Pri štarte okna jeden projekt zlyhá (priečinok zmizol, server nenabehne): jeho chyba sa ukáže pri projekte, ostatné projekty sa spustia. (test v úlohe 2)

---

### Task 1: `Manager.Stop` vypne server projektu aj s terminálmi

**Náročnosť:** bežná — jeden súbor a jeho testy, ale signály procesov, poradie volaní a časový limit

**Files:**
- Modify: `cmd/stratus-app/internal/servers/servers.go`
- Test: `cmd/stratus-app/internal/servers/servers_test.go`

**Interfaces:**
- Produces:
  - `func (m *Manager) Stop(ctx context.Context, root string) error`
  - nové polia `Manager`: `StopTimeout time.Duration // 0: 10 s` a `Kill func(pid int, sig syscall.Signal) error // nil: syscall.Kill`

Postup `Stop`: `Port` → `probePort`; keď server projektu neodpovedá (aj keď na porte beží iný projekt), vráť `nil`. `Health.PID <= 0` → chyba `stop the server of <root>: it reports no pid`. Potom `GET /api/terminals` (`{"terminals":[{"id":…}]}`) a `DELETE /api/terminals/{id}` pre každý; 204 a 404 sú v poriadku, iný stav alebo chyba spojenia sa pridá do chyby (`close terminal <id> of <root>: …`), ale pokračuje sa. Potom `Kill(pid, syscall.SIGTERM)` a `waitUntil(ctx, StopTimeout, …)`, kým `probePort` vráti false. Po čase `server of <root> did not stop within <timeout>`. Výsledok: `errors.Join` chýb terminálov a chyby zastavenia.

- [ ] **Step 1: Write the failing tests** (v `servers_test.go`, s pomocným falošným serverom, ktorý odpovedá na `/api/health` s `Health{Status:"ok", ProjectRoot: root, PID: 4242}`, na `GET /api/terminals` zoznamom a zaznamenáva `DELETE`; `Kill` je falošný a server „vypne“ tak, že `/api/health` odvtedy vracia 503)

```go
func TestStop_ClosesTerminalsThenSignalsAndWaits(t *testing.T)
// terminály t1, t2; Stop == nil; DELETE pre t1 aj t2 prišli pred Kill;
// Kill dostal (4242, syscall.SIGTERM) práve raz.

func TestStop_NothingRunningIsNothingToStop(t *testing.T)
// port, na ktorom nič nepočúva (zavretý httptest server); Stop == nil; Kill sa nezavolal.

func TestStop_LeavesAnotherProjectsServerAlone(t *testing.T)
// /api/health hlási iný ProjectRoot; Stop == nil; žiadny DELETE ani Kill.

func TestStop_ServerWithoutPIDFails(t *testing.T)
// Health bez PID; chyba obsahuje "no pid"; žiadny DELETE ani Kill.

func TestStop_TerminalThatCannotCloseStillStopsTheServer(t *testing.T)
// DELETE t1 → 500, DELETE t2 → 404; Kill sa zavolal; chyba obsahuje "t1" a neobsahuje "t2".

func TestStop_TimesOutNamingTheRoot(t *testing.T)
// Kill server nevypne; StopTimeout = 600 ms; chyba obsahuje root aj "did not stop".
```

- [ ] **Step 2: Run tests to verify they fail**

Run: `cd cmd/stratus-app && go test ./internal/servers/ -run TestStop -count=1`
Expected: FAIL (kompilácia: `m.Stop undefined`, `unknown field Kill`)

- [ ] **Step 3: Implement `Stop`, `StopTimeout`, `Kill` a pomocnú `stopTimeout()` v `servers.go`**; doplň doc komentár balíka (servery sa dajú aj vypnúť).

- [ ] **Step 4: Run tests to verify they pass**

Run: `cd cmd/stratus-app && go test ./internal/servers/ -count=1 && go vet ./...`
Expected: PASS, vet bez výstupu

- [ ] **Step 5: Commit**

```bash
git add cmd/stratus-app/internal/servers
git commit -m "feat(app): stop a project's server together with its terminals"
```

### Task 2: Balík `lifecycle` — spustiť a vypnúť všetky projekty, otázka pred ukončením

**Náročnosť:** bežná — nový malý balík so súbežnosťou, rozhrania pre existujúce typy

**Files:**
- Create: `cmd/stratus-app/internal/lifecycle/lifecycle.go`
- Test: `cmd/stratus-app/internal/lifecycle/lifecycle_test.go`

**Interfaces:**
- Consumes: `servers.Manager.Ensure` a `Stop` (úloha 1), `watch.Watcher.SetStarting`, `SetError`, `watch.ProjectState`
- Produces:

```go
package lifecycle

type Ensurer interface{ Ensure(ctx context.Context, root string) (int, error) }
type Marker interface {
	SetStarting(root string, on bool)
	SetError(root, msg string)
}
type Stopper interface{ Stop(ctx context.Context, root string) error }

// StartAll ensures every root's server at once and returns when all are done;
// each root is marked starting while its Ensure runs, then its error is set
// (empty on success), as opening a project does.
func StartAll(ctx context.Context, roots []string, e Ensurer, m Marker)

// QuitQuestion returns the question to ask before quitting and true when a
// project has sessions that work or wait (Working+Waiting > 0).
func QuitQuestion(states []watch.ProjectState) (string, bool)

// StopAll stops every root's server at once and joins their errors.
func StopAll(ctx context.Context, roots []string, s Stopper) error
```

- [ ] **Step 1: Write the failing tests** (falošné `Ensurer`, `Marker`, `Stopper` s mutexom)

```go
func TestStartAll_EnsuresEveryProjectAndMarksIt(t *testing.T)
// roots a, b; Ensure pre b vráti errors.New("boom");
// Ensure sa zavolal pre a aj b; marky pre a: SetStarting(a,true), SetStarting(a,false), SetError(a,"");
// pre b: SetStarting(b,true), SetStarting(b,false), SetError(b,"boom").

func TestStartAll_StartsProjectsAtOnce(t *testing.T)
// Ensure čaká, kým ho zavolajú oba korene (bariéra, limit 2 s); StartAll skončí.

func TestQuitQuestion_NamesBusyProjectsWithCounts(t *testing.T)
// stavy: {Name:"A", Working:1}, {Name:"B", Waiting:2}, {Name:"C"};
// == "Pracujú relácie: A (1), B (2). Ukončiť a vypnúť ich?", true
// {Name:"A", Working:1, Waiting:1} sa ráta ako (2).

func TestQuitQuestion_NothingBusyAsksNothing(t *testing.T)
// stavy bez Working a Waiting (aj prázdny zoznam) → "", false

func TestStopAll_StopsEveryProjectAndJoinsErrors(t *testing.T)
// roots a, b, c; Stop pre b vráti chybu "b failed"; Stop sa zavolal pre všetky tri;
// chyba obsahuje "b failed"; bez chýb StopAll == nil.

func TestStopAll_StopsProjectsAtOnce(t *testing.T)
// ako bariéra v StartAll.
```

- [ ] **Step 2: Run tests to verify they fail**

Run: `cd cmd/stratus-app && go test ./internal/lifecycle/ -count=1`
Expected: FAIL (balík `lifecycle` nemá `StartAll`, `QuitQuestion`, `StopAll`)

- [ ] **Step 3: Implement `lifecycle.go`** (gorutina na koreň, `sync.WaitGroup`; `errors.Join` v `StopAll`)

- [ ] **Step 4: Run tests to verify they pass**

Run: `cd cmd/stratus-app && go test ./internal/lifecycle/ -count=1 && go vet ./...`
Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add cmd/stratus-app/internal/lifecycle
git commit -m "feat(app): start and stop the servers of every project at once"
```

### Task 3: Zapojenie do okna a dokumentácia

**Náročnosť:** bežná — lepidlo v `main.go` bez vlastných testov, dialóg Wails a súbeh pri ukončení

**Files:**
- Modify: `cmd/stratus-app/main.go`
- Modify: `README.md`

**Interfaces:**
- Consumes: `lifecycle.StartAll`, `lifecycle.QuitQuestion`, `lifecycle.StopAll` (úloha 2), `servers.Manager` (spĺňa `Ensurer` aj `Stopper`), `watch.Watcher` (spĺňa `Marker`, má `Snapshot()`), `app.Dialog.Question()` z Wails v3.1.0 (`SetTitle`, `SetMessage`, `AddButton(...).OnClick`, `SetDefaultButton`, `SetCancelButton`, `Show`)

- [ ] **Step 1: Spustenie okna spustí servery**: v handleri `events.Common.ApplicationStarted` pridaj, len keď `!stratusMissing`, `go lifecycle.StartAll(ctx, roots, mgr, watcher)`, kde `roots` sú `Root` z `registry.List()`.

- [ ] **Step 2: Ukončenie z lišty**: `newTrayView` dostane `quit func()` namiesto volania `v.app.Quit()`; položka `Ukončiť a vypnúť servery` volá `v.quit()`. V `runApp`:
  - `stopAndQuit` beží najviac raz (`atomic.Bool`): skryje okno; keď `!stratusMissing`, zavolá `lifecycle.StopAll` s kontextom `context.WithTimeout(context.Background(), 30*time.Second)` a koreňmi z `registry.List()` a chybu zapíše do logu (`log.Printf("quit: %v", err)`); potom `app.Quit()`.
  - `quit`: `text, busy := lifecycle.QuitQuestion(watcher.Snapshot())`; bez `busy` spustí `go stopAndQuit()`; inak ukáže otázku z Global Constraints, kde `Ukončiť` spustí `go stopAndQuit()` a `Zrušiť` nerobí nič.

- [ ] **Step 3: Komentáre a README**: doc komentár balíka `main` (riadky 1–5), komentáre pri `runApp` a pri `ctx := app.Context()` povedia, že spustenie okna spustí servery projektov a ukončenie z lišty ich vypne aj s terminálmi. V README (sekcia okna): bod **Servers** — servery všetkých projektov v okne sa spustia so spustením okna (otvorenie projektu spustí server, ktorý nebeží); bod **Closing and quitting** — krížik skryje okno do lišty, „Ukončiť a vypnúť servery“ vypne servery a terminály projektov v okne a pri pracujúcej alebo čakajúcej relácii sa najprv opýta; ak okno skončí inak (pád, odhlásenie), servery bežia ďalej a okno ich pri ďalšom spustení prevezme; servery iných projektov nechá bežať. Riadok s `make uninstall-app` (servers keep running) ostáva pravdivý.

- [ ] **Step 4: Build a testy**

Run: `cd cmd/stratus-app && go vet ./... && go test -count=1 ./... && go build -o /tmp/claude-1000/s/351779857904/scratchpad/stratus-app-lifecycle .`
Expected: vet bez výstupu, všetky balíky `ok`, build bez chyby

Run: `grep -n "servery bežia ďalej\|quitting leaves servers" cmd/stratus-app/main.go README.md`
Expected: žiadny výstup

- [ ] **Step 5: Commit**

```bash
git add cmd/stratus-app/main.go README.md
git commit -m "feat(app): start the servers with the window and stop them on quit"
```

- [ ] **Step 6: Ručná kontrola po inštalácii** (robí sa pri nasadení, nie v tejto úlohe): `make install-app`, ukončiť staré okno z lišty, spustiť nové — servery projektov v okne bežia; „Ukončiť a vypnúť servery“ s pracujúcou reláciou ukáže otázku; po ukončení `pgrep -fa "stratus serve"` neukazuje servery projektov okna a `pgrep -c -f "stratus pty-host"` ich terminály.
