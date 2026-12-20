# Stratus podľa návodov Claude Code — návrh

**Dátum:** 2026-12-20
**Rozsah:** všetkých 21 krokov návrhu „Stratus podľa návodov Claude Code“ (P1-1 až P1-5, P2-1 až P2-6, P3-1 až P3-7, R-1 až R-3). Používateľ ich schválil naraz. Oprava výšky terminálu (`487c561`) je hotová a do tohto návrhu nepatrí.
**Plán:** `docs/superpowers/plans/2026-12-20-stratus-podla-navodov-claude-code.md`

## Zámer

Stratus má robiť to, čo návody Claude Code odporúčajú, a prestať robiť to, čo označujú za zbytočné alebo drahé: menej textu vkladaného do každej relácie, jedno znenie pokynov, kratšie relácie Vedenia, viditeľná cena počas behu a pokyny, ktoré si neodporujú. K tomu funkcia, ktorú používateľ výslovne chce: súbor pustený myšou do terminálu v okne `stratus-app`.

Pri každom rozhodnutí je uvedené, čie je: **návrh** (schválený dokument), **Vedenie** (rozhodla riadiaca relácia pri zadaní) alebo **plán** (rozhodol tento návrh; používateľ ho má vidieť).

## Overené fakty

- **Drop v okne (overené 2026-12-20, WebKitGTK 6.0 / GTK 4.14, skutočné ťahanie z GTK aplikácie):** súbor príde s `dataTransfer.types = ["text/uri-list","text/html"]` a `dataTransfer.files.length === 0`, v obyčajnej stránke aj v cudzom iframe. `Terminal.svelte` reaguje len na `Files`. Wails v3.1.0 na GTK4 do toho nezasahuje (`EnableFileDrop` nie je nastavené).
- **Claude Code 2.1.353:** inštrukcie MCP servera sa orežú na 4 096 znakov; SessionStart má `source` (`startup|resume|clear|compact|fork`) a beží znova pri obnovení; Stop hook dostane najviac 8 pokračovaní po sebe a pri prerušení klávesom Esc nebeží; statusline dostáva `cost.total_cost_usd`, `context_window.total_input_tokens`, `context_window_size` a `transcript_path`, ale žiadny súčet tokenov za reláciu.
- `stratus mcp-serve` dedí `STRATUS_ROLE` relácie, takže inštrukcie MCP môžu byť podľa roly.
- `pruneRemovedAssets` pri `stratus refresh` zmaže nainštalovanú kópiu, ktorú už binárka nevydáva, len keď sa jej SHA-256 zhoduje s uloženým; zmenenú kópiu nechá a vypíše ju.

## Odpovede na štyri otvorené otázky

1. **Pripojí server novú reláciu po `/clear` k flowu?** Dnes nie. Nová relácia nie je v `Sessions` flowu, takže nedostane riadok bežiaceho flowu, `lead_session` ostane starý a skill `superpowers:subagent-driven-development` bez cesty k plánu založí nový flow bez schválenia (Implementáciu potom zablokuje `agent_guard`). Hooky SessionStart navyše bežia súbežne. **Riešenie (plán):** flow si pamätá záložku svojho Vedenia (`lead_terminal`). Keď v nej (záložka druhu Vedenie) začne nová relácia so `source` `clear`, `startup` alebo `fork`, server ju spraví Vedením flowu; `resume` a `compact` vlastníka nemenia. Hook `session_start` najprv ohlási reláciu serveru a až potom číta riadok flowu, v jednom procese, takže poradie je dané. Dôsledok, ktorý má používateľ vidieť: **`/clear` v záložke Vedenia bežiaceho flowu flow neopustí; flow patrí záložke.**
2. **Ako SendMessage rieši mená, ktoré sa opakujú v histórii?** Adresuje len živé relácie. Jedna živá relácia s menom stačí; pri viacerých Claude Code pridá krátky identifikátor. História nerozhoduje, takže meno jedinečné v čase adresu nerozbije. Meno sa však dnes skladá zo štítka záložky pri každom použití; s časom v mene ho treba **uložiť** pri vzniku terminálu a Koordinátorovi dať uložené.
3. **Čo spraví `stratus refresh` so skillmi, ktoré prestaneme vydávať?** Nezmenené kópie zmaže, zmenené nechá a vymenuje. Stačí teda zmazať vložené stromy; žiadny nový mechanizmus netreba.
4. **Kde ukázať auto memory a prahy nákladov?** Auto memory v dashboarde projektu (Wiki → Pamäť), teda v okne pri každom projekte. Prahy v Nastaveniach; upozornenia vydáva server spolu so zoznamom relácií a okno ich pošle ako notifikáciu cez existujúci `watch`.

## Rozhodnutia podľa krokov

### P1

- **P1-1 Súbory pustené do terminálu (Vedenie).** Keď ťahanie nesie `text/uri-list` bez `Files` a dashboard beží v okne, terminál ho prijme a pri pustení napíše do PTY dekódované miestne cesty z `file://`, obalené existujúcim `shellQuote`. Nič sa nenahráva. V bežnom prehliadači ostáva dnešné nahrávanie. `blockStrayFileDrops` zruší aj `text/uri-list` mimo terminálu, inak WebKit otvorí súbor namiesto dashboardu. Vkladanie obrázka zo schránky ostáva, ako je.
- **P1-2 Jedno znenie pokynov (návrh, tvar plán).** Statický text (ako začať flow, kroky a skilly, riadok `Stratus:`, agenti rolí, tabuľka) je len v inštrukciách MCP. Server MCP ich skladá pri `initialize` podľa `STRATUS_ROLE` a z **účinnej** tabuľky rolí zo servera; Koordinátor nedostane pokyny na začatie a schválenie flowu. Hook SessionStart vkladá len to, čo je stav: riadok bežiaceho flowu a riadok comms. Keď je server MCP v projekte vypnutý, hook pridá rolový blok sám, ale nie pri `resume` a `fork`, kde ho relácia už má. `roles.LeadNote` zaniká, lebo opakuje vetu z pokynov k flowu. Rozpočet stráži test: inštrukcie najviac 3 800 znakov (hranica 4 096).
- **P1-3 Pravidlá (návrh).** Vždy načítaný ostane jeden krátky súbor zásad bez časti „Enforcement“ a bez MUST/NEVER/ALWAYS. Chyby a názvy testov idú do súborov podľa jazyka s `paths:`. `review-verdict-format.md` a `tdd-requirements.md` zanikajú: formát verdiktu už je v `kontrola.md` a v skille `code-review`, postup TDD v `implementacia.md` a v Superpowers. Rozsah kontroly určuje len `kontrola.md`. Vždy načítané pravidlá: najviac 2 000 B (test).
- **P1-4 Meno Vedenia (Vedenie).** `<štítok> · <projekt> · <dd.mm. HH:MM>`, to isté pre `--name` aj `--remote-control`, uložené pri termináli.
- **P1-5 „Pokračovať vo flowe“ (návrh).** Flow si pamätá cestu k transkriptu svojho Vedenia. Keď súbor už neexistuje, návrat sa odmietne s kódom `no_transcript` a karta ponúkne „Nové Vedenie s plánom“. Pri `force` (relácia mohla bežať mimo Stratusu) sa pridá `--fork-session`, aby do jedného transkriptu nepísali dvaja. `--permission-mode` sa pri obnovení neposiela, aby platil uložený režim; výnimka je `bypassPermissions`, ktorý sa neobnovuje nikdy.

### P2

- **P2-1 Hygiena kontextu (návrh, tvar plán).** (a) Statusline hlási serveru kontext a cenu relácie; riadok relácie a záložka ukážu merač, ktorý pri 200 000 tokenoch zmení farbu. Funguje len tam, kde je zaregistrovaný statusline Stratusu. (b) Tlačidlo „Čistý kontext a pokračuj v pláne“ ide cez server: ten overí, že Vedenie nepracuje a na nič nečaká, napíše `/clear`, počká, kým sa nová relácia ohlási a prevezme flow, a až potom napíše pokračovací prompt. Keď sa relácia neohlási, prompt sa nepošle. Po skončení flowu tlačidlo spraví len `/clear`. (c) Keď Vedenie flowu nebeží a jeho posledný známy kontext mal aspoň 200 000 tokenov, karta to povie a popri „Pokračovať vo flowe“ ponúkne „Nové Vedenie s plánom“.
- **P2-2 Stop hook (návrh, tvar plán).** Pripomienku dostane aj Vedenie, ktoré realizuje schválený a nezastaraný plán a nemá živého Koordinátora. Platia tri pripomienky po sebe bez pokroku; počítadlo nuluje nová hotová úloha v ledgeri. Pripomienka sa nepošle, keď má relácia otvorenú otázku alebo žiadosť o povolenie, keď beží jej agent, keď sú pripomienky na karte vypnuté, a **keď relácia od poslednej pripomienky nezavolala žiadny nástroj** (používateľ, ktorý chce prestať, tak dostane najviac jednu odpoveď navyše). Voliteľný príkaz `verify` z `.stratus.json` spustí hook v adresári relácie, keď sú všetky úlohy hotové; pri neúspechu vráti koniec výstupu a nechá reláciu pokračovať, najviac trikrát po sebe.
- **P2-3 Strážca nákladov (návrh, tvar plán).** Prahy `session_usd`, `flow_usd` a `five_hour_percent` v Nastaveniach, 0 = vypnuté. Podiel 5-hodinového okna je za celý účet, lebo tak ho Claude Code hlási; notifikácia zaň príde raz, nie za každý projekt.
- **P2-4 Skilly (návrh, tvar plán).** Prestanú sa vydávať `skill-creator` a `frontend-design` (duplikáty oficiálnych) aj `system-reminder` (opisuje zaniknuté fázy; to isté dnes vynucuje `phase_guard`). `sync-stratus` a `react-native-best-practices` dostanú `disable-model-invocation: true`: spustí ich len používateľ a ich popisy nestoja kontext. `sync-stratus` odporučí `/doctor prompt-audit` a stratí odkazy na zaniknutých agentov.
- **P2-5 Skill `/release` (návrh).** Len v tomto repozitári, `disable-model-invocation: true`, s kontrolami pred vydaním. Bez názvov a portov iných projektov.
- **P2-6 CLAUDE.md repozitára (Vedenie).** Bez Architektúry a Package Map; ostanú príkazy, neočividné pasce a rozhodnutia. Vypustené časti idú do `docs/architecture.md`. Pravidlá len pre API dostanú `paths:`.

### P3

- **P3-1 Auto memory (návrh).** Čítací pohľad: riadky a bajty `MEMORY.md` oproti 200 riadkom a 25 KB, najdlhší riadok, tematické súbory s časom zmeny, otvorenie súboru v predvolenej aplikácii. Stratus do pamäte nezapisuje.
- **P3-2 Meranie (Vedenie).** Len meranie: počty volaní nástrojov `mcp__stratus__*` za 30 dní podľa nástroja a počty udalostí pamäte podľa autora a typu. Žiadny nástroj sa neodstraňuje ani neskrýva.
- **P3-3 Poučenie z flowu (Vedenie).** Po skončení flowu Stratus navrhne jednu vetu z opakovaných zamietnutí hookov a z nálezov Kontroly. Karta ponúkne „Pridať do CLAUDE.md“ (pripíše) a „Zahodiť“; bez kliknutia sa nič nezapíše. S nastaveným LLM vetu formuluje LLM, bez neho sa použije najčastejšie opakované zamietnutie.
- **P3-4 Jeden proces na udalosť (návrh).** PostToolUse, UserPromptSubmit a Stop majú po jednom zloženom hooku; SessionStart a SessionEnd ohlásia reláciu v tom istom procese.
- **P3-5 Index governance (návrh).** Neindexujú sa `.claude/rules`, `.claude/skills`, `.claude/agents` ani `CLAUDE.md`; pribudne `docs/architecture.md`, aby obsah vypustený v P2-6 ostal dohľadateľný.
- **P3-6 Povolenia (Vedenie).** `--allow-dangerously-skip-permissions` sa pridá, len keď to bunka Vedenia alebo Koordinátora v tabuľke rolí výslovne povolí (`allow_bypass`, predvolene vypnuté). Bez neho menu režimov „bez povolení“ neponúka. `stratus init --ask-git-push` (predvolene vypnuté) zapíše pravidlo `ask` pre `Bash(git push *)`.
- **P3-7 Spotreba (návrh, tvar plán).** Cena relácie ide zo statusline (dokumentovaný zdroj). Tokeny ostávajú z transkriptu, lebo iný zdroj súčtu neexistuje; pribudne test na vzorke transkriptu verzie 2.1.353, kontrola na živom transkripte pred vydaním a viditeľné upozornenie, keď transkript nedá žiadnu spotrebu.

### R

- **R-1 (návrh).** Zmiznú zapisovacie trasy starých workflowov, `api/prefetch.go` a `api/brief.go`. Čítanie histórie, zrušenie a zmazanie starého workflowu ostávajú.
- **R-2 (návrh, tvar plán).** Tabuľku `guardian_baselines` nemožno len zmazať: wiki si v nej drží `wiki_last_head_sha`. Premenuje sa na `wiki_state` s prenosom riadkov a `db/baselines.go` zanikne v prospech `db/wiki_state.go`.
- **R-3 (návrh).** Opravia sa `evals/stratus/README.md` a zhrnutie po `stratus init`.

## Mimo rozsahu

- Odstránenie alebo skrytie nástrojov pamäte (P3-2 len meria).
- Návrat pravidla 3 alebo iná ochrana `git push` než voliteľné `ask`.
- Zisťovanie rozpísaného textu v príkazovom riadku Claude Code pred `/clear`; server pošle `Ctrl+U`, čo zmaže jeden riadok.
- Ochrana `PUT /api/config/verify` v `phase_guard`: má rovnakú dôveru ako `worktree.setup_commands`.
- Nastavenie `autoMemoryDirectory`: pohľad číta predvolené umiestnenie a povie, keď adresár nenájde.
- Odstraňovanie metód balíka `orchestration`, ktoré po R-1 ostanú bez volajúceho z API.

## Riziká a známe limity

- **Formát mena priečinka v `~/.claude/projects`** nie je dokumentovaný (pozorované: každý znak mimo `A–Z a–z 0–9` je `-`). Pohľad na pamäť pri nezhode ukáže „adresár sa nenašiel“, nie chybu.
- **`cost.total_cost_usd` po `claude --resume`:** návod nehovorí, či počíta od nuly. Stratus drží najvyššiu ohlásenú hodnotu relácie; po obnovení je to dolný odhad.
- **Písanie do PTY** (`/clear`, prompt) závisí od správania TUI. Príkaz a Enter idú ako dva zápisy s odstupom 150 ms; treba živú skúšku.
- **Vedenie mimo záložky Vedenia** (relácia spustená mimo Stratusu alebo v záložke Terminál): po `/clear` flow neprevezme, lebo server nevie, že ide o tú istú záložku. Platí dnešné správanie.
- **Staré `hooks.json` s novou binárkou** (do najbližšieho `refresh`): ohlásenie relácie príde dvakrát. Server ho spracuje idempotentne.
- **Terminály spustené starším serverom** majú prepínač bypass; nový stav (`no_bypass`) sa preto zapisuje len pri termináloch bez neho.

## Poradie

P1 → P2 → P3 → R, s tromi výnimkami kvôli závislostiam: odovzdanie flowu novej relácii (odpoveď 1) je samostatná úloha pred P1-5, a `/release` (P2-5) a CLAUDE.md (P2-6) sú posledné, lebo opisujú stav po všetkých zmenách.
