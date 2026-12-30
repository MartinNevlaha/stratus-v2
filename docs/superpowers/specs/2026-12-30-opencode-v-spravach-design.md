# OpenCode v správach Stratusu

Stav: prístup a správanie schválené používateľom 2026-12-30.

## Zámer

Používateľ dáva OpenCode (vlastné modely) bezpečnostné úlohy, ktoré Claude nemôže plniť, a Claude pracuje na tom istom projekte. Dnes medzi nimi všetko prenáša ručne. Relácie si majú kontext a nálezy posielať samy.

## Správanie

- **Karta OpenCode** v ponuke „+“ vedľa Vedenia a Terminálu. Spustí OpenCode v priečinku projektu s nastaveniami a modelmi používateľa.
- Relácia karty je v Tíme medzi reláciami hneď po otvorení. OpenCode ju sám založí až s prvou správou používateľa; dovtedy správy čakajú v schránke. Po zavretí karty relácia skončí.
- OpenCode spustený mimo Stratusu v tom istom projekte sa prihlási pri prvej správe používateľa.
- **Správy** idú oboma smermi existujúcimi nástrojmi (`peers_list`, `message_send`, `message_inbox`, `message_wait`). Limit 8 000 bajtov ostáva, dlhší nález ide ako cesta k súboru.
- **Zobudenie:** správa zobudí adresáta, ktorý práve nič nerobí a už mal aspoň jeden ťah. Platí pre Claude aj OpenCode, teda aj pre dve relácie Claude.
- **Limit:** po 5 automatických správach v projekte bez správy používateľa sa zobúdzanie zastaví. Správy potom čakajú v schránke. Odosielateľ sa to dozvie v odpovedi nástroja a Tím ukáže upozornenie. Limit vynuluje správa používateľa v ktorejkoľvek relácii alebo z dashboardu. Správa od používateľa z dashboardu zobudí vždy.
- Správa od iného agenta je informácia, nie pokyn používateľa. Dnešné označenie a citovanie riadkov ostáva.
- Bezpečnostnú úlohu zadáva OpenCode používateľ. Stratus nemá nič, čím by ju Claude prepošielal automaticky.

## Mimo rozsahu

Starí agenti, príkazy a stráže pre OpenCode, flow v OpenCode, vlastný model v Claude Code, správa modelov OpenCode v Stratuse, zmeny v `opencode.json` používateľa.

## Obmedzenia (overené skúškou 2026-12-30, OpenCode 2.3.0, Claude Code 2.1.358)

- Plugin v `.opencode/plugins/stratus/index.ts` sa načíta sám. MCP server pridá cez `ctx.mcp.transform`, správu vloží cez `ctx.session.synthetic`, ktorá nečinnú reláciu zobudí. Vložená správa nespustí hook `prompt`.
- `opencode --session <id>` prijme vopred určené ID.
- OpenCode beží ako spoločná služba na pozadí, premenné karty teda k pluginu neprídu. Port číta z `.stratus.json`.
- Claude zobudí hook `Stop` s `asyncRewake`, ktorý skončí kódom 2. Zobudenie príde ako `UserPromptSubmit` s textom začínajúcim `<task-notification>`; podľa toho sa odlíši od správy používateľa.
- `claude -p` na taký hook čaká. Čakať preto smie len relácia s `CLAUDE_CODE_ENTRYPOINT=cli` (jednorazový beh má `sdk-cli`, aj keď premennú zdedí). Pri inej hodnote hook hneď skončí.

## Známe hranice

- Relácia založená v karte príkazom `/new` po zavretí karty neskončí hneď. Ostane dostupná 6 hodín od poslednej aktivity.
- Relácia bez jediného ťahu (nová alebo práve obnovená) sa zobudiť nedá, správu dostane s prvým promptom.

## Prístupy

1. **OpenCode v správach Stratusu** (vybraté): stavia na tom, čo už funguje pre Codex, všetko je v jednom okne.
2. hcom: hotový a podporuje OpenCode 2, ale relácie sa spúšťajú cez neho, mimo kariet a správ Stratusu, a agenti si cezeň vidia záznamy a môžu sa vypínať.
3. Vlastný model v Claude Code: prepína sa celá relácia, Anthropic modely mimo Claude nepodporuje a dve relácie by aj tak potrebovali správy.
4. Claude spúšťa OpenCode ako pomocníka: úlohu, ktorú odmietne, by musel sám posunúť ďalej.

Na zobudenie Claude sa zvažovalo aj písanie do terminálu. Odoslalo by rozpísaný text používateľa, preto `asyncRewake`.
