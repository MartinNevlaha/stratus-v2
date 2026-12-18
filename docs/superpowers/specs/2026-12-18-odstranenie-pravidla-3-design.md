# Odstránenie pravidla 3 — návrh

Dátum: 2026-12-18. Krátky návrh, schválený v rozhovore s používateľom.

## Prečo

Hook `release_guard` (pravidlo 3) drží každý Bash príkaz s pushom, zlúčením do hlavnej vetvy,
zlúčením PR alebo príkazom nasadenia. V relácii bez potvrdzovania čaká až 10 minút na kliknutie
v okne Stratusu, potom príkaz zablokuje. Agent, ktorý dá commit a push do jedného príkazu, tak
stojí aj s commitom a skúša to znova. Používateľovi to prekáža a pravidlo chce preč celé.

## Ciele

Odstrániť pravidlo 3 celé:

- hook `release_guard` (PreToolUse aj PostToolUse) a jeho registráciu v `hooks.json`;
- rozpoznávanie push/zlúčenia/nasadenia v príkaze (balík `release`);
- čakanie na rozhodnutie v okne: karta „Povoliť raz / Povoliť do konca flow / Zamietnuť“,
  `POST /api/release/check`, `POST /api/waits/{id}/decide`;
- povolenia do konca flow: `release_grants` vo flowe, `POST /api/flows/{id}/release-grant`,
  tlačidlo „Povoliť do konca flow“ na karte žiadosti o povolenie, riadok na karte flowu;
- záznam „Pravidlo 3: … – hotovo“ v histórii flowu (`POST /api/release/record`);
- príkazy nasadenia: `release.deploy_commands`, `GET/PUT /api/config/release`, sekcia
  v Nastaveniach;
- počet zablokovaní pravidla 3 v Tíme a hlasové oznámenie karty;
- zmienky v README, CLAUDE.md a pomocníkovi `stratus`.

## Čo ostáva

- **Ochrana schválení.** Bash príkaz, ktorý HTTP klientom (curl, wget, …) volá schvaľovací
  koncový bod Stratusu (`/api/flows/<id>/approve`, `/api/waits/<id>/answer`,
  `/api/waits/<id>/release`), ostáva zablokovaný v každom režime. Agent si tak nesmie sám
  schváliť plán ani odpovedať na vlastnú otázku. Kontrola dnes žije v `release_guard`;
  presúva sa do `phase_guard`, ktorý beží pri každom Bash príkaze. Pri bežnej práci, napríklad
  pri commite, nikdy nezasiahne.
- Pokyny agentom „Push, zlúčenie a nasadenie schvaľuje používateľ“ (pokyn rolí,
  `koordinator.md`) ostávajú: agent sa spýta v rozhovore, nič ho nedrží.
- Karta „Claude žiada povolenie“ (žiadosť o povolenie Claude Code) ostáva, len bez tlačidla
  „Povoliť do konca flow“. Otázky (AskUserQuestion) v okne ostávajú.
- Kľúč `release` v `.stratus.json` projektov ostane, uloženie konfigurácie zachováva kľúče,
  ktoré nepozná. Uložené flowy s `release_grants` sa načítajú, pole sa ignoruje.

## Nesmie sa stať

- Relácia spustená pred aktualizáciou (jej `hooks.json` ešte volá `stratus hook release_guard`)
  nesmie byť blokovaná: neznámy hook povolí, aj pri nečitateľnom vstupe.
- Agent si nesmie sám schváliť plán ani odpovedať na otázku cez curl.

## Prístupy

1. **Vybraný: odstrániť pravidlo 3 celé.** Používateľ ho nechce; menej kódu.
2. **Zamietnutý: prepínač v Nastaveniach.** Nežiadaný, celý kód by ostal.
3. **Zamietnutý: ponechať len príkazy nasadenia.** Používateľ chcel pravidlo preč celé
   a príkazy nasadenia nemá nastavené v žiadnom projekte.

## Na staviteľovi

- Kam presunúť rozpoznanie volania schvaľovacieho koncového bodu: malý balík, ktorý drží len
  túto funkciu a delenie príkazu na časti, ktoré potrebuje (môj návrh: `shellcmd`).
- Hook `agent_activity` posiela pri žiadosti o povolenie celý príkaz a `cwd` len kvôli
  rozpoznaniu pravidla 3; prestane ich posielať a server ich prestane čítať.
