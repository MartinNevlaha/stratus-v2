# Terminály mimo skupiny okna a návrat do prerušeného flowu — návrh

**Dátum:** 2026-12-19
**Rozsah:** `terminal/` (spúšťanie držiteľov terminálov), `api/` (nový endpoint flowu, spoločné spustenie Vedenia), `frontend/` (karta flowu), README

## Zámer

Používateľ chce dve veci: aby okno `stratus-app` prestalo padať, a aby sa po páde
(alebo po zatvorení záložky) vedel jedným klikom vrátiť do rozrobeného flowu, bez
hľadania id relácie.

## Príčina pádov (diagnóza)

Okno nepadá samo. 2026-12-19 o 15:42 a 16:00 ho zastavil systemd po zásahu OOM
killera: `pytest` v projekte `Unflatten-1-0-MoE` zabral 42–45 GB, jadro zabilo len
jeho. Okno, servery projektov, ich držitelia terminálov (`stratus pty-host`) aj všetky
relácie Claude však bežia v jednom scope `app-gnome-stratus\x2dapp-<pid>.scope`
s `OOMPolicy=stop` (predvolené `DefaultOOMPolicy=stop`), takže systemd po OOM ukončil
celý scope. Žiadne iné zlyhanie okna za 14 dní v žurnále nie je.

## Ciele

- Proces v termináli, ktorý minie pamäť, zabije len seba: okno, servery, ostatné
  terminály ani relácia Claude v tom istom termináli neskončia (Claude uvidí v Bash
  „Killed“ a pokračuje).
- Každý držiteľ terminálu (Vedenie, Koordinátor, Terminál) beží vo vlastnom
  prechodnom user scope s `OOMPolicy=continue`. Kde to nejde (bez `systemd-run`, bez
  user managera, Mac, kontajner), spustí sa ako dnes.
- Na karte bežiaceho flowu, ktorého relácia Vedenia nebeží v žiadnej živej záložke,
  je „Pokračovať vo flowe“. Klik otvorí novú záložku „Vedenie N“ s
  `claude --resume <lead_session>` a modelom, effortom a režimom Vedenia z tabuľky
  rolí, s Remote Control ako pri bežnom Vedení, a záložku zobrazí.
- Relácia, ktorá beží v živej záložke, sa nespustí druhýkrát: server to odmietne (409).
- Keď relácia Vedenia bežala mimo appky (jej záznam nemá terminál), server sa najprv
  ozve 409 s kódom a karta sa opýta „Relácia Vedenia mohla bežať mimo Stratusu. Ak
  ešte beží, najprv ju zavri. Pokračovať?“; až po potvrdení sa spustí.

## Mimo rozsahu

- Limit pamäte na terminál (MemoryMax/MemoryHigh) — spomenuté, nežiadané.
- Servery a WebKit ostávajú v scope okna; presúva sa len držiteľ terminálu.
- Koordinátor má ďalej svoje „Spustiť Koordinátora“; nový návrat sa týka Vedenia.
- Obnovenie relácie, ktorá vznikla v inom priečinku (napr. iný worktree): `claude
  --resume` tam rozhovor nenájde a povie to v záložke; nič navyše.

## Prístupy

### Pády

1. **Každý držiteľ terminálu vo vlastnom scope cez `systemd-run --user --scope`
   s `OOMPolicy=continue`** (zvolené). Najmenší dosah OOM: zomrie len proces, ktorý
   pamäť minul. `systemd-run --scope` vytvorí scope a `exec`-ne držiteľa, takže pid,
   prostredie, `Setsid` aj čakanie servera ostanú rovnaké. Vedľajší účinok:
   terminály prežijú aj iný pád okna a nové okno sa k nim pripojí (držitelia sú
   navrhnutí prežiť server).
2. Okno pri štarte presunie samo seba do nového scope s `OOMPolicy=continue`
   (D-Bus `StartTransientUnit`). Jedna zmena, ale pomôže len oknu; servery spustené
   inak ostanú zraniteľné a pridáva závislosť na D-Bus.
3. Servery do vlastných scope. OOM v termináli by stále zhodil celý server projektu
   so všetkými jeho reláciami.

### Návrat do flowu

1. **Obnoviť pôvodný rozhovor Vedenia (`claude --resume`)** (zvolené používateľom).
   Celý kontext ostane a id relácie sa nemení (bez `--fork-session`), takže flow
   ostane spojený s reláciou a `session_start` jej dá kontext flowu.
2. Nové Vedenie so stavom flowu v prvom prompte. Stratí všetko, čo sa nezapísalo do
   plánu alebo záznamu SDD.

## Rozhodnutia o realizácii (moje)

- **Zistenie, či scope ide:** raz pri `terminal.NewManager` skúšobné
  `systemd-run --user --scope --quiet --collect -p OOMPolicy=continue true`
  s krátkym časovým limitom. Úspech ⇒ držitelia sa spúšťajú cez
  `systemd-run --user --scope --quiet --collect -p OOMPolicy=continue
  --description=… -- <stratus> pty-host …`; neúspech ⇒ ako dnes, s jedným riadkom
  v logu. Bez `--unit` (meno vyberie systemd), aby proces, ktorý prežil držiteľa
  v jeho scope, nezablokoval nový terminál s rovnakým id. Skúšku dá test nahradiť.
- **Endpoint:** `POST /api/flows/{id}/resume`, telo `{"force": bool}` (prázdne telo =
  `false`). Odpovede: 201 `{terminal_id, label}`; 409 s dôvodom, keď flow skončil,
  nemá reláciu Vedenia, id relácie nie je UUID, relácia beží v živej záložke
  („Vedenie už beží v záložke „…““) alebo — bez `force` — jej záznam nemá terminál
  (kód `outside`); 404 neznámy flow; 500 bez claude alebo pri chybe terminálu.
- **Spoločné spustenie Vedenia:** výber štítku, tabuľka rolí, vynechané premenné,
  varovania a prostredie z `handleCreateTerminal` sa vyberú do jednej funkcie, ktorú
  použije aj návrat; príkaz návratu je príkaz Vedenia s `--resume <id>`.
- **Dvojité spustenie:** obnovená záložka Vedenia dostane `FlowID` flowu (sidecar ho
  už ukladá, `LiveForFlow` hľadá len Koordinátora, takže sa nič iné nemení). Kým
  záložka Vedenia s `FlowID` flowu žije, server ďalší návrat odmietne, aj keď sa
  relácia ešte nestihla zaregistrovať (claude štartuje sekundy).
- **Karta flowu:** zoznam živých terminálov (už sa načítava pre Koordinátora) sa
  načíta pre každý bežiaci flow, aj pri `session_state`; tlačidlo sa ukáže, keď žiadny
  živý terminál nemá ako svoju reláciu `lead_session` flowu a žiadna živá záložka
  Vedenia nemá `flow_id` flowu. Po úspechu `terminalFocus.id` = nový terminál.
- **Skúška scope** sa urobí raz za proces (`sync.OnceValue`), s limitom 2 s.
- README a CLAUDE.md: jedna veta o endpointe a o scope terminálov.
