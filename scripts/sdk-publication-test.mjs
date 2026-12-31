// Run in sdk-direct-test.py's disposable directory with real registry and Store processes.
import assert from 'node:assert/strict'
import { fork } from 'node:child_process'
import { once } from 'node:events'
import { readFileSync, writeFileSync } from 'node:fs'
import http from 'node:http'
import { resolve } from 'node:path'
import { setTimeout as sleep } from 'node:timers/promises'
import { Bard } from '../sdk/typescript/index.ts'
import pi from '../sdk/typescript/harness/pi.js'
import { Bard as opencode } from '../sdk/typescript/harness/opencode.js'
import { apply } from '../sdk/typescript/harness/dsh.js'

const [, , server, store] = process.argv
const log = resolve('fixture-events.json')
process.env.BARD_SDK_CONFIG = resolve('fixture-config.json')
delete process.env.BARD_TRACEPARENT
delete process.env.BARD_BAGGAGE

// Model a host that persists native events independently of Bard.
function host(events = []) {
  const hooks = {}
  let resolveEnv
  apply({ on: (k, f) => hooks[k] = f, shellEnv: { register: p => resolveEnv = p.resolve } })
  const session = { id: 'main', deriveMessages: () => events
    .filter(e => e.type === 'assistant/message').map(e => e.data.message) }
  const exec = { agent: { session } }
  function send(type, data) {
    const event = { type, data, seq: events.length }
    events.push(event)
    hooks['session/event'](session, event)
  }
  return {
    output(text, name) {
      const content = [{ type: 'text', text }]
      if (name) content.push({ type: 'tool-call', name })
      send('assistant/message', { message: { role: 'assistant', content } })
    },
    tool: next => hooks['tools/pre-execute'](exec, next),
    async child(childId) {
      send('subagent/catalog', { childId })
      for (let i = 0; i < 300; i++) {
        const encoded = resolveEnv({ agent: { session: { id: childId } } }).DSH_BARD_SDK_ACTIVE
        if (encoded) return JSON.parse(Buffer.from(encoded, 'base64url'))
        await sleep(10)
      }
      assert.fail('child did not activate')
    },
    close: hooks.dispose,
  }
}

const skipped = Array.from({ length: 20 }, (_, i) => 'local-' + i)
if (server === 'crash') {
  const events = []
  const h = host(events)
  h.output('checkpoint', 'delegate')
  await h.tool(() => {})
  const active = await h.child('observer')
  for (const text of skipped) {
    h.output(text, 'read')
    await h.tool(() => {})
  }
  writeFileSync(log, JSON.stringify(events))
  process.send(active)
  // Keep the host alive until the test kills it without dispose.
  process.on('disconnect', () => process.exit(1))
} else {
  let mode = 'pass', puts = 0
  let entered = Promise.withResolvers()
  let release = Promise.withResolvers()
  const proxy = http.createServer(async (req, res) => {
    if (req.method === 'PUT') {
      puts++
      if (mode === 'delay') {
        entered.resolve()
        await release.promise
      } else if (mode === 'reject' || mode === 'hang') {
        req.resume()
        if (mode === 'reject') res.writeHead(503).end()
        return
      }
    }
    const target = http.request(new URL(req.url, store), {
      method: req.method, headers: req.headers,
    }, upstream => {
      res.writeHead(upstream.statusCode, upstream.headers)
      upstream.pipe(res)
    })
    target.on('error', () => res.destroy())
    req.pipe(target)
  })
  proxy.listen(0, '127.0.0.1')
  await once(proxy, 'listening')
  const config = { server, store: 'http://127.0.0.1:' + proxy.address().port,
    publisher: 'faults', harness: 'dsh', publishSessions: true, timeout: 1000 }
  writeFileSync(process.env.BARD_SDK_CONFIG, JSON.stringify(config))
  const reader = new Bard(config)
  async function recall(active) {
    const view = await reader.upstream(active)
    const sources = view.recall.filter(s => s.depth === 1 && view.sessions[s.session].readable)
    assert.equal(sources.length, 1)
    const file = await reader.fetch(active, sources[0].session)
    return JSON.parse(readFileSync(file.path)).messages.map(m => m.text)
  }
  try {
    const h = host()
    mode = 'delay'
    h.output('before delegation', 'delegate')
    let ran = false
    const dispatch = h.tool(() => { ran = true; return h.child('first') })
    await entered.promise
    await sleep(150)
    assert.equal(ran, false)
    release.resolve()
    assert.deepEqual(await recall(await dispatch), ['before delegation'])
    console.log('Delayed PUT: tool waited and child fetched the current evidence')

    for (mode of ['reject', 'hang']) {
      const before = puts
      const start = performance.now()
      h.output(mode, 'delegate')
      assert.equal(await h.tool(() => 'continued'), 'continued')
      const elapsed = performance.now() - start
      assert.equal(puts, before + 1)
      assert.ok(elapsed < 3500, 'tool stalled')
      if (mode === 'hang') assert.ok(elapsed >= 900)
      assert.deepEqual(await recall(await h.child(mode)), ['before delegation'])
      console.log('Store', mode, 'tool continued after', Math.round(elapsed), 'ms')
    }
    mode = 'pass'
    h.output('recovered', 'delegate')
    assert.deepEqual(await recall(await h.tool(() => h.child('second'))),
      ['before delegation', 'reject', 'hang', 'recovered'])
    await h.close()

    // Check the actual hooks each host must await before starting a tool.
    const hooks = {}
    pi({ on: (name, fn) => hooks[name] = fn })
    const ctx = { sessionManager: { getSessionId: () => 'pi', buildSessionContext: () => ({ messages: [] }) } }
    hooks.session_start({}, ctx)
    const oc = await opencode({ client: { session: {
      messages: async () => ({ data: [{ info: { role: 'assistant', id: 'm' }, parts: [
        { type: 'text', text: 'oc' }, { type: 'tool', callID: 'call' },
      ] }] }),
    } } })
    for (const [name, invoke] of [
      ['Pi', () => hooks.message_end({ message: { role: 'assistant', timestamp: Date.now(), content: [
        { type: 'text', text: 'pi' }, { type: 'toolCall', name: 'delegate' },
      ] } }, ctx)],
      ['OpenCode', () => oc['tool.execute.before']({ sessionID: 'oc', tool: 'delegate', callID: 'call' })],
    ]) {
      entered = Promise.withResolvers()
      release = Promise.withResolvers()
      mode = 'delay'
      let completed = false
      const waiting = invoke().then(() => { completed = true })
      await Promise.race([entered.promise, waiting])
      assert.equal(completed, false)
      release.resolve()
      await waiting
      const before = puts
      mode = 'reject'
      await invoke()
      mode = 'hang'
      await invoke()
      assert.equal(puts, before + 2)
      console.log(name, 'hook waited for PUT and returned on rejection and timeout')
    }
    mode = 'pass'
    await hooks.session_shutdown()
    await oc.event({ event: { type: 'session.deleted', properties: { info: { id: 'oc' } } } })

    const before = puts
    const worker = fork(new URL(import.meta.url), ['crash'])
    const exit = once(worker, 'exit')
    let observer
    try {
      const message = await Promise.race([once(worker, 'message'), exit.then(() => null)])
      assert.ok(message, 'early exit')
      observer = message[0]
    } finally {
      worker.kill('SIGKILL')
      await exit
    }
    assert.equal(puts, before + 1)
    assert.deepEqual(await recall(observer), ['checkpoint'])
    const resumed = host(JSON.parse(readFileSync(log)))
    resumed.output('resumed', 'delegate')
    assert.deepEqual(await recall(await resumed.tool(() => resumed.child('after-restart'))),
      ['checkpoint', ...skipped, 'resumed'])
    await resumed.close()
    console.log('Crash: 20 local messages absent remotely, all restored from host history on next publication')
  } finally {
    release.resolve()
    reader.close()
    proxy.close()
    proxy.closeAllConnections()
  }
}
