# Živí agenti v karte flowu — návrh

**Dátum:** 2026-12-22
**Rozsah:** karta flowu na Overview, jedna nová čítacia cesta API
**Maketa:** schválená používateľom 2026-12-22 (strom pod Vedením, klik otvorí kroky)

## Zámer

Používateľ chce vľavo vedľa terminálu jedným pohľadom vidieť, ktorí agenti vo
flowe bežia, a po kliknutí, čo práve robia. Claude Code to v termináli ukazuje
zle. Predpoklad: ide hlavne o to, či agenti pracujú alebo sa zasekli.

Dnes karta flowu agentov neukazuje; sú len v tabuľke na karte Agents. O kroku sa
Stratus dozvie až po jeho skončení (hook PostToolUse), takže počas dlhého testu
ukazuje predošlú činnosť.

## Ciele

- V karte bežiaceho flowu je strom: hore Vedenie alebo Koordinátor, pod ním
  bežiaci agenti. Riadok má rolu, úlohu, aktuálny krok a čas behu.
- Animácia hovorí, čo agent robí: píše, číta, spúšťa príkaz, premýšľa. Farba
  označuje rolu.
- Klik otvorí pod riadkom posledných 8 krokov naživo, model/effort a počet volaní.
- Aktuálny krok je vidieť od jeho začiatku.
- Agent bez pohybu dlhšie než 3 minúty prestane pulzovať a ukáže „ticho 4 min“.
  Bežiaci krok (dlhý test) sa za ticho nepočíta, najviac však hodinu.
- Dokončení agenti sú malé štítky pod stromom, kontrola aj s PASS alebo FAIL.
- Pri `prefers-reduced-motion` sa nič nehýbe a všetko ostáva čitateľné.

## Mimo rozsahu

- Zastavovanie agentov a písanie im. Tabuľka na karte Agents sa nemení.
- Agenti v relácii bez flowu a v dokončených flowoch.

## Prístupy

1. **Čítať koniec prepisu agenta (vybraté).** Claude Code zapíše volanie nástroja
   do prepisu hneď pri spustení (overené 2026-12-22 na 2.1.355), výsledok až po
   skončení. Volanie bez výsledku je teda bežiaci krok. Nezaťažuje agentov.
2. **Ďalší hook PreToolUse.** Presný, ale spúšťa proces pred každým krokom
   každého agenta, a tým ho spomaľuje.
3. **Len dnešné udalosti.** Bez zmeny servera, no pri dlhom kroku klame.

## Obmedzenia

- Formát prepisu nie je stabilné API: nečitateľný prepis znamená riadok bez
  aktuálneho kroku, nikdy chybu karty.
- Číta sa len koniec súboru (256 KB), prepisy majú aj vyše 1 MB.
- Karta sa pýta každé 2 s, len kým v nej beží agent; inak pri udalosti o agentoch.

## Na realizátorovi

Presné ikony, rozostupy a časovanie animácií podľa makety.
