import { APP_MSG } from '$lib/embed'

export interface ClipboardApi {
  read(): Promise<string>
  write(text: string): Promise<void>
}

/**
 * Serves the clipboard requests of a dashboard iframe (see $lib/embed) and keeps
 * voice mode on one terminal: a voice-on from one frame turns it off in all the
 * others. Only messages from a frame the page created, at that frame's own
 * origin, count.
 */
export async function handleFrameMessage(
  e: Pick<MessageEvent, 'data' | 'origin' | 'source'>,
  frames: Map<MessageEventSource, string>,
  clip: ClipboardApi,
): Promise<void> {
  const source = e.source
  if (!source) return
  const origin = frames.get(source)
  if (origin === undefined || origin !== e.origin) return
  const data = e.data as { type?: unknown; reqId?: unknown; text?: unknown } | null
  if (typeof data !== 'object' || data === null) return

  if (data.type === APP_MSG.clipboardRead && typeof data.reqId === 'string') {
    let text: string
    try {
      text = await clip.read()
    } catch {
      return // no reply: the dashboard's own timeout reports the failure
    }
    // Only iframe windows are ever registered in frames.
    ;(source as Window).postMessage({ type: APP_MSG.clipboardText, reqId: data.reqId, text }, origin)
  } else if (data.type === APP_MSG.voiceOn) {
    for (const [other, otherOrigin] of frames) {
      if (other !== source) (other as Window).postMessage({ type: APP_MSG.voiceOff }, otherOrigin)
    }
  } else if (data.type === APP_MSG.clipboardWrite && typeof data.text === 'string') {
    try {
      await clip.write(data.text)
    } catch (err) {
      console.warn('stratus-app: clipboard write failed', err)
    }
  }
}
