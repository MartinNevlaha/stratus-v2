// Stratus comms for OpenCode 2. A session becomes a peer with a prompt of the user, gets the
// Stratus MCP tools and holds a waking wait on the Stratus server: a message that arrives is
// put into the session, which wakes it when idle. `stratus init` and `stratus refresh`
// install this file; refresh leaves a copy you changed alone.
//
// OpenCode runs plugins in a shared background service, so the variables of a terminal do not
// reach this file: the port comes from .stratus.json. A worktree outside the project gets this
// file through the loader in OpenCode's own configuration (plugins/stratus-worktree). OpenCode
// unloads an idle project after an hour; the server then has it loaded again for a message.
import { existsSync, readFileSync } from "node:fs"
import { basename, dirname, join } from "node:path"
import { setTimeout as sleep } from "node:timers/promises"

const DEFAULT_PORT = 41777
const KEY_PREFIX = "opencode:"
const PROMPT_LIMIT_MS = 700 // a prompt of the user is never held longer
const REGISTER_LIMIT_MS = 10_000 // a slow registration goes on behind the prompt
const POLL_SECONDS = 50
const REQUEST_LIMIT_MS = (POLL_SECONDS + 20) * 1000
const RETRY_MS = 5000
const DELIVERY_TRIES = 3

// projectPort is the port of the nearest .stratus.json from directory up; undefined without one.
function projectPort(directory: string): number | undefined {
  for (let dir = directory; ; dir = dirname(dir)) {
    const file = join(dir, ".stratus.json")
    if (existsSync(file)) {
      try {
        const { port } = JSON.parse(readFileSync(file, "utf8"))
        if (Number.isInteger(port) && port > 0) return port
      } catch {
        // unreadable or broken: the default port
      }
      return DEFAULT_PORT
    }
    if (dirname(dir) === dir) return undefined
  }
}

export default {
  id: "stratus",
  async setup(ctx: any) {
    const directory: string = ctx.location.directory
    // A worktree elsewhere has no .stratus.json when git does not track it: ask the main checkout.
    const port = projectPort(directory) ?? projectPort(ctx.location.project.canonical)
    if (port === undefined) return
    const retryMs: number = ctx.options?.retryMs ?? RETRY_MS
    const closing = new AbortController() // aborted when the plugin unloads
    const intros = new Map<string, string>() // by session id
    const waiting = new Set<string>() // sessions that have a waiter
    const again = new Set<string>() // those that need a new one when it ends
    const left = new Set<string>() // sessions that moved to another location

    // request asks the Stratus server; the answer is read whole, so no connection stays open.
    async function request(path: string, limitMs: number, init?: object) {
      const signal = AbortSignal.any([closing.signal, AbortSignal.timeout(limitMs)])
      const response = await fetch(`http://127.0.0.1:${port}${path}`, { ...init, signal })
      return { status: response.status, ok: response.ok, body: await response.text() }
    }

    const pause = () => sleep(retryMs, undefined, { signal: closing.signal })

    // deliver puts a claimed message into the session; nothing else holds it any more, so
    // a plugin that unloads tries once more instead of pausing.
    async function deliver(sessionID: string, text: string) {
      for (let attempt = 1; attempt < DELIVERY_TRIES && !closing.signal.aborted; attempt++) {
        try {
          return await ctx.session.synthetic({ sessionID, text })
        } catch {
          await pause().catch(() => {}) // rejects when the plugin unloads
        }
      }
      await ctx.session.synthetic({ sessionID, text })
    }

    // wait holds the waking wait of a session until the server ends it or the plugin unloads.
    async function wait(sessionID: string) {
      const peer = encodeURIComponent(KEY_PREFIX + sessionID)
      const path = `/api/peers/${peer}/inbox/wait?wake=1&timeout_s=${POLL_SECONDS}`
      while (!closing.signal.aborted && !left.has(sessionID)) {
        let answer: any
        try {
          // No body: the server then notices a client that went away.
          const response = await request(path, REQUEST_LIMIT_MS, { method: "POST" })
          if (response.status === 404) return // unknown peer: the next prompt registers it
          if (response.ok) answer = JSON.parse(response.body)
        } catch {
          // no answer: the server is down or restarting
        }
        if (answer?.text) {
          // Known before the delivery: a session resumed after a reload had no prompt yet.
          if (answer.intro) intros.set(sessionID, answer.intro)
          try {
            await deliver(sessionID, answer.text)
          } catch {
            // Without a waiter the later messages stay in the inbox.
            console.error(`stratus: cannot deliver a message to session ${sessionID}; no longer waiting for it`)
            return
          }
        } else if (answer?.stopped) {
          return
        } else if (!answer?.timed_out) {
          await pause().catch(() => {}) // rejects when the plugin unloads
        }
      }
    }

    function startWaiter(sessionID: string) {
      if (closing.signal.aborted || waiting.has(sessionID)) return
      waiting.add(sessionID)
      void wait(sessionID).finally(() => {
        waiting.delete(sessionID)
        if (again.delete(sessionID) && !left.has(sessionID)) startWaiter(sessionID)
      })
    }

    // register makes a session a peer or updates its folder; userPrompt says the user wrote. It
    // returns the status of the answer.
    async function register(sessionID: string, userPrompt: boolean): Promise<number> {
      const response = await request("/api/peers", REGISTER_LIMIT_MS, {
        method: "POST",
        headers: { "content-type": "application/json" },
        body: JSON.stringify({
          session_key: KEY_PREFIX + sessionID,
          runtime: "opencode",
          project: basename(directory),
          project_root: directory,
          user_prompt: userPrompt,
        }),
      })
      if (response.ok) {
        intros.set(sessionID, JSON.parse(response.body).intro)
        startWaiter(sessionID)
      }
      return response.status
    }

    // prompted makes the session of a prompt of the user a peer; a subagent session is none.
    async function prompted(sessionID: string) {
      const session = await ctx.session.get({ sessionID })
      if (!session.parentID) await register(sessionID, true)
    }

    async function activePeers(): Promise<any[] | undefined> {
      try {
        const response = await request("/api/peers?active=1", REQUEST_LIMIT_MS)
        if (response.ok) return JSON.parse(response.body).peers
      } catch {
        // no answer: the server is down or restarting
      }
    }

    // resume restarts the waiters this location had before the plugin was loaded again. It
    // asks until Stratus answers, or idle sessions would wait for the user to write.
    async function resume() {
      let peers = await activePeers()
      while (!peers) {
        await pause() // rejects when the plugin unloads, which ends the resume
        peers = await activePeers()
      }
      for (const peer of peers) {
        if (peer.runtime !== "opencode") continue
        const sessionID = peer.session_key.slice(KEY_PREFIX.length)
        try {
          const session = await ctx.session.get({ sessionID })
          if (session.location?.directory !== directory) continue
          startWaiter(sessionID)
          // It moved here before this plugin was loaded, as into a new worktree.
          if (peer.project_root && peer.project_root !== directory) await register(sessionID, false)
        } catch {
          // OpenCode has no such session, or not yet
        }
      }
    }

    // adopt takes over a session that moved here, if it is a peer. It asks until Stratus answers:
    // the location the session left does not wait for it any more.
    async function adopt(sessionID: string) {
      // It came back at once: the waiter of the other location may be ending the one here.
      if (waiting.has(sessionID)) again.add(sessionID)
      while (!closing.signal.aborted && !left.has(sessionID)) {
        const peers = await activePeers()
        if (peers) {
          const known = peers.some((peer) => peer.session_key === KEY_PREFIX + sessionID)
          if (!known || left.has(sessionID)) return
          const status = await register(sessionID, false).catch(() => 0)
          if (status && status < 500) return // taken over, or refused for good
        }
        await pause()
      }
    }

    // follow hears of the sessions that move here, for example into a new worktree, and of those
    // that leave: both locations are told, and two waiters would keep stopping each other.
    async function follow() {
      const moves = ctx.event.subscribe({ types: ["session.moved"], signal: closing.signal })
      for await (const { data } of moves) {
        if (data.location.directory !== directory) {
          left.add(data.sessionID)
          continue
        }
        left.delete(data.sessionID)
        void adopt(data.sessionID).catch(() => {}) // pause rejects when the plugin unloads
      }
    }

    await ctx.mcp.transform((editor: any) => {
      editor.set("stratus", {
        type: "local",
        command: ["stratus", "mcp-serve", "--runtime", "opencode"],
        environment: { STRATUS_PORT: String(port) },
      })
    })

    await ctx.session.hook("prompt", async (event: any) => {
      const done = new AbortController()
      // Without Stratus the prompt goes on as if this plugin were not there.
      await Promise.race([
        prompted(event.sessionID).catch(() => {}),
        sleep(PROMPT_LIMIT_MS, undefined, { signal: done.signal }).catch(() => {}),
      ])
      done.abort()
    })

    await ctx.session.hook("context", (event: any) => {
      const intro = intros.get(event.sessionID)
      if (intro) event.system.push({ type: "text", text: intro })
    })

    void resume().catch(() => {}) // not awaited: the server must not hold OpenCode up
    void follow().catch(() => {})

    return () => closing.abort()
  },
}
