// The session meter: the context size and cost Claude Code's status line reports for a session.

/** From this many tokens a session's context counts as large. */
export const CONTEXT_WARN_TOKENS = 200_000

const kilo = (n: number) => `${Math.round(n / 1000)}k`

/** "142k / 1M": tokens in the context and the window's size; '' until a session reports tokens. */
export function contextLabel(tokens: number, size: number): string {
  if (tokens <= 0) return ''
  if (size <= 0) return kilo(tokens)
  const window = size % 1_000_000 === 0 ? `${size / 1_000_000}M` : kilo(size)
  return `${kilo(tokens)} / ${window}`
}

export function contextLevel(tokens: number): 'ok' | 'warn' {
  return tokens >= CONTEXT_WARN_TOKENS ? 'warn' : 'ok'
}

/** "12,40 $"; '' for no cost. */
export function usd(v: number): string {
  return v > 0 ? `${v.toFixed(2).replace('.', ',')} $` : ''
}
