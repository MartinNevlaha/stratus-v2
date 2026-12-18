# Vedenie realizuje schválený plán samo — návrh

Dátum: 2026-12-18. Krátky návrh (malá zmena), schválený v rozhovore s používateľom.

## Prečo

Používateľovi prekáža, že po schválení plánu Stratus vždy otvorí novú záložku s Koordinátorom.
Vedenie, ktoré plán pripravilo, ho vie zrealizovať samo (skill
`superpowers:subagent-driven-development` spúšťa agentov rolí) a používateľ tak má celú prácu
v jednom rozhovore. Koordinátor sa hodí len občas: dlhý plán, keď má Vedenie ostať voľné,
realizácia bez dozoru, plný kontext Vedenia.

Druhá vec: na karte flowu krok „Ujasnenie“ vyzerá preskočený, hoci brainstorming bežal. Keď
sa skill spustí pred založením flowu, Stratus krok označí za hotový v okamihu založenia (nula
sekúnd). V jednom flowe bežal brainstorming šesť minút, karta ukázala 0 s.

## Ciele

1. Po schválení plánu realizuje plán Vedenie, nová záložka sa neotvorí.
2. Koordinátora si používateľ vypýta vetou (napríklad „schváľ a daj to Koordinátorovi“), skôr
   v rozhovore alebo ako poznámku pri odmietnutí žiadosti o schválenie; Vedenie potom pri
   schválení požiada o Koordinátora a ten sa spustí ako dnes.
3. Tlačidlo „Spustiť Koordinátora“ na karte flowu len spustí znova Koordinátora, ktorého si
   používateľ vypýtal a ktorý skončil alebo sa nespustil.
4. Krok, ktorého skill sa spustil pred založením flowu, beží od skutočného začiatku skillu
   a skončí, až keď začne ďalší krok.

## Mimo rozsahu

- Odstránenie Koordinátora (worktree, pripomienky, obmedzenie agentov, definícia agenta) —
  ostáva celý, len sa nespúšťa automaticky.
- Prepínač v Nastaveniach, kto realizuje plán.
- Súbežná realizácia: Superpowers zakazuje súbežných implementačných agentov v jednom
  worktree, platí pre Vedenie aj Koordinátora.

## Nesmie sa stať

- Plán realizujú naraz Vedenie aj Koordinátor (preto tlačidlo nie je dostupné po bežnom
  schválení).
- Starší server alebo starší MCP proces nesmie Vedenie nechať bez pokynu, kto plán realizuje.

## Prístupy

1. **Vybraný: Koordinátor na požiadanie pri schválení.** `flow_approve` dostane voliteľný
   príznak, že používateľ chce Koordinátora. Bez neho Stratus len zapíše schválenie a Vedenie
   dostane pokyn realizovať plán samo. Tlačidlo slúži len na opätovné spustenie vypýtaného
   Koordinátora. Žiadny súbeh, malá zmena.
2. **Zamietnutý: tlačidlo po bežnom schválení.** Vedenie začne realizovať do pár sekúnd po
   schválení, tlačidlo by potom spustilo druhú realizáciu nad tým istým plánom.
3. **Zamietnutý: odstrániť Koordinátora úplne.** Väčšie upratanie a používateľ prichádza
   o tri situácie, kde sa hodí; používateľ zvolil ponechať.

## Návrh

**Schválenie.**
- MCP `flow_approve` má nový voliteľný parameter `coordinator` (boolean): true, keď
  používateľ výslovne chce realizáciu v Koordinátorovi v samostatnej záložke. Pošle ho v tele
  `POST /api/flows/{id}/approve` ako `"coordinator": true`.
- `POST /api/flows/{id}/approve` bez `coordinator: true` zapíše schválenie a Koordinátora
  nespúšťa; s ním ho spustí ako dnes (vrátane 409 a dôvodu, keď sa nespustí). Odpoveď nesie
  v `coordinator` výsledok: nevypýtaný, spustený (záložka), alebo nespustený (dôvod).
- Text, ktorý `flow_approve` vráti Vedeniu:
  - bez Koordinátora: „Plán je schválený. Realizuj ho sám skillom
    superpowers:subagent-driven-development.“
  - spustený a nespustený: ako dnes.
  - odpoveď bez výsledku (starší server): ako dnes, vráti sa bez úpravy.

**Pokyny pre Vedenie.**
- Pokyn flow (SessionStart) aj inštrukcie MCP servera povedia: po schválení plán realizuješ
  sám; Koordinátora (samostatná záložka) vypýtaj cez `flow_approve` s `coordinator: true`, len
  keď o to používateľ požiada.
- Poznámka pre Vedenie (dnes „Po schválení plánu Realizáciu robí Koordinátor v novej záložke
  a výsledok ti pošle správou.“) povie, že plán po schválení realizuje Vedenie a Koordinátor
  beží len na požiadanie; keď beží, výsledok pošle správou.

**Karta flowu.** Tlačidlo „Spustiť Koordinátora“ sa ukáže len pri bežiacom schválenom flowe,
ktorý Koordinátora už mal (spustený alebo s chybou štartu) a ten teraz nebeží (záložka sa
zavrela, štart zlyhal). Flow schválený bez Koordinátora tlačidlo nemá.

**Ujasnenie pred flowom.** Keď nový flow prevezme krok, ktorého skill sa v relácii spustil
pred založením flowu, krok sa stane bežiacim so začiatkom v čase spustenia skillu (nie
hotovým); skončí bežným posunom, keď začne ďalší krok. Do histórie sa zapíše „Krok „<krok>“
začal pred založením flow“. Flow, ktorý krok nemá, ho nezíska a história dostane rovnaký
riadok ako dnes, len so slovom „začal“.

**Dokumentácia.** CLAUDE.md (Flow, Koordinátor) a README tam, kde hovoria, že schválenie
spúšťa Koordinátora.

## Na staviteľovi

- Presné znenie pokynov a popisu parametra, v štýle okolitých textov.
- Ako karta flowu pozná, že flow Koordinátora mal (záznam `coordinator` s `started_at`,
  `label` alebo `error`).
