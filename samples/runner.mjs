import assert from 'node:assert/strict'
import { execFileSync } from 'node:child_process'
import { randomBytes, randomUUID, createHash } from 'node:crypto'
import { writeFileSync, readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { setTimeout as delay } from 'node:timers/promises'
import { setup } from '../plugins/sdk.js'
import { cases } from './cases.mjs'
import { consume } from './consumer.mjs'

// Identities and reader policy only. No topology is registered here.
const roles = {
  chain: 'order pricing tax',
  serial: 'lead design',
  star: 'hub security quality',
  tree: 'director east west search catalog',
  join: 'lead risk cost preview',
  feedback: 'lead author review',
  swarm: 'triage refund billing audit',
  mesh: 'rates inventory shipping',
  pubsub: 'release unrelated private',
  blackboard: 'schema migration',
  debate: 'moderator pro con arbiter',
}
const ports = { alice: '24431', bob: '24432' }
const full = process.env.SAMPLE_LIVE === 'full'
const live = process.env.SAMPLE_LIVE === '1'
const json = (file) => JSON.parse(readFileSync(file))
const save = (file, value) => writeFileSync(file, JSON.stringify(value) + '\n')
const digest = (data) => createHash('sha256').update(data).digest('hex')
function cli(node, ...args) {
  return JSON.parse(execFileSync('bard', ['--socket', node + '.sock', ...args], {
    encoding: 'utf8', stdio: ['ignore', 'pipe', 'pipe'], timeout: 15000,
  }))
}
async function eventually(check) {
  let error
  for (let n = 0; n < 100; n++) {
    try { return check() } catch (e) { error = e }
    await delay(250)
  }
  throw error
}

async function plan(names) {
  const pi = full && await import('./full/pi.mjs')
  if (!names.length) names = Object.keys(cases)
  assert.equal(new Set(names).size, names.length)
  const actors = {}
  for (const name of names) {
    assert.ok(Object.hasOwn(cases, name), 'Unknown scenario: ' + name)
    for (const role of [...roles[name].split(' '), 'consumer']) {
      const alias = name + '-' + role
      const sink = role === 'consumer'
      const node = sink || ['east', 'risk', 'audit', 'author', 'inventory', 'con'].includes(role) ? 'bob' : 'alice'
      let native = randomUUID()
      const path = resolve(alias + '.jsonl')
      const code = randomBytes(6).toString('hex')
      const header = { type: 'session', id: native, version: sink ? 3 : 4, cwd: sink ? resolve('work-' + name) : process.cwd(), timestamp: new Date().toISOString() }
      if (full) native = pi.emptySession(path, header.cwd)
      else save(path, header)
      if (!full && !sink) {
        const content = 'Release NORTH-52. Approved ' + role + ' signoff code: ' + code
        writeFileSync(path, JSON.stringify({ type: 'user/message', data: { role: 'user', content } }) + '\n', { flag: 'a' })
      }
      actors[alias] = { node, id: node + '/' + alias, native, path, code, role, harness: full || sink ? 'pi' : 'dsh' }
    }
  }
  for (const f of ['server.json', 'archive.json', 'alice.json', 'bob.json']) {
    writeFileSync(f, readFileSync(f, 'utf8').replaceAll(':1740', ':2440'))
  }
  for (const node of Object.keys(ports)) {
    const cfg = json(node + '.json')
    cfg.sessions = {}
    cfg.syncSeconds = 1
    save(node + '.cold', { ...cfg, cacheDir: resolve(node + '.empty') })
    cfg.otlpListen = '127.0.0.1:' + ports[node]
    for (const [alias, a] of Object.entries(actors)) {
      if (a.node !== node) continue
      cfg.sessions[alias] = { harness: a.harness, nativeId: a.native, native: true, path: a.path,
        readers: ['private', 'consumer'].includes(a.role) ? [] : ['alice', 'bob'],
        description: a.role + ' release signoff' }
    }
    save(node + '.active', cfg)
  }
  save('plan.json', { names, actors })
}

async function exercise({ names, actors }) {
  const expected = []
  const jobs = []
  let serial = 0
  for (const name of names) {
    const instances = []
    const actor = (role) => actors[name + '-' + role]
    const ids = (rs) => rs.map((role) => actor(role).id)
    function enter(role, parent, prior = [], refs = []) {
      const a = actor(role)
      const call = 'job-' + (++serial)
      const carrier = parent?.sdk.shell(parent.native, call).BARD_TRACEPARENT || ''
      const sources = [...new Set(refs.map((r) => r.id))]
      const from = refs.map((r) => r.context).join(',')
      const [, t, d] = carrier.split('-')
      if (parent || refs.length) expected.push({
        name, key: carrier ? t + '/' + d : null, target: a.id, caller: parent?.id,
        prior: ids(prior), sources,
      })
      const env = { BARD_TRACEPARENT: carrier, BARD_SOURCE_CONTEXTS: from, BARD_OTLP_PORT: ports[a.node] }
      if (live && role === 'consumer') return env
      Object.assign(process.env, env)
      const sdk = setup(a.harness)
      sdk.open(a.native)
      instances.push(sdk)
      return { ...a, parent, sdk, call }
    }
    const api = {
      root: (role) => enter(role),
      call: (parent, role, prior) => enter(role, parent, prior),
      finish: (child) => child.parent.sdk.receive(child.parent.native, child.call),
      publish: (a) => ({ context: a.sdk.publish(a.native), id: a.id }),
      source: (role, refs) => enter(role, null, [], refs),
      task(parent, needs, prior, refs) {
        const env = enter('consumer', parent, prior, refs)
        if (live) jobs.push({ name, env, sink: actor('consumer'), needs: needs.map(actor) })
      },
    }
    cases[name](api)
    await Promise.all(instances.map((s) => s.flush()))
  }
  save('expected.json', expected)
  if (live) {
    // Let the remote dispatches preceding the final task reach both caches.
    await check(expected.filter((e) => !e.target.endsWith('-consumer')), actors, 'setup')
    await Promise.all([0, 1].map(async () => {
      while (jobs.length) await consume(jobs.shift())
    }))
  }
  return expected
}

async function check(expected, actors, phase) {
  for (const node of Object.keys(ports)) {
    await eventually(() => {
      const g = cli(node, 'topology')
      assert.equal(g.stale, false)
      const calls = Object.entries(g.calls || {})
      assert.equal(calls.length, expected.length, node + ': unexpected call count')
      for (const e of expected) {
        const matches = calls.filter(([k, c]) => e.key ? k === e.key : c.callee === e.target)
        assert.equal(matches.length, 1, e.name + ': ' + e.target)
        const [key, c] = matches[0]
        e.key = key
        assert.equal(c.caller, e.caller)
        assert.equal(c.callee, e.target)
        assert.deepEqual([...(c.prior || [])].sort(), [...e.prior].sort(), e.name + ': prior')
        assert.deepEqual([...(c.sources || [])].sort(), [...e.sources].sort(), e.name + ': sources')
      }
      assert.equal(new Set(expected.map((e) => e.key)).size, calls.length)
      return g
    })
  }
  if (phase === 'setup') return
  const seen = new Set()
  for (const { key, name, target, caller, prior, sources } of expected) {
    const node = target.split('/')[0]
    const result = cli(node, 'upstream', target, key)
    const want = [...new Set([caller, ...prior, ...sources].filter(Boolean))].sort()
    assert.deepEqual(Object.keys(result.sessions).sort(), want)
    assert.equal(result.edges.length, want.length)
    console.log(phase, name, target, '<-', want.join(', '))
    for (const id of want) {
      const a = actors[id.split('/')[1]]
      const m = result.sessions[id]
      if (a.role === 'private' && node !== a.node) {
        assert.equal(m.readable, false)
        assert.equal(m.description, undefined)
        assert.throws(() => cli(node, 'fetch', id), (e) => e.stderr.includes('access denied'))
        continue
      }
      assert.equal(m.readable, true)
      assert.equal(m.retrieval, phase === 'cold' ? 'http' : 'daemon')
      const file = cli(node, 'fetch', id, '--version', m.version)
      const data = readFileSync(file.path)
      assert.equal(digest(data), m.version)
      assert.deepEqual(data, readFileSync(a.path))
      if (phase === 'cold' && !seen.has(node + id)) assert.equal(file.cached, false)
      seen.add(node + id)
    }
    if (expected.filter((e) => e.target === target).length > 1) {
      assert.throws(() => cli(node, 'upstream', target), (e) => e.stderr.includes('multiple invocations'))
    }
  }
  console.log(phase, new Set(expected.map((e) => e.name)).size, 'scenarios,', expected.length, 'activations passed')
}

const [, , action, ...names] = process.argv
if (action === 'plan') await plan(names)
else {
  const state = json('plan.json')
  if (action === 'exercise') {
    if (!full) await eventually(() => assert.equal(Object.keys(cli('alice', 'topology').sessions || {}).length, Object.keys(state.actors).length))
    const expected = full ? await (await import('./full/workflows.mjs')).run(state, { cli, eventually, ports }) : await exercise(state)
    if (full) {
      for (const [alias, a] of Object.entries(state.actors)) {
        if (!a.used) delete state.actors[alias]
      }
      save('plan.json', state)
      await eventually(() => {
        for (const node of Object.keys(ports)) {
          const g = cli(node, 'topology')
          for (const a of Object.values(state.actors)) {
            assert.equal(g.sessions[a.id]?.version, digest(readFileSync(a.path)), a.id)
          }
        }
      })
    }
    await check(expected, state.actors, 'direct')
    save('expected.json', expected)
    for (const a of Object.values(state.actors)) cli(a.node, 'upload', a.id)
  } else if (action === 'recovery') {
    await check(json('expected.json'), state.actors, 'cold')
  } else throw new Error('Unknown action')
}
