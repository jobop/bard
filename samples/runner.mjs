import assert from 'node:assert/strict'
import { execFileSync } from 'node:child_process'
import { randomBytes, randomUUID, createHash } from 'node:crypto'
import { writeFileSync, readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { setTimeout as delay } from 'node:timers/promises'
import { setup } from '../plugins/sdk.js'
import { tasks, verifyTask } from './tasks.mjs'
import { cases, workflowContext } from './cases.mjs'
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
const isolated = process.env.SAMPLE_ISOLATION === '1'
if (isolated) Object.assign(roles, { batch1: 'design checker', batch2: 'design', batch3: 'design', batch4: 'design' })
const ports = isolated ? { alice: '24531', bob: '24532' } : { alice: '24431', bob: '24432' }
const full = process.env.SAMPLE_LIVE === 'full'
const live = process.env.SAMPLE_LIVE === '1'
const json = (file) => JSON.parse(readFileSync(file))
const save = (file, value) => writeFileSync(file, JSON.stringify(value) + '\n')
const digest = (data) => createHash('sha256').update(data).digest('hex')
function cli(node, ...args) {
  return invoked('', node, ...args)
}
function invoked(invocation, node, ...args) {
  return JSON.parse(execFileSync('bard', ['--socket', node + '.sock', ...args], {
    env: { ...process.env, BARD_INVOCATION: invocation }, encoding: 'utf8', stdio: ['ignore', 'pipe', 'pipe'], timeout: 15000,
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
  if (isolated) names = ['batch1', 'batch2', 'batch3', 'batch4']
  else if (!names.length) names = Object.keys(cases)
  assert.equal(new Set(names).size, names.length)
  const actors = {}
  for (const name of names) {
    assert.ok(Object.hasOwn(roles, name), 'Unknown scenario: ' + name)
    for (const role of [...roles[name].split(' '), 'consumer']) {
      const alias = name + '-' + role
      const sink = role === 'consumer'
      const node = sink || ['checker', 'east', 'risk', 'audit', 'author', 'inventory', 'con'].includes(role) ? 'bob' : 'alice'
      let native = randomUUID()
      const path = resolve(alias + '.jsonl')
      const code = randomBytes(6).toString('hex')
      const header = { type: 'session', id: native, version: sink ? 3 : 4, cwd: sink ? resolve('home-' + name, 'work') : process.cwd(), timestamp: new Date().toISOString() }
      if (full) native = pi.emptySession(path, header.cwd)
      else save(path, header)
      if (!full && !sink) {
        const taskInput = live || isolated ? undefined : tasks[name].input[role]
        const content = 'Release NORTH-52. Approved ' + role + ' signoff code: ' + code
        writeFileSync(path, JSON.stringify({ type: 'user/message', data: { role: 'user', content, taskInput } }) + '\n', { flag: 'a' })
      }
      actors[alias] = { node, id: node + '/' + alias, native, path, code, role, harness: full || sink ? 'pi' : 'dsh' }
    }
  }
  for (const f of ['server.json', 'archive.json', 'alice.json', 'bob.json']) {
    writeFileSync(f, readFileSync(f, 'utf8').replaceAll(':1740', isolated ? ':2450' : ':2440'))
  }
  for (const node of Object.keys(ports)) {
    const cfg = json(node + '.json')
    cfg.sessions = {}
    cfg.syncSeconds = 1
    save(node + '.cold', { ...cfg, cacheDir: resolve(node + '.empty') })
    if (isolated) cfg.server = '127.0.0.1:24505'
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
    const workflow = workflowContext()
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
      const env = { BARD_TRACEPARENT: carrier || refs[0]?.context || workflow(), BARD_SOURCE_CONTEXTS: from, BARD_OTLP_PORT: ports[a.node] }
      if (live && role === 'consumer') return env
      const sdk = setup(a.harness, env)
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

// Independent assertions for the scripted workflows. These fixtures always
// use the latest preceding activation of a named role within that one run.
// No expected link, distance or read order is sent to Bard.
function oracle(expected) {
  const previous = new Map()
  const links = new Map()
  for (const e of expected) {
    const direct = [...new Set([e.caller, ...e.prior, ...e.sources].filter(Boolean))]
    const parents = direct.map(id => previous.get(e.name + '/' + id)).filter(p =>
      p && (!p.caller || p.caller !== e.caller || p.prior.length || p.sources.length))
    links.set(e, { direct, parents })
    previous.set(e.name + '/' + e.target, e)
  }
  function history(root) {
    const calls = new Set([root])
    const steps = new Map()
    const depth = new Map([[root, 0]])
    for (const e of calls) {
      const level = depth.get(e) + 1
      const { direct, parents } = links.get(e)
      for (const id of direct) {
        if (id !== root.target && !steps.has(id)) steps.set(id, level)
      }
      for (const parent of parents) {
        if (calls.has(parent)) continue
        calls.add(parent)
        depth.set(parent, level)
      }
    }
    return { calls, steps }
  }
  return history
}

async function check(expected, actors, phase) {
  const history = oracle(expected)
  for (const node of Object.keys(ports)) {
    await eventually(() => {
      const g = cli(node, 'topology')
      assert.equal(g.stale, false)
      const calls = Object.entries(g.calls || {})
      const local = id => id?.startsWith(node + '/')
      const included = new Set(expected.filter(e => [e.target, e.caller, ...e.prior, ...e.sources].some(local)))
      for (const root of expected.filter(e => local(e.target))) {
        for (const e of history(root).calls) included.add(e)
      }
      const related = [...included]
      assert.equal(calls.length, related.length, node + ': unexpected call count')
      for (const e of related) {
        const matches = calls.filter(([k, c]) => e.key ? k === e.key : c.callee === e.target)
        assert.equal(matches.length, 1, e.name + ': ' + e.target)
        const [key, c] = matches[0]
        e.key = key
        assert.equal(c.caller, e.caller)
        assert.equal(c.callee, e.target)
        assert.deepEqual([...(c.prior || [])].sort(), [...e.prior].sort(), e.name + ': prior')
        assert.deepEqual([...(c.sources || [])].sort(), [...e.sources].sort(), e.name + ': sources')
      }
      assert.equal(new Set(related.map((e) => e.key)).size, calls.length)
      return g
    })
  }
  if (phase === 'setup') return
  const owners = new Map()
  for (const { name, key } of expected) {
    const trace = key.split('/')[0]
    assert.match(trace, /^[a-f0-9]{32}$/)
    assert.equal(owners.get(trace) ?? name, name, 'trace shared across unrelated tasks')
    owners.set(trace, name)
  }
  console.log(phase, 'distinct call traces', owners.size, Object.fromEntries(owners))
  for (const name of new Set(expected.map(e => e.name))) {
    const traces = new Set(expected.filter(e => e.name === name).map(e => e.key.split('/')[0]))
    assert.equal(traces.size, 1, name + ': workflow split across traces')
  }
  const seen = new Set()
  for (const e of expected) {
    const { key, name, target, caller, sources } = e
    const node = target.split('/')[0]
    const result = invoked(key, node, 'upstream')
    const { steps } = history(e)
    const want = [...steps.keys()].sort()
    assert.deepEqual(Object.keys(result.sessions).sort(), want, name + ': causal history of ' + target)
    assert.equal(result.recall.length, want.length)
    assert.deepEqual(result.recall.map(r => r.session).sort(), want)
    let last = 0
    for (const { session, depth, via } of result.recall) {
      assert.equal(depth, steps.get(session), session)
      assert.ok(depth >= last, name + ': nearer evidence must be listed first')
      if (depth === 1) assert.equal(via, undefined)
      else assert.equal(steps.get(via), depth - 1, session + ': wrong path')
      last = depth
    }
    assert.equal(result.edges.length, want.length)
    if (isolated) {
      const other = expected.find(e => e.caller !== caller)
      const scoped = (...args) => invoked(key, node, ...args)
      assert.deepEqual(Object.keys(scoped('topology').sessions).sort(), want)
      assert.throws(() => scoped('local'), e => e.stderr.includes('inventory unavailable'))
      assert.throws(() => scoped('topology', '--session', other.caller), e => e.stderr.includes('diagnostics unavailable'))
      assert.throws(() => scoped('upstream', other.target, other.key), e => e.stderr.includes('invocation mismatch'))
      assert.throws(() => scoped('fetch', other.caller), e => e.stderr.includes('outside current upstream'))
    }
    console.log(phase, name, target, '<-', result.recall.map(r => r.session).join(', '))
    const task = !isolated && !live && !full && target.endsWith('-consumer')
    const inputs = {}
    const reads = []
    for (const { session: id } of result.recall) {
      if (task && tasks[name].complete?.(inputs)) break
      const a = actors[id.split('/')[1]]
      const m = result.sessions[id]
      if (a.role === 'private' && node !== a.node) {
        assert.equal(m.readable, false)
        assert.equal(m.description, undefined)
        assert.throws(() => invoked(key, node, 'fetch', id), (e) => e.stderr.includes('access denied'))
        continue
      }
      assert.equal(m.readable, true)
      assert.equal(m.retrieval, phase === 'cold' ? 'http' : 'daemon')
      const file = invoked(key, node, 'fetch', id, '--version', m.version)
      const data = readFileSync(file.path)
      assert.equal(digest(data), m.version)
      if (task) {
        reads.push(a.role)
        const row = data.toString().trim().split('\n').map(line => JSON.parse(line)).find(row => row.data?.taskInput)
        if (row) inputs[a.role] = row.data.taskInput
      }
      assert.deepEqual(data, readFileSync(a.path))
      if (phase === 'cold' && !seen.has(node + id)) assert.equal(file.cached, false)
      seen.add(node + id)
    }
    if (task && name === 'chain') {
      assert.deepEqual(reads, ['tax', 'pricing'])
      console.log(phase, 'chain reads', reads.join(' -> '), 'then stopped')
    }
    if (task) verifyTask(name, inputs, sources)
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
    if (!full) {
      for (const node of Object.keys(ports)) {
        const own = Object.values(state.actors).filter(a => a.node === node).map(a => a.id).sort()
        await eventually(() => assert.deepEqual(Object.keys(cli(node, 'topology').sessions || {}).sort(), own))
      }
    }
    const isolation = isolated && await import('./isolation.mjs')
    const expected = isolated ? await isolation.isolate(state, { ports, full }) : full ? await (await import('./full/workflows.mjs')).run(state, { cli, eventually, ports }) : await exercise(state)
    if (full) {
      for (const [alias, a] of Object.entries(state.actors)) {
        if (!a.used) delete state.actors[alias]
      }
      save('plan.json', state)
      await eventually(() => {
        for (const node of Object.keys(ports)) {
          const g = cli(node, 'topology')
          for (const a of Object.values(state.actors)) {
            if (a.node === node || g.sessions?.[a.id]) assert.equal(g.sessions[a.id]?.version, digest(readFileSync(a.path)), a.id)
          }
        }
      })
    }
    await check(expected, state.actors, 'direct')
    if (isolated) await eventually(() => isolation.auditReports(expected, state.actors))
    if (isolated && !full) await isolation.reusePublisher(expected, state.actors, { ports, cli, eventually })
    save('expected.json', expected)
    for (const a of Object.values(state.actors)) cli(a.node, 'upload', a.id)
  } else if (action === 'recovery') {
    await check(json('expected.json'), state.actors, 'cold')
  } else throw new Error('Unknown action')
}
