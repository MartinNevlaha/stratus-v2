// Which option labels a spoken sentence names. Pure: no I/O.

const MAX_NUMBER_WORDS = 4
// A sentence names a label only when it is about as short as the label: a longer one is a
// free-form answer that merely mentions it ("nie som si istý" is not "Nie").
const EXTRA_WORDS = 2

// Words that pick the option at the same index, as they look after normalize().
const NUMBER_WORDS: string[][] = [
  ['1', 'prva', 'prvy', 'prve', 'prvu', 'jedna', 'jednotka'],
  ['2', 'druha', 'druhy', 'druhe', 'druhu', 'dva', 'dvojka'],
  ['3', 'tretia', 'treti', 'tretie', 'tretiu', 'tri', 'trojka'],
  ['4', 'stvrta', 'stvrty', 'stvrte', 'stvrtu', 'styri', 'stvorka'],
  ['5', 'piata', 'piaty', 'piate', 'piatu', 'pat', 'patka'],
]

// Lower case, no diacritics, no punctuation, single spaces.
export function normalize(s: string): string {
  return s
    .normalize('NFD')
    .replace(/\p{Diacritic}/gu, '')
    .toLowerCase()
    .replace(/[^\p{L}\p{N}]+/gu, ' ')
    .trim()
}

const hasWords = (sentence: string, words: string): boolean => ` ${sentence} `.includes(` ${words} `)

export function matchOptions(sentence: string, labels: string[], multi: boolean): string[] {
  const spoken = normalize(sentence)
  if (!spoken) return []

  const normLabels = labels.map(normalize)
  const named = labels.filter((_, i) => normLabels[i] && hasWords(spoken, normLabels[i]))
  // "áno vždy" names both "Áno" and "Áno, vždy": the longer label is the one meant.
  const picked = named.filter((label) => {
    const n = normalize(label)
    return !named.some((other) => {
      const o = normalize(other)
      return o !== n && hasWords(o, n)
    })
  })
  const words = spoken.split(' ')
  const labelWords = picked.reduce((n, label) => n + normalize(label).split(' ').length, 0)
  // A label was named: too long a sentence is a free-form answer, not a number pick.
  if (picked.length > 0) {
    return words.length <= labelWords + EXTRA_WORDS && (multi || picked.length === 1) ? picked : []
  }

  if (words.length > MAX_NUMBER_WORDS) return []
  const byNumber = labels.filter((_, i) => NUMBER_WORDS[i]?.some((w) => words.includes(w)))
  return multi || byNumber.length === 1 ? byNumber : []
}
