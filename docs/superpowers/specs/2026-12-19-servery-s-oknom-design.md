# Servery so spustením a ukončením okna — návrh

**Dátum:** 2026-12-19
**Rozsah:** okno `stratus-app` (`cmd/stratus-app`), README

## Zámer

Používateľ chce, aby sa servery Stratusu spustili samy so spustením okna a po
jeho ukončení sa zase vypli. Po práci tak na pozadí nič nebeží.

Dnes okno spustí server projektu, až keď sa projekt otvorí, a spúšťa ho
oddelene, aby prežil okno. Ukončenie okna („Ukončiť appku (servery bežia
ďalej)“ v lište) nechá bežať servery, terminály aj relácie Claude.

## Ciele

- Spustenie okna (aj skryté pri prihlásení) spustí na pozadí servery všetkých
  projektov v okne. Pri projekte sa ukazuje „Spúšťa sa…“ a chyba ako pri
  otvorení projektu.
- „Ukončiť“ v lište vypne servery a terminály všetkých projektov v okne, aj
  tie, ktoré spustil niekto iný (napríklad ručné `stratus serve`).
- Ak v niektorom projekte relácia Claude pracuje alebo čaká na používateľa, okno
  sa pred vypnutím opýta. Správa menuje projekty a počty, napríklad „Pracujú
  relácie: projekt A (1), projekt B (2). Ukončiť a vypnúť ich?“, s tlačidlami
  Ukončiť a Zrušiť. Zrušiť nechá okno aj servery tak, ako sú. Nečinné relácie
  sa zavrú bez pýtania.

## Mimo rozsahu

- Krížik ďalej okno len skryje do lišty (upozornenia na čakajúce relácie
  potrebujú bežiace okno).
- Servery projektov, ktoré v okne nie sú, okno nevypína.
- Ak okno spadne alebo ho ukončí niečo iné než „Ukončiť“ v lište (odhlásenie,
  `kill`), servery ostanú bežať; pri ďalšom spustení ich okno prevezme ako
  dnes (server, ktorý odpovedá, sa nespúšťa znova).
- Žiadne nové nastavenie na zapnutie alebo vypnutie tohto správania.

## Prístupy

1. **Vypnúť servery aj terminály, s otázkou pri pracujúcej relácii** (zvolené).
   Po ukončení naozaj nič nebeží. Rozbehnutú prácu nestratí nikto bez
   upozornenia.
2. **Vypnúť len servery, terminály nechať.** Relácie bežia ďalej bez Stratusu:
   `agent_guard` blokuje spúšťanie agentov, nástroje Stratusu nefungujú. Po
   ďalšom spustení sa server k terminálom pripojí. Zamietnuté pre ten
   polovičný stav.
3. **Nechať bežať servery projektov so živým terminálom.** Nečinný terminál
   Vedenia by server držal stále, takže by sa takmer nič nevyplo. Zamietnuté.

Používateľ odsúhlasil prístup 1 v rozhovore.

## Ako

- Vypnutie servera: okno prečíta `GET /api/health` (port, `pid`, koreň
  projektu, ktorý musí sedieť), zavrie každý terminál cez
  `GET /api/terminals` a `DELETE /api/terminals/{id}`, potom pošle procesu
  servera SIGTERM a počká, kým port prestane odpovedať. Server pri SIGTERM
  končí sám (terminály by inak nechal bežať, preto sa zatvárajú najprv).
  Server, ktorý do časového limitu neskončí, sa zapíše do logu okna a okno sa
  aj tak ukončí.
- Servery sa spúšťajú aj vypínajú súbežne, každý projekt zvlášť.
- Otázku pred ukončením určuje posledný stav sledovača projektov
  (`Working` a `Waiting` pri projekte).
- Položka v lište sa premenuje z „Ukončiť appku (servery bežia ďalej)“ na
  „Ukončiť a vypnúť servery“.
- README (sekcia okna) a komentáre v `cmd/stratus-app/main.go` popíšu nové
  správanie.

## Na staviteľovi

Časový limit vypnutia jedného servera, poradie volaní v rámci `servers.Manager`
a presné rozhranie medzi lištou, dialógom a manažérom serverov.
