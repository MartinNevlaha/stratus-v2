import { describe, it, expect } from 'vitest'
import { matchOptions } from './match'

const yesNo = ['Áno', 'Nie']
const three = ['Prvá možnosť', 'Druhá možnosť', 'Tretia možnosť']

describe('matchOptions', () => {
  it('should match a label ignoring case, diacritics and punctuation', () => {
    expect(matchOptions('ANO!', yesNo, false)).toEqual(['Áno'])
    expect(matchOptions('nie.', yesNo, false)).toEqual(['Nie'])
  })

  it('should match a label contained in the sentence as whole words', () => {
    expect(matchOptions('no áno', yesNo, false)).toEqual(['Áno'])
    expect(matchOptions('áno, prosím', yesNo, false)).toEqual(['Áno'])
    expect(matchOptions('no tak nie', yesNo, false)).toEqual(['Nie'])
  })

  it('should match no label when the sentence is much longer than the label', () => {
    expect(matchOptions('nie som si istý, skús to inak', yesNo, false)).toEqual([])
    expect(matchOptions('áno ale len testy', yesNo, false)).toEqual([])
    expect(matchOptions('no tak asi nie, vďaka', yesNo, false)).toEqual([])
  })

  it('should not fall back to a number word when a named label made the sentence too long', () => {
    expect(matchOptions('áno, asi to druhé', yesNo, false)).toEqual([])
  })

  it('should allow the words of the matched labels summed plus two in a multi-select', () => {
    expect(matchOptions('chcem testy a lint', ['Testy', 'Lint'], true)).toEqual(['Testy', 'Lint'])
    expect(matchOptions('chcem testy a lint a ešte niečo', ['Testy', 'Lint'], true)).toEqual([])
  })

  it('should not match a label that is only part of a word', () => {
    expect(matchOptions('niekedy', yesNo, false)).toEqual([])
  })

  it('should match a label that has punctuation of its own', () => {
    expect(matchOptions('áno vždy', ['Áno, vždy', 'Nie'], false)).toEqual(['Áno, vždy'])
  })

  it('should prefer the longer label when a shorter one is part of it', () => {
    const labels = ['Áno', 'Áno, vždy']
    expect(matchOptions('áno vždy', labels, false)).toEqual(['Áno, vždy'])
    expect(matchOptions('áno', labels, false)).toEqual(['Áno'])
  })

  it('should pick the second label for "tá druhá", "možnosť dva", "dvojka" and "2"', () => {
    for (const s of ['tá druhá', 'možnosť dva', 'dvojka', '2']) {
      expect(matchOptions(s, ['Alfa', 'Beta', 'Gama'], false)).toEqual(['Beta'])
    }
  })

  it('should pick by number words for the other positions', () => {
    const labels = ['A', 'B', 'C', 'D']
    expect(matchOptions('prvá', labels, false)).toEqual(['A'])
    expect(matchOptions('trojka', labels, false)).toEqual(['C'])
    expect(matchOptions('možnosť štyri', labels, false)).toEqual(['D'])
    expect(matchOptions('4', labels, false)).toEqual(['D'])
  })

  it('should not pick by number when the sentence has more than four words', () => {
    expect(matchOptions('myslím že by som chcel dvojka', ['Alfa', 'Beta'], false)).toEqual([])
  })

  it('should not pick by number when there is no such option', () => {
    expect(matchOptions('3', ['Alfa', 'Beta'], false)).toEqual([])
  })

  it('should prefer a named label over a number', () => {
    expect(matchOptions('2', ['1', '2', '3'], false)).toEqual(['2'])
  })

  it('should return nothing when a single-select sentence names two labels', () => {
    expect(matchOptions('áno aj nie', yesNo, false)).toEqual([])
    expect(matchOptions('prvá alebo druhá', three, false)).toEqual([])
  })

  it('should return nothing for an unrelated sentence', () => {
    expect(matchOptions('neviem čo s tým', yesNo, false)).toEqual([])
  })

  it('should return nothing for empty input or labels', () => {
    expect(matchOptions('', yesNo, false)).toEqual([])
    expect(matchOptions('áno', [], false)).toEqual([])
    expect(matchOptions('áno', ['', '  '], false)).toEqual([])
  })

  it('should return every named label in label order for a multi-select', () => {
    const labels = ['Testy', 'Dokumentácia', 'Zmeny v kóde']
    expect(matchOptions('zmeny v kóde a testy', labels, true)).toEqual(['Testy', 'Zmeny v kóde'])
  })

  it('should pick several numbers for a multi-select', () => {
    expect(matchOptions('prvá a tretia', ['Alfa', 'Beta', 'Gama'], true)).toEqual(['Alfa', 'Gama'])
  })

  it('should still match one label for a multi-select', () => {
    expect(matchOptions('dokumentácia', ['Testy', 'Dokumentácia'], true)).toEqual(['Dokumentácia'])
  })
})
