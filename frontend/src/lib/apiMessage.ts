// The API client reports a failed request as "<status> <body>"; this shows the body's
// "error" message when the body is JSON, and the text as it is otherwise.
export function messageOf(e: unknown): string {
  const text = e instanceof Error ? e.message : String(e)
  const m = text.match(/^\d{3} (\{.*\})\s*$/s)
  if (m) {
    try {
      const body = JSON.parse(m[1]) as { error?: unknown }
      if (typeof body.error === 'string') return body.error
    } catch {
      // not JSON: show the text as it is
    }
  }
  return text
}

// The "code" field of a failed request's JSON body ("<status> {...}"), or '' when there is none.
export function codeOf(e: unknown): string {
  const text = e instanceof Error ? e.message : String(e)
  const m = text.match(/^\d{3} (\{.*\})\s*$/s)
  if (m) {
    try {
      const body = JSON.parse(m[1]) as { code?: unknown }
      if (typeof body.code === 'string') return body.code
    } catch {
      // not JSON: no code
    }
  }
  return ''
}
