// @vitest-environment jsdom
import { it, expect, vi, beforeEach, afterEach } from 'vitest'
import { mount, unmount, flushSync } from 'svelte'

const xterm = vi.hoisted(() => ({
  instances: [] as Array<{
    writes: Array<{ data: string; cb?: () => void }>
    dataHandler: ((d: string) => void) | null
    keyHandler: ((e: KeyboardEvent) => boolean) | null
    pasted: string[]
    options: Record<string, unknown>
    addons: object[]
  }>,
}))

vi.mock('@xterm/xterm', () => ({
  Terminal: class {
    rows = 24
    cols = 80
    writes: Array<{ data: string; cb?: () => void }> = []
    dataHandler: ((d: string) => void) | null = null
    keyHandler: ((e: KeyboardEvent) => boolean) | null = null
    pasted: string[] = []
    addons: object[] = []
    constructor(public options: Record<string, unknown>) { xterm.instances.push(this) }
    loadAddon(addon: object) { this.addons.push(addon) }
    open() {}
    onData(fn: (d: string) => void) { this.dataHandler = fn }
    onSelectionChange() { return { dispose() {} } }
    attachCustomKeyEventHandler(fn: (e: KeyboardEvent) => boolean) { this.keyHandler = fn }
    paste(text: string) { this.pasted.push(text) }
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

const api = vi.hoisted(() => ({ uploadTerminalFile: vi.fn() }))
vi.mock('$lib/api', async (importOriginal) => ({ ...(await importOriginal<object>()), uploadTerminalFile: api.uploadTerminalFile }))

const clip = vi.hoisted(() => ({ readClipboard: vi.fn() }))
const embed = vi.hoisted(() => ({ channel: null as object | null }))
vi.mock('$lib/embed', async (importOriginal) => ({
  ...(await importOriginal<object>()),
  readClipboard: clip.readClipboard,
  appChannel: () => embed.channel,
}))

import { UnicodeGraphemesAddon } from '@xterm/addon-unicode-graphemes'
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
  api.uploadTerminalFile.mockReset()
  clip.readClipboard.mockReset()
  embed.channel = null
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

it('should measure emoji the way Claude Code does, with the graphemes addon', async () => {
  const { app, term } = setup()
  try {
    expect(term.options.allowProposedApi).toBe(true)
    expect(term.addons.some((a) => a instanceof UnicodeGraphemesAddon)).toBe(true)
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

// jsdom has no DragEvent or DataTransfer.
function dropFiles(target: HTMLElement, files: File[]) {
  const e = new Event('drop', { bubbles: true, cancelable: true })
  Object.defineProperty(e, 'dataTransfer', { value: { types: ['Files'], files } })
  target.querySelector('.terminal-container')!.dispatchEvent(e)
  return e
}

function dropUriList(target: HTMLElement, list: string, html = '') {
  const e = new Event('drop', { bubbles: true, cancelable: true })
  const dataTransfer = {
    types: ['text/uri-list'],
    files: [],
    getData: (t: string) => (t === 'text/uri-list' ? list : t === 'text/html' ? html : ''),
  }
  Object.defineProperty(e, 'dataTransfer', { value: dataTransfer })
  target.querySelector('.terminal-container')!.dispatchEvent(e)
  return e
}

function dragOverUriList(target: HTMLElement) {
  const e = new Event('dragover', { bubbles: true, cancelable: true })
  Object.defineProperty(e, 'dataTransfer', { value: { types: ['text/uri-list', 'text/html'], files: [] } })
  target.querySelector('.terminal-container')!.dispatchEvent(e)
  return e
}

const settle = () => new Promise((r) => setTimeout(r, 0))

it('should upload dropped files and type their quoted paths', async () => {
  const { target, app, ws } = setup()
  try {
    api.uploadTerminalFile
      .mockResolvedValueOnce({ path: '/u/a/b.png', filename: 'b.png' })
      .mockResolvedValueOnce({ path: '/u/c/d e.pdf', filename: 'd e.pdf' })
    const a = new File(['a'], 'b.png', { type: 'image/png' })
    const b = new File(['b'], 'd e.pdf', { type: 'application/pdf' })
    const e = dropFiles(target, [a, b])
    expect(e.defaultPrevented).toBe(true)
    await vi.waitFor(() => expect(ws.sentOfType('input')).toHaveLength(1))
    expect(api.uploadTerminalFile.mock.calls.map((c) => c[1])).toEqual(['b.png', 'd e.pdf'])
    expect(ws.sentOfType('input')).toEqual([{ type: 'input', data: { id: 't1', data: "/u/a/b.png '/u/c/d e.pdf' " } }])
    flushSync()
    expect(target.textContent).toContain('Súbory: 2')
  } finally {
    await unmount(app as never)
  }
})

it('should type quoted local paths when a uri-list is dropped in the app window', () => {
  embed.channel = {}
  const fetchSpy = vi.fn()
  vi.stubGlobal('fetch', fetchSpy)
  const { target, app, ws } = setup()
  try {
    const e = dropUriList(
      target,
      "file:///home/u/My%20Pictures/sn%C3%ADmka%20%231.png\r\nfile:///tmp/it's.txt",
    )
    expect(e.defaultPrevented).toBe(true)
    expect(ws.sentOfType('input')).toEqual([
      { type: 'input', data: { id: 't1', data: "'/home/u/My Pictures/snímka #1.png' '/tmp/it'\\''s.txt' " } },
    ])
    flushSync()
    expect(target.textContent).toContain('Súbory: 2')
    expect(fetchSpy).not.toHaveBeenCalled()
    expect(api.uploadTerminalFile).not.toHaveBeenCalled()
  } finally {
    unmount(app as never)
  }
})

it('should name the file in the toast when one local file is dropped', () => {
  embed.channel = {}
  const { target, app, ws } = setup()
  try {
    dropUriList(target, 'file:///home/u/spec.pdf')
    expect(ws.sentOfType('input')[0].data.data).toBe('/home/u/spec.pdf ')
    flushSync()
    expect(target.textContent).toContain('Súbor: spec.pdf')
  } finally {
    unmount(app as never)
  }
})

it('should type the path from text/html when WebKit blanks the uri-list', () => {
  embed.channel = {}
  const { target, app, ws } = setup()
  try {
    const html = '<a style="caret-color: rgb(0, 0, 0);">file:///tmp/s/drop%20test%20%C4%BE%20%231.png</a>'
    const e = dropUriList(target, '', html)
    expect(e.defaultPrevented).toBe(true)
    expect(ws.sentOfType('input')).toEqual([
      { type: 'input', data: { id: 't1', data: "'/tmp/s/drop test ľ #1.png' " } },
    ])
    flushSync()
    expect(target.textContent).toContain('Súbor: drop test ľ #1.png')
  } finally {
    unmount(app as never)
  }
})

it('should type nothing when the text/html anchor is not a local file', () => {
  embed.channel = {}
  const { target, app, ws } = setup()
  try {
    dropUriList(target, '', '<a href="https://example.com/a.png">https://example.com/a.png</a>')
    expect(ws.sentOfType('input')).toEqual([])
    flushSync()
    expect(target.textContent).not.toContain('Súbor')
  } finally {
    unmount(app as never)
  }
})

it('should type nothing when the uri-list holds no local file', () => {
  embed.channel = {}
  const { target, app, ws } = setup()
  try {
    const e = dropUriList(target, 'https://example.com/a.png')
    expect(e.defaultPrevented).toBe(true)
    expect(ws.sentOfType('input')).toEqual([])
    flushSync()
    expect(target.textContent).not.toContain('Súbor')
  } finally {
    unmount(app as never)
  }
})

it('should accept a uri-list drag only in the app window', () => {
  const { target, app, ws } = setup()
  try {
    expect(dragOverUriList(target).defaultPrevented).toBe(false)
    dropUriList(target, 'file:///home/u/a.txt')
    expect(ws.sentOfType('input')).toEqual([])
  } finally {
    unmount(app as never)
  }
  embed.channel = {}
  const second = setup()
  try {
    expect(dragOverUriList(second.target).defaultPrevented).toBe(true)
  } finally {
    unmount(second.app as never)
  }
})

it('should type nothing when an upload fails', async () => {
  const { target, app, ws } = setup()
  try {
    api.uploadTerminalFile
      .mockResolvedValueOnce({ path: '/u/a/b.png', filename: 'b.png' })
      .mockRejectedValueOnce(new Error('Upload error: 413'))
    dropFiles(target, [new File(['a'], 'b.png'), new File(['b'], 'big.bin')])
    await vi.waitFor(() => expect(api.uploadTerminalFile).toHaveBeenCalledTimes(2))
    await settle()
    flushSync()
    expect(target.textContent).toContain('Nahranie zlyhalo: Upload error: 413')
    expect(ws.sentOfType('input')).toEqual([])
  } finally {
    await unmount(app as never)
  }
})

it('should say the file is too large when the server answers 413', async () => {
  const { target, app, ws } = setup()
  try {
    // uploadTerminalFile is mocked here; it rejects with the message the real one uses for 413.
    api.uploadTerminalFile.mockRejectedValueOnce(new Error('súbor je väčší ako 100 MB'))
    dropFiles(target, [new File(['x'], 'big.bin')])
    await vi.waitFor(() => expect(api.uploadTerminalFile).toHaveBeenCalledTimes(1))
    await settle()
    flushSync()
    expect(target.textContent).toContain('Nahranie zlyhalo: súbor je väčší ako 100 MB')
    expect(ws.sentOfType('input')).toEqual([])
  } finally {
    await unmount(app as never)
  }
})

it('should accept a dropped PDF', async () => {
  const { target, app, ws } = setup()
  try {
    api.uploadTerminalFile.mockResolvedValueOnce({ path: '/u/x/spec.pdf', filename: 'spec.pdf' })
    dropFiles(target, [new File(['%PDF'], 'spec.pdf', { type: 'application/pdf' })])
    await vi.waitFor(() => expect(ws.sentOfType('input')).toHaveLength(1))
    flushSync()
    expect(target.textContent).toContain('Súbor: spec.pdf')
    expect(target.textContent).not.toContain('Only image files')
    expect(ws.sentOfType('input')[0].data.data).toBe('/u/x/spec.pdf ')
  } finally {
    await unmount(app as never)
  }
})

it('should show Nahrávam… and ignore a second drop while an upload runs', async () => {
  const { target, app, ws } = setup()
  try {
    let finish!: (v: { path: string; filename: string }) => void
    api.uploadTerminalFile.mockReturnValueOnce(new Promise((r) => { finish = r }))
    dropFiles(target, [new File(['a'], 'a.txt')])
    flushSync()
    expect(target.textContent).toContain('Nahrávam…')
    dropFiles(target, [new File(['b'], 'b.txt')])
    expect(api.uploadTerminalFile).toHaveBeenCalledTimes(1)
    finish({ path: '/u/a/a.txt', filename: 'a.txt' })
    await vi.waitFor(() => expect(ws.sentOfType('input')).toHaveLength(1))
    flushSync()
    expect(target.textContent).not.toContain('Nahrávam…')
  } finally {
    await unmount(app as never)
  }
})

it('should upload a pasted image as paste.<subtype> and type its path', async () => {
  const { target, app, ws } = setup()
  try {
    api.uploadTerminalFile.mockResolvedValueOnce({ path: '/u/p/paste.png', filename: 'paste.png' })
    // The child stands in for xterm's textarea, whose own paste listener stops propagation.
    const textarea = document.createElement('textarea')
    const reachedXterm = vi.fn((e: Event) => e.stopPropagation())
    textarea.addEventListener('paste', reachedXterm)
    target.querySelector('.terminal-container')!.appendChild(textarea)

    const blob = new File(['img'], 'image.png', { type: 'image/png' })
    const e = new Event('paste', { bubbles: true, cancelable: true })
    Object.defineProperty(e, 'clipboardData', { value: { items: [{ type: 'image/png', getAsFile: () => blob }] } })
    textarea.dispatchEvent(e)
    await vi.waitFor(() => expect(ws.sentOfType('input')).toHaveLength(1))
    expect(api.uploadTerminalFile.mock.calls[0][1]).toBe('paste.png')
    expect(ws.sentOfType('input')[0].data.data).toBe('/u/p/paste.png ')
    expect(reachedXterm).not.toHaveBeenCalled()
  } finally {
    await unmount(app as never)
  }
})

it('should let a text paste reach xterm', async () => {
  const { target, app, ws } = setup()
  try {
    const textarea = document.createElement('textarea')
    const reachedXterm = vi.fn((e: Event) => e.stopPropagation())
    textarea.addEventListener('paste', reachedXterm)
    target.querySelector('.terminal-container')!.appendChild(textarea)

    const e = new Event('paste', { bubbles: true, cancelable: true })
    Object.defineProperty(e, 'clipboardData', { value: { items: [{ type: 'text/plain', getAsFile: () => null }] } })
    textarea.dispatchEvent(e)
    expect(reachedXterm).toHaveBeenCalledTimes(1)
    expect(e.defaultPrevented).toBe(false)
    expect(api.uploadTerminalFile).not.toHaveBeenCalled()
    expect(ws.sentOfType('input')).toEqual([])
  } finally {
    await unmount(app as never)
  }
})

// A paste shortcut reads the clipboard itself, but the browser may also run a native paste for the
// same key press; the text must reach the terminal once, whichever path wins.
// The shortcut's check of the native paste counter runs in a timer scheduled from the clipboard
// read's callback; one settle() can end before that timer is even scheduled.
const deferredCheck = async () => { await settle(); await settle() }

function pressPasteShortcut(term: { keyHandler: ((e: KeyboardEvent) => boolean) | null }) {
  const e = new KeyboardEvent('keydown', { key: 'V', ctrlKey: true, shiftKey: true })
  return term.keyHandler!(e)
}

function nativeTextPaste(target: HTMLElement) {
  const e = new Event('paste', { bubbles: true, cancelable: true })
  Object.defineProperty(e, 'clipboardData', { value: { items: [{ type: 'text/plain', getAsFile: () => null }] } })
  target.querySelector('.terminal-container')!.dispatchEvent(e)
}

it('should not paste again through the shortcut when a native paste already ran', async () => {
  const { target, app, ws, term } = setup()
  try {
    let read!: (text: string) => void
    clip.readClipboard.mockReturnValueOnce(new Promise<string>((r) => { read = r }))
    expect(pressPasteShortcut(term)).toBe(false)
    nativeTextPaste(target)
    read('hello')
    await deferredCheck()
    expect(term.pasted).toEqual([])
    expect(ws.sentOfType('input')).toEqual([])
  } finally {
    await unmount(app as never)
  }
})

it('should paste the clipboard text once through xterm when no native paste follows the shortcut', async () => {
  const { app, ws, term } = setup()
  try {
    clip.readClipboard.mockResolvedValueOnce('hello\nworld')
    pressPasteShortcut(term)
    await vi.waitFor(() => expect(term.pasted).toEqual(['hello\nworld']))
    expect(ws.sentOfType('input')).toEqual([])
  } finally {
    await unmount(app as never)
  }
})

it('should not paste an empty clipboard', async () => {
  const { app, term } = setup()
  try {
    clip.readClipboard.mockResolvedValueOnce('')
    pressPasteShortcut(term)
    await deferredCheck()
    expect(term.pasted).toEqual([])
  } finally {
    await unmount(app as never)
  }
})

it('should show Paste failed when the clipboard read fails and no native paste ran', async () => {
  const { target, app, term } = setup()
  try {
    clip.readClipboard.mockRejectedValueOnce(new Error('denied'))
    pressPasteShortcut(term)
    await deferredCheck()
    flushSync()
    expect(target.textContent).toContain('Paste failed')
  } finally {
    await unmount(app as never)
  }
})

it('should not show Paste failed when the clipboard read fails after a native paste', async () => {
  const { target, app, term } = setup()
  try {
    let fail!: (e: Error) => void
    clip.readClipboard.mockReturnValueOnce(new Promise<string>((_, rej) => { fail = rej }))
    pressPasteShortcut(term)
    nativeTextPaste(target)
    fail(new Error('denied'))
    await deferredCheck()
    flushSync()
    expect(target.textContent).not.toContain('Paste failed')
  } finally {
    await unmount(app as never)
  }
})

// WebKit settles readText() inside the keydown listener, so the read's callbacks run before the
// key press's own task fires the browser's paste event.
it('should not paste again when the clipboard read resolves before the native paste', async () => {
  const { target, app, ws, term } = setup()
  try {
    clip.readClipboard.mockResolvedValueOnce('hello')
    pressPasteShortcut(term)
    await Promise.resolve()
    await Promise.resolve()
    nativeTextPaste(target)
    await deferredCheck()
    expect(term.pasted).toEqual([])
    expect(ws.sentOfType('input')).toEqual([])
  } finally {
    await unmount(app as never)
  }
})

it('should not show Paste failed when the clipboard read rejects before the native paste', async () => {
  const { target, app, term } = setup()
  try {
    clip.readClipboard.mockRejectedValueOnce(new Error('denied'))
    pressPasteShortcut(term)
    await Promise.resolve()
    await Promise.resolve()
    nativeTextPaste(target)
    await deferredCheck()
    flushSync()
    expect(target.textContent).not.toContain('Paste failed')
  } finally {
    await unmount(app as never)
  }
})
