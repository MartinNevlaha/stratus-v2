// Helpers for files dropped on, or pasted into, a terminal.

// Quote a path for typing into a shell: unchanged when it only has safe
// characters, otherwise in single quotes with each ' written as '\''.
export function shellQuote(path: string): string {
  if (/^[A-Za-z0-9_\-./+,:@%]+$/.test(path)) return path
  return `'${path.replaceAll("'", "'\\''")}'`
}

// A file dropped outside a terminal would make the engine open it in place of
// the page. Cancel such drags unless a handler already took them. Runs in the
// bubbling phase and never stops propagation, so a terminal's own handlers
// (which run first) keep working. Returns the remover.
export function blockStrayFileDrops(win: Window): () => void {
  const block = (e: Event) => {
    const dt = (e as DragEvent).dataTransfer
    if (e.defaultPrevented || !dt || !Array.from(dt.types).includes('Files')) return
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
