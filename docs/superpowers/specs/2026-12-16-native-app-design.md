# Stratus ako natívna appka: upratanie, okno pre všetky projekty a dynamický flow

Dátum: 2026-12-16. Stav: používateľ návrh schválil 2026-12-16. Plány sa píšu po etapách,
prvý je pre etapu 1. Po schválení pribudli Remote Control (5, 6.1, 6.3), hlasový režim
(6.13, etapa 5), otázky od Clauda (6.14), režimy povolení (6.15) a najlepšie postupy
Claude Code a modelov (6.16). Pri hlasovom režime nechal používateľ otvorené otázky na môj
návrh. Pri schvaľovaní akcií a pri modeloch používateľ súhlasí s mojím odporúčaním
(5, 6.5, 6.6) a pri ostatnom s mojím návrhom.
Nadväzuje na vydanie v0.25.1, v ktorom Stratus počúva len na tomto počítači.
Nahrádza neúspešný pokus z vetvy `v3`.

Značky v texte:
- **[používateľ]** znamená, že to rozhodol používateľ.
- **[návrh]** je môj návrh. Používateľ ho videl alebo ho uvidí v tomto dokumente a môže ho zmeniť.
- Všetko ostatné je zistený stav kódu alebo dokumentácie.

## 1. Prečo

Používateľ chce jednu ucelenú natívnu appku pre Linux so všetkými funkciami, ktoré
používa. Má zachovať vzhľad a funkcie Stratusu a pribudnúť má dynamický flow postavený
na skilloch Superpowers. STT, Wiki a Vexor, záložka Agenti a Tím musia ostať.
Zbytočnosti musia odísť. Dôvod podľa jeho slov: „Prekáža mi veľa zbytočností.“

Prvý pokus (vetva `v3`) bola nová chatová appka. Vyhodila vzhľad aj väčšinu funkcií
a hotová z nej bola len prvá z piatich častí. Používateľ ho odmietol. Jeho pripomienky
z testovania sú vo vetve `v3`, v súbore `docs/feedback/2026-12-16-v3-testovanie.md`.
Chýbalo v ňom diktovanie, viditeľné kroky agentov a koordinátora, indikátor práce, logo
a karty pre otázky agentov.

### Ako sa Stratus používa (údaje za 60 dní, zo všetkých 34 projektových databáz)

- Používateľ pracuje v reláciách Claude v termináloch dashboardu. V deň písania v nich
  bežalo päť relácií v troch projektoch.
- Spustil 301 workflowov, z toho 247 v Claude a 54 v Codexe. Medián trvania bol 173 minút
  a 9 úloh pri zložitom spec, 43 minút a 3 úlohy pri spec a 19 minút a 2 úlohy pri bug.
- Za rovnaké obdobie vzniklo 209 plánov a 117 návrhov zo Superpowers. Superpowers sa teda
  používajú vo veľkom popri pevných fázach Stratusu.
- Codex mal 245 relácií a 165 z nich otvorilo skill zo Superpowers. Od novembra sa so
  Stratusom spojilo 113 relácií Codexu a 102 relácií Claude.
- Takmer nepoužité funkcie:
  - Insight: vyše 10 000 riadkov kódu, v UI len karta v nastaveniach, 19 z 26 tabuliek prázdnych.
  - Swarm: spolu 4 misie.
  - E2E workflow: spolu 5.
  - Spoločné úlohy: 7, naposledy 2026-11-04.
  - Spravované tímy: 3 tímy a 2 úlohy, naposledy 2026-11-10.
  - OpenCode: 2 relácie.
  - CI panel: vie len GitHub, ale pracovné projekty sú na iných hostingoch.
- Pevné fázy narážajú na skutočnú prácu. Stráže zablokovali agentov 378-krát. Z toho 184
  blokov boli zápisy architekta mimo `docs/` a 156 zápisy počas fázy kontroly.
- Bolesti:
  - Reštart servera ukončí relácie v termináloch. Stalo sa to aj pri nasadzovaní v0.25.0.
  - Vexor po každej zmene súboru preindexuje celý projekt. V najväčšom projekte reindex
    po 10 minútach vypršal a používateľ sa 2026-12-15 sťažoval na záťaž procesora.
- Wiki sa používa: má 1 458 stránok, 505 z nich bolo upravených.

## 2. Ciele, ne-ciele, anti-ciele

### Ciele
1. Menej zbytočností: ostane len to, čo sa používa (časť 6.1).
2. Jedno natívne okno pre všetky projekty s dnešným vzhľadom Stratusu, s ikonou v lište
   a s upozorneniami.
3. Dynamický flow zo skillov Superpowers. Vedenie zvolí kroky podľa úlohy a každú zmenu
   zdôvodní. Priebeh Stratus zistí sám, nikto ho nemusí zapisovať ručne.
4. Roly z Tímu s modelmi podľa nastavenia používateľa. Agenti sa riadia stupňom
   náročnosti úlohy.
5. Relácie v termináloch prežijú zatvorenie okna aj reštart a aktualizáciu Stratusu.
6. Vexor nezaťažuje počítač pri bežnej práci.

### Ne-ciele
- Codex nebude vykonávať roly ani kroky flow. Ostanú len správy medzi reláciami Claude
  a Codex. **[používateľ]**
- Appka pre macOS a Windows. **[návrh]** Používateľ chce appku do Linuxu.
- Prístup z iných zariadení. Ostáva stav z v0.25.1: len tento počítač, inak SSH tunel.
- Úpravy samotných Superpowers. Stratus ich súbory len číta. **[návrh]**
- OpenCode. **[návrh]**
- Chatové okno namiesto terminálu. Tadiaľ išiel pokus `v3`. Používateľ zvolil cestu A,
  ktorá terminál ponecháva.

### Anti-ciele (zlyhanie, aj keby všetko technicky fungovalo)
- Appka vyzerá inak ako dnešný Stratus, alebo v nej chýba funkcia, ktorú používateľ
  používa: Wiki, Vexor, STT, Agenti, Tím alebo terminál.
- Pribudne nová ceremónia. Používateľ ani agenti nesmú ručne zapisovať niečo, čo
  Stratus vie zistiť sám.
- Reštart alebo aktualizácia ukončí bežiace relácie.
- Agent beží na inom modeli alebo s inou úrovňou uvažovania, než používateľ nastavil pre
  jeho rolu a náročnosť, a nie je to vidieť.
- Appka je dlho napoly hotová. Každá etapa musí byť sama osebe použiteľná.

## 3. Obmedzenia

- **Hlavná binárka `stratus` ostáva čisté Go bez cgo.** Hooky ju spúšťajú pri každom
  volaní nástroja, preto musí štartovať rýchlo. Musí fungovať aj na stroji bez GTK.
  Okno preto bude samostatná binárka.
- **Len localhost (v0.25.1).** Server počúva na 127.0.0.1 a odmietne požiadavku, ktorej
  Host alebo Origin nie je loopback. WebSockety terminálu a živých aktualizácií musia ísť
  cez skutočný lokálny server, lebo asset server Wails ich neprenáša.
- **Stráže sa pri nedostupnom serveri zatvoria.** Mimo repozitára stratus-v2 zablokujú
  prácu agentov, keď server nebeží. Tvrdé pravidlá sa zatvoria aj pri chybe alebo
  vypršaní svojho hooku (6.16).
- **Každý projekt má vlastný server, port a databázu.** Port je v `.stratus.json` projektu.
  V jednom pracovnom projekte je tento súbor v `.gitignore`, takže v git worktree chýba.
  Databáza je v `~/.stratus/data/<hash>/stratus.db` a vedľa nej `project_info.json`
  s `project_root`.
- **Súbory Superpowers 7.0.2:**
  - návrhy: `docs/superpowers/specs/*.md`
  - plány: `docs/superpowers/plans/*.md`
  - záznam realizácie: `.superpowers/sdd/<plán>/progress.md`. Prvý riadok je
    `# SDD ledger — plan: <cesta k plánu>`, ďalej riadky `Task N: complete (commits …)`
    a `Ruling: …`.
  - Skill subagent-driven-development (SDD) celý tento priečinok **zmaže**, keď
    záverečná kontrola dopadne čisto. Stratus si preto musí uložiť, čo z neho prečíta.
- **SDD si model vyberá sám,** podľa vlastných pravidiel. Inštrukcie používateľa majú
  pred skillmi prednosť, takže Stratus musí agentom dodať tabuľku rolí ako inštrukciu.
- **Claude Code (nainštalovaná verzia 2.1.348):**
  - Nástroj Agent berie pri každom volaní `model` (len skratky `fable`, `opus`, `sonnet`,
    `haiku`) a `effort` (od verzie 2.1.292).
  - Definícia agenta v `.claude/agents/*.md` môže mať polia `model`, `effort` a `skills`.
  - Interaktívnu reláciu spustí `claude --model <m> --effort <e> "úvodná správa"`. Príznaky
    sú zdokumentované, ale spojenie všetkých troch treba overiť skúškou.
  - Hook PreToolUse môže volanie zamietnuť s dôvodom (`permissionDecision: "deny"`) alebo
    zmeniť vstup (`updatedInput`). Dokumentácia ale nezaručuje, že zmena `model` alebo
    `effort` funguje pri nástroji Agent.
  - Hook dostane v `tool_input` nástroja Agent zdokumentované kľúče `prompt`, `description`,
    `subagent_type` a `model`. Kľúč `effort` v zozname nie je.
  - SessionStart nesie `model` relácie a udalosti nástrojov nesú `effort.level`.
  - Notification má typy `permission_prompt`, `idle_prompt`, `agent_needs_input`,
    `elicitation_dialog` a ďalšie.
  - Tímy agentov v Claude Code sú len skúšobná funkcia. Či vnorený agent vie nastaviť model
    svojmu agentovi, dokumentácia nehovorí. Na ani jedno z toho sa návrh nespolieha.
- **Okno:** Linux, GTK4 a WebKitGTK 6.0 (balíky sú nainštalované), Wails v3.1.0.
  - Na X11 treba `WEBKIT_DISABLE_DMABUF_RENDERER=1`, inak je okno prázdne. Rieši to
    `cmd/stratus/webkit_env.go` vo vetve `v3`.
  - Dnešný dashboard s terminálom a živým WebSocketom vo WebKitGTK 6 funguje a
    `getUserMedia` aj `MediaRecorder` sú dostupné. Skutočné nahrávanie hlasu tam ešte
    vyskúšané nie je.
- **Kód:**
  - Testy ostávajúcich častí musia prechádzať a pre nový kód platí TDD
    (`.claude/rules/tdd-requirements.md`).
  - Vydania idú cez `make release` a pred zostavením binárky treba zostaviť frontend.

## 4. Spôsoby

Zvažoval som tri cesty a používateľ 2026-12-16 zvolil **A**.

**A) Prestavať dnešný Stratus (zvolené).** Kód, testy aj vzhľad ostanú a zbytočnosti sa
vymažú. Pribudne natívne okno pre všetky projekty, s oknom a lištou prevzatými z `v3`.
Terminály budú držať samostatné procesy. Flow stavia na skilloch Superpowers a priebeh
z nich Stratus zisťuje sám.
- Výhody: zachová vzhľad, funkcie a vyše 40 000 riadkov testov a nemení spôsob, akým
  používateľ pracuje. Dodáva sa po častiach a každá je hneď použiteľná.
- Nevýhody: veľké upratovanie treba robiť opatrne, aby sa nerozbilo, čo ostáva.
  Pribudnú procesy, ktoré držia terminály.

**B) Dokončiť `v3`.** Do novej chatovej appky by sa prenieslo, čo ostáva. S Vedením by sa
používateľ rozprával v okne, nie v termináli.
- Nevýhody: najdlhšia cesta, kým appka dobehne dnešný Stratus, a mení spôsob práce.
  Prvý pokus touto cestou neuspel.

**C) Len upratať a dať do okna.** Server pre každý projekt ostane bez zmeny a okno bude
len rám okolo dashboardu jedného projektu.
- Nevýhody: reštart by ďalej ukončoval relácie a chýbal by prehľad naprieč projektmi.

Zvažoval som aj **jeden spoločný server pre všetky projekty**. Zamietol som ho **[návrh]**:
API, hooky aj MCP by sa museli prerobiť na prácu s viacerými projektmi naraz a ciele to
nepotrebujú. Server pre každý projekt ostáva a okno ich spúšťa a sleduje.

## 5. Čo rozhodol používateľ

- Chce jednu natívnu appku pre Linux so všetkými funkciami a s vizuálom a funkciami
  Stratusu.
- Chce dynamický flow so skillmi Superpowers.
- STT, Wiki a Vexor, záložka Agenti a Tím musia ostať. Zbytočnosti musia ísť preč.
- Dôvod: „Prekáža mi veľa zbytočností.“
- Modely podľa rolí v Tíme:

  | Rola | Model |
  |---|---|
  | Vedenie | Fable |
  | Diagnostika | Opus |
  | Návrh a plán | Fable |
  | Implementácia | Sonnet |
  | Kontrola | Opus |
  | Koordinátor | Opus |

- Po prieskume najlepších postupov (6.16) používateľ súhlasí s mojím odporúčaním:
  Diagnostika na stupni náročná predvolene beží na Fable, ostatné modely ostávajú a appka
  ukáže spotrebu podľa flowu, roly a modelu. Explore beží na Haiku. Doplnené po schválení
  návrhu.
- Agenti sa riadia stupňom náročnosti tak, ako ho používateľ nastaví.
- Codex sa odpojí. Ostanú len správy medzi Claude a Codexom.
- Možnosť Claude Remote Control musí ostať: relácie na tomto počítači sa dajú ovládať
  z claude.ai/code a z aplikácie Claude (doplnené po schválení návrhu).
- Hlasový režim (doplnené po schválení návrhu): rozprávať sa s Claudom hlasom kedykoľvek,
  aj keď agenti bežia na pozadí, pýtať sa, čo robia, a usmerňovať ich. Mozgom ostáva
  Claude. Režim sa zapína prepínačom a kým je zapnutý, appka počúva stále, ako v Codexe.
  Beží v okne appky. Prepis aj hlas idú na lokálne modely s rozhraním OpenAI. Ostatné
  otázky nechal používateľ na môj návrh (6.13).
- Cesta A.
- Malé zmeny robí Vedenie priamo, bez flow a bez schvaľovania. Flow so schváleným plánom
  je pre väčšiu prácu a Stratus Vedeniu zápis neblokuje.
- Plán aj push, zlúčenie a nasadenie schvaľuje používateľ v termináli. Do terminálu
  Stratus nikdy nepíše. Appka ukáže otázku ako kartu a pošle upozornenie.
- Po prieskume najlepších postupov používateľ súhlasí s mojím odporúčaním (doplnené po
  schválení návrhu): akcie s následkami, teda spustenie Realizácie, push, zlúčenie
  a nasadenie, sa schvaľujú vlastnou žiadosťou Claude Code o povolenie, nie otázkou.
  Voľby s možnosťami ostávajú otázkou AskUserQuestion (6.6).
- Otázky, ktoré Claude počas práce kladie, musia byť v appke (6.14). Doplnené po
  schválení návrhu.
- Režimy povolení Claude Code, napríklad auto a `--dangerously-skip-permissions`, sa
  musia dať prepínať (6.15). Doplnené po schválení návrhu.
- Najlepšie postupy Claude Code a modelov musia byť v návrhu (6.16). S tým, ako ich
  navrhujem, používateľ súhlasí. Doplnené po schválení návrhu.
- Dáta odstránených funkcií sa v etape 1 zmažú.
- Tabuľku toho, čo ostane a čo odíde (časť 6.1), som navrhol ja. Používateľ proti nej
  nenamietal.

## 6. Návrh

### 6.1 Čo ostane, čo sa zlúči a čo odíde **[návrh, bez námietok]**

| Časť | Osud | Poznámka |
|---|---|---|
| Prehľad | ostáva | ukáže flow a to, čo čaká na používateľa |
| Agenti | ostáva | pribudne rola, náročnosť, model a úroveň uvažovania |
| Tím | ostáva | tabuľka rolí a náročnosti; pribudnú sem správy |
| Wiki | ostáva | pribudne sem Memory a Retrieve |
| Nastavenia | ostáva | bez karty Insight a CI |
| Terminál | ostáva | relácie prežijú reštart (6.3) |
| STT | ostáva | spoločný kontajner podľa v0.25.1 |
| Vexor | ostáva | oprava indexovania (6.8) |
| Pravidlá a ADR, hľadanie `retrieve` | ostáva | využíva ich Wiki a agenti |
| Statusline a HUD v Claude Code | ostáva | ukáže flow namiesto fázy |
| Mod mdview | ostáva | nesúvisí |
| Claude Remote Control | ostáva | relácie v termináloch Stratusu aj relácie spustené z mobilu fungujú so Stratusom (6.3, 6.7) **[používateľ]** |
| Hlasový režim | pribudne | rozhovor s Vedením aj Koordinátorom (6.13) **[používateľ]** |
| Otázky od Clauda | pribudne | otázka s možnosťami v okne, odpoveď kliknutím (6.14) **[používateľ]** |
| Režimy povolení | pribudne | prepínanie režimu relácie vrátane auto a bez povolení (6.15) **[používateľ]** |
| Memory, Retrieve | zlúči sa | do záložky Wiki ako hľadanie a pamäť |
| Comms (správy, kto je online) | zlúči sa | do záložky Tím |
| Pevné workflowy spec a bug, stavový automat fáz | nahradí sa | dynamickým flow (6.4) |
| Swarm | odíde | celý: režim, MCP nástroje, tabuľky, UI |
| E2E workflow | odíde | |
| Spoločné úlohy (`shared_task_*`) | odíde | |
| Insight a jeho rodina | odíde | product_intelligence, artifacts, trajectory_engine, workflow_synthesis, knowledge_engine a ich API, tabuľky a karta. **Ostáva**, čo potrebuje Wiki: `internal/insight/llm`, `wiki_engine`, `ingest`, `onboarding` |
| OpenCode | odíde | `--target opencode`, plugin, príkazy, agenti |
| CI panel | odíde | |
| Codex ako vykonávateľ | odíde | ostanú len správy (6.9) **[používateľ]** |
| Spravované tímy (procesy spúšťané Stratusom, `team_*`) | odíde | roly bežia ako agenti Claude Code (6.5) |
| Agenti `delivery-*` a skilly workflowov (`spec`, `spec-complex`, `bug`, `e2e`, `swarm`, `resume`, `summarize-workflow`) | nahradí sa | štyrmi agentmi rolí a inštrukciou flow |
| Hooky `teammate_idle`, `task_completed` | odíde | slúžia tímom agentov Claude Code, ktoré nový návrh nepoužíva. Udalosti TaskCreated a TaskCompleted sa môžu vrátiť ako zdroj priebehu Koordinátora (6.16) |

Ostatné skilly, ktoré Stratus inštaluje, ostávajú. Ich preberanie nie je súčasťou tohto
návrhu. Šesť z nich dnes beží ako agent `delivery-*`. Tie prejdú na agentov rolí
**[návrh]**:
- `code-review`, `security-review` a `run-tests` na Kontrolu,
- `find-bugs` na Diagnostiku,
- `explain-architecture` a `create-architecture` na Návrh a plán.

### 6.2 Okno

Pre obrazovky platí vzhľad dnešného Stratusu. Mení sa len to, čo je opísané nižšie.

- **Samostatná binárka `stratus-app`** (`cmd/stratus-app`), Wails v3, len Linux.
  Prevezme okno, ikonu v lište, jedinú bežiacu inštanciu a nastavenie WebKitu z `v3`.
  Logo je v `frontend/public/logo.png`.
- **Ľavý panel s projektmi.** Ukáže projekty, ktoré si používateľ pridal. Pri každom je
  stav: či server beží, či niektorý agent pracuje a koľko vecí čaká na používateľa.
  Nový projekt sa pridá zo zoznamu známych projektov (`~/.stratus/data/*/project_info.json`)
  alebo výberom priečinka. **[návrh]**
- **Hlavná plocha** ukáže dashboard zvoleného projektu z `http://localhost:<port>`.
  Ak server projektu nebeží, appka ho spustí. Server beží odpojene od okna a zatvorenie
  alebo ukončenie appky ho nezastaví. **[návrh]**
- **Ikona v lište** farbou ukáže, že niečo čaká. Menu obsahuje projekty s čakajúcimi
  vecami, otvorenie okna a ukončenie appky.
- **Upozornenia** sa zobrazia, keď:
  - relácia alebo agent čaká na odpoveď (Notification `permission_prompt`, `idle_prompt`,
    `agent_needs_input`, `elicitation_dialog`, alebo otázka cez AskUserQuestion),
  - plán čaká na schválenie,
  - push alebo zlúčenie čaká na povolenie,
  - Realizácia skončila alebo zlyhala,
  - relácia skončila chybou (StopFailure: `rate_limit`, `billing_error`,
    `authentication_failed`, `server_error`) alebo sa minul limit používania (6.16).

  Kliknutie otvorí okno na správnom projekte a termináli.
- **Aktualizácia.** Keď je nainštalovaná `stratus` novšia ako bežiace servery, appka
  ponúkne ich reštart. Relácie pritom prežijú (6.3). **[návrh]**
- **Diktovanie** musí v okne fungovať vrátane skutočného nahrávania.

```
┌────────────────┬─────────────────────────────────────────────────────────────┐
│ [logo] Stratus │ Prehľad  Agenti  Tím  Wiki  Nastavenia               🎤     │
│                ├─────────────────────────────────────────────────────────────┤
│ ● projekt-a  2 │  (dashboard zvoleného projektu, dnešný vzhľad)              │
│ ● projekt-b    │                                                             │
│ ○ projekt-c    │                                                             │
│                │                                                             │
│ + pridať       │  Terminály: [Vedenie ▸ názov relácie] [Koordinátor] [+]     │
└────────────────┴─────────────────────────────────────────────────────────────┘
 ● server beží, ○ nebeží, číslo = počet vecí, ktoré čakajú na teba
```

### 6.3 Terminály, ktoré prežijú

Dnes je terminál dieťaťom procesu `stratus serve`. Posledných 256 KB výstupu drží
server v pamäti. Keď server skončí, shell aj relácia Claude v ňom skončia.

Nový stav **[návrh]**:
- Každý terminál drží vlastný malý proces (`stratus pty-host`), ktorý beží odpojene
  od servera. Vlastní PTY aj shell, uchováva posledný výstup a počúva na Unix sockete
  dostupnom len používateľovi.
- Server sa k nemu pripojí a prepája ho s WebSocketom dashboardu. Po štarte sa znova
  pripojí ku všetkým živým terminálom svojho projektu.
- Terminál skončí, len keď skončí jeho shell alebo keď ho používateľ zavrie.
- Preto `claude remote-control` alebo `claude --remote-control` v termináli Stratusu
  prežije reštart servera ako každý iný proces a relácia sa dá ďalej ovládať z mobilu
  **[používateľ]**.
- Proces terminálu musí byť malý a meniť sa zriedka. Bežiaci terminál si novú verziu
  nevezme a novší server sa musí vedieť pripojiť aj k staršiemu procesu.
- Záložka terminálu ukáže rolu (Vedenie, Koordinátor), názov relácie Claude a režim
  povolení (6.15).
- Tlačidlo `+` ponúkne „Vedenie“, ktoré spustí `claude` s modelom a úrovňou uvažovania
  Vedenia a so zvoleným režimom povolení (6.15), alebo obyčajný „Terminál“.
- Relácie, ktoré Stratus spúšťa (Vedenie cez `+`, Koordinátor po schválení), majú zapnuté
  Remote Control (`--remote-control` s názvom roly a projektu), aby sa dali sledovať
  a ovládať aj z mobilu **[návrh]**.
- Remote Control potrebuje prihlásenie cez claude.ai. Nefunguje s API kľúčom, s bránou
  cez `ANTHROPIC_BASE_URL` ani s `CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC`. Relácie
  s Remote Control preto tieto premenné ani lokálne endpointy s rozhraním OpenAI
  nedostanú a kontrola pred štartom na ne upozorní **[návrh]** (6.16).

### 6.4 Dynamický flow

**Vstup.** Používateľ otvorí Vedenie v termináli projektu a napíše, čo chce. Nepoužíva
`/spec`, `/bug` ani `/swarm`. **[návrh]**

**Kedy vznikne flow.** Na obyčajnú otázku alebo prezretie flow nevznikne. Malú zmenu
urobí Vedenie priamo, bez flow a bez schvaľovania, a čo je malé, posúdi samo
**[používateľ]**. Pri väčšej zmene Vedenie založí flow jedným volaním MCP (`flow_start`). Volanie obsahuje
názov, zvolené kroky a dôvod tejto voľby. Keď Vedenie kroky neskôr zmení, zavolá
`flow_steps` s dôvodom. Je to jediné, čo agent zapisuje ručne. Priebeh krokov Stratus
zistí sám, takže `transition_phase`, `start_task` ani `complete_task` netreba. **[návrh]**

**Katalóg krokov** **[návrh]**:

| Krok | Skill Superpowers | Rola | Výsledok | Brána |
|---|---|---|---|---|
| Ujasnenie | brainstorming | Vedenie | návrh v `docs/superpowers/specs/` | návrh schváli používateľ v rozhovore; je to pravidlo skillu, Stratus ho nevynucuje |
| Príčina | systematic-debugging | Diagnostika | správa o príčine | — |
| Plán | writing-plans | Návrh a plán | plán s úlohami a náročnosťou v `docs/superpowers/plans/` | používateľ schváli plán **žiadosťou Claude Code o povolenie** pri volaní, ktoré spúšťa Realizáciu (6.6), potom Stratus spustí Realizáciu |
| Realizácia | subagent-driven-development, v ňom test-driven-development a kontroly | Koordinátor, ktorý spúšťa Implementáciu a Kontrolu | commity vo vetve, záznam úloh | — |
| Zlúčenie | finishing-a-development-branch (spúšťa ho SDD na konci) | Koordinátor | zlúčenie, PR, ponechanie alebo zahodenie vetvy | používateľ povolí push alebo zlúčenie v žiadosti Claude Code o povolenie (pravidlo 3) |

Typické poradie krokov. Vedenie ho prispôsobí úlohe:
- nová funkcia: Ujasnenie → Plán → Realizácia → Zlúčenie
- chyba: Príčina → Plán → Realizácia → Zlúčenie
- malá zmena: bez flow, Vedenie ju urobí priamo **[používateľ]**

Plán so schválením sa nedá vynechať, kým flow mení kód. Kontrola je vždy súčasťou
Realizácie, lebo ju SDD robí po každej úlohe.

**Čo Stratus sleduje sám:**
- **Skilly:** volanie nástroja Skill so skillom `superpowers:*` povie, ktorý krok beží
  v ktorej relácii.
- **Súbory:** návrh, plán a záznam SDD v projekte aj v jeho worktree. Stratus si
  uloží, čo prečíta, lebo SDD záznam na konci zmaže.
- **Agenti:** volania nástroja Agent (rola, model, popis) a SubagentStart a SubagentStop.
- **Čakanie:** Notification a otázky AskUserQuestion.
- **Relácie:** SessionStart (model) a SessionEnd. Ku každej relácii Stratus pozná
  terminál, v ktorom beží.

**Záznam flow obsahuje:**
- názov,
- relácie Vedenia a Koordinátora,
- vetvu a worktree,
- kroky so stavom a s históriou zmien aj dôvodmi,
- cesty k návrhu a plánu,
- úlohy s náročnosťou a jej dôvodom, stavom, commitmi a spustenými agentmi,
- schválenia (kto a kedy),
- výsledok.

V jednom projekte môže bežať viac flowov naraz. Každé Vedenie má svoje.

**Realizácia** **[návrh]**:
1. Keď používateľ plán schváli (6.6), Stratus zaznamená schválenie a pripraví worktree
   s vetvou pre flow. Skopíruje doň súbory zo zoznamu `.worktreeinclude` a spustí
   inštaláciu závislostí projektu (6.16).
2. V novej záložke terminálu v tomto worktree spustí Koordinátora z jeho definície
   agenta. Tá mu dá pravidlá ako systémový prompt a povolí mu len agentov rolí
   a Explore (6.16):
   `claude --agent koordinator --name <flow> --remote-control --model <model Koordinátora>
   --effort <úroveň> "<pokyn: zrealizuj plán X skillom subagent-driven-development, flow Y>"`.
   Prostredie dostane `CLAUDE_CODE_DISABLE_WORKFLOWS=1` a fast mode je vypnutý.
3. Terminál dostane premenné prostredia s ID flow a portom servera, aby hooky trafili
   správny server, aj keď v worktree chýba `.stratus.json`.
4. Koordinátor beží v termináli, kde ho používateľ vidí a môže mu písať.
5. Či Realizácia skončila, určí záznam SDD a záverečná kontrola, nie udalosť Stop, lebo
   agenti na pozadí môžu ešte bežať. Koordinátor potom pošle výsledok relácii Vedenia
   správou medzi reláciami, ktorú Claude Code vie od verzie 2.1.224. Nečinná relácia ju
   dostane hneď ako nový ťah. Hook `inbox` ostáva pre správy z Codexu (6.16).

**Koniec flow a Wiki.** Keď flow skončí, Stratus z neho napíše stránku do Wiki, ako dnes
krok learn. Použije návrh, plán, uložený záznam SDD a commity a dnešné doplnenie textu
cez LLM (`orchestration/wiki_autodoc.go`). Takto dnes vzniká väčšina stránok Wiki
(1 016 z 1 458) a všetkých 216 nových za posledných 60 dní, takže bez toho by Wiki
prestala rásť. Kroky artifact a knowledge odídu spolu s Insightom.

Návrh píše Vedenie, lebo vychádza z rozhovoru s používateľom. Plán píše agent Návrh
a plán podľa schváleného návrhu. Vedenie mu môže dať aj technické časti návrhu, napríklad
dátový model. **[návrh]**

### 6.5 Roly a náročnosť

| Rola | Ako beží | Model **[používateľ]** | Úroveň uvažovania **[návrh]** |
|---|---|---|---|
| Vedenie | relácia používateľa v termináli | Fable | high |
| Koordinátor | samostatná relácia v termináli, spúšťa ju Stratus po schválení plánu | Opus | medium |
| Návrh a plán | agent | Fable | podľa náročnosti |
| Diagnostika | agent | Opus, na stupni náročná Fable **[používateľ, podľa návrhu]** | podľa náročnosti |
| Implementácia | agent | Sonnet | podľa náročnosti |
| Kontrola | agent | Opus | podľa náročnosti |

**Stupne náročnosti** **[návrh]** sú tri: jednoduchá, bežná a náročná. Vychádzajú
z pravidiel, podľa ktorých SDD vyberá model:
- **jednoduchá:** 1–2 súbory, plán obsahuje hotový kód alebo presný postup,
- **bežná:** viac súborov, zapojenie do existujúceho kódu,
- **náročná:** návrhové rozhodnutia, široké pochopenie kódu, súbežnosť, bezpečnosť
  alebo migrácia dát.

**Tabuľka v záložke Tím** **[návrh]**:
- Pre každú rolu agenta (Návrh a plán, Diagnostika, Implementácia, Kontrola) a každý
  stupeň nastaví používateľ model a úroveň uvažovania.
- Predvolený model je model roly na všetkých stupňoch. Výnimkou je Diagnostika, ktorá má
  na stupni náročná Fable **[používateľ, podľa návrhu]**. Predvolená úroveň uvažovania je
  low pre jednoduchú, medium pre bežnú a high pre náročnú. Stratus ju pri každom spustení
  odovzdá výslovne, lebo dokumentácia sa v predvolených hodnotách rozchádza (6.16).
- Vedenie a Koordinátor majú po jednom nastavení, lebo sa spúšťajú skôr, ako je
  náročnosť známa. V relácii ich používateľ vie zmeniť cez `/model` a `/effort`.
- Tabuľka je spoločná pre všetky projekty. Projekt ju môže prepísať, ako dnes funguje
  profil Tímu v `.stratus.json`.
- Ponuka modelov a úrovní uvažovania ide z kontroly katalógu, ktorú etapa 4 postaví
  podľa dnešnej `GET /api/teams/preflight`, len bez Codexu a OpenCode. Etapa 1 túto
  cestu zmaže spolu s tímami, jej kód ostáva v histórii gitu (commit 957d8cb) **[návrh]**.
- Tím ukáže pri každej relácii skutočný model a úroveň uvažovania a upozorní, keď ich
  prepíše premenná prostredia alebo nastavenie mimo appky (6.16).
- Tím ukáže spotrebu tokenov podľa flowu, roly, stupňa a modelu, aby bolo vidieť, či sa
  Fable vo Vedení oplatí **[používateľ, podľa návrhu]**.
- Tím nastaví aj predvolený režim povolení pre každú rolu (6.15).

**Kto určí stupeň** **[návrh]**:
- Agent Návrh a plán zapíše ku každej úlohe stupeň s dôvodom na jeden riadok, napríklad
  `**Náročnosť:** bežná — mení API aj databázu`.
- Pre Príčinu a pre samotné plánovanie určí stupeň Vedenie.
- Používateľ môže stupeň zmeniť na karte plánu pred schválením. Úloha bez stupňa sa
  berie ako bežná a karta na to upozorní.
- Po schválení sa stupne nemenia. Zmeniť ich môže len nové plánovanie s dôvodom.

**Ako sa nastavenie dodrží** **[návrh]**:
- Stratus nainštaluje definície agentov rolí. Kontrola má len nástroje na čítanie
  a spúšťanie testov, Diagnostika zapisuje len do dočasnej kópie projektu (6.6)
  a Návrh a plán len do `docs/`. Pravidlo pre Návrh a plán ostane hookom, len ak nemá
  výnimky. Tím ukáže, koľkokrát ktoré pravidlo zablokovalo (6.16).
- Definícia Kontroly ju vedie hľadať len chyby, ktoré menia správnosť voči plánu
  a návrhu. „Bez nálezov“ je platný výsledok. Definície Implementácie a Návrhu a plánu
  žiadajú pokračovať, kým nie je hotovo, a overiť zmenu skutočnou kontrolou (6.16).
- Do relácií Vedenia a Koordinátora vloží tabuľku rolí a pokyn uviesť pri každom
  spustení agenta úlohu alebo stupeň v jednom strojovo čitateľnom riadku. Vloží ich
  pri štarte, obnovení, `/clear` aj po kompaktovaní relácie, pokojným jazykom bez
  MUSÍŠ a NIKDY (6.16).
- Hook PreToolUse na nástroji Agent overí rolu, stupeň úlohy, model aj úroveň
  uvažovania. Ak nesedia, spustenie zamietne s dôvodom, ktorý povie správne hodnoty,
  napríklad „Implementácia, úloha 6 je náročná: model sonnet, úroveň high“. Hook beží
  s `onFailure: "block"` a pri chybe vstupu zamietne (6.16).
- Ak sa ukáže, že hook úroveň uvažovania z volania nevidí, Stratus vygeneruje pre
  každú rolu a stupeň vlastnú definíciu agenta s poliami `model` a `effort`, ktoré
  dokumentácia zaručuje. Hook potom kontroluje len typ agenta.
- Záložka Agenti ukáže pri každom agentovi skutočný model a úroveň uvažovania.

**Ktoré relácie a ktorí agenti** **[návrh]**:
- Každá relácia Claude v projekte dostane pri štarte pokyn pre flow a tabuľku rolí
  a počíta sa ako Vedenie. Výnimkou sú relácie Koordinátora. Tie spúšťa Stratus
  a označí ich premennými prostredia v ich termináli.
- Relácia spustená mimo appky beží s modelom z nastavení používateľa. Dnes je to Opus
  s úrovňou xhigh z `~/.claude/settings.json`, nie Fable. Tím ju preto označí (6.16).
- Superpowers 7.0.2 spúšťa všetkých svojich agentov ako `general-purpose`. Koordinátor
  preto dostane pokyn použiť namiesto nich agentov rolí. Pokyn používateľa má pred
  skillom prednosť.
- V relácii Koordinátora smú bežať len agenti rolí a vyhľadávací agent Explore. Povolí
  ich už definícia agenta Koordinátora (`tools: Agent(...)`), takže iného agenta odmietne
  sám Claude Code. Ak by sa to obišlo, hook ho zamietne s dôvodom, ktorý povie, ktorého
  agenta roly použiť (6.16).
- Explore beží na Haiku. Stratus nainštaluje agenta projektu s menom Explore
  a `model: haiku` **[používateľ, podľa návrhu]**.
- V ostatných reláciách bežia ostatní agenti (Explore, Plan, `general-purpose`,
  agenti projektu) ako dnes. Hook ich nekontroluje, záložka Agenti ukáže ich model.

**Stupeň pri spustení agenta a zvýšenie stupňa** **[návrh]**:
- Agent roly v Realizácii uvedie číslo úlohy a stupeň vezme hook zo schváleného plánu.
- Dávka viacerých úloh dostane stupeň najťažšej z nich. Opakovaná kontrola úlohy
  dostane stupeň úlohy.
- Záverečná kontrola celej vetvy a oprava jej nálezov bežia na stupni náročná.
- Keď SDD potrebuje silnejší model (4. a 5. kolo opráv alebo hlásenie BLOCKED), smie
  pre to jedno spustenie zvýšiť stupeň o jeden, najviac na náročnú, a uviesť dôvod.
  Zvýšenie sa zapíše do flow a je vidieť.
- Samotný stupeň bez úlohy sa smie uviesť len mimo Realizácie, napríklad keď Vedenie
  spúšťa Diagnostiku.

### 6.6 Tri pevné pravidlá **[návrh, bez námietok]**

1. **Väčšia práca sa bez schválenia nespustí.** Keď je plán hotový, Vedenie zavolá
   nástroj MCP, ktorý spúšťa Realizáciu. Toto volanie má pravidlo `ask`, takže Claude Code
   sa používateľa opýta vlastnou žiadosťou o povolenie **[používateľ, podľa návrhu]**.
   Model ju nevie obísť ani predstierať, ukáže sa aj v auto režime a príde aj cez Remote
   Control. Po povolení Stratus zapíše schválenie v PostToolUse a Koordinátora spustí
   až potom. Agent Implementácia sa dá spustiť len vo flow so
   schváleným plánom. Malé zmeny robí Vedenie priamo a Stratus mu zápis neblokuje
   **[používateľ]**.
2. **Autor nekontroluje svoj kód a kontrola kód nemení.** Kontrola nemôže zapisovať,
   čo stráži aj hook. Implementáciu a Kontrolu robia vždy rôzni agenti. Diagnostika
   smie zapisovať len do dočasnej kópie projektu (vlastný git worktree). Tam si pridá
   diagnostické výpisy alebo test, ktorý chybu ukáže, ako to žiada skill
   systematic-debugging. Z tej kópie sa nič nezlúči a test odovzdá v správe ako text.
   Toto pravidlo nahrádza dnešnú stráž podľa fáz.
3. **Push, zlúčenie a nasadenie len s povolením používateľa.** Pravidlo platí pre všetky relácie
   Claude v projekte. Relácie Codexu nestráži, lebo z Codexu ostávajú len správy (6.9).
   Push v Codexe stráži jeho vlastné nastavenie schvaľovania. Hook pri týchto príkazoch
   vráti `permissionDecision: "ask"`, takže Claude Code ukáže vlastnú žiadosť o povolenie
   **[používateľ, podľa návrhu]**:
   - `git push`,
   - zlúčenie do hlavnej vetvy,
   - zlúčenie PR,
   - príkazy na nasadenie, ktoré si používateľ pre projekt zapíše (predvolene žiadne).

   Model žiadosť nevie obísť ani predstierať, ukáže sa aj v auto režime a príde aj cez
   Remote Control. Stratus povolenie zapíše v PostToolUse. Povolenie platí pre jeden
   príkaz. Na karte v okne môže používateľ zvoliť aj „Povoliť do konca flow“ a hook
   potom rovnaké príkazy do konca flow pustí bez žiadosti. Mimo flow platí povolenie
   len pre jeden príkaz. Pravidlo platí v každom režime povolení vrátane režimu bez
   povolení (6.15) a jeho hook beží s `onFailure: "block"` (6.16).

**Kde sa schvaľuje** **[používateľ, podľa návrhu]**: spustenie Realizácie, push,
zlúčenie a nasadenie sa schvaľujú vlastnou žiadosťou Claude Code o povolenie v termináli,
kde agent čaká, alebo cez Remote Control. Voľby s možnosťami ostávajú otázkou
AskUserQuestion a dajú sa zodpovedať aj v okne (6.14). Agent na odpoveď čaká bez
časového limitu. Stratus nič nepovolí ani nezodpovie sám a do terminálu sám od seba
nepíše (klávesa režimu na kliknutie používateľa je v 6.15). Appka ukáže žiadosť aj
otázku ako kartu v sekcii „Čaká na teba“ a pošle upozornenie, ktoré otvorí správny
terminál.

### 6.7 Záložky

**Prehľad:**
- karty bežiacich flowov s krokmi, aktuálnym krokom, úlohami a históriou zmien s dôvodmi,
- karta plánu so stupňami, ktoré sa dajú pred schválením upraviť (schvaľuje sa
  žiadosťou o povolenie v termináli alebo cez Remote Control),
- sekcia „Čaká na teba“,
- história hotových flowov a starých workflowov len na čítanie.

Karta otázky ukáže otázku aj všetky možnosti a odpovedať sa dá kliknutím priamo na nej
(6.14). Karta žiadosti o povolenie ukáže príkaz a tlačidlo „Otvoriť terminál“ a povoľuje
sa v termináli **[používateľ, podľa návrhu]**. Odpovedať aj povoliť sa dá aj cez Remote
Control na claude.ai/code alebo v aplikácii Claude a Stratus odpoveď zaznamená rovnako.
Relácia spustená z mobilu nemá v Stratuse terminál, preto jej karta tlačidlo „Otvoriť
terminál“ nemá **[návrh]**.

```
┌ Flow: Oprava exportu ───────────────────────────── Realizácia · úlohy 5/7 ┐
│ Ujasnenie ✓ → Plán ✓ schválený 10:02 → Realizácia ▶ → Zlúčenie            │
│ Úloha 6 · náročná · Implementácia · sonnet/high · beží 4 min              │
│ 10:31 pridaný krok Príčina: „test exportu padá aj na main, treba príčinu“ │
└───────────────────────────────────────────────────────────────────────────┘
┌ Čaká na teba ─────────────────────────────────────────────────────────────┐
│ Koordinátor: „Push vetvy fix/export do origin?“   [Otvoriť terminál]      │
│ Vedenie: „Ktorú verziu API použiť?“  [v2] [v3] [Iná odpoveď…]             │
└───────────────────────────────────────────────────────────────────────────┘
```

**Agenti:** živý zoznam relácií a agentov. Pri každom je rola, stupeň, model, úroveň
uvažovania, úloha, posledný krok, ktorý sa priebežne mení, a čas. Pod tým sú hotoví
agenti s výsledkom. Vzhľad ostáva dnešný.

**Tím:**
- tabuľka rolí a stupňov (6.5) s predvoleným režimom povolení pre každú rolu (6.15),
- skutočný model a úroveň uvažovania relácií, upozornenie na prepísanie a spotreba
  podľa flowu, roly a modelu (6.5, 6.16),
- Správy: správy medzi reláciami vrátane Codexu, zoznam relácií online a možnosť
  napísať správu.

```
Rola            jednoduchá        bežná             náročná
Návrh a plán    fable · low       fable · medium    fable · high
Diagnostika     opus · low        opus · medium     fable · high
Implementácia   sonnet · low      sonnet · medium   sonnet · high
Kontrola        opus · low        opus · medium     opus · high
Vedenie         fable · high      (jedno nastavenie)
Koordinátor     opus · medium     (jedno nastavenie)
```

**Wiki:**
- dnešná Wiki,
- hľadanie, ktoré nahradí Retrieve: kód cez Vexor, pravidlá a wiki,
- pamäť, ktorá nahradí Memory: udalosti, uložené poznámky a časová os.

**Nastavenia:**
- STT,
- hlasový režim: endpoint hlasu, model a hlas (6.13),
- Vexor (indexovanie),
- Wiki,
- upozornenia,
- príkazy na nasadenie pre pravidlo 3,
- projekty, servery a aktualizácia.

### 6.8 Vexor **[návrh]**

Dnes po každej zmene súboru prebehne o 5 sekúnd úplný reindex projektu
(`api/server.go`, `indexWorker`). `vexor index` vie indexovať len celý priečinok.

Nový stav:
- Automatický reindex prebehne najviac raz za nastavený interval, predvolene 30 minút,
  a len ak sa odvtedy zmenili súbory.
- Beží s nízkou prioritou procesora aj disku, nikdy dva naraz a s časovým limitom.
- Pribudne tlačidlo „Reindexovať teraz“ a stav indexu sa ukáže vo Wiki a v Nastaveniach.
- Staviteľ zmeria, či `vexor index` pri nezmenených súboroch znovu použije uložené
  embeddingy. Ak áno, záťaž robí prechádzanie súborov a pomôžu vylučovacie vzory.

### 6.9 Codex: len správy **[používateľ]**

- **Ostáva:**
  - hooky Codexu na registráciu relácie, doručenie správ a koniec relácie,
  - nástroje MCP `peers_list`, `peer_rename`, `message_send`, `message_inbox`
    a `message_wait`.
- **Odíde:**
  - Codex ako vykonávateľ v Tíme vrátane pripájania chatov,
  - väzba relácie na workflow,
  - stráž Codexu,
  - kroky Codexu vo flow.
- Relácie Codexu uvidí používateľ v Tíme medzi reláciami online.

### 6.10 Údaje a prechod **[návrh]**

- Databázy projektov ostávajú a flow dostane nové tabuľky.
- História workflowov spec a bug ostane v Prehľade len na čítanie.
- Tabuľky odstránených funkcií zmaže migrácia v etape 1, rovnako ako pri odstránení
  Guardiana: swarm, spoločné úlohy, Insight a jeho rodina, spravované tímy a CI. Ich
  dáta sa tým stratia. Používateľ to odsúhlasil **[používateľ]**.
- Pred vydaním etapy, ktorá odstráni swarm alebo pevné workflowy, appka a release notes
  vypíšu bežiace misie a workflowy. Používateľ ich dokončí alebo zruší. V deň písania
  bežali workflowy vo viacerých projektoch a jedna swarm misia.
- `stratus refresh` v projektoch nahradí agentov `delivery-*` a skilly workflowov
  agentmi rolí a vymaže súbory OpenCode, ktoré kedysi zapísal.
- `stratus refresh` prepíše aj pravidlá a texty, ktoré žiadajú starý workflow:
  `rules/workflow-governance.md`, inštrukcie MCP servera stratus a riadok SessionStart
  „Register a workflow before delegating“. Inak by každá relácia odporovala tomu, že
  `transition_phase` nikto nevolá (6.12, 6.16).

### 6.11 Etapy

Každá etapa sa vydá a nasadí samostatne a je sama osebe použiteľná. Poradie najprv
rieši dôvod, pre ktorý používateľ appku chce, teda zbytočnosti.

1. **Upratanie a stabilita, v dnešnom Stratuse v prehliadači.**
   - Odstráni sa všetko, čo odchádza (6.1), okrem pevných workflowov.
   - Memory a Retrieve prejdú do Wiki a Comms do Tímu.
   - Terminály prežijú reštart (6.3) a Vexor sa opraví (6.8).
2. **Natívne okno (6.2):** všetky projekty, lišta, upozornenia, servery spúšťané appkou,
   aktualizácia s reštartom serverov, logo a overené diktovanie.
   - Režim povolení v ponuke „+“ a na záložke s prepínaním (6.15).
   - Upozornenia na StopFailure a minutý limit a kontrola prostredia pre Remote Control
     (6.16, body 4 a 11).
3. **Dynamický flow (6.4):**
   - záznam flow, katalóg krokov a voľba krokov Vedením,
   - sledovanie Superpowers a Prehľad s kartou plánu a schválením,
   - stránka Wiki po skončení flow,
   - nahradenie pevných workflowov, ich skillov, agentov a stráží,
   - otázky od Clauda v okne s odpoveďou kliknutím (6.14),
   - schválenie plánu žiadosťou o povolenie pri spustení Realizácie (6.6),
   - pokyn pre flow pri každom štarte, obnovení a kompaktovaní relácie, pokojné texty
     a prepísanie starých pravidiel workflowov pri refreshi (6.16, body 1, 12 a 15).
   - Realizáciu v tejto etape ešte robí Vedenie samo cez SDD, ako dnes so Superpowers.
4. **Roly a náročnosť (6.5, 6.6):**
   - tabuľka v Tíme, agenti rolí a Koordinátor spúšťaný po schválení,
   - kontrola modelu a úrovne uvažovania a pravidlá 2 a 3,
   - záložka Agenti s rolami,
   - predvolený režim povolení podľa roly a tvrdé pravidlá v každom režime (6.15),
   - Koordinátor z definície agenta, správy medzi reláciami, worktree s `.worktreeinclude`,
     kontrolný zoznam s popostrčením, Kontrola bez štýlových nálezov, odseky pre nízku
     úroveň, hooky pravidiel s `onFailure: "block"`, Explore na Haiku, skutočný model
     a spotreba v Tíme (6.16, body 2 až 10, 13, 14, 16 a 17).
5. **Hlasový režim (6.13):**
   - prepínač pri termináloch s Claudom, počúvanie s rozpoznaním reči a ticha, prepis cez STT,
   - čítanie odpovedí cez nastaviteľný hlasový endpoint a nastavenie hlasu,
   - nástroj so stavom agentov a pokyn na krátke odpovede,
   - odpoveď hlasom na otázku od Clauda (6.14).
   - Potrebuje len natívne okno (etapa 2), takže môže ísť aj skôr. Odpoveď hlasom na
     otázku potrebuje 6.14 z etapy 3.

### 6.12 Ako overiť, že je hotovo

1. **Etapa 1:**
   - Odstránené funkcie nie sú v UI, API, zozname nástrojov MCP ani v schéme databázy
     a testy to overujú.
   - Testy toho, čo ostáva, prechádzajú.
   - V termináli beží `claude` alebo dlhý proces. Po reštarte servera beží ďalej
     a terminál sa znova pripojí aj s posledným výstupom.
   - Relácia `claude --remote-control` v termináli sa po reštarte servera dá ďalej
     ovládať z mobilu.
   - Desať minút úprav súborov nespustí reindex častejšie, než dovoľuje interval,
     a reindex beží s nízkou prioritou.
2. **Etapa 2:**
   - Okno ukáže pridané projekty so živým stavom a otvorenie projektu spustí jeho server.
   - V okne funguje terminál, hľadanie vo Wiki aj diktovanie od nahrávky po prepis.
   - Keď relácia čaká, zobrazí sa upozornenie.
   - Po ukončení appky servery aj relácie bežia ďalej.
   - Aktualizácia reštartuje servery bez ukončenia relácií.
   - Režim povolení zvolený v ponuke „+“ má relácia od štartu. Prepnutie zo záložky
     zmení režim relácie a záložka ukáže nový režim, ktorý potvrdí udalosť hooku.
   - Keď relácia skončí chybou StopFailure, príde upozornenie.
3. **Etapa 3:**
   - Žiadosť o zmenu v relácii Vedenia vytvorí flow s krokmi a dôvodmi viditeľnými
     v Prehľade.
   - Karta plánu ukáže úlohy so stupňami. Realizácia sa spustí až po povolení v žiadosti
     Claude Code a Stratus povolenie zaznamená.
   - Povolenie cez Remote Control sa zaznamená rovnako.
   - Otázka s možnosťami sa ukáže v okne a kliknutie na možnosť ju zodpovie. Relácia
     pokračuje s touto odpoveďou (6.14).
   - Po kompaktovaní relácie má Vedenie znova tabuľku rolí a pokyn pre flow.
   - Postup úloh zodpovedá záznamu SDD aj po jeho zmazaní.
   - Po skončení flow pribudne vo Wiki stránka o ňom.
   - Nikto nevolá `transition_phase`, `start_task` ani `complete_task`.
4. **Etapa 4:**
   - Schválenie otvorí záložku Koordinátora s nastaveným modelom a úrovňou uvažovania,
     čo potvrdí SessionStart a `effort.level`.
   - Každý agent roly beží s modelom a úrovňou podľa tabuľky pre svoju rolu a stupeň
     úlohy, čo ukáže záznam hooku.
   - Nesprávne spustenie sa zamietne s dôvodom, ktorý uvedie správne hodnoty.
   - Kontrola ani Diagnostika nezapíšu súbor.
   - `git push` vyvolá žiadosť Claude Code o povolenie a prejde len po povolení, aj
     v auto režime a v režime bez povolení (6.15).
   - Keď hook pravidla zlyhá, akcia sa zablokuje.
   - Relácia spustená s iným modelom, než je v tabuľke, je v Tíme označená.
5. **Etapa 5:**
   - Po zapnutí hlasového režimu príde povedaná veta relácii (Vedeniu alebo Koordinátorovi)
     a jej prepis je v okne.
   - Odpoveď zaznie bez kódu a výpisov. Kým znie, mikrofón nič nezachytí.
   - Veta povedaná počas práce relácie dostane prečítanú odpoveď a priebežné hlásenia
     nezaznejú.
   - Na otázku, čo robia agenti, relácia odpovie zo stavu, ktorý Stratus zbiera, kým
     agenti bežia na pozadí.
   - Kým je otvorená otázka od Clauda, povedaná veta ju zodpovie a okno ukáže zvolenú
     možnosť. Kým je otvorená žiadosť o povolenie, veta sa podrží a povoliť sa dá len
     v termináli alebo cez Remote Control.
   - Prepis aj hlas fungujú s lokálnym endpointom s rozhraním OpenAI.
   - Vypnutý hlasový režim mikrofón uvoľní.

### 6.13 Hlasový režim **[doplnené po schválení]**

Používateľ sa chce s Claudom rozprávať hlasom kedykoľvek, aj keď agenti bežia na pozadí:
pýtať sa, čo robia, a usmerňovať ich. Mozgom ostáva Claude **[používateľ]**. Prepis aj
hlas majú ísť na jeho lokálne modely s rozhraním OpenAI a ostatné otázky nechal na môj
návrh **[používateľ]**.

Spôsoby:
1. **V okne appky**, vybraté **[používateľ]**. Okno počúva mikrofón, prepis robí STT
   a odpoveď prečíta hlasový model. Funguje ako hlasový režim v Codexe a stavia na tom,
   čo už beží. Okno musí byť otvorené.
2. **V appke mimo okna:** mikrofón a reproduktor obsluhuje Go časť appky cez PipeWire.
   Ide aj so zatvoreným oknom, ale je to viac práce a ozvenu rieši len stlmením
   mikrofónu. Je to záloha, ak počúvanie vo WebKitGTK nebude fungovať (8).
3. **Diktovanie Claude Code `/voice` a čítanie odpovedí:** najmenej práce, ale nie je
   to rozhovor bez rúk a prepis nerobí endpoint používateľa.

Vypadol hlasový model, ktorý sa rozpráva sám a Clauda volá ako nástroj, lebo mozgom
by nebol Claude.

Ako to funguje:
- **S kým:** s reláciou Claude v ktoromkoľvek termináli Stratusu, teda s Vedením aj
  s Koordinátorom. Prepínač „Hlasový režim“ je pri každom takom termináli a zapnutý je
  naraz len na jednom **[používateľ, podľa návrhu]**.
- **Zapnutie:** kým je hlasový režim zapnutý, okno počúva stále. Vypnutý režim mikrofón
  uvoľní **[používateľ]**.
- **Vstup:** okno rozpozná, kedy používateľ hovorí a kedy je ticho. Každú vetu prepíše
  STT a odošle ju do relácie ako správu používateľa, rovnako ako dnešné tlačidlo STT,
  len aj s odoslaním. Prepis každej odoslanej vety sa ukáže v okne. Stratus sám do
  terminálu ďalej nepíše **[návrh]**.
- **Otvorená otázka:** kým relácia čaká na odpoveď na otázku od Clauda, povedaná veta
  je odpoveďou na ňu. Okno ukáže, ktorú možnosť veta zvolila, a ak žiadnu, pošle ju ako
  vlastnú odpoveď. Odpoveď ide cez hook, nie do terminálu (6.14) **[návrh]**.
- **Otvorená žiadosť o povolenie:** kým relácia čaká na povolenie, povedaná veta sa
  nepošle, lebo jej Enter by vybral zvýraznenú možnosť. Podrží sa v okne, kým žiadosť
  nezmizne alebo kým ju používateľ nezahodí **[návrh]**.
- **Čo zaznie** **[používateľ, podľa návrhu]**:
  - odpovede na vety povedané hlasom,
  - otázky od Clauda aj s možnosťami (6.14),
  - žiadosti o povolenie; povoliť sa dá len v termináli alebo cez Remote Control, lebo
    zle počuté slovo nesmie nič schváliť ani pushnúť,
  - keď relácia čaká na používateľa (tá istá udalosť ako upozornenie z etapy 2) a keď
    skončí flow (od etapy 3). Tieto krátke vety skladá Stratus sám, nie model.
  - Priebežné hlásenia medzi krokmi nezaznejú.
- **Odkiaľ text:** Stratus číta odpovede zo záznamu relácie (transcript), nie z hooku
  Stop. Veta povedaná počas práce totiž dostane odpoveď uprostred ťahu a po správe od
  agenta prichádzajú krátke ťahy s hláseniami. Stratus si pamätá vety, ktoré poslal
  hlasom, a prečíta text, ktorý relácia napíše po nich až do ďalšej správy používateľa.
  Vynechá kód, tabuľky a výpisy. Kým okno číta, mikrofón je stlmený **[návrh]**.
- **Krátke odpovede:** ku každej vete poslanej hlasom pridá hook UserPromptSubmit pokyn
  odpovedať krátko a tak, aby sa to dalo počúvať **[návrh]**.
- **„Čo robia agenti?“:** relácia dostane nástroj MCP so stavom svojich agentov (rola,
  úloha, posledný krok, čas). Stratus tieto údaje už zbiera pre záložku Agenti
  **[návrh]**.
- **Usmernenie:** relácia pošle pokyn bežiacemu agentovi správou (SendMessage podľa jeho
  ID alebo mena) alebo agenta zastaví a zadá úlohu nanovo **[návrh]** (6.16).
- **Endpointy:** prepis aj hlas idú na ľubovoľný endpoint s rozhraním OpenAI
  (`/v1/audio/transcriptions` a `/v1/audio/speech`), napríklad na lokálne modely
  používateľa **[používateľ]**. V Nastaveniach je adresa, model, hlas a voliteľný kľúč.
  Predvolene ide o lokálny kontajner speaches, ktorý už beží pre STT, a Stratus ho
  spúšťa, len keď endpoint ukazuje naň. Endpoint volá server a kľúč sa do okna
  nedostane **[návrh]**.
- **Poradie:** hlasový režim potrebuje len natívne okno (etapa 2). Je očíslovaný ako
  etapa 5, ale môže ísť aj skôr **[návrh]**.

### 6.14 Otázky od Clauda **[doplnené po schválení]**

Keď sa Claude počas práce pýta, otázka musí byť v appke **[používateľ]**. Ako to funguje
**[návrh]**:
- **Kedy:** relácia zavolá nástroj AskUserQuestion. Ten nesie jednu až štyri otázky,
  každú s možnosťami, niektoré s výberom viacerých.
- **Kde sa ukáže:** v sekcii „Čaká na teba“ a pri termináli relácie, so všetkými otázkami
  a možnosťami. Príde aj upozornenie ako pri každom čakaní (6.2).
- **Ako sa odpovedá:** kliknutím na možnosť alebo vlastnou odpoveďou v okne, v termináli
  alebo cez Remote Control.
- **Odpoveď z okna:** kým je okno appky otvorené, hook PreToolUse pri AskUserQuestion
  otázku podrží a čaká na odpoveď z okna. Vráti ju v `updatedInput` a relácia pokračuje,
  ako keby odpovedala v termináli. Stratus do terminálu nepíše a sám nikdy neodpovie.
- **Kým hook čaká,** otázka ešte nie je v termináli ani cez Remote Control. Hook ju preto
  pustí ďalej, keď je okno zatvorené, keď používateľ na karte zvolí „Odpovedať
  v termináli“ alebo keď v okne nikto neodpovie do nastaviteľného času, predvolene
  60 sekúnd. V hlasovom režime čaká dlhšie. Potom sa odpovedá v termináli alebo cez
  Remote Control a karta ponúkne „Otvoriť terminál“.
- **Ak Claude Code nedovolí hooku odpoveď dodať,** okno otázku len ukáže s možnosťami
  a tlačidlom „Otvoriť terminál“. Overí to prvý krok etapy 3.
- **Hlasový režim:** okno otázku aj možnosti prečíta. Povedaná veta je odpoveďou: okno
  ukáže, ktorú možnosť zvolila, a ak žiadnu, pošle ju ako vlastnú odpoveď (6.13).
- **Otázka nič neschvaľuje.** Spustenie Realizácie, push, zlúčenie a nasadenie sa
  schvaľujú žiadosťou Claude Code o povolenie, ktorú okno len ukáže (6.6). Model by totiž
  mohol odpovede do AskUserQuestion vyplniť sám (8).

### 6.15 Režimy povolení **[doplnené po schválení]**

Režimy povolení Claude Code sa musia dať prepínať, aj auto a režim bez povolení
(`--dangerously-skip-permissions`) **[používateľ]**. Ako to funguje **[návrh]**:
- **Režimy:** predvolený, prijímať úpravy, plán, auto a bez povolení.
- **Pri štarte:** počiatočný režim sa volí v ponuke „+“ (6.3). Tím nastaví predvolený
  režim pre každú rolu (6.5). Každá relácia, ktorú appka spustí, dostane
  `--allow-dangerously-skip-permissions`, aby sa dal režim bez povolení zapnúť aj neskôr.
- **Na záložke:** záložka terminálu ukáže aktuálny režim podľa `permission_mode`
  z udalostí hookov. Režim bez povolení je červený.
- **Prepnutie počas práce:** ponuka režimu na záložke pošle do terminálu klávesu na zmenu
  režimu (Shift+Tab). Urobí to len na kliknutie používateľa a len keď nie je otvorená
  otázka ani žiadosť o povolenie. Nový režim potvrdí ďalšia udalosť hooku a ak nesedí,
  ponuka to ukáže. Používateľ môže stlačiť Shift+Tab aj priamo v termináli. Prepnúť sa dá
  aj cez Remote Control, ak to podporuje.
- **Klávesa nie je zápis Stratusu.** Stratus do terminálu sám od seba nepíše. Pošle len
  klávesu, ktorú používateľ práve zvolil, rovnako ako diktovanie pošle len to, čo
  používateľ povedal.
- **Tvrdé pravidlá platia v každom režime** vrátane režimu bez povolení: Kontrola
  nezapisuje a push, zlúčenie a nasadenie potrebujú súhlas používateľa. Ak režim bez
  povolení žiadosť o povolenie preskočí, hook akciu zablokuje, kým ju používateľ
  nepovolí na karte v okne. Z mobilu sa vtedy povoliť nedá, akcia počká na okno.
  Overí to staviteľ (7).

### 6.16 Najlepšie postupy Claude Code a modelov **[doplnené po schválení]**

Používateľ chce, aby návrh obsahoval najlepšie postupy Claude Code a modelov
**[používateľ]**. Prieskum z 2026-12-16 čerpal len z oficiálnych stránok Claude Code
a platformy Claude. Návrh už spĺňa: Koordinátor na Opuse s pracovníkmi na Sonnete,
Kontrola na Opuse, Návrh a plán na Fable, plán sa realizuje v čerstvej relácii, autor
a kontrolór sú oddelení, push stráži pevný hook, model a úroveň sa odovzdávajú pri
každom volaní a schvaľovať sa dá aj cez Remote Control.

Doplnené postupy **[návrh]**:
1. **Pravidlá prežijú kompaktovanie.** Text z hookov sa pri kompaktovaní len zhrnie,
   systémový prompt a pravidlá bez `paths:` sa načítajú znova. Tabuľku rolí preto vkladá
   SessionStart pri `startup`, `resume`, `clear` aj `compact` a Koordinátor dostane
   pravidlá ako systémový prompt (bod 3). Mení 6.4 a 6.5. Zdroj:
   https://code.claude.com/docs/en/context-window,
   https://code.claude.com/docs/en/permission-modes
2. **Tvrdé pravidlá sa pri chybe hooku zatvoria.** Hooky pravidiel 2 a 3 a hook modelu
   agenta majú `onFailure: "block"` a pri chybe vstupu zamietnu, na rozdiel od ostatných
   hookov Stratusu. Mení 3 a 6.6. Zdroj: https://code.claude.com/docs/en/best-practices
3. **Koordinátor z definície agenta.** `claude --agent koordinator --name <flow>
   --remote-control` a v definícii `tools: Agent(<agenti rolí>, Explore)`, takže iného
   agenta odmietne sám Claude Code. Prostredie dostane `CLAUDE_CODE_DISABLE_WORKFLOWS=1`,
   aby dynamické workflowy neobišli hook nástroja Agent. Mení 6.4 a 6.5. Zdroj:
   https://code.claude.com/docs/en/sub-agents, https://code.claude.com/docs/en/hooks,
   https://code.claude.com/docs/en/workflows
4. **Práca bez dozoru.** Opus 5.5 niekedy skončí správou skôr, než je práca hotová.
   Koordinátor dostane kontrolný zoznam, menší model overí, či je hotovo, a Stratus ho
   potom najviac dva- až trikrát popostrčí (hook Stop alebo `/goal`). Koniec Realizácie
   určí záznam SDD a záverečná kontrola, nie udalosť Stop. StopFailure (`rate_limit`,
   `billing_error`, `authentication_failed`, `server_error`) a minutý limit pošlú
   upozornenie. Mení 6.2 a 6.4. Zdroj:
   https://platform.claude.com/docs/en/build-with-claude/prompt-engineering/prompting-claude-opus-5-5,
   https://code.claude.com/docs/en/goal, https://code.claude.com/docs/en/hooks
5. **Správy medzi reláciami.** Claude Code ich vie od verzie 2.1.224 a sú zapnuté
   predvolene. Nečinná relácia správu dostane ako nový ťah a SendMessage obnoví agenta
   podľa ID alebo mena. Koordinátor tak pošle výsledok Vedeniu a relácia tak pošle pokyn
   bežiacemu agentovi. Každá doručená správa sa započíta do spotreby. Mení 6.4 (krok 5)
   a 6.13. Zdroj: https://code.claude.com/docs/en/cross-session-messaging
6. **Kontrola hľadá len chyby, ktoré menia správnosť.** Kontrolór, ktorý má nájsť
   problémy, nájde vždy niečo. Kontrola preto porovná úlohu s plánom a návrhom, „bez
   nálezov“ je platný výsledok a opravu spustí len nález must_fix. Mení 6.5. Zdroj:
   https://code.claude.com/docs/en/best-practices
7. **Nízka úroveň uvažovania.** Sonnet 5.5 pri low môže vynechať overenie zmeny a pri
   low a medium skôr zastaví a pýta sa. Fable 5.2 pri low a medium končí skôr. Definície
   Implementácie a Návrhu a plánu preto dostanú odseky z príručiek: pokračovať, kým nie
   je všetko hotové, a zmenu overiť skutočnou kontrolou. Mení 6.5. Zdroj:
   https://platform.claude.com/docs/en/build-with-claude/prompt-engineering/prompting-claude-sonnet-5-5,
   https://platform.claude.com/docs/en/build-with-claude/prompt-engineering/prompting-claude-fable-5-2
8. **Worktree so všetkým, čo treba.** Do worktree flowu sa skopírujú súbory zo
   `.worktreeinclude` a pred štartom Koordinátora prebehne inštalácia závislostí. Bez nich
   Sonnet testy preskakuje. Mení 6.4 a 7. Zdroj: https://code.claude.com/docs/en/worktrees
9. **Tiché prepísanie modelu a úrovne.** `CLAUDE_CODE_SUBAGENT_MODEL_FORCE=1`,
   `CLAUDE_CODE_EFFORT_LEVEL` a `ANTHROPIC_DEFAULT_*_MODEL` prepíšu nastavenie a `/status`
   to neukáže. Tím ich skontroluje, označí relácie, ktorých model alebo úroveň zo
   SessionStart nesedí s tabuľkou, a zapíše PostModelSwitch. Hook vidí len požadovaný
   model, preto skutočný model v 6.5 potrebuje iný zdroj. `~/.claude/settings.json`
   používateľa nastavuje model opus a úroveň xhigh pre Opus 5.5 aj Fable 5.2, takže
   relácia spustená mimo appky beží na Opuse s xhigh, hoci sa počíta ako Vedenie.
   Mení 6.5 a 6.7. Zdroj: https://code.claude.com/docs/en/model-config,
   https://code.claude.com/docs/en/sub-agents
10. **Spotreba.** Tokeny podľa flowu, roly, stupňa a modelu zo spotreby v PostToolUse
    nástroja Agent. Tím ukáže aj, či sa Fable účtuje z kreditov, a stav fast mode.
    Koordinátor štartuje s vypnutým fast mode, lebo fast mode pretrváva medzi reláciami
    a nie je určený na dlhú prácu bez dozoru. Mení 6.5 a 6.7. Zdroj:
    https://code.claude.com/docs/en/costs, https://code.claude.com/docs/en/fast-mode
11. **Remote Control potrebuje prihlásenie cez claude.ai.** Nefunguje s API kľúčom,
    s bránou `ANTHROPIC_BASE_URL` ani s `CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC`.
    Relácie s `--remote-control` tieto premenné ani lokálne endpointy nedostanú a kontrola
    pred štartom na ne upozorní. Mení 6.3. Zdroj:
    https://code.claude.com/docs/en/remote-control
12. **Pokojné texty.** Fable 5.2 berie „nikdy“ doslovne a dôraz vedie k prehnanému
    uplatňovaniu pravidla. Tabuľka rolí a všetko, čo Stratus vkladá, bude písané pokojne,
    bez MUSÍŠ a NIKDY. Tvrdé hranice ostanú v hookoch. Mení 6.5. Zdroj:
    https://code.claude.com/docs/en/best-practices,
    https://platform.claude.com/docs/en/build-with-claude/prompt-engineering/prompting-claude-fable-5-2
13. **Málo vynucovaných pravidiel.** Hook je len na tvrdé hranice. Pravidlo „Návrh a plán
    len do `docs/`“ (184 blokov v časti 1) ostane hookom, len ak naozaj nemá výnimky,
    inak prejde do inštrukcie. Tím ukáže, koľko blokov má ktoré pravidlo. Mení 6.5.
    Zdroj: https://code.claude.com/docs/en/best-practices
14. **Explore na Haiku.** Agent projektu s menom Explore a `model: haiku` nahradí
    predvoleného, ktorý by bežal na modeli rodiča **[používateľ, podľa návrhu]**.
    Mení 6.5. Zdroj: https://code.claude.com/docs/en/sub-agents,
    https://code.claude.com/docs/en/best-practices
15. **Refresh prepíše staré pravidlá workflowov:** `rules/workflow-governance.md`,
    inštrukcie MCP servera stratus a riadok SessionStart „Register a workflow before
    delegating“. Pravidlá bez `paths:` sa načítajú v každej relácii, takže inak by každá
    relácia odporovala tomu, že `transition_phase` nikto nevolá. Mení 6.10 a 6.12.
    Zdroj: https://code.claude.com/docs/en/memory
16. **TaskCreated a TaskCompleted** chodia pri každom agentovi, ktorý zmení úlohu cez
    TaskUpdate, nielen v tímoch. Ak ich SDD používa, sú zdrojom priebehu v relácii
    Koordinátora. Dnešné obsluhy pre tímy v etape 1 aj tak odídu. Mení 6.1 a 6.4.
    Zdroj: https://code.claude.com/docs/en/hooks
17. **Úroveň uvažovania vždy výslovne.** Dokumentácia sa v predvolených hodnotách
    rozchádza: Claude Code uvádza medium pre všetky štyri modely, stránka API uvádza high
    pre Fable 5.2 a Sonnet 5.5. Mení 6.5. Zdroj:
    https://platform.claude.com/docs/en/build-with-claude/effort

**Modely** **[používateľ, podľa návrhu]**. Podľa dokumentácie sa Fable najviac oplatí pri
hľadaní príčin chýb (https://code.claude.com/docs/en/model-config). Opus ako koordinátor
so Sonnetom ako pracovníkom dosiahol takmer rovnaký výsledok o tretinu lacnejšie
(https://platform.claude.com/docs/en/about-claude/models/optimizing-for-cost-and-intelligence)
a väčšina práce má začínať na Opuse
(https://platform.claude.com/docs/en/about-claude/models/choosing-a-model). Fable je
určený na úlohy väčšie ako jedno sedenie a môže sa účtovať z kreditov. Diagnostika preto
na stupni náročná beží na Fable, ostatné modely ostávajú podľa zadania používateľa a Tím
ukáže spotrebu (5, 6.5).

## 7. Čo je na staviteľovi

- Ako sa dashboard vloží do okna Wails (iframe alebo navigácia webview) a ako panel
  projektov získa stav serverov tak, aby prešiel kontrolou Origin z v0.25.1. Jedna
  možnosť je, že stav serverov zisťuje Go časť appky.
- Protokol a umiestnenie socketov procesu terminálu a obsluha zmeny veľkosti okna.
- Schéma tabuliek flow, čítanie súborov Superpowers, názvy a tvar nástrojov MCP
  pre flow a presný tvar riadku s úlohou alebo stupňom.
- Ako relácie vo worktree nájdu server projektu (premenná prostredia, `.stratus.json`
  hlavného worktree alebo oboje). Patria sem aj relácie, ktoré
  `claude remote-control --spawn=worktree` spúšťa vo vlastných worktree.
- Kde vzniká worktree flow. Dnes sú worktree swarmu v `.stratus/worktrees/`. Čo do neho
  patrí, rieši `.worktreeinclude` a inštalácia závislostí (6.16).
- Úprava statusline a HUD na flow.
- Ktoré hooky a nástroje MCP po etapách 3 a 4 zaniknú. Princíp: odíde všetko, čo
  slúžilo len pevným fázam, swarmu, spoločným úlohám, Codexu ako vykonávateľovi
  a OpenCode.
- Balíčky (deb alebo AppImage) a automatický štart po prihlásení.
- Ako merať a znížiť záťaž Vexora.
- Hlasový režim: ako okno rozpozná reč a ticho (knižnica alebo prah hlasitosti) a aké
  dlhé ticho ukončí vetu, ako Stratus pozná otvorenú otázku alebo povolenie v termináli
  (napríklad hooky PreToolUse pri AskUserQuestion a Notification), ako priradí text zo
  záznamu relácie k vete povedanej hlasom a ako z neho vynechá kód a výpisy. Pokyn
  bežiacemu agentovi ide cez SendMessage (6.16).
- **Overiť skúškou na začiatku príslušnej etapy** (6.14, 6.15, 6.16):
  - či hook vidí `effort` v `tool_input` nástroja Agent a či úroveň z `modelSettings`
    používateľa platí aj pre agentov,
  - či PreToolUse pri nástroji Agent beží aj pre agentov z dynamických workflowov,
  - či agenti na pozadí bežia ďalej, keď sa ťah Koordinátora v interaktívnej relácii skončí,
  - či model vie sám vyplniť odpovede do AskUserQuestion,
  - či hook PreToolUse vie dodať odpovede pre AskUserQuestion cez `updatedInput`,
  - ako pravidlo `ask` spolupracuje s `allow` z hooku (pre „Povoliť do konca flow“),
  - či sa žiadosť `ask` ukáže aj v režime bez povolení,
  - ako sa správa klávesa na zmenu režimu (Shift+Tab): poradie režimov, či medzi nimi je
    režim bez povolení a čo urobí pri otvorenej otázke,
  - kde sa zapisuje skutočný model agenta, lebo formát záznamu relácie nie je
    zdokumentovaný,
  - či SDD 7.0.2 používa TaskCreate a TaskUpdate,
  - či sa dá `/goal` nastaviť z úvodnej správy,
  - či `.worktreeinclude` platí aj pre `remote-control --spawn=worktree`,
  - či fast mode platí aj pre agentov.

## 8. Riziká a čo overiť najprv

- **Úroveň uvažovania pri spustení agenta** (na začiatku etapy 4): treba overiť, či ju hook
  vidí v `tool_input`, a ak nie, použiť generované definície agentov (6.5).
- **`claude --model … --effort … "pokyn"` v interaktívnom režime** (na začiatku etapy 4).
- **Skutočné diktovanie vo WebKitGTK** (na začiatku etapy 2).
- **Formát súborov Superpowers sa môže zmeniť.** Čítanie má byť tolerantné, s testami na
  skutočných súboroch zo 7.0.2 a so zreteľnou chybou na karte, keď súbor nesedí.
- **Koordinátor musí poslúchnuť pokyn používať agentov rolí** namiesto `general-purpose`
  zo Superpowers. V jeho relácii to vynúti hook (6.5).
- **Odpoveď v hooku** (na začiatku etapy 3): treba overiť, že hook PostToolUse pri
  AskUserQuestion dostane odpoveď používateľa, aj pri odpovedi cez Remote Control.
  Schválenia na nej už nezávisia (6.6).
- **Model vyplní odpovede do AskUserQuestion sám.** Ak to ide, otázka nie je dôkaz
  súhlasu. Preto sa akcie schvaľujú žiadosťou o povolenie a otázka nič neschvaľuje
  (6.6, 6.14).
- **Hook drží otázku pre okno.** Kým čaká na odpoveď z okna, otázka nie je v termináli
  ani cez Remote Control. Preto ju pustí ďalej, keď je okno zatvorené, keď o to
  používateľ požiada alebo po krátkom čase (6.14).
- **Prepínanie režimu klávesou.** Klávesa môže prísť v zlej chvíli a poradie režimov sa
  môže s verziou Claude Code zmeniť. Preto ide len na kliknutie, len bez otvorenej
  otázky alebo žiadosti a nový režim potvrdí udalosť hooku (6.15).
- **Režim bez povolení preskočí žiadosť o povolenie.** Push by potom prešiel bez súhlasu.
  Hook pravidla 3 preto v tomto režime akciu zablokuje, kým ju používateľ nepovolí
  v okne (6.15). Overiť skúškou na začiatku etapy 4.
- **Bežiaca práca pri prechode** (6.10).
- **Proces terminálu** sa po nasadení nedá aktualizovať bez ukončenia terminálu, preto
  musí byť jeho protokol od začiatku stabilný a verziovaný.
- **Súvislé počúvanie a prehrávanie vo WebKitGTK** (na začiatku etapy 5, nad overením
  diktovania z etapy 2). Ak nebude fungovať, hlasový režim prejde do Go časti appky
  (6.13, spôsob 2).
- **Zachytená cudzia veta:** okno môže Koordinátorovi poslať aj vetu, ktorá nebola
  preňho. Preto sa prepis ukazuje v okne a schvaľuje sa len výberom.
- **Slovenský hlas:** lokálny hlas nemusí znieť dobre, preto je endpoint voliteľný.
