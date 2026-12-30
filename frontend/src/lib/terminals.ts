export type PermissionMode = 'default' | 'acceptEdits' | 'plan' | 'auto' | 'bypassPermissions'

// Order of the Shift+Tab cycle in Claude Code.
export const MODE_CYCLE: PermissionMode[] = ['default', 'acceptEdits', 'plan', 'bypassPermissions', 'auto']

// The cycle of a session launched without --allow-dangerously-skip-permissions: bypass is not in it.
export const MODE_CYCLE_NO_BYPASS: PermissionMode[] = MODE_CYCLE.filter((m) => m !== 'bypassPermissions')

export const MODE_LABELS: Record<string, string> = {
  default: 'predvolený',
  acceptEdits: 'prijímať úpravy',
  plan: 'plán',
  auto: 'auto',
  bypassPermissions: 'bez povolení',
  dontAsk: 'nepýtať sa',
}

export interface SessionInfo {
  session_id: string
  terminal_id: string
  terminal_label?: string
  state: 'working' | 'waiting' | 'idle' | 'failed' | 'ended'
  waiting_type: string
  message: string
  error: string
  permission_mode: string
  started_at: string
  updated_at: string
  // The context size and cost Claude Code's status line last reported; 0 until it does.
  context_tokens: number
  context_size: number
  cost_usd: number
}

export interface TerminalInfo {
  id: string
  kind: 'lead' | 'coordinator' | 'shell' | 'opencode'
  label: string
  permission_mode: string
  created_at: string
  flow_id?: string
  // True for a session launched without the bypass switch; absent on a terminal of an older
  // server, which counts as launched with it.
  no_bypass?: boolean
  session: SessionInfo | null
}

// Claude Code's TUI calls the default mode "manual".
export function normalizeMode(mode: string): string {
  return mode === 'manual' ? 'default' : mode
}

export function currentMode(t: TerminalInfo): string {
  return normalizeMode(t.session?.permission_mode || t.permission_mode)
}

export function modeLabel(mode: string): string {
  return MODE_LABELS[mode] ?? mode
}

// What the terminal receives for one step of the Shift+Tab cycle.
export const SHIFT_TAB = '\x1b[Z'

// Shift+Tab presses from one mode to another, or null when the session's mode is outside the cycle.
// A session launched without bypass (noBypass) cycles through the other four modes only.
export function shiftTabPresses(from: string, to: PermissionMode, noBypass = false): number | null {
  const cycle = noBypass ? MODE_CYCLE_NO_BYPASS : MODE_CYCLE
  const a = cycle.indexOf(normalizeMode(from) as PermissionMode)
  const b = cycle.indexOf(to)
  if (a < 0 || b < 0) return null
  return (b - a + cycle.length) % cycle.length
}

// A session waiting on a question or permission prompt must not receive keys; idle_prompt is only the empty input.
export function modeSwitchLocked(s: SessionInfo | null): boolean {
  return s?.state === 'waiting' && s.waiting_type !== 'idle_prompt'
}

export interface PendingMode {
  expected: PermissionMode
  from: string
}

export function resolvePending(p: PendingMode, reported: string): 'confirmed' | 'mismatch' | 'pending' {
  const mode = normalizeMode(reported)
  if (mode === p.expected) return 'confirmed'
  if (mode === normalizeMode(p.from)) return 'pending'
  return 'mismatch'
}

// Claude Code marks the selected numbered option of a question or permission prompt with "❯ 1. ".
export function terminalShowsDialog(lines: string[]): boolean {
  return lines.some((line) => /❯\s*\d+\.\s/.test(line))
}

export function applySessionState(list: TerminalInfo[], s: SessionInfo): TerminalInfo[] {
  return list.map((t) => (t.id === s.terminal_id ? { ...t, session: s.state === 'ended' ? null : s } : t))
}

async function errorMessage(res: Response): Promise<string> {
  try {
    const body = await res.json()
    if (body && typeof body.error === 'string') return body.error
  } catch {
    // not JSON: the status code is the message
  }
  return String(res.status)
}

async function failure(res: Response, what: string): Promise<Error> {
  return new Error(`${what}: ${await errorMessage(res)}`)
}

export async function listTerminals(): Promise<TerminalInfo[]> {
  const res = await fetch('/api/terminals')
  if (!res.ok) throw await failure(res, 'list terminals')
  const body = await res.json()
  return body.terminals ?? []
}

export async function createTerminal(
  kind: 'lead' | 'shell' | 'opencode',
  mode?: PermissionMode,
): Promise<{ id: string; label: string; warnings: string[] }> {
  const res = await fetch('/api/terminals', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(mode ? { kind, permission_mode: mode } : { kind }),
  })
  // The server's message is shown to the user as is (some are Slovak).
  if (!res.ok) throw new Error(await errorMessage(res))
  return res.json()
}

export async function closeTerminal(id: string): Promise<void> {
  const res = await fetch(`/api/terminals/${encodeURIComponent(id)}`, { method: 'DELETE' })
  // 404: already gone, which is what the caller wanted.
  if (!res.ok && res.status !== 404) throw await failure(res, 'close terminal')
}

export async function terminalPreflight(): Promise<{ warnings: string[]; next_lead_name: string }> {
  const res = await fetch('/api/terminals/preflight')
  // The caller words the failure for the user, so only the server's message is thrown.
  if (!res.ok) throw new Error(await errorMessage(res))
  const body = await res.json()
  return { warnings: body.warnings ?? [], next_lead_name: body.next_lead_name ?? '' }
}
