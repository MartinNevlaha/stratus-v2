// @vitest-environment jsdom
import { it, expect } from 'vitest'
import { Terminal } from '@xterm/xterm'
import { UnicodeGraphemesAddon } from '@xterm/addon-unicode-graphemes'

// Claude Code redraws only the cells it thinks changed, at columns it computes with
// Bun.stringWidth. When xterm gives a character another width, the redraws land in the
// wrong cells and stale characters stay on screen. These are Bun.stringWidth's widths
// (Claude Code 2.1.351, 2026-12-17); xterm's default Unicode 6 table gives each emoji 1.
const claudeCodeWidths: Array<[string, number]> = [
  ['📁 agentq-gen │ 🌿 codex/tyzden', 31], // the stratus status line
  ['⏱️ 11m', 6], // emoji with VS16
  ['⚠️', 2],
  ['✅', 2],
  ['👨‍👩‍👧', 2], // ZWJ sequence
  ['👍🏽', 2], // skin tone
  ['🇸🇰', 2],
  ['中', 2],
  ['⏺ ✻ ❯ ⎿ ※', 9],
  ['á', 1],
]

function cursorAfter(term: Terminal, text: string): Promise<number> {
  return new Promise((resolve) => term.write('\x1b[2J\x1b[H' + text, () => resolve(term.buffer.active.cursorX)))
}

it('should give every character the width Claude Code gives it when the graphemes addon is loaded', async () => {
  const term = new Terminal({ cols: 80, rows: 5, allowProposedApi: true })
  term.loadAddon(new UnicodeGraphemesAddon())
  try {
    for (const [text, width] of claudeCodeWidths) {
      expect({ text, width: await cursorAfter(term, text) }).toEqual({ text, width })
    }
  } finally {
    term.dispose()
  }
})
