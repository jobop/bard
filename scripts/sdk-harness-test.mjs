// Run against the installed package with both HTTP and local Daemon transports.
import assert from 'node:assert/strict'
import { spawnSync } from 'node:child_process'
import { mkdtempSync, readFileSync, writeFileSync, rmSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { fileURLToPath, pathToFileURL } from 'node:url'
import { Bard } from '@jobop/bard-sdk'

const home = mkdtempSync(join(tmpdir(), 'bard-plugins-'))
const config = process.argv[2] === 'daemon' ? { transport: 'daemon', publishSessions: true }
  : { server: process.argv[2], store: process.argv[3], publishSessions: true }
const env = process.env
const carrier = config.transport === 'daemon' ? 'BARD_SDK_TRACEPARENT' : 'BARD_TRACEPARENT'
for (const key of ['BARD_SDK_TRACEPARENT', 'BARD_TRACEPARENT', 'BARD_BAGGAGE', 'BARD_SDK_ACTIVE', 'DSH_BARD_SDK_ACTIVE']) delete env[key]
env.BARD_SDK_CONFIG = join(home, 'config.json')
writeFileSync(env.BARD_SDK_CONFIG, JSON.stringify({ ...config, archiveView: 'visible' }))
env.DSH_HOME = join(home, 'dsh')
env.PI_CODING_AGENT_DIR = join(home, 'pi')
env.XDG_CONFIG_HOME = home
const setup = fileURLToPath(new URL('./bundle/setup.js', import.meta.resolve('@jobop/bard-sdk')))
const load = path => import(pathToFileURL(join(home, path)))
function run(args, extra = {}, success = true) {
  const r = spawnSync(process.execPath, args, { env: { ...env, ...extra }, encoding: 'utf8', maxBuffer: 3 << 20, timeout: 10000 })
  assert.equal(r.status, success ? 0 : 1, r.stderr + r.stdout)
  return r.stdout
}
const sleep = ms => new Promise(resolve => setTimeout(resolve, ms))
async function ready(fn) {
  for (let i = 0; i < 200; i++) {
    const value = fn()
    if (value) return value
    await sleep(10)
  }
  assert.fail('missing active delivery')
}

try {
  for (const target of ['dsh', 'pi', 'opencode']) {
    for (let i = 0; i < 2; i++) run([setup, 'install', target])
    const dir = join(home, target, 'skills/bard')
    assert.match(readFileSync(join(dir, 'SKILL.md'), 'utf8'), /scripts\/upstream.mjs/)
    assert.deepEqual(JSON.parse(run([join(dir, 'scripts/upstream.mjs')], {
      DSH_BARD_SDK_ACTIVE: '', BARD_SDK_ACTIVE: '',
    })), { status: 'no_upstream' })
  }
  run([setup, 'install', 'dsh', '../outside'], {}, false)
  const hooks = {}
  let resolver
  const dsh = await load('dsh/profiles/headless/node_modules/bard-otel/dsh.js')
  dsh.apply({ on: (name, fn) => hooks[name] = fn, shellEnv: { register: p => resolver = p.resolve } })
  const restored = config.transport ? 'restored from DB' : 'restored from DB' + 'x'.repeat(1 << 20)
  const history = { a: [], b: [
    { type: 'user/message', data: { source: { kind: 'user' }, content: restored } },
    { type: 'user/message', data: { source: { kind: 'runtime-context' }, content: 'private' } },
  ] }
  const reads = []
  function send(id, type, data) {
    const event = { seq: history[id].length, type, data }
    history[id].push(event)
    hooks['session/event']({
      id, header: { parentSession: id !== 'a' },
      async readEvents(start, end) {
        await sleep(5)
        reads.push([id, start, end])
        return history[id].slice(start, end)
      },
    }, event)
  }
  send('a', 'user/message', { content: 'old'.repeat(750000) })
  const call = name => ({ type: 'tool-call', name })
  send('a', 'assistant/message', { message: { content: [call('read'), call('grep')] } })
  await hooks['tools/pre-execute']({ agent: { session: { id: 'a' } } }, () => {})
  assert.deepEqual(reads, [])
  send('a', 'user/message', { content: 'root evidence' })
  send('a', 'assistant/message', { message: { content: [call('write'), call('custom_worker')] } })
  send('a', 'subagent/catalog', { childId: 'b' })
  send('b', 'assistant/message', { message: { content: [
    { type: 'text', text: 'child evidence' }, { type: 'thinking', text: 'secret' },
  ] } })
  await Promise.all([1, 2].map(() => hooks['tools/pre-execute']({ agent: { session: { id: 'b' } } }, () => {
    assert.deepEqual(reads, [['a', 0, 4], ['b', 0, 3]])
  })))
  send('b', 'subagent/catalog', { childId: 'c' })
  send('a', 'subagent/catalog', { childId: 'sibling' })
  const context = id => ready(() => resolver({ agent: { session: { id } } }).DSH_BARD_SDK_ACTIVE)
  const script = (active, op, ...args) => JSON.parse(run([
    join(home, 'dsh/skills/bard/scripts', op + '.mjs'), ...args,
  ], { DSH_BARD_SDK_ACTIVE: active }))
  const active = await context('c')
  const { sources } = script(active, 'upstream')
  assert.deepEqual(sources.map(s => [s.depth, s.readable]), [[1, true], [2, true]])
  assert.deepEqual(script(active, 'fetch', sources[1].session), {
    messages: [{ role: 'user', text: 'root evidence' }], truncated: true,
  })
  const source = sources[0].session
  assert.deepEqual(script(active, 'fetch', source), { messages: [
    { role: 'user', text: restored }, { role: 'assistant', text: 'child evidence' },
  ] })
  assert.equal(JSON.parse(run([join(home, 'dsh/skills/bard/scripts/fetch.mjs'), source],
    { DSH_BARD_SDK_ACTIVE: await context('sibling') }, false)).status, 'unavailable')
  await hooks.dispose()

  // No materialized backlog while a slow upload is in flight.
  const { sessions } = await import('@jobop/bard-sdk/harness')
  // Test the exact UTF-8 and JSON escaping budget independently of transport.
  const size = value => Buffer.byteLength(JSON.stringify(value))
  const recent = { role: 'assistant', text: '最新😀\n"\\\u0000' }
  const prior = { role: 'user', text: 'old'.repeat(30) }
  const full = { messages: [prior, recent] }
  async function clipped(limit, messages) {
    let result
    const host = sessions({
      open: async () => ({ max_session_upload_bytes: limit }),
      async publishSnapshot(alias, value) {
        assert.ok(size(value) <= limit)
        result = value
      },
    }, {}, true)
    await host.open('bounded').ready
    await host.snapshot('bounded', () => messages.map(({ role, text }) => ({ role, content: text })))
    return result
  }
  assert.deepEqual(await clipped(size(full), full.messages), full)
  const trimmed = { messages: [recent], truncated: true }
  assert.deepEqual(await clipped(size(full) - 1, full.messages), trimmed)
  const huge = [{ ...recent, text: '😀'.repeat(500) + recent.text }]
  for (let extra = 0; extra < 4; extra++) assert.deepEqual(await clipped(size(trimmed) + extra, huge), trimmed)
  assert.deepEqual(await clipped(size(trimmed) + 4, huge), {
    messages: [{ ...recent, text: '😀' + recent.text }], truncated: true,
  })

  let legacySnapshot
  const legacy = sessions({
    open: async () => ({ max_session_upload_bytes: size(trimmed) }),
    async publishSnapshot(alias, value) { legacySnapshot = value },
  }, {}, true)
  await legacy.open('legacy').ready
  legacy.message('legacy', 'assistant', 'a'.repeat(1 << 20) + recent.text)
  legacy.archive('legacy')
  await legacy.settled('legacy')
  assert.deepEqual(legacySnapshot, trimmed)

  const started = Promise.withResolvers()
  const release = Promise.withResolvers()
  const writes = []
  const slow = sessions({
    open: async () => ({}),
    async publishSnapshot(alias, { messages }) {
      writes.push(messages[0].text)
      started.resolve()
      await release.promise
    },
  }, {}, true)
  await slow.open('slow').ready
  let extracted = 0
  const schedule = n => slow.snapshot('slow', () => {
    extracted++
    return [{ role: 'assistant', content: String(n) }]
  })
  schedule(1)
  await started.promise
  for (let n = 2; n <= 100; n++) schedule(n)
  assert.equal(extracted, 1)
  release.resolve()
  await slow.settled('slow')
  assert.equal(extracted, 2)
  assert.deepEqual(writes, ['1', '100'])

  const client = new Bard({ ...config, harness: 'x-demo' })
  const api = await client.install('@jobop/bard-sdk/harness', { harness: 'x-demo', registerBard: api => api })
  assert.equal((await api.open('host').ready).max_session_upload_bytes, config.transport ? 1 << 20 : 2 << 20)
  const job = await api.dispatch('host', 'task')
  env[carrier] = job.headers.traceparent
  const pi = await load('pi/extensions/bard.js')
  pi.default({ on: (name, fn) => hooks[name] = fn })
  let branches = 0
  const ctx = { sessionManager: {
    getSessionId: () => 'pi',
    getBranch() {
      branches++
      return [{ type: 'message', message: { role: 'user', content: 'earlier turn' } }]
    },
  } }
  hooks.session_start({}, ctx)
  await hooks.message_end({ message: { role: 'user', content: 'prompt' } }, ctx)
  const piCalls = (...names) => hooks.message_end({ message: {
    role: 'assistant', content: names.map(name => ({ type: 'toolCall', name })),
  } }, ctx)
  await piCalls('ls', 'find', 'read', 'write')
  assert.equal(branches, 0)
  await piCalls('read', 'bash')
  await piCalls('mcp_read')
  await piCalls(undefined)
  assert.equal(branches, 3)
  await hooks.message_end({ message: { role: 'assistant', content: 'reply' } }, ctx)
  assert.equal(branches, 4)
  const bash = { toolName: 'bash', input: { command: 'echo test' } }
  await hooks.tool_call(bash, ctx)
  assert.match(bash.input.command, /export BARD_SDK_ACTIVE=[\w-]+; echo test/)
  await hooks.session_shutdown()
  assert.ok(await api.receive('host', 'task'))
  assert.equal(await api.receive('host', 'task'), undefined)
  env[carrier] = (await api.dispatch('host', 'other')).headers.traceparent
  const queries = []
  const oc = await (await load('opencode/plugins/bard.js')).Bard({
    client: { session: { async messages({ path }) {
      queries.push(path.id)
      return { data: [{ info: { role: 'assistant' }, parts: [{ type: 'text', text: 'OC' }] }] }
    } } },
  })
  const output = { env: {} }
  await oc['shell.env']({ sessionID: 'oc' }, output)
  assert.ok(output.env.BARD_SDK_ACTIVE)
  const toolPart = (messageID, tool) => oc.event({ event: { type: 'message.part.updated', properties: {
    part: { type: 'tool', sessionID: 'oc', messageID, tool },
  } } })
  const complete = id => oc.event({ event: { type: 'message.updated', properties: {
    info: { id, sessionID: 'oc', role: 'assistant', time: { completed: 42 } },
  } } })
  for (const tool of ['read', 'glob', 'grep']) {
    await toolPart('local', tool)
    await oc['tool.execute.before']({ tool, sessionID: 'oc' })
  }
  await complete('local')
  assert.deepEqual(queries, [])
  await toolPart('mixed', 'read')
  await toolPart('mixed', 'bash')
  await toolPart('mixed', 'write')
  await Promise.all(['a', 'b'].map(callID => oc['tool.execute.before']({ tool: 'bash', callID, sessionID: 'oc' })))
  assert.deepEqual(queries, ['oc'])
  await complete('mixed')
  await complete('final')
  assert.deepEqual(queries, ['oc', 'oc', 'oc'])
  await oc.event({ event: { type: 'session.deleted', properties: { info: { id: 'oc' } } } })
  assert.ok(await api.receive('host', 'other'))

  // Drive the installed plugins with host events, then read the actual
  // Store bodies through a downstream activation using the same transport.
  writeFileSync(env.BARD_SDK_CONFIG, JSON.stringify(config))
  const checkpoint = '禁止重复扣款'
  const latest = { role: 'assistant', content: 'done', timestamp: 42 }
  const oversized = 'x'.repeat(3 << 20)
  env[carrier] = (await api.dispatch('host', 'dsh-view')).headers.traceparent
  dsh.apply({ on: (name, fn) => hooks[name] = fn, shellEnv: { register() {} } })
  const turn = async (seq, content) => {
    const message = { ...latest, content }
    const session = { id: 'long', deriveMessages: () => [
      { role: 'user', source: { kind: 'compact-checkpoint' }, content: checkpoint }, message,
    ] }
    hooks['session/event'](session, { type: 'assistant/message', seq, data: { message } })
    await hooks['tools/pre-execute']({ agent: { session } }, () => {})
  }
  await turn(42, latest.content)
  await turn(43, oversized)
  await hooks.dispose()
  assert.ok(await api.receive('host', 'dsh-view'))

  env[carrier] = (await api.dispatch('host', 'pi-view')).headers.traceparent
  pi.default({ on: (name, fn) => hooks[name] = fn })
  ctx.sessionManager.buildSessionContext = () => ({ messages: [{ role: 'compactionSummary', summary: checkpoint }] })
  hooks.session_start({}, ctx)
  await hooks.message_end({ message: latest }, ctx)
  await hooks.session_shutdown()
  assert.ok(await api.receive('host', 'pi-view'))

  env[carrier] = (await api.dispatch('host', 'oc-view')).headers.traceparent
  const info = { id: '42', sessionID: 'long', role: 'assistant', time: { completed: 42 } }
  const compacted = await (await load('opencode/plugins/bard.js')).Bard({
    client: { session: { messages: async () => ({ data: [
      { info: { id: 'old', role: 'user' }, parts: [{ type: 'text', text: oversized }] },
      { info: { id: 'mark', role: 'user' }, parts: [{ type: 'compaction' }] },
      { info: { id: 'summary', parentID: 'mark', role: 'assistant', summary: true, finish: 'stop' },
        parts: [{ type: 'text', text: checkpoint }] },
      { info, parts: [{ type: 'text', text: latest.content }] },
    ] }) } },
  })
  await compacted.event({ event: { type: 'message.updated', properties: { info } } })
  await compacted.event({ event: { type: 'session.deleted', properties: { info: { id: 'long' } } } })
  assert.ok(await api.receive('host', 'oc-view'))
  delete env[carrier]
  const review = await client.open('review', (await api.dispatch('host', 'review')).headers)
  const graph = await client.upstream(review)
  const views = Object.entries(graph.sessions).filter(([, m]) => m.metadata?.view === 'effective')
  assert.deepEqual(views.map(([, m]) => m.harness).sort(), ['dsh', 'opencode', 'pi'])
  for (const [id, m] of views) {
    assert.equal(m.metadata.through, '42')
    const file = await client.fetch(review, id)
    assert.deepEqual(JSON.parse(readFileSync(file.path)), {
      view: 'effective', through: '42', messages: [
        { role: 'user', text: checkpoint, summary: true }, { role: 'assistant', text: latest.content },
      ],
    })
  }
  await client.finish('review', review)
  console.log('Effective snapshot round trips and previous successful cutoff passed:', config.transport ?? 'direct')
  await api.close()
  writeFileSync(env.BARD_SDK_CONFIG, JSON.stringify({ ...config, archiveView: 'visible', skipLocalTools: false }))
  delete env[carrier]
  pi.default({ on: (name, fn) => hooks[name] = fn })
  hooks.session_start({}, ctx)
  await piCalls('grep')
  assert.equal(branches, 5)
  await hooks.session_shutdown()
  writeFileSync(env.BARD_SDK_CONFIG, '{}')
  assert.deepEqual(await (await load('opencode/plugins/bard.js')).Bard(), {})
  assert.equal(JSON.parse(run([join(home, 'pi/skills/bard/scripts/upstream.mjs')],
    { BARD_SDK_ACTIVE: active }, false)).status, 'unavailable')
  const file = join(home, 'pi/skills/bard/scripts/fetch.mjs')
  writeFileSync(file, 'custom')
  run([setup, 'install', 'pi'], {}, false)
  assert.equal(readFileSync(file, 'utf8'), 'custom')
  console.log('SDK plugin installation, direct recall and sibling isolation passed')
} finally {
  rmSync(home, { recursive: true, force: true })
}
