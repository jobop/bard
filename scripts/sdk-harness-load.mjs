// Run from the repository root after building bard and plugins/sdk-build.js.
// Each case uses a fresh Node process. Simulated host hooks read real SQLite
// rows and publish to a disposable Bard registry and HTTP Store on loopback.
import assert from 'node:assert/strict'
import { promisify } from 'node:util'
import { spawn, execFileSync, execFile } from 'node:child_process'
import { channel } from 'node:diagnostics_channel'
import { mkdtempSync, rmSync, writeFileSync } from 'node:fs'
import { createServer, connect } from 'node:net'
import http from 'node:http'
import { tmpdir } from 'node:os'
import { join, resolve } from 'node:path'
import { DatabaseSync } from 'node:sqlite'
import { setTimeout as delay } from 'node:timers/promises'

const [target, mode] = process.argv.slice(2)
const workers = Number(process.env.WORKERS || 12)
const rounds = Number(process.env.ROUNDS || 4)
const kib = Number(process.env.KIB || 256)
const turns = Number(process.env.TURNS || 0)
const skip = mode === 'skip'
const lab = mkdtempSync(join(tmpdir(), 'bard-load-'))
const services = []
const proxies = []
const daemon = process.env.TRANSPORT === 'daemon'
async function freePort() {
  const socket = createServer()
  await new Promise(done => socket.listen(0, '127.0.0.1', done))
  const port = socket.address().port
  await new Promise(done => socket.close(done))
  return port
}

async function start(name) {
  const port = await freePort()
  const address = '127.0.0.1:' + port
  const proc = spawn(resolve('bard'), [name, '--listen', address], { cwd: lab, stdio: process.env.DEBUG ? 'inherit' : 'ignore' })
  services.push(proc)
  for (let i = 0; i < 100 && proc.exitCode === null; i++) {
    if (await new Promise(done => {
      const conn = connect(port, '127.0.0.1', () => { conn.destroy(); done(true) })
      conn.on('error', () => done(false))
    })) return 'http://' + address
    await delay(25)
  }
  throw Error(name + ' failed to start')
}

// Relay Daemon traffic through Node to count requests with the same probe.
async function relay(origin) {
  const proxy = http.createServer((incoming, outgoing) => {
    const req = http.request(origin + incoming.url, { method: incoming.method, headers: incoming.headers }, res => {
      outgoing.writeHead(res.statusCode, res.headers)
      res.pipe(outgoing)
    })
    req.on('error', () => outgoing.destroy())
    incoming.pipe(req)
  })
  proxies.push(proxy)
  await new Promise(done => proxy.listen(0, '127.0.0.1', done))
  return '127.0.0.1:' + proxy.address().port
}

async function startDaemon(server, store) {
  const socket = join(lab, 'agent.sock')
  process.env.PATH = resolve('.') + ':' + process.env.PATH
  const proc = spawn(resolve('bard'), ['--socket', socket, 'daemon', '--no-install',
    '--server', await relay(server), '--store', await relay(store), '--publisher', 'bench',
    '--otlp', '127.0.0.1:' + await freePort()], { cwd: lab, stdio: process.env.DEBUG ? 'inherit' : 'ignore' })
  services.push(proc)
  for (let i = 0; i < 100 && proc.exitCode === null; i++) {
    // Listening on the socket precedes the first registry policy sync.
    const result = await promisify(execFile)(resolve('bard'), ['--socket', socket, 'topology']).catch(() => null)
    if (result) {
      const view = JSON.parse(result.stdout)
      if (!view.stale && view.max_session_upload_bytes > 0) return { transport: 'daemon', socket }
    }
    await delay(100)
  }
  throw Error('Daemon failed to start')
}

async function bench() {
  const server = await start('server')
  const store = await start('store')
  process.env.BARD_SDK_CONFIG = join(lab, 'config.json')
  writeFileSync(process.env.BARD_SDK_CONFIG, JSON.stringify({
    ...daemon ? await startDaemon(server, store) : { server, store, publisher: 'bench' },
    // This benchmark measures the legacy text clipping policy.
    publishSessions: true, archiveView: 'visible', skipLocalTools: skip, timeout: 10000,
  }))
  for (const key of ['BARD_TRACEPARENT', 'BARD_SDK_TRACEPARENT', 'BARD_BAGGAGE']) delete process.env[key]
  const db = new DatabaseSync(join(lab, 'sessions.db'))
  db.exec('CREATE TABLE history (id INTEGER PRIMARY KEY, text TEXT)')
  const insert = db.prepare('INSERT INTO history VALUES (?, ?)')
  const select = db.prepare('SELECT text FROM history WHERE id=?')
  const messages = turns ? Array.from({ length: turns }, () => [
    { role: 'user', text: '问'.repeat(100) }, { role: 'assistant', text: '答'.repeat(800) },
  ]).flat() : [{ role: 'user', text: 'x'.repeat(kib * 1024) }]
  const snapshotBytes = Buffer.byteLength(JSON.stringify({ messages }))
  for (let i = 0; i < workers; i++) insert.run(i, turns ? JSON.stringify(messages) : messages[0].text)
  let reads = 0, puts = 0, bytes = 0, published = 0
  channel('http.client.request.start').subscribe(({ request }) => {
    if (request.method === 'PUT') {
      puts++
      bytes += JSON.parse(request.getHeader('Bard-Meta')).size
    }
    if (request.path === '/publish') request.on('response', res => {
      if (res.statusCode === 200) published++
    })
  })
  function history(id) {
    reads++
    const text = select.get(Number(id)).text
    return turns ? JSON.parse(text) : [{ role: 'user', text }]
  }
  const hooks = {}
  const on = (name, hook) => { hooks[name] = hook }
  const mod = await import('../sdk/typescript/bundle/' + target + '.js')
  if (target === 'pi') mod.default({ on })
  if (target === 'dsh') mod.apply({ on, shellEnv: { register() {} } })
  if (target === 'opencode') Object.assign(hooks, await mod.Bard({ client: { session: {
    messages: async ({ path }) => ({ data: history(path.id).map(({ role, text }) =>
      ({ info: { role }, parts: [{ type: 'text', text }] })) }),
  } } }))
  const samples = []
  const tools = [['read'], ['grep'], ['edit', 'write'], ['read', 'grep'], ['read', 'bash'], []]
  await Promise.all(Array.from({ length: workers }, async (_, i) => {
    const id = String(i)
    const session = { id, readEvents: async () => history(id).map(({ role, text }) =>
      role === 'user' ? { type: 'user/message', data: { content: text } }
        : { type: 'assistant/message', data: { message: { content: text } } }) }
    const ctx = { sessionManager: { getSessionId: () => id, getBranch: () =>
      history(id).map(({ role, text }) => ({ type: 'message', message: { role, content: text } })) } }
    if (target === 'pi') hooks.session_start({}, ctx)
    if (target === 'opencode') await hooks['chat.message']({ sessionID: id })
    for (let seq = 0; seq < rounds * tools.length; seq++) {
      const names = tools[seq % tools.length]
      const start = performance.now()
      if (target === 'pi') {
        await hooks.message_end({ message: { role: 'assistant',
          content: names.map(name => ({ type: 'toolCall', name })) } }, ctx)
      } else if (target === 'dsh') {
        hooks['session/event'](session, { type: 'assistant/message', seq, data: {
          message: { content: names.map(name => ({ type: 'tool-call', name })) },
        } })
        // Wait for asynchronous observers also for the last, tool-free answer.
        await hooks['tools/pre-execute']({ agent: { session } }, () => {})
      } else {
        const messageID = id + '-' + seq
        for (const tool of names) await hooks.event({ event: { type: 'message.part.updated',
          properties: { part: { type: 'tool', sessionID: id, messageID, tool } } } })
        await Promise.all(names.map(tool => hooks['tool.execute.before']({ sessionID: id, tool })))
        await hooks.event({ event: { type: 'message.updated', properties: { info: {
          role: 'assistant', id: messageID, sessionID: id, time: { completed: Date.now() },
        } } } })
      }
      samples.push(performance.now() - start)
    }
  }))
  db.close()
  const expected = workers * rounds * (target === 'opencode' ? (skip ? 3 : 11) : (skip ? 2 : 6))
  assert.deepEqual([reads, puts, published], [expected, expected, expected])
  // Single-message ASCII histories can fill every remaining byte after clipping.
  const uploadedBytes = turns ? snapshotBytes : Math.min(snapshotBytes, 1 << 20)
  assert.equal(bytes, uploadedBytes * puts)
  samples.sort((a, b) => a - b)
  console.log(JSON.stringify({ target, daemon, skip, workers, snapshotBytes, uploadedBytes, turns, kib: turns ? undefined : kib, outputs: samples.length, reads, puts, published,
    bodyMiB: +(bytes / 1048576).toFixed(2), p95ms: +samples[Math.ceil(samples.length * 0.95) - 1].toFixed(1),
    peakNodeMiB: +(process.resourceUsage().maxRSS / 1024).toFixed(1) }))
}

try {
  if (target) await bench()
  else for (const host of ['dsh', 'pi', 'opencode']) for (const setting of ['all', 'skip'])
    execFileSync(process.execPath, [process.argv[1], host, setting], { stdio: 'inherit' })
} finally {
  for (const proc of services.reverse()) {
    if (proc.exitCode === null && !proc.signalCode) await new Promise(done => {
      proc.once('exit', done)
      proc.kill()
    })
  }
  for (const proxy of proxies) proxy.close()
  rmSync(lab, { recursive: true, force: true })
}
