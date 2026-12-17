import type { ProjectView } from './appApi'

/** Slovak plural: 1 → one; 2–4 → few; anything else → many. */
export function pluralSk(n: number, one: string, few: string, many: string): string {
  if (n === 1) return one
  if (n >= 2 && n <= 4) return few
  return many
}

export function projectSubtitle(p: ProjectView): string {
  if (p.starting) return 'spúšťa sa…'
  if (p.error) return 'server sa nespustil'
  if (!p.running) return 'server nebeží'
  if (p.working > 0) {
    return `${p.working} ${pluralSk(p.working, 'agent pracuje', 'agenti pracujú', 'agentov pracuje')}`
  }
  if (p.failed > 0) return 'relácia skončila chybou'
  return 'server beží'
}

/** A project as the update banner names it. */
export function outdatedLabel(p: ProjectView): string {
  return `${p.name} (${p.version ? `v${p.version}` : 'neznáma verzia'})`
}
