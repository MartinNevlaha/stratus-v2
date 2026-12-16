# Stratus ako natívna appka: upratanie, okno pre všetky projekty a dynamický flow

Dátum: 2026-12-16. Stav: používateľ návrh schválil 2026-12-16. Plány sa píšu po etapách,
prvý je pre etapu 1. Po schválení pribudli Remote Control (5, 6.1, 6.3) a hlasový režim
(6.13, etapa 5). Pri hlasovom režime nechal používateľ otvorené otázky na môj návrh.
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
  prácu agentov, keď server nebeží.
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
- Plán aj push, zlúčenie a nasadenie sa schvaľujú odpoveďou v termináli. Agent sa opýta
  otázkou s možnosťami a Stratus odpoveď zapíše. Do terminálu Stratus nikdy nepíše.
  Appka ukáže otázku ako kartu a pošle upozornenie.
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
| Hooky `teammate_idle`, `task_completed` | odíde | slúžia tímom agentov Claude Code, ktoré nový návrh nepoužíva |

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
  - Realizácia skončila alebo zlyhala.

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
- Záložka terminálu ukáže rolu (Vedenie, Koordinátor) a názov relácie Claude.
- Tlačidlo `+` ponúkne „Vedenie“, ktoré spustí `claude` s modelom a úrovňou uvažovania
  Vedenia, alebo obyčajný „Terminál“.
- Relácie, ktoré Stratus spúšťa (Vedenie cez `+`, Koordinátor po schválení), majú zapnuté
  Remote Control (`--remote-control` s názvom roly a projektu), aby sa dali sledovať
  a ovládať aj z mobilu **[návrh]**.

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
| Plán | writing-plans | Návrh a plán | plán s úlohami a náročnosťou v `docs/superpowers/plans/` | používateľ schváli plán **odpoveďou v termináli**, potom Stratus spustí Realizáciu |
| Realizácia | subagent-driven-development, v ňom test-driven-development a kontroly | Koordinátor, ktorý spúšťa Implementáciu a Kontrolu | commity vo vetve, záznam úloh | — |
| Zlúčenie | finishing-a-development-branch (spúšťa ho SDD na konci) | Koordinátor | zlúčenie, PR, ponechanie alebo zahodenie vetvy | používateľ povolí push alebo zlúčenie odpoveďou v termináli (pravidlo 3) |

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
   s vetvou pre flow.
2. V novej záložke terminálu v tomto worktree spustí Koordinátora:
   `claude --model <model Koordinátora> --effort <úroveň> "<pokyn: zrealizuj plán X
   skillom subagent-driven-development, flow Y>"`.
3. Terminál dostane premenné prostredia s ID flow a portom servera, aby hooky trafili
   správny server, aj keď v worktree chýba `.stratus.json`.
4. Koordinátor beží v termináli, kde ho používateľ vidí a môže mu písať.
5. Keď Realizácia skončí, Stratus pošle Vedeniu správu s výsledkom. Doručí ju hook
   `inbox` pri jeho ďalšom kroku.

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
| Diagnostika | agent | Opus | podľa náročnosti |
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
- Predvolený model je model roly na všetkých stupňoch. Predvolená úroveň uvažovania je
  low pre jednoduchú, medium pre bežnú a high pre náročnú.
- Vedenie a Koordinátor majú po jednom nastavení, lebo sa spúšťajú skôr, ako je
  náročnosť známa. V relácii ich používateľ vie zmeniť cez `/model` a `/effort`.
- Tabuľka je spoločná pre všetky projekty. Projekt ju môže prepísať, ako dnes funguje
  profil Tímu v `.stratus.json`.
- Ponuka modelov a úrovní uvažovania ide z dnešnej kontroly `GET /api/teams/preflight`,
  len bez Codexu a OpenCode.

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
  a Návrh a plán len do `docs/`.
- Do relácií Vedenia a Koordinátora vloží pri štarte tabuľku rolí a pokyn uviesť pri
  každom spustení agenta úlohu alebo stupeň v jednom strojovo čitateľnom riadku.
- Hook PreToolUse na nástroji Agent overí rolu, stupeň úlohy, model aj úroveň
  uvažovania. Ak nesedia, spustenie zamietne s dôvodom, ktorý povie správne hodnoty,
  napríklad „Implementácia, úloha 6 je náročná: model sonnet, úroveň high“.
- Ak sa ukáže, že hook úroveň uvažovania z volania nevidí, Stratus vygeneruje pre
  každú rolu a stupeň vlastnú definíciu agenta s poliami `model` a `effort`, ktoré
  dokumentácia zaručuje. Hook potom kontroluje len typ agenta.
- Záložka Agenti ukáže pri každom agentovi skutočný model a úroveň uvažovania.

**Ktoré relácie a ktorí agenti** **[návrh]**:
- Každá relácia Claude v projekte dostane pri štarte pokyn pre flow a tabuľku rolí
  a počíta sa ako Vedenie. Výnimkou sú relácie Koordinátora. Tie spúšťa Stratus
  a označí ich premennými prostredia v ich termináli.
- Superpowers 7.0.2 spúšťa všetkých svojich agentov ako `general-purpose`. Koordinátor
  preto dostane pokyn použiť namiesto nich agentov rolí. Pokyn používateľa má pred
  skillom prednosť.
- V relácii Koordinátora smú bežať len agenti rolí a vyhľadávací agent Explore. Iného
  agenta hook zamietne s dôvodom, ktorý povie, ktorého agenta roly použiť.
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

1. **Väčšia práca sa bez schválenia nespustí.** Keď je plán hotový, Vedenie sa
   používateľa opýta, či ho schvaľuje, otázkou s možnosťami Schváliť a Zamietnuť
   (nástroj AskUserQuestion). Stratus odpoveď zachytí hookom a zapíše schválenie.
   Koordinátora spustí až potom. Agent Implementácia sa dá spustiť len vo flow so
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
   Push v Codexe stráži jeho vlastné nastavenie schvaľovania. Hook zamietne:
   - `git push`,
   - zlúčenie do hlavnej vetvy,
   - zlúčenie PR,
   - príkazy na nasadenie, ktoré si používateľ pre projekt zapíše (predvolene žiadne).

   Dôvod zamietnutia povie agentovi, aby sa používateľa opýtal otázkou s možnosťami
   Povoliť tento príkaz, Povoliť do konca flow a Zamietnuť. Stratus odpoveď zachytí
   a povolí práve tento príkaz, alebo rovnaké príkazy do konca flow. Mimo flow platí
   povolenie len pre jeden príkaz.

**Kde sa schvaľuje** **[používateľ]**: všetky schválenia prebiehajú v termináli, kde
agent čaká, a agent na odpoveď čaká bez časového limitu. Stratus do terminálu nikdy
nepíše. Appka ukáže tú istú otázku ako kartu v sekcii „Čaká na teba“ a pošle
upozornenie, ktoré otvorí správny terminál.

### 6.7 Záložky

**Prehľad:**
- karty bežiacich flowov s krokmi, aktuálnym krokom, úlohami a históriou zmien s dôvodmi,
- karta plánu so stupňami, ktoré sa dajú pred schválením upraviť (schvaľuje sa v termináli),
- sekcia „Čaká na teba“,
- história hotových flowov a starých workflowov len na čítanie.

Karta otázky ukáže otázku aj možnosti a tlačidlo „Otvoriť terminál“. Odpovedá sa
v termináli **[používateľ]**. Odpovedať sa dá aj cez Remote Control na claude.ai/code
alebo v aplikácii Claude a Stratus odpoveď zaznamená rovnako. Relácia spustená z mobilu
nemá v Stratuse terminál, preto jej karta tlačidlo „Otvoriť terminál“ nemá **[návrh]**.

```
┌ Flow: Oprava exportu ───────────────────────────── Realizácia · úlohy 5/7 ┐
│ Ujasnenie ✓ → Plán ✓ schválený 10:02 → Realizácia ▶ → Zlúčenie            │
│ Úloha 6 · náročná · Implementácia · sonnet/high · beží 4 min              │
│ 10:31 pridaný krok Príčina: „test exportu padá aj na main, treba príčinu“ │
└───────────────────────────────────────────────────────────────────────────┘
┌ Čaká na teba ─────────────────────────────────────────────────────────────┐
│ Koordinátor: „Push vetvy fix/export do origin?“   [Otvoriť terminál]      │
│ Vedenie: otázka s 3 možnosťami                    [Otvoriť terminál]      │
└───────────────────────────────────────────────────────────────────────────┘
```

**Agenti:** živý zoznam relácií a agentov. Pri každom je rola, stupeň, model, úroveň
uvažovania, úloha, posledný krok, ktorý sa priebežne mení, a čas. Pod tým sú hotoví
agenti s výsledkom. Vzhľad ostáva dnešný.

**Tím:**
- tabuľka rolí a stupňov (6.5),
- Správy: správy medzi reláciami vrátane Codexu, zoznam relácií online a možnosť
  napísať správu.

```
Rola            jednoduchá        bežná             náročná
Návrh a plán    fable · low       fable · medium    fable · high
Diagnostika     opus · low        opus · medium     opus · high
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

### 6.11 Etapy

Každá etapa sa vydá a nasadí samostatne a je sama osebe použiteľná. Poradie najprv
rieši dôvod, pre ktorý používateľ appku chce, teda zbytočnosti.

1. **Upratanie a stabilita, v dnešnom Stratuse v prehliadači.**
   - Odstráni sa všetko, čo odchádza (6.1), okrem pevných workflowov.
   - Memory a Retrieve prejdú do Wiki a Comms do Tímu.
   - Terminály prežijú reštart (6.3) a Vexor sa opraví (6.8).
2. **Natívne okno (6.2):** všetky projekty, lišta, upozornenia, servery spúšťané appkou,
   aktualizácia s reštartom serverov, logo a overené diktovanie.
3. **Dynamický flow (6.4):**
   - záznam flow, katalóg krokov a voľba krokov Vedením,
   - sledovanie Superpowers a Prehľad s kartou plánu a schválením,
   - stránka Wiki po skončení flow,
   - nahradenie pevných workflowov, ich skillov, agentov a stráží.
   - Realizáciu v tejto etape ešte robí Vedenie samo cez SDD, ako dnes so Superpowers.
4. **Roly a náročnosť (6.5, 6.6):**
   - tabuľka v Tíme, agenti rolí a Koordinátor spúšťaný po schválení,
   - kontrola modelu a úrovne uvažovania a pravidlá 2 a 3,
   - záložka Agenti s rolami.
5. **Hlasový režim (6.13):**
   - prepínač pri termináloch s Claudom, počúvanie s rozpoznaním reči a ticha, prepis cez STT,
   - čítanie odpovedí cez nastaviteľný hlasový endpoint a nastavenie hlasu,
   - nástroj so stavom agentov a pokyn na krátke odpovede.
   - Potrebuje len natívne okno (etapa 2), takže môže ísť aj skôr.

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
3. **Etapa 3:**
   - Žiadosť o zmenu v relácii Vedenia vytvorí flow s krokmi a dôvodmi viditeľnými
     v Prehľade.
   - Karta plánu ukáže úlohy so stupňami a Stratus zaznamená odpoveď Schváliť v termináli.
   - Odpoveď Schváliť poslaná cez Remote Control sa zaznamená rovnako.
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
   - `git push` sa zamietne a po odpovedi Povoliť tento príkaz prejde raz.
5. **Etapa 5:**
   - Po zapnutí hlasového režimu príde povedaná veta relácii (Vedeniu alebo Koordinátorovi)
     a jej prepis je v okne.
   - Odpoveď zaznie bez kódu a výpisov. Kým znie, mikrofón nič nezachytí.
   - Veta povedaná počas práce relácie dostane prečítanú odpoveď a priebežné hlásenia
     nezaznejú.
   - Na otázku, čo robia agenti, relácia odpovie zo stavu, ktorý Stratus zbiera, kým
     agenti bežia na pozadí.
   - Kým je v termináli otvorená otázka, povedaná veta sa nepošle a schváliť sa dá len
     výberom.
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
- **Otvorená otázka v termináli:** kým relácia čaká na odpoveď na otázku alebo na
  povolenie, povedaná veta sa nepošle, lebo jej Enter by vybral zvýraznenú možnosť.
  Podrží sa v okne, kým otázka nezmizne alebo kým ju používateľ nezahodí **[návrh]**.
- **Čo zaznie** **[používateľ, podľa návrhu]**:
  - odpovede na vety povedané hlasom,
  - schvaľovacie otázky; schváliť sa dá len výberom v termináli alebo cez Remote Control,
    lebo zle počuté slovo nesmie nič schváliť ani pushnúť,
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
- **Usmernenie:** relácia pošle pokyn bežiacemu agentovi správou alebo agenta zastaví
  a zadá úlohu nanovo **[návrh]**.
- **Endpointy:** prepis aj hlas idú na ľubovoľný endpoint s rozhraním OpenAI
  (`/v1/audio/transcriptions` a `/v1/audio/speech`), napríklad na lokálne modely
  používateľa **[používateľ]**. V Nastaveniach je adresa, model, hlas a voliteľný kľúč.
  Predvolene ide o lokálny kontajner speaches, ktorý už beží pre STT, a Stratus ho
  spúšťa, len keď endpoint ukazuje naň. Endpoint volá server a kľúč sa do okna
  nedostane **[návrh]**.
- **Poradie:** hlasový režim potrebuje len natívne okno (etapa 2). Je očíslovaný ako
  etapa 5, ale môže ísť aj skôr **[návrh]**.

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
- Kde vzniká worktree flow. Dnes sú worktree swarmu v `.stratus/worktrees/`.
- Úprava statusline a HUD na flow.
- Ktoré hooky a nástroje MCP po etapách 3 a 4 zaniknú. Princíp: odíde všetko, čo
  slúžilo len pevným fázam, swarmu, spoločným úlohám, Codexu ako vykonávateľovi
  a OpenCode.
- Balíčky (deb alebo AppImage) a automatický štart po prihlásení.
- Ako merať a znížiť záťaž Vexora.
- Hlasový režim: ako okno rozpozná reč a ticho (knižnica alebo prah hlasitosti) a aké
  dlhé ticho ukončí vetu, ako Stratus pozná otvorenú otázku alebo povolenie v termináli
  (napríklad hooky PreToolUse pri AskUserQuestion a Notification), ako priradí text zo
  záznamu relácie k vete povedanej hlasom, ako z neho vynechá kód a výpisy a ako relácia
  odovzdá pokyn bežiacemu agentovi.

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
  AskUserQuestion dostane odpoveď používateľa a že ju model nemôže podvrhnúť. Overiť to
  aj pri odpovedi cez Remote Control.
- **Bežiaca práca pri prechode** (6.10).
- **Proces terminálu** sa po nasadení nedá aktualizovať bez ukončenia terminálu, preto
  musí byť jeho protokol od začiatku stabilný a verziovaný.
- **Súvislé počúvanie a prehrávanie vo WebKitGTK** (na začiatku etapy 5, nad overením
  diktovania z etapy 2). Ak nebude fungovať, hlasový režim prejde do Go časti appky
  (6.13, spôsob 2).
- **Zachytená cudzia veta:** okno môže Koordinátorovi poslať aj vetu, ktorá nebola
  preňho. Preto sa prepis ukazuje v okne a schvaľuje sa len výberom.
- **Slovenský hlas:** lokálny hlas nemusí znieť dobre, preto je endpoint voliteľný.
