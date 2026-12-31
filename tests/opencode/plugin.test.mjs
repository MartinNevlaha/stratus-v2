// Tests of the Stratus comms plugin for OpenCode 2: a fake plugin context and a local HTTP
// server in place of Stratus. Run with `node --test tests/opencode/plugin.test.mjs`.
import assert from "node:assert/strict"
import { cpSync, mkdirSync, mkdtempSync, rmSync, writeFileSync } from "node:fs"
import { createServer } from "node:http"
import { tmpdir } from "node:os"
import { basename, join } from "node:path"
import { test } from "node:test"
import { setTimeout as sleep } from "node:timers/promises"

import plugin from "../../cmd/stratus/opencode-assets/stratus/index.ts"
import loader from "../../cmd/stratus/opencode-worktree/index.ts"

const quiet = 80 // long enough for many retries of retryMs

async function until(condition, what) {
  for (const deadline = Date.now() + 3000; !condition(); await sleep(2)) {
    if (Date.now() > deadline) assert.fail(`timed out waiting for ${what}`)
  }
}

// stratus is the server: waits answers the waking waits in order and then holds them, lists
// answers the peer lists in order before they succeed, and release answers a held registration.
async function stratus(t, { waits = [], lists = [], peers = [], registers = [], holdRegister = false } = {}) {
  const requests = []
  const held = []
  const polling = [] // the answers of the held waits
  const server = createServer(async (req, res) => {
    let body = ""
    for await (const chunk of req) body += chunk
    const url = new URL(req.url, "http://stratus")
    const request = { method: req.method, path: url.pathname, query: url.searchParams, body, closed: false }
    res.on("close", () => (request.closed = true))
    requests.push(request)
    const send = (status, value) => res.writeHead(status, { "content-type": "application/json" }).end(JSON.stringify(value))

    if (request.path.endsWith("/inbox/wait")) {
      const next = waits.shift()
      if (next === "drop") req.socket.destroy()
      else if (next) send(next.status ?? 200, next.body ?? {})
      else polling.push(send)
      return
    }
    if (request.method === "GET") {
      const next = lists.shift()
      if (next === "drop") return req.socket.destroy()
      return next ? send(next.status ?? 200, next.body ?? {}) : send(200, { peers })
    }
    const refused = registers.shift()
    if (refused) return send(refused.status, {})
    const register = () => send(200, { intro: `intro for ${JSON.parse(body).session_key}` })
    if (holdRegister) return held.push(register)
    register()
  })
  await new Promise((resolve) => server.listen(0, "127.0.0.1", resolve))
  t.after(() => {
    server.closeAllConnections()
    server.close()
  })
  return {
    port: server.address().port,
    requests,
    failLists: (...answers) => lists.push(...answers),
    endPoll: (fields) => polling.shift()(200, answer(fields).body),
    release: () => held.splice(0).forEach((register) => register()),
    lists: () => requests.filter((r) => r.method === "GET"),
    registrations: () => requests.filter((r) => r.method === "POST" && r.path === "/api/peers"),
    polls: () => requests.filter((r) => r.path.endsWith("/inbox/wait")),
  }
}

function project(t, config) {
  const dir = mkdtempSync(join(tmpdir(), "shop-"))
  t.after(() => rmSync(dir, { recursive: true, force: true }))
  if (config !== undefined) writeFileSync(join(dir, ".stratus.json"), config)
  return dir
}

const answer = (fields) => ({ body: { messages: [], timed_out: false, stopped: false, text: "", ...fields } })

// load runs setup of the plugin in a fake context of OpenCode.
async function load(t, directory, { sessions, synthetic, retryMs = 5, canonical = directory, entry = plugin } = {}) {
  const hooks = {}
  const moves = [] // resolvers of the event stream, or events nobody took yet
  const takers = []
  const servers = new Map()
  const delivered = []
  const ctx = {
    location: { directory, project: { id: "p", directory, canonical } },
    options: { retryMs },
    event: {
      subscribe: async function* ({ types, signal }) {
        assert.deepEqual(types, ["session.moved"])
        while (!signal.aborted) {
          const event = moves.shift() ?? (await new Promise((resolve) => {
            takers.push(resolve)
            signal.addEventListener("abort", () => resolve(undefined), { once: true })
          }))
          if (!event) return
          yield event
        }
      },
    },
    mcp: { transform: async (edit) => edit({ set: (name, config) => servers.set(name, config) }) },
    session: {
      get: async ({ sessionID }) => {
        const session = sessions ? sessions[sessionID] : { id: sessionID, location: { directory } }
        if (!session) throw new Error("session not found")
        return session
      },
      synthetic: async (input) => {
        delivered.push(input)
        await synthetic?.(input, delivered.length)
      },
      hook: async (name, callback) => (hooks[name] = callback),
    },
  }
  const cleanup = await entry.setup(ctx)
  t.after(() => cleanup?.())
  return {
    hooks,
    servers,
    delivered,
    cleanup,
    move: (sessionID, to) => {
      const event = { type: "session.moved", data: { sessionID, location: { directory: to } } }
      const taker = takers.shift()
      taker ? taker(event) : moves.push(event)
    },
    prompt: (sessionID) => hooks.prompt({ sessionID, prompt: { text: "hello" } }),
    system: (sessionID) => {
      const event = { sessionID, system: [] }
      hooks.context(event)
      return event.system
    },
  }
}

async function setup(t, serverOptions, pluginOptions) {
  const server = await stratus(t, serverOptions)
  const dir = project(t, JSON.stringify({ port: server.port }))
  return { server, dir, opencode: await load(t, dir, pluginOptions) }
}

test("registers once and adds the intro", async (t) => {
  const { server, dir, opencode } = await setup(t)
  assert.equal(plugin.id, "stratus")
  assert.deepEqual(opencode.servers.get("stratus"), {
    type: "local",
    command: ["stratus", "mcp-serve", "--runtime", "opencode"],
    environment: { STRATUS_PORT: String(server.port) },
  })

  await opencode.prompt("ses_1")

  assert.equal(server.registrations().length, 1)
  assert.deepEqual(JSON.parse(server.registrations()[0].body), {
    session_key: "opencode:ses_1",
    runtime: "opencode",
    project: basename(dir),
    project_root: dir,
    user_prompt: true,
  })
  assert.deepEqual(opencode.system("ses_1"), [{ type: "text", text: "intro for opencode:ses_1" }])
  assert.deepEqual(opencode.system("ses_other"), [])

  await until(() => server.polls().length === 1, "the waiter")
  const [poll] = server.polls()
  assert.equal(poll.method, "POST")
  assert.equal(poll.path, "/api/peers/opencode%3Ases_1/inbox/wait")
  assert.equal(poll.query.get("wake"), "1")
  assert.equal(poll.query.get("timeout_s"), "50")
  assert.equal(poll.body, "")

  // Each prompt of the user says so to the server; the session still has one waiter.
  await opencode.prompt("ses_1")
  await sleep(quiet)
  assert.equal(server.registrations().length, 2)
  assert.equal(server.polls().length, 1)
})

test("finds .stratus.json in a folder above", async (t) => {
  const server = await stratus(t)
  const dir = join(project(t, JSON.stringify({ port: server.port })), "web", "src")
  mkdirSync(dir, { recursive: true })
  const opencode = await load(t, dir)
  assert.equal(opencode.servers.get("stratus").environment.STRATUS_PORT, String(server.port))
})

test("uses the default port when .stratus.json names none", async (t) => {
  // No request may leave: a real server can listen on the default port.
  const urls = []
  t.mock.method(globalThis, "fetch", async (url) => {
    urls.push(String(url))
    throw new Error("offline")
  })
  for (const config of ["{}", "not json", '{"port":"x"}']) {
    const opencode = await load(t, project(t, config))
    assert.equal(opencode.servers.get("stratus").environment.STRATUS_PORT, "41777", config)
    opencode.cleanup() // the retries must end while fetch is still the fake one
  }
  assert.ok(urls.every((url) => url.startsWith("http://127.0.0.1:41777/")), urls.join(" "))
})

test("skips subagent sessions", async (t) => {
  const sessions = {}
  const { server, dir, opencode } = await setup(t, {}, { sessions })
  sessions.ses_child = { id: "ses_child", parentID: "ses_1", location: { directory: dir } }

  await opencode.prompt("ses_child")
  await sleep(quiet)

  assert.equal(server.registrations().length, 0)
  assert.equal(server.polls().length, 0)
  assert.deepEqual(opencode.system("ses_child"), [])
})

test("never fails nor delays a prompt", async (t) => {
  await t.test("the server does not answer", async (t) => {
    const { server, opencode } = await setup(t, { holdRegister: true })
    const started = Date.now()
    await opencode.prompt("ses_1")
    assert.ok(Date.now() - started < 1500, `the prompt took ${Date.now() - started} ms`)
    assert.equal(server.polls().length, 0)
  })
  await t.test("OpenCode does not answer about the session", async (t) => {
    const sessions = { ses_1: new Promise(() => {}) }
    const { opencode } = await setup(t, {}, { sessions })
    const started = Date.now()
    await opencode.prompt("ses_1")
    assert.ok(Date.now() - started < 1500, `the prompt took ${Date.now() - started} ms`)
  })
  await t.test("the session is unknown", async (t) => {
    const { server, opencode } = await setup(t, {}, { sessions: {} })
    await opencode.prompt("ses_1")
    assert.equal(server.registrations().length, 0)
  })
  await t.test("the server is down", async (t) => {
    t.mock.method(globalThis, "fetch", async () => {
      throw new Error("connection refused")
    })
    const opencode = await load(t, project(t, '{"port":1}'))
    await opencode.prompt("ses_1")
    assert.deepEqual(opencode.system("ses_1"), [])
    opencode.cleanup()
  })
})

test("keeps a slow registration after the prompt has gone on", async (t) => {
  const { server, opencode } = await setup(t, { holdRegister: true })

  await opencode.prompt("ses_1")
  assert.deepEqual(opencode.system("ses_1"), [])
  await sleep(quiet) // past the time the prompt was held for
  assert.equal(server.registrations()[0].closed, false, "the request must outlive the prompt")
  server.release()

  await until(() => server.polls().length === 1, "the waiter")
  assert.deepEqual(opencode.system("ses_1"), [{ type: "text", text: "intro for opencode:ses_1" }])
})

test("delivers a message with synthetic", async (t) => {
  const waits = [answer({ text: "Stratus comms - 1 new message" }), answer({ timed_out: true })]
  const { server, opencode } = await setup(t, { waits })

  await opencode.prompt("ses_1")

  await until(() => server.polls().length === 3, "the polls after the delivery")
  assert.deepEqual(opencode.delivered, [{ sessionID: "ses_1", text: "Stratus comms - 1 new message" }])
})

test("tries synthetic again when it fails", async (t) => {
  const synthetic = async (_, call) => {
    if (call < 3) throw new Error("busy")
  }
  const { server, opencode } = await setup(t, { waits: [answer({ text: "hi" })] }, { synthetic })
  const log = t.mock.method(console, "error", () => {})

  await opencode.prompt("ses_1")

  await until(() => server.polls().length === 2, "the poll after the delivery")
  assert.equal(opencode.delivered.length, 3)
  assert.equal(log.mock.callCount(), 0)
})

test("gives a session up when synthetic keeps failing", async (t) => {
  const synthetic = async () => {
    throw new Error("secret text of the message")
  }
  const { server, opencode } = await setup(t, { waits: [answer({ text: "secret text of the message" })] }, { synthetic })
  const log = t.mock.method(console, "error", () => {})

  await opencode.prompt("ses_1")
  await until(() => log.mock.callCount() === 1, "the log line")
  await sleep(quiet)

  assert.equal(opencode.delivered.length, 3)
  assert.equal(server.polls().length, 1, "later messages must stay in the inbox")
  assert.doesNotMatch(log.mock.calls[0].arguments.join(" "), /secret/)

  await opencode.prompt("ses_1")
  await until(() => server.polls().length === 2, "a new waiter after the next prompt")
})

test("stops when told", async (t) => {
  for (const [name, end] of [
    ["stopped", answer({ stopped: true })],
    ["unknown peer", { status: 404, body: { error: "peer not found" } }],
  ]) {
    await t.test(name, async (t) => {
      const { server, opencode } = await setup(t, { waits: [end] })

      await opencode.prompt("ses_1")
      await until(() => server.polls().length === 1, "the waiter")
      await sleep(quiet)
      assert.equal(server.polls().length, 1)

      await opencode.prompt("ses_1")
      await until(() => server.polls().length === 2, "a new waiter after the next prompt")
    })
  }
})

test("reconnects after a failed poll", async (t) => {
  const waits = [
    { status: 500, body: { error: "boom" } },
    "drop",
    { body: {} }, // says nothing: counts as a failure too
    answer({ text: "back again" }),
  ]
  const { server, opencode } = await setup(t, { waits })

  await opencode.prompt("ses_1")

  await until(() => server.polls().length === 5, "the polls after the failures")
  assert.deepEqual(opencode.delivered, [{ sessionID: "ses_1", text: "back again" }])
})

test("resumes waiters of this location only", async (t) => {
  const peer = (id, runtime = "opencode") => ({ session_key: `${runtime}:${id}`, runtime, active: true })
  const server = await stratus(t, {
    peers: [peer("ses_here"), peer("ses_elsewhere"), peer("ses_unborn"), peer("ses_here", "codex")],
  })
  const dir = project(t, JSON.stringify({ port: server.port }))
  const opencode = await load(t, dir, {
    sessions: {
      ses_here: { id: "ses_here", location: { directory: dir } },
      ses_elsewhere: { id: "ses_elsewhere", location: { directory: join(dir, "other") } },
    },
  })

  await until(() => server.polls().length === 1, "the resumed waiter")
  await sleep(quiet)

  assert.equal(server.requests[0].method, "GET")
  assert.equal(server.requests[0].query.get("active"), "1")
  assert.deepEqual(server.polls().map((r) => r.path), ["/api/peers/opencode%3Ases_here/inbox/wait"])
  assert.equal(server.registrations().length, 0, "a resume is no prompt of the user")
  assert.deepEqual(opencode.delivered, [])
})

test("introduces a session woken by a resumed waiter", async (t) => {
  const waits = [answer({ text: "Stratus comms - 1 new message", intro: "intro of ses_here" })]
  const peers = [{ session_key: "opencode:ses_here", runtime: "opencode", active: true }]
  const server = await stratus(t, { waits, peers })
  const systems = []
  const opencode = await load(t, project(t, JSON.stringify({ port: server.port })), {
    synthetic: async ({ sessionID }) => systems.push(opencode.system(sessionID)),
  })

  await until(() => server.polls().length === 2, "the poll after the delivery")

  assert.equal(server.registrations().length, 0)
  assert.equal(opencode.delivered.length, 1)
  assert.deepEqual(systems, [[{ type: "text", text: "intro of ses_here" }]], "known before the delivery")
})

test("does nothing without .stratus.json", async (t) => {
  const fetched = t.mock.method(globalThis, "fetch", async () => {
    throw new Error("offline")
  })

  const opencode = await load(t, project(t))

  assert.deepEqual(Object.keys(opencode.hooks), [])
  assert.equal(opencode.servers.size, 0)
  assert.equal(opencode.cleanup, undefined)
  assert.equal(fetched.mock.callCount(), 0)
})

test("cleanup aborts the poll", async (t) => {
  const { server, opencode } = await setup(t)
  await opencode.prompt("ses_1")
  await until(() => server.polls().length === 1, "the waiter")

  opencode.cleanup()

  await until(() => server.polls()[0].closed, "the poll to be aborted")
  await opencode.prompt("ses_1")
  await sleep(quiet)
  assert.equal(server.polls().length, 1)
})

test("resumes once the server is back, and no more", async (t) => {
  const peers = [{ session_key: "opencode:ses_here", runtime: "opencode", active: true }]
  const lists = ["drop", { status: 500, body: { error: "boom" } }, { body: "not a peer list" }]
  const { server } = await setup(t, { lists, peers })

  await until(() => server.polls().length === 1, "the resumed waiter")
  await sleep(quiet)

  assert.equal(server.lists().length, 4)
  assert.equal(server.polls().length, 1)
})

test("cleanup ends the retries of a resume", async (t) => {
  const lists = Array.from({ length: 1000 }, () => ({ status: 500 }))
  const { server, opencode } = await setup(t, { lists })
  await until(() => server.lists().length > 2, "the retries")

  opencode.cleanup()
  await sleep(quiet)
  const seen = server.lists().length
  await sleep(quiet)

  assert.equal(server.lists().length, seen)
})

test("makes a last try when unloaded between two tries", async (t) => {
  for (const [name, failures, lines] of [
    ["that delivers", 1, 0],
    ["that fails", 2, 1],
  ]) {
    await t.test(name, async (t) => {
      const synthetic = async (_, call) => {
        if (call <= failures) throw new Error("secret text of the message")
      }
      // The pause is longer than the test: only the unload ends it.
      const options = { synthetic, retryMs: 60_000 }
      const { opencode } = await setup(t, { waits: [answer({ text: "hi" })] }, options)
      const log = t.mock.method(console, "error", () => {})
      await opencode.prompt("ses_1")
      await until(() => opencode.delivered.length === 1, "the first try")

      opencode.cleanup()

      await until(() => opencode.delivered.length === 2, "the last try")
      await sleep(quiet)
      assert.equal(opencode.delivered.length, 2)
      assert.equal(log.mock.callCount(), lines)
      for (const call of log.mock.calls) assert.doesNotMatch(call.arguments.join(" "), /secret/)
    })
  }
})

const peer = (sessionID, project_root) => ({ session_key: `opencode:${sessionID}`, runtime: "opencode", project_root })

test("takes the port from the main checkout when a worktree has no .stratus.json", async (t) => {
  const server = await stratus(t)
  const main = project(t, JSON.stringify({ port: server.port }))
  const worktree = project(t)
  const opencode = await load(t, worktree, { canonical: main })
  await opencode.prompt("ses_w")
  assert.equal(JSON.parse(server.registrations()[0].body).project_root, worktree)
  assert.equal(opencode.servers.get("stratus").environment.STRATUS_PORT, String(server.port))
})

test("takes over a peer that moves here", async (t) => {
  const { server, dir, opencode } = await setup(t, { peers: [peer("ses_m")] }, { sessions: { ses_m: { id: "ses_m", location: { directory: "/elsewhere" } } } })
  await until(() => server.lists().length === 1, "the resume")
  await sleep(quiet)
  assert.equal(server.polls().length, 0)
  opencode.move("ses_m", dir)
  await until(() => server.polls().length === 1, "the waiter of the moved session")
  assert.equal(server.polls()[0].path, "/api/peers/opencode%3Ases_m/inbox/wait")
  const body = JSON.parse(server.registrations()[0].body)
  assert.equal(body.project_root, dir)
  assert.equal(body.user_prompt, false) // a move is no prompt of the user
  assert.deepEqual(opencode.system("ses_m").map((part) => part.text), ["intro for opencode:ses_m"])
})

test("makes no peer of an unknown session that moves here", async (t) => {
  const { server, dir, opencode } = await setup(t)
  await until(() => server.lists().length === 1, "the resume")
  opencode.move("ses_x", dir)
  await until(() => server.lists().length === 2, "the lookup")
  await sleep(quiet)
  assert.equal(server.registrations().length, 0)
  assert.equal(server.polls().length, 0)
})

test("lets go of a session that moves away", async (t) => {
  let finish
  const { server, opencode } = await setup(t, { waits: [answer({ text: "one" })] }, { synthetic: () => new Promise((resolve) => (finish = resolve)) })
  await opencode.prompt("ses_a")
  await until(() => finish, "the delivery")
  opencode.move("ses_a", "/elsewhere")
  await sleep(quiet)
  finish()
  await sleep(quiet)
  assert.equal(server.polls().length, 1) // no new poll: it would stop the waiter of the new location
})

test("a session given up stays so, however often the user wrote", async (t) => {
  const { server, opencode } = await setup(t, {}, { synthetic: () => Promise.reject(new Error("refused")) })
  await opencode.prompt("ses_a")
  await opencode.prompt("ses_a")
  await until(() => server.polls().length === 1, "the poll")
  server.endPoll({ text: "one" })
  await until(() => opencode.delivered.length === 3, "the last try")
  await sleep(quiet)
  assert.equal(server.polls().length, 1) // another poll would claim and lose the next message
})

const elsewhere = { sessions: { ses_m: { id: "ses_m", location: { directory: "/elsewhere" } } } }

test("takes over a moved peer once Stratus answers again", async (t) => {
  const { server, dir, opencode } = await setup(t, { peers: [peer("ses_m")], registers: [{ status: 500 }] }, elsewhere)
  await until(() => server.lists().length === 1, "the resume")
  const lists = server.lists().length
  server.failLists("drop", { status: 503 })
  opencode.move("ses_m", dir)
  await until(() => server.polls().length === 1, "the waiter after the outage")
  assert.equal(server.lists().length - lists, 4) // two failed, then one before each registration
  assert.equal(server.registrations().length, 2)
})

test("does not repeat a refused takeover", async (t) => {
  const { server, dir, opencode } = await setup(t, { peers: [peer("ses_m")], registers: [{ status: 403 }] }, elsewhere)
  await until(() => server.lists().length === 1, "the resume")
  opencode.move("ses_m", dir)
  await until(() => server.registrations().length === 1, "the registration")
  await sleep(quiet)
  assert.equal(server.registrations().length, 1)
  assert.equal(server.polls().length, 0)
})

test("waits again for a session that comes back at once", async (t) => {
  const { server, dir, opencode } = await setup(t, { peers: [peer("ses_m")] }, elsewhere)
  await opencode.prompt("ses_m")
  await until(() => server.polls().length === 1, "the first poll")
  opencode.move("ses_m", "/elsewhere")
  opencode.move("ses_m", dir)
  await until(() => server.lists().length >= 2, "the takeover")
  await sleep(quiet)
  server.endPoll({ stopped: true }) // the waiter of the other location took its place meanwhile
  await until(() => server.polls().length === 2, "a new poll")
})

test("resuming a session that moved here updates its folder and introduces it", async (t) => {
  const server = await stratus(t, { peers: [peer("ses_n", "/main"), peer("ses_o", "/main")] })
  const dir = project(t, JSON.stringify({ port: server.port }))
  const opencode = await load(t, dir, {
    sessions: { ses_n: { id: "ses_n", location: { directory: dir } }, ses_o: { id: "ses_o", location: { directory: "/main" } } },
  })
  await until(() => opencode.system("ses_n").length === 1, "the intro") // it follows the start of the waiter
  assert.equal(server.polls().length, 1)
  assert.deepEqual(server.registrations().map((r) => JSON.parse(r.body).project_root), [dir])
  assert.deepEqual(opencode.system("ses_n").map((part) => part.text), ["intro for opencode:ses_n"])
})

// checkout is a main folder with the plugin and a worktree elsewhere without it.
function checkout(t, port) {
  const main = project(t, JSON.stringify({ port }))
  mkdirSync(join(main, ".opencode/plugins/stratus"), { recursive: true })
  cpSync("cmd/stratus/opencode-assets/stratus/index.ts", join(main, ".opencode/plugins/stratus/index.ts"))
  return { main, worktree: project(t) }
}

test("the loader runs the plugin of the main checkout in a worktree", async (t) => {
  const server = await stratus(t)
  const { main, worktree } = checkout(t, server.port)
  const opencode = await load(t, worktree, { canonical: main, entry: loader })
  assert.notEqual(loader.id, plugin.id) // OpenCode reports a second plugin of one id as failed
  await opencode.prompt("ses_w")
  await until(() => server.polls().length === 1, "the waiter")
  opencode.cleanup()
  await until(() => server.polls()[0].closed, "the end of the waiter")
})

test("the loader stands aside where OpenCode finds the plugin itself", async (t) => {
  const server = await stratus(t)
  const { main } = checkout(t, server.port)
  mkdirSync(join(main, "sub"))
  for (const directory of [main, join(main, "sub")]) {
    const opencode = await load(t, directory, { canonical: main, entry: loader })
    assert.deepEqual(Object.keys(opencode.hooks), [])
  }
})

test("the loader does nothing in a project without the plugin", async (t) => {
  const directory = project(t)
  const opencode = await load(t, directory, { canonical: project(t), entry: loader })
  assert.deepEqual(Object.keys(opencode.hooks), [])
  assert.equal(opencode.servers.size, 0)
})
