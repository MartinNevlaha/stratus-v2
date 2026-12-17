// @vitest-environment jsdom
import { it, expect, vi, beforeEach, afterEach } from 'vitest'
import { mount, unmount, flushSync } from 'svelte'

const xterm = vi.hoisted(() => ({
  instances: [] as Array<{
    writes: Array<{ data: string; cb?: () => void }>
    dataHandler: ((d: string) => void) | null
  }>,
}))

vi.mock('@xterm/xterm', () => ({
  Terminal: class {
    rows = 24
    cols = 80
    writes: Array<{ data: string; cb?: () => void }> = []
    dataHandler: ((d: string) => void) | null = null
    constructor() { xterm.instances.push(this) }
    loadAddon() {}
    open() {}
    onData(fn: (d: string) => void) { this.dataHandler = fn }
    onSelectionChange() { return { dispose() {} } }
    attachCustomKeyEventHandler() {}
    write(data: string, cb?: () => void) { this.writes.push({ data, cb }) }
    writeln() {}
    scrollToBottom() {}
    reset() {}
    refresh() {}
    focus() {}
    dispose() {}
  },
}))
vi.mock('@xterm/addon-fit', () => ({ FitAddon: class { fit() {} } }))

import Terminal from './Terminal.svelte'

class FakeWebSocket {
  static OPEN = 1
  static instances: FakeWebSocket[] = []
  readyState = 0
  sent: Array<{ type: string; data: Record<string, unknown> }> = []
  onopen: (() => void) | null = null
  onmessage: ((e: { data: string }) => void) | null = null
  onclose: (() => void) | null = null
  onerror: (() => void) | null = null
  constructor(public url: string) { FakeWebSocket.instances.push(this) }
  send(raw: string) { this.sent.push(JSON.parse(raw)) }
  close() {}
  open() { this.readyState = 1; this.onopen?.() }
  receive(msg: object) { this.onmessage?.({ data: JSON.stringify(msg) }) }
  sentOfType(type: string) { return this.sent.filter((m) => m.type === type) }
}

beforeEach(() => {
  xterm.instances.length = 0
  FakeWebSocket.instances = []
  vi.stubGlobal('WebSocket', FakeWebSocket)
  vi.stubGlobal('ResizeObserver', class { observe() {} disconnect() {} })
  vi.stubGlobal('IntersectionObserver', class { observe() {} disconnect() {} })
  vi.stubGlobal('requestAnimationFrame', (cb: FrameRequestCallback) => { cb(0); return 0 })
  // jsdom has no layout; the component skips fitting an element without height.
  vi.spyOn(HTMLElement.prototype, 'clientHeight', 'get').mockReturnValue(400)
})

afterEach(() => {
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
})

function setup() {
  const target = document.createElement('div')
  document.body.appendChild(target)
  const app = mount(Terminal, { target, props: { id: 't1', active: true, onGone: () => {} } }) as unknown as {
    isReplaying(): boolean
    sendKeys(data: string): boolean
  }
  flushSync()
  const ws = FakeWebSocket.instances[0]
  const term = xterm.instances[0]
  ws.open()
  return { target, app, ws, term }
}

it('should attach to its own terminal without creating one when the socket opens', async () => {
  const { app, ws } = setup()
  try {
    expect(ws.sentOfType('create')).toEqual([{ type: 'create', data: { id: 't1', attach_only: true } }])
  } finally {
    await unmount(app as never)
  }
})

it('should not send the answers xterm generates while parsing a replay, but send user input after it', async () => {
  const { app, ws, term } = setup()
  try {
    ws.receive({ type: 'output', data: '\x1b[c', replay: true })
    expect(term.writes).toHaveLength(1)
    // xterm answers the device-attributes query in the replay while parsing it.
    term.dataHandler!('\x1b[?1;2c')
    term.writes[0].cb!()
    expect(ws.sentOfType('input')).toEqual([])

    term.dataHandler!('ls\r')
    expect(ws.sentOfType('input')).toEqual([{ type: 'input', data: { id: 't1', data: 'ls\r' } }])
  } finally {
    await unmount(app as never)
  }
})

it('should still forward answers generated while parsing live output', async () => {
  const { app, ws, term } = setup()
  try {
    ws.receive({ type: 'output', data: '\x1b[c' })
    term.dataHandler!('\x1b[?1;2c')
    expect(ws.sentOfType('input')).toHaveLength(1)
  } finally {
    await unmount(app as never)
  }
})

it('should resize the terminal after taking it back with Zobraziť tu', async () => {
  const { target, app, ws } = setup()
  try {
    ws.receive({ type: 'taken', data: { id: 't1' } })
    flushSync()
    expect(target.textContent).toContain('Tento terminál je otvorený v inom okne.')
    const button = [...target.querySelectorAll('button')].find((b) => b.textContent?.trim() === 'Zobraziť tu')!
    button.click()
    expect(ws.sentOfType('create')).toHaveLength(2)
    ws.sent = []

    ws.receive({ type: 'create', data: { id: 't1', status: 'attached' } })
    flushSync()
    expect(ws.sentOfType('resize')).toEqual([{ type: 'resize', data: { id: 't1', rows: 24, cols: 80 } }])
  } finally {
    await unmount(app as never)
  }
})

it('should report replaying until the replayed chunk is parsed', async () => {
  const { app, ws, term } = setup()
  try {
    expect(app.isReplaying()).toBe(false)
    ws.receive({ type: 'output', data: 'old output', replay: true })
    expect(app.isReplaying()).toBe(true)
    term.writes[0].cb!()
    expect(app.isReplaying()).toBe(false)
  } finally {
    await unmount(app as never)
  }
})

it('should say whether sendKeys sent the data', async () => {
  const { app, ws } = setup()
  try {
    expect(app.sendKeys('\x1b[Z')).toBe(true)
    expect(ws.sentOfType('input')).toEqual([{ type: 'input', data: { id: 't1', data: '\x1b[Z' } }])
    ws.readyState = 3
    expect(app.sendKeys('\x1b[Z')).toBe(false)
    expect(ws.sentOfType('input')).toHaveLength(1)
  } finally {
    await unmount(app as never)
  }
})
