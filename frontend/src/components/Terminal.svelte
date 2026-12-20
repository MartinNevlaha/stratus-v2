<script lang="ts">
  import { onMount, onDestroy } from 'svelte'
  import { Terminal } from '@xterm/xterm'
  import { FitAddon } from '@xterm/addon-fit'
  import { UnicodeGraphemesAddon } from '@xterm/addon-unicode-graphemes'
  import '@xterm/xterm/css/xterm.css'
  import SttButton from './SttButton.svelte'
  import ImageUploadToast from './ImageUploadToast.svelte'
  import { uploadTerminalFile } from '$lib/api'
  import { shellQuote, hasUriList, localPathsFromUriList, localPathsFromHtml } from '$lib/fileDrop'
  import { appState } from '$lib/store'
  import { sanitizeTerminalPayload } from '$lib/ui'
  import { readClipboard, writeClipboard, appChannel } from '$lib/embed'

  // The server owns the terminal; this component only attaches to it. The id
  // never changes during the component's life (the parent keys on it), so the
  // one WebSocket stays bound to it: switching ids on an open connection would
  // make the server tear down the previous terminal.
  let { id, active, onGone }: { id: string; active: boolean; onGone: () => void } = $props()

  let container: HTMLDivElement
  let term: Terminal
  let fitAddon: FitAddon
  let ws: WebSocket | null = null
  // Another window attached this terminal; ours is read-only until the user takes it back.
  let taken = $state(false)
  let destroyed = false
  // Replayed scrollback can contain terminal queries (device attributes, colours,
  // cursor position). xterm answers them through onData; those answers belong to
  // the past and must not be typed into the live shell or Claude session.
  let replaying = 0
  let gone = false
  let reconnectTimer: ReturnType<typeof setTimeout> | null = null
  let connected = $state(false)
  let error = $state<string | null>(null)

  // Auto-scroll: follow output unless the user has manually scrolled up.
  let autoScroll = true

  // Image upload state
  let uploading = $state(false)
  let dragOver = $state(false)
  let toastMessage = $state<string | null>(null)
  let hasSelection = $state(false)
  let copyStatus = $state<string | null>(null)

  let fitTimer: ReturnType<typeof setTimeout> | null = null
  let copyStatusTimer: ReturnType<typeof setTimeout> | null = null

  // Only the visible terminal takes a prefill; the others leave it for it.
  $effect(() => {
    if (!active) return
    const text = appState.pendingTerminalInput
    if (!text) return
    if (!canSend()) return
    const safe = sanitizeTerminalPayload(text)
    try {
      send('input', { id, data: safe })
      term?.focus()
    } catch (e) {
      if (e instanceof Error) console.error('terminal prefill send failed:', e.message)
    }
    appState.pendingTerminalInput = null
  })

  // Becoming visible: the container just got its size, so fit and take focus.
  $effect(() => {
    if (!active) return
    requestAnimationFrame(() => {
      fitAndNotify()
      term?.focus()
    })
  })

  // Whether input reaches the terminal: an open socket that still owns it.
  export function canSend(): boolean {
    return ws?.readyState === WebSocket.OPEN && !taken
  }

  // Sends only on an open socket that still owns the terminal.
  function send(type: string, data: object): void {
    if (canSend()) ws!.send(JSON.stringify({ type, data }))
  }

  // Raw input for the parent (the mode switch sends Shift+Tab); not sanitized.
  // Returns whether the data was sent (false: socket not open, or another window has the terminal).
  export function sendKeys(data: string): boolean {
    if (!canSend()) return false
    send('input', { id, data })
    return true
  }

  // True while a replayed chunk of scrollback is still being parsed: the screen is not current yet.
  export function isReplaying(): boolean {
    return replaying > 0
  }

  // Rows of the live screen (the bottom of the buffer, wherever the user has scrolled to),
  // read to see whether a question or permission prompt is open.
  export function visibleLines(): string[] {
    if (!term) return []
    const buffer = term.buffer.active
    const lines: string[] = []
    for (let y = buffer.baseY; y < buffer.baseY + term.rows; y++) {
      lines.push(buffer.getLine(y)?.translateToString(true) ?? '')
    }
    return lines
  }

  function fitAndNotify() {
    if (!fitAddon || !container || container.clientHeight === 0) return
    fitAddon.fit()
    // Force xterm to re-render all visible rows — fixes garbled glyphs
    // that occur when the container is resized rapidly (e.g. popup overlay).
    term.refresh(0, term.rows - 1)
    send('resize', { id, rows: term.rows, cols: term.cols })
  }

  // Debounced fit: absorbs rapid resize events (popups, split drag)
  // so xterm only reflows once after the layout settles.
  function debouncedFit() {
    if (fitTimer) clearTimeout(fitTimer)
    fitTimer = setTimeout(() => fitAndNotify(), 80)
  }

  // Upload the files one after another, then type their quoted paths into the
  // terminal. If any upload fails nothing is typed.
  async function handleFileUpload(files: Array<{ file: Blob; name: string }>) {
    if (uploading || files.length === 0) return
    uploading = true
    try {
      const stored: Array<{ path: string; filename: string }> = []
      for (const f of files) stored.push(await uploadTerminalFile(f.file, f.name))
      if (canSend()) {
        autoScroll = true
        send('input', { id, data: stored.map((r) => shellQuote(r.path)).join(' ') + ' ' })
      }
      toastMessage = stored.length === 1 ? `Súbor: ${stored[0].filename}` : `Súbory: ${stored.length}`
    } catch (e) {
      toastMessage = `Nahranie zlyhalo: ${e instanceof Error ? e.message : 'unknown error'}`
    } finally {
      uploading = false
    }
  }

  function showCopyStatus(message: string) {
    copyStatus = message
    if (copyStatusTimer) clearTimeout(copyStatusTimer)
    copyStatusTimer = setTimeout(() => {
      copyStatus = null
      copyStatusTimer = null
    }, 1400)
  }

  function fallbackCopyText(text: string): boolean {
    const textarea = document.createElement('textarea')
    textarea.value = text
    textarea.setAttribute('readonly', '')
    textarea.style.position = 'fixed'
    textarea.style.left = '-9999px'
    textarea.style.top = '0'
    document.body.appendChild(textarea)
    textarea.select()
    try {
      return document.execCommand('copy')
    } finally {
      document.body.removeChild(textarea)
    }
  }

  async function copySelection() {
    const selection = term?.getSelection()
    if (!selection) {
      showCopyStatus('No selection')
      return false
    }

    try {
      await writeClipboard(selection)
      showCopyStatus('Copied')
      return true
    } catch {
      if (fallbackCopyText(selection)) {
        showCopyStatus('Copied')
        return true
      }
      showCopyStatus('Copy failed')
      return false
    }
  }

  async function copyAll() {
    if (!term) return
    const previous = term.getSelection()
    term.selectAll()
    const copied = await copySelection()
    term.clearSelection()
    if (!copied && previous) showCopyStatus('Copy failed')
  }

  onMount(() => {
    term = new Terminal({
      theme: {
        background: '#0d1117',
        foreground: '#c9d1d9',
        cursor: '#58a6ff',
        selectionBackground: '#264f78',
      },
      fontFamily: '"JetBrains Mono", "Fira Code", monospace',
      fontSize: 14,
      cursorBlink: true,
      scrollback: 5000,
      // TUIs such as Claude Code enable mouse reporting (DECSET ?1002/?1003/
      // ?1006), which makes xterm forward drags to the app instead of selecting.
      // xterm's escape hatch is Shift+drag on Linux/Windows, Alt+drag on macOS —
      // but the macOS one is opt-in.
      macOptionClickForcesSelection: true,
      // The graphemes addon below uses the proposed unicode API.
      allowProposedApi: true,
    })

    fitAddon = new FitAddon()
    term.loadAddon(fitAddon)
    // Claude Code lays out its screen with emoji two columns wide (📁, ✅, ⏱️, 👨‍👩‍👧).
    // xterm's default Unicode 6 table makes them one column, so Claude Code's redraws
    // land in the wrong cells and leave stale characters behind. Measure them alike.
    term.loadAddon(new UnicodeGraphemesAddon())
    term.open(container)
    // Double rAF: first frame lets the browser finish the current render
    // cycle, second frame ensures the flex layout has fully settled and the
    // container has its final pixel dimensions before xterm calculates cols.
    requestAnimationFrame(() => requestAnimationFrame(() => fitAndNotify()))

    // Track user scroll position: disable auto-scroll when they scroll up,
    // re-enable when they reach the bottom again.
    const viewport = container.querySelector('.xterm-viewport') as HTMLElement | null
    const onViewportScroll = () => {
      if (!viewport) return
      const distanceFromBottom = viewport.scrollHeight - viewport.scrollTop - viewport.clientHeight
      autoScroll = distanceFromBottom < 32
    }
    viewport?.addEventListener('scroll', onViewportScroll, { passive: true })

    connectWS()

    // Resize handler — debounced refit whenever the container size changes.
    const resizeObs = new ResizeObserver(() => debouncedFit())
    resizeObs.observe(container)

    // Visibility handler — ResizeObserver does NOT fire when an ancestor
    // toggles display:none ↔ display:flex (the split-view does this on tab
    // switch). IntersectionObserver reliably detects when the container
    // re-enters the viewport and we can re-fit at the correct dimensions.
    const visObs = new IntersectionObserver((entries) => {
      if (entries[0]?.isIntersecting) {
        requestAnimationFrame(() => fitAndNotify())
      }
    })
    visObs.observe(container)

    // Window focus handler — when a popup overlay (e.g. Claude Code permission
    // dialog) appears and disappears, the terminal may have garbled glyphs.
    // Force a clean re-render when the window regains focus.
    const onFocus = () => requestAnimationFrame(() => fitAndNotify())
    window.addEventListener('focus', onFocus)

    // Send input to server. Re-enable auto-scroll on user input so they
    // always see the response to what they typed.
    term.onData((data) => {
      if (replaying > 0) return
      if (canSend()) {
        autoScroll = true
        send('input', { id, data })
      }
    })

    // Clipboard support. xterm selection is not DOM selection, so browser copy
    // events must write the terminal selection explicitly. Plain Ctrl+C is left
    // for the shell as SIGINT; Shift+drag can force local selection inside TUIs.
    const writeSelectionToClipboardEvent = (e: ClipboardEvent) => {
      const selection = term.getSelection()
      if (!selection) return false
      e.clipboardData?.setData('text/plain', selection)
      e.preventDefault()
      return true
    }

    const selectionDisposable = term.onSelectionChange(() => {
      hasSelection = term.hasSelection()
    })

    const onCopy = (e: ClipboardEvent) => {
      writeSelectionToClipboardEvent(e)
    }
    container.addEventListener('copy', onCopy)

    // Explicit shortcuts. Ctrl+Shift+C is deliberately NOT used: Chrome reserves
    // it for Inspect Element and the page cannot preventDefault it. Copy is bound
    // to Ctrl+Insert, Ctrl+Alt+C, and Ctrl+C-with-a-selection (the selection is
    // cleared afterwards so the next Ctrl+C reaches the shell as SIGINT).
    // Returning false stops xterm from forwarding the key to the shell.
    // Shift+Insert and Ctrl+Shift+V also trigger the browser's own paste, which xterm
    // sends bracketed through onData. Count native paste events: when one arrives after the
    // shortcut, the browser already pasted and the read result is dropped; otherwise the text
    // goes through term.paste (bracketed, LF turned into CR). The check waits for a later
    // task: WebKit settles the read inside the keydown listener, so its callbacks run before
    // the key press's own task fires the paste event, which would not be counted yet.
    let nativePastes = 0
    const pasteFromClipboard = () => {
      const before = nativePastes
      readClipboard().then(
        (text) => setTimeout(() => {
          if (nativePastes === before && text) {
            autoScroll = true
            term.paste(text)
          }
        }),
        () => setTimeout(() => {
          if (nativePastes === before) showCopyStatus('Paste failed')
        }),
      )
    }

    term.attachCustomKeyEventHandler((e) => {
      if (e.type !== 'keydown') return true
      const isC = e.key === 'C' || e.key === 'c'
      const isV = e.key === 'V' || e.key === 'v'

      // Copy: Ctrl+Insert (classic), Ctrl+Alt+C, Cmd+C on macOS.
      if ((e.ctrlKey && e.key === 'Insert') ||
          (e.ctrlKey && e.altKey && !e.shiftKey && isC) ||
          (e.metaKey && !e.ctrlKey && !e.altKey && isC)) {
        copySelection()
        return false
      }

      // Ctrl+C copies when something is selected, otherwise falls through to
      // the shell as SIGINT.
      if (e.ctrlKey && !e.shiftKey && !e.altKey && !e.metaKey && isC && term.hasSelection()) {
        copySelection().then(() => term.clearSelection())
        return false
      }

      // Paste: Shift+Insert (classic), Ctrl+Shift+V, Ctrl+Alt+V.
      if ((e.shiftKey && e.key === 'Insert') ||
          (e.ctrlKey && e.shiftKey && isV) ||
          (e.ctrlKey && e.altKey && !e.shiftKey && isV)) {
        pasteFromClipboard()
        return false
      }
      return true
    })

    // Intercept clipboard paste containing images.
    // Text paste falls through to xterm's native handler. Capture phase: xterm's
    // own paste listener stops propagation at its textarea, below this container.
    const onPaste = async (e: ClipboardEvent) => {
      nativePastes++
      const items = e.clipboardData?.items
      if (!items) return
      for (const item of items) {
        if (item.type.startsWith('image/')) {
          e.preventDefault()
          e.stopPropagation()
          const blob = item.getAsFile()
          if (blob) {
            const ext = item.type.split('/')[1] || 'png'
            await handleFileUpload([{ file: blob, name: `paste.${ext}` }])
          }
          return
        }
      }
    }
    container.addEventListener('paste', onPaste, true)

    // Drag-and-drop of files of any type.
    const onDragOver = (e: DragEvent) => {
      // In the app window a file dragged from another app arrives only as a
      // text/uri-list (no File), so its path is typed instead of uploaded.
      if (e.dataTransfer?.types.includes('Files') || (appChannel() !== null && hasUriList(e.dataTransfer))) {
        e.preventDefault()
        dragOver = true
      }
    }
    const onDragLeave = (e: DragEvent) => {
      if (e.currentTarget === e.target || !container.contains(e.relatedTarget as Node)) {
        dragOver = false
      }
    }
    const onDrop = async (e: DragEvent) => {
      e.preventDefault()
      dragOver = false
      const files = e.dataTransfer?.files
      if (files?.length) {
        await handleFileUpload(Array.from(files, (file) => ({ file, name: file.name })))
        return
      }
      if (appChannel() === null || !hasUriList(e.dataTransfer)) return
      let paths = localPathsFromUriList(e.dataTransfer!.getData('text/uri-list'))
      // WebKitGTK blanks the list; the file URI is left in the text/html.
      if (paths.length === 0) paths = localPathsFromHtml(e.dataTransfer!.getData('text/html'))
      if (paths.length === 0) return
      if (canSend()) {
        autoScroll = true
        send('input', { id, data: paths.map(shellQuote).join(' ') + ' ' })
      }
      toastMessage = paths.length === 1 ? `Súbor: ${paths[0].split('/').pop()}` : `Súbory: ${paths.length}`
    }
    container.addEventListener('dragover', onDragOver)
    container.addEventListener('dragleave', onDragLeave)
    container.addEventListener('drop', onDrop)

    return () => {
      resizeObs.disconnect()
      visObs.disconnect()
      viewport?.removeEventListener('scroll', onViewportScroll)
      selectionDisposable.dispose()
      window.removeEventListener('focus', onFocus)
      container.removeEventListener('copy', onCopy)
      container.removeEventListener('paste', onPaste, true)
      container.removeEventListener('dragover', onDragOver)
      container.removeEventListener('dragleave', onDragLeave)
      container.removeEventListener('drop', onDrop)
      if (fitTimer) clearTimeout(fitTimer)
      if (copyStatusTimer) clearTimeout(copyStatusTimer)
    }
  })

  onDestroy(() => {
    destroyed = true
    if (reconnectTimer) clearTimeout(reconnectTimer)
    ws?.close()
    term?.dispose()
  })

  function handleTranscript(text: string) {
    send('input', { id, data: text })
  }

  function attach() {
    ws?.send(JSON.stringify({ type: 'create', data: { id, attach_only: true } }))
  }

  function connectWS() {
    const proto = window.location.protocol === 'https:' ? 'wss:' : 'ws:'
    ws = new WebSocket(`${proto}//${window.location.host}/api/terminal/ws`)

    ws.onopen = () => {
      connected = true
      error = null
      // Attach to the terminal the server already owns; never create one here.
      // A reconnect while another window holds it must not steal it back.
      if (!taken) attach()
      // The PTY starts without a window size and the initial fit ran before the
      // socket was open, so its resize was never sent. Without it the shell
      // wraps at a different width than xterm and redraws land on wrong cells.
      fitAndNotify()
    }

    ws.onmessage = (e) => {
      const msg = JSON.parse(e.data)
      switch (msg.type) {
        case 'output':
          if (msg.replay) {
            replaying++
            term.write(msg.data as string, () => {
              replaying--
              if (autoScroll) term.scrollToBottom()
            })
          } else {
            term.write(msg.data as string, () => { if (autoScroll) term.scrollToBottom() })
          }
          break
        case 'exit':
          term.writeln('\r\n\x1b[33m[session ended]\x1b[0m')
          connected = false
          break
        case 'error':
          term.writeln(`\r\n\x1b[31m[error: ${msg.data}]\x1b[0m`)
          break
        case 'create':
          taken = false
          // Resizes were suppressed while taken; the PTY still has the other
          // window's size.
          fitAndNotify()
          // The server replays its scrollback next; drop what is already shown.
          term.reset()
          break
        case 'taken':
          taken = true
          break
        case 'gone':
          gone = true
          onGone()
          break
      }
    }

    ws.onclose = () => {
      connected = false
      if (destroyed || gone) return
      reconnectTimer = setTimeout(() => connectWS(), 3000)
    }

    ws.onerror = () => {
      error = 'WebSocket connection failed'
    }
  }
</script>

<div class="terminal-wrapper">
  <div class="terminal-header">
    <span class="title">Terminal</span>
    <span class="status" class:connected>
      {connected ? '● Connected' : '○ Disconnected'}
    </span>
    {#if uploading}
      <span class="upload-status">Nahrávam…</span>
    {/if}
    {#if error}
      <span class="error">{error}</span>
    {/if}
    <span class="copy-hint">Shift+drag to select · Ctrl+Insert to copy</span>
    {#if copyStatus}
      <span class:copy-error={copyStatus === 'Copy failed'} class="copy-status">{copyStatus}</span>
    {/if}
    <button class="copy-btn" disabled={!hasSelection} onclick={() => copySelection()} title="Copy terminal selection (Ctrl+Insert / Ctrl+Alt+C)">
      Copy
    </button>
    <button class="copy-btn" onclick={() => copyAll()} title="Copy the entire scrollback buffer">
      Copy all
    </button>
    <div class="stt-slot">
      <SttButton onTranscript={handleTranscript} />
    </div>
  </div>
  <div class="terminal-container" bind:this={container}>
    {#if dragOver}
      <div class="drag-overlay">
        <div class="drag-overlay-content">
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
            <rect x="3" y="3" width="18" height="18" rx="2" ry="2"/>
            <circle cx="8.5" cy="8.5" r="1.5"/>
            <polyline points="21 15 16 10 5 21"/>
          </svg>
          <span>Pusti súbory sem</span>
        </div>
      </div>
    {/if}
  </div>

  {#if taken}
    <div class="taken-overlay" role="alert">
      <span>Tento terminál je otvorený v inom okne.</span>
      <button class="copy-btn" onclick={attach}>Zobraziť tu</button>
    </div>
  {/if}

  {#if toastMessage}
    <ImageUploadToast message={toastMessage} onDismiss={() => (toastMessage = null)} />
  {/if}
</div>

<style>
  .terminal-wrapper {
    position: relative;
    display: flex;
    flex-direction: column;
    flex: 1;
    min-height: 0;
    background: #0d1117;
    border-radius: 6px;
    overflow: hidden;
  }

  .terminal-header {
    display: flex;
    align-items: center;
    gap: 12px;
    padding: 8px 12px;
    background: #161b22;
    border-bottom: 1px solid #30363d;
    font-size: 12px;
    color: #8b949e;
  }

  .title {
    font-weight: 600;
    color: #c9d1d9;
  }

  .status { color: #8b949e; }
  .status.connected { color: #3fb950; }
  .error { color: #f85149; }
  .upload-status { color: #58a6ff; }

  .copy-hint {
    color: #6e7681;
    margin-left: auto;
  }

  .copy-status {
    color: #3fb950;
    font-weight: 600;
  }

  .copy-status.copy-error {
    color: #f85149;
  }

  .copy-btn {
    border: 1px solid #30363d;
    background: #21262d;
    color: #c9d1d9;
    border-radius: 4px;
    padding: 3px 8px;
    font-size: 12px;
    cursor: pointer;
  }

  .copy-btn:hover:not(:disabled) {
    border-color: #58a6ff;
    color: #f0f6fc;
  }

  .copy-btn:disabled {
    cursor: not-allowed;
    opacity: 0.45;
  }

  .taken-overlay {
    position: absolute;
    inset: 0;
    z-index: 10;
    display: flex;
    flex-direction: column;
    align-items: center;
    justify-content: center;
    gap: 12px;
    background: rgba(13, 17, 23, 0.92);
    color: #c9d1d9;
    font-size: 14px;
  }

  .stt-slot {
    display: flex;
    align-items: center;
  }

  /* content-box: the fit addon sizes xterm from this element's computed height,
     which with the global border-box includes the padding, so at some window
     heights it fitted one row too many and the bottom row was cut off. */
  .terminal-container {
    box-sizing: content-box;
    flex: 1;
    min-height: 0;
    overflow: hidden;
    padding: 4px;
    position: relative;
  }

  .drag-overlay {
    position: absolute;
    inset: 0;
    background: rgba(56, 139, 253, 0.1);
    border: 2px dashed #58a6ff;
    border-radius: 4px;
    display: flex;
    align-items: center;
    justify-content: center;
    z-index: 5;
    pointer-events: none;
  }

  .drag-overlay-content {
    display: flex;
    flex-direction: column;
    align-items: center;
    gap: 8px;
    color: #58a6ff;
    font-size: 14px;
  }

  .drag-overlay-content svg {
    width: 32px;
    height: 32px;
  }

  :global(.terminal-container .xterm) {
    height: 100%;
  }

  :global(.terminal-container .xterm-viewport) {
    overflow-y: scroll !important;
  }
</style>
