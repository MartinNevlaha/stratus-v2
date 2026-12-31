// Stratus comms in git worktrees. OpenCode looks for plugins in the folder of a session and those
// above it, so a worktree elsewhere lacks the Stratus plugin of its project, unless git tracks it.
// This file runs the one of the main checkout there and does nothing anywhere else. `stratus init`
// and `stratus refresh` install it; they leave a copy you changed alone.
import { existsSync, statSync } from "node:fs"
import { dirname, join } from "node:path"
import { pathToFileURL } from "node:url"

const PLUGIN = join(".opencode", "plugins", "stratus", "index.ts")

// found says whether OpenCode finds the plugin itself, in directory or above it.
function found(directory: string): boolean {
  for (let dir = directory; ; dir = dirname(dir)) {
    if (existsSync(join(dir, PLUGIN))) return true
    if (dirname(dir) === dir) return false
  }
}

export default {
  id: "stratus-worktree", // OpenCode refuses a second plugin with the id "stratus"
  async setup(ctx: any) {
    const file = join(ctx.location.project.canonical, PLUGIN)
    if (found(ctx.location.directory) || !existsSync(file)) return
    // The time makes a refreshed plugin a new module.
    const { default: plugin } = await import(`${pathToFileURL(file).href}?v=${statSync(file).mtimeMs}`)
    return plugin.setup(ctx)
  },
}
