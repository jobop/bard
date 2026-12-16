// A resident worker. Each dispatch binds a new OTel activation to the
// same native conversation. The harness gets only the supplied user turn.
import { createServer } from 'node:http'
import { randomUUID, createHash } from 'node:crypto'
import { readFileSync, writeFileSync, readdirSync, mkdirSync, lstatSync } from 'node:fs'
import { join } from 'node:path'
import { execFileSync } from 'node:child_process'
import { invoke, firstRequest } from './harness.mjs'
import { setup, attachPi } from './adapter.mjs'

const base = process.cwd(),
  cwd = join(base, 'work'),
  agentDir = join(base, 'home/.pi/agent')
const sessions = join(base, 'sessions'),
  socket = join(base, 'bard.sock')
const digest = (data) => createHash('sha256').update(data).digest('hex')
const instance = randomUUID(),
  root = randomUUID()
const dispatch = setup('script', { BARD_OTLP_PORT: '28731' })
const controllers = new Map(), receipts = new Map()
const [modelID, harness] = process.argv.slice(2)
for (const d of [cwd, sessions, agentDir]) mkdirSync(d, { recursive: true })
Object.assign(process.env, {
  BARD_SOCKET: socket,
  BARD_OTLP_PORT: '28731',
  PI_CODING_AGENT_DIR: agentDir,
  HOME: join(base, 'home'),
  PATH: join(base, 'bin') + ':' + process.env.PATH,
  SAMPLE_BARD: join(base, 'bard'),
  SAMPLE_OBSERVE_HTTP: '1',
})
let pi
if (harness === 'pi') {
  pi = await import('@mariozechner/pi-coding-agent')
  const models = join(base, 'models.json')
  writeFileSync(
    models,
    JSON.stringify({
      providers: {
        bridge: {
          api: 'openai-completions',
          baseUrl: 'http://127.0.0.1:18801/v1',
          apiKey: 'local',
          models: [{ id: modelID, name: modelID, contextWindow: 64000, maxTokens: 8192 }],
        },
      },
    }),
  )
  const authStorage = pi.AuthStorage.inMemory()
  const modelRegistry = pi.ModelRegistry.create(authStorage, models)
  const model = modelRegistry.find('bridge', modelID)
  pi = { ...pi, authStorage, modelRegistry, model }
}
process.chdir(cwd)
const cli = (...args) =>
  JSON.parse(execFileSync(process.env.SAMPLE_BARD, args, { timeout: 10000, maxBuffer: 16 << 20 }))
function workspace() {
  const files = {}
  for (const name of readdirSync(cwd, { recursive: true }).sort()) {
    if (name.split('/').includes('.git')) continue
    const path = join(cwd, name),
      stat = lstatSync(path)
    if (stat.isFile()) files[name] = digest(readFileSync(path))
  }
  return files
}

// The billing key never enters the sandbox. Forward actual harness requests
// to the controller and relay the provider's complete SSE response.
let ops = [],
  active = false,
  sessionFile,
  waiting,
  turns = 0
const events = [],
  pending = new Map()
function emit(value) {
  if (waiting) waiting(value)
  else events.push(value)
}
function next() {
  if (events.length) return events.shift()
  if (waiting) throw Error('duplicate poll')
  return new Promise((resolve) => {
    const timer = setTimeout(() => waiting({ type: 'idle' }), 15000)
    waiting = (e) => {
      clearTimeout(timer)
      waiting = undefined
      resolve(e)
    }
  })
}
async function serve(port, host, handler) {
  const server = createServer(async (req, res) => {
    try {
      if (req.method !== 'POST') throw Error('bad method')
      const chunks = []
      for await (const c of req) chunks.push(c)
      const value = await handler(req.url, JSON.parse(Buffer.concat(chunks)))
      res.writeHead(value.status ?? 200, {
        'content-type': value.mime ?? 'application/json',
        'cache-control': 'no-store',
      })
      res.end(value.body ? Buffer.from(value.body, 'base64') : JSON.stringify(value))
    } catch {
      res.writeHead(400)
      res.end('invalid request')
    }
  })
  return new Promise((resolve, reject) => server.once('error', reject).listen(port, host, resolve))
}
await serve(18801, '127.0.0.1', async (path, data) => {
  if (active && path === '/observe') {
    ops.push(data)
    return {}
  }
  if (!active || path !== '/v1/chat/completions') throw Error('unexpected provider call')
  firstRequest()
  const id = randomUUID()
  return new Promise((resolve) => {
    // OpenCode can request a title and the actual turn concurrently.
    const timer = setTimeout(() => pending.get(id)?.({ status: 408 }), 150000)
    pending.set(id, (r) => {
      clearTimeout(timer)
      pending.delete(id)
      resolve(r)
    })
    emit({ type: 'model', data, id })
  })
})
async function run({ prompt, traceparent }) {
  let session, result
  active = true
  try {
    process.chdir(cwd)
    const before = workspace()
    ops = []
    let output
    if (harness !== 'pi') {
      output = await invoke(base, cwd, harness, { prompt, traceparent })
    } else {
      const { createAgentSession, DefaultResourceLoader, SessionManager, authStorage, modelRegistry, model } = pi
      const manager = sessionFile ? SessionManager.open(sessionFile) : SessionManager.create(cwd, sessions)
      sessionFile = manager.getSessionFile()
      const sdk = setup('pi', { BARD_OTLP_PORT: '28731', BARD_TRACEPARENT: traceparent })
      const resourceLoader = new DefaultResourceLoader({
        cwd,
        agentDir,
        systemPrompt: readFileSync(join(base, 'instructions.md'), 'utf8').trim(),
        noExtensions: true,
        noContextFiles: true,
        extensionFactories: [(pi) => attachPi(pi, sdk)],
      })
      await resourceLoader.reload()
      ;({ session } = await createAgentSession({
        cwd,
        agentDir,
        authStorage,
        modelRegistry,
        model,
        sessionManager: manager,
        resourceLoader,
      }))
      await session.bindExtensions({})
      await sdk.flush()
      await session.prompt(prompt)
      await sdk.flush()
      const raw = readFileSync(sessionFile, 'utf8')
      const last = raw
        .trim()
        .split('\n')
        .map(JSON.parse)
        .findLast((e) => e.message?.role === 'assistant')?.message
      if (last?.stopReason !== 'stop') throw Error('Pi stopped before a final answer')
      output = {
        native: manager.getSessionId(),
        raw,
        answer: last.content
          .filter((p) => p.type === 'text')
          .map((p) => p.text)
          .join('\n'),
      }
    }
    result = { type: 'result', ...output, ops, before, after: workspace(), turn: ++turns }
  } catch (e) {
    result = { type: 'failure', error: String(e.stderr || e).slice(-620) }
  } finally {
    session?.dispose()
    active = false
    emit(result)
  }
}

async function handle(path, q) {
  switch (path) {
    case '/status':
      return { instance, active, turns, version: cli('topology').version }
    case '/dispatch': {
      // A fresh controller activation starts a fresh trace. Only span references
      // travel with the dispatch. They carry no prompt, answer or session text.
      const sdk = q.resume ? setup('script', { BARD_OTLP_PORT: '28731' }) : dispatch
      const options = q.resume ? {resumeFrom: receipts.get(q.resume), after: receipts.get(q.after)} : {}
      if (q.resume && (!options.resumeFrom || !options.after)) throw Error('missing receipt')
      const carrier = sdk.headers(root, q.id, options)
      controllers.set(q.id, sdk)
      await sdk.flush()
      return carrier
    }
    case '/receipt': {
      const sdk = controllers.get(q.id)
      receipts.set(q.id, sdk.receive(root, q.id))
      await sdk.flush()
      controllers.delete(q.id)
      return {}
    }
    case '/graph':
      return cli('topology')
    case '/job':
      if (active || events.length) throw Error('busy')
      void run(q)
      break
    case '/reply':
      if (!pending.has(q.id)) throw Error('unexpected reply')
      pending.get(q.id)(q.response)
      break
    case '/next':
      break
    default:
      throw Error('unknown request')
  }
  return { ...(await next()), instance }
}

// The controller has one outstanding RPC per worker. Keep just the latest
// promise so a transport retry can recover an already consumed response.
let lastRPC
await serve(8920, '0.0.0.0', (path, q) => {
  if (!q.requestId) return handle(path, q)
  if (lastRPC?.id === q.requestId && lastRPC.path === path) return lastRPC.result
  lastRPC = { id: q.requestId, path, result: handle(path, q) }
  return lastRPC.result
})
console.log('ready')
