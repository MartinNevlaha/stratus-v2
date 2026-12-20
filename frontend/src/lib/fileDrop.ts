// Helpers for files dropped on, or pasted into, a terminal.

// Quote a path for typing into a shell: unchanged when it only has safe
// characters, otherwise in single quotes with each ' written as '\''.
export function shellQuote(path: string): string {
  if (/^[A-Za-z0-9_\-./+,:@%]+$/.test(path)) return path
  return `'${path.replaceAll("'", "'\\''")}'`
}

// Local file paths in a text/uri-list drop (RFC 2483). A GTK app dragging a
// file gives WebKitGTK only this list, never a File. Only file: URIs on this
// machine count; any line that cannot be parsed or decoded is skipped.
export function localPathsFromUriList(uriList: string): string[] {
  const paths: string[] = []
  for (const line of uriList.split(/\r?\n/)) {
    if (line === '' || line.startsWith('#')) continue
    try {
      const url = new URL(line)
      if (url.protocol !== 'file:' || (url.hostname !== '' && url.hostname !== 'localhost')) continue
      const path = decodeURIComponent(url.pathname)
      // A decoded control byte (%0D, %15, %1B …) would be typed raw into the
      // PTY and defeat the quoting: skip such a path.
      if (/[\x00-\x1f\x7f]/.test(path)) continue
      paths.push(path)
    } catch {
      // not a URL, or a broken %-sequence: not a path we can type
    }
  }
  return paths
}

// WebKitGTK blanks text/uri-list on a drop from a GTK app but keeps the file
// URI in text/html, as the text of an <a> (and its href when there is one).
// Reads it with DOMParser, which runs no script and loads nothing. Same rules
// as localPathsFromUriList; a path named twice is returned once.
export function localPathsFromHtml(html: string): string[] {
  if (!html) return []
  const doc = new DOMParser().parseFromString(html, 'text/html')
  const lines: string[] = []
  for (const a of Array.from(doc.querySelectorAll('a'))) {
    lines.push((a.getAttribute('href') ?? '').trim(), (a.textContent ?? '').trim())
  }
  return Array.from(new Set(localPathsFromUriList(lines.join('\n'))))
}

export function hasUriList(dt: { types: readonly string[] } | null | undefined): boolean {
  return !!dt && Array.from(dt.types).includes('text/uri-list')
}

// A file dropped outside a terminal would make the engine open it in place of
// the page. Cancel such drags unless a handler already took them. Runs in the
// bubbling phase and never stops propagation, so a terminal's own handlers
// (which run first) keep working. Returns the remover.
export function blockStrayFileDrops(win: Window): () => void {
  const block = (e: Event) => {
    const dt = (e as DragEvent).dataTransfer
    if (e.defaultPrevented || !dt || !(Array.from(dt.types).includes('Files') || hasUriList(dt))) return
    e.preventDefault()
    if (e.type === 'dragover') dt.dropEffect = 'none'
  }
  win.addEventListener('dragover', block)
  win.addEventListener('drop', block)
  return () => {
    win.removeEventListener('dragover', block)
    win.removeEventListener('drop', block)
  }
}
