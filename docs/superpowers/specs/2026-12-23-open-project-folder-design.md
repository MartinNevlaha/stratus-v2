# Otvorenie priečinka projektu z ľavého zoznamu appky

Stav: schválené používateľom 2026-12-23.

## Zámer

Z ľavého zoznamu projektov v okne Stratus sa dá priečinok projektu otvoriť jedným klikom v správcovi súborov, bez hľadania cesty.

## Správanie

- V riadku projektu je vedľa krížika ikona priečinka. Ukáže sa pri prejdení myšou alebo pri ovládaní klávesnicou, rovnako ako krížik.
- Klik otvorí priečinok v predvolenom správcovi súborov. Vybraný projekt sa neprepne a server sa nespustí; funguje to aj pri zastavenom projekte.
- Bublina nad ikonou ukáže „Otvoriť priečinok“ a celú cestu.
- Keď priečinok neexistuje alebo sa nedá otvoriť, appka zobrazí hlášku s dôvodom.

## Obmedzenia

- Otvoriť sa dajú len projekty zo zoznamu, nie ľubovoľná cesta.
- Žiadna nová závislosť.

## Mimo rozsahu

Otvorenie v editore alebo termináli, pravý klik s ponukou, tlačidlo v dashboarde projektu.

## Prístupy

1. **Tlačidlo v riadku, otvára okno appky** (vybraté): akcia je viditeľná a nepotrebuje bežiaci server. Priečinok otvorí `xdg-open`. (Zmenené pri plánovaní: `app.Env.OpenFileManager` z Wails čaká na správcu súborov v hlavnom vlákne okna a po 10 s ho ukončí, takže by okno mohlo zamrznúť a správca súborov sa zavrieť.)
2. Pravý klik s ponukou: na jednu akciu zbytočne skryté.
3. Tlačidlo v dashboarde: nie je v ľavom paneli a vyžaduje bežiaci server.

## Na realizátorovi

Názov cesty v API okna, presná ikona a znenie chybových hlášok.
