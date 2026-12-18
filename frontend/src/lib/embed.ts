// Bridge between the dashboard and the stratus-app window that shows it in an
// iframe. The app answers clipboard requests (the embedded page's own Clipboard
// API can be refused) and asks the dashboard to show a terminal. Outside the app
// (window === window.parent) there is no channel and everything behaves as before.

export const APP_MSG = {
  showTerminal: 'stratus-app:show-terminal',
  clipboardRead: 'stratus-app:clipboard-read',
  clipboardText: 'stratus-app:clipboard-text',
  clipboardWrite: 'stratus-app:clipboard-write',
  voiceOn: 'stratus-app:voice-on',
  voiceOff: 'stratus-app:voice-off',
} as const

export type ChannelWindow = {
  parent: { postMessage(message: unknown, targetOrigin: string): void }
  addEventListener(type: 'message', fn: (e: MessageEvent) => void): void
  removeEventListener(type: 'message', fn: (e: MessageEvent) => void): void
}

export interface AppChannel {
  requestClipboard(): Promise<string>
  writeClipboard(text: string): void
  onShowTerminal(cb: (id: string) => void): () => void
  /** Tells the app this dashboard turned voice mode on; the app turns it off in the other projects. */
  voiceOn(): void
  /** Called when the app asks this dashboard to turn voice mode off. */
  onVoiceOff(cb: () => void): () => void
}

const CLIPBOARD_TIMEOUT_MS = 3000

/** True for exactly `http://127.0.0.1:<port>` or `http://localhost:<port>`. */
export function isLoopbackOrigin(origin: string): boolean {
  const m = /^http:\/\/(?:127\.0\.0\.1|localhost):(\d{1,5})$/.exec(origin)
  if (!m) return false
  const port = Number(m[1])
  return port >= 1 && port <= 65535
}

export function createAppChannel(win: ChannelWindow, parentOrigin: string | null): AppChannel | null {
  if (parentOrigin === null || !isLoopbackOrigin(parentOrigin)) return null

  const pending = new Map<string, (text: string) => void>()
  const showTerminalListeners = new Set<(id: string) => void>()
  const voiceOffListeners = new Set<() => void>()
  let nextReq = 0

  win.addEventListener('message', (e) => {
    if (e.origin !== parentOrigin || e.source !== win.parent) return
    const data = e.data as { type?: unknown; reqId?: unknown; text?: unknown; id?: unknown } | null
    if (typeof data !== 'object' || data === null) return
    if (data.type === APP_MSG.clipboardText && typeof data.reqId === 'string' && typeof data.text === 'string') {
      const settle = pending.get(data.reqId)
      if (settle) settle(data.text)
    } else if (data.type === APP_MSG.showTerminal && typeof data.id === 'string') {
      for (const cb of [...showTerminalListeners]) cb(data.id)
    } else if (data.type === APP_MSG.voiceOff) {
      for (const cb of [...voiceOffListeners]) cb()
    }
  })

  return {
    requestClipboard() {
      return new Promise<string>((resolve, reject) => {
        const reqId = `clip-${++nextReq}`
        const timer = setTimeout(() => {
          pending.delete(reqId)
          reject(new Error('clipboard request timed out'))
        }, CLIPBOARD_TIMEOUT_MS)
        pending.set(reqId, (text) => {
          clearTimeout(timer)
          pending.delete(reqId)
          resolve(text)
        })
        win.parent.postMessage({ type: APP_MSG.clipboardRead, reqId }, parentOrigin)
      })
    },
    writeClipboard(text) {
      win.parent.postMessage({ type: APP_MSG.clipboardWrite, text }, parentOrigin)
    },
    onShowTerminal(cb) {
      showTerminalListeners.add(cb)
      return () => { showTerminalListeners.delete(cb) }
    },
    voiceOn() {
      win.parent.postMessage({ type: APP_MSG.voiceOn }, parentOrigin)
    },
    onVoiceOff(cb) {
      voiceOffListeners.add(cb)
      return () => { voiceOffListeners.delete(cb) }
    },
  }
}

let memo: { channel: AppChannel | null } | null = null

/** The channel to the embedding app, or null in a normal browser tab. */
export function appChannel(): AppChannel | null {
  if (memo) return memo.channel
  const embedded = window !== window.parent
  const origin = embedded ? (window.location.ancestorOrigins?.[0] ?? null) : null
  memo = { channel: createAppChannel(window, origin) }
  return memo.channel
}

function browserClipboard(): Clipboard | undefined {
  return typeof navigator !== 'undefined' ? navigator.clipboard : undefined
}

/** Reads the clipboard; when the page may not, asks the app. Rethrows without an app. */
export async function readClipboard(
  clip: Pick<Clipboard, 'readText'> | undefined = browserClipboard(),
  channel: AppChannel | null = appChannel(),
): Promise<string> {
  try {
    if (!clip) throw new Error('Clipboard API unavailable')
    return await clip.readText()
  } catch (err) {
    if (!channel) throw err
    return channel.requestClipboard()
  }
}

/** Writes the clipboard; when the page may not, hands the text to the app. Rethrows without an app. */
export async function writeClipboard(
  text: string,
  clip: Pick<Clipboard, 'writeText'> | undefined = browserClipboard(),
  channel: AppChannel | null = appChannel(),
): Promise<void> {
  try {
    if (!clip) throw new Error('Clipboard API unavailable')
    await clip.writeText(text)
  } catch (err) {
    if (!channel) throw err
    channel.writeClipboard(text)
  }
}
