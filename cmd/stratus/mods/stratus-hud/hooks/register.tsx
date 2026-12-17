import { atom, read, update } from 'claude-code'
import type { EngineInterface, Register, RenderElement } from 'claude-code'

import type { Flow, Snapshot } from '../types'
import { approvalLabel, denialsOf, difficultyLabel, flowBand, freshDenials, parseClean, pickFlow, stepLabel } from './hud'

const PANE = 'stratus'
const POLL_MS = 5_000
// While the API is down, look the port up again every this many polls: the server may come back on another.
const REDIAL_POLLS = 6
const DEFAULT_PORT = 41777

const snapshot = atom({ plugin: 'stratus-hud', key: 'snapshot' } as const, null)

const MARK: Record<string, string> = { done: '✓', running: '▸' }

let base = `http://127.0.0.1:${DEFAULT_PORT}`
let projectDir = ''
let sessionId = ''
// Whether a poll has run, so the first one toasts nothing for denials that were already there.
let isPrimed = false
let lastDenial = 0
let lastDrawn = ''
let offlinePolls = 0
let polling: Promise<void> | null = null

async function getJSON<T>($: EngineInterface, path: string): Promise<T | null> {
  const res = await $.http.fetch(base + path).catch(() => null)
  if (!res?.ok) return null
  try {
    return parseClean<T>(res.text)
  } catch (err) {
    if (err instanceof SyntaxError) return null
    throw err
  }
}

// `stratus port` resolves the port as the server does: STRATUS_PORT, then .stratus.json
async function resolvePort($: EngineInterface) {
  const run = await $.process.run(['stratus', 'port'], { cwd: projectDir, timeoutMs: 3_000 }).catch(() => null)
  const port = run?.exitCode === 0 ? Number(run.stdout.trim()) : NaN
  if (Number.isInteger(port) && port > 0) base = `http://127.0.0.1:${port}`
}

async function poll($: EngineInterface) {
  // /clear starts a new session id in the same process
  sessionId = await $.session.id()
  const state = await getJSON<{ flows: Flow[] | null }>($, '/api/dashboard/state')
  if (state === null && ++offlinePolls % REDIAL_POLLS === 0) await resolvePort($)
  if (state !== null) offlinePolls = 0
  const flow = state ? pickFlow(state.flows ?? [], sessionId) : null
  const events = state && (await getJSON<{ results: Parameters<typeof denialsOf>[0] }>($, '/api/events/search?type=hook_denial&limit=50'))
  const denials = denialsOf(events?.results ?? [])

  if (isPrimed && state) {
    for (const d of freshDenials(denials, lastDenial, sessionId)) $.ui.toast(`⛔ ${d.hook} blocked ${d.tool}: ${d.reason}`)
  }
  if (state) {
    isPrimed = true
    lastDenial = Math.max(lastDenial, denials[0]?.id ?? 0)
  }

  const snap: Snapshot = { isOnline: state !== null, flow, denials }
  const drawn = JSON.stringify(snap)
  if (drawn === lastDrawn) return
  lastDrawn = drawn
  await update($, snapshot, () => snap)
}

// One poll at a time: a slow API must not stack polls up behind each other.
function refresh($: EngineInterface): Promise<void> {
  polling ??= poll($).finally(() => {
    polling = null
  })
  return polling
}

async function connect($: EngineInterface) {
  await resolvePort($)
  // The timer comes first, so a failed first poll does not end the polling.
  $.clock.every(POLL_MS, () => void refresh($))
  await refresh($)
}

export const register: Register = on => {
  on('session.start', async ($, e, next) => {
    await $.command.register({ name: 'stratus', description: 'Show this session’s Stratus flow and hook denials' })
    // Nothing draws outside an interactive session, so there is nothing to poll for.
    if (e.isInteractive) {
      projectDir = e.cwd
      $.clock.after(0, () => void connect($))
    }

    return next(e)
  })

  on('command.run', { command: 'stratus' }, async $ => {
    await $.ui.open({ id: PANE, title: 'Stratus' })

    return { text: 'Stratus pane opened.' }
  })

  on('ui.render', { component: 'AbovePrompt' }, async ($, e, next) => {
    const snap = await read($, snapshot)
    if (e.props.hasSurvey || snap === null) return next(e)

    const { Text } = $.ui.resolve(e)
    if (!snap.isOnline) return <Text dimColor>◈ stratus offline</Text>

    const flow = snap.flow
    if (flow === null) return next(e)

    // One line: what does not fit is cut at its end.
    return <Text wrap="truncate">{flowBand(flow)}</Text>
  })

  on('ui.render', { component: 'Pane', requestId: PANE }, async ($, e) => {
    const { Box, Text } = $.ui.resolve(e)
    const snap = await read($, snapshot)

    const flowLines = (flow: Flow): RenderElement[] => {
      const approval = approvalLabel(flow)
      return [
        <Text bold>{flow.title || flow.id}</Text>,
        <Text dimColor>{flow.id}</Text>,
        ...(flow.steps ?? []).map(s => (
          <Text key={`step-${s.key}`} bold={s.status === 'running'} dimColor={s.status === 'done' || s.status === 'skipped'}>
            {MARK[s.status] ?? '·'} {stepLabel(s.key)}
          </Text>
        )),
        ...(flow.tasks ?? []).map(t => (
          <Text key={`task-${t.index}`} dimColor={t.status === 'done'}>
            {MARK[t.status] ?? '·'} {t.title} · {difficultyLabel(t.difficulty)}
          </Text>
        )),
        ...(approval ? [<Text>Schválenie: {approval}</Text>] : []),
      ]
    }

    const denialLines = (denials: Snapshot['denials']): RenderElement[] =>
      denials.length === 0
        ? [<Text dimColor>No hook denials recorded.</Text>]
        : denials.map(d => (
            <Box key={`denial-${d.id}`} flexDirection="column">
              <Text>
                <Text color="error">{d.hook}</Text> blocked {d.tool}
                <Text dimColor> · {d.ts}</Text>
              </Text>
              <Text dimColor>{d.reason}</Text>
            </Box>
          ))

    if (snap === null) return <Text dimColor>Connecting to Stratus…</Text>
    if (!snap.isOnline) return <Text dimColor>Stratus API is not reachable at {base}. Start it with `stratus serve`.</Text>

    return (
      <Box flexDirection="column" gap={1}>
        <Box flexDirection="column">{snap.flow ? flowLines(snap.flow) : <Text dimColor>Žiadny flow v tejto relácii.</Text>}</Box>
        <Box flexDirection="column">
          <Text bold>Denials</Text>
          {denialLines(snap.denials)}
        </Box>
      </Box>
    )
  })
}
