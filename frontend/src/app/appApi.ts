// Client of the shell server (cmd/stratus-app/internal/shell). The page is
// opened as /?t=<token>; every request carries the token as a header.

export interface ProjectView {
  root: string
  name: string
  running: boolean
  starting: boolean
  error: string
  port: number
  version: string
  outdated: boolean
  working: number
  waiting: number
  failed: number
  sessions: unknown[]
}

export interface AppState {
  installed_version: string
  last_open: string
  stratus_missing: boolean
  projects: ProjectView[]
}

function token(): string {
  return new URLSearchParams(location.search).get('t') ?? ''
}

async function request(method: string, path: string, body?: unknown): Promise<Response> {
  const headers: Record<string, string> = { 'X-Stratus-App-Token': token() }
  if (body !== undefined) headers['Content-Type'] = 'application/json'
  const res = await fetch(path, { method, headers, body: body === undefined ? undefined : JSON.stringify(body) })
  if (!res.ok) {
    let msg = `HTTP ${res.status}`
    try {
      const j = (await res.json()) as { error?: unknown }
      if (typeof j.error === 'string' && j.error) msg = j.error
    } catch {
      // not JSON: keep the status text
    }
    throw new Error(msg)
  }
  return res
}

async function json<T>(method: string, path: string, body?: unknown): Promise<T> {
  const res = await request(method, path, body)
  return (await res.json()) as T
}

export function getState(): Promise<AppState> {
  return json<AppState>('GET', '/api/state')
}

/** Opens the state/focus event stream; returns a function that closes it. */
export function subscribe(
  onState: (s: AppState) => void,
  onFocus: (root: string, terminalId: string) => void,
): () => void {
  const es = new EventSource(`/api/events?t=${encodeURIComponent(token())}`)
  es.addEventListener('state', (e) => {
    onState(JSON.parse((e as MessageEvent<string>).data) as AppState)
  })
  es.addEventListener('focus', (e) => {
    const f = JSON.parse((e as MessageEvent<string>).data) as { root: string; terminal_id: string }
    onFocus(f.root, f.terminal_id)
  })
  return () => es.close()
}

export function openProject(root: string): Promise<{ port: number; url: string }> {
  return json('POST', '/api/projects/open', { root })
}

/** Shows the project's folder in the file manager. */
export async function openFolder(root: string): Promise<void> {
  await request('POST', '/api/projects/folder', { root })
}

export async function addProject(root: string): Promise<void> {
  await request('POST', '/api/projects', { root })
}

export async function removeProject(root: string): Promise<void> {
  await request('DELETE', `/api/projects?root=${encodeURIComponent(root)}`)
}

export async function listKnown(): Promise<{ root: string; name: string }[]> {
  const body = await json<{ projects: { root: string; name: string }[] }>('GET', '/api/known')
  return body.projects
}

/** The folder the user picked, or null when the dialog was cancelled. */
export async function pickFolder(): Promise<string | null> {
  const res = await request('POST', '/api/pick-folder')
  if (res.status === 204) return null
  return ((await res.json()) as { root: string }).root
}

export async function restartServer(root: string): Promise<void> {
  await request('POST', '/api/servers/restart', { root })
}

export async function readAppClipboard(): Promise<string> {
  return (await json<{ text: string }>('GET', '/api/clipboard')).text
}

export async function writeAppClipboard(text: string): Promise<void> {
  await request('POST', '/api/clipboard', { text })
}
